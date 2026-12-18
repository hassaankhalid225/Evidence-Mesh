// Package watch is the change watcher (M6, PRD F-WAT). It polls the providers' official change
// publications (changelog feeds and machine-readable API descriptions), records what is new in a
// hash-chained change log, flags spec changes that can alter collection results as drift
// candidates, and suggests links between change entries and observed drift.
//
// It never decides that a change caused a drift: suggestions are rule-based and labelled as
// machine suggestions, and a link is recorded only with a named person and a rationale
// (FR-WAT-04, ground rule 5).
package watch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/hassaankhalid225/evidence-mesh/internal/filelock"
)

// Source kinds.
const (
	KindFeed     = "feed"      // RSS 2.0 or Atom 1.0
	KindJSONSpec = "json-spec" // a JSON API description, e.g. a Google Discovery document
	KindCSDL     = "csdl"      // an OData CSDL XML document, e.g. Microsoft Graph $metadata
	// KindOpenAPI is an OpenAPI 3 document in YAML or JSON, e.g. the Microsoft Graph description in
	// the microsoftgraph/msgraph-metadata repository. Only its focus parts are diffed value by
	// value; every other path item and component is diffed by hash (FlattenOpenAPI).
	KindOpenAPI = "openapi"
)

// Source is one change publication to poll.
type Source struct {
	ID string `yaml:"id" json:"id"`
	// Providers are the connector names (sim, m365, gmail, slack, …) the source is about; used for
	// link suggestions.
	Providers []string `yaml:"providers" json:"providers"`
	Kind      string   `yaml:"kind" json:"kind"`
	URL       string   `yaml:"url" json:"url"`
	// Citation is where the source was found and verified (research reference), shown in reports.
	Citation string `yaml:"citation" json:"citation,omitempty"`
	// Focus (spec sources only) limits the candidate rules to diffs whose path contains one of
	// these strings, e.g. "Schema[microsoft.graph].EntityType[message]". Every diff is still
	// recorded; focused ones are listed first. Empty: the whole document is in focus.
	Focus []string `yaml:"focus" json:"focus,omitempty"`
}

// SourcesFile is the YAML list of sources.
type SourcesFile struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Sources    []Source
}

var sourceIDRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// LoadSources reads and validates a sources file.
func LoadSources(path string) ([]Source, error) {
	b, err := os.ReadFile(path) // #nosec G304 -- operator-chosen file
	if err != nil {
		return nil, err
	}
	var f struct {
		APIVersion string `yaml:"apiVersion"`
		Kind       string `yaml:"kind"`
		Spec       struct {
			Sources []Source `yaml:"sources"`
		} `yaml:"spec"`
	}
	dec := yaml.NewDecoder(strings.NewReader(string(b)))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("watch: %s: %w", path, err)
	}
	if f.APIVersion != "evidencemesh.io/v1" || f.Kind != "WatchSources" {
		return nil, fmt.Errorf("watch: %s: want apiVersion evidencemesh.io/v1, kind WatchSources", path)
	}
	seen := map[string]bool{}
	for _, s := range f.Spec.Sources {
		if !sourceIDRE.MatchString(s.ID) || seen[s.ID] {
			return nil, fmt.Errorf("watch: source id %q is invalid or repeated", s.ID)
		}
		seen[s.ID] = true
		if s.Kind != KindFeed && s.Kind != KindJSONSpec && s.Kind != KindCSDL && s.Kind != KindOpenAPI {
			return nil, fmt.Errorf("watch: source %s: unknown kind %q", s.ID, s.Kind)
		}
		if err := checkURL(s.URL); err != nil {
			return nil, fmt.Errorf("watch: source %s: %w", s.ID, err)
		}
		if len(s.Providers) == 0 {
			return nil, fmt.Errorf("watch: source %s names no provider", s.ID)
		}
		if len(s.Focus) > 0 && s.Kind == KindFeed {
			return nil, fmt.Errorf("watch: source %s: focus applies to spec sources only", s.ID)
		}
		for _, f := range s.Focus {
			if strings.TrimSpace(f) == "" {
				return nil, fmt.Errorf("watch: source %s: empty focus entry", s.ID)
			}
		}
	}
	return f.Spec.Sources, nil
}

func checkURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New("URL is not absolute")
	}
	loop := false
	if ip := net.ParseIP(u.Hostname()); ip != nil && ip.IsLoopback() || u.Hostname() == "localhost" {
		loop = true
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !loop) {
		return errors.New("URL must use https (plain http only to a loopback host)")
	}
	if u.User != nil {
		return errors.New("URL must not carry user info")
	}
	return nil
}

// Change kinds.
const (
	ChangeFeedItem = "feed-item"
	ChangeSpecDiff = "spec-diff"
)

// maxDiffs caps the diffs stored in one change entry (DiffCount has the total).
const maxDiffs = 500

// Change is one change-log entry.
type Change struct {
	ID         string   `json:"id"`
	Source     string   `json:"source"`
	Providers  []string `json:"providers"`
	Kind       string   `json:"kind"`
	Title      string   `json:"title"`
	Link       string   `json:"link,omitempty"`
	Published  string   `json:"published,omitempty"`
	Summary    string   `json:"summary,omitempty"`
	Categories []string `json:"categories,omitempty"`
	// Spec diffs only.
	Revision     string `json:"revision,omitempty"`
	PrevRevision string `json:"prevRevision,omitempty"`
	SpecSHA256   string `json:"specSha256,omitempty"`
	Diffs        []Diff `json:"diffs,omitempty"`
	DiffCount    int    `json:"diffCount,omitempty"`
	// Candidate lists the FR-WAT-03 rules that flagged this change (empty: not a candidate).
	Candidate  []string `json:"candidate,omitempty"`
	ObservedAt string   `json:"observedAt"`
}

func changeID(parts ...string) string {
	s := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(s[:12])
}

// Fetcher retrieves a source document with conditional GET support.
type Fetcher interface {
	Fetch(ctx context.Context, url string, prev Validators) (body []byte, next Validators, notModified bool, err error)
}

// Validators are the HTTP cache validators kept between polls.
type Validators struct {
	ETag         string `json:"etag,omitempty"`
	LastModified string `json:"lastModified,omitempty"`
}

// HTTPFetcher fetches over HTTP with a size cap and conditional requests.
type HTTPFetcher struct {
	Client   *http.Client
	MaxBytes int64 // default 64 MiB
}

// Fetch implements Fetcher. Only 200 and 304 are success.
func (f HTTPFetcher) Fetch(ctx context.Context, rawURL string, prev Validators) ([]byte, Validators, bool, error) {
	c := f.Client
	if c == nil {
		c = &http.Client{Timeout: 2 * time.Minute}
	}
	max := f.MaxBytes
	if max <= 0 {
		max = 64 << 20
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, prev, false, err
	}
	req.Header.Set("User-Agent", "EvidenceMesh-watch/1")
	if prev.ETag != "" {
		req.Header.Set("If-None-Match", prev.ETag)
	}
	if prev.LastModified != "" {
		req.Header.Set("If-Modified-Since", prev.LastModified)
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, prev, false, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotModified {
		return nil, prev, true, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, prev, false, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, prev, false, err
	}
	if int64(len(b)) > max {
		return nil, prev, false, fmt.Errorf("document larger than %d bytes", max)
	}
	return b, Validators{ETag: resp.Header.Get("ETag"), LastModified: resp.Header.Get("Last-Modified")}, false, nil
}

// sourceState is kept per source between polls.
type sourceState struct {
	Version    int        `json:"version"`
	Validators Validators `json:"validators"`
	Seen       []string   `json:"seen,omitempty"` // feed item keys already recorded or baselined, sorted
	Revision   string     `json:"revision,omitempty"`
	SpecSHA256 string     `json:"specSha256,omitempty"`
	LastPoll   string     `json:"lastPoll"`
	LastOK     string     `json:"lastOk,omitempty"`
	LastError  string     `json:"lastError,omitempty"`
	// Failures counts the polls that failed since the last successful one.
	Failures int `json:"failures,omitempty"`
}

// Watcher polls sources into a directory:
//
//	<dir>/changes.jsonl            hash-chained change log
//	<dir>/sources/<id>/state.json  validators, seen feed keys, spec revision
//	<dir>/sources/<id>/spec.json   last spec document (json-spec sources)
//	<dir>/sources/<id>/spec.xml    last spec document (csdl sources)
//	<dir>/sources/<id>/spec.openapi last spec document (openapi sources, YAML or JSON as fetched)
type Watcher struct {
	Dir     string
	Fetcher Fetcher
	// Backfill: on a source's first poll, feed items published within this long before now are
	// recorded; older ones only become the baseline. Default 30 days.
	Backfill time.Duration
}

// SourceResult is the outcome of polling one source.
type SourceResult struct {
	Source      string `json:"source"`
	NotModified bool   `json:"notModified,omitempty"`
	Baseline    bool   `json:"baseline,omitempty"` // first poll
	New         int    `json:"new"`                // change entries recorded
	Candidates  int    `json:"candidates"`
	Err         string `json:"error,omitempty"`
}

// ErrBusy is returned by Poll when another process is working in the watch directory.
var ErrBusy = errors.New("watch: another process is polling or recording links in this watch directory")

// LockFile is the lock file of a watch directory. Poll and RecordLink hold it while they change
// the directory's hash-chained logs and source state, so two processes (`emctl watch` and
// `emctl schedule --watch-sources`) never lose each other's records.
const LockFile = "watch.lock"

// lockDir takes the watch directory's lock: waiting for it, or failing with ErrBusy at once.
func lockDir(dir string, wait bool) (func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, LockFile)
	if wait {
		l, err := filelock.Acquire(path)
		if err != nil {
			return nil, err
		}
		return func() { _ = l.Release() }, nil
	}
	l, ok, err := filelock.TryAcquire(path)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("%w (%s)", ErrBusy, filelock.Holder(path))
	}
	return func() { _ = l.Release() }, nil
}

// ChangeLogPath is the change log inside a watch directory.
func ChangeLogPath(dir string) string { return filepath.Join(dir, "changes.jsonl") }

// Poll polls every source once at time now. A failing source does not stop the others: its
// error is in its result (FR-WAT-01: fetch failures must reach operations). The change log is
// saved after each source.
//
// Only one process polls a watch directory at a time (ADR-0014): if another holds the
// directory's lock, Poll returns ErrBusy and changes nothing.
func (w *Watcher) Poll(ctx context.Context, sources []Source, now time.Time) ([]SourceResult, error) {
	unlock, err := lockDir(w.Dir, false)
	if err != nil {
		return nil, err
	}
	defer unlock()
	log, err := LoadChain(ChangeLogPath(w.Dir))
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, r := range log.Records {
		var c struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(r.Body, &c); err == nil {
			known[c.ID] = true
		}
	}
	events, err := LoadChain(SourceEventLogPath(w.Dir))
	if err != nil {
		return nil, err
	}
	var out []SourceResult
	for _, s := range sources {
		res := SourceResult{Source: s.ID}
		failures := 0
		if st, lerr := w.loadState(s.ID); lerr == nil {
			failures = st.Failures
		}
		err := w.pollAndRecord(ctx, s, now, log, known, &res)
		if err != nil {
			res.Err = err.Error()
			// Record only the failure; the source's other state stays as it was.
			if st, lerr := w.loadState(s.ID); lerr == nil {
				st.LastPoll, st.LastError = stamp(now), res.Err
				st.Failures++
				failures = st.Failures
				_ = w.saveState(s.ID, st)
			}
		}
		// FR-WAT-01: a source that cannot be fetched or read must reach operations. The start and
		// the end of each failure episode are recorded once (not on every retry) in the
		// source-event log, from which `emctl alerts` derives ops alerts.
		if err := recordEpisode(events, w.Dir, s, now, res.Err, failures); err != nil {
			return out, err
		}
		out = append(out, res)
	}
	return out, nil
}

// pollAndRecord polls one source and persists in crash-safe order: change log, then the spec
// snapshot, then the source state. A crash in between repeats work on the next poll; entries
// already in the log are recognised by ID and not recorded twice.
func (w *Watcher) pollAndRecord(ctx context.Context, s Source, now time.Time, log *Chain, known map[string]bool, res *SourceResult) error {
	changes, st, commit, err := w.pollOne(ctx, s, now, res)
	if err != nil {
		return err
	}
	for _, c := range changes {
		if known[c.ID] {
			continue
		}
		if _, err := log.Append(c); err != nil {
			return err
		}
		known[c.ID] = true
		res.New++
		if len(c.Candidate) > 0 {
			res.Candidates++
		}
	}
	if res.New > 0 {
		if err := log.Save(ChangeLogPath(w.Dir)); err != nil {
			return err
		}
	}
	if commit != nil {
		if err := commit(); err != nil {
			return err
		}
	}
	st.LastPoll, st.LastOK, st.LastError, st.Failures = stamp(now), stamp(now), "", 0
	return w.saveState(s.ID, st)
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func (w *Watcher) sourceDir(id string) string { return filepath.Join(w.Dir, "sources", id) }

func (w *Watcher) loadState(id string) (*sourceState, error) {
	b, err := os.ReadFile(filepath.Join(w.sourceDir(id), "state.json"))
	if errors.Is(err, os.ErrNotExist) {
		return &sourceState{Version: 1}, nil
	}
	if err != nil {
		return nil, err
	}
	var st sourceState
	if err := json.Unmarshal(b, &st); err != nil || st.Version != 1 {
		return nil, fmt.Errorf("watch: state of source %s is unreadable", id)
	}
	return &st, nil
}

func (w *Watcher) saveState(id string, st *sourceState) error {
	if err := os.MkdirAll(w.sourceDir(id), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(w.sourceDir(id), "state.json"), append(b, '\n'))
}

func writeAtomic(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// pollOne returns the new change entries of one source, its updated (unsaved) state, and a commit
// step to run once the entries are saved.
func (w *Watcher) pollOne(ctx context.Context, s Source, now time.Time, res *SourceResult) ([]Change, *sourceState, func() error, error) {
	st, err := w.loadState(s.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	first := st.LastOK == ""
	res.Baseline = first
	prev := st.Validators
	if first {
		prev = Validators{} // never send validators from a poll that recorded nothing
	}
	body, val, notMod, err := w.Fetcher.Fetch(ctx, s.URL, prev)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("fetch: %w", err)
	}
	if notMod {
		res.NotModified = true
		return nil, st, nil, nil
	}
	var changes []Change
	var commit func() error
	switch s.Kind {
	case KindFeed:
		changes, err = w.feedChanges(s, st, body, now, first)
	case KindJSONSpec, KindCSDL, KindOpenAPI:
		changes, commit, err = w.specChanges(s, st, body, now, first)
	}
	if err != nil {
		return nil, nil, nil, err
	}
	st.Validators = val
	return changes, st, commit, nil
}

func (w *Watcher) feedChanges(s Source, st *sourceState, body []byte, now time.Time, first bool) ([]Change, error) {
	items, err := ParseFeed(body)
	if err != nil {
		return nil, err
	}
	backfill := w.Backfill
	if backfill <= 0 {
		backfill = 30 * 24 * time.Hour
	}
	seen := map[string]bool{}
	for _, k := range st.Seen {
		seen[k] = true
	}
	var out []Change
	// Feeds list newest first; record oldest first so the change log reads in time order.
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		if seen[it.Key] {
			continue
		}
		seen[it.Key] = true
		if first {
			t, err := time.Parse(time.RFC3339, it.Published)
			if err != nil || now.Sub(t) > backfill {
				continue // baseline only
			}
		}
		out = append(out, Change{ID: changeID(s.ID, ChangeFeedItem, it.Key), Source: s.ID, Providers: s.Providers, Kind: ChangeFeedItem,
			Title: it.Title, Link: it.Link, Published: it.Published, Summary: it.Summary, Categories: it.Categories,
			Candidate: feedCandidates(it), ObservedAt: stamp(now)})
	}
	st.Seen = st.Seen[:0]
	for k := range seen {
		st.Seen = append(st.Seen, k)
	}
	sort.Strings(st.Seen)
	return out, nil
}

// "remove" as a verb is left out on purpose: feature announcements use it ("apps can remove …").
var feedCandidateRE = regexp.MustCompile(`(?i)\b(deprecat\w*|retire\w*|removed|removal|breaking|rate limit\w*|pagination|paging|page size|cursor|no longer)\b`)

// feedCandidates flags feed items whose title or summary uses words that, in the research's
// change history (docs/research/02-provider-apis.md), preceded collection-affecting changes.
func feedCandidates(it FeedItem) []string {
	m := feedCandidateRE.FindAllString(it.Title+" "+it.Summary, -1)
	set := map[string]bool{}
	for _, w := range m {
		set[strings.ToLower(w)] = true
	}
	var out []string
	for w := range set {
		out = append(out, "mentions \""+w+"\"")
	}
	sort.Strings(out)
	return out
}

func (w *Watcher) specChanges(s Source, st *sourceState, body []byte, now time.Time, first bool) ([]Change, func() error, error) {
	flat, specName := Flatten, "spec.json"
	switch s.Kind {
	case KindCSDL:
		flat, specName = flattenCSDLNoRev, "spec.xml"
	case KindOpenAPI:
		// The focus decides which parts are flattened in full; the same focus is applied to the
		// stored previous copy, so a focus change shows as hash leaves turning into detail.
		flat, specName = func(b []byte) (FlatSpec, string, error) {
			f, err := FlattenOpenAPI(b, s.Focus)
			return f, "", err
		}, "spec.openapi"
	}
	cur, rev, err := flat(body)
	if err != nil {
		return nil, nil, err
	}
	sum := sha256.Sum256(body)
	hash := hex.EncodeToString(sum[:])
	specPath := filepath.Join(w.sourceDir(s.ID), specName)
	var out []Change
	if !first && hash != st.SpecSHA256 {
		old, err := os.ReadFile(specPath) // #nosec G304 -- our own state directory
		if err != nil {
			return nil, nil, fmt.Errorf("previous spec missing: %w", err)
		}
		oldFlat, _, err := flat(old)
		if err != nil {
			return nil, nil, fmt.Errorf("previous spec: %w", err)
		}
		diffs, inFocus := focusFirst(DiffSpecs(oldFlat, cur), s.Focus)
		if len(diffs) > 0 || rev != st.Revision {
			c := Change{ID: changeID(s.ID, ChangeSpecDiff, st.SpecSHA256, hash), Source: s.ID, Providers: s.Providers, Kind: ChangeSpecDiff,
				Title: fmt.Sprintf("%s: %d change(s) in the API description", s.ID, len(diffs)), Link: s.URL,
				Revision: rev, PrevRevision: st.Revision, SpecSHA256: hash, DiffCount: len(diffs),
				Candidate: Candidates(diffs[:inFocus]), ObservedAt: stamp(now)}
			if len(s.Focus) > 0 {
				c.Title += fmt.Sprintf(", %d in focus", inFocus)
			}
			if rev != st.Revision {
				c.Title += fmt.Sprintf(" (revision %s → %s)", orDash(st.Revision), orDash(rev))
			}
			if len(diffs) > maxDiffs {
				diffs = diffs[:maxDiffs]
			}
			c.Diffs = diffs
			out = append(out, c)
		}
	}
	st.Revision, st.SpecSHA256 = rev, hash
	commit := func() error {
		if err := os.MkdirAll(w.sourceDir(s.ID), 0o700); err != nil {
			return err
		}
		return writeAtomic(specPath, body)
	}
	return out, commit, nil
}

func flattenCSDLNoRev(b []byte) (FlatSpec, string, error) {
	f, err := FlattenCSDL(b)
	return f, "", err
}

// focusFirst orders diffs in focus first (each group keeps path order) and returns how many are in
// focus. With no focus every diff is.
func focusFirst(diffs []Diff, focus []string) ([]Diff, int) {
	if len(focus) == 0 {
		return diffs, len(diffs)
	}
	var in, out []Diff
	for _, d := range diffs {
		hit := false
		for _, f := range focus {
			if strings.Contains(d.Path, f) {
				hit = true
				break
			}
		}
		if hit {
			in = append(in, d)
		} else {
			out = append(out, d)
		}
	}
	return append(in, out...), len(in)
}

func orDash(s string) string {
	if s == "" {
		return "–"
	}
	return s
}

// LoadChanges reads and verifies a change log and decodes its entries.
func LoadChanges(dir string) ([]Change, error) {
	c, err := LoadChain(ChangeLogPath(dir))
	if err != nil {
		return nil, err
	}
	out := make([]Change, 0, len(c.Records))
	for _, r := range c.Records {
		var ch Change
		if err := json.Unmarshal(r.Body, &ch); err != nil {
			return nil, fmt.Errorf("watch: change %d: %w", r.Seq, err)
		}
		out = append(out, ch)
	}
	return out, nil
}
