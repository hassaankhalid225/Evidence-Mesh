package alert

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestRoutesStoreRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "routes.yaml")
	r, err := ReadRoutesFile(p)
	if err != nil || len(r.Routes) != 0 {
		t.Fatalf("missing file: %v %v", r, err)
	}
	_, err = UpdateRoutesFile(p, func(r *Routes) error {
		r.Routes = append(r.Routes, Route{Name: "ops", Match: Match{Providers: []string{"m365"}, MinSeverity: "high"},
			Webhook: &RouteWebhook{URL: "https://hooks.example.com/x", SecretEnv: "EVIDENCEMESH_ALERT_OPS"}},
			Route{Name: "qa", Email: &RouteEmail{To: []string{"qa@example.com"}}})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// The written file is what emctl reads.
	got, err := LoadRoutes(p)
	if err != nil || len(got.Routes) != 2 || got.Routes[0].Webhook.URL != "https://hooks.example.com/x" {
		t.Fatalf("%+v %v", got, err)
	}
	b, _ := os.ReadFile(p)
	if strings.Contains(string(b), "null") {
		t.Errorf("file has nulls:\n%s", b)
	}
	if st, err := os.Stat(p); err != nil || (st.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/') {
		t.Errorf("mode %v %v", st.Mode(), err)
	}
	// An invalid result is not written.
	if _, err := UpdateRoutesFile(p, func(r *Routes) error { r.Routes = append(r.Routes, Route{Name: "ops"}); return nil }); err == nil {
		t.Fatal("duplicate accepted")
	}
	// Deleting every route leaves a file the store reads (and delivery refuses).
	if _, err := UpdateRoutesFile(p, func(r *Routes) error { r.Routes = nil; return nil }); err != nil {
		t.Fatal(err)
	}
	if r, err := ReadRoutesFile(p); err != nil || len(r.Routes) != 0 {
		t.Fatalf("%v %v", r, err)
	}
	if _, err := LoadRoutes(p); err == nil {
		t.Fatal("LoadRoutes accepted an empty file")
	}
}

func TestRoutesStoreConcurrent(t *testing.T) {
	p := filepath.Join(t.TempDir(), "routes.yaml")
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := UpdateRoutesFile(p, func(r *Routes) error {
				r.Routes = append(r.Routes, Route{Name: fmt.Sprintf("r%d", i), Email: &RouteEmail{To: []string{"a@example.com"}}})
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	r, err := ReadRoutesFile(p)
	if err != nil || len(r.Routes) != 10 {
		t.Fatalf("%d routes, %v", len(r.Routes), err)
	}
}
