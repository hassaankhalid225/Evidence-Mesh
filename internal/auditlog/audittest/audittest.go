// Package audittest is the conformance suite every audit log store passes (auditlog.Memory,
// auditlog.File, pgaudit), so they behave identically.
package audittest

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
)

// Backend returns, for one test case, a function that opens organisation org's store. Stores
// opened by one Backend share their storage (one directory, one database schema), so the suite
// can check that organisations do not see each other's entries.
type Backend func(t *testing.T) func(org string) auditlog.Store

var ctx = context.Background()

// Entry returns a valid entry for tests; i varies the subject and request ID.
func Entry(i int) auditlog.Entry {
	return auditlog.Entry{
		Time:       auditlog.FormatTime(time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC).Add(time.Duration(i) * time.Second)),
		Org:        "ignored-the-store-sets-it",
		AuthMethod: auditlog.AuthToken, Subject: fmt.Sprintf("token:ci-%d", i%3),
		Action: "run.read", Method: "GET", Route: "/api/v1/runs/{runId}",
		Resources: map[string]string{"runId": fmt.Sprintf("run_%032x", i)},
		ClientIP:  "192.0.2.10", UserAgent: "audittest/1",
		Status: 200, Outcome: auditlog.OutcomeOK, RequestID: fmt.Sprintf("%032x", i+1),
	}
}

// Signer is a fixed test key.
func Signer(t *testing.T) evidence.Signer {
	t.Helper()
	s, err := evidence.NewFileSignerFromSeed(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Run runs every conformance case against stores made by b.
func Run(t *testing.T, b Backend) {
	t.Run("AppendAssignsSeqAndOrg", func(t *testing.T) { appendAssigns(t, b(t)) })
	t.Run("EntriesWindow", func(t *testing.T) { entriesWindow(t, b(t)) })
	t.Run("RefusesInvalid", func(t *testing.T) { refusesInvalid(t, b(t)) })
	t.Run("ConcurrentAppends", func(t *testing.T) { concurrent(t, b(t)) })
	t.Run("OrganisationsIsolated", func(t *testing.T) { isolated(t, b(t)) })
	t.Run("ExportVerifies", func(t *testing.T) { exportVerifies(t, b(t)) })
}

func appendAssigns(t *testing.T, open func(string) auditlog.Store) {
	s := open("acme")
	if s.Org() != "acme" {
		t.Fatalf("Org() = %q", s.Org())
	}
	for i := 0; i < 3; i++ {
		got, err := s.Append(ctx, Entry(i))
		if err != nil {
			t.Fatal(err)
		}
		want := Entry(i)
		want.Seq, want.Org = int64(i), "acme"
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("append %d returned %+v, want %+v", i, got, want)
		}
	}
	if n, err := s.Size(ctx); err != nil || n != 3 {
		t.Fatalf("Size = %d, %v", n, err)
	}
	all, err := s.Entries(ctx, 0, 0)
	if err != nil || len(all) != 3 {
		t.Fatalf("Entries = %d, %v", len(all), err)
	}
	for i, e := range all {
		want := Entry(i)
		want.Seq, want.Org = int64(i), "acme"
		if !reflect.DeepEqual(e, want) {
			t.Fatalf("entry %d read back as %+v, want %+v", i, e, want)
		}
	}
}

func entriesWindow(t *testing.T, open func(string) auditlog.Store) {
	s := open("acme")
	for i := 0; i < 7; i++ {
		if _, err := s.Append(ctx, Entry(i)); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		from       int64
		limit      int
		first, len int
	}{{0, 0, 0, 7}, {2, 3, 2, 3}, {5, 10, 5, 2}, {7, 1, 0, 0}, {9, 0, 0, 0}} {
		got, err := s.Entries(ctx, c.from, c.limit)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != c.len || (c.len > 0 && got[0].Seq != int64(c.first)) {
			t.Fatalf("Entries(%d, %d): %d entries starting %v", c.from, c.limit, len(got), got)
		}
		for i := 1; i < len(got); i++ {
			if got[i].Seq != got[i-1].Seq+1 {
				t.Fatalf("Entries(%d, %d) not in seq order", c.from, c.limit)
			}
		}
	}
}

func refusesInvalid(t *testing.T, open func(string) auditlog.Store) {
	s := open("acme")
	bad := []func(*auditlog.Entry){
		func(e *auditlog.Entry) { e.Action = "Run Read" },
		func(e *auditlog.Entry) { e.Time = "2026-12-18 09:00:00" },
		func(e *auditlog.Entry) { e.Route = "/api/v1/runs?token=x" },
		func(e *auditlog.Entry) { e.Outcome = "maybe" },
		func(e *auditlog.Entry) { e.ClientIP = "not-an-ip" },
		func(e *auditlog.Entry) { e.UserAgent = "curl\n/8" },
		func(e *auditlog.Entry) {
			e.Resources = map[string]string{"runId": "emt_" + "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}
		},
		func(e *auditlog.Entry) { e.Status, e.Outcome = 0, auditlog.OutcomeOK },
	}
	for i, f := range bad {
		e := Entry(i)
		f(&e)
		if _, err := s.Append(ctx, e); err == nil {
			t.Fatalf("invalid entry %d was stored", i)
		}
	}
	if n, err := s.Size(ctx); err != nil || n != 0 {
		t.Fatalf("after refusals Size = %d, %v", n, err)
	}
	// A refused entry leaves no gap.
	if e, err := s.Append(ctx, Entry(0)); err != nil || e.Seq != 0 {
		t.Fatalf("append after refusals: %+v %v", e, err)
	}
}

func concurrent(t *testing.T, open func(string) auditlog.Store) {
	const workers, each = 8, 25
	stores := []auditlog.Store{open("acme"), open("acme")} // two handles on one log (two processes, for File and PostgreSQL)
	var wg sync.WaitGroup
	errs := make(chan error, workers*each)
	seqs := make(chan int64, workers*each)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < each; i++ {
				e, err := stores[w%2].Append(ctx, Entry(w*each+i))
				if err != nil {
					errs <- err
					return
				}
				seqs <- e.Seq
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	close(seqs)
	for err := range errs {
		t.Fatal(err)
	}
	var got []int
	for s := range seqs {
		got = append(got, int(s))
	}
	sort.Ints(got)
	for i, s := range got {
		if s != i {
			t.Fatalf("seqs are not 0..%d without gaps or repeats: %v", workers*each-1, got)
		}
	}
	for _, s := range stores {
		all, err := s.Entries(ctx, 0, 0)
		if err != nil || len(all) != workers*each {
			t.Fatalf("Entries: %d, %v", len(all), err)
		}
		if _, err := auditlog.LeafHashes(all, "acme"); err != nil {
			t.Fatal(err)
		}
	}
}

func isolated(t *testing.T, open func(string) auditlog.Store) {
	a, b := open("alpha"), open("beta")
	for i := 0; i < 3; i++ {
		if _, err := a.Append(ctx, Entry(i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.Append(ctx, Entry(9)); err != nil {
		t.Fatal(err)
	}
	ae, _ := a.Entries(ctx, 0, 0)
	be, _ := b.Entries(ctx, 0, 0)
	if len(ae) != 3 || len(be) != 1 || be[0].Seq != 0 {
		t.Fatalf("alpha %d entries, beta %d", len(ae), len(be))
	}
	for _, e := range ae {
		if e.Org != "alpha" {
			t.Fatalf("alpha's log holds %+v", e)
		}
	}
	if be[0].Org != "beta" || be[0].RequestID != Entry(9).RequestID {
		t.Fatalf("beta's log holds %+v", be[0])
	}
	sv, err := open(auditlog.ServerOrg).Size(ctx)
	if err != nil || sv != 0 {
		t.Fatalf("the server log has %d entries, %v", sv, err)
	}
}

func exportVerifies(t *testing.T, open func(string) auditlog.Store) {
	l := auditlog.New(open("acme"))
	for i := 0; i < 11; i++ {
		if _, err := l.Append(ctx, Entry(i)); err != nil {
			t.Fatal(err)
		}
	}
	s := Signer(t)
	x, th, err := l.Export(ctx, s, time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if th.TreeSize != 11 || len(x.Entries) != 11 {
		t.Fatalf("export of %d entries, head %d", len(x.Entries), th.TreeSize)
	}
	data, err := auditlog.MarshalExport(x)
	if err != nil {
		t.Fatal(err)
	}
	rep, _ := auditlog.Verify(data, auditlog.TrustKeys(s.Public()), nil)
	if !rep.OK {
		t.Fatalf("export does not verify: %+v", rep.Checks)
	}
}
