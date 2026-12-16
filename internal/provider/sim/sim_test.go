package sim

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

type tenant struct {
	t   *testing.T
	srv *Server
	hs  *httptest.Server
}

func newTenant(t *testing.T, p Profile) *tenant {
	t.Helper()
	srv := NewServer("tenant-unit", p, t0)
	hs := httptest.NewServer(srv)
	t.Cleanup(hs.Close)
	return &tenant{t: t, srv: srv, hs: hs}
}

func (tn *tenant) do(method, path string, body any) (int, []byte, http.Header) {
	tn.t.Helper()
	var rdr io.Reader
	if body != nil {
		if s, ok := body.(string); ok {
			rdr = strings.NewReader(s)
		} else {
			b, err := json.Marshal(body)
			if err != nil {
				tn.t.Fatal(err)
			}
			rdr = bytes.NewReader(b)
		}
	}
	req, err := http.NewRequestWithContext(context.Background(), method, tn.hs.URL+path, rdr)
	if err != nil {
		tn.t.Fatal(err)
	}
	resp, err := tn.hs.Client().Do(req)
	if err != nil {
		tn.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		tn.t.Fatal(err)
	}
	return resp.StatusCode, b, resp.Header
}

func (tn *tenant) ok(method, path string, body, out any) {
	tn.t.Helper()
	status, b, _ := tn.do(method, path, body)
	if status != http.StatusOK {
		tn.t.Fatalf("%s %s: HTTP %d %s", method, path, status, b)
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			tn.t.Fatal(err)
		}
	}
}

func (tn *tenant) container(kind string) string {
	tn.t.Helper()
	var r struct{ ID string }
	tn.ok(http.MethodPost, "/api/containers", map[string]string{"name": kind, "kind": kind}, &r)
	return r.ID
}

func (tn *tenant) create(cid, kind string, fields map[string]string) wireItem {
	tn.t.Helper()
	var w wireItem
	tn.ok(http.MethodPost, "/api/containers/"+cid+"/items", map[string]any{"kind": kind, "fields": fields}, &w)
	return w
}

func (tn *tenant) list(cid, query string) listResp {
	tn.t.Helper()
	var lr listResp
	tn.ok(http.MethodGet, "/api/containers/"+cid+"/items?"+query, nil, &lr)
	return lr
}

// mailbox creates a folder with n messages "s0".."s<n-1>" and returns its ID and the item IDs.
func (tn *tenant) mailbox(n int) (string, []string) {
	tn.t.Helper()
	cid := tn.container("mail.folder")
	var ids []string
	for i := 0; i < n; i++ {
		w := tn.create(cid, "mail.message", map[string]string{"subject": "s" + strconv.Itoa(i), "body": "Hello world", "sentAt": "2026-03-29T00:59:59.250Z"})
		ids = append(ids, w.ID)
	}
	return cid, ids
}

func ids(items []wireItem) []string {
	var out []string
	for _, w := range items {
		out = append(out, w.ID)
	}
	return out
}

func TestPaginationCursors(t *testing.T) {
	tn := newTenant(t, DefaultProfile())
	cid, want := tn.mailbox(7)

	var got []string
	cursor, pages := "", 0
	for {
		q := "limit=3"
		if cursor != "" {
			q += "&cursor=" + cursor
		}
		lr := tn.list(cid, q)
		if lr.Total != 7 {
			t.Fatalf("total %d", lr.Total)
		}
		wantCursor := []string{"o3", "o6", ""}[pages]
		if lr.NextCursor != wantCursor {
			t.Fatalf("page %d cursor %q, want %q", pages, lr.NextCursor, wantCursor)
		}
		got = append(got, ids(lr.Items)...)
		pages++
		if lr.NextCursor == "" {
			break
		}
		cursor = lr.NextCursor
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("paged IDs %v, want creation order %v", got, want)
	}

	if lr := tn.list(cid, "limit=3&cursor=o99"); len(lr.Items) != 0 || lr.NextCursor != "" {
		t.Errorf("cursor past the end: %+v", lr)
	}
	if lr := tn.list(cid, "limit=0"); len(lr.Items) != 7 || lr.NextCursor != "" {
		t.Errorf("limit=0 should use the max page size: %d items", len(lr.Items))
	}
	for _, bad := range []string{"x", "o-1", "oo"} {
		if status, _, _ := tn.do(http.MethodGet, "/api/containers/"+cid+"/items?cursor="+bad, nil); status != http.StatusBadRequest {
			t.Errorf("cursor %q: HTTP %d", bad, status)
		}
	}
	if status, _, _ := tn.do(http.MethodGet, "/api/containers/nope/items", nil); status != http.StatusNotFound {
		t.Errorf("unknown container: HTTP %d", status)
	}

	p := DefaultProfile()
	p.MaxPageSize = 4
	tn.srv.SetProfile(p)
	if lr := tn.list(cid, "limit=50"); len(lr.Items) != 4 || lr.NextCursor != "o4" {
		t.Errorf("page size cap: %d items cursor %q", len(lr.Items), lr.NextCursor)
	}
}

func TestIncludeDeleted(t *testing.T) {
	tn := newTenant(t, DefaultProfile())
	cid, all := tn.mailbox(3)
	tn.ok(http.MethodDelete, "/api/items/"+all[1], nil, nil)

	if lr := tn.list(cid, ""); lr.Total != 2 || strings.Contains(strings.Join(ids(lr.Items), ","), all[1]) {
		t.Errorf("default listing must hide deleted items: %v", ids(lr.Items))
	}
	lr := tn.list(cid, "includeDeleted=true")
	if lr.Total != 3 || !lr.Items[1].IsDeleted || lr.Items[1].DeletedAt == "" || lr.Items[0].IsDeleted {
		t.Errorf("includeDeleted=true: %+v", lr.Items)
	}

	p := DefaultProfile()
	p.DeletedVisible = false
	tn.srv.SetProfile(p)
	if lr := tn.list(cid, "includeDeleted=true"); lr.Total != 2 {
		t.Errorf("DeletedVisible=false must hide deleted items even when requested: total %d", lr.Total)
	}

	tn.ok(http.MethodPost, "/api/items/"+all[1]+"/restore", nil, nil)
	if lr := tn.list(cid, ""); lr.Total != 3 || lr.Items[1].IsDeleted {
		t.Errorf("restored item: %+v", lr.Items)
	}
}

func TestProfileKnobs(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Profile)
		check  func(t *testing.T, tn *tenant, mail, chat string)
	}{
		{"baseline", func(*Profile) {}, func(t *testing.T, tn *tenant, mail, chat string) {
			m := tn.list(mail, "").Items[0]
			if m.Fields["body"] != "Hello world" || m.Fields["sentAt"] != "2026-03-29T00:59:59.25Z" || m.Fields["receivedAt"] != "2026-12-01T09:00:03.034Z" {
				t.Errorf("mail %v", m.Fields)
			}
			c := tn.list(chat, "includeHistory=true").Items[0]
			if c.IsEdited == nil || !*c.IsEdited || c.EditedAt == "" || len(c.History) != 1 || len(c.Children) != 1 {
				t.Errorf("chat %+v", c)
			}
			if h := tn.list(chat, "includeHistory=false").Items[0]; len(h.History) != 0 {
				t.Error("history returned although not requested")
			}
		}},
		{"drop last of full page", func(p *Profile) { p.DropLastOfFullPage = true }, func(t *testing.T, tn *tenant, mail, _ string) {
			p1 := tn.list(mail, "limit=2")
			p2 := tn.list(mail, "limit=2&cursor="+p1.NextCursor)
			if len(p1.Items) != 1 || len(p2.Items) != 1 || p1.Total != 3 || p2.NextCursor != "" {
				t.Errorf("pages %d+%d of %d", len(p1.Items), len(p2.Items), p1.Total)
			}
		}},
		{"seconds precision", func(p *Profile) { p.TimePrecision = time.Second }, func(t *testing.T, tn *tenant, mail, _ string) {
			f := tn.list(mail, "").Items[0].Fields
			if f["sentAt"] != "2026-03-29T00:59:59Z" || f["receivedAt"] != "2026-12-01T09:00:03Z" {
				t.Errorf("fields %v", f)
			}
		}},
		{"time-zone shift", func(p *Profile) { p.TimezoneShiftHours = -2 }, func(t *testing.T, tn *tenant, mail, _ string) {
			if got := tn.list(mail, "").Items[0].Fields["sentAt"]; got != "2026-03-28T22:59:59.25Z" {
				t.Errorf("sentAt %q", got)
			}
		}},
		{"body truncated", func(p *Profile) { p.BodyTruncateAt = 5 }, func(t *testing.T, tn *tenant, mail, _ string) {
			if got := tn.list(mail, "").Items[0].Fields["body"]; got != "Hello" {
				t.Errorf("body %q", got)
			}
		}},
		{"edit flag hidden", func(p *Profile) { p.ExposeEditFlag = false }, func(t *testing.T, tn *tenant, _, chat string) {
			if c := tn.list(chat, "").Items[0]; c.IsEdited != nil || c.EditedAt != "" {
				t.Errorf("edit flag exposed: %+v", c)
			}
		}},
		{"history hidden", func(p *Profile) { p.ExposeHistory = false }, func(t *testing.T, tn *tenant, _, chat string) {
			if c := tn.list(chat, "includeHistory=true").Items[0]; len(c.History) != 0 {
				t.Errorf("history exposed: %v", c.History)
			}
		}},
		{"reactions dropped", func(p *Profile) { p.ReactionsDropped = true }, func(t *testing.T, tn *tenant, _, chat string) {
			if c := tn.list(chat, "").Items[0]; len(c.Children) != 0 {
				t.Errorf("reactions returned: %v", c.Children)
			}
		}},
		{"api version header", func(p *Profile) { p.APIVersion = "sim-2027-01" }, func(t *testing.T, tn *tenant, mail, _ string) {
			if _, _, h := tn.do(http.MethodGet, "/api/containers/"+mail+"/items", nil); h.Get("X-Sim-Api-Version") != "sim-2027-01" {
				t.Errorf("header %q", h.Get("X-Sim-Api-Version"))
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tn := newTenant(t, DefaultProfile())
			mail, _ := tn.mailbox(3)
			chat := tn.container("chat.channel")
			c := tn.create(chat, "chat.message", map[string]string{"text": "Price is 100.", "author": "bob"})
			tn.ok(http.MethodPatch, "/api/items/"+c.ID, map[string]any{"fields": map[string]string{"text": "Price is 150."}}, nil)
			tn.ok(http.MethodPost, "/api/items/"+c.ID+"/children", map[string]any{"kind": "chat.reaction", "fields": map[string]string{"emoji": "eyes"}}, nil)
			p := DefaultProfile()
			tc.mutate(&p)
			tn.srv.SetProfile(p) // the provider "ships a change" after seeding
			if !reflect.DeepEqual(tn.srv.Profile(), p) {
				t.Fatal("profile not applied")
			}
			tc.check(t, tn, mail, chat)
		})
	}
}

func TestSettleOps(t *testing.T) {
	p := DefaultProfile()
	p.SettleOps = 3
	tn := newTenant(t, p)
	cid := tn.container("mail.folder")
	tn.create(cid, "mail.message", map[string]string{"subject": "late"})
	// Requests so far: create container (1), create item (2) → visible from request 2+3 = 5.
	var seen []int
	for i := 0; i < 4; i++ {
		seen = append(seen, len(tn.list(cid, "").Items))
	}
	if want := []int{0, 0, 1, 1}; !reflect.DeepEqual(seen, want) {
		t.Errorf("visibility per request %v, want %v", seen, want)
	}
}

func TestContentAndBlobs(t *testing.T) {
	tn := newTenant(t, DefaultProfile())
	cid := tn.container("file.folder")
	var doc wireItem
	tn.ok(http.MethodPost, "/api/containers/"+cid+"/items", map[string]any{
		"kind": "file.document", "fields": map[string]string{"name": "a.txt"}, "content": "v1",
		"children": []map[string]any{{"kind": "file.version", "fields": map[string]string{}, "content": "v1"}},
	}, &doc)
	sum := sha256.Sum256([]byte("v1"))
	h := hex.EncodeToString(sum[:])
	if doc.Fields["sha256"] != h || doc.Fields["size"] != "2" || doc.Fields["modifiedAt"] == "" {
		t.Errorf("document fields %v", doc.Fields)
	}
	if len(doc.Children) != 1 || doc.Children[0].ContentURL != "/api/blobs/"+h {
		t.Fatalf("children %+v", doc.Children)
	}
	status, body, hdr := tn.do(http.MethodGet, doc.Children[0].ContentURL, nil)
	if status != http.StatusOK || string(body) != "v1" || hdr.Get("Content-Type") != "application/octet-stream" {
		t.Errorf("blob: HTTP %d %q", status, body)
	}

	var v2 wireItem
	tn.ok(http.MethodPatch, "/api/items/"+doc.ID, map[string]any{"fields": map[string]string{}, "content": "v2!", "version": true}, &v2)
	if len(v2.Children) != 2 || v2.Fields["size"] != "3" || (v2.IsEdited != nil && *v2.IsEdited) {
		t.Errorf("addVersion: %+v", v2)
	}

	errs := []struct {
		method, path string
		body         any
		want         int
	}{
		{http.MethodGet, "/api/blobs/" + strings.Repeat("0", 64), nil, http.StatusNotFound},
		{http.MethodGet, "/nope", nil, http.StatusNotFound},
		{http.MethodGet, "/api/whatever", nil, http.StatusNotFound},
		{http.MethodPost, "/api/containers", `{"name":"x","kind":"mail.folder","colour":"red"}`, http.StatusBadRequest},
		{http.MethodPost, "/api/containers/" + cid + "/items", `{"kind":`, http.StatusBadRequest},
		{http.MethodPost, "/api/containers/nope/items", map[string]any{"kind": "mail.message"}, http.StatusNotFound},
		{http.MethodPatch, "/api/items/nope", map[string]any{}, http.StatusNotFound},
		{http.MethodPut, "/api/items/" + doc.ID, map[string]any{}, http.StatusMethodNotAllowed},
		{http.MethodPost, "/api/items/" + doc.ID + "/move", map[string]string{"containerId": "nope"}, http.StatusNotFound},
		{http.MethodPost, "/api/items/" + doc.ID + "/move", `{"to":"x"}`, http.StatusBadRequest},
		{http.MethodPost, "/api/items/" + doc.ID + "/children", `{"kind":1}`, http.StatusBadRequest},
		{http.MethodPatch, "/api/items/" + doc.ID, `{"fields":[]}`, http.StatusBadRequest},
	}
	for _, e := range errs {
		if status, b, _ := tn.do(e.method, e.path, e.body); status != e.want {
			t.Errorf("%s %s: HTTP %d %s, want %d", e.method, e.path, status, b, e.want)
		}
	}
}

func TestMoveAndRemoveChild(t *testing.T) {
	tn := newTenant(t, DefaultProfile())
	src, all := tn.mailbox(2)
	dst := tn.container("mail.folder")
	tn.ok(http.MethodPost, "/api/items/"+all[0]+"/move", map[string]string{"containerId": dst}, nil)
	if a, b := tn.list(src, ""), tn.list(dst, ""); a.Total != 1 || b.Total != 1 || b.Items[0].ID != all[0] {
		t.Errorf("move: src %d dst %d", a.Total, b.Total)
	}
	var w, after wireItem
	tn.ok(http.MethodPost, "/api/items/"+all[1]+"/children", map[string]any{"kind": "mail.attachment", "fields": map[string]string{"name": "a"}}, &w)
	tn.ok(http.MethodDelete, "/api/items/"+all[1]+"/children/"+w.Children[0].ID, nil, &after)
	if len(after.Children) != 0 {
		t.Errorf("child not removed: %+v", after.Children)
	}
}

func TestDeterministicIDs(t *testing.T) {
	a, b := NewServer("t1", DefaultProfile(), t0), NewServer("t1", DefaultProfile(), t0)
	c := NewServer("t2", DefaultProfile(), t0)
	if a.newID("i") != b.newID("i") {
		t.Error("same tenant must produce the same ID sequence")
	}
	if x, y := a.newID("i"), c.newID("i"); x == y || !strings.HasPrefix(x, "i_") {
		t.Errorf("IDs %q %q", x, y)
	}
	if !strings.Contains(a.String(), "t1") {
		t.Errorf("String() = %q", a.String())
	}
}

func TestCollectRequiresPageSize(t *testing.T) {
	p := &Provider{BaseURL: "http://127.0.0.1:0"}
	_, err := p.Collect(context.Background(), &provider.GroundTruth{}, provider.Recipe{}, capture.NewMemory())
	if err == nil || !strings.Contains(err.Error(), "pageSize") {
		t.Errorf("err %v", err)
	}
}

// A zero-value profile (no page-size cap set) must still page normally instead of handing out
// empty pages with a cursor forever.
func TestZeroProfilePagesNormally(t *testing.T) {
	tn := newTenant(t, Profile{})
	cid, want := tn.mailbox(3)
	lr := tn.list(cid, "")
	if got := ids(lr.Items); len(got) != len(want) || lr.NextCursor != "" {
		t.Fatalf("zero profile: items %v next %q, want %d items and no cursor", got, lr.NextCursor, len(want))
	}
}

// A provider that hands back a cursor it already issued would make a naive collector loop
// forever; the collector must stop with an error instead.
func TestCollectorStopsOnRepeatedCursor(t *testing.T) {
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"items":[],"total":1,"nextCursor":"o0","pageSize":10}`)
	}))
	defer hs.Close()
	p := &Provider{BaseURL: hs.URL, Client: hs.Client(), Tenant: "t", MaxRetries: 1}
	gt := &provider.GroundTruth{ContainerIDs: map[string]string{"c": "cid"}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := p.Collect(ctx, gt, provider.Recipe{PageSize: 10}, capture.NewMemory())
	if err == nil || !strings.Contains(err.Error(), "repeated cursor") {
		t.Fatalf("err = %v, want repeated-cursor error", err)
	}
}

func TestReadBackByID(t *testing.T) {
	tn := newTenant(t, DefaultProfile())
	cid, all := tn.mailbox(3)
	tn.ok(http.MethodDelete, "/api/items/"+all[2], nil, nil)

	var rb readBack
	tn.ok(http.MethodGet, "/api/items/"+all[0], nil, &rb)
	if rb.ID != all[0] || rb.Kind != "mail.message" || rb.ContainerID != cid || rb.IsDeleted || rb.Fields["subject"] != "s0" {
		t.Errorf("read back %+v", rb)
	}
	// A read by ID returns a deleted item (flagged) even when listings hide deleted items.
	p := DefaultProfile()
	p.DeletedVisible = false
	tn.srv.SetProfile(p)
	tn.ok(http.MethodGet, "/api/items/"+all[2], nil, &rb)
	if !rb.IsDeleted || rb.DeletedAt == "" {
		t.Errorf("deleted item read back as %+v", rb)
	}
	if status, _, _ := tn.do(http.MethodGet, "/api/items/i_nope", nil); status != http.StatusNotFound {
		t.Errorf("unknown item: HTTP %d, want 404", status)
	}
}

func TestLostItemKnobs(t *testing.T) {
	tn := newTenant(t, DefaultProfile())
	cid, all := tn.mailbox(3)
	cid2, other := tn.mailbox(2)

	p := DefaultProfile()
	p.LostItemID = all[1]
	tn.srv.SetProfile(p)
	if status, _, _ := tn.do(http.MethodGet, "/api/items/"+all[1], nil); status != http.StatusNotFound {
		t.Errorf("lost item read back: HTTP %d, want 404", status)
	}
	if status, _, _ := tn.do(http.MethodPatch, "/api/items/"+all[1], map[string]any{"fields": map[string]string{"subject": "x"}}); status != http.StatusNotFound {
		t.Errorf("lost item edited: HTTP %d, want 404", status)
	}
	if lr := tn.list(cid, ""); lr.Total != 2 || strings.Contains(strings.Join(ids(lr.Items), ","), all[1]) {
		t.Errorf("lost item still listed: %v", ids(lr.Items))
	}

	p = DefaultProfile()
	p.LostItemsPerContainer = 1
	tn.srv.SetProfile(p)
	for _, id := range []string{all[0], other[0]} {
		if status, _, _ := tn.do(http.MethodGet, "/api/items/"+id, nil); status != http.StatusNotFound {
			t.Errorf("first item of a container read back: HTTP %d, want 404", status)
		}
	}
	if got := ids(tn.list(cid, "").Items); strings.Join(got, ",") != all[1]+","+all[2] {
		t.Errorf("listing %v", got)
	}
	if got := ids(tn.list(cid2, "").Items); strings.Join(got, ",") != other[1] {
		t.Errorf("listing %v", got)
	}
	if _, ok := NamedProfiles()["seed-item-lost"]; !ok {
		t.Error("no seed-item-lost profile")
	}
}

func TestVerifySeedReadsEveryItemBack(t *testing.T) {
	tn := newTenant(t, DefaultProfile())
	cid, all := tn.mailbox(2)
	prov := &Provider{BaseURL: tn.hs.URL, Client: tn.hs.Client(), Tenant: "tenant-unit"}
	gt := &provider.GroundTruth{ContainerIDs: map[string]string{"box": cid}, Items: []model.Item{
		{Key: "b", Kind: "mail.message", Container: "box", ProviderID: all[1]},
		{Key: "a", Kind: "mail.message", Container: "box", ProviderID: all[0]},
		{Key: "z", Kind: "mail.message", Container: "box"}, // no provider ID recorded
	}}
	store := capture.NewMemory()
	rb, err := prov.VerifySeed(context.Background(), gt, store)
	if err != nil {
		t.Fatal(err)
	}
	if rb.Method != SeedReadMethod || len(rb.Items) != 3 || rb.Items[0].Key != "a" || rb.Items[1].Key != "b" || rb.Items[2].Key != "z" {
		t.Fatalf("read-back %+v", rb)
	}
	a := rb.Items[0]
	if !a.Found || a.Status != 200 || a.Kind != "mail.message" || a.ContainerID != cid || a.CaptureRef == "" {
		t.Errorf("read of a: %+v", a)
	}
	if _, err := store.Get(a.CaptureRef); err != nil {
		t.Errorf("raw read-back not captured: %v", err)
	}
	if z := rb.Items[2]; z.Found || z.Status != 0 {
		t.Errorf("item without provider ID: %+v", z)
	}

	p := DefaultProfile()
	p.LostItemID = all[1]
	tn.srv.SetProfile(p)
	rb, err = prov.VerifySeed(context.Background(), gt, store)
	if err != nil {
		t.Fatal(err)
	}
	if b := rb.Items[1]; b.Found || b.Status != http.StatusNotFound || b.CaptureRef == "" {
		t.Errorf("lost item read back as %+v", b)
	}
}

// A 5xx on a read-back is retried like a collection request; once retries are used up the item
// counts as not found (unproven), never as present.
func TestVerifySeedRetriesServerErrors(t *testing.T) {
	srv := NewServer("tenant-unit", DefaultProfile(), t0)
	fail := 0
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/items/") && fail > 0 {
			fail--
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		srv.ServeHTTP(w, r)
	}))
	t.Cleanup(hs.Close)
	tn := &tenant{t: t, srv: srv, hs: hs}
	cid, all := tn.mailbox(1)
	gt := &provider.GroundTruth{ContainerIDs: map[string]string{"box": cid},
		Items: []model.Item{{Key: "a", Kind: "mail.message", Container: "box", ProviderID: all[0]}}}
	for _, tc := range []struct {
		fails, retries int
		found          bool
		status         int
	}{{1, 1, true, 200}, {2, 1, false, 503}, {1, 0, false, 503}} {
		fail = tc.fails
		prov := &Provider{BaseURL: hs.URL, Client: hs.Client(), MaxRetries: tc.retries}
		rb, err := prov.VerifySeed(context.Background(), gt, capture.NewMemory())
		if err != nil {
			t.Fatal(err)
		}
		if r := rb.Items[0]; r.Found != tc.found || r.Status != tc.status {
			t.Errorf("%d failure(s), %d retries: found %v status %d", tc.fails, tc.retries, r.Found, r.Status)
		}
	}
}

// VisibilityDelay hides a new item from reads by ID and listings until the delay has passed on
// the visibility clock; writes to it work at once. It applies after a profile switch too.
func TestVisibilityDelay(t *testing.T) {
	var offset atomic.Int64 // nanoseconds after t0; read by the server's goroutine
	tn := newTenant(t, DefaultProfile())
	tn.srv.SetVisibilityClock(func() time.Time { return t0.Add(time.Duration(offset.Load())) })
	cid := tn.container("mail.folder")
	it := tn.create(cid, "mail.message", map[string]string{"subject": "lag"})
	p := DefaultProfile()
	p.VisibilityDelay = time.Second
	tn.srv.SetProfile(p)
	read := func() int { s, _, _ := tn.do(http.MethodGet, "/api/items/"+it.ID, nil); return s }
	if s := read(); s != http.StatusNotFound || len(tn.list(cid, "").Items) != 0 {
		t.Fatalf("settling item visible: HTTP %d", s)
	}
	if s, _, _ := tn.do(http.MethodPatch, "/api/items/"+it.ID, map[string]any{"fields": map[string]string{"subject": "x"}}); s != http.StatusOK {
		t.Errorf("write to a settling item: HTTP %d", s)
	}
	offset.Store(int64(999 * time.Millisecond))
	if read() != http.StatusNotFound {
		t.Error("visible before the delay")
	}
	offset.Store(int64(time.Second))
	if s := read(); s != http.StatusOK || len(tn.list(cid, "").Items) != 1 {
		t.Errorf("not visible at the delay: HTTP %d", s)
	}
}

// LostAtFirstListing: the first item of a container reads back until that container is listed,
// and is gone from then on; other containers are unaffected until they are listed.
func TestLostAtFirstListing(t *testing.T) {
	p := DefaultProfile()
	p.LostAtFirstListing = 1
	tn := newTenant(t, p)
	c1, c2 := tn.container("mail.folder"), tn.container("mail.folder")
	a := tn.create(c1, "mail.message", map[string]string{"subject": "a"})
	tn.create(c1, "mail.message", map[string]string{"subject": "b"})
	c := tn.create(c2, "mail.message", map[string]string{"subject": "c"})
	read := func(id string) int { s, _, _ := tn.do(http.MethodGet, "/api/items/"+id, nil); return s }
	if read(a.ID) != http.StatusOK || read(c.ID) != http.StatusOK {
		t.Fatal("items lost before any listing")
	}
	if n := len(tn.list(c1, "").Items); n != 1 {
		t.Errorf("first listing returned %d items, want 1", n)
	}
	if read(a.ID) != http.StatusNotFound || read(c.ID) != http.StatusOK {
		t.Errorf("after listing c1: a HTTP %d (want 404), c HTTP %d (want 200)", read(a.ID), read(c.ID))
	}
}

// The simulator declares its settle window, and it is valid.
func TestSeedSettleWindow(t *testing.T) {
	w := (&Provider{}).SeedSettleWindow()
	if w == nil || *w != SeedSettle || w.Validate() != nil {
		t.Fatalf("settle window %+v", w)
	}
	w.WindowMillis = 1 // a copy: the declared value cannot be changed through it
	if SeedSettle.WindowMillis != 2000 {
		t.Error("declared window changed through the returned copy")
	}
}

// SilentListingCap: one listing returns at most N items across all its pages, oldest first, with
// no next cursor and a total that agrees; reads by ID still work. Off (0), the same container
// pages to the end.
func TestSilentListingCap(t *testing.T) {
	listAll := func(tn *tenant, cid string, limit int) (got []string, totals []int, pages int) {
		cursor := ""
		for {
			q := "limit=" + strconv.Itoa(limit)
			if cursor != "" {
				q += "&cursor=" + cursor
			}
			lr := tn.list(cid, q)
			got, totals, pages = append(got, ids(lr.Items)...), append(totals, lr.Total), pages+1
			if lr.NextCursor == "" {
				return got, totals, pages
			}
			cursor = lr.NextCursor
		}
	}
	for _, tc := range []struct {
		name       string
		cap, items int
		wantItems  int
	}{
		{"off", 0, 6, 6},
		{"below cap", 5, 4, 4},
		{"at cap", 5, 5, 5},
		{"above cap", 5, 6, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := DefaultProfile()
			p.SilentListingCap = tc.cap
			tn := newTenant(t, p)
			cid := tn.container("chat.channel")
			var created []string
			for i := 0; i < tc.items; i++ {
				created = append(created, tn.create(cid, "chat.message", map[string]string{"text": "m" + strconv.Itoa(i)}).ID)
			}
			got, totals, _ := listAll(tn, cid, 2)
			if strings.Join(got, ",") != strings.Join(created[:tc.wantItems], ",") {
				t.Errorf("listed %v, want the oldest %d of %v", got, tc.wantItems, created)
			}
			for _, tot := range totals {
				if tot != tc.wantItems {
					t.Errorf("reported total %d, want %d (a silent cap reports what it returns)", tot, tc.wantItems)
				}
			}
			for _, id := range created {
				if s, _, _ := tn.do(http.MethodGet, "/api/items/"+id, nil); s != http.StatusOK {
					t.Errorf("read by ID of %s: HTTP %d", id, s)
				}
			}
		})
	}
}

// The named profile and the registry entry agree on the simulator's silent cap.
func TestSilentCapProfileMatchesRegistryEntry(t *testing.T) {
	p, ok := NamedProfiles()[SilentCapProfile]
	if !ok || p.SilentListingCap != SilentCapItems || p.Name != SilentCapProfile {
		t.Fatalf("profile %+v", p)
	}
	if DefaultProfile().SilentListingCap != 0 {
		t.Fatal("the baseline must not cap listings")
	}
	caps := Caps()
	if len(caps) != 1 || caps[0].ID != SilentCapID || caps[0].Items != SilentCapItems || caps[0].ExpectedCount(SilentCapItems+1) != SilentCapItems {
		t.Fatalf("caps %+v", caps)
	}
	if _, ok := Catalogue()[caps[0].Kind]; !ok {
		t.Fatalf("cap kind %q not in the catalogue", caps[0].Kind)
	}
}

// The export path (the simulator's second official path, ADR-0017) returns every item of a
// container in one response, oldest first, with a total that agrees with what it returns.
// Under ExportDropsNewest it silently leaves the newest item out; the listing still returns it.
func TestExportPath(t *testing.T) {
	tn := newTenant(t, DefaultProfile())
	cid, want := tn.mailbox(4)
	var er exportResp
	tn.ok(http.MethodGet, "/api/containers/"+cid+"/export", nil, &er)
	if got := ids(er.Items); !reflect.DeepEqual(got, want) || er.Total != len(want) {
		t.Fatalf("export items %v total %d, want %v", got, er.Total, want)
	}

	tn.srv.SetProfile(NamedProfiles()[ExportDropsProfile])
	er = exportResp{}
	tn.ok(http.MethodGet, "/api/containers/"+cid+"/export", nil, &er)
	if got := ids(er.Items); !reflect.DeepEqual(got, want[:3]) || er.Total != 3 {
		t.Fatalf("export-drops-item: items %v total %d, want %v and a total that hides the loss", got, er.Total, want[:3])
	}
	if got := ids(tn.list(cid, "").Items); !reflect.DeepEqual(got, want) {
		t.Fatalf("export-drops-item changed the listing: %v", got)
	}
	if status, _, _ := tn.do(http.MethodGet, "/api/containers/nope/export", nil); status != http.StatusNotFound {
		t.Errorf("unknown container: HTTP %d", status)
	}
}

// Collect with MethodExport issues one export request per container (no paging) and records the
// reported totals; an unknown method is refused.
func TestCollectExport(t *testing.T) {
	tn := newTenant(t, DefaultProfile())
	cid, want := tn.mailbox(3)
	p := &Provider{BaseURL: tn.hs.URL, Client: tn.hs.Client(), Tenant: "tenant-unit", MaxRetries: 1}
	gt := &provider.GroundTruth{ContainerIDs: map[string]string{"inbox": cid}}
	col, err := p.Collect(context.Background(), gt, provider.Recipe{Name: "sim-export-all", Method: MethodExport}, capture.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range col.Items {
		got = append(got, it.ProviderID)
	}
	if !reflect.DeepEqual(got, want) || len(col.Telemetry.Requests) != 1 || col.Telemetry.ReportedTotals["inbox"] != 3 ||
		!strings.Contains(col.Telemetry.Requests[0].Endpoint, "/api/containers/"+cid+"/export?") {
		t.Fatalf("items %v, requests %+v, totals %v", got, col.Telemetry.Requests, col.Telemetry.ReportedTotals)
	}
	if _, err := p.Collect(context.Background(), gt, provider.Recipe{Method: "delta", PageSize: 10}, capture.NewMemory()); err == nil ||
		!strings.Contains(err.Error(), "delta") {
		t.Errorf("unknown method: %v", err)
	}
}
