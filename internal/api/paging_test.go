package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/bundle"
	"github.com/hassaankhalid225/evidence-mesh/internal/bundle/bundletest"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/fixture/registry"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
	"github.com/hassaankhalid225/evidence-mesh/internal/reconcile"
	"github.com/hassaankhalid225/evidence-mesh/internal/watch"
)

var synthStreams = []string{"sim/a/fixture/recipe", "sim/b/fixture/recipe", "sim/c/fixture/recipe"}

// synthLedger builds a ledger of n entries over three streams: runs whose finding signatures
// change from run to run (so one entry often records several drift events), and every fifth
// entry a gap. variant goes into each gap's detail, so two variants with the same n have the same
// shape but different entry hashes (a rebuilt ledger).
func synthLedger(t *testing.T, n int, variant string) *drift.Ledger {
	t.Helper()
	l, err := drift.NewLedger(drift.DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for k := 0; k < n; k++ {
		stream := synthStreams[k%len(synthStreams)]
		at := t0.Add(time.Duration(k) * time.Minute)
		if k%5 == 4 {
			slot := at.Add(-30 * time.Second).Format(time.RFC3339)
			g := drift.Gap{From: slot, To: slot, Slots: 1, Reason: drift.GapMissed, Detail: variant}
			if _, err := l.Append(drift.GapObservation(stream, at.Format(time.RFC3339), g)); err != nil {
				t.Fatal(err)
			}
			continue
		}
		o := drift.Observation{Stream: stream, RunID: fmt.Sprintf("run_%032x", k), At: at.Format(time.RFC3339),
			Verdict: reconcile.Pass, ManifestSHA256: strings.Repeat("0", 64), Rules: map[string]string{}}
		// Signature j is present in run k when bit j of k/3 is set: issues appear, resolve and flip.
		for j := 0; j < 4; j++ {
			if (k/3)>>j&1 == 1 {
				sig := fmt.Sprintf("COMP-00%d|container|key%d||field", j+1, j)
				o.Signatures = append(o.Signatures, sig)
				o.Rules[sig] = fmt.Sprintf("COMP-00%d", j+1)
				o.Verdict = reconcile.Fail
			}
		}
		if _, err := l.Append(o); err != nil {
			t.Fatal(err)
		}
	}
	return l
}

// synthStore writes a ledger into a fresh store directory and returns the directory.
func synthStore(t *testing.T, l *drift.Ledger) string {
	t.Helper()
	root := t.TempDir()
	if err := l.SaveFile(bundle.Store{Root: root}.LedgerPath()); err != nil {
		t.Fatal(err)
	}
	return root
}

func saveLedger(t *testing.T, root string, l *drift.Ledger) {
	t.Helper()
	if err := l.SaveFile(bundle.Store{Root: root}.LedgerPath()); err != nil {
		t.Fatal(err)
	}
}

// pageBody is the shape shared by the three paginated lists.
type pageBody struct {
	items []string // each item as JSON
	next  *string
}

func readPage(t *testing.T, rec *httptest.ResponseRecorder, field string) pageBody {
	t.Helper()
	body := rec.Body.Bytes()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, body)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal(err)
	}
	var raw []json.RawMessage
	if err := json.Unmarshal(m[field], &raw); err != nil {
		t.Fatalf("%s: %v", field, err)
	}
	var pb pageBody
	if err := json.Unmarshal(m["nextCursor"], &pb.next); err != nil {
		t.Fatalf("nextCursor: %v (%s)", err, m["nextCursor"])
	}
	for _, r := range raw {
		pb.items = append(pb.items, string(r))
	}
	return pb
}

func withParam(target, k, v string) string {
	sep := "?"
	if strings.Contains(target, "?") {
		sep = "&"
	}
	return target + sep + k + "=" + url.QueryEscape(v)
}

// walkPages follows nextCursor from the first page to the last and returns every item. It fails
// on a short page that still has a next cursor and on an empty page after the first.
func walkPages(t *testing.T, s *Server, target, field string, limit int) (items []string, cursors []string) {
	t.Helper()
	next := ""
	for page := 0; page < 10000; page++ {
		u := withParam(target, "limit", strconv.Itoa(limit))
		if next != "" {
			u = withParam(u, "cursor", next)
		}
		rec := get(t, s, u)
		pb := readPage(t, rec, field)
		if pb.next != nil && len(pb.items) != limit {
			t.Fatalf("%s: page %d has %d items and a next cursor", u, page, len(pb.items))
		}
		if pb.next == nil && len(pb.items) == 0 && page > 0 {
			t.Fatalf("%s: empty last page", u)
		}
		items = append(items, pb.items...)
		if pb.next == nil {
			return items, cursors
		}
		next = *pb.next
		cursors = append(cursors, next)
	}
	t.Fatal("pagination did not end")
	return nil, nil
}

// expected returns the items of a snapshot list that match keep, as JSON, in snapshot order (the
// order the unpaginated endpoints used).
func expected[T any](t *testing.T, list []T, keep func(T) bool) []string {
	t.Helper()
	out := []string{}
	for _, v := range list {
		if keep(v) {
			b, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, string(b))
		}
	}
	return out
}

func TestPaginationWalksEveryItemInOrder(t *testing.T) {
	root := synthStore(t, synthLedger(t, 90, "a"))
	s := newServer(t, root, Options{})
	snap, p := s.orgs[0].loadSnapshot()
	if p != nil {
		t.Fatal(p)
	}
	// One entry records several events, so cursors must point inside entries.
	multi := false
	for _, e := range snap.ledger.Entries {
		multi = multi || len(e.Events) > 1
	}
	if !multi || len(snap.events) < 20 || len(snap.issues) < 9 || len(snap.gaps) != 18 {
		t.Fatalf("synthetic ledger too small: %d events, %d issues, %d gaps (multi %v)", len(snap.events), len(snap.issues), len(snap.gaps), multi)
	}
	stream := synthStreams[1]
	type listCase struct {
		target, field string
		want          []string
	}
	cases := []listCase{
		{"/api/v1/drift/events", "events", expected(t, snap.events, func(DriftEvent) bool { return true })},
		{withParam("/api/v1/drift/events", "stream", stream), "events", expected(t, snap.events, func(e DriftEvent) bool { return e.Stream == stream })},
		{withParam("/api/v1/drift/events", "stream", "none"), "events", []string{}},
		{"/api/v1/gaps", "gaps", expected(t, snap.gaps, func(GapEntry) bool { return true })},
		{withParam("/api/v1/gaps", "stream", stream), "gaps", expected(t, snap.gaps, func(g GapEntry) bool { return g.Stream == stream })},
		{"/api/v1/drift/issues?status=all", "issues", expected(t, snap.issues, func(DriftIssue) bool { return true })},
		{"/api/v1/drift/issues", "issues", expected(t, snap.issues, func(i DriftIssue) bool { return i.Status != "resolved" })},
		{"/api/v1/drift/issues?status=resolved", "issues", expected(t, snap.issues, func(i DriftIssue) bool { return i.Status == "resolved" })},
		{withParam("/api/v1/drift/issues?status=all", "stream", stream), "issues",
			expected(t, snap.issues, func(i DriftIssue) bool { return i.Stream == stream })},
	}
	for _, c := range cases {
		for _, limit := range []int{1, 2, 3, 7, 500} {
			t.Run(fmt.Sprintf("%s limit %d", c.target, limit), func(t *testing.T) {
				got, cursors := walkPages(t, s, c.target, c.field, limit)
				if len(got) != len(c.want) {
					t.Fatalf("%d items, want %d", len(got), len(c.want))
				}
				for i := range got {
					if got[i] != c.want[i] {
						t.Fatalf("item %d = %s, want %s", i, got[i], c.want[i])
					}
				}
				if wantPages := max(1, (len(c.want)+limit-1)/limit); len(cursors) != wantPages-1 {
					t.Fatalf("%d cursors for %d pages", len(cursors), wantPages)
				}
				for _, cur := range cursors { // base64url without padding, opaque
					if strings.ContainsAny(cur, "=+/") {
						t.Fatalf("cursor %q is not base64url without padding", cur)
					}
				}
			})
		}
	}
}

func TestPaginationDefaultAndLimitBounds(t *testing.T) {
	root := synthStore(t, synthLedger(t, 600, "a")) // 120 gaps
	s := newServer(t, root, Options{})
	first := decode[GapsResponse](t, get(t, s, "/api/v1/gaps"))
	if len(first.Gaps) != defaultPageLimit || first.NextCursor == nil {
		t.Fatalf("default page: %d gaps, next %v", len(first.Gaps), first.NextCursor)
	}
	rest := decode[GapsResponse](t, get(t, s, "/api/v1/gaps?cursor="+url.QueryEscape(*first.NextCursor)))
	if len(rest.Gaps) != 20 || rest.NextCursor != nil || rest.Gaps[0].Seq <= first.Gaps[99].Seq {
		t.Fatalf("last page: %d gaps, next %v", len(rest.Gaps), rest.NextCursor)
	}
	if all := decode[GapsResponse](t, get(t, s, "/api/v1/gaps?limit=500")); len(all.Gaps) != 120 || all.NextCursor != nil {
		t.Fatalf("limit=500: %d gaps", len(all.Gaps))
	}
	if one := decode[GapsResponse](t, get(t, s, "/api/v1/gaps?limit=1")); len(one.Gaps) != 1 || one.NextCursor == nil {
		t.Fatalf("limit=1: %d gaps", len(one.Gaps))
	}
	// An empty list is one page with a null cursor.
	empty := newServer(t, t.TempDir(), Options{})
	for _, target := range []string{"/api/v1/gaps", "/api/v1/drift/events", "/api/v1/drift/issues?status=all"} {
		rec := get(t, empty, target)
		if !strings.HasSuffix(rec.Body.String(), `"nextCursor":null}`+"\n") {
			t.Fatalf("%s: %s", target, rec.Body.String())
		}
	}
	for _, list := range []string{"/api/v1/gaps", "/api/v1/drift/events", "/api/v1/drift/issues"} {
		for _, limit := range []string{"0", "501", "-1", "ten", "1.5", "", "1e2", " 5"} {
			target := list + "?limit=" + url.QueryEscape(limit)
			if limit == "" {
				continue // an empty value means the default
			}
			p := problem(t, get(t, s, target), http.StatusBadRequest, ProblemBadRequest)
			if !strings.Contains(p.Detail, "from 1 to 500") {
				t.Fatalf("%s: %q", target, p.Detail)
			}
		}
	}
}

func TestPaginationBadCursors(t *testing.T) {
	root := synthStore(t, synthLedger(t, 60, "a"))
	s := newServer(t, root, Options{})
	evNext := *decode[DriftEventsResponse](t, get(t, s, "/api/v1/drift/events?limit=1")).NextCursor
	gapNext := *decode[GapsResponse](t, get(t, s, "/api/v1/gaps?limit=1")).NextCursor
	issNext := *decode[DriftIssuesResponse](t, get(t, s, "/api/v1/drift/issues?status=all&limit=1")).NextCursor
	raw := func(c string) string {
		b, err := base64.RawURLEncoding.DecodeString(c)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	fields := strings.Split(raw(evNext), "|")
	with := func(i int, v string) string {
		f := append([]string(nil), fields...)
		f[i] = v
		return enc(strings.Join(f, "|"))
	}
	snap, _ := s.orgs[0].loadSnapshot()
	seq, _ := strconv.Atoi(fields[3])
	for name, c := range map[string]struct {
		target string
		status int
		typ    string
	}{
		"not base64":         {"/api/v1/drift/events?cursor=***", 400, ProblemBadRequest},
		"padded":             {"/api/v1/drift/events?cursor=" + url.QueryEscape(evNext+"=="), 400, ProblemBadRequest},
		"stray character":    {"/api/v1/drift/events?cursor=" + url.QueryEscape(evNext+"!"), 400, ProblemBadRequest},
		"garbage":            {"/api/v1/drift/events?cursor=" + enc("hello"), 400, ProblemBadRequest},
		"runs cursor":        {"/api/v1/drift/events?cursor=" + enc("2026-12-01T00:00:00Z|run_0123456789abcdef0123456789abcdef"), 400, ProblemBadRequest},
		"version":            {"/api/v1/drift/events?cursor=" + with(0, "v2"), 400, ProblemBadRequest},
		"extra field":        {"/api/v1/drift/events?cursor=" + enc(raw(evNext)+"|x"), 400, ProblemBadRequest},
		"leading zero":       {"/api/v1/drift/events?cursor=" + with(3, "0"+fields[3]), 400, ProblemBadRequest},
		"negative index":     {"/api/v1/drift/events?cursor=" + with(4, "-1"), 400, ProblemBadRequest},
		"huge seq":           {"/api/v1/drift/events?cursor=" + with(3, "99999999999999999999999"), 400, ProblemBadRequest},
		"upper-case hash":    {"/api/v1/drift/events?cursor=" + with(5, strings.ToUpper(fields[5])), 400, ProblemBadRequest},
		"short filter":       {"/api/v1/drift/events?cursor=" + with(2, "abc"), 400, ProblemBadRequest},
		"other list":         {"/api/v1/gaps?cursor=" + url.QueryEscape(evNext), 400, ProblemBadRequest},
		"issues on events":   {"/api/v1/drift/events?cursor=" + url.QueryEscape(issNext), 400, ProblemBadRequest},
		"other filter":       {"/api/v1/drift/events?stream=" + synthStreams[0] + "&cursor=" + url.QueryEscape(evNext), 400, ProblemBadRequest},
		"other status":       {"/api/v1/drift/issues?status=open&cursor=" + url.QueryEscape(issNext), 400, ProblemBadRequest},
		"forged index":       {"/api/v1/drift/events?cursor=" + with(4, "999"), 400, ProblemBadRequest},
		"events cursor seq":  {"/api/v1/gaps?cursor=" + url.QueryEscape(pageCursor{list: listGaps, filter: filterKey(listGaps, ""), seq: seq, hash: fields[5]}.encode()), 400, ProblemBadRequest},
		"forged issue index": {"/api/v1/drift/issues?status=all&cursor=" + url.QueryEscape(issueCursor(snap, "all", 999)), 400, ProblemBadRequest},
		// A cursor that names an entry the ledger holds with another hash, or not at all, is a
		// ledger mismatch: it can only come from another ledger (or be tampered with).
		"tampered seq":  {"/api/v1/drift/events?cursor=" + with(3, strconv.Itoa(seq+1)), 409, ProblemLedgerChanged},
		"tampered hash": {"/api/v1/drift/events?cursor=" + with(5, strings.Repeat("0", 64)), 409, ProblemLedgerChanged},
		"beyond ledger": {"/api/v1/drift/events?cursor=" + with(3, "60"), 409, ProblemLedgerChanged},
		"gap tampered":  {"/api/v1/gaps?cursor=" + url.QueryEscape(strings.Replace(gapNext, gapNext[len(gapNext)-4:], "AAAA", 1)), 400, ProblemBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			problem(t, get(t, s, c.target), c.status, c.typ)
		})
	}
}

// issueCursor builds an issues cursor anchored on the snapshot's head with the given index.
func issueCursor(snap *snapshot, status string, index int) string {
	head := len(snap.ledger.Entries) - 1
	return pageCursor{list: listIssues, filter: filterKey(listIssues, "", status), seq: head, index: index, hash: snap.ledger.Entries[head].Hash}.encode()
}

func TestPaginationLedgerChanges(t *testing.T) {
	root := synthStore(t, synthLedger(t, 60, "a"))
	s := newServer(t, root, Options{})
	evPage := decode[DriftEventsResponse](t, get(t, s, "/api/v1/drift/events?limit=5"))
	gapPage := decode[GapsResponse](t, get(t, s, "/api/v1/gaps?limit=5"))
	issPage := decode[DriftIssuesResponse](t, get(t, s, "/api/v1/drift/issues?status=all&limit=2"))
	evCur, gapCur, issCur := url.QueryEscape(*evPage.NextCursor), url.QueryEscape(*gapPage.NextCursor), url.QueryEscape(*issPage.NextCursor)
	evBefore, _ := walkPages(t, s, "/api/v1/drift/events", "events", 500)
	gapBefore, _ := walkPages(t, s, "/api/v1/gaps", "gaps", 500)

	// The ledger grows: event and gap cursors keep working and the new items appear at the end;
	// an issue cursor does not (the issues' states may have changed).
	saveLedger(t, root, synthLedger(t, 75, "a"))
	ev := decode[DriftEventsResponse](t, get(t, s, "/api/v1/drift/events?limit=500&cursor="+evCur))
	evAfter, _ := walkPages(t, s, "/api/v1/drift/events", "events", 500)
	if got := len(ev.Events); got != len(evAfter)-5 || len(evAfter) <= len(evBefore) {
		t.Fatalf("after growth: %d events after the cursor, %d in all, %d before", got, len(evAfter), len(evBefore))
	}
	gp := decode[GapsResponse](t, get(t, s, "/api/v1/gaps?limit=500&cursor="+gapCur))
	if len(gp.Gaps) != len(gapBefore)-5+3 {
		t.Fatalf("after growth: %d gaps after the cursor, %d before", len(gp.Gaps), len(gapBefore))
	}
	p := problem(t, get(t, s, "/api/v1/drift/issues?status=all&cursor="+issCur), http.StatusConflict, ProblemLedgerChanged)
	if !strings.Contains(p.Detail, "new entries") || !strings.Contains(p.Detail, "first page") {
		t.Fatalf("detail %q", p.Detail)
	}

	// The ledger is replaced by one of the same length with different hashes (rebuilt): every
	// cursor fails loudly instead of continuing at a position in a different history.
	saveLedger(t, root, synthLedger(t, 60, "b"))
	for _, target := range []string{"/api/v1/drift/events?cursor=" + evCur, "/api/v1/gaps?cursor=" + gapCur,
		"/api/v1/drift/issues?status=all&cursor=" + issCur} {
		p := problem(t, get(t, s, target), http.StatusConflict, ProblemLedgerChanged)
		if !strings.Contains(p.Detail, "replaced or rebuilt") {
			t.Fatalf("%s: detail %q", target, p.Detail)
		}
	}
	// The ledger is truncated before the cursor's entry.
	saveLedger(t, root, synthLedger(t, 3, "a"))
	p = problem(t, get(t, s, "/api/v1/gaps?cursor="+gapCur), http.StatusConflict, ProblemLedgerChanged)
	if !strings.Contains(p.Detail, "only 3 entries") {
		t.Fatalf("detail %q", p.Detail)
	}
	// A ledger that does not verify is 503 whatever the cursor says.
	lp := bundle.Store{Root: root}.LedgerPath()
	saveLedger(t, root, synthLedger(t, 60, "a"))
	flipByte(t, lp, `"detail":"`)
	problem(t, get(t, s, "/api/v1/gaps?cursor="+gapCur), http.StatusServiceUnavailable, ProblemLedgerUnverified)
}

func TestETag(t *testing.T) {
	ts := newTestStore(t)
	root := copyStore(t, ts.root)
	wd := newWatchDir(t)
	s := newServer(t, root, Options{WatchDir: wd})
	targets := []string{"/api/v1/streams", "/api/v1/runs", "/api/v1/runs?limit=2", "/api/v1/drift/events",
		"/api/v1/drift/events?limit=1", "/api/v1/drift/issues?status=all", "/api/v1/gaps", "/api/v1/heads",
		"/api/v1/fixtures", "/api/v1/changes", "/api/v1/weekly?week=2026-W49", "/api/v1/weekly"}
	tags := map[string]string{}
	for _, target := range targets {
		rec := get(t, s, target)
		tag := rec.Header().Get("ETag")
		if rec.Code != http.StatusOK || tag != etagOf(rec.Body.Bytes()) {
			t.Fatalf("%s: status %d, ETag %q", target, rec.Code, tag)
		}
		tags[target] = tag
		// Same request, same tag.
		if again := get(t, s, target).Header().Get("ETag"); again != tag {
			t.Fatalf("%s: ETag changed between identical requests", target)
		}
		// A matching If-None-Match gives 304 with the tag, the security headers and no body.
		for _, inm := range []string{tag, "W/" + tag, `"nope", ` + tag, "*"} {
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				nm := do(t, s, method, target, "If-None-Match", inm)
				if nm.Code != http.StatusNotModified || nm.Body.Len() != 0 || nm.Header().Get("ETag") != tag ||
					nm.Header().Get("Content-Type") != "" || nm.Header().Get("Cache-Control") != "no-store" ||
					nm.Header().Get("Content-Security-Policy") != cspJSON {
					t.Fatalf("%s %s If-None-Match %s: %d %v %q", method, target, inm, nm.Code, nm.Header(), nm.Body.String())
				}
			}
		}
		// A tag that does not match gives the full response.
		for _, inm := range []string{`"` + strings.Repeat("0", 64) + `"`, strings.Trim(tag, `"`), ""} {
			if rec := do(t, s, http.MethodGet, target, "If-None-Match", inm); rec.Code != http.StatusOK || rec.Body.Len() == 0 {
				t.Fatalf("%s If-None-Match %q: %d", target, inm, rec.Code)
			}
		}
	}
	// Different queries or pages give different tags.
	if tags["/api/v1/runs"] == tags["/api/v1/runs?limit=2"] || tags["/api/v1/drift/events"] == tags["/api/v1/drift/events?limit=1"] {
		t.Fatal("ETag does not depend on the page")
	}
	// No ETag on responses that are not cached lists (errors, health, the run detail).
	for _, target := range []string{"/api/v1/health", "/api/v1/runs/" + ts.chat[0], "/api/v1/gaps?x=1", "/nope"} {
		if tag := get(t, s, target).Header().Get("ETag"); tag != "" {
			t.Fatalf("%s: ETag %q", target, tag)
		}
	}

	// A new ledger entry changes every ledger-derived tag, and the old tags give 200 again.
	env := *ts.env
	env.Store.Root = root
	env.Gap(t, ts.env.Clock.T.Add(time.Hour), drift.Gap{From: "2026-12-01T20:00:00Z", To: "2026-12-01T20:00:00Z", Slots: 1, Reason: drift.GapSkipped})
	for _, target := range targets {
		if target == "/api/v1/changes" || target == "/api/v1/fixtures" {
			continue // the change log and the fixture registry did not change
		}
		rec := do(t, s, http.MethodGet, target, "If-None-Match", tags[target])
		if rec.Code != http.StatusOK || rec.Header().Get("ETag") == tags[target] {
			t.Fatalf("%s: %d, ETag unchanged after a new ledger entry", target, rec.Code)
		}
	}
	for _, target := range []string{"/api/v1/changes", "/api/v1/fixtures"} {
		if rec := do(t, s, http.MethodGet, target, "If-None-Match", tags[target]); rec.Code != http.StatusNotModified {
			t.Fatalf("%s: %d after an unrelated ledger change", target, rec.Code)
		}
	}
	// A registered fixture set changes the registry's tag.
	x, err := fixture.Expand(bundletest.LoadSet(t, "sim-chat-core"), sim.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := registry.InStore(root).Register(context.Background(), registry.For(x)); err != nil {
		t.Fatal(err)
	}
	if rec := do(t, s, http.MethodGet, "/api/v1/fixtures", "If-None-Match", tags["/api/v1/fixtures"]); rec.Code != http.StatusOK {
		t.Fatalf("fixtures: %d after a registration", rec.Code)
	}
	// A new change log entry (a drift candidate in week 49) changes the tags of the change list and
	// of that week's report.
	weekly49 := get(t, s, "/api/v1/weekly?week=2026-W49").Header().Get("ETag")
	appendChange(t, wd)
	for target, old := range map[string]string{"/api/v1/changes": tags["/api/v1/changes"], "/api/v1/weekly?week=2026-W49": weekly49} {
		if rec := do(t, s, http.MethodGet, target, "If-None-Match", old); rec.Code != http.StatusOK || rec.Header().Get("ETag") == old {
			t.Fatalf("%s: %d, ETag unchanged after a new change log entry", target, rec.Code)
		}
	}

	// The ledger stops verifying: a tag that matched before, or "*", never hides the 503.
	current := get(t, s, "/api/v1/streams").Header().Get("ETag")
	flipByte(t, filepath.Join(root, "ledger.jsonl"), `"verdict":"P`)
	for _, inm := range []string{current, "*"} {
		rec := do(t, s, http.MethodGet, "/api/v1/streams", "If-None-Match", inm)
		problem(t, rec, http.StatusServiceUnavailable, ProblemLedgerUnverified)
		if rec.Header().Get("ETag") != "" {
			t.Fatal("ETag on a problem response")
		}
	}
}

func TestNoneMatch(t *testing.T) {
	tag := `"` + strings.Repeat("a", 64) + `"`
	for inm, want := range map[string]bool{
		tag: true, "W/" + tag: true, "*": true, " " + tag + " ": true, `"x", ` + tag: true, `"x",` + tag + `,"y"`: true,
		"": false, `"x"`: false, strings.Repeat("a", 64): false, "W/" + strings.Repeat("a", 64): false, `"*"`: false,
	} {
		r, _ := http.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("If-None-Match", inm)
		if got := noneMatchHits(r, tag); got != want {
			t.Errorf("If-None-Match %q: %v, want %v", inm, got, want)
		}
	}
	r, _ := http.NewRequest(http.MethodGet, "/", nil)
	r.Header.Add("If-None-Match", `"x"`)
	r.Header.Add("If-None-Match", tag)
	if !noneMatchHits(r, tag) {
		t.Error("second If-None-Match header line ignored")
	}
}

// appendChange appends a provider change flagged as a drift candidate, dated in ISO week
// 2026-W49, to the watch directory's change log.
func appendChange(t *testing.T, wd string) {
	t.Helper()
	c, err := watch.LoadChain(watch.ChangeLogPath(wd))
	if err != nil {
		t.Fatal(err)
	}
	ch := watch.Change{ID: "000000000000000000000004", Source: "example-rss", Providers: []string{"sim"}, Kind: watch.ChangeFeedItem,
		Title: "Field removed", Published: "2026-12-02T08:00:00Z", Candidate: []string{`mentions "removed"`}, ObservedAt: "2026-12-02T09:00:00Z"}
	if _, err := c.Append(ch); err != nil {
		t.Fatal(err)
	}
	if err := c.Save(watch.ChangeLogPath(wd)); err != nil {
		t.Fatal(err)
	}
}
