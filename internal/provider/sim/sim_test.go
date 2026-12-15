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
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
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
			if tn.srv.Profile() != p {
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
