package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// snapshot is a verified ledger and every view the API derives from it. It is immutable once
// built, so concurrent requests share it without locking.
type snapshot struct {
	state   LedgerState
	ledger  *drift.Ledger
	runs    []RunSummary          // newest first: time descending, then run ID descending
	times   []time.Time           // parsed times of runs, same order
	byRun   map[string]RunSummary // run ID → summary
	streams []StreamSummary       // sorted by stream
	events  []DriftEvent          // ledger order
	// eventIndex[i] is the position of events[i] within its ledger entry's events (page cursors).
	eventIndex []int
	issues     []DriftIssue // sorted by stream, then signature
	gaps       []GapEntry   // ledger order
	// flakyAfter[runID] is true when the run's stream had a flaky drift issue right after the run.
	flakyAfter map[string]bool
}

// loadSnapshot reads the ledger and returns its verified snapshot.
//
// Caching: the file is read in full on every request and hashed with SHA-256. If the hash equals
// the cached snapshot's, the cached (already verified) snapshot is reused; otherwise the same bytes
// are verified completely (drift.ReadJSONL: hash chain, sequence, policy and replay) and become
// the new cache entry. Keying on content rather than mtime/size means an in-place edit that keeps
// the size and modification time is still caught, and parsing the bytes that were hashed means
// the file cannot change between the check and the use. A ledger that fails verification is
// never cached and never served: the caller answers 503.
func (s *orgServer) loadSnapshot() (*snapshot, *Problem) {
	b, err := s.readLedger()
	if errors.Is(err, os.ErrNotExist) {
		runs, rerr := s.storeHasRuns()
		if rerr != nil {
			s.log.Error("listing runs directory", "err", rerr)
			return nil, internalError()
		}
		if runs {
			return nil, newProblem(http.StatusServiceUnavailable, ProblemLedgerUnverified,
				"the run store holds runs but has no ledger.jsonl; nothing is served until the ledger is restored")
		}
		b = nil // a new, empty store
	} else if err != nil {
		var tl *tooLargeError
		if errors.As(err, &tl) {
			return nil, newProblem(http.StatusServiceUnavailable, ProblemLedgerUnverified, tl.Error())
		}
		s.log.Error("reading ledger", "err", err)
		return nil, newProblem(http.StatusServiceUnavailable, ProblemLedgerUnverified, "the ledger could not be read; see the server log")
	}
	sum := sha256.Sum256(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cache != nil && s.cache.state.SHA256 == hex.EncodeToString(sum[:]) {
		return s.cache, nil
	}
	l, err := drift.ReadJSONL(bytes.NewReader(b))
	if err != nil {
		return nil, newProblem(http.StatusServiceUnavailable, ProblemLedgerUnverified,
			"the drift ledger does not verify, so no ledger data is served: "+err.Error())
	}
	snap, err := buildSnapshot(l, hex.EncodeToString(sum[:]))
	if err != nil {
		return nil, newProblem(http.StatusServiceUnavailable, ProblemLedgerUnverified,
			"the drift ledger verified but could not be indexed: "+err.Error())
	}
	s.cache = snap
	return snap, nil
}

type tooLargeError struct{ limit int64 }

func (e *tooLargeError) Error() string {
	return fmt.Sprintf("the ledger is larger than this server's limit of %d bytes", e.limit)
}

func (s *orgServer) readLedger() ([]byte, error) {
	f, err := os.Open(s.store.LedgerPath())
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, s.opts.MaxLedgerBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > s.opts.MaxLedgerBytes {
		return nil, &tooLargeError{s.opts.MaxLedgerBytes}
	}
	return b, nil
}

func (s *orgServer) storeHasRuns() (bool, error) {
	entries, err := os.ReadDir(filepath.Join(s.store.Root, bundle.DirRuns))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		if e.IsDir() && runIDRE.MatchString(e.Name()) {
			return true, nil
		}
	}
	return false, nil
}

func buildSnapshot(l *drift.Ledger, sum string) (*snapshot, error) {
	snap := &snapshot{ledger: l, byRun: map[string]RunSummary{}, flakyAfter: flakyAfterRuns(l),
		state: LedgerState{Verified: true, Entries: len(l.Entries), SHA256: sum,
			Policy: LedgerPolicy{Confirmations: l.Tracker.Policy.Confirmations, FlakyWindow: l.Tracker.Policy.FlakyWindow, FlakyFlips: l.Tracker.Policy.FlakyFlips}}}
	if n := len(l.Entries); n > 0 {
		snap.state.HeadHash = l.Entries[n-1].Hash
	}
	type timed struct {
		r RunSummary
		t time.Time
	}
	var runs []timed
	streams := map[string]*StreamSummary{}
	for _, e := range l.Entries {
		o := e.Observation
		ss := streams[o.Stream]
		if ss == nil {
			ss = &StreamSummary{Stream: o.Stream}
			streams[o.Stream] = ss
		}
		if o.Gap != nil {
			// Scheduled slots with no run: no run ID, verdict or manifest. Never a run in any
			// listing or lookup; counted per stream and listed by GET /api/v1/gaps.
			g := o.Gap
			ss.GapSlots += g.Slots
			snap.gaps = append(snap.gaps, GapEntry{Seq: e.Seq, Stream: o.Stream, RecordedAt: o.At,
				From: g.From, To: g.To, Slots: g.Slots, Reason: g.Reason, Detail: g.Detail})
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, o.At)
		if err != nil {
			return nil, fmt.Errorf("entry %d: time: %w", e.Seq, err)
		}
		if !runIDRE.MatchString(o.RunID) {
			return nil, fmt.Errorf("entry %d: unexpected run id %q", e.Seq, o.RunID)
		}
		rs := RunSummary{RunID: o.RunID, Seq: e.Seq, Stream: o.Stream, At: o.At, Verdict: string(o.Verdict),
			ManifestSHA256: o.ManifestSHA256, DriftSignatures: len(o.Signatures), DriftEvents: len(e.Events)}
		if _, dup := snap.byRun[o.RunID]; dup {
			return nil, fmt.Errorf("entry %d: run %s recorded twice", e.Seq, o.RunID)
		}
		snap.byRun[o.RunID] = rs
		runs = append(runs, timed{rs, t})
		if ss.FirstRunAt == nil {
			at := o.At
			ss.FirstRunAt = &at
		}
		ss.Runs++
		switch o.Verdict {
		case reconcile.Pass:
			ss.Pass++
		case reconcile.Warn:
			ss.Warn++
		case reconcile.Fail:
			ss.Fail++
		case reconcile.Inconclusive, reconcile.SeedIncomplete:
			ss.Inconclusive++ // SEED_INCOMPLETE gave no PASS/FAIL either
		}
		// Within a stream the ledger refuses backfilled runs, so ledger order is time order.
		ss.LastRun = &LastRun{RunID: o.RunID, At: o.At, Verdict: string(o.Verdict)}
		if o.Verdict == reconcile.Pass {
			ss.LastPass = ss.LastRun
		}
		appendEvents(snap, e)
	}
	sort.SliceStable(runs, func(i, j int) bool {
		if !runs[i].t.Equal(runs[j].t) {
			return runs[i].t.After(runs[j].t)
		}
		return runs[i].r.RunID > runs[j].r.RunID
	})
	for _, r := range runs {
		snap.runs = append(snap.runs, r.r)
		snap.times = append(snap.times, r.t)
	}
	for streamID, iss := range l.Tracker.Issues {
		for _, i := range iss {
			snap.issues = append(snap.issues, DriftIssue{Stream: streamID, Signature: i.Signature, Rule: i.Rule, Status: string(i.Status),
				FirstSeen: i.FirstSeen, LastSeen: i.LastSeen, ConfirmedIn: i.ConfirmedIn, Consecutive: i.Consecutive,
				Window: append([]bool{}, i.Window...)})
			if i.Status != drift.Resolved && streams[streamID] != nil {
				streams[streamID].OpenIssues++
			}
		}
	}
	sort.Slice(snap.issues, func(a, b int) bool {
		if snap.issues[a].Stream != snap.issues[b].Stream {
			return snap.issues[a].Stream < snap.issues[b].Stream
		}
		return snap.issues[a].Signature < snap.issues[b].Signature
	})
	for _, ss := range streams {
		snap.streams = append(snap.streams, *ss)
	}
	sort.Slice(snap.streams, func(a, b int) bool { return snap.streams[a].Stream < snap.streams[b].Stream })
	if snap.runs == nil {
		snap.runs = []RunSummary{}
	}
	if snap.streams == nil {
		snap.streams = []StreamSummary{}
	}
	if snap.events == nil {
		snap.events = []DriftEvent{}
	}
	if snap.issues == nil {
		snap.issues = []DriftIssue{}
	}
	if snap.gaps == nil {
		snap.gaps = []GapEntry{}
	}
	return snap, nil
}

func appendEvents(snap *snapshot, e drift.Entry) {
	for i, ev := range e.Events {
		snap.eventIndex = append(snap.eventIndex, i)
		snap.events = append(snap.events, DriftEvent{Seq: e.Seq, Stream: ev.Stream, Signature: ev.Signature, Rule: ev.Rule,
			From: string(ev.From), To: string(ev.To), RunID: ev.RunID, At: ev.At, ConfigChanged: nonNilStrings(ev.ConfigChanged), PlanChanged: apiPlanChange(ev.PlanChanged)})
	}
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return append([]string{}, s...)
}
