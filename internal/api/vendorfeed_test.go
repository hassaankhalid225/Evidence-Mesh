package api

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/apitoken"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/watch"
)

// F-FEED-03 / FR-FEED-03: the vendor feed preview returns, for each issue, the signature, the
// before/after items, the reproduction fixture and the signed manifests; it needs --vendor-feed
// and the permission feed:vendor; suspected issues only on opt-in.
func TestVendorFeed(t *testing.T) {
	ts := newTestStore(t)
	file := filepath.Join(t.TempDir(), "tokens.jsonl")
	tokens := map[string]string{}
	for _, sc := range []string{"feed:vendor", "read", "feed:read"} {
		tok, err := apitoken.AddScoped(file, strings.ReplaceAll(sc, ":", "-"), fixedNow, time.Time{}, []string{sc})
		if err != nil {
			t.Fatal(err)
		}
		tokens[sc] = tok
	}
	s := newServer(t, ts.root, Options{APITokensFile: file, VendorFeed: true, PublicURL: "https://em.example.test", SPA: testSPA()})
	bearer := func(target, scope string) *httptest.ResponseRecorder {
		return do(t, s, http.MethodGet, target, "Authorization", "Bearer "+tokens[scope])
	}
	get := func(target string) VendorFeed {
		t.Helper()
		rec := do(t, s, http.MethodGet, target, "Authorization", "Bearer "+tokens["feed:vendor"])
		return decode[VendorFeed](t, rec)
	}

	f := get("/api/v1/vendor-feed.json")
	if f.Schema != VendorFeedSchema || !f.Preview || f.Notice != VendorFeedNotice || !f.Ledger.Verified || f.IncludesSuspected || f.Provider != "" {
		t.Fatalf("header %+v", f)
	}
	if !strings.Contains(f.Notice, "Product preview") {
		t.Fatal("the notice does not label the feed a preview")
	}
	// The same issues as the issue list without suspected ones, each with its full detail.
	readerGet := func(target string) *httptest.ResponseRecorder { return bearer(target, "read") }
	var all DriftIssuesResponse
	if err := json.NewDecoder(readerGet("/api/v1/drift/issues?status=all").Body).Decode(&all); err != nil {
		t.Fatal(err)
	}
	want := 0
	for _, is := range all.Issues {
		if is.Status != "suspected" {
			want++
		}
	}
	if want == 0 || len(f.Items)+f.ItemsOmitted != want {
		t.Fatalf("%d items + %d omitted, want %d issues", len(f.Items), f.ItemsOmitted, want)
	}
	for _, it := range f.Items {
		var d DriftIssueDetail
		if err := json.NewDecoder(readerGet(detailURL(it.Issue.Stream, it.Issue.Signature)).Body).Decode(&d); err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(it.Issue) != fmt.Sprint(d.Issue) || it.FirstSeenRun.RunID != d.FirstSeenRun.RunID || len(it.Items) != len(d.Items) || len(it.Events) != len(d.Events) {
			t.Fatalf("item %+v differs from the issue detail %+v", it.Issue, d.Issue)
		}
		if !strings.HasPrefix(it.Issue.Stream, it.Provider+"/"+it.EvidenceType+"/") {
			t.Errorf("provider %q / evidence type %q of stream %q", it.Provider, it.EvidenceType, it.Issue.Stream)
		}
		if it.Link != watch.AppIssueLink("https://em.example.test", it.Issue.Stream, it.Issue.Signature) {
			t.Errorf("link %q", it.Link)
		}
		// Before and after: at least one affected item with both sides from verified packs.
		both := false
		for _, ai := range it.Items {
			both = both || (ai.Before != nil && ai.After != nil)
		}
		if !both {
			t.Errorf("%s: no item with a before and an after record", it.Issue.Signature)
		}
		// Reproduction fixture: the first run's fixture set and recipe, and the expected record
		// of each affected fixture item.
		r := it.Reproduction
		if r == nil || r.RunID != it.FirstSeenRun.RunID || r.Fixture.Name == "" || r.Recipe.Provider != it.Provider || len(r.GroundTruthRoot) != 64 {
			t.Fatalf("reproduction %+v", r)
		}
		for _, e := range r.Expected {
			if e.Record == nil || e.Record.Key != e.Key {
				t.Errorf("expected record %+v", e)
			}
		}
		// Signed manifests: the envelope's payload hashes to the manifest hash the ledger records.
		roles := []string{}
		for _, m := range it.Manifests {
			roles = append(roles, m.Role)
			var env evidence.Envelope
			if err := json.Unmarshal(m.Envelope, &env); err != nil || len(env.Signatures) == 0 {
				t.Fatalf("%s envelope: %v", m.Role, err)
			}
			payload, err := base64.StdEncoding.DecodeString(env.Payload)
			if err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(payload)
			if hex.EncodeToString(sum[:]) != m.ManifestSHA256 {
				t.Errorf("%s: payload hash differs from the ledger's manifest hash", m.Role)
			}
		}
		if strings.Join(roles, ",") != "baseline,firstSeen,lastSeen" {
			t.Errorf("manifest roles %v", roles)
		}
	}

	// Filters, limit and opt-in.
	prov := f.Items[0].Provider
	if g := get("/api/v1/vendor-feed.json?provider=" + prov); len(g.Items) == 0 || g.Provider != prov {
		t.Errorf("provider filter: %+v", g)
	}
	if g := get("/api/v1/vendor-feed.json?provider=nobody"); len(g.Items) != 0 || g.ItemsOmitted != 0 {
		t.Errorf("unknown provider: %d items", len(g.Items))
	}
	if g := get("/api/v1/vendor-feed.json?limit=1"); len(g.Items) != 1 || g.ItemsOmitted != want-1 || fmt.Sprint(g.Items[0].Issue) != fmt.Sprint(f.Items[0].Issue) {
		t.Errorf("limit 1: %d items, %d omitted", len(g.Items), g.ItemsOmitted)
	}
	if g := get("/api/v1/vendor-feed.json?suspected=true"); !g.IncludesSuspected || len(g.Items)+g.ItemsOmitted != len(all.Issues) {
		t.Errorf("suspected opt-in: %d items", len(g.Items))
	}
	// Deterministic: the same ledger and packs give the same bytes.
	a := do(t, s, http.MethodGet, "/api/v1/vendor-feed.json", "Authorization", "Bearer "+tokens["feed:vendor"]).Body.String()
	b := do(t, s, http.MethodGet, "/api/v1/vendor-feed.json", "Authorization", "Bearer "+tokens["feed:vendor"]).Body.String()
	if a != b {
		t.Error("vendor feed not deterministic")
	}

	// Access: feed:vendor only. A read token (which implies feed:read) is refused; a vendor token
	// reads nothing else; a feed:read token reads the drift feed and nothing else.
	for _, c := range []struct {
		target, scope string
		code          int
	}{
		{"/api/v1/vendor-feed.json", "read", 403},
		{"/api/v1/vendor-feed.json", "feed:read", 403},
		{"/api/v1/runs", "feed:vendor", 403},
		{"/api/v1/feed.json", "feed:vendor", 403},
		{"/api/v1/feed.json", "feed:read", 200},
		{"/api/v1/feed.json", "read", 200},
		{"/api/v1/runs", "feed:read", 403},
		{"/api/v1/drift/issues", "feed:read", 403},
	} {
		if got := bearer(c.target, c.scope).Code; got != c.code {
			t.Errorf("%s with %s: %d, want %d", c.target, c.scope, got, c.code)
		}
	}
	// Off by default; never open without authentication.
	off := newServer(t, ts.root, Options{APITokensFile: file})
	problem(t, do(t, off, http.MethodGet, "/api/v1/vendor-feed.json", "Authorization", "Bearer "+tokens["feed:vendor"]), http.StatusNotFound, ProblemNotFound)
	open := newServer(t, ts.root, Options{VendorFeed: true})
	problem(t, do(t, open, http.MethodGet, "/api/v1/vendor-feed.json"), http.StatusForbidden, ProblemForbidden)
}

// FR-ALR-02 for the drift feed served by emserver: with a public URL and the web app, drift items
// link to their issue page; without the web app they carry no link.
func TestDriftFeedAppLinksServed(t *testing.T) {
	ts := newTestStore(t)
	withApp := newServer(t, ts.root, Options{PublicURL: "https://em.example.test", SPA: testSPA()})
	noApp := newServer(t, ts.root, Options{PublicURL: "https://em.example.test"})
	var f watch.JSONFeed
	if err := json.Unmarshal(get(t, withApp, "/api/v1/feed.json").Body.Bytes(), &f); err != nil {
		t.Fatal(err)
	}
	drifts := 0
	for _, it := range f.Items {
		if it.Ext.Kind == "drift" {
			drifts++
			if it.URL != watch.AppIssueLink("https://em.example.test", it.Ext.Stream, it.Ext.Signature) {
				t.Errorf("drift item url %q", it.URL)
			}
		}
	}
	if drifts == 0 {
		t.Fatal("no drift items")
	}
	if strings.Contains(get(t, noApp, "/api/v1/feed.json").Body.String(), "/drift/issue?") {
		t.Error("a drift item links to a web app the server does not serve")
	}
}
