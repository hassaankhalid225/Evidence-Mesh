package api

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/canon"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/filelock"
	"github.com/hassaankhalid225/evidence-mesh/internal/packzip"
)

// Server-side pack generation (ADR-0024; ADR-0012 slice 2; PRD UJ-4 steps 4–6, F-WEB-04 /
// FR-WEB-04, NFR-PERF-01).
//
//	POST   /api/v1/packs/jobs                    create a job: 202 Accepted, Location: the job
//	GET    /api/v1/packs/jobs/{jobId}            the job's state and progress
//	GET    /api/v1/packs/jobs/{jobId}/download   the result (a deterministic ZIP), once succeeded
//	DELETE /api/v1/packs/jobs/{jobId}            cancel a queued or running job
//
// A job builds either a period Validation Evidence Pack (kind "period-pack": internal/bundle,
// signed with the server's pack key and time-stamped) or the ZIP of one run's evidence pack (kind
// "run-pack": the run pack is already signed; nothing new is signed). Every route needs the
// permission pack:generate (ADR-0013), and every request is in the audit log (ADR-0021): the write
// routes are fail-closed, so a job is never created or cancelled unless its "started" entry was
// written first, and the entry of a create names the new job.
//
// Where things are kept. Each organisation's jobs live in its own store, <store>/jobs/<jobId>/:
// job.json (the job record, rewritten atomically on every state change) and, once the job
// succeeded, the result file. The directory <store>/jobs/ is owned by one emserver process at a
// time (an exclusive lock on <store>/jobs/.lock): the owner runs and cancels jobs; another process
// over the same store can still show them and serve their results. When the owner starts, every
// job the previous owner left queued or running is marked failed ("interrupted"): no job is ever
// resumed half-way, because a resumed build could not prove that it read the ledger once.
//
// Limits. A bounded worker pool (PackJobLimits.Workers, shared by every organisation) runs the
// jobs; each organisation may have at most MaxActive jobs queued or running and MaxStored jobs
// kept; a result over MaxBytes fails the job (pack-too-large); results and records are deleted
// Retention after the job finished.
//
// Idempotency. A create may carry an Idempotency-Key header (idempotency.go; to be unified with
// ADR-0023's helper). The same key from the same caller with the same request returns the same
// job (202 again); with a different request it is 422.

// Job kinds, states and steps.
const (
	JobKindPeriodPack = "period-pack"
	JobKindRunPack    = "run-pack"

	JobQueued    = "queued"
	JobRunning   = "running"
	JobSucceeded = "succeeded"
	JobFailed    = "failed"
	JobCancelled = "cancelled"

	// DirStoreJobs is the jobs directory inside a run store.
	DirStoreJobs = "jobs"
	// SchemaPackJob identifies a stored job record (job.json).
	SchemaPackJob = "https://evidencemesh.io/schemas/pack-job/v1"

	fileJobRecord = "job.json"
	fileJobsLock  = ".lock"
	fileResultTmp = ".result.tmp"
	dirJobWork    = "work"

	// maxJobRequestBytes caps a create request's body.
	maxJobRequestBytes = 64 << 10
)

// Job steps, in order, per kind. A job's step is the one it is in (or the last one it reached).
var jobSteps = map[string][]string{
	JobKindPeriodPack: {"queued", "checking", "building", "archiving", "verifying", "done"},
	JobKindRunPack:    {"queued", "checking", "reading", "verifying", "archiving", "done"},
}

// Defaults of PackJobLimits.
const (
	DefaultPackWorkers      = 2
	DefaultMaxActiveJobs    = 4
	DefaultMaxStoredJobs    = 200
	DefaultMaxJobBytes      = 512 << 20
	DefaultPackJobRetention = 7 * 24 * time.Hour
)

// PackJobLimits bounds the job runner (ADR-0024 "Concurrency and retention"). Zero fields take
// the defaults above.
type PackJobLimits struct {
	// Workers is how many jobs run at once, across every organisation of the server.
	Workers int
	// MaxActive is how many jobs one organisation may have queued or running; a create beyond it
	// is 429 too-many-jobs.
	MaxActive int
	// MaxStored is how many job records one organisation keeps (finished ones until Retention
	// ends); a create beyond it is 429 too-many-jobs.
	MaxStored int
	// MaxBytes caps one job's result file and the evidence it reads; over it the job fails with
	// pack-too-large. It must stay within what emverify reads from a ZIP (packzip.MaxTotalBytes).
	MaxBytes int64
	// Retention is how long a finished job and its result are kept.
	Retention time.Duration
}

func (l PackJobLimits) withDefaults() PackJobLimits {
	if l.Workers <= 0 {
		l.Workers = DefaultPackWorkers
	}
	if l.MaxActive <= 0 {
		l.MaxActive = DefaultMaxActiveJobs
	}
	if l.MaxStored <= 0 {
		l.MaxStored = DefaultMaxStoredJobs
	}
	if l.MaxBytes <= 0 {
		l.MaxBytes = DefaultMaxJobBytes
	}
	if l.MaxBytes > packzip.MaxTotalBytes {
		l.MaxBytes = packzip.MaxTotalBytes
	}
	if l.Retention <= 0 {
		l.Retention = DefaultPackJobRetention
	}
	return l
}

// Job IDs: "job_" and 24 lowercase hex digits (96 random bits). Kept under 32 characters after
// the prefix so the audit log stores the ID as a resource (auditlog refuses longer runs of
// identifier characters, which it treats as credential-like).
var jobIDRE = regexp.MustCompile(`^job_[0-9a-f]{24}$`)

func newJobID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return "job_" + hex.EncodeToString(b[:])
}

// bundleIDFor derives a period pack's bundleId from its job ID, so a job always names the same
// pack: "bundle_" and the first 32 hex digits of SHA-256("evidencemesh pack job\x00" + jobID).
func bundleIDFor(jobID string) string {
	sum := sha256.Sum256([]byte("evidencemesh pack job\x00" + jobID))
	return "bundle_" + hex.EncodeToString(sum[:16])
}

// PackJobRequest is what a job was asked to build (POST /api/v1/packs/jobs), normalised: times in
// UTC, streams sorted.
type PackJobRequest struct {
	Kind    string   `json:"kind"`
	From    string   `json:"from,omitempty"`
	To      string   `json:"to,omitempty"`
	Streams []string `json:"streams,omitempty"`
	RunID   string   `json:"runId,omitempty"`
}

// PackJobActor is who created a job: the audit log's authMethod and subject.
type PackJobActor struct {
	AuthMethod string `json:"authMethod"`
	Subject    string `json:"subject"`
}

// PackJobVerify is the offline check of a job's result.
type PackJobVerify struct {
	Command   string         `json:"command"`
	Variables []PackVariable `json:"variables"`
	Note      string         `json:"note"`
}

// PackJobResult describes a succeeded job's result file.
type PackJobResult struct {
	Filename string `json:"filename"`
	Bytes    int64  `json:"bytes"`
	SHA256   string `json:"sha256"`
	// Download is the URL path of the result.
	Download string `json:"download"`
	// BundleID is the period pack's bundleId (period-pack jobs); null for a run pack.
	BundleID *string `json:"bundleId"`
	// RunID is the run of a run-pack job; null for a period pack.
	RunID *string `json:"runId"`
	// Runs is how many runs the result holds.
	Runs int `json:"runs"`
	// SigningKeyID is the key that signed the period pack's index; null for a run pack (signed
	// when the run was recorded).
	SigningKeyID *string       `json:"signingKeyId"`
	Verify       PackJobVerify `json:"verify"`
}

// PackJobError says why a job failed: a problem type (as in the API's problem documents) and a
// detail safe to show.
type PackJobError struct {
	Type   string `json:"type"`
	Detail string `json:"detail"`
}

// PackJob is a job as the API shows it.
type PackJob struct {
	JobID      string         `json:"jobId"`
	Kind       string         `json:"kind"`
	State      string         `json:"state"`
	Step       string         `json:"step"`
	StepsDone  int            `json:"stepsDone"`
	StepsTotal int            `json:"stepsTotal"`
	Steps      []string       `json:"steps"`
	CreatedAt  string         `json:"createdAt"`
	StartedAt  *string        `json:"startedAt"`
	FinishedAt *string        `json:"finishedAt"`
	ExpiresAt  *string        `json:"expiresAt"`
	CreatedBy  PackJobActor   `json:"createdBy"`
	Request    PackJobRequest `json:"request"`
	Result     *PackJobResult `json:"result"`
	Error      *PackJobError  `json:"error"`
	Wording    string         `json:"wording"`
	Links      PackJobLinks   `json:"links"`
}

// PackJobLinks are the job's own URLs.
type PackJobLinks struct {
	Self     string `json:"self"`
	Download string `json:"download"`
}

// PackJobWording states what a job's result is and is not.
const PackJobWording = "The result is objective test evidence for the recipient's own method validation or verification. " +
	"Check it offline with emverify before relying on it. It is not a statement that any method is valid, and it makes no claim about admissibility."

// jobRecordExtra are the stored fields the API does not show.
type jobRecordExtra struct {
	// IdempotencyKeySHA256 is the SHA-256 of the Idempotency-Key value (the key itself is not
	// stored); "" when the create had none.
	IdempotencyKeySHA256 string `json:"idempotencyKeySha256,omitempty"`
	// RequestSHA256 is the fingerprint of the normalised request (RFC 8785 JSON of PackJobRequest).
	RequestSHA256 string `json:"requestSha256"`
}

// jobRecord is job.json.
type jobRecord struct {
	Schema string `json:"schema"`
	Job    PackJob
	Extra  jobRecordExtra
}

// MarshalJSON flattens the record: schema, the job's fields, then the extra fields.
func (rec jobRecord) MarshalJSON() ([]byte, error) {
	type wire struct {
		Schema string `json:"schema"`
		PackJob
		jobRecordExtra
	}
	return json.Marshal(wire{Schema: rec.Schema, PackJob: rec.Job, jobRecordExtra: rec.Extra})
}

// UnmarshalJSON reads a flattened record.
func (rec *jobRecord) UnmarshalJSON(b []byte) error {
	type wire struct {
		Schema string `json:"schema"`
		PackJob
		jobRecordExtra
	}
	var w wire
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	rec.Schema, rec.Job, rec.Extra = w.Schema, w.PackJob, w.jobRecordExtra
	return nil
}

// jobRunner is the worker pool every organisation of a server shares.
type jobRunner struct {
	limits PackJobLimits
	sem    chan struct{}
	wg     sync.WaitGroup

	mu     sync.Mutex
	closed bool
	active map[string]*activeJob // key: org + "/" + jobID
}

type activeJob struct {
	cancel    context.CancelFunc
	cancelled bool // by DELETE (else: the server is stopping)
}

func newJobRunner(l PackJobLimits) *jobRunner {
	l = l.withDefaults()
	return &jobRunner{limits: l, sem: make(chan struct{}, l.Workers), active: map[string]*activeJob{}}
}

// orgJobs is one organisation's jobs directory.
type orgJobs struct {
	dir string

	mu   sync.Mutex // serialises every change to the records of this organisation
	lock *filelock.Lock
}

// own takes the jobs directory for this process (once) and marks the jobs a previous owner left
// queued or running as failed. ok is false when another process owns it.
func (o *orgServer) ownJobs(create bool) (bool, error) {
	j := o.jobs
	if j.lock != nil {
		return true, nil
	}
	if _, err := os.Stat(j.dir); errors.Is(err, os.ErrNotExist) {
		if !create {
			return false, nil
		}
		if err := os.MkdirAll(j.dir, 0o700); err != nil {
			return false, err
		}
	} else if err != nil {
		return false, err
	}
	l, ok, err := filelock.TryAcquire(filepath.Join(j.dir, fileJobsLock))
	if err != nil || !ok {
		return false, err
	}
	j.lock = l
	return true, o.recoverJobs()
}

// recoverJobs marks every job left queued or running as failed and removes unfinished files. It
// runs once, when this process takes the jobs directory.
func (o *orgServer) recoverJobs() error {
	recs, err := o.readJobs()
	if err != nil {
		return err
	}
	now := o.opts.Now()
	for _, rec := range recs {
		if rec.Job.State != JobQueued && rec.Job.State != JobRunning {
			continue
		}
		dir := filepath.Join(o.jobs.dir, rec.Job.JobID)
		_ = os.RemoveAll(filepath.Join(dir, dirJobWork))
		_ = os.Remove(filepath.Join(dir, fileResultTmp))
		o.finishRecord(&rec, JobFailed, now, &PackJobError{Type: ProblemJobInterrupted,
			Detail: "the server stopped before the job finished; nothing was produced. Create a new job."})
		if err := o.writeJob(&rec); err != nil {
			return err
		}
		o.log.Warn("pack job interrupted by a server restart; marked failed", "job", rec.Job.JobID)
	}
	return nil
}

// readJobs reads every job record, sorted by creation time then ID. A directory whose record is
// missing or unreadable is skipped and logged.
func (o *orgServer) readJobs() ([]jobRecord, error) {
	ents, err := os.ReadDir(o.jobs.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []jobRecord
	for _, e := range ents {
		if !e.IsDir() || !jobIDRE.MatchString(e.Name()) {
			continue
		}
		rec, err := o.readJob(e.Name())
		if err != nil {
			o.log.Error("unreadable pack job record; skipped", "job", e.Name(), "err", err)
			continue
		}
		out = append(out, *rec)
	}
	sort.Slice(out, func(i, k int) bool {
		if out[i].Job.CreatedAt != out[k].Job.CreatedAt {
			return out[i].Job.CreatedAt < out[k].Job.CreatedAt
		}
		return out[i].Job.JobID < out[k].Job.JobID
	})
	return out, nil
}

func (o *orgServer) readJob(id string) (*jobRecord, error) {
	b, err := os.ReadFile(filepath.Join(o.jobs.dir, id, fileJobRecord))
	if err != nil {
		return nil, err
	}
	var rec jobRecord
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rec); err != nil {
		return nil, err
	}
	if rec.Schema != SchemaPackJob || rec.Job.JobID != id || jobSteps[rec.Job.Kind] == nil {
		return nil, errors.New("not a pack job record of this directory")
	}
	return &rec, nil
}

// writeJob writes the record atomically (writeFileAtomic).
func (o *orgServer) writeJob(rec *jobRecord) error {
	b, err := json.MarshalIndent(rec, "", " ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(o.jobs.dir, rec.Job.JobID, fileJobRecord), append(b, '\n'))
}

// writeFileAtomic writes data to a temporary file next to path, syncs it, renames it over path
// and syncs the directory: a reader sees the old or the new content, never a part.
func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600) // #nosec G304 -- path inside the store's jobs directory
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

// syncDir makes a rename in dir durable. Windows cannot open a directory for syncing; there the
// rename is left to the file system.
func syncDir(dir string) error {
	d, err := os.Open(dir) // #nosec G304 -- the store's jobs directory
	if err != nil {
		return nil //nolint:nilerr // best effort where directories cannot be opened (Windows)
	}
	defer func() { _ = d.Close() }()
	_ = d.Sync()
	return nil
}

func utcSecond(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// setStep records the step a job is in, and how many steps are done.
func setStep(j *PackJob, step string) {
	j.Step = step
	for i, s := range jobSteps[j.Kind] {
		if s == step {
			j.StepsDone = i
		}
	}
}

// finishRecord moves a record to a final state.
func (o *orgServer) finishRecord(rec *jobRecord, state string, now time.Time, jerr *PackJobError) {
	j := &rec.Job
	j.State = state
	f, e := utcSecond(now), utcSecond(now.Add(o.runner.limits.Retention))
	j.FinishedAt, j.ExpiresAt = &f, &e
	j.Error = jerr
	if state == JobSucceeded {
		setStep(j, "done")
	}
}

// pruneJobs deletes the jobs whose retention ended. Only the owner prunes.
func (o *orgServer) pruneJobs(recs []jobRecord) []jobRecord {
	now := o.opts.Now()
	kept := recs[:0]
	for _, rec := range recs {
		if rec.Job.ExpiresAt != nil {
			if exp, err := time.Parse(time.RFC3339, *rec.Job.ExpiresAt); err == nil && !now.Before(exp) {
				if err := os.RemoveAll(filepath.Join(o.jobs.dir, rec.Job.JobID)); err != nil {
					o.log.Error("deleting an expired pack job", "job", rec.Job.JobID, "err", err)
				} else {
					o.log.Info("expired pack job deleted", "job", rec.Job.JobID)
					continue
				}
			}
		}
		kept = append(kept, rec)
	}
	return kept
}

// expired reports whether a job's retention ended (also for a non-owner, which does not prune).
func (o *orgServer) expired(j *PackJob) bool {
	if j.ExpiresAt == nil {
		return false
	}
	exp, err := time.Parse(time.RFC3339, *j.ExpiresAt)
	return err == nil && !o.opts.Now().Before(exp)
}

// view is the job as the API shows it.
func (o *orgServer) view(rec *jobRecord) PackJob {
	j := rec.Job
	j.Steps = append([]string(nil), jobSteps[j.Kind]...)
	j.StepsTotal = len(j.Steps) - 1
	j.Wording = PackJobWording
	self := "/api/v1/packs/jobs/" + j.JobID
	j.Links = PackJobLinks{Self: self, Download: self + "/download"}
	if j.Request.Streams != nil {
		j.Request.Streams = append([]string(nil), j.Request.Streams...)
	}
	return j
}

// Problem types of the job routes and of failed jobs.
const (
	// ProblemSigningUnavailable: the server cannot sign a period pack now: no pack key configured,
	// no key history or trusted root key to check it against, the key not valid now in the key
	// history, or no time-stamping authority.
	ProblemSigningUnavailable = problemBase + "signing-unavailable"
	// ProblemJobNotFinished: the job's result is not available (not succeeded yet, or failed).
	ProblemJobNotFinished = problemBase + "job-not-finished"
	// ProblemJobFinished: a finished job cannot be cancelled.
	ProblemJobFinished = problemBase + "job-finished"
	// ProblemTooManyJobs: the organisation has as many jobs queued, running or kept as allowed.
	ProblemTooManyJobs = problemBase + "too-many-jobs"
	// ProblemIdempotencyKeyReused: the Idempotency-Key was used before by this caller for another
	// request (draft-ietf-httpapi-idempotency-key-header-09 §2.7: 422).
	ProblemIdempotencyKeyReused = problemBase + "idempotency-key-reused"
	// ProblemPreconditionFailed: If-Match does not match the current preview's entity tag.
	ProblemPreconditionFailed = problemBase + "precondition-failed"
	// ProblemUnsupportedMediaType: the request body is not application/json.
	ProblemUnsupportedMediaType = problemBase + "unsupported-media-type"
	// ProblemJobInterrupted: a job's error when the server stopped before it finished.
	ProblemJobInterrupted = problemBase + "job-interrupted"
	// ProblemJobsUnavailable: this process does not own the store's jobs directory (another
	// emserver over the same store does), or the directory cannot be written.
	ProblemJobsUnavailable = problemBase + "jobs-unavailable"
)

// packJobRequestBody is the create request as sent.
type packJobRequestBody struct {
	Kind    string   `json:"kind"`
	From    string   `json:"from"`
	To      string   `json:"to"`
	Streams []string `json:"streams"`
	RunID   string   `json:"runId"`
}

// parseJobRequest reads and normalises a create request.
func parseJobRequest(r *http.Request) (PackJobRequest, *Problem) {
	var out PackJobRequest
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != mediaJSON {
		return out, newProblem(http.StatusUnsupportedMediaType, ProblemUnsupportedMediaType, "the request body must be application/json")
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, maxJobRequestBytes+1))
	if err != nil {
		return out, badRequest("the request body could not be read")
	}
	if len(b) > maxJobRequestBytes {
		return out, badRequest(fmt.Sprintf("the request body is larger than %d bytes", maxJobRequestBytes))
	}
	var in packJobRequestBody
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		detail := "the request body is not a JSON object of the form {kind, from, to, streams} or {kind, runId}"
		if strings.Contains(err.Error(), "unknown field") {
			detail = "unknown field in the request body: " + strings.TrimPrefix(err.Error(), "json: ") + ". " + noExclusion
		}
		return out, badRequest(detail)
	}
	if dec.More() {
		return out, badRequest("the request body must hold one JSON object")
	}
	switch in.Kind {
	case JobKindPeriodPack:
		if in.RunID != "" {
			return out, badRequest("a period-pack job takes from, to and streams, not runId")
		}
		from, p := parsePeriodBound(in.From, "from")
		if p != nil {
			return out, p
		}
		to, p := parsePeriodBound(in.To, "to")
		if p != nil {
			return out, p
		}
		if !to.After(from) {
			return out, badRequest("to must be after from (both are inclusive)")
		}
		out = PackJobRequest{Kind: in.Kind, From: utcSecond(from), To: utcSecond(to)}
		if in.Streams != nil {
			seen := map[string]bool{}
			for _, st := range in.Streams {
				if st == "" || seen[st] || len(st) > maxFilterLen {
					return out, badRequest("streams is a list of distinct, non-empty stream names, as emctl bundle --streams takes them")
				}
				seen[st] = true
			}
			if len(in.Streams) == 0 {
				return out, badRequest("streams, when given, names at least one stream; leave it out for every stream")
			}
			out.Streams = append([]string(nil), in.Streams...)
			sort.Strings(out.Streams)
		}
	case JobKindRunPack:
		if in.From != "" || in.To != "" || in.Streams != nil {
			return out, badRequest("a run-pack job takes runId only")
		}
		if !runIDRE.MatchString(in.RunID) {
			return out, badRequest("runId must be run_ followed by 32 lowercase hex digits")
		}
		out = PackJobRequest{Kind: in.Kind, RunID: in.RunID}
	default:
		return out, badRequest(`kind must be "period-pack" or "run-pack"`)
	}
	return out, nil
}

// requestFingerprint is the SHA-256 of the normalised request's RFC 8785 JSON.
func requestFingerprint(req PackJobRequest) (string, error) {
	b, err := canon.Marshal(req)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// packSigning is what signs a period pack: the signer, the TSA and its shipped root, and the key
// history shipped in the pack.
type packSigning struct {
	signer  evidence.Signer
	tsa     evidence.Timestamper
	tsaRoot []byte
	history []byte
}

// packSigning returns the signing setup, or a 503 signing-unavailable problem saying why the
// server cannot sign in the publisher's name now (ADR-0024 "Where the signing key lives"). The
// key must be valid now in the key history the server verifies with (ADR-0007), as `emctl
// bundle` requires.
func (o *orgServer) packSigning(opts evidence.VerifyOptions) (*packSigning, *Problem) {
	unavailable := func(detail string) *Problem {
		return newProblem(http.StatusServiceUnavailable, ProblemSigningUnavailable, detail)
	}
	s := o.opts.PackSigner
	if s == nil {
		return nil, unavailable("this server has no pack signing key (emserver --pack-key FILE or --kms-key KEY), so it cannot generate a signed period pack. " +
			"The preview and its emctl bundle command still work, and run-pack exports need no key.")
	}
	if len(opts.KeyHistory) == 0 || len(opts.TrustedKeys) == 0 {
		return nil, unavailable("the server has no publisher key history and root key to check its pack key against (the store's keys/ or --key-history and --key); it signs nothing without them")
	}
	h, err := evidence.EvaluateKeyHistory(opts.KeyHistory, nil, opts.TSARoots)
	if err != nil {
		o.log.Error("key history does not verify; pack generation refused", "err", err)
		return nil, unavailable("the publisher key history does not verify, so the pack key cannot be checked; see the server log")
	}
	if !rootIsTrusted(h, opts.TrustedKeys) {
		return nil, unavailable("the key history's root key is not the trusted publisher key, so the pack key cannot be checked")
	}
	if err := h.ValidAt(s.KeyID(), o.opts.Now()); err != nil {
		o.log.Error("pack key cannot sign now according to the key history", "key", s.KeyID(), "err", err)
		return nil, unavailable(fmt.Sprintf("the pack key %s cannot sign now according to the publisher key history: %v", s.KeyID(), err))
	}
	out := &packSigning{signer: s, history: opts.KeyHistory, tsa: o.opts.PackTSA, tsaRoot: o.opts.PackTSARootPEM}
	if out.tsa == nil {
		keys := filepath.Join(o.store.Root, DirStoreKeys)
		if _, err := os.Stat(filepath.Join(keys, "dev-tsa-key.pem")); err != nil {
			return nil, unavailable("no time-stamping authority: give emserver --pack-tsa-url URL (or keep the store's development TSA in its keys/ directory)")
		}
		lt, err := evidence.LoadOrCreateLocalTSA(keys, o.opts.Now)
		if err != nil {
			o.log.Error("loading the store's development TSA", "err", err)
			return nil, unavailable("the store's development TSA cannot be read; see the server log")
		}
		out.tsa, out.tsaRoot = lt, lt.RootPEM
	}
	return out, nil
}

// rootIsTrusted reports whether the history's root key is one of the trusted keys.
func rootIsTrusted(h *evidence.KeyHistory, trusted []ed25519.PublicKey) bool {
	for _, k := range trusted {
		if evidence.KeyID(k) == h.Root {
			return true
		}
	}
	return false
}

// handleCreatePackJob serves POST /api/v1/packs/jobs.
func (o *orgServer) handleCreatePackJob(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	req, p := parseJobRequest(r)
	if p != nil {
		return p
	}
	key, p := idempotencyKey(r)
	if p != nil {
		return p
	}
	fp, err := requestFingerprint(req)
	if err != nil {
		return internalError()
	}
	id, _ := r.Context().Value(identityKey{}).(*identity)
	actor := PackJobActor{AuthMethod: "none"}
	if id != nil {
		actor = PackJobActor{AuthMethod: id.method, Subject: id.subject}
	}
	keyHash := ""
	if key != "" {
		// The key is scoped to the caller: another caller's key with the same text is another key.
		sum := sha256.Sum256([]byte(actor.AuthMethod + "\x00" + actor.Subject + "\x00" + key))
		keyHash = hex.EncodeToString(sum[:])
	}

	o.jobs.mu.Lock()
	defer o.jobs.mu.Unlock()
	if ok, err := o.ownJobs(true); err != nil || !ok {
		if err != nil {
			o.log.Error("taking the jobs directory", "dir", o.jobs.dir, "err", err)
		}
		return newProblem(http.StatusServiceUnavailable, ProblemJobsUnavailable,
			"this server process cannot run pack jobs for this store (another emserver process over the same store runs them, or the store's jobs directory cannot be written); see the server log")
	}
	recs, err := o.readJobs()
	if err != nil {
		o.log.Error("reading pack jobs", "err", err)
		return internalError()
	}
	recs = o.pruneJobs(recs)
	if keyHash != "" {
		for i := range recs {
			if recs[i].Extra.IdempotencyKeySHA256 != keyHash {
				continue
			}
			if recs[i].Extra.RequestSHA256 != fp {
				return newProblem(http.StatusUnprocessableEntity, ProblemIdempotencyKeyReused,
					"this Idempotency-Key was already used for a different request; use a new key for a new request")
			}
			o.log.Info("pack job create replayed (same Idempotency-Key and request)", "job", recs[i].Job.JobID)
			return o.writeJobAccepted(w, r, &recs[i])
		}
	}
	// Check the request against the verified ledger now, so a client learns at once what the job
	// would fail on.
	snap, p := o.loadSnapshot()
	if p != nil {
		return p
	}
	opts, _, p := o.verifyOptions()
	if p != nil {
		return p
	}
	switch req.Kind {
	case JobKindPeriodPack:
		from, _ := time.Parse(time.RFC3339, req.From)
		to, _ := time.Parse(time.RFC3339, req.To)
		sel, err := bundle.Select(snap.ledger, from, to, req.Streams)
		if errors.Is(err, bundle.ErrUnknownStream) {
			return badRequest(strings.TrimPrefix(err.Error(), "bundle: ") + " (" + req.To + ")")
		}
		if err != nil {
			o.log.Error("selecting period pack runs", "err", err)
			return internalError()
		}
		if len(sel.Runs) == 0 {
			return newProblem(http.StatusConflict, ProblemPackNotVerified, "there are no runs in the selected period and streams: there is nothing to pack")
		}
		if p := o.checkIfMatch(r, snap, sel, req.Streams != nil); p != nil {
			return p
		}
		if _, p := o.packSigning(opts); p != nil {
			return p
		}
	case JobKindRunPack:
		if _, ok := snap.byRun[req.RunID]; !ok {
			return notFound("the ledger records no run " + req.RunID)
		}
		if r.Header.Get("If-Match") != "" {
			return badRequest("If-Match applies to period-pack jobs only (the preview's ETag)")
		}
	}
	active := 0
	for _, rec := range recs {
		if rec.Job.State == JobQueued || rec.Job.State == JobRunning {
			active++
		}
	}
	lim := o.runner.limits
	if active >= lim.MaxActive || len(recs) >= lim.MaxStored {
		w.Header().Set("Retry-After", "60")
		return newProblem(http.StatusTooManyRequests, ProblemTooManyJobs, fmt.Sprintf(
			"this organisation has %d jobs queued or running (at most %d) and %d kept (at most %d); wait for one to finish, cancel one, or wait for old ones to expire",
			active, lim.MaxActive, len(recs), lim.MaxStored))
	}
	now := o.opts.Now()
	jobID := newJobID()
	rec := &jobRecord{Schema: SchemaPackJob, Extra: jobRecordExtra{IdempotencyKeySHA256: keyHash, RequestSHA256: fp},
		Job: PackJob{JobID: jobID, Kind: req.Kind, State: JobQueued, CreatedAt: utcSecond(now), CreatedBy: actor, Request: req}}
	setStep(&rec.Job, "queued")
	if err := os.MkdirAll(filepath.Join(o.jobs.dir, jobID), 0o700); err != nil {
		o.log.Error("creating a pack job directory", "err", err)
		return newProblem(http.StatusServiceUnavailable, ProblemJobsUnavailable, "the store's jobs directory cannot be written; see the server log")
	}
	if err := o.writeJob(rec); err != nil {
		_ = os.RemoveAll(filepath.Join(o.jobs.dir, jobID))
		o.log.Error("writing a pack job record", "err", err)
		return newProblem(http.StatusServiceUnavailable, ProblemJobsUnavailable, "the store's jobs directory cannot be written; see the server log")
	}
	if !o.startJob(jobID) {
		o.finishRecord(rec, JobFailed, now, &PackJobError{Type: ProblemJobInterrupted, Detail: "the server is stopping; the job was not started"})
		_ = o.writeJob(rec)
		return newProblem(http.StatusServiceUnavailable, ProblemJobsUnavailable, "the server is stopping; try again when it is back")
	}
	o.log.Info("pack job created", "job", jobID, "kind", req.Kind, "subject", actor.Subject)
	return o.writeJobAccepted(w, r, rec)
}

// writeJobAccepted answers a create (or its replay): 202, Location, the job.
func (o *orgServer) writeJobAccepted(w http.ResponseWriter, r *http.Request, rec *jobRecord) *Problem {
	if a := auditFrom(r.Context()); a != nil {
		// The new job's ID is server-made, so it may be recorded (ADR-0021 records no request body).
		a.resources = map[string]string{"jobId": rec.Job.JobID}
	}
	v := o.view(rec)
	b, err := json.Marshal(v)
	if err != nil {
		return internalError()
	}
	h := w.Header()
	h.Set("Location", v.Links.Self)
	h.Set("Content-Type", mediaJSON)
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write(append(b, '\n'))
	return nil
}

// checkIfMatch compares an If-Match header with the entity tag the preview of the same selection
// has now (RFC 9110 §13.1.1: strong comparison; "*" matches any current representation). A
// mismatch is 412: the ledger moved since the person looked at the preview they approved.
func (o *orgServer) checkIfMatch(r *http.Request, snap *snapshot, sel *bundle.Selection, requested bool) *Problem {
	vals := r.Header.Values("If-Match")
	if len(vals) == 0 {
		return nil
	}
	all, err := bundle.Select(snap.ledger, sel.From, sel.To, nil)
	if err != nil {
		return internalError()
	}
	b, err := json.Marshal(o.packPreview(snap, sel, all.Streams, requested))
	if err != nil {
		return internalError()
	}
	etag := etagOf(append(b, '\n'))
	for _, line := range vals {
		for _, t := range strings.Split(line, ",") {
			t = strings.TrimSpace(t)
			if t == "*" || t == etag { // weak tags never match (strong comparison)
				return nil
			}
		}
	}
	return newProblem(http.StatusPreconditionFailed, ProblemPreconditionFailed,
		"the preview has changed since the ETag in If-Match was issued (the ledger moved); look at the preview again and generate from it")
}

// jobFromPath loads the job the path names, or a problem.
func (o *orgServer) jobFromPath(r *http.Request) (*jobRecord, *Problem) {
	id := r.PathValue("jobId")
	if !jobIDRE.MatchString(id) {
		return nil, badRequest("job IDs have the form job_ followed by 24 lowercase hex digits")
	}
	rec, err := o.readJob(id)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, notFound("no such job (it may have expired)")
	}
	if err != nil {
		o.log.Error("reading a pack job record", "job", id, "err", err)
		return nil, internalError()
	}
	if o.expired(&rec.Job) {
		return nil, notFound("no such job (it expired)")
	}
	return rec, nil
}

// handlePackJob serves GET /api/v1/packs/jobs/{jobId}.
func (o *orgServer) handlePackJob(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	o.jobs.mu.Lock()
	rec, p := o.jobFromPath(r)
	o.jobs.mu.Unlock()
	if p != nil {
		return p
	}
	return writeJSON(w, o.view(rec))
}

// handleCancelPackJob serves DELETE /api/v1/packs/jobs/{jobId}: a queued or running job becomes
// cancelled at once (its result, if it was being written, is discarded); a finished job is 409.
// Cancelling a cancelled job again answers the same.
func (o *orgServer) handleCancelPackJob(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	o.jobs.mu.Lock()
	defer o.jobs.mu.Unlock()
	rec, p := o.jobFromPath(r)
	if p != nil {
		return p
	}
	switch rec.Job.State {
	case JobCancelled:
		return writeJSON(w, o.view(rec))
	case JobSucceeded, JobFailed:
		return newProblem(http.StatusConflict, ProblemJobFinished, "the job has already finished ("+rec.Job.State+"); it is deleted when its retention ends")
	}
	if ok, err := o.ownJobs(false); err != nil || !ok {
		return newProblem(http.StatusServiceUnavailable, ProblemJobsUnavailable,
			"this server process does not run this store's jobs (another emserver process over the same store does); cancel it there")
	}
	o.finishRecord(rec, JobCancelled, o.opts.Now(), nil)
	if err := o.writeJob(rec); err != nil {
		o.log.Error("writing a cancelled pack job", "job", rec.Job.JobID, "err", err)
		return internalError()
	}
	o.runner.cancel(o.id, rec.Job.JobID)
	o.log.Info("pack job cancelled", "job", rec.Job.JobID)
	return writeJSON(w, o.view(rec))
}

// handlePackJobDownload serves GET /api/v1/packs/jobs/{jobId}/download: the result file, with the
// same ETag and Repr-Digest as every download. The file's SHA-256 must still be the one recorded
// when it was written; otherwise nothing is served.
func (o *orgServer) handlePackJobDownload(w http.ResponseWriter, r *http.Request) *Problem {
	if _, p := query(r); p != nil {
		return p
	}
	o.jobs.mu.Lock()
	rec, p := o.jobFromPath(r)
	o.jobs.mu.Unlock()
	if p != nil {
		return p
	}
	if rec.Job.State != JobSucceeded || rec.Job.Result == nil {
		return newProblem(http.StatusConflict, ProblemJobNotFinished, "the job has no result to download (state: "+rec.Job.State+")")
	}
	release, p := o.acquire(r)
	if p != nil {
		return p
	}
	defer release()
	res := rec.Job.Result
	f, err := os.Open(filepath.Join(o.jobs.dir, rec.Job.JobID, filepath.Base(res.Filename))) // #nosec G304 -- name from our own record, base name only
	if err != nil {
		o.log.Error("opening a pack job result", "job", rec.Job.JobID, "err", err)
		return newProblem(http.StatusConflict, ProblemPackNotVerified, "the job's result file is missing from the store")
	}
	defer func() { _ = f.Close() }()
	body, err := io.ReadAll(io.LimitReader(f, o.runner.limits.MaxBytes+1))
	if err != nil {
		return internalError()
	}
	sum := sha256.Sum256(body)
	if hex.EncodeToString(sum[:]) != res.SHA256 || int64(len(body)) != res.Bytes {
		o.log.Error("pack job result changed on disk since it was written; not served", "job", rec.Job.JobID)
		return newProblem(http.StatusConflict, ProblemPackNotVerified, "the stored result no longer has the SHA-256 recorded when it was written; it is not served")
	}
	return writeDownload(w, r, mediaZip, res.Filename, body)
}

// startJob runs a job in the worker pool. false when the server is stopping.
func (o *orgServer) startJob(jobID string) bool {
	rn := o.runner
	rn.mu.Lock()
	defer rn.mu.Unlock()
	if rn.closed {
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	aj := &activeJob{cancel: cancel}
	rn.active[o.id+"/"+jobID] = aj
	rn.wg.Add(1)
	go func() {
		defer rn.wg.Done()
		defer func() {
			rn.mu.Lock()
			delete(rn.active, o.id+"/"+jobID)
			rn.mu.Unlock()
			cancel()
		}()
		o.runJob(ctx, jobID, aj)
	}()
	return true
}

// cancel cancels an active job (DELETE).
func (rn *jobRunner) cancel(org, jobID string) {
	rn.mu.Lock()
	defer rn.mu.Unlock()
	if aj := rn.active[org+"/"+jobID]; aj != nil {
		aj.cancelled = true
		aj.cancel()
	}
}

// close stops accepting jobs, cancels the active ones and waits for them (or ctx).
func (rn *jobRunner) close(ctx context.Context) error {
	rn.mu.Lock()
	rn.closed = true
	for _, aj := range rn.active {
		aj.cancel()
	}
	rn.mu.Unlock()
	done := make(chan struct{})
	go func() { rn.wg.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// jobFailure is a failed job's error.
type jobFailure struct{ PackJobError }

func (e *jobFailure) Error() string { return e.Detail }

func failJob(typ, detail string) error { return &jobFailure{PackJobError{Type: typ, Detail: detail}} }

// updateJob applies f to the stored record under the lock, unless the job already finished
// (cancelled by DELETE). It returns false when the job finished.
func (o *orgServer) updateJob(jobID string, f func(*jobRecord)) bool {
	o.jobs.mu.Lock()
	defer o.jobs.mu.Unlock()
	rec, err := o.readJob(jobID)
	if err != nil {
		o.log.Error("reading a pack job record", "job", jobID, "err", err)
		return false
	}
	if rec.Job.State != JobQueued && rec.Job.State != JobRunning {
		return false
	}
	f(rec)
	if err := o.writeJob(rec); err != nil {
		o.log.Error("writing a pack job record", "job", jobID, "err", err)
		return false
	}
	return true
}

// runJob waits for a worker, builds the result and records the outcome.
func (o *orgServer) runJob(ctx context.Context, jobID string, aj *activeJob) {
	dir := filepath.Join(o.jobs.dir, jobID)
	cleanup := func() {
		_ = os.RemoveAll(filepath.Join(dir, dirJobWork))
		_ = os.Remove(filepath.Join(dir, fileResultTmp))
	}
	stopped := func() {
		cleanup()
		o.runner.mu.Lock()
		byUser := aj.cancelled
		o.runner.mu.Unlock()
		if byUser {
			return // DELETE already recorded the cancellation
		}
		o.updateJob(jobID, func(rec *jobRecord) {
			o.finishRecord(rec, JobFailed, o.opts.Now(), &PackJobError{Type: ProblemJobInterrupted,
				Detail: "the server stopped before the job finished; nothing was produced. Create a new job."})
		})
	}
	select {
	case o.runner.sem <- struct{}{}:
		defer func() { <-o.runner.sem }()
	case <-ctx.Done():
		stopped()
		return
	}
	var req PackJobRequest
	var createdAt time.Time
	if !o.updateJob(jobID, func(rec *jobRecord) {
		rec.Job.State = JobRunning
		st := utcSecond(o.opts.Now())
		rec.Job.StartedAt = &st
		setStep(&rec.Job, "checking")
		req = rec.Job.Request
		createdAt, _ = time.Parse(time.RFC3339, rec.Job.CreatedAt)
	}) {
		cleanup()
		return
	}
	step := func(name string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		o.updateJob(jobID, func(rec *jobRecord) { setStep(&rec.Job, name) })
		return nil
	}
	var res *PackJobResult
	var err error
	switch req.Kind {
	case JobKindPeriodPack:
		res, err = o.buildPeriodPack(ctx, jobID, req, createdAt, step)
	case JobKindRunPack:
		res, err = o.buildRunPack(ctx, jobID, req, step)
	default:
		err = failJob(ProblemInternal, "unknown job kind")
	}
	if ctx.Err() != nil {
		stopped()
		return
	}
	if err != nil {
		cleanup()
		var jf *jobFailure
		jerr := &PackJobError{Type: ProblemInternal, Detail: "internal error; see the server log"}
		if errors.As(err, &jf) {
			jerr = &jf.PackJobError
		} else {
			o.log.Error("pack job failed", "job", jobID, "err", err)
		}
		o.updateJob(jobID, func(rec *jobRecord) { o.finishRecord(rec, JobFailed, o.opts.Now(), jerr) })
		o.log.Info("pack job failed", "job", jobID, "type", jerr.Type, "detail", jerr.Detail)
		return
	}
	// Publish the result: rename the synced temporary file to its name, then record success, both
	// under the records lock so a DELETE in between wins (and the file is removed).
	ok := o.updateJob(jobID, func(rec *jobRecord) {
		final := filepath.Join(dir, res.Filename)
		if err := os.Rename(filepath.Join(dir, fileResultTmp), final); err != nil {
			o.log.Error("publishing a pack job result", "job", jobID, "err", err)
			o.finishRecord(rec, JobFailed, o.opts.Now(), &PackJobError{Type: ProblemInternal, Detail: "the result could not be written; see the server log"})
			return
		}
		_ = syncDir(dir)
		rec.Job.Result = res
		o.finishRecord(rec, JobSucceeded, o.opts.Now(), nil)
	})
	if !ok {
		cleanup()
		_ = os.Remove(filepath.Join(dir, res.Filename))
		return
	}
	o.log.Info("pack job succeeded", "job", jobID, "file", res.Filename, "bytes", res.Bytes, "sha256", res.SHA256)
}

// treeBytes is the total size of the regular files under dir.
func treeBytes(dir string) (int64, error) {
	var n int64
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			fi, err := d.Info()
			if err != nil {
				return err
			}
			n += fi.Size()
		}
		return nil
	})
	return n, err
}

// writeResult writes the result bytes to the job's temporary result file and syncs it.
func (o *orgServer) writeResult(jobID string, body []byte) error {
	p := filepath.Join(o.jobs.dir, jobID, fileResultTmp)
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600) // #nosec G304 -- inside the store's jobs directory
	if err != nil {
		return err
	}
	if _, err := f.Write(body); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func tooLarge(limit int64) error {
	return failJob(ProblemPackTooLarge, fmt.Sprintf(
		"the result would be larger than this server's limit for generated packs (%d bytes, emserver --pack-max-bytes); "+
			"narrow the period or the streams, or build it with emctl bundle on the machine that holds the key", limit))
}

// buildPeriodPack builds, signs, archives and verifies a period Validation Evidence Pack.
func (o *orgServer) buildPeriodPack(ctx context.Context, jobID string, req PackJobRequest, createdAt time.Time, step func(string) error) (*PackJobResult, error) {
	limit := o.runner.limits.MaxBytes
	opts, _, p := o.verifyOptions()
	if p != nil {
		return nil, failJob(p.Type, p.Detail)
	}
	sg, p := o.packSigning(opts)
	if p != nil {
		return nil, failJob(p.Type, p.Detail)
	}
	snap, p := o.loadSnapshot()
	if p != nil {
		return nil, failJob(p.Type, p.Detail)
	}
	from, _ := time.Parse(time.RFC3339, req.From)
	to, _ := time.Parse(time.RFC3339, req.To)
	sel, err := bundle.Select(snap.ledger, from, to, req.Streams)
	if err != nil {
		return nil, failJob(ProblemBadRequest, strings.TrimPrefix(err.Error(), "bundle: "))
	}
	// Size before copying anything: the run packs and the ledger.
	total := int64(0)
	for _, run := range sel.Runs {
		n, err := treeBytes(o.store.RunDir(run.RunID))
		if err != nil {
			return nil, failJob(ProblemPackNotVerified, fmt.Sprintf("the pack of run %s cannot be read from the store: every run of the period must be available", run.RunID))
		}
		if total += n; total > limit {
			return nil, tooLarge(limit)
		}
	}
	if err := step("building"); err != nil {
		return nil, err
	}
	work := filepath.Join(o.jobs.dir, jobID, dirJobWork)
	_ = os.RemoveAll(work)
	if err := os.MkdirAll(work, 0o700); err != nil {
		return nil, err
	}
	packDir := filepath.Join(work, "pack")
	bundleID := bundleIDFor(jobID)
	idx, err := bundle.Build(ctx, bundle.BuildInput{Store: o.store, From: from, To: to, Streams: req.Streams, OutDir: packDir,
		Signer: sg.signer, TSA: sg.tsa, TSARootPEM: sg.tsaRoot, KeyHistory: sg.history, Now: createdAt, BundleID: bundleID})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		o.log.Error("building a period pack", "job", jobID, "err", err)
		return nil, failJob(ProblemSigningUnavailable, "the pack could not be built, signed or time-stamped: "+strings.TrimPrefix(err.Error(), "bundle: "))
	}
	if err := step("archiving"); err != nil {
		return nil, err
	}
	files, err := readTree(packDir, limit, bundle.PathAllowed)
	if errors.Is(err, errPackTooLarge) {
		return nil, tooLarge(limit)
	}
	if err != nil {
		return nil, err
	}
	body, err := packZip(bundleID, files)
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, tooLarge(limit)
	}
	_ = os.RemoveAll(work)
	if err := step("verifying"); err != nil {
		return nil, err
	}
	// Verify the archive itself, as emverify reads it, with this server's trust inputs: the bytes
	// served are exactly the bytes that verified. A pack that does not verify is never published.
	zp, err := packzip.Read(bytes.NewReader(body), int64(len(body)), packzip.Limits{})
	if err != nil {
		return nil, fmt.Errorf("reading back the generated archive: %w", err)
	}
	rep := bundle.VerifyFS(zp.FS, opts)
	if !rep.OK {
		var failed []string
		for _, c := range rep.Checks {
			if !c.OK {
				failed = append(failed, c.ID+" "+c.Title)
			}
		}
		o.log.Error("generated period pack does not verify; not published", "job", jobID, "failed", strings.Join(failed, "; "))
		return nil, failJob(ProblemPackNotVerified, "the generated pack does not verify with this server's trust inputs (failed: "+strings.Join(failed, "; ")+"); nothing was published")
	}
	if err := o.writeResult(jobID, body); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(body)
	keyID := sg.signer.KeyID()
	filename := bundleID + ".zip"
	return &PackJobResult{Filename: filename, Bytes: int64(len(body)), SHA256: hex.EncodeToString(sum[:]),
		Download: "/api/v1/packs/jobs/" + jobID + "/download", BundleID: &bundleID, Runs: len(idx.Runs), SigningKeyID: &keyID,
		Verify: verifyCommand(filename)}, nil
}

// buildRunPack archives one run's evidence pack, under the same gate as GET .../pack.
func (o *orgServer) buildRunPack(_ context.Context, jobID string, req PackJobRequest, step func(string) error) (*PackJobResult, error) {
	limit := o.runner.limits.MaxBytes
	snap, p := o.loadSnapshot()
	if p != nil {
		return nil, failJob(p.Type, p.Detail)
	}
	run, ok := snap.byRun[req.RunID]
	if !ok {
		return nil, failJob(ProblemNotFound, "the ledger records no run "+req.RunID)
	}
	opts, _, p := o.verifyOptions()
	if p != nil {
		return nil, failJob(p.Type, p.Detail)
	}
	if err := step("reading"); err != nil {
		return nil, err
	}
	files, err := readPack(o.store.RunDir(run.RunID), limit)
	var refusal *packRefusal
	switch {
	case errors.As(err, &refusal):
		return nil, failJob(ProblemPackNotVerified, refusal.detail)
	case errors.Is(err, errPackTooLarge):
		return nil, tooLarge(limit)
	case err != nil:
		return nil, err
	}
	manifestOK := false
	for _, f := range files {
		if f.name == evidence.FileManifest {
			sum := sha256.Sum256(f.data)
			manifestOK = hex.EncodeToString(sum[:]) == run.ManifestSHA256
		}
	}
	if !manifestOK {
		return nil, failJob(ProblemPackNotVerified, "the pack's manifest.json does not match the manifest hash recorded in the ledger")
	}
	if err := step("verifying"); err != nil {
		return nil, err
	}
	rep, err := verifySnapshot(files, opts)
	if err != nil {
		return nil, err
	}
	if !rep.OK {
		return nil, failJob(ProblemPackNotVerified, "only a pack that verifies is exported; GET /api/v1/runs/"+run.RunID+" lists the failing checks")
	}
	if err := step("archiving"); err != nil {
		return nil, err
	}
	body, err := packZip(run.RunID, files)
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, tooLarge(limit)
	}
	if err := o.writeResult(jobID, body); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(body)
	runID := run.RunID
	filename := run.RunID + ".zip"
	return &PackJobResult{Filename: filename, Bytes: int64(len(body)), SHA256: hex.EncodeToString(sum[:]),
		Download: "/api/v1/packs/jobs/" + jobID + "/download", RunID: &runID, Runs: 1, Verify: verifyCommand(filename)}, nil
}

// verifyCommand is the exact emverify command for a downloaded result, with the two trust inputs
// as variables (obtained independently of the server and the pack).
func verifyCommand(filename string) PackJobVerify {
	return PackJobVerify{
		Command:   `emverify --key "$EM_PUBLISHER_KEY" --tsa-root "$EM_TSA_ROOT" ` + shellArg(filename),
		Variables: []PackVariable{packVariables[2], packVariables[3]},
		Note: "Run it in the directory you saved the download to; emverify reads the ZIP as it is and needs no network. " +
			"Exit status 0 means every check passed. Obtain the publisher key and the TSA root independently of this server.",
	}
}
