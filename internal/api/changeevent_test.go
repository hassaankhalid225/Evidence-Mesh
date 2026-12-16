package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/changeevent"
	"github.com/hassaankhalid225/evidence-mesh/internal/watch"
)

func changeEventURL(stream, sig string) string {
	return "/api/v1/drift/issues/change-event?stream=" + url.QueryEscape(stream) + "&signature=" + url.QueryEscape(sig)
}

// The API serves the same bytes as `emctl changeevent --store` (changeevent.FromStore) for the
// same store, change watcher and trust material, as JSON and as HTML, as attachments with a strong
// ETag; a caller with no authentication configured (loopback: read only) can export.
func TestChangeEventEndpoint(t *testing.T) {
	ts := newTestStore(t)
	iss := decode[DriftIssuesResponse](t, get(t, newServer(t, ts.root, Options{}), "/api/v1/drift/issues?status=all")).Issues[0]

	dir := newWatchDir(t)
	cs, err := watch.LoadChanges(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := watch.RecordLink(dir, watch.Link{ChangeID: "000000000000000000000002", Stream: iss.Stream, Signature: iss.Signature,
		Type: watch.LinkCandidate, Linker: "A. Analyst", Rationale: "enum change in the same week as the drift", At: "2026-12-02T10:00:00Z"}, cs); err != nil {
		t.Fatal(err)
	}
	s := newServer(t, ts.root, Options{WatchDir: dir})
	opts, _, p := s.orgs[0].verifyOptions()
	if p != nil {
		t.Fatal(p)
	}
	ev, err := changeevent.FromStore(ts.root, iss.Stream, iss.Signature, dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	wantJSON, err := changeevent.JSON(ev)
	if err != nil {
		t.Fatal(err)
	}
	wantHTML, err := changeevent.RenderHTML(ev)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		query, media, ext, csp string
		want                   []byte
	}{
		{"", mediaJSON, ".json", cspJSON, wantJSON},
		{"&format=json", mediaJSON, ".json", cspJSON, wantJSON},
		{"&format=html", mediaHTML, ".html", cspReport, wantHTML},
	} {
		rec := get(t, s, changeEventURL(iss.Stream, iss.Signature)+c.query)
		h := rec.Header()
		if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), c.want) {
			t.Fatalf("%q: status %d, body equal to emctl's: %v", c.query, rec.Code, bytes.Equal(rec.Body.Bytes(), c.want))
		}
		if h.Get("Content-Type") != c.media || h.Get(headerContentSecurityPolicy) != c.csp || h.Get(headerETag) != etagOf(c.want) ||
			h.Get("Content-Disposition") != `attachment; filename="`+changeevent.FileStem(ev)+c.ext+`"` {
			t.Errorf("%q: headers %v", c.query, h)
		}
	}
	if len(ev.ProviderChanges.Links) != 1 || ev.ProviderChanges.Links[0].Change.Title != "example-spec: 1 change(s)" || !ev.Source.RunPacks.Verified || len(ev.Runs) != 3 {
		t.Errorf("event: %+v %+v", ev.ProviderChanges, ev.Source.RunPacks)
	}

	// A tampered link log: no Change Event at all (the issue detail still shows the issue).
	b, err := os.ReadFile(watch.LinkLogPath(dir)) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(watch.LinkLogPath(dir), []byte(strings.Replace(string(b), "A. Analyst", "B. Analyst", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	problem(t, get(t, s, changeEventURL(iss.Stream, iss.Signature)), http.StatusServiceUnavailable, ProblemWatchUnverified)
	if rec := get(t, s, detailURL(iss.Stream, iss.Signature)); rec.Code != http.StatusOK {
		t.Errorf("issue detail with a tampered link log: %d", rec.Code)
	}

	// A tampered pack of a run that recorded a transition: 409, and the detail names no path.
	bad := copyStore(t, ts.root)
	flipByte(t, bad+"/runs/"+ts.chat[2]+"/manifest.json", `"runId":"r`)
	p409 := problem(t, get(t, newServer(t, bad, Options{}), changeEventURL(iss.Stream, iss.Signature)), http.StatusConflict, ProblemPackNotVerified)
	if strings.Contains(p409.Detail, bad) {
		t.Errorf("409 detail names a server path: %s", p409.Detail)
	}
}

// The OpenAPI components ChangeEvent* are the JSON Schema file with $defs as components.
func TestChangeEventSchemaMatchesOpenAPI(t *testing.T) {
	sp := loadSpec(t)
	comps := sp.root["components"].(map[string]any)["schemas"].(map[string]any)
	var file map[string]any
	dec := json.NewDecoder(bytes.NewReader(changeevent.Schema()))
	dec.UseNumber()
	if err := dec.Decode(&file); err != nil {
		t.Fatal(err)
	}
	var tr func(v any) any
	tr = func(v any) any {
		switch x := v.(type) {
		case map[string]any:
			out := map[string]any{}
			for k, c := range x {
				if s, ok := c.(string); ok && k == "$ref" {
					out[k] = strings.Replace(s, "#/$defs/", "#/components/schemas/", 1)
					continue
				}
				out[k] = tr(c)
			}
			return out
		case []any:
			out := make([]any, len(x))
			for i, c := range x {
				out[i] = tr(c)
			}
			return out
		}
		return v
	}
	want := map[string]any{}
	for k, v := range file["$defs"].(map[string]any) {
		want[k] = tr(v)
	}
	root := map[string]any{}
	for k, v := range file {
		switch k {
		case "$schema", "$id", "title", "$defs":
		default:
			root[k] = v
		}
	}
	want["ChangeEvent"] = tr(root)
	var got []string
	for name := range comps {
		if strings.HasPrefix(name, "ChangeEvent") {
			got = append(got, name)
		}
	}
	sort.Strings(got)
	var names []string
	for name := range want {
		names = append(names, name)
	}
	sort.Strings(names)
	if !reflect.DeepEqual(got, names) {
		t.Fatalf("openapi.yaml ChangeEvent* components %v, schema file %v", got, names)
	}
	for _, name := range names {
		if !reflect.DeepEqual(normalize(t, comps[name]), normalize(t, want[name])) {
			t.Errorf("components/schemas/%s differs from internal/changeevent/change-event-v1.schema.json", name)
		}
	}
}
