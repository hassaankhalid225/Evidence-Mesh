package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/hassaankhalid225/evidence-mesh/internal/apitoken"
	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
	"github.com/hassaankhalid225/evidence-mesh/internal/authz"
	"github.com/hassaankhalid225/evidence-mesh/internal/drift"
	"github.com/hassaankhalid225/evidence-mesh/internal/evidence"
	"github.com/hassaankhalid225/evidence-mesh/internal/grant"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

// The contract test treats internal/api/openapi.yaml as the source of truth:
//   - every path+method in the document is routed by the server, and every route is in the document;
//   - every operation is exercised against a real run store, and each response (status, media type
//     and JSON body) must be declared for that operation and validate against its schema, with
//     additionalProperties: false enforced, so undeclared fields fail as well as missing ones;
//   - every example in the document validates against its schema;
//   - a 200 carries an ETag exactly when the operation declares one, the tag validates against the
//     declared header schema and is the SHA-256 of the body; a 304 has no body and the same tag.

type spec struct {
	root map[string]any
}

func loadSpec(t *testing.T) *spec {
	t.Helper()
	var root map[string]any
	if err := yaml.Unmarshal(OpenAPI(), &root); err != nil {
		t.Fatal(err)
	}
	if root["openapi"] != "3.1.0" {
		t.Fatalf("openapi = %v", root["openapi"])
	}
	return &spec{root: normalize(t, root).(map[string]any)}
}

// normalize converts YAML-decoded values to what encoding/json would decode (json.Number for
// numbers), so examples and responses are compared the same way.
func normalize(t *testing.T, v any) any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return decodeJSON(t, b)
}

func decodeJSON(t *testing.T, b []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		t.Fatalf("decode %s: %v", b, err)
	}
	return out
}

var httpMethods = []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"}

// operations returns "METHOD /path" → operation object.
func (s *spec) operations() map[string]map[string]any {
	out := map[string]map[string]any{}
	for p, item := range s.root["paths"].(map[string]any) {
		for _, m := range httpMethods {
			if op, ok := item.(map[string]any)[m]; ok {
				out[strings.ToUpper(m)+" "+p] = op.(map[string]any)
			}
		}
	}
	return out
}

// resolve follows a local $ref ("#/components/...").
func (s *spec) resolve(t *testing.T, v map[string]any) map[string]any {
	t.Helper()
	for {
		ref, ok := v["$ref"].(string)
		if !ok {
			return v
		}
		cur := any(s.root)
		for _, part := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
			m, ok := cur.(map[string]any)
			if !ok {
				t.Fatalf("bad $ref %s", ref)
			}
			if cur, ok = m[part]; !ok {
				t.Fatalf("unresolved $ref %s", ref)
			}
		}
		v = cur.(map[string]any)
	}
}

// Keywords the validator understands. A schema using anything else fails the test, so the
// contract can never be silently weaker than it reads.
var schemaKeywords = map[string]bool{
	"$ref": true, "type": true, "enum": true, "required": true, "properties": true, "additionalProperties": true,
	"items": true, "oneOf": true, "pattern": true, "minimum": true, "maximum": true, "maxLength": true,
	"format": true, "description": true, "example": true, "default": true, "minItems": true, "maxItems": true,
}

// validate checks v against schema and returns every violation.
func (s *spec) validate(t *testing.T, schema map[string]any, v any, at string) []string {
	t.Helper()
	schema = s.resolve(t, schema)
	var errs []string
	fail := func(f string, a ...any) { errs = append(errs, at+": "+fmt.Sprintf(f, a...)) }
	for k := range schema {
		if !schemaKeywords[k] {
			fail("unsupported schema keyword %q", k)
		}
	}
	if one, ok := schema["oneOf"].([]any); ok {
		n := 0
		for _, alt := range one {
			if len(s.validate(t, alt.(map[string]any), v, at)) == 0 {
				n++
			}
		}
		if n != 1 {
			fail("matches %d oneOf alternatives, want exactly 1 (value %v)", n, v)
		}
		return errs
	}
	if typ, ok := schema["type"]; ok {
		types := []string{}
		switch tt := typ.(type) {
		case string:
			types = append(types, tt)
		case []any:
			for _, x := range tt {
				types = append(types, x.(string))
			}
		}
		matched := false
		for _, ty := range types {
			matched = matched || jsonType(v, ty)
		}
		if !matched {
			fail("type %T (%v) is not %v", v, v, types)
			return errs
		}
	}
	if enum, ok := schema["enum"].([]any); ok {
		found := false
		for _, e := range enum {
			found = found || fmt.Sprint(e) == fmt.Sprint(v)
		}
		if !found {
			fail("%v not in enum %v", v, enum)
		}
	}
	switch x := v.(type) {
	case string:
		if p, ok := schema["pattern"].(string); ok && !regexp.MustCompile(p).MatchString(x) {
			fail("%q does not match %s", x, p)
		}
		if n, ok := schema["maxLength"].(json.Number); ok {
			if m, _ := n.Int64(); int64(len([]rune(x))) > m {
				fail("longer than %d", m)
			}
		}
		if schema["format"] == "date-time" {
			if _, err := time.Parse(time.RFC3339Nano, x); err != nil {
				fail("%q is not an RFC 3339 date-time", x)
			}
		}
	case json.Number:
		f, _ := x.Float64()
		if n, ok := schema["minimum"].(json.Number); ok {
			if m, _ := n.Float64(); f < m {
				fail("%v below minimum %v", x, m)
			}
		}
		if n, ok := schema["maximum"].(json.Number); ok {
			if m, _ := n.Float64(); f > m {
				fail("%v above maximum %v", x, m)
			}
		}
	case []any:
		if n, ok := schema["minItems"].(json.Number); ok {
			if m, _ := n.Int64(); int64(len(x)) < m {
				fail("fewer than %d items", m)
			}
		}
		if n, ok := schema["maxItems"].(json.Number); ok {
			if m, _ := n.Int64(); int64(len(x)) > m {
				fail("more than %d items", m)
			}
		}
		if items, ok := schema["items"].(map[string]any); ok {
			for i, e := range x {
				errs = append(errs, s.validate(t, items, e, fmt.Sprintf("%s[%d]", at, i))...)
			}
		}
	case map[string]any:
		props, _ := schema["properties"].(map[string]any)
		for _, r := range asStrings(schema["required"]) {
			if _, ok := x[r]; !ok {
				fail("required property %q missing", r)
			}
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			ps, declared := props[k]
			if !declared {
				switch ap := schema["additionalProperties"].(type) {
				case bool:
					if !ap {
						fail("property %q is not declared in the schema", k)
					}
				case map[string]any: // a map: every value must match the schema
					errs = append(errs, s.validate(t, ap, x[k], at+"."+k)...)
				}
				continue
			}
			errs = append(errs, s.validate(t, ps.(map[string]any), x[k], at+"."+k)...)
		}
	}
	return errs
}

func asStrings(v any) []string {
	l, _ := v.([]any)
	out := make([]string, 0, len(l))
	for _, x := range l {
		out = append(out, x.(string))
	}
	return out
}

func jsonType(v any, ty string) bool {
	switch ty {
	case "null":
		return v == nil
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "integer":
		n, ok := v.(json.Number)
		if !ok {
			return false
		}
		_, err := strconv.ParseInt(n.String(), 10, 64)
		return err == nil
	case "number":
		_, ok := v.(json.Number)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "object":
		_, ok := v.(map[string]any)
		return ok
	}
	return false
}

// sample is one request the contract test sends.
type sample struct {
	server *Server
	path   string // concrete URL path and query
	status int
}

// hsample is a sample with request headers (name/value pairs).
type hsample struct {
	sample
	hdr []string
}

func TestContractRoutesMatchSpec(t *testing.T) {
	sp := loadSpec(t)
	s := newServer(t, t.TempDir(), Options{})
	inSpec := map[string]bool{}
	for k := range sp.operations() {
		inSpec[k] = true
	}
	routed := map[string]bool{}
	for _, r := range s.routes {
		routed[r.Method+" "+r.Pattern] = true
	}
	for k := range inSpec {
		if !routed[k] {
			t.Errorf("%s is in openapi.yaml but not routed", k)
		}
	}
	for k := range routed {
		if !inSpec[k] {
			t.Errorf("%s is routed but not in openapi.yaml", k)
		}
	}
	// And the mux really dispatches each of them (not 404/405).
	for k := range inSpec {
		method, p, _ := strings.Cut(k, " ")
		p = strings.ReplaceAll(p, "{runId}", "run_0123456789abcdef0123456789abcdef")
		p = strings.ReplaceAll(p, "{jobId}", "job_0123456789abcdef01234567")
		req, err := http.NewRequest(method, p, nil)
		if err != nil {
			t.Fatal(err)
		}
		mux := s.orgs[0].mux
		if isPublic(p) {
			mux = s.public
		}
		if _, pattern := mux.Handler(req); pattern != k {
			t.Errorf("%s dispatches to %q", k, pattern)
		}
	}
}

func TestContractSpecSelfConsistent(t *testing.T) {
	sp := loadSpec(t)
	perms := map[string]authz.Permission{}
	for _, r := range newServer(t, t.TempDir(), Options{}).routes {
		perms[r.Method+" "+r.Pattern] = r.Perm
	}
	ids := map[string]bool{}
	for k, op := range sp.operations() {
		id, _ := op["operationId"].(string)
		if id == "" || ids[id] {
			t.Errorf("%s: missing or duplicate operationId %q", k, id)
		}
		ids[id] = true
		// A success response: 200 for a read; a write may answer 201 Created, 202 Accepted (the
		// pack jobs, ADR-0024) or 204 No Content instead (ADR-0023).
		resps := op["responses"].(map[string]any)
		_, ok200 := resps["200"]
		_, ok201 := resps["201"]
		_, ok202 := resps["202"]
		_, ok204 := resps["204"]
		if method, _, _ := strings.Cut(k, " "); !ok200 && (method == http.MethodGet || (!ok201 && !ok202 && !ok204)) {
			t.Errorf("%s: no success response", k)
		}
		// security is declared on every operation and matches what the server enforces: public
		// operations have security: [] and no 401; the others list both schemes and declare 401.
		sec, ok := op["security"].([]any)
		_, has401 := op["responses"].(map[string]any)["401"]
		_, p, _ := strings.Cut(k, " ")
		switch {
		case !ok:
			t.Errorf("%s: no security requirement declared", k)
		case isPublic(p) != (len(sec) == 0):
			t.Errorf("%s: security %v, but public = %v in the server", k, sec, isPublic(p))
		case len(sec) > 0 && (!has401 || len(sec) != 2):
			t.Errorf("%s: protected operation must accept sessionCookie or bearerToken and declare 401", k)
		case len(sec) == 0 && has401:
			t.Errorf("%s: public operation declares 401", k)
		}
		// 403 forbidden is declared exactly by the operations that need a real permission
		// (ADR-0013); public operations and /me (any authenticated caller) never answer it.
		_, has403 := op["responses"].(map[string]any)["403"]
		if needs := authz.Known(perms[k]); has403 != needs {
			t.Errorf("%s: declares 403 = %v, but the route needs permission %q", k, has403, perms[k])
		}
	}
	schemes, _ := sp.root["components"].(map[string]any)["securitySchemes"].(map[string]any)
	if schemes["sessionCookie"].(map[string]any)["name"] != SessionCookie {
		t.Errorf("sessionCookie scheme does not name %s", SessionCookie)
	}
	// Every required property is declared, and every example validates.
	var walk func(v any, at string)
	walk = func(v any, at string) {
		switch x := v.(type) {
		case map[string]any:
			if props, ok := x["properties"].(map[string]any); ok {
				for _, r := range asStrings(x["required"]) {
					if _, ok := props[r]; !ok {
						t.Errorf("%s: required %q is not a property", at, r)
					}
				}
			}
			if ex, ok := x["example"]; ok {
				schema := x
				if inner, ok := x["schema"].(map[string]any); ok { // a media type object
					schema = inner
				}
				for _, e := range sp.validate(t, schema, ex, at+"(example)") {
					t.Error(e)
				}
			}
			for k, c := range x {
				walk(c, at+"/"+k)
			}
		case []any:
			for i, c := range x {
				walk(c, fmt.Sprintf("%s[%d]", at, i))
			}
		}
	}
	walk(sp.root, "#")
}

func TestContractResponsesMatchSchemas(t *testing.T) {
	sp := loadSpec(t)
	ts := newTestStore(t)
	good := newServer(t, ts.root, Options{})

	badLedger := copyStore(t, ts.root)
	flipByte(t, filepath.Join(badLedger, "ledger.jsonl"), `"verdict":"P`)
	bad := newServer(t, badLedger, Options{})

	badPack := copyStore(t, ts.root)
	flipByte(t, filepath.Join(badPack, "runs", ts.chat[0], evidence.FileCollection), `"items":[{`)
	tampered := newServer(t, badPack, Options{})

	badTrust := copyStore(t, ts.root)
	if err := os.WriteFile(filepath.Join(badTrust, DirStoreKeys, FileStoreRootKey), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	noTrust := newServer(t, badTrust, Options{})

	gappedRoot := copyStore(t, ts.root)
	gapEnv := *ts.env
	gapEnv.Store.Root = gappedRoot
	gapEnv.Gap(t, ts.env.Clock.T.Add(time.Hour), drift.Gap{From: "2026-12-01T20:00:00Z", To: "2026-12-01T20:00:00Z", Slots: 1, Reason: drift.GapSkipped})
	gapEnv.Gap(t, ts.env.Clock.T.Add(2*time.Hour), drift.Gap{From: "2026-12-01T21:00:00Z", To: "2026-12-01T22:00:00Z", Slots: 2, Reason: drift.GapMissed})
	gapped := newServer(t, gappedRoot, Options{})

	// A store whose last run is SEED_INCOMPLETE (a seeded item lost from the tenant).
	seededRoot := copyStore(t, ts.root)
	seedEnv := *ts.env
	seedEnv.Store.Root = seededRoot
	seedEnv.Runs = append([]string(nil), ts.env.Runs...)
	seedEnv.Run(t, ts.env.Clock.T.Add(time.Hour), sim.NamedProfiles()["seed-item-lost"])
	seedRun := "/api/v1/runs/" + seedEnv.Runs[len(seedEnv.Runs)-1]
	seeded := newServer(t, seededRoot, Options{})

	// A store whose last run is a dual-path run (ADR-0017) in which path B drops an item.
	dualRoot := copyStore(t, ts.root)
	dualEnv := *ts.env
	dualEnv.Store.Root = dualRoot
	dualEnv.Runs = append([]string(nil), ts.env.Runs...)
	dualEnv.PathB = simExportRecipe(dualEnv.Set.Metadata.EvidenceType)
	dualEnv.Run(t, ts.env.Clock.T.Add(time.Hour), sim.NamedProfiles()[sim.ExportDropsProfile])
	dualRun := "/api/v1/runs/" + dualEnv.Runs[len(dualEnv.Runs)-1]
	dual := newServer(t, dualRoot, Options{})

	wd := newWatchDir(t)
	watched := newServer(t, ts.root, Options{WatchDir: wd})
	brokenWD := newWatchDir(t)
	flipByte(t, filepath.Join(brokenWD, "changes.jsonl"), `"title":"`)
	brokenWatch := newServer(t, ts.root, Options{WatchDir: brokenWD})
	public := newServer(t, ts.root, Options{WatchDir: wd, PublicURL: "https://em.example.test"})
	publicBad := newServer(t, badLedger, Options{PublicURL: "https://em.example.test"})

	headsGood, headsRolledBack, headsTampered := headStores(t, ts)
	fixturesRoot, fixturesCorrupt := fixtureStores(t, ts)
	withFixtures, badFixtures := newServer(t, fixturesRoot, Options{}), newServer(t, fixturesCorrupt, Options{})
	withHeads, rolledBack, badHeads := newServer(t, headsGood, Options{}), newServer(t, headsRolledBack, Options{}), newServer(t, headsTampered, Options{})

	authed, token := tokenServer(t, ts.root)
	withOIDC, _, _ := oidcServer(t, ts.root, nil)
	cookie := addSession(t, withOIDC, "user-1", "alice@example.com", "Alice")
	bearer := []string{"Authorization", "Bearer " + token}
	// Authorisation (ADR-0013): a token without the read scope, and a server with a roles file
	// with a Quality Reviewer and an External Auditor with no grants file (no permission).
	genOnly, err := apitoken.AddScoped(authed.orgs[0].creds.tokens.Path(), "gen-only", fixedNow, time.Time{}, []string{"pack:generate"})
	if err != nil {
		t.Fatal(err)
	}
	noScope := []string{"Authorization", "Bearer " + genOnly}
	withRoles, _, _ := oidcServer(t, ts.root, func(o *Options) {
		o.RolesFile = writeRoles(t, `{"version":1,"people":[{"subject":"qr","role":"Quality Reviewer"},{"subject":"auditor","role":"External Auditor"}]}`)
	})
	reviewer := []string{"Cookie", SessionCookie + "=" + addSession(t, withRoles, "qr", "", "")}
	auditor := []string{"Cookie", SessionCookie + "=" + addSession(t, withRoles, "auditor", "", "")}
	unlisted := []string{"Cookie", SessionCookie + "=" + addSession(t, withRoles, "nobody", "", "")}

	// The alert delivery history (alerts:admin): a Quality Reviewer on a store that has one, a
	// token with the scope on a store that has none.
	histRoot := withDeliveryHistory(t, ts.root)
	withHistory, _, _ := oidcServer(t, histRoot, func(o *Options) {
		o.RolesFile = writeRoles(t, `{"version":1,"people":[{"subject":"qr","role":"Quality Reviewer"}]}`)
	})
	histReviewer := []string{"Cookie", SessionCookie + "=" + addSession(t, withHistory, "qr", "", "")}
	alertsTok, err := apitoken.AddScoped(authed.orgs[0].creds.tokens.Path(), "alerts", fixedNow, time.Time{}, []string{"alerts:admin"})
	if err != nil {
		t.Fatal(err)
	}
	alertsBearer := []string{"Authorization", "Bearer " + alertsTok}
	deliveries := "/api/v1/alerts/deliveries"

	// The vendor feed preview (feed:vendor, --vendor-feed): a token with the scope on a server
	// with the feed on, and one with the feed off.
	vendorTokens := filepath.Join(t.TempDir(), "tokens.jsonl")
	vendorTok, err := apitoken.AddScoped(vendorTokens, "vendor", fixedNow, time.Time{}, []string{"feed:vendor"})
	if err != nil {
		t.Fatal(err)
	}
	readerTok, err := apitoken.AddScoped(vendorTokens, "reader", fixedNow, time.Time{}, []string{"read"})
	if err != nil {
		t.Fatal(err)
	}
	vendorOn := newServer(t, ts.root, Options{APITokensFile: vendorTokens, VendorFeed: true, PublicURL: "https://em.example.test"})
	vendorOff := newServer(t, ts.root, Options{APITokensFile: vendorTokens})
	vendorBearer := []string{"Authorization", "Bearer " + vendorTok}
	readerBearer := []string{"Authorization", "Bearer " + readerTok}
	vendorFeed := "/api/v1/vendor-feed.json"

	run, report := "/api/v1/runs/"+ts.chat[1], "/api/v1/runs/"+ts.chat[1]+"/report"
	reportPDF, pack := report+".pdf", run+"/pack"
	firstIssue := decode[DriftIssuesResponse](t, get(t, good, "/api/v1/drift/issues?status=all")).Issues[0]
	issueDetail := detailURL(firstIssue.Stream, firstIssue.Signature)
	changeEvent := changeEventURL(firstIssue.Stream, firstIssue.Signature)
	changeEventHTML := changeEvent + "&format=html"
	// A pack of a run that recorded a transition of the issue (chat run 1: suspected) tampered.
	badIssuePack := copyStore(t, ts.root)
	flipByte(t, filepath.Join(badIssuePack, "runs", ts.chat[1], evidence.FileCollection), `"items":[{`)
	tamperedIssue := newServer(t, badIssuePack, Options{})
	// Page cursors issued by the server, and cursors that name ledger entries the served ledger
	// does not hold (as from a replaced ledger).
	nextOf := func(srv *Server, target string) string {
		t.Helper()
		var page struct {
			NextCursor *string `json:"nextCursor"`
		}
		rec := get(t, srv, target)
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || page.NextCursor == nil {
			t.Fatalf("%s: no nextCursor (%v): %s", target, err, rec.Body.String())
		}
		return url.QueryEscape(*page.NextCursor)
	}
	eventsNext := nextOf(good, "/api/v1/drift/events?limit=1")
	issuesNext := nextOf(good, "/api/v1/drift/issues?status=all&limit=1")
	foreign := func(list string, filters ...string) string {
		return url.QueryEscape(pageCursor{list: list, filter: filterKey(list, filters...), seq: 1, hash: strings.Repeat("ab", 32)}.encode())
	}
	gapsNext := nextOf(gapped, "/api/v1/gaps?limit=1")
	etagOfGet := func(srv *Server, target string) []string {
		t.Helper()
		tag := get(t, srv, target).Header().Get(headerETag)
		if tag == "" {
			t.Fatalf("%s: no ETag", target)
		}
		return []string{"If-None-Match", tag}
	}
	preview := "/api/v1/packs/preview?from=2026-12-01T00:00:00Z&to=2026-12-02T00:00:00Z"
	chatStream := url.QueryEscape(decode[StreamsResponse](t, get(t, good, "/api/v1/streams")).Streams[0].Stream)
	// The sign-in methods (ADR-0025): none, OIDC only, and OIDC with SAML.
	withSAML, _, _ := samlServer(t, func(o *Options) { o.OIDC = testOIDC(nil) })
	withHeaders := map[string][]hsample{
		"GET /api/v1/packs/preview": {{sample{good, preview, 304}, etagOfGet(good, preview)},
			{sample{bad, preview, 503}, []string{"If-None-Match", "*"}}},
		"GET /api/v1/me": {{sample{authed, "/api/v1/me", 200}, bearer},
			{sample{withOIDC, "/api/v1/me", 200}, []string{"Cookie", SessionCookie + "=" + cookie}},
			{sample{authed, "/api/v1/me", 401}, []string{"Authorization", "Bearer emt_nope"}},
			{sample{authed, "/api/v1/me?x=1", 400}, bearer},
			{sample{authed, "/api/v1/me", 200}, noScope}, {sample{withRoles, "/api/v1/me", 200}, reviewer},
			{sample{withRoles, "/api/v1/me", 200}, auditor}, {sample{withRoles, "/api/v1/me", 200}, unlisted}},
		"GET /api/v1/runs": {{sample{authed, "/api/v1/runs?limit=1", 200}, bearer},
			{sample{good, "/api/v1/runs?limit=2", 304}, etagOfGet(good, "/api/v1/runs?limit=2")}},
		"GET /api/v1/runs/{runId}": {{sample{withOIDC, run, 200}, []string{"Cookie", SessionCookie + "=" + cookie}},
			{sample{withRoles, run, 200}, reviewer}},
		"GET /api/v1/streams": {{sample{good, "/api/v1/streams", 304}, etagOfGet(good, "/api/v1/streams")}},
		"GET /api/v1/alerts/deliveries": {{sample{withHistory, deliveries, 200}, histReviewer},
			{sample{withHistory, deliveries + "?state=failed&limit=1", 200}, histReviewer},
			{sample{withHistory, deliveries + "?deliveryId=" + histDeliveredID, 200}, histReviewer},
			{sample{withHistory, deliveries + "?deliveryId=" + strings.Repeat("0", 32), 404}, histReviewer},
			{sample{withHistory, deliveries + "?state=lost", 400}, histReviewer},
			{sample{authed, deliveries, 200}, alertsBearer}, {sample{withRoles, deliveries, 200}, reviewer},
			{sample{authed, deliveries, 403}, bearer}},
		"GET /api/v1/vendor-feed.json": {{sample{vendorOn, vendorFeed, 200}, vendorBearer},
			{sample{vendorOn, vendorFeed + "?suspected=true&limit=1", 200}, vendorBearer},
			{sample{vendorOn, vendorFeed + "?provider=nobody", 200}, vendorBearer},
			{sample{vendorOn, vendorFeed + "?provider=Bad!", 400}, vendorBearer},
			{sample{vendorOn, vendorFeed + "?suspected=yes", 400}, vendorBearer},
			{sample{vendorOn, vendorFeed + "?limit=0", 400}, vendorBearer},
			{sample{vendorOn, vendorFeed + "?limit=51", 400}, vendorBearer},
			{sample{vendorOn, vendorFeed + "?x=1", 400}, vendorBearer},
			{sample{vendorOn, vendorFeed, 304}, append(etagOfGetH(t, vendorOn, vendorFeed, vendorBearer), vendorBearer...)},
			{sample{vendorOn, vendorFeed, 403}, readerBearer},
			{sample{vendorOff, vendorFeed, 404}, vendorBearer},
			{sample{vendorOn, vendorFeed, 401}, nil}},
		// An ETag never turns an error into 304: the ledger is verified first.
		"GET /api/v1/drift/events": {{sample{good, "/api/v1/drift/events", 304}, etagOfGet(good, "/api/v1/drift/events")},
			{sample{good, "/api/v1/drift/events", 304}, []string{"If-None-Match", "*"}},
			{sample{bad, "/api/v1/drift/events", 503}, []string{"If-None-Match", "*"}}},
		"GET /api/v1/drift/issues": {{sample{good, "/api/v1/drift/issues?status=all&cursor=" + issuesNext, 304},
			etagOfGet(good, "/api/v1/drift/issues?status=all&cursor="+issuesNext)}},
		"GET /api/v1/drift/issues/detail": {{sample{good, issueDetail, 304}, etagOfGet(good, issueDetail)},
			{sample{bad, issueDetail, 503}, []string{"If-None-Match", "*"}}},
		// The Change Event is computed (ledger and packs verified) before the tag is compared.
		"GET /api/v1/drift/issues/change-event": {{sample{good, changeEvent, 304}, etagOfGet(good, changeEvent)},
			{sample{good, changeEventHTML, 304}, etagOfGet(good, changeEventHTML)},
			{sample{bad, changeEvent, 503}, []string{"If-None-Match", "*"}},
			{sample{tamperedIssue, changeEvent, 409}, []string{"If-None-Match", "*"}},
			{sample{withOIDC, changeEvent, 200}, []string{"Cookie", SessionCookie + "=" + cookie}},
			{sample{withRoles, changeEvent, 200}, reviewer}, {sample{authed, changeEventHTML, 200}, bearer}},
		"GET /api/v1/gaps":  {{sample{gapped, "/api/v1/gaps", 304}, etagOfGet(gapped, "/api/v1/gaps")}},
		"GET /api/v1/heads": {{sample{withHeads, "/api/v1/heads", 304}, etagOfGet(withHeads, "/api/v1/heads")}},
		"GET /api/v1/fixtures": {{sample{withFixtures, "/api/v1/fixtures", 304}, etagOfGet(withFixtures, "/api/v1/fixtures")},
			{sample{badFixtures, "/api/v1/fixtures", 503}, []string{"If-None-Match", "*"}},
			{sample{authed, "/api/v1/fixtures", 200}, bearer}, {sample{withRoles, "/api/v1/fixtures", 200}, reviewer}},
		"GET /api/v1/changes": {{sample{watched, "/api/v1/changes", 304}, etagOfGet(watched, "/api/v1/changes")}},
		"GET /api/v1/weekly":  {{sample{watched, "/api/v1/weekly?week=2026-W49", 304}, etagOfGet(watched, "/api/v1/weekly?week=2026-W49")}},
		"GET /api/v1/weekly/report.pdf": {{sample{watched, "/api/v1/weekly/report.pdf?week=2026-W49", 304},
			etagOfGet(watched, "/api/v1/weekly/report.pdf?week=2026-W49")},
			{sample{bad, "/api/v1/weekly/report.pdf", 503}, []string{"If-None-Match", "*"}}},
		"GET /api/v1/runs/{runId}/report.pdf": {{sample{good, reportPDF, 304}, etagOfGet(good, reportPDF)},
			{sample{bad, reportPDF, 503}, []string{"If-None-Match", "*"}}},
		// A pack that does not verify is never answered with 304, whatever tag the client sends.
		"GET /api/v1/runs/{runId}/pack": {{sample{good, pack, 304}, etagOfGet(good, pack)},
			{sample{tampered, "/api/v1/runs/" + ts.chat[0] + "/pack", 409}, []string{"If-None-Match", "*"}},
			{sample{withOIDC, pack, 200}, []string{"Cookie", SessionCookie + "=" + cookie}},
			{sample{authed, pack, 200}, bearer}},
	}
	// External Auditor grants (ADR-0013 §4): a grant token and a signed-in auditor, each with a
	// grant for one run, and an auditor without a grant, on a server with grants and roles files.
	grantsFile := filepath.Join(t.TempDir(), "grants.jsonl")
	grantTok := addGrant(t, grantsFile, grant.Request{Name: "firm-x", Token: true, Runs: []string{ts.chat[1]}})
	addGrant(t, grantsFile, grant.Request{Name: "aud", Subject: "auditor", Runs: []string{ts.chat[1]}})
	withGrants, _, _ := oidcServer(t, ts.root, func(o *Options) {
		o.RolesFile = writeRoles(t, `{"version":1,"people":[{"subject":"auditor","role":"External Auditor"},{"subject":"auditor2","role":"External Auditor"}]}`)
		o.AuditorGrantsFile = grantsFile
	})
	grantBearer := []string{"Authorization", "Bearer " + grantTok}
	grantAuditor := []string{"Cookie", SessionCookie + "=" + addSession(t, withGrants, "auditor", "", "")}
	noGrantAuditor := []string{"Cookie", SessionCookie + "=" + addSession(t, withGrants, "auditor2", "", "")}
	otherRun := "/api/v1/runs/" + ts.chat[0]
	for op, list := range map[string][]hsample{
		"GET /api/v1/me": {{sample{withGrants, "/api/v1/me", 200}, grantBearer}, {sample{withGrants, "/api/v1/me", 200}, grantAuditor},
			{sample{withGrants, "/api/v1/me", 200}, noGrantAuditor}},
		"GET /api/v1/runs/{runId}": {{sample{withGrants, run, 200}, grantBearer}, {sample{withGrants, run, 200}, grantAuditor},
			{sample{withGrants, otherRun, 403}, grantBearer}, {sample{withGrants, otherRun, 403}, grantAuditor},
			{sample{withGrants, run, 403}, noGrantAuditor}},
		"GET /api/v1/runs/{runId}/report": {{sample{withGrants, report, 200}, grantBearer},
			{sample{withGrants, otherRun + "/report", 403}, grantBearer}},
		"GET /api/v1/runs/{runId}/report.pdf": {{sample{withGrants, reportPDF, 200}, grantAuditor},
			{sample{withGrants, otherRun + "/report.pdf", 403}, grantAuditor}},
		"GET /api/v1/runs/{runId}/pack": {{sample{withGrants, pack, 200}, grantBearer},
			{sample{withGrants, otherRun + "/pack", 403}, grantBearer}},
		"GET /api/v1/streams": {{sample{withGrants, "/api/v1/streams", 403}, grantBearer},
			{sample{withGrants, "/api/v1/streams", 403}, grantAuditor}},
	} {
		withHeaders[op] = append(withHeaders[op], list...)
	}
	// The audit log (ADR-0021): a Quality Reviewer (audit:read) and an auditor grant token made
	// with the audit log, on a server with an audit signing key; the same reviewer on a server
	// without one (export 503); a server whose audit store fails (fail closed, 503); callers
	// without audit:read (403).
	auditGrants := filepath.Join(t.TempDir(), "grants.jsonl")
	auditGrantTok := addGrant(t, auditGrants, grant.Request{Name: "audit-firm", Token: true, AuditLog: true})
	withAudit, _, _ := oidcServer(t, ts.root, func(o *Options) {
		o.RolesFile = writeRoles(t, `{"version":1,"people":[{"subject":"qr","role":"Quality Reviewer"}]}`)
		o.AuditorGrantsFile = auditGrants
		o.AuditSigner = testAuditSigner(t)
	})
	auditReviewer := []string{"Cookie", SessionCookie + "=" + addSession(t, withAudit, "qr", "", "")}
	auditBearer := []string{"Authorization", "Bearer " + auditGrantTok}
	failingAudit, _, _ := oidcServer(t, ts.root, func(o *Options) {
		o.RolesFile = writeRoles(t, `{"version":1,"people":[{"subject":"qr","role":"Quality Reviewer"}]}`)
		o.AuditLog = auditlog.New(failingStore{org: "default"})
		o.AuditSigner = testAuditSigner(t)
	})
	failingReviewer := []string{"Cookie", SessionCookie + "=" + addSession(t, failingAudit, "qr", "", "")}
	for _, h := range [][]string{auditReviewer, auditBearer} { // some history to list
		do(t, withAudit, http.MethodGet, "/api/v1/streams", h...)
		do(t, withAudit, http.MethodGet, "/api/v1/nope", h...)
	}
	for op, list := range map[string][]hsample{
		"GET /api/v1/audit": {{sample{withAudit, "/api/v1/audit", 200}, auditReviewer}, {sample{withAudit, "/api/v1/audit", 200}, auditBearer},
			{sample{withAudit, "/api/v1/audit?limit=1", 200}, auditReviewer},
			{sample{withAudit, "/api/v1/audit?limit=1&cursor=2", 200}, auditReviewer},
			{sample{withAudit, "/api/v1/audit?outcome=denied&action=run.&subject=qr&from=2026-12-01T00:00:00Z&to=2027-01-01T00:00:00Z", 200}, auditReviewer},
			{sample{withAudit, "/api/v1/audit?outcome=maybe", 400}, auditReviewer},
			{sample{withAudit, "/api/v1/audit?cursor=0", 400}, auditReviewer},
			{sample{withAudit, "/api/v1/audit?from=yesterday", 400}, auditReviewer},
			{sample{withAudit, "/api/v1/audit?action=Run", 400}, auditReviewer},
			{sample{withAudit, "/api/v1/audit?limit=501", 400}, auditReviewer},
			{sample{withRoles, "/api/v1/audit", 200}, reviewer}, {sample{withRoles, "/api/v1/audit", 403}, auditor},
			{sample{withGrants, "/api/v1/audit", 403}, grantBearer}, {sample{authed, "/api/v1/audit", 403}, bearer},
			{sample{failingAudit, "/api/v1/audit", 503}, failingReviewer}},
		"GET /api/v1/audit/export": {{sample{withAudit, "/api/v1/audit/export", 200}, auditReviewer},
			{sample{withAudit, "/api/v1/audit/export", 200}, auditBearer},
			{sample{withAudit, "/api/v1/audit/export?x=1", 400}, auditReviewer},
			{sample{withRoles, "/api/v1/audit/export", 503}, reviewer},
			{sample{withGrants, "/api/v1/audit/export", 403}, grantAuditor},
			{sample{failingAudit, "/api/v1/audit/export", 503}, failingReviewer}},
		"GET /api/v1/me": {{sample{withAudit, "/api/v1/me", 200}, auditBearer}},
	} {
		withHeaders[op] = append(withHeaders[op], list...)
	}
	// Several organisations (ADR-0018): /me names the caller's organisation, and a person's.
	multi, orgA, orgB := twoOrgs(t, nil)
	for op, list := range map[string][]hsample{
		"GET /api/v1/me": {{sample{multi, "/api/v1/me", 200}, []string{"Authorization", "Bearer " + orgA.token}},
			{sample{multi, "/api/v1/me", 200}, []string{"Authorization", "Bearer " + orgB.grantTok}},
			{sample{multi, "/api/v1/me", 200}, []string{"Cookie", SessionCookie + "=" + addOrgSession(t, multi, "b", "both")}},
			{sample{multi, "/api/v1/me", 200}, []string{"Cookie", SessionCookie + "=" + addOrgSession(t, multi, "a", orgA.auditor)}},
			{sample{multi, "/api/v1/me", 401}, nil}},
		"GET /api/v1/streams": {{sample{multi, "/api/v1/streams", 200}, []string{"Authorization", "Bearer " + orgB.token}},
			{sample{multi, "/api/v1/streams?org=a", 400}, []string{"Authorization", "Bearer " + orgB.token}}},
	} {
		withHeaders[op] = append(withHeaders[op], list...)
	}
	samples := map[string][]sample{
		"GET /api/v1/packs/preview": {{good, preview, 200}, {gapped, preview, 200}, {tampered, preview, 200},
			{good, preview + "&streams=" + chatStream, 200},
			{good, "/api/v1/packs/preview?from=2026-11-01T00:00:00Z&to=2026-11-02T00:00:00Z", 200}, // no runs: blockers
			{good, "/api/v1/packs/preview?from=2026-12-01T01:00:00%2B01:00&to=2026-12-01T12:00:00Z", 200},
			{good, preview + "&exclude=" + ts.chat[1], 400}, {good, "/api/v1/packs/preview?from=2026-12-01T00:00:00Z", 400},
			{good, "/api/v1/packs/preview?to=2026-12-02T00:00:00Z", 400},
			{good, "/api/v1/packs/preview?from=2026-12-01&to=2026-12-02", 400},
			{good, "/api/v1/packs/preview?from=2026-12-01T00:00:00.5Z&to=2026-12-02T00:00:00Z", 400},
			{good, "/api/v1/packs/preview?from=2026-12-02T00:00:00Z&to=2026-12-02T00:00:00Z", 400},
			{good, preview + "&streams=nope", 400}, {good, preview + "&streams=" + chatStream + "," + chatStream, 400},
			{good, preview + "&streams=", 400}, {bad, preview, 503}},
		"GET /api/v1/me": {{good, "/api/v1/me", 200}, {withOIDC, "/api/v1/me", 401}},
		// Without authentication a caller has read only, so the delivery history is refused.
		"GET /api/v1/alerts/deliveries": {{good, deliveries, 403}},
		// The same for the audit log (audit:read).
		"GET /api/v1/audit":        {{good, "/api/v1/audit", 403}},
		"GET /api/v1/audit/export": {{good, "/api/v1/audit/export", 403}},
		// Without authentication a caller never has feed:vendor (an entitlement, never implied).
		"GET /api/v1/vendor-feed.json": {{good, "/api/v1/vendor-feed.json", 403}},
		"GET /api/v1/health":           {{good, "/api/v1/health", 200}, {bad, "/api/v1/health", 200}, {good, "/api/v1/health?x=1", 400}},
		"GET /api/v1/auth/methods": {{good, PathAuthMethods, 200}, {withOIDC, PathAuthMethods, 200},
			{withSAML, PathAuthMethods, 200}, {withSAML, PathAuthMethods + "?x=1", 400}},
		"GET /api/v1/openapi.yaml": {{good, "/api/v1/openapi.yaml", 200}, {good, "/api/v1/openapi.yaml?x=1", 400}},
		"GET /api/v1/streams":      {{good, "/api/v1/streams", 200}, {gapped, "/api/v1/streams", 200}, {bad, "/api/v1/streams", 503}, {good, "/api/v1/streams?x=1", 400}, {seeded, "/api/v1/streams", 200}},
		"GET /api/v1/runs": {{good, "/api/v1/runs", 200}, {good, "/api/v1/runs?limit=2", 200}, {good, "/api/v1/runs?verdict=FAIL&limit=1", 200},
			{seeded, "/api/v1/runs?verdict=SEED_INCOMPLETE", 200}, {good, "/api/v1/runs?q=CHAT+run_&limit=1", 200},
			{good, "/api/v1/runs?q=no-such-run", 200}, {good, "/api/v1/runs?q=" + strings.Repeat("a", 201), 400},
			{good, "/api/v1/runs?limit=999", 400}, {bad, "/api/v1/runs", 503}},
		"GET /api/v1/runs/{runId}": {{good, run, 200}, {tampered, "/api/v1/runs/" + ts.chat[0], 200}, {good, "/api/v1/runs/run_x", 400},
			{seeded, seedRun, 200}, {dual, dualRun, 200},
			{good, "/api/v1/runs/run_0123456789abcdef0123456789abcdef", 404}, {bad, run, 503}, {noTrust, run, 503}},
		"GET /api/v1/runs/{runId}/report": {{good, report, 200}, {dual, dualRun + "/report", 200}, {tampered, "/api/v1/runs/" + ts.chat[0] + "/report", 409},
			{good, "/api/v1/runs/run_x/report", 400}, {good, "/api/v1/runs/run_0123456789abcdef0123456789abcdef/report", 404},
			{bad, report, 503}, {noTrust, report, 503}},
		"GET /api/v1/runs/{runId}/report.pdf": {{good, reportPDF, 200}, {tampered, "/api/v1/runs/" + ts.chat[0] + "/report.pdf", 409},
			{good, "/api/v1/runs/run_x/report.pdf", 400}, {good, "/api/v1/runs/run_0123456789abcdef0123456789abcdef/report.pdf", 404},
			{good, reportPDF + "?x=1", 400}, {bad, reportPDF, 503}, {noTrust, reportPDF, 503}},
		"GET /api/v1/runs/{runId}/pack": {{good, pack, 200}, {good, "/api/v1/runs/" + ts.mail + "/pack", 200},
			{tampered, "/api/v1/runs/" + ts.chat[0] + "/pack", 409},
			{good, "/api/v1/runs/run_x/pack", 400}, {good, "/api/v1/runs/run_0123456789abcdef0123456789abcdef/pack", 404},
			{good, pack + "?x=1", 400}, {bad, pack, 503}, {noTrust, pack, 503}},
		"GET /api/v1/weekly/report.pdf": {{watched, "/api/v1/weekly/report.pdf?week=2026-W49", 200}, {good, "/api/v1/weekly/report.pdf", 200},
			{good, "/api/v1/weekly/report.pdf?week=W49", 400}, {good, "/api/v1/weekly/report.pdf?x=1", 400},
			{bad, "/api/v1/weekly/report.pdf", 503}, {brokenWatch, "/api/v1/weekly/report.pdf", 503}},
		"GET /api/v1/drift/events": {{good, "/api/v1/drift/events", 200}, {good, "/api/v1/drift/events?stream=x", 200},
			{good, "/api/v1/drift/events?limit=1", 200}, {good, "/api/v1/drift/events?limit=500&cursor=" + eventsNext, 200},
			{good, "/api/v1/drift/events?limit=501", 400}, {good, "/api/v1/drift/events?cursor=x", 400},
			{good, "/api/v1/drift/events?stream=x&cursor=" + eventsNext, 400},
			{good, "/api/v1/drift/events?cursor=" + foreign(listEvents, ""), 409},
			{good, "/api/v1/drift/events?x=1", 400}, {bad, "/api/v1/drift/events", 503}},
		"GET /api/v1/drift/issues/detail": {{good, issueDetail, 200}, {gapped, issueDetail, 200}, {tampered, issueDetail, 200},
			{good, "/api/v1/drift/issues/detail", 400}, {good, "/api/v1/drift/issues/detail?stream=x", 400},
			{good, issueDetail + "&x=1", 400}, {good, detailURL(firstIssue.Stream, "MEAN-001|x|y||z"), 404},
			{good, detailURL("x", firstIssue.Signature), 404}, {bad, issueDetail, 503}, {noTrust, issueDetail, 503}},
		"GET /api/v1/drift/issues/change-event": {{good, changeEvent, 200}, {good, changeEventHTML, 200},
			{good, changeEvent + "&format=json", 200}, {watched, changeEvent, 200}, {gapped, changeEvent, 200},
			{tampered, changeEvent, 200}, // chat run 0 is the baseline, not a run that recorded a transition
			{good, changeEvent + "&format=pdf", 400}, {good, "/api/v1/drift/issues/change-event", 400},
			{good, "/api/v1/drift/issues/change-event?stream=x", 400}, {good, changeEvent + "&x=1", 400},
			{good, changeEventURL(firstIssue.Stream, "MEAN-001|x|y||z"), 404}, {good, changeEventURL("x", firstIssue.Signature), 404},
			{tamperedIssue, changeEvent, 409}, {tamperedIssue, changeEventHTML, 409},
			{bad, changeEvent, 503}, {noTrust, changeEvent, 503}, {brokenWatch, changeEvent, 503}},
		"GET /api/v1/gaps": {{gapped, "/api/v1/gaps", 200}, {good, "/api/v1/gaps", 200},
			{gapped, "/api/v1/gaps?limit=1", 200}, {gapped, "/api/v1/gaps?limit=1&cursor=" + gapsNext, 200},
			{good, "/api/v1/gaps?cursor=" + gapsNext, 409}, {gapped, "/api/v1/gaps?cursor=" + eventsNext, 400},
			{good, "/api/v1/gaps?limit=0", 400}, {good, "/api/v1/gaps?x=1", 400}, {bad, "/api/v1/gaps", 503}},
		"GET /api/v1/heads": {{good, "/api/v1/heads", 200}, {withHeads, "/api/v1/heads", 200}, {rolledBack, "/api/v1/heads", 200},
			{badHeads, "/api/v1/heads", 503}, {bad, "/api/v1/heads", 503}, {good, "/api/v1/heads?x=1", 400}},
		"GET /api/v1/fixtures": {{withFixtures, "/api/v1/fixtures", 200}, {good, "/api/v1/fixtures", 200},
			{bad, "/api/v1/fixtures", 200}, {badFixtures, "/api/v1/fixtures", 503}, {good, "/api/v1/fixtures?x=1", 400}},
		"GET /api/v1/changes": {{watched, "/api/v1/changes", 200}, {watched, "/api/v1/changes?limit=1", 200},
			{watched, "/api/v1/changes?candidates=true&source=example-spec", 200}, {watched, "/api/v1/changes?before=1", 200},
			{good, "/api/v1/changes", 404}, {watched, "/api/v1/changes?limit=0", 400}, {watched, "/api/v1/changes?candidates=yes", 400},
			{watched, "/api/v1/changes?before=-1", 400}, {brokenWatch, "/api/v1/changes", 503}},
		"GET /api/v1/feed.atom": {{watched, "/api/v1/feed.atom", 200}, {good, "/api/v1/feed.atom", 200}, {good, "/api/v1/feed.atom?x=1", 400},
			{bad, "/api/v1/feed.atom", 503}, {brokenWatch, "/api/v1/feed.atom", 503}},
		"GET /api/v1/feed.json": {{watched, "/api/v1/feed.json", 200}, {good, "/api/v1/feed.json", 200}, {good, "/api/v1/feed.json?x=1", 400},
			{bad, "/api/v1/feed.json", 503}, {brokenWatch, "/api/v1/feed.json", 503}, {public, "/api/v1/feed.json", 200}},
		"GET /api/v1/feed.rss": {{public, "/api/v1/feed.rss", 200}, {good, "/api/v1/feed.rss", 404}, {public, "/api/v1/feed.rss?x=1", 400},
			{good, "/api/v1/feed.rss?x=1", 400}, {publicBad, "/api/v1/feed.rss", 503}},
		"GET /api/v1/weekly": {{watched, "/api/v1/weekly?week=2026-W49", 200}, {gapped, "/api/v1/weekly?week=2026-W49", 200},
			{good, "/api/v1/weekly", 200}, {good, "/api/v1/weekly?week=2026-W60", 400}, {good, "/api/v1/weekly?x=1", 400},
			{bad, "/api/v1/weekly", 503}, {brokenWatch, "/api/v1/weekly", 503}},
		"GET /api/v1/weekly/report": {{watched, "/api/v1/weekly/report?week=2026-W49", 200}, {good, "/api/v1/weekly/report?week=W49", 400},
			{bad, "/api/v1/weekly/report", 503}, {brokenWatch, "/api/v1/weekly/report", 503}},
		"GET /api/v1/drift/issues": {{good, "/api/v1/drift/issues?status=all", 200}, {good, "/api/v1/drift/issues", 200},
			{good, "/api/v1/drift/issues?status=all&limit=1", 200}, {good, "/api/v1/drift/issues?status=all&cursor=" + issuesNext, 200},
			{good, "/api/v1/drift/issues?cursor=" + issuesNext, 400}, {good, "/api/v1/drift/issues?status=all&limit=x", 400},
			{good, "/api/v1/drift/issues?status=all&cursor=" + foreign(listIssues, "", "all"), 409},
			{good, "/api/v1/drift/issues?status=x", 400}, {bad, "/api/v1/drift/issues", 503}},
	}
	// The key history (F-EVD-10): verified (the standard store), integrity only (no root key
	// in the store), not configured (no history), and a history that does not verify.
	noRootKey := copyStore(t, ts.root)
	if err := os.Remove(filepath.Join(noRootKey, DirStoreKeys, FileStoreRootKey)); err != nil {
		t.Fatal(err)
	}
	integrityOnly := newServer(t, noRootKey, Options{})
	noHistRoot := copyStore(t, ts.root)
	if err := os.Remove(filepath.Join(noHistRoot, DirStoreKeys, FileStoreHistory)); err != nil {
		t.Fatal(err)
	}
	noHistory := newServer(t, noHistRoot, Options{})
	badHistRoot := copyStore(t, ts.root)
	flipByte(t, filepath.Join(badHistRoot, DirStoreKeys, FileStoreHistory), `"payload":"`)
	badHistory := newServer(t, badHistRoot, Options{})
	samples["GET /api/v1/keys/history"] = []sample{{good, "/api/v1/keys/history", 200}, {integrityOnly, "/api/v1/keys/history", 200},
		{noHistory, "/api/v1/keys/history", 200}, {badHistory, "/api/v1/keys/history", 200},
		{good, "/api/v1/keys/history?x=1", 400}, {noTrust, "/api/v1/keys/history", 503}}
	samples["GET /api/v1/keys/history.jsonl"] = []sample{{good, "/api/v1/keys/history.jsonl", 200},
		{integrityOnly, "/api/v1/keys/history.jsonl", 200}, {noHistory, "/api/v1/keys/history.jsonl", 404},
		{badHistory, "/api/v1/keys/history.jsonl", 503}, {good, "/api/v1/keys/history.jsonl?x=1", 400},
		{noTrust, "/api/v1/keys/history.jsonl", 503}}
	withHeaders["GET /api/v1/keys/history"] = []hsample{{sample{good, "/api/v1/keys/history", 304}, etagOfGet(good, "/api/v1/keys/history")},
		{sample{authed, "/api/v1/keys/history", 200}, bearer}, {sample{withRoles, "/api/v1/keys/history", 200}, reviewer},
		{sample{withGrants, "/api/v1/keys/history", 403}, grantBearer}}
	withHeaders["GET /api/v1/keys/history.jsonl"] = []hsample{{sample{good, "/api/v1/keys/history.jsonl", 304}, etagOfGet(good, "/api/v1/keys/history.jsonl")},
		{sample{badHistory, "/api/v1/keys/history.jsonl", 503}, []string{"If-None-Match", "*"}}}
	// Raw provider JSON (F-WEB-02): both sides of an issue; the baseline's pack tampered; the
	// parameters refused.
	rawBefore, rawAfter := rawURL(firstIssue.Stream, firstIssue.Signature, "before"), rawURL(firstIssue.Stream, firstIssue.Signature, "after")
	samples["GET /api/v1/drift/issues/raw"] = []sample{{good, rawBefore, 200}, {good, rawAfter, 200}, {gapped, rawAfter, 200},
		{tampered, rawBefore, 200}, {tamperedIssue, rawAfter, 200},
		{good, rawAfter + "&providerId=x", 400}, {good, rawURL(firstIssue.Stream, firstIssue.Signature, "middle"), 400},
		{good, "/api/v1/drift/issues/raw?side=after", 400}, {good, rawAfter + "&x=1", 400},
		{good, rawURL(firstIssue.Stream, "MEAN-001|x|y||z", "after"), 404}, {good, rawURL("x", firstIssue.Signature, "after"), 404},
		{bad, rawAfter, 503}, {noTrust, rawAfter, 503}}
	withHeaders["GET /api/v1/drift/issues/raw"] = []hsample{{sample{good, rawAfter, 304}, etagOfGet(good, rawAfter)},
		{sample{bad, rawAfter, 503}, []string{"If-None-Match", "*"}},
		{sample{authed, rawBefore, 200}, bearer}, {sample{withRoles, rawAfter, 200}, reviewer},
		{sample{withGrants, rawAfter, 403}, grantBearer}}
	writes := writeSamples(t, ts, authed, alertsTok, withRoles, reviewer)
	// Pack jobs (ADR-0024): a server with a pack key over a copy of the store, a finished period
	// job, a finished run-pack job and a job held while it signs. Sample paths of a POST carry
	// the request body after a newline (contractRequest).
	gf := newJobFixtureOn(t, ts, copyStore(t, ts.root), func(o *Options) { o.PackJobs.MaxActive = 50 })
	gen := gf.gen
	periodBody, runBody := testPeriodBody, `{"kind":"run-pack","runId":"`+ts.chat[1]+`"}`
	doneJob := createJob(t, gf.srv, periodBody, gen...).JobID
	runJob := createJob(t, gf.srv, runBody, gen...).JobID
	waitJob(t, gf.srv, doneJob, gen...)
	waitJob(t, gf.srv, runJob, gen...)
	gf.tsa.drain()
	gf.tsa.gate = make(chan struct{})
	heldJob := createJob(t, gf.srv, periodBody, gen...).JobID
	<-gf.tsa.calls
	createJob(t, gf.srv, periodBody, append([]string{HeaderIdempotencyKey, `"k2"`}, gen...)...)
	jobs, unknownJob := "/api/v1/packs/jobs", "/api/v1/packs/jobs/job_0123456789abcdef01234567"
	post := func(body string) string { return jobs + "\n" + body }
	withHeaders["POST /api/v1/packs/jobs"] = []hsample{{sample{gf.srv, post(periodBody), 202}, gen},
		{sample{gf.srv, post(runBody), 202}, gen},
		{sample{gf.srv, post(periodBody), 202}, append([]string{HeaderIdempotencyKey, `"k2"`}, gen...)},
		{sample{gf.srv, post(runBody), 422}, append([]string{HeaderIdempotencyKey, `"k2"`}, gen...)},
		{sample{gf.srv, post(`{"kind":"pdf"}`), 400}, gen},
		{sample{gf.srv, post(periodBody), 400}, append([]string{HeaderIdempotencyKey, "k2"}, gen...)},
		{sample{gf.srv, post(`{"kind":"run-pack","runId":"` + noSuchRun + `"}`), 404}, gen},
		{sample{gf.srv, post(`{"kind":"period-pack","from":"2026-11-01T00:00:00Z","to":"2026-11-02T00:00:00Z"}`), 409}, gen},
		{sample{gf.srv, post(periodBody), 412}, append([]string{"If-Match", `"` + strings.Repeat("0", 64) + `"`}, gen...)},
		{sample{gf.srv, post(periodBody), 415}, append([]string{"Content-Type", "text/plain"}, gen...)},
		{sample{authed, post(periodBody), 503}, noScope}} // noScope has pack:generate; authed has no pack key
	withHeaders["GET /api/v1/packs/jobs/{jobId}"] = []hsample{{sample{gf.srv, jobs + "/" + doneJob, 200}, gen},
		{sample{gf.srv, jobs + "/" + heldJob, 200}, gen}, {sample{gf.srv, jobs + "/job_x", 400}, gen},
		{sample{gf.srv, unknownJob, 404}, gen}, {sample{gf.srv, jobs + "/" + doneJob + "?x=1", 400}, gen}}
	withHeaders["DELETE /api/v1/packs/jobs/{jobId}"] = []hsample{{sample{gf.srv, jobs + "/" + heldJob, 200}, gen},
		{sample{gf.srv, jobs + "/" + doneJob, 409}, gen}, {sample{gf.srv, unknownJob, 404}, gen},
		{sample{gf.srv, jobs + "/job_x", 400}, gen}}
	doneDownload := jobs + "/" + doneJob + "/download"
	withHeaders["GET /api/v1/packs/jobs/{jobId}/download"] = []hsample{{sample{gf.srv, doneDownload, 200}, gen},
		{sample{gf.srv, jobs + "/" + runJob + "/download", 200}, gen},
		{sample{gf.srv, doneDownload, 304}, append(etagOfGetH(t, gf.srv, doneDownload, gen), gen...)},
		{sample{gf.srv, jobs + "/" + heldJob + "/download", 409}, gen},
		{sample{gf.srv, unknownJob + "/download", 404}, gen}, {sample{gf.srv, jobs + "/job_x/download", 400}, gen}}
	// A server without authentication (loopback, read only) generates nothing.
	for _, op := range []string{"POST /api/v1/packs/jobs", "GET /api/v1/packs/jobs/{jobId}", "DELETE /api/v1/packs/jobs/{jobId}",
		"GET /api/v1/packs/jobs/{jobId}/download"} {
		_, p, _ := strings.Cut(op, " ")
		samples[op] = []sample{{good, strings.ReplaceAll(p, "{jobId}", doneJob), 403}}
	}

	ops := sp.operations()
	for key := range ops {
		if len(samples[key]) == 0 && !writes.has(key) {
			t.Errorf("no contract samples for %s", key)
		}
		// Every protected operation answers 401 without credentials, on both kinds of server; a
		// public one answers without them.
		_, p, _ := strings.Cut(key, " ")
		p = strings.NewReplacer("{runId}", ts.chat[1], "{name}", "x", "{version}", "1.0.0", "{jobId}", "job_0123456789abcdef01234567").Replace(p)
		if isPublic(p) {
			samples[key] = append(samples[key], sample{authed, p, 200}, sample{withOIDC, p, 200}, sample{withRoles, p, 200})
		} else {
			samples[key] = append(samples[key], sample{authed, p, 401}, sample{withOIDC, p, 401}, sample{withRoles, p, 401})
			withHeaders[key] = append(withHeaders[key], hsample{sample{authed, p, 401}, []string{"Authorization", "Basic dXNlcjpwYXNz"}})
		}
		// Every operation that needs a permission answers 403 to a caller without it: a token
		// without the scope, an External Auditor, a person the roles file does not name.
		if _, ok := ops[key]["responses"].(map[string]any)["403"]; ok {
			lacking := noScope // pack:generate only
			if routePerm(good, key) == string(authz.PackGenerate) {
				lacking = bearer // read only
			}
			withHeaders[key] = append(withHeaders[key], hsample{sample{authed, p, 403}, lacking},
				hsample{sample{withRoles, p, 403}, auditor}, hsample{sample{withRoles, p, 403}, unlisted})
		}
	}
	check := func(op, label string, rec *httptest.ResponseRecorder, wantStatus int) {
		t.Helper()
		resp, body := rec.Result(), rec.Body.Bytes()
		label = op + " " + label
		if resp.StatusCode != wantStatus {
			t.Errorf("%s: status %d, want %d: %s", label, resp.StatusCode, wantStatus, body)
			return
		}
		responses := ops[op]["responses"].(map[string]any)
		r, ok := responses[strconv.Itoa(resp.StatusCode)]
		if !ok {
			if r, ok = responses["default"]; !ok || resp.StatusCode < 400 {
				t.Errorf("%s: status %d is not declared", label, resp.StatusCode)
				return
			}
		}
		// The ETag header: sent exactly when declared, valid against its schema, and (on a 200)
		// the SHA-256 of the body.
		etag := resp.Header.Get(headerETag)
		headers, _ := sp.resolve(t, r.(map[string]any))["headers"].(map[string]any)
		if decl, ok := headers[headerETag].(map[string]any); ok {
			// A ResourceVersion tag (ADR-0023 §4) names the resource's state for If-Match; it is
			// not a digest of the body.
			version := decl["$ref"] == "#/components/headers/ResourceVersion"
			schema := sp.resolve(t, decl)["schema"].(map[string]any)
			for _, e := range sp.validate(t, schema, etag, label+" ETag") {
				t.Error(e)
			}
			if resp.StatusCode == http.StatusOK && !version && etag != etagOf(body) {
				t.Errorf("%s: ETag %s is not the SHA-256 of the body", label, etag)
			}
		} else if etag != "" {
			t.Errorf("%s %d: undeclared ETag header", label, resp.StatusCode)
		}
		// X-Request-Id: on every response, declared for every response, valid against its schema.
		rid := resp.Header.Get(headerRequestID)
		if decl, ok := headers[headerRequestID].(map[string]any); ok {
			for _, e := range sp.validate(t, sp.resolve(t, decl)["schema"].(map[string]any), rid, label+" X-Request-Id") {
				t.Error(e)
			}
		} else {
			t.Errorf("%s %d: X-Request-Id is not declared for this response", label, resp.StatusCode)
		}
		if resp.StatusCode == http.StatusNotModified || resp.StatusCode == http.StatusNoContent {
			if len(body) != 0 || resp.Header.Get("Content-Type") != "" {
				t.Errorf("%s: %d with a body or a Content-Type", label, resp.StatusCode)
			}
			return
		}
		content, _ := sp.resolve(t, r.(map[string]any))["content"].(map[string]any)
		mt, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		if err != nil {
			t.Errorf("%s: Content-Type %q", label, resp.Header.Get("Content-Type"))
			return
		}
		media, ok := content[mt].(map[string]any)
		if !ok {
			t.Errorf("%s %d: media type %s not declared", label, resp.StatusCode, mt)
			return
		}
		if mt != mediaJSON && mt != "application/problem+json" && mt != mediaJSONFeed {
			// The HTML reports and the YAML document are string bodies; the ZIP and the PDFs are
			// binary bodies, and declare the RFC 9530 digest of their bytes.
			if decl, ok := headers[headerReprDigest].(map[string]any); ok {
				got := resp.Header.Get(headerReprDigest)
				for _, e := range sp.validate(t, sp.resolve(t, decl)["schema"].(map[string]any), got, label+" Repr-Digest") {
					t.Error(e)
				}
				sum := sha256.Sum256(body)
				if want := "sha-256=:" + base64.StdEncoding.EncodeToString(sum[:]) + ":"; got != want {
					t.Errorf("%s: Repr-Digest %q, want %q", label, got, want)
				}
			}
			return
		}
		for _, e := range sp.validate(t, media["schema"].(map[string]any), decodeJSON(t, body), fmt.Sprintf("%s %d", label, resp.StatusCode)) {
			t.Error(e)
		}
		if mt == "application/problem+json" {
			var p Problem
			if err := json.Unmarshal(body, &p); err != nil || p.RequestID != rid {
				t.Errorf("%s %d: problem requestId %q, want the X-Request-Id %q (%v)", label, resp.StatusCode, p.RequestID, rid, err)
			}
		}
	}
	for op, list := range samples {
		for _, smp := range list {
			withHeaders[op] = append(withHeaders[op], hsample{smp, nil})
		}
	}
	for op, list := range withHeaders {
		if ops[op] == nil {
			t.Errorf("samples for %s, which is not in the spec", op)
			continue
		}
		for _, smp := range list {
			rec := contractRequest(t, smp.server, op, smp.path, smp.hdr)
			check(op, "("+smp.path+")", rec, smp.status)
			if smp.status == http.StatusUnauthorized && rec.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Errorf("%s (%s): 401 without WWW-Authenticate: Bearer", op, smp.path)
			}
			if smp.status == http.StatusForbidden {
				p := problem(t, rec, http.StatusForbidden, ProblemForbidden)
				wantAuth := ""
				switch {
				case smp.server == authed || smp.server == vendorOn:
					wantAuth = fmt.Sprintf(`Bearer error="insufficient_scope", scope="%s"`, routePerm(good, op))
				case smp.server == withGrants && len(smp.hdr) == 2 && smp.hdr[0] == "Authorization":
					wantAuth = `Bearer error="insufficient_scope"` // a grant token: no scope opens the resource
				}
				if got := rec.Header().Get("WWW-Authenticate"); got != wantAuth {
					t.Errorf("%s (%s): 403 WWW-Authenticate %q, want %q (%s)", op, smp.path, got, wantAuth, p.Detail)
				}
			}
		}
	}
	// The write and administration operations (ADR-0023), in order: each step may depend on
	// the ones before it.
	for _, st := range writes {
		if ops[st.op] == nil {
			t.Errorf("write samples for %s, which is not in the spec", st.op)
			continue
		}
		method, _, _ := strings.Cut(st.op, " ")
		rec := send(t, st.server, method, st.path, st.body, st.hdr...)
		check(st.op, "("+st.label+")", rec, st.status)
		if st.problem != "" && rec.Code == st.status {
			problem(t, rec, st.status, st.problem)
		}
	}
	// Errors outside the per-operation lists must match the operation's default response.
	hostChecked := newServer(t, ts.root, Options{AllowedHosts: []string{"127.0.0.1:8080"}})
	check("GET /api/v1/runs", "(POST)", do(t, good, http.MethodPost, "/api/v1/runs"), 405)
	check("GET /api/v1/health", "(bad Host)", do(t, hostChecked, http.MethodGet, "/api/v1/health", "Host", "evil.example"), 403)
}

// The validator must reject what the contract forbids; otherwise the tests above prove nothing.
func TestContractValidatorRejects(t *testing.T) {
	sp := loadSpec(t)
	ref := func(name string) map[string]any { return map[string]any{"$ref": "#/components/schemas/" + name} }
	ok := `{"runId":"run_0123456789abcdef0123456789abcdef","at":"2026-12-01T09:00:00Z","verdict":"PASS"}`
	if errs := sp.validate(t, ref("LastRun"), decodeJSON(t, []byte(ok)), "ok"); len(errs) != 0 {
		t.Fatalf("valid value rejected: %v", errs)
	}
	for name, c := range map[string]struct {
		schema string
		body   string
	}{
		"missing required":  {"LastRun", `{"runId":"run_0123456789abcdef0123456789abcdef","at":"2026-12-01T09:00:00Z"}`},
		"undeclared field":  {"LastRun", `{"runId":"run_0123456789abcdef0123456789abcdef","at":"2026-12-01T09:00:00Z","verdict":"PASS","x":1}`},
		"enum":              {"LastRun", `{"runId":"run_0123456789abcdef0123456789abcdef","at":"2026-12-01T09:00:00Z","verdict":"OK"}`},
		"pattern":           {"LastRun", `{"runId":"run_x","at":"2026-12-01T09:00:00Z","verdict":"PASS"}`},
		"date-time":         {"LastRun", `{"runId":"run_0123456789abcdef0123456789abcdef","at":"yesterday","verdict":"PASS"}`},
		"type":              {"RunSummary", `{"runId":"run_0123456789abcdef0123456789abcdef","seq":"0"}`},
		"integer":           {"Problem", `{"type":"https://evidencemesh.io/problems/internal","title":"x","status":1.5,"detail":"x"}`},
		"minimum":           {"RunSummary", `{"runId":"run_0123456789abcdef0123456789abcdef","seq":-1,"stream":"s","at":"2026-12-01T09:00:00Z","verdict":"PASS","manifestSha256":"` + strings.Repeat("0", 64) + `","driftSignatures":0,"driftEvents":0}`},
		"oneOf none":        {"StreamSummary", `{"stream":"s","runs":0,"pass":0,"warn":0,"fail":0,"inconclusive":0,"firstRunAt":null,"lastRun":7,"openIssues":0}`},
		"array items":       {"DriftIssueList", `{"ledger":{"verified":true,"entries":0,"headHash":"","sha256":"` + strings.Repeat("0", 64) + `","policy":{"confirmations":2,"flakyWindow":10,"flakyFlips":3}},"issues":[1]}`},
		"verified is true":  {"LedgerState", `{"verified":false,"entries":0,"headHash":"","sha256":"` + strings.Repeat("0", 64) + `","policy":{"confirmations":2,"flakyWindow":10,"flakyFlips":3}}`},
		"problem type enum": {"Problem", `{"type":"about:blank","title":"x","status":400,"detail":"x"}`},
	} {
		if errs := sp.validate(t, ref(c.schema), decodeJSON(t, []byte(c.body)), name); len(errs) == 0 {
			t.Errorf("%s: accepted %s", name, c.body)
		}
	}
	if errs := sp.validate(t, map[string]any{"anyOf": []any{}}, "x", "kw"); len(errs) == 0 {
		t.Error("unsupported keyword accepted")
	}
	if errs := sp.validate(t, map[string]any{"type": "string", "maxLength": json.Number("2")}, "abc", "len"); len(errs) == 0 {
		t.Error("maxLength not enforced")
	}
	if errs := sp.validate(t, map[string]any{"type": "integer", "maximum": json.Number("2")}, json.Number("3"), "max"); len(errs) == 0 {
		t.Error("maximum not enforced")
	}
	for _, ty := range []string{"number", "boolean", "array", "object", "null", "bogus"} {
		if jsonType("x", ty) {
			t.Errorf("string accepted as %s", ty)
		}
	}
}

// routePerm is the permission of the operation "METHOD /path".
func routePerm(s *Server, op string) string {
	m, p, _ := strings.Cut(op, " ")
	for _, r := range s.routes {
		if strings.EqualFold(r.Method, m) && r.Pattern == p {
			return string(r.Perm)
		}
	}
	return ""
}

// The page-size limits and the runs search bound in openapi.yaml are the ones the handlers
// enforce, and every list the web app pages with its rows-per-page setting (25, 50, 100 or 200;
// web/src/lib/prefs.ts) accepts the largest of them.
func TestContractListLimitsMatchServer(t *testing.T) {
	sp := loadSpec(t)
	ops := sp.operations()
	param := func(op, name string) map[string]any {
		t.Helper()
		for _, p := range ops[op]["parameters"].([]any) {
			p := sp.resolve(t, p.(map[string]any))
			if p["name"] == name {
				return sp.resolve(t, p["schema"].(map[string]any))
			}
		}
		t.Fatalf("%s has no parameter %s", op, name)
		return nil
	}
	num := func(v any) int {
		n, err := strconv.Atoi(fmt.Sprint(v))
		if err != nil {
			t.Fatalf("not an integer: %v", v)
		}
		return n
	}
	const webMaxPageSize = 200
	for op, want := range map[string][2]int{
		"GET /api/v1/runs":         {defaultRunsLimit, maxRunsLimit},
		"GET /api/v1/drift/issues": {defaultPageLimit, maxPageLimit},
		"GET /api/v1/drift/events": {defaultPageLimit, maxPageLimit},
		"GET /api/v1/gaps":         {defaultPageLimit, maxPageLimit},
	} {
		lim := param(op, "limit")
		if num(lim["default"]) != want[0] || num(lim["maximum"]) != want[1] || num(lim["minimum"]) != 1 {
			t.Errorf("%s: limit schema %v, server default %d and maximum %d", op, lim, want[0], want[1])
		}
		if want[1] < webMaxPageSize {
			t.Errorf("%s: maximum limit %d is below the web app's largest page size %d", op, want[1], webMaxPageSize)
		}
		if c := param(op, "cursor"); num(c["maxLength"]) != maxFilterLen {
			t.Errorf("%s: cursor maxLength %v, server %d", op, c["maxLength"], maxFilterLen)
		}
	}
	if q := param("GET /api/v1/runs", "q"); num(q["maxLength"]) != maxRunsQueryLen {
		t.Errorf("runs q maxLength %v, server %d", q["maxLength"], maxRunsQueryLen)
	}
}

// contractRequest sends one contract sample with the operation's method. A POST sample's path
// carries its JSON body after a newline; Content-Type is application/json unless hdr sets it.
func contractRequest(t *testing.T, srv *Server, op, path string, hdr []string) *httptest.ResponseRecorder {
	t.Helper()
	method, _, _ := strings.Cut(op, " ")
	target, body, _ := strings.Cut(path, "\n")
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", mediaJSON)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
		if strings.EqualFold(hdr[i], "Host") {
			req.Host = hdr[i+1]
		}
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

// etagOfGetH returns an If-None-Match header with the ETag of a GET sent with hdr.
func etagOfGetH(t *testing.T, srv *Server, target string, hdr []string) []string {
	t.Helper()
	tag := do(t, srv, http.MethodGet, target, hdr...).Header().Get(headerETag)
	if tag == "" {
		t.Fatalf("%s: no ETag", target)
	}
	return []string{"If-None-Match", tag}
}

// wstep is one request of the write contract samples: a method from op, a body and headers.
type wstep struct {
	op, label string
	server    *Server
	path      string
	body      string
	hdr       []string
	status    int
	problem   string // the problem type, when the step checks one
}

type wsteps []wstep

func (ws wsteps) has(op string) bool {
	for _, w := range ws {
		if w.op == op {
			return true
		}
	}
	return false
}

// writeSamples are the contract samples of the write and administration operations (ADR-0023):
// every success and the errors each one declares, on a copy of the store.
func writeSamples(t *testing.T, ts *testStore, authed *Server, alertsTok string, withRoles *Server, reviewer []string) wsteps {
	t.Helper()
	e := newWriteEnv(t, &testStore{env: ts.env, root: copyStore(t, ts.root), chat: ts.chat, mail: ts.mail})
	s := e.s
	tok := bearerHdr(e.adminTok)
	owner := writeSession(t, s, "owner")
	analyst := writeSession(t, s, "analyst")
	with := func(h []string, kv ...string) []string { return append(append([]string{}, h...), kv...) }
	routes, ops, ops2 := "/api/v1/alerts/routes", "/api/v1/alerts/routes/ops", "/api/v1/alerts/routes/ops2"
	route2 := strings.Replace(routeBody, `"name":"ops"`, `"name":"ops2"`, 1)
	chatRoute := `{"name":"chat","chat":{"format":"slack","urlEnv":"EVIDENCEMESH_ALERT_NOT_SET"}}`
	fixture := func(h string) string {
		return `{"name":"sim-contract","version":"1.0.0","provider":"sim","evidenceType":"chat","sourceHash":"` + strings.Repeat(h, 64) +
			`","expectedHash":"` + strings.Repeat("b", 64) + `"}`
	}
	grantBody := `{"name":"contract-grant","token":true,"runs":["` + ts.chat[1] + `"],"expiresInDays":7}`
	const (
		lr, cr, gr, ur, dr = "GET /api/v1/alerts/routes", "POST /api/v1/alerts/routes", "GET /api/v1/alerts/routes/{name}",
			"PUT /api/v1/alerts/routes/{name}", "DELETE /api/v1/alerts/routes/{name}"
		tr, lg, cg, rg, ro = "POST /api/v1/alerts/routes/{name}/test", "GET /api/v1/grants", "POST /api/v1/grants",
			"POST /api/v1/grants/{name}/revoke", "GET /api/v1/admin/roles"
		rf, gf = "POST /api/v1/fixtures", "GET /api/v1/fixtures/{name}/{version}"
	)
	return wsteps{
		{op: lr, label: "empty", server: s, path: routes, hdr: tok, status: 200},
		{op: lr, label: "not configured", server: authed, path: routes, hdr: bearerHdr(alertsTok), status: 404, problem: ProblemNotConfigured},
		{op: lr, label: "query", server: s, path: routes + "?x=1", hdr: tok, status: 400},
		{op: cr, label: "create", server: s, path: routes, body: routeBody, hdr: tok, status: 201},
		{op: cr, label: "create chat", server: s, path: routes, body: chatRoute, hdr: tok, status: 201},
		{op: cr, label: "taken", server: s, path: routes, body: routeBody, hdr: tok, status: 409, problem: ProblemConflict},
		{op: cr, label: "invalid", server: s, path: routes, body: `{"name":"x"}`, hdr: tok, status: 400},
		{op: cr, label: "unknown field", server: s, path: routes, body: `{"name":"x","url":"https://a.example"}`, hdr: tok, status: 400},
		{op: cr, label: "media type", server: s, path: routes, body: routeBody, hdr: with(tok, "Content-Type", "text/plain"), status: 415,
			problem: ProblemUnsupportedMediaType},
		{op: cr, label: "session", server: s, path: routes, body: route2, hdr: with(owner, HeaderIdempotencyKey, `"k-1"`), status: 201},
		{op: cr, label: "replay", server: s, path: routes, body: route2, hdr: with(owner, HeaderIdempotencyKey, `"k-1"`), status: 201},
		{op: cr, label: "key reused", server: s, path: routes, body: chatRoute, hdr: with(owner, HeaderIdempotencyKey, `"k-1"`), status: 422,
			problem: ProblemIdempotencyKeyReused},
		{op: cr, label: "no CSRF token", server: s, path: routes, body: route2, hdr: owner[:2], status: 403, problem: ProblemCSRF},
		{op: cr, label: "no routes file", server: authed, path: routes, body: routeBody, hdr: bearerHdr(alertsTok), status: 404},
		{op: gr, label: "read", server: s, path: ops, hdr: tok, status: 200},
		{op: gr, label: "unknown", server: s, path: routes + "/nope", hdr: tok, status: 404},
		{op: ur, label: "no If-Match", server: s, path: ops, body: `{"match":{},"webhook":{}}`, hdr: tok, status: 428,
			problem: ProblemPreconditionRequired},
		{op: ur, label: "stale", server: s, path: ops, body: `{"match":{},"webhook":{}}`, hdr: with(tok, "If-Match", `"`+strings.Repeat("0", 64)+`"`),
			status: 412, problem: ProblemPreconditionFailed},
		{op: ur, label: "update", server: s, path: ops, body: `{"match":{"kinds":["drift"]},"webhook":{}}`, hdr: with(tok, "If-Match", "*"), status: 200},
		{op: ur, label: "rename", server: s, path: ops, body: `{"name":"other","webhook":{}}`, hdr: with(tok, "If-Match", "*"), status: 400},
		{op: ur, label: "unknown", server: s, path: routes + "/nope", body: `{"webhook":{}}`, hdr: with(tok, "If-Match", "*"), status: 404},
		{op: tr, label: "no secret", server: s, path: ops + "/test", hdr: tok, status: 200},
		{op: tr, label: "chat", server: s, path: routes + "/chat/test", hdr: tok, status: 200},
		{op: tr, label: "unknown", server: s, path: routes + "/nope/test", hdr: tok, status: 404},
		{op: dr, label: "no If-Match", server: s, path: ops2, hdr: tok, status: 428},
		{op: dr, label: "delete", server: s, path: ops2, hdr: with(tok, "If-Match", "*"), status: 204},
		{op: dr, label: "gone", server: s, path: ops2, hdr: with(tok, "If-Match", "*"), status: 404},
		{op: lg, label: "list", server: s, path: "/api/v1/grants", hdr: owner, status: 200},
		{op: lg, label: "not configured", server: withRoles, path: "/api/v1/grants", hdr: reviewer, status: 404, problem: ProblemNotConfigured},
		{op: cg, label: "token", server: s, path: "/api/v1/grants", body: grantBody, hdr: with(owner, HeaderIdempotencyKey, `"g-1"`), status: 201},
		{op: cg, label: "replay", server: s, path: "/api/v1/grants", body: grantBody, hdr: with(owner, HeaderIdempotencyKey, `"g-1"`), status: 201},
		{op: cg, label: "taken", server: s, path: "/api/v1/grants", body: grantBody, hdr: owner, status: 409, problem: ProblemConflict},
		{op: cg, label: "unknown run", server: s, path: "/api/v1/grants", body: `{"name":"g2","token":true,"runs":["run_` + strings.Repeat("0", 32) + `"]}`,
			hdr: owner, status: 400},
		{op: rg, label: "revoke", server: s, path: "/api/v1/grants/existing/revoke", hdr: owner, status: 200},
		{op: rg, label: "again", server: s, path: "/api/v1/grants/existing/revoke", hdr: owner, status: 409, problem: ProblemConflict},
		{op: rg, label: "unknown", server: s, path: "/api/v1/grants/nope/revoke", hdr: owner, status: 404},
		{op: ro, label: "owner", server: s, path: "/api/v1/admin/roles", hdr: owner, status: 200},
		{op: ro, label: "query", server: s, path: "/api/v1/admin/roles?x=1", hdr: owner, status: 400},
		{op: rf, label: "register", server: s, path: "/api/v1/fixtures", body: fixture("a"), hdr: analyst, status: 201},
		{op: rf, label: "unchanged", server: s, path: "/api/v1/fixtures", body: fixture("a"), hdr: analyst, status: 200},
		{op: rf, label: "immutable", server: s, path: "/api/v1/fixtures", body: fixture("c"), hdr: analyst, status: 409, problem: ProblemImmutable},
		{op: rf, label: "invalid", server: s, path: "/api/v1/fixtures", body: `{"name":"x"}`, hdr: analyst, status: 400},
		{op: gf, label: "read", server: s, path: "/api/v1/fixtures/sim-contract/1.0.0", hdr: tok, status: 200},
		{op: gf, label: "unknown", server: s, path: "/api/v1/fixtures/sim-contract/9.9.9", hdr: tok, status: 404},
		{op: gf, label: "query", server: s, path: "/api/v1/fixtures/sim-contract/1.0.0?x=1", hdr: tok, status: 400},
	}
}
