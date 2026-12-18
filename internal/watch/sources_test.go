package watch

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
)

// Tests of the msgraph-metadata (OpenAPI, CSDL with descriptions) and Admin SDK Discovery sources
// (PRD F-WAT-02, FR-WAT-01). The documents are recorded excerpts of the real ones and synthetic
// edits of them (testdata/sources/README.md), served by an httptest server and fetched with the
// production HTTPFetcher.

// sampleServer serves testdata/sources files by name; set swaps what a path serves, fail makes a
// path answer 503.
type sampleServer struct {
	*httptest.Server
	mu    sync.Mutex
	files map[string]string // URL path -> testdata file
	fail  map[string]bool
	hits  map[string]int
}

func newSampleServer(t *testing.T, files map[string]string) *sampleServer {
	t.Helper()
	s := &sampleServer{files: files, fail: map[string]bool{}, hits: map[string]int{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		name, fail := s.files[r.URL.Path], s.fail[r.URL.Path]
		s.hits[r.URL.Path]++
		s.mu.Unlock()
		if fail {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		b, err := os.ReadFile(filepath.Join("testdata", "sources", name))
		if err != nil || name == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *sampleServer) set(path, file string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[path] = file
}

func (s *sampleServer) setFail(path string, fail bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail[path] = fail
}

// realSource returns the entry of the committed sources file, pointed at the test server.
func realSource(t *testing.T, id, url string) Source {
	t.Helper()
	srcs, err := LoadSources(filepath.Join("..", "..", "fixtures", "watch", "sources.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range srcs {
		if s.ID == id {
			s.URL = url
			return s
		}
	}
	t.Fatalf("source %s is not in fixtures/watch/sources.yaml", id)
	return Source{}
}

func hasReason(reasons []string, prefix, pathPart string) bool {
	for _, r := range reasons {
		if strings.HasPrefix(r, prefix+": ") && strings.Contains(r, pathPart) {
			return true
		}
	}
	return false
}

func TestCommittedSourcesIncludeMetadataAndAdminSDK(t *testing.T) {
	srcs, err := LoadSources(filepath.Join("..", "..", "fixtures", "watch", "sources.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"msgraph-metadata-openapi":  "https://raw.githubusercontent.com/microsoftgraph/msgraph-metadata/master/openapi/v1.0/openapi.yaml",
		"msgraph-metadata-csdl":     "https://raw.githubusercontent.com/microsoftgraph/msgraph-metadata/master/clean_v10_metadata/cleanMetadataWithDescriptionsv1.0.xml",
		"admin-reports-discovery":   "https://www.googleapis.com/discovery/v1/apis/admin/reports_v1/rest",
		"admin-directory-discovery": "https://www.googleapis.com/discovery/v1/apis/admin/directory_v1/rest",
		"gmail-discovery":           "https://www.googleapis.com/discovery/v1/apis/gmail/v1/rest",
	}
	for _, s := range srcs {
		if u, ok := want[s.ID]; ok {
			if s.URL != u || s.Citation == "" {
				t.Errorf("%s: url %s citation %q", s.ID, s.URL, s.Citation)
			}
			delete(want, s.ID)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing sources %v", want)
	}
}

// The three new spec sources, polled twice through HTTP: the first poll stores the recorded
// excerpt as the baseline, the second records the synthetic edits as one change each, with the
// drift-candidate flags the rules give and nothing flagged outside the focus.
func TestMetadataAndAdminSDKSourcesDiff(t *testing.T) {
	srv := newSampleServer(t, map[string]string{
		"/openapi.yaml": "msgraph-openapi-v1.0.excerpt.yaml",
		"/csdl.xml":     "msgraph-csdl-v1.0.excerpt.xml",
		"/reports.json": "admin-reports-v1.excerpt.json",
	})
	srcs := []Source{
		realSource(t, "msgraph-metadata-openapi", srv.URL+"/openapi.yaml"),
		realSource(t, "msgraph-metadata-csdl", srv.URL+"/csdl.xml"),
		realSource(t, "admin-reports-discovery", srv.URL+"/reports.json"),
	}
	w := &Watcher{Dir: t.TempDir(), Fetcher: HTTPFetcher{Client: srv.Client()}}
	now := time.Date(2026, 12, 18, 6, 0, 0, 0, time.UTC)
	res, err := w.Poll(ctx, srcs, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res {
		if r.Err != "" || !r.Baseline || r.New != 0 {
			t.Fatalf("baseline poll %+v", r)
		}
	}
	srv.set("/openapi.yaml", "msgraph-openapi-v1.0.changed.yaml")
	srv.set("/csdl.xml", "msgraph-csdl-v1.0.changed.xml")
	srv.set("/reports.json", "admin-reports-v1.changed.json")
	res, err = w.Poll(ctx, srcs, now.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res {
		if r.Err != "" || r.New != 1 || r.Candidates != 1 {
			t.Fatalf("second poll %+v", r)
		}
	}
	changes, err := LoadChanges(w.Dir)
	if err != nil || len(changes) != 3 {
		t.Fatalf("changes %v %d", err, len(changes))
	}
	by := map[string]Change{}
	for _, c := range changes {
		by[c.Source] = c
	}

	oa := by["msgraph-metadata-openapi"]
	if oa.Kind != ChangeSpecDiff || oa.Providers[0] != "m365" || !strings.Contains(oa.Title, "in focus") {
		t.Errorf("openapi change %+v", oa)
	}
	for _, want := range [][2]string{
		{"enum value added", `components.schemas.microsoft\.graph\.importance.enum[urgent]`},
		{"paging introduced or extended", `paths./me/messages.get.parameters[query:$skiptoken].name`},
		{"description text about a limit changed", `components.schemas.microsoft\.graph\.message.allOf[1].properties.bodyPreview.description`},
	} {
		if !hasReason(oa.Candidate, want[0], want[1]) {
			t.Errorf("openapi: no %q flag on %s in %v", want[0], want[1], oa.Candidate)
		}
	}
	// The edit outside the focus is recorded as the changed hash of its component, unflagged.
	foundHash := false
	for _, d := range oa.Diffs {
		if d.Path == `components.schemas.microsoft\.graph\.admin#sha256` && d.Op == OpChanged {
			foundHash = true
		}
	}
	if !foundHash || len(oa.Candidate) != 3 {
		t.Errorf("out-of-focus edit: hash diff %v, candidates %v", foundHash, oa.Candidate)
	}

	cs := by["msgraph-metadata-csdl"]
	if !hasReason(cs.Candidate, "enum value added", "EnumType[importance].Member[urgent]") ||
		!hasReason(cs.Candidate, "description text about a limit changed", "EntityType[message].Property[bodyPreview]") || len(cs.Candidate) != 2 {
		t.Errorf("csdl candidates %v", cs.Candidate)
	}
	if cs.DiffCount < 3 { // the accessReviewScheduleDefinition edit is recorded too
		t.Errorf("csdl diffs %d", cs.DiffCount)
	}

	ad := by["admin-reports-discovery"]
	if ad.PrevRevision != "20261215" || ad.Revision != "20261216" || !strings.Contains(ad.Title, "revision 20261215 → 20261216") {
		t.Errorf("reports revision %+v", ad)
	}
	if !hasReason(ad.Candidate, "bound or default value changed", "parameters.maxResults.maximum") ||
		!hasReason(ad.Candidate, "enum value added", "applicationName.enum[example_synthetic_app]") {
		t.Errorf("reports candidates %v", ad.Candidate)
	}

	// Changes link to drift observed in a fixture stream of the same provider (FR-WAT-04): a
	// confirmed drift on the M365 mail fixture suggests the two Graph description changes, and one
	// on a Gmail fixture the Admin SDK change.
	evs := []drift.Event{
		{Stream: "m365/mail/m365-mail-core/default", Signature: "COMP-001|inbox|m-17||", Rule: "COMP-001", From: drift.Suspected, To: drift.Confirmed, RunID: "r2", At: "2026-12-19T07:00:00Z"},
		{Stream: "gmail/mail/gmail-messages-core/default", Signature: "COMP-001|INBOX|g-3||", Rule: "COMP-001", From: drift.Suspected, To: drift.Confirmed, RunID: "r3", At: "2026-12-19T08:00:00Z"},
	}
	sug := Suggest(changes, evs, 7*24*time.Hour)
	got := map[string][]string{}
	for _, s := range sug {
		got[s.Stream] = append(got[s.Stream], by2(changes, s.ChangeID))
	}
	if strings.Join(got[evs[0].Stream], ",") != "msgraph-metadata-csdl,msgraph-metadata-openapi" && strings.Join(got[evs[0].Stream], ",") != "msgraph-metadata-openapi,msgraph-metadata-csdl" {
		t.Errorf("m365 suggestions %v", got)
	}
	if strings.Join(got[evs[1].Stream], ",") != "admin-reports-discovery" {
		t.Errorf("gmail suggestions %v", got)
	}
}

func by2(changes []Change, id string) string {
	for _, c := range changes {
		if c.ID == id {
			return c.Source
		}
	}
	return ""
}

// FR-WAT-01: a source that cannot be fetched is recorded once when it starts failing and once
// when it recovers, however many polls fail in between; healthy sources record nothing.
func TestSourceFailureEpisodesRecordedOnce(t *testing.T) {
	srv := newSampleServer(t, map[string]string{
		"/reports.json": "admin-reports-v1.excerpt.json",
		"/csdl.xml":     "msgraph-csdl-v1.0.excerpt.xml",
	})
	srcs := []Source{
		realSource(t, "admin-reports-discovery", srv.URL+"/reports.json"),
		realSource(t, "msgraph-metadata-csdl", srv.URL+"/csdl.xml"),
	}
	w := &Watcher{Dir: t.TempDir(), Fetcher: HTTPFetcher{Client: srv.Client()}}
	now := time.Date(2026, 12, 18, 6, 0, 0, 0, time.UTC)
	poll := func(h int) []SourceResult {
		t.Helper()
		res, err := w.Poll(ctx, srcs, now.Add(time.Duration(h)*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	poll(0)
	if evs, err := LoadSourceEvents(w.Dir); err != nil || len(evs) != 0 {
		t.Fatalf("healthy poll recorded events: %v %v", evs, err)
	}
	srv.setFail("/reports.json", true)
	for h := 1; h <= 3; h++ { // three failed polls, one episode
		if res := poll(h); !strings.Contains(res[0].Err, "HTTP 503") || res[1].Err != "" {
			t.Fatalf("poll %d: %+v", h, res)
		}
	}
	evs, err := LoadSourceEvents(w.Dir)
	if err != nil || len(evs) != 1 {
		t.Fatalf("events %v %+v", err, evs)
	}
	f := evs[0].Event
	if f.Source != "admin-reports-discovery" || f.State != SourceFailing || f.FailingSince != "2026-12-18T07:00:00Z" ||
		!strings.Contains(f.Error, "HTTP 503") || strings.Join(f.Providers, ",") != "gmail,gdrive" {
		t.Errorf("failing event %+v", f)
	}
	srv.setFail("/reports.json", false)
	poll(4)
	poll(5) // healthy again: nothing more
	evs, _ = LoadSourceEvents(w.Dir)
	if len(evs) != 2 {
		t.Fatalf("events after recovery %+v", evs)
	}
	r := evs[1].Event
	if r.State != SourceRecovered || r.FailingSince != "2026-12-18T07:00:00Z" || r.At != "2026-12-18T10:00:00Z" || r.Failures != 3 {
		t.Errorf("recovered event %+v", r)
	}
	// A new outage is a new episode.
	srv.setFail("/reports.json", true)
	poll(6)
	if evs, _ = LoadSourceEvents(w.Dir); len(evs) != 3 || evs[2].Event.State != SourceFailing || evs[2].Hash == evs[0].Hash {
		t.Errorf("second episode %+v", evs)
	}
	// The log is hash-chained: an edited line is refused.
	p := SourceEventLogPath(w.Dir)
	b, _ := os.ReadFile(p)
	if err := os.WriteFile(p, []byte(strings.Replace(string(b), "HTTP 503", "HTTP 504", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSourceEvents(w.Dir); err == nil {
		t.Error("edited source-event log accepted")
	}
	if _, err := w.Poll(ctx, srcs, now.Add(7*time.Hour)); err == nil {
		t.Error("poll over a broken source-event log accepted")
	}
}

// A crash between the event and the source state must not record the episode twice: whether a
// source is failing is read from the log.
func TestSourceFailureEpisodeSurvivesLostState(t *testing.T) {
	srv := newSampleServer(t, map[string]string{"/reports.json": "admin-reports-v1.excerpt.json"})
	srv.setFail("/reports.json", true)
	src := []Source{realSource(t, "admin-reports-discovery", srv.URL+"/reports.json")}
	w := &Watcher{Dir: t.TempDir(), Fetcher: HTTPFetcher{Client: srv.Client()}}
	now := time.Date(2026, 12, 18, 6, 0, 0, 0, time.UTC)
	if _, err := w.Poll(ctx, src, now); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(w.Dir, "sources")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Poll(ctx, src, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if evs, _ := LoadSourceEvents(w.Dir); len(evs) != 1 {
		t.Errorf("events %+v", evs)
	}
}

func TestFlattenOpenAPI(t *testing.T) {
	doc := `openapi: 3.0.4
info: {title: t, version: v1}
paths:
  /me/messages:
    get:
      parameters:
        - {name: $top, in: query, schema: {type: integer, maximum: 999}}
        - $ref: '#/components/parameters/skip'
      tags: [me.message, mail]
  /admin:
    get: {summary: Get admin}
components:
  schemas:
    microsoft.graph.message:
      properties:
        id: {type: string}
`
	focus := []string{"paths./me/messages", `components.schemas.microsoft\.graph\.message.`}
	f, err := FlattenOpenAPI([]byte(doc), focus)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		`paths./me/messages.get.parameters[query:$top].schema.maximum`:              "999",
		`paths./me/messages.get.parameters[$ref=#/components/parameters/skip].$ref`: `"#/components/parameters/skip"`,
		`paths./me/messages.get.tags[mail]`:                                         "true",
		`components.schemas.microsoft\.graph\.message.properties.id.type`:           `"string"`,
		`info.title`: `"t"`,
	} {
		if f[k] != v {
			t.Errorf("%s = %q, want %q", k, f[k], v)
		}
	}
	if _, ok := f["paths./admin#sha256"]; !ok || f["paths./admin.get.summary"] != "" {
		t.Errorf("out-of-focus path not summarised: %v", f)
	}
	// Reordering keys and list elements keyed by name changes nothing.
	re := strings.Replace(doc, "        - {name: $top, in: query, schema: {type: integer, maximum: 999}}\n        - $ref: '#/components/parameters/skip'\n",
		"        - $ref: '#/components/parameters/skip'\n        - {in: query, schema: {maximum: 999, type: integer}, name: $top}\n", 1)
	re = strings.Replace(re, "    get: {summary: Get admin}", "    get:\n      summary: Get admin", 1)
	g, err := FlattenOpenAPI([]byte(re), focus)
	if err != nil || len(DiffSpecs(f, g)) != 0 {
		t.Errorf("reordered document differs: %v %v", err, DiffSpecs(f, g))
	}
	// A change outside the focus changes the entry's hash.
	h, _ := FlattenOpenAPI([]byte(strings.Replace(doc, "Get admin", "Get the admin", 1)), focus)
	if d := DiffSpecs(f, h); len(d) != 1 || d[0].Path != "paths./admin#sha256" {
		t.Errorf("out-of-focus change: %v", d)
	}
	for name, bad := range map[string]string{
		"not openapi 3": "swagger: '2.0'\npaths: {}\n",
		"anchor":        "openapi: 3.0.0\ninfo: &i {title: t}\nx: *i\n",
		"two documents": "openapi: 3.0.0\n---\nopenapi: 3.0.0\n",
		"duplicate key": "openapi: 3.0.0\ninfo: {}\ninfo: {}\n",
		"not a mapping": "- a\n",
		"not yaml":      "openapi: [\n",
	} {
		if _, err := FlattenOpenAPI([]byte(bad), nil); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestOpenAPICandidateRules(t *testing.T) {
	for _, c := range []struct {
		d    Diff
		want string
	}{
		{Diff{Path: `paths./me/messages.get.parameters[query:$skiptoken].name`, Op: OpAdded}, "paging introduced or extended"},
		{Diff{Path: `components.schemas.x.properties.@odata\.nextLink.type`, Op: OpAdded}, "paging introduced or extended"},
		{Diff{Path: `paths./me/messages.get.x-ms-pageable.nextLinkName`, Op: OpAdded}, "paging introduced or extended"},
		{Diff{Path: `components.schemas.x.x-ms-deprecation.date`, Op: OpAdded}, "deprecation"},
		{Diff{Path: `components.schemas.x.properties.size.type`, Op: OpRemoved}, "property type changed or removed"},
		{Diff{Path: `resources.a.methods.list.parameters.maxResults.maximum`, Op: OpChanged}, "bound or default value changed"},
		// negatives
		{Diff{Path: `paths./me/messages.get.parameters[query:$select].name`, Op: OpAdded}, ""},
		{Diff{Path: `components.schemas.x.properties.size.type`, Op: OpAdded}, ""},
		{Diff{Path: `resources.a.methods.list.parameters.maxResults.maximum`, Op: OpRemoved}, ""},
		{Diff{Path: `paths./admin#sha256`, Op: OpChanged}, ""},
	} {
		if got := openAPICandidate(c.d); got != c.want {
			t.Errorf("%+v: %q, want %q", c.d, got, c.want)
		}
	}
}
