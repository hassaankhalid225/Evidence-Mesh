package drift

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/filelock"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
)

// benchObs is entry i of a realistic ledger: three streams in turn, a manifest digest, a
// configuration fingerprint, and a few findings that come and go, so the tracker has work to do.
func benchObs(i int) Observation {
	stream := fmt.Sprintf("sim/chat/bench-%d/list", i%3)
	sum := sha256.Sum256([]byte(fmt.Sprint(i)))
	o := Observation{Stream: stream, RunID: fmt.Sprintf("run-%06d", i),
		At:             time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(i) * time.Minute).Format(time.RFC3339),
		Verdict:        reconcile.Pass,
		ManifestSHA256: hex.EncodeToString(sum[:]),
		Rules:          map[string]string{},
		Config:         map[string]string{"ruleset": "rs-1.0.0", "recipe": "sha256:" + hex.EncodeToString(sum[:8]), "fixture": "sha256:abc", "connector": "sim/1"},
	}
	for k, s := range []string{"MEAN-002|c|k1||edited", "COMP-001|c|k2||", "COMP-005|c|||page"} {
		if (i/3+k)%(k+2) == 0 {
			o.Signatures = append(o.Signatures, s)
			o.Rules[s] = s[:8]
			o.Verdict = reconcile.Fail
		}
	}
	return o
}

// benchLedger writes a ledger of n entries to a new directory and returns its path.
func benchLedger(b *testing.B, n int) string {
	b.Helper()
	l, err := NewLedger(DefaultPolicy)
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < n; i++ {
		if _, err := l.Append(benchObs(i)); err != nil {
			b.Fatal(err)
		}
	}
	path := filepath.Join(b.TempDir(), "ledger.jsonl")
	if err := l.SaveFile(path); err != nil {
		b.Fatal(err)
	}
	return path
}

// BenchmarkLedgerFileAppend5000 measures one locked append (lock, check, append, atomic save) to
// a ledger that already holds 5,000 entries:
//   - incremental: what LedgerFile does (hash the cached prefix, verify only new bytes);
//   - full: the cache is dropped before every append, so each append verifies and replays the
//     whole file and re-serialises it, as every append did before incremental verification.
//
// Run: go test -run '^$' -bench LedgerFile ./internal/drift
func BenchmarkLedgerFileAppend5000(b *testing.B) {
	for _, mode := range []string{"incremental", "full"} {
		b.Run(mode, func(b *testing.B) { benchAppend(b, 5000, mode == "full") })
	}
}

// BenchmarkLedgerFileAppendIncremental shows how the remaining per-append work (reading, hashing
// and copying the file's bytes) grows with the ledger.
func BenchmarkLedgerFileAppendIncremental(b *testing.B) {
	for _, n := range []int{1000, 5000, 20000} {
		b.Run(fmt.Sprintf("entries=%d", n), func(b *testing.B) { benchAppend(b, n, false) })
	}
}

func benchAppend(b *testing.B, n int, full bool) {
	if !filelock.Supported {
		b.Skip("no file lock on this platform")
	}
	path := benchLedger(b, n)
	f, _, err := OpenLedgerFile(path, DefaultPolicy)
	if err != nil {
		b.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if full {
			f.cache = nil
		}
		if _, err := f.Append(benchObs(n + i)); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(st.Size())/1e6, "MB-ledger") // size before the timed appends
}

// BenchmarkOpenLedgerFile5000 measures the first read of a 5,000-entry ledger (always a full
// verification) by a new LedgerFile, against ReadJSONL alone.
func BenchmarkOpenLedgerFile5000(b *testing.B) {
	if !filelock.Supported {
		b.Skip("no file lock on this platform")
	}
	path := benchLedger(b, 5000)
	b.Run("OpenLedgerFile", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, _, err := OpenLedgerFile(path, DefaultPolicy); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("LoadFile", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, err := LoadFile(path, DefaultPolicy); err != nil {
				b.Fatal(err)
			}
		}
	})
}
