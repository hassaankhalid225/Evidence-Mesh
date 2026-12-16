package changeevent

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/templates"
)

// ReadLedger reads a ledger file and verifies it completely (drift.ReadJSONL: hash chain,
// sequence, policy and replay). It returns the ledger and the SHA-256 of the bytes that verified.
// A missing file is an error: a Change Event needs a ledger that records the issue.
func ReadLedger(path string) (*drift.Ledger, string, error) {
	b, err := os.ReadFile(path) // #nosec G304 -- operator-supplied ledger path
	if err != nil {
		return nil, "", fmt.Errorf("%w: ledger: %w", templates.ErrNotVerified, err)
	}
	l, err := drift.ReadJSONL(bytes.NewReader(b))
	if err != nil {
		return nil, "", fmt.Errorf("%w: ledger: %w", templates.ErrNotVerified, err)
	}
	sum := sha256.Sum256(b)
	return l, hex.EncodeToString(sum[:]), nil
}

// VerifyRuns verifies the run pack of every run that recorded a transition of the issue
// (templates.RunFromPack: the offline verifier's checks) and checks that each matches the
// manifest hash its ledger entry records. Any pack that is missing or does not verify is refused.
func VerifyRuns(l *drift.Ledger, st bundle.Store, stream, sig string, opts evidence.VerifyOptions) ([]templates.RunFacts, error) {
	var out []templates.RunFacts
	seen := map[string]bool{}
	for _, e := range l.Entries {
		for _, x := range e.Events {
			if x.Stream != stream || x.Signature != sig || seen[x.RunID] {
				continue
			}
			seen[x.RunID] = true
			rf, err := templates.RunFromPack(st.RunDir(x.RunID), opts)
			if err != nil {
				return nil, err
			}
			if e.Observation.RunID == x.RunID && rf.ManifestSHA256 != e.Observation.ManifestSHA256 {
				return nil, fmt.Errorf("%w: run pack %s does not match its ledger entry (manifest SHA-256)", templates.ErrNotVerified, x.RunID)
			}
			out = append(out, rf)
		}
	}
	return out, nil
}

// ReadWatch reads the change watcher's verified change log and link log and returns the issue's
// links and the change entries they name (templates.FromWatch). A log that does not verify is
// refused.
func ReadWatch(dir, stream, sig string) (*WatchFacts, error) {
	changes, links, err := templates.FromWatch(dir, nil, &templates.IssueFacts{Stream: stream, Signature: sig})
	if err != nil {
		return nil, err
	}
	return &WatchFacts{Changes: changes, Links: links}, nil
}

// FromStore builds the Change Event of an issue from a run store: its ledger (verified), the run
// pack of every run that recorded a transition (verified, and matched to the ledger) and, when
// watchDir is not empty, the change watcher's logs (verified).
func FromStore(root, stream, sig, watchDir string, opts evidence.VerifyOptions) (*ChangeEvent, error) {
	st := bundle.Store{Root: root}
	l, sum, err := ReadLedger(st.LedgerPath())
	if err != nil {
		return nil, err
	}
	if l.Tracker.Issues[stream][sig] == nil {
		return nil, fmt.Errorf("%w (stream %q, signature %q)", ErrNoIssue, stream, sig)
	}
	runs, err := VerifyRuns(l, st, stream, sig, opts)
	if err != nil {
		return nil, err
	}
	in := Input{Ledger: l, LedgerSHA256: sum, Stream: stream, Signature: sig, Runs: runs, RunPacksVerified: true}
	if watchDir != "" {
		if in.Watch, err = ReadWatch(watchDir, stream, sig); err != nil {
			return nil, err
		}
	}
	return Build(in)
}

// FromLedgerFile builds the Change Event from a ledger file alone (verified); run packs are not
// checked and the event says so.
func FromLedgerFile(path, stream, sig, watchDir string) (*ChangeEvent, error) {
	l, sum, err := ReadLedger(path)
	if err != nil {
		return nil, err
	}
	in := Input{Ledger: l, LedgerSHA256: sum, Stream: stream, Signature: sig}
	if watchDir != "" {
		if in.Watch, err = ReadWatch(watchDir, stream, sig); err != nil {
			return nil, err
		}
	}
	return Build(in)
}
