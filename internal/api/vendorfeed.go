package api

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/watch"
)

// Vendor feed (F-FEED-03, FR-FEED-03): a PRODUCT PREVIEW. Per-issue detail for a collection-tool
// vendor: the drift signature and rule, every transition, the runs around it, the affected items
// before and after, the reproduction fixture, and each run's signed manifest. It is computed from
// the verified ledger and packs on every request (no publication delay, unlike the public
// changelog), and it is answered only when the server is started with --vendor-feed and the
// caller has the permission feed:vendor. Built and tested over simulator data only.

// VendorFeedSchema names the vendor feed's JSON shape. "v0" because it is a preview: fields may
// change without a version bump until the feed leaves preview (docs/architecture/FEEDS.md).
const VendorFeedSchema = "https://evidencemesh.io/schemas/vendor-feed/v0"

// VendorFeedNotice is the fixed notice at the top of every vendor feed response.
const VendorFeedNotice = "Product preview (PRD F-FEED-03): fields may change without notice. Test results from " +
	"EvidenceMesh's own test runs against seeded fixtures; drift detected means a reconciliation rule's result " +
	"changed between runs. It is not a statement about any provider or tool."

const (
	vendorFeedDefaultLimit = 10
	vendorFeedMaxLimit     = 50
	// maxEnvelopeBytes caps manifest.dsse.json read for the feed.
	maxEnvelopeBytes = 4 << 20
)

// providerParam is the form of a provider name in a stream (the part before the first "/").
var providerParam = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// VendorFeed is GET /api/v1/vendor-feed.json.
type VendorFeed struct {
	Schema  string      `json:"schema"`
	Preview bool        `json:"preview"` // always true while the feed is a preview
	Notice  string      `json:"notice"`
	Ledger  LedgerState `json:"ledger"`
	// Provider is the provider filter ("" = every provider).
	Provider string `json:"provider"`
	// IncludesSuspected is true when the caller opted in to suspected issues (suspected=true).
	IncludesSuspected bool             `json:"includesSuspected"`
	Items             []VendorFeedItem `json:"items"`
	// ItemsOmitted counts the issues that matched but are beyond the limit.
	ItemsOmitted int `json:"itemsOmitted"`
}

// VendorFeedItem is one drift issue with everything a vendor needs to reproduce it.
type VendorFeedItem struct {
	Provider     string       `json:"provider"`
	EvidenceType string       `json:"evidenceType"`
	Issue        DriftIssue   `json:"issue"` // stream, signature, rule, status, runs
	Rule         *RuleInfo    `json:"rule"`
	FirstSeenAt  string       `json:"firstSeenAt"`
	OpenSince    *string      `json:"openSince"`
	ResolvedAt   *string      `json:"resolvedAt"`
	Events       []DriftEvent `json:"events"`
	Baseline     *IssueRun    `json:"baseline"`
	FirstSeenRun IssueRun     `json:"firstSeenRun"`
	LastSeenRun  IssueRun     `json:"lastSeenRun"`
	// Items are the affected items, before (baseline run) and after (first run that saw the issue):
	// the canonical records from the verified packs and the recorded request of each.
	Items         []AffectedItem     `json:"items"`
	ItemsOmitted  int                `json:"itemsOmitted"`
	Configuration IssueConfiguration `json:"configuration"`
	ChangeLinks   IssueChangeLinks   `json:"changeLinks"`
	// Reproduction is what to seed and run to reproduce the issue, from the first run's verified pack.
	Reproduction *VendorReproduction `json:"reproduction"`
	// Manifests are the signed manifests of the baseline, first-seen and last-seen runs.
	Manifests []VendorManifest `json:"manifests"`
	// Link is the issue's page in the web app; empty unless the server has --public-url and the web app.
	Link string `json:"link,omitempty"`
}

// VendorReproduction is the reproduction fixture of an issue: the fixture set and recipe the first
// run used, and the expected (ground-truth) record of each affected fixture item.
type VendorReproduction struct {
	RunID           string              `json:"runId"`
	Fixture         evidence.FixtureRef `json:"fixture"`
	Recipe          provider.Recipe     `json:"recipe"`
	GroundTruthRoot string              `json:"groundTruthRoot"`
	Expected        []VendorExpected    `json:"expected"`
}

// VendorExpected is one affected fixture item as seeded.
type VendorExpected struct {
	Key    string      `json:"key"`
	Record *model.Item `json:"record"` // null when the ground truth has no such key
}

// VendorManifest is one run's signed manifest.
type VendorManifest struct {
	Role           string `json:"role"` // baseline, firstSeen or lastSeen
	RunID          string `json:"runId"`
	ManifestSHA256 string `json:"manifestSha256"` // as the ledger records it
	// Envelope is the pack's manifest.dsse.json (DSSE, Ed25519) whose payload is manifest.json;
	// null when the pack does not verify on this request (see the run's pack state).
	Envelope json.RawMessage `json:"envelope"`
}

func (s *orgServer) handleVendorFeed(w http.ResponseWriter, r *http.Request) *Problem {
	if !s.opts.VendorFeed {
		if _, p := query(r); p != nil {
			return p
		}
		return notFound("the vendor feed is not enabled on this server (emserver --vendor-feed)")
	}
	q, p := query(r, "provider", "suspected", "limit")
	if p != nil {
		return p
	}
	prov := q.Get("provider")
	if _, given := q["provider"]; given && !providerParam.MatchString(prov) {
		return badRequest("provider must be a provider name such as m365, gmail or slack")
	}
	suspected := false
	switch v := q.Get("suspected"); v {
	case "", "false":
	case "true":
		suspected = true
	default:
		return badRequest("suspected must be true or false")
	}
	limit := vendorFeedDefaultLimit
	if v, given := q["limit"]; given {
		n, err := strconv.Atoi(v[0])
		if err != nil || n < 1 || n > vendorFeedMaxLimit || strconv.Itoa(n) != v[0] {
			return badRequest("limit must be an integer from 1 to " + strconv.Itoa(vendorFeedMaxLimit))
		}
		limit = n
	}
	snap, p := s.loadSnapshot()
	if p != nil {
		return p
	}
	type cand struct {
		issue DriftIssue
		at    string
	}
	var cands []cand
	for _, is := range snap.issues {
		if prov != "" && providerOfStream(is.Stream) != prov {
			continue
		}
		if is.Status == string(drift.Suspected) && !suspected {
			continue
		}
		last, ok := snap.byRun[is.LastSeen]
		if !ok {
			s.log.Error("drift issue names a run the ledger does not hold", "stream", is.Stream, "signature", is.Signature)
			return internalError()
		}
		cands = append(cands, cand{is, last.At})
	}
	// Newest activity first; ties by stream, then signature, so the order is stable.
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].at != cands[j].at {
			return cands[i].at > cands[j].at
		}
		if cands[i].issue.Stream != cands[j].issue.Stream {
			return cands[i].issue.Stream < cands[j].issue.Stream
		}
		return cands[i].issue.Signature < cands[j].issue.Signature
	})
	out := VendorFeed{Schema: VendorFeedSchema, Preview: true, Notice: VendorFeedNotice, Ledger: snap.state, Provider: prov,
		IncludesSuspected: suspected, Items: []VendorFeedItem{}}
	if len(cands) > limit {
		out.ItemsOmitted = len(cands) - limit
		cands = cands[:limit]
	}
	if len(cands) > 0 {
		opts, _, p := s.verifyOptions()
		if p != nil {
			return p
		}
		release, p := s.acquire(r)
		if p != nil {
			return p
		}
		defer release()
		load := s.packLoader(opts)
		for _, c := range cands {
			d, ok := s.issueDetail(snap, c.issue, load)
			if !ok {
				return internalError()
			}
			out.Items = append(out.Items, s.vendorItem(snap, d, load))
		}
	}
	return writeJSONTagged(w, r, out)
}

// vendorItem adds the reproduction fixture, the signed manifests and the web app link to an
// issue detail.
func (s *orgServer) vendorItem(snap *snapshot, d DriftIssueDetail, load func(RunSummary) *issuePack) VendorFeedItem {
	prov, et, _ := strings.Cut(d.Issue.Stream, "/")
	et, _, _ = strings.Cut(et, "/")
	it := VendorFeedItem{Provider: prov, EvidenceType: et, Issue: d.Issue, Rule: d.Rule, FirstSeenAt: d.FirstSeenAt,
		OpenSince: d.OpenSince, ResolvedAt: d.ResolvedAt, Events: d.Events, Baseline: d.Baseline, FirstSeenRun: d.FirstSeenRun,
		LastSeenRun: d.LastSeenRun, Items: d.Items, ItemsOmitted: d.ItemsOmitted, Configuration: d.Config, ChangeLinks: d.ChangeLinks,
		Manifests: []VendorManifest{}}
	first := snap.byRun[d.Issue.FirstSeen]
	if pk := load(first); pk.ok() {
		rep := &VendorReproduction{RunID: first.RunID, Fixture: pk.man.Fixture, Recipe: pk.man.Recipe,
			GroundTruthRoot: pk.man.GroundTruthRoot, Expected: []VendorExpected{}}
		seen := map[string]bool{}
		for _, ai := range d.Items {
			if ai.Key == "" || seen[ai.Key] {
				continue
			}
			seen[ai.Key] = true
			rep.Expected = append(rep.Expected, VendorExpected{Key: ai.Key, Record: expectedItem(pk.gt, ai.Key)})
		}
		it.Reproduction = rep
	}
	add := func(role string, run IssueRun) {
		sum := snap.byRun[run.RunID]
		m := VendorManifest{Role: role, RunID: run.RunID, ManifestSHA256: sum.ManifestSHA256}
		if run.Pack.State == packVerified {
			env, err := readSignedManifest(filepath.Join(s.store.RunDir(run.RunID), evidence.FileManifestEnvelope), sum.ManifestSHA256)
			if err != nil {
				s.log.Error("reading the signed manifest of a verified pack", "run", run.RunID, "err", err)
			} else {
				m.Envelope = env
			}
		}
		it.Manifests = append(it.Manifests, m)
	}
	if d.Baseline != nil {
		add("baseline", *d.Baseline)
	}
	add("firstSeen", d.FirstSeenRun)
	if d.LastSeenRun.RunID != d.FirstSeenRun.RunID {
		add("lastSeen", d.LastSeenRun)
	}
	if s.opts.PublicURL != "" && s.opts.SPA != nil {
		it.Link = watch.AppIssueLink(s.opts.PublicURL, d.Issue.Stream, d.Issue.Signature)
	}
	return it
}

// readSignedManifest reads a DSSE envelope and returns it only when its payload's SHA-256 is the
// manifest hash the ledger records (so the envelope sent is the one of the verified manifest).
func readSignedManifest(path, wantManifestSHA256 string) (json.RawMessage, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxEnvelopeBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxEnvelopeBytes {
		return nil, errors.New("envelope is larger than the server's limit")
	}
	var env evidence.Envelope
	if err := json.Unmarshal(b, &env); err != nil {
		return nil, err
	}
	payload, err := base64.StdEncoding.DecodeString(env.Payload)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	if hex.EncodeToString(sum[:]) != wantManifestSHA256 {
		return nil, errors.New("envelope payload does not match the ledger's manifest hash")
	}
	return json.RawMessage(b), nil
}

func providerOfStream(stream string) string {
	p, _, _ := strings.Cut(stream, "/")
	return p
}
