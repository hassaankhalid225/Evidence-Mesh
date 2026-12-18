package sim

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// seedInto seeds the named shipped simulator fixture set into srv and returns its ground truth.
func seedInto(t *testing.T, srv *Server, name string) (*provider.GroundTruth, *Provider) {
	t.Helper()
	set, err := fixture.LoadFile(filepath.Join("..", "..", "..", "fixtures", "sim", name+".yaml"))
	if err != nil {
		t.Fatal(err)
	}
	exp, err := fixture.Expand(set, Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	p := serve(t, srv)
	gt, err := p.Seed(context.Background(), exp, capture.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	return gt, p
}

func serve(t *testing.T, srv *Server) *Provider {
	t.Helper()
	hs := httptest.NewServer(srv)
	t.Cleanup(hs.Close)
	return &Provider{BaseURL: hs.URL, Client: hs.Client(), Tenant: srv.tenant, MaxRetries: 3}
}

var listAll = provider.Recipe{Name: "sim-list-all", Provider: "sim", Method: MethodList, PageSize: 10,
	IncludeDeleted: true, IncludeHistory: true, DownloadContent: true}

// Positive: a restored tenant is the same tenant. Its snapshot has the same bytes, and the next
// collection from it gives exactly the items, requests and captures the original gives, under a
// drift profile and with the "lost at first listing" state carried over.
func TestSnapshotRestoreContinuesExactly(t *testing.T) {
	orig := NewServer("tenant-snap", DefaultProfile(), t0)
	gt, _ := seedInto(t, orig, "sim-chat-core")
	orig.SetProfile(NamedProfiles()["seed-item-lost-during-collection"])
	b1, err := orig.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	restored, err := RestoreServer(b1)
	if err != nil {
		t.Fatal(err)
	}
	b2, err := restored.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b1, b2) {
		t.Fatal("a restored tenant saves different bytes")
	}
	collect := func(srv *Server) (*provider.Collection, []string) {
		st := capture.NewMemory()
		col, err := serve(t, srv).Collect(context.Background(), gt, listAll, st)
		if err != nil {
			t.Fatal(err)
		}
		ds, _ := st.List()
		return col, ds
	}
	colA, capA := collect(orig)
	colB, capB := collect(restored)
	if !reflect.DeepEqual(colA.Items, colB.Items) || !reflect.DeepEqual(capA, capB) || len(colA.Telemetry.Requests) != len(colB.Telemetry.Requests) {
		t.Fatal("collections from the original and the restored tenant differ")
	}
	// The tenant lost items at the first listing (the profile), and the restored tenant knows
	// which containers were listed: the next collection agrees too.
	if len(colA.Items) >= len(gt.Items) {
		t.Fatalf("first collection returned %d of %d items; the profile loses some", len(colA.Items), len(gt.Items))
	}
	a2, _ := collect(orig)
	b2c, _ := collect(restored)
	if !reflect.DeepEqual(a2.Items, b2c.Items) {
		t.Fatal("second collections differ")
	}
}

// Negative: another format, unknown fields and dangling references are refused.
func TestRestoreServerRefuses(t *testing.T) {
	srv := NewServer("tenant-snap", DefaultProfile(), t0)
	seedInto(t, srv, "sim-files-core")
	good, err := srv.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(good, &m); err != nil {
		t.Fatal(err)
	}
	mutate := func(f func(map[string]any)) []byte {
		var c map[string]any
		_ = json.Unmarshal(good, &c)
		f(c)
		b, _ := json.Marshal(c)
		return b
	}
	for name, b := range map[string][]byte{
		"format":     mutate(func(c map[string]any) { c["format"] = "other/v1" }),
		"unknown":    mutate(func(c map[string]any) { c["extra"] = 1 }),
		"no tenant":  mutate(func(c map[string]any) { c["tenant"] = "" }),
		"no conts":   mutate(func(c map[string]any) { c["containers"] = []any{} }),
		"truncated":  good[:len(good)/2],
		"bad orders": mutate(func(c map[string]any) { c["items"] = []any{} }),
	} {
		if _, err := RestoreServer(b); err == nil {
			t.Errorf("%s: restored", name)
		}
	}
}

// Positive and negative: seeding into two namespaces, then removing one, removes exactly that
// namespace's containers, items and the blobs only they used; the other namespace still reads
// back in full, and the removed namespace's items are gone (404 by ID).
func TestRemoveNamespaces(t *testing.T) {
	srv := NewServer("tenant-ns", DefaultProfile(), t0)
	if err := srv.SetNamespace("Bad Name"); err == nil {
		t.Error("invalid namespace accepted")
	}
	if err := srv.SetNamespace("run-1"); err != nil {
		t.Fatal(err)
	}
	gt1, p := seedInto(t, srv, "sim-files-core")
	if err := srv.SetNamespace("run-2"); err != nil {
		t.Fatal(err)
	}
	gt2, _ := seedInto(t, srv, "sim-files-core")
	ns := srv.Namespaces()
	if len(ns) != 2 || ns[0].Name != "run-1" || ns[1].Name != "run-2" || ns[0].Items != ns[1].Items || ns[0].Items == 0 {
		t.Fatalf("namespaces %+v", ns)
	}
	blobs := len(srv.blobs)
	rep := srv.RemoveNamespaces([]string{"run-1", "never-used"})
	if !reflect.DeepEqual(rep.Namespaces, []string{"run-1"}) || rep.Containers != ns[0].Containers || rep.Items != ns[0].Items {
		t.Fatalf("reset report %+v (namespaces %+v)", rep, ns)
	}
	// Same fixture content: every blob is still used by run-2.
	if rep.Blobs != 0 || len(srv.blobs) != blobs {
		t.Errorf("blobs removed %d (had %d, now %d)", rep.Blobs, blobs, len(srv.blobs))
	}
	if ns := srv.Namespaces(); len(ns) != 1 || ns[0].Name != "run-2" {
		t.Fatalf("after reset %+v", ns)
	}
	rb2, err := p.VerifySeed(context.Background(), gt2, capture.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rb2.Items {
		if !r.Found {
			t.Fatalf("run-2 item %s after removing run-1: HTTP %d", r.Key, r.Status)
		}
	}
	rb1, err := p.VerifySeed(context.Background(), gt1, capture.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rb1.Items {
		if r.Found {
			t.Fatalf("run-1 item %s still readable after reset", r.Key)
		}
	}
	rep = srv.RemoveNamespaces([]string{"run-2"})
	if len(srv.items) != 0 || len(srv.conts) != 0 || len(srv.blobs) != 0 || rep.Blobs != blobs {
		t.Errorf("after removing everything: %d items, %d containers, %d blobs (report %+v)", len(srv.items), len(srv.conts), len(srv.blobs), rep)
	}
	// IDs never repeat after a reset.
	if err := srv.SetNamespace("run-3"); err != nil {
		t.Fatal(err)
	}
	gt3, _ := seedInto(t, srv, "sim-files-core")
	for k, id := range gt3.ContainerIDs {
		if gt1.ContainerIDs[k] == id || gt2.ContainerIDs[k] == id {
			t.Errorf("container %s reused ID %s", k, id)
		}
	}
	if !strings.HasPrefix(srv.String(), "sim tenant tenant-ns") {
		t.Error(srv.String())
	}
}

