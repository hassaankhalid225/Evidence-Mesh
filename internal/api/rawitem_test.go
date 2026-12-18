package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

func rawURL(stream, sig, side string) string {
	return "/api/v1/drift/issues/raw?stream=" + url.QueryEscape(stream) + "&signature=" + url.QueryEscape(sig) + "&side=" + side
}

// The standard store's chat issue (MEAN-002 on m-edited): the item's raw JSON in the baseline run
// and in the first run that saw the issue, as exact slices of the captured pages, with the request
// metadata row.
func TestDriftIssueRaw(t *testing.T) {
	ts := newTestStore(t)
	s := newServer(t, ts.root, Options{})
	const sig = "MEAN-002|general|m-edited||edited"
	issue, ok := findIssueIn(t, s, sig)
	if !ok {
		t.Fatalf("no issue %s in the standard store", sig)
	}
	detail := decode[DriftIssueDetail](t, get(t, s, detailURL(issue.Stream, sig)))
	for side, wantRun := range map[string]string{"before": ts.chat[0], "after": ts.chat[1]} {
		rec := get(t, s, rawURL(issue.Stream, sig, side))
		if rec.Code != http.StatusOK || rec.Header().Get(headerETag) == "" {
			t.Fatalf("%s: %d %s", side, rec.Code, rec.Body.String())
		}
		ri := decode[RawItem](t, rec)
		if ri.State != rawLocated || ri.Raw == nil || ri.Run == nil || ri.Run.RunID != wantRun || ri.Run.Pack.State != packVerified {
			t.Fatalf("%s: %+v", side, ri)
		}
		if ri.Key != "m-edited" || ri.Side != side || ri.Ledger != detail.Ledger || ri.Matches != 1 {
			t.Fatalf("%s: key %q side %q matches %d", side, ri.Key, ri.Side, ri.Matches)
		}
		// The same item and capture the detail compares.
		snap := detail.Items[0].After
		if side == "before" {
			snap = detail.Items[0].Before
		}
		if snap == nil || snap.Record == nil || ri.ProviderID != snap.Record.ProviderID || ri.Capture == nil || ri.Capture.SHA256 != snap.Record.RawRef {
			t.Fatalf("%s: raw item %+v does not match the detail's record %+v", side, ri, snap)
		}
		// Exact bytes: a slice of the capture file, with the hash and size given.
		page, err := os.ReadFile(filepath.Join(ts.root, "runs", wantRun, evidence.DirCaptures, ri.Capture.SHA256[:2], ri.Capture.SHA256))
		if err != nil {
			t.Fatal(err)
		}
		raw := []byte(*ri.Raw)
		sum := sha256.Sum256(raw)
		if !bytes.Contains(page, raw) || ri.RawSHA256 != hex.EncodeToString(sum[:]) || ri.RawBytes != len(raw) || ri.Capture.Bytes != int64(len(page)) {
			t.Fatalf("%s: raw is not an exact slice of the capture (%d bytes, sha %s)", side, ri.RawBytes, ri.RawSHA256)
		}
		var obj map[string]any
		if err := json.Unmarshal(raw, &obj); err != nil || obj["id"] != ri.ProviderID {
			t.Fatalf("%s: raw %s is not the item's object (%v)", side, raw, err)
		}
		if ri.Location == nil || !strings.HasPrefix(ri.Location.Pointer, "/items/") || ri.Location.MatchedBy != "id" || ri.Location.Matches != 1 {
			t.Fatalf("%s: location %+v", side, ri.Location)
		}
		// The request row: the allow-listed template, never the token itself.
		r := ri.Request
		if r == nil || r.Method != http.MethodGet || r.PathTemplate == nil || *r.PathTemplate != "/api/containers/{containerId}/items" ||
			r.Status != http.StatusOK || r.StartedAt == "" || r.Origin == nil || *r.Origin != "api" {
			t.Fatalf("%s: request %+v", side, r)
		}
		if r.Page > 0 && (r.PageTokenParam == nil || *r.PageTokenParam != "cursor" || r.PageTokenSHA256 == nil || len(*r.PageTokenSHA256) != 64) {
			t.Fatalf("%s: page %d without a page-token hash", side, r.Page)
		}
		if r.Page == 0 && r.PageTokenSHA256 != nil {
			t.Fatalf("%s: first page with a page-token hash", side)
		}
		if snap.Request == nil || r.Seq != snap.Request.Seq || r.Page != snap.Request.Page {
			t.Fatalf("%s: request %+v, detail's %+v", side, r, snap.Request)
		}
		if strings.Contains(rec.Body.String(), "cursor=") {
			t.Fatalf("%s: the response carries a page token", side)
		}
	}
}

// Page tokens are hashed, never returned: the parameter's decoded value is what is hashed.
func TestRawRequestPageToken(t *testing.T) {
	sum := sha256.Sum256([]byte("tok/en=="))
	for endpoint, want := range map[string]string{
		"/api/containers/c1/items?limit=5&cursor=tok%2Fen%3D%3D":               "cursor",
		"/gmail/v1/users/me/messages?maxResults=5&pageToken=tok%2Fen%3D%3D":    "pageToken",
		"/v1.0/users/u/mailFolders/f/messages?%24skiptoken=tok%2Fen%3D%3D&a=1": "$skiptoken",
		"/api/containers/c1/items?limit=5":                                     "",
	} {
		col := collectionWith(endpoint)
		r := rawRequestFor(col, strings.Repeat("a", 64))
		if r == nil {
			t.Fatal("no request")
		}
		switch {
		case want == "" && (r.PageTokenParam != nil || r.PageTokenSHA256 != nil):
			t.Errorf("%s: token %v", endpoint, *r.PageTokenParam)
		case want != "" && (r.PageTokenParam == nil || *r.PageTokenParam != want || *r.PageTokenSHA256 != hex.EncodeToString(sum[:])):
			t.Errorf("%s: %+v", endpoint, r)
		}
	}
}

// Packs that cannot be used, and the size limits, are states with a detail, never a guess.
func TestDriftIssueRawStates(t *testing.T) {
	ts := newTestStore(t)
	const sig = "MEAN-002|general|m-edited||edited"
	tamperedRoot := copyStore(t, ts.root)
	flipByte(t, filepath.Join(tamperedRoot, "runs", ts.chat[0], evidence.FileCollection), `"items":[{`)
	tampered := newServer(t, tamperedRoot, Options{})
	ri := decode[RawItem](t, get(t, tampered, rawURL(CHAT, sig, "before")))
	if ri.State != rawPackUnusable || ri.Raw != nil || ri.Run == nil || ri.Run.Pack.State != packUnverified {
		t.Fatalf("tampered baseline: %+v", ri)
	}
	if ri := decode[RawItem](t, get(t, tampered, rawURL(CHAT, sig, "after"))); ri.State != rawLocated {
		t.Fatalf("untouched first run: %+v", ri)
	}

	s := newServer(t, ts.root, Options{})
	oldPage, oldItem := maxRawPageBytes, maxRawItemBytes
	t.Cleanup(func() { maxRawPageBytes, maxRawItemBytes = oldPage, oldItem })
	maxRawItemBytes = 10
	ri = decode[RawItem](t, get(t, s, rawURL(CHAT, sig, "after")))
	if ri.State != rawTooLarge || ri.Raw != nil || ri.Location == nil || ri.RawBytes <= 10 {
		t.Fatalf("item over the limit: %+v", ri)
	}
	maxRawItemBytes, maxRawPageBytes = oldItem, 10
	ri = decode[RawItem](t, get(t, s, rawURL(CHAT, sig, "after")))
	if ri.State != rawTooLarge || ri.Raw != nil || ri.Location != nil || ri.Capture == nil || ri.Capture.Bytes <= 10 {
		t.Fatalf("page over the limit: %+v", ri)
	}
	maxRawPageBytes = oldPage

	// A capture replaced after the pack was sealed: the pack no longer verifies (V13), so it is
	// never read.
	swapped := copyStore(t, ts.root)
	first := decode[RawItem](t, get(t, s, rawURL(CHAT, sig, "after")))
	capPath := filepath.Join(swapped, "runs", ts.chat[1], evidence.DirCaptures, first.Capture.SHA256[:2], first.Capture.SHA256)
	_ = os.Chmod(capPath, 0o600)
	if err := os.WriteFile(capPath, []byte(`{"items":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ri = decode[RawItem](t, get(t, newServer(t, swapped, Options{}), rawURL(CHAT, sig, "after")))
	if ri.State != rawPackUnusable || ri.Raw != nil {
		t.Fatalf("swapped capture: %+v", ri)
	}
	// readCapture itself refuses bytes that do not hash to the name.
	if _, _, err := readCapture(filepath.Join(swapped, "runs", ts.chat[1]), first.Capture.SHA256); err == nil {
		t.Fatal("readCapture accepted a capture that does not hash to its name")
	}

	// Parameters: providerId only for a signature without a fixture key; side is required.
	for _, target := range []string{rawURL(CHAT, sig, "after") + "&providerId=x", rawURL(CHAT, sig, ""),
		"/api/v1/drift/issues/raw?stream=" + url.QueryEscape(CHAT) + "&signature=" + url.QueryEscape(sig)} {
		problem(t, get(t, s, target), http.StatusBadRequest, ProblemBadRequest)
	}
	problem(t, get(t, s, rawURL(CHAT, "MEAN-002|general|nope||edited", "after")), http.StatusNotFound, ProblemNotFound)
}

func findIssueIn(t *testing.T, s *Server, sig string) (DriftIssue, bool) {
	t.Helper()
	for _, is := range decode[DriftIssuesResponse](t, get(t, s, "/api/v1/drift/issues?status=all")).Issues {
		if is.Signature == sig {
			return is, true
		}
	}
	return DriftIssue{}, false
}

func collectionWith(endpoint string) *provider.Collection {
	return &provider.Collection{Recipe: provider.Recipe{Provider: "sim"}, Telemetry: provider.Telemetry{Requests: []provider.RequestRecord{
		{Seq: 3, Method: http.MethodGet, Endpoint: endpoint, Status: 200, Page: 1, CaptureRef: strings.Repeat("a", 64)}}}}
}
