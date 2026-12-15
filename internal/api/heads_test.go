package api

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
)

// headStores returns stores derived from ts: one with a published head that the ledger contains,
// one whose ledger was rolled back below a published head (a rebuilt ledger), and one with a
// tampered heads file.
func headStores(t *testing.T, ts *testStore) (good, rolledBack, tampered string) {
	t.Helper()
	good = copyStore(t, ts.root)
	env := *ts.env
	env.Store.Root = good
	env.Head(t, ts.env.Clock.T.Add(time.Hour))

	rolledBack = copyStore(t, ts.root)
	before, err := os.ReadFile(filepath.Join(rolledBack, "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	env.Store.Root = rolledBack
	env.Gap(t, ts.env.Clock.T.Add(time.Hour), drift.Gap{From: "2026-12-01T20:00:00Z", To: "2026-12-01T20:00:00Z", Slots: 1, Reason: drift.GapSkipped})
	env.Head(t, ts.env.Clock.T.Add(2*time.Hour))
	if err := os.WriteFile(filepath.Join(rolledBack, "ledger.jsonl"), before, 0o600); err != nil {
		t.Fatal(err)
	}

	tampered = copyStore(t, good)
	flipByte(t, filepath.Join(tampered, bundle.FileHeads), `"payload":"`)
	return good, rolledBack, tampered
}

func TestHeadsEndpoint(t *testing.T) {
	ts := newTestStore(t)
	good, rolledBack, tampered := headStores(t, ts)

	none := decode[HeadsResponse](t, get(t, newServer(t, ts.root, Options{}), "/api/v1/heads"))
	if none.Published || !none.Consistent || len(none.Heads) != 0 || none.Trust != nil {
		t.Fatalf("no heads file: %+v", none)
	}

	ok := decode[HeadsResponse](t, get(t, newServer(t, good, Options{}), "/api/v1/heads"))
	if !ok.Published || !ok.Consistent || len(ok.Heads) != 1 || !ok.Heads[0].InLedger || ok.Heads[0].Entries != ok.Ledger.Entries ||
		ok.Heads[0].HeadHash != ok.Ledger.HeadHash || ok.Trust == nil || ok.Trust.PublisherKey != "store" {
		t.Fatalf("published head: %+v", ok)
	}

	rb := decode[HeadsResponse](t, get(t, newServer(t, rolledBack, Options{}), "/api/v1/heads"))
	if !rb.Published || rb.Consistent || len(rb.Heads) != 1 || rb.Heads[0].InLedger || rb.Heads[0].Detail == "" {
		t.Fatalf("rolled-back ledger not revealed: %+v", rb)
	}

	problem(t, get(t, newServer(t, tampered, Options{}), "/api/v1/heads"), http.StatusServiceUnavailable, ProblemHeadsUnverified)

	// No independent trust: the store's key files are gone and nothing was supplied.
	noKeys := copyStore(t, good)
	if err := os.RemoveAll(filepath.Join(noKeys, DirStoreKeys)); err != nil {
		t.Fatal(err)
	}
	problem(t, get(t, newServer(t, noKeys, Options{}), "/api/v1/heads"), http.StatusServiceUnavailable, ProblemTrustUnavailable)
	problem(t, get(t, newServer(t, good, Options{}), "/api/v1/heads?x=1"), http.StatusBadRequest, ProblemBadRequest)
}
