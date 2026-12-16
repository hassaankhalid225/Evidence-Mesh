package slack

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/endpointscan"
)

// FR-REC-02, static half: every Web API method this package calls is on the allow-list, every
// URL it names is on an allow-listed origin, and every entry cites Slack's documentation.
func TestEndpointAllowListStatic(t *testing.T) {
	al := Endpoints()
	if err := al.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, e := range al.Endpoints {
		if !strings.HasPrefix(e.Doc, "https://docs.slack.dev/") {
			t.Errorf("%s %s: doc %q is not official Slack documentation", e.Method, e.Path, e.Doc)
		}
	}
	probs, err := endpointscan.Check(".", al, []endpointscan.Builder{
		{Name: "api", Origin: provider.OriginAPI, Mode: endpointscan.Method, Arg: 1},     // collector: c.api(ctx, method, …)
		{Name: "call", Origin: provider.OriginAPI, Mode: endpointscan.Method, Arg: 5},    // seeder: s.call(ctx, st, action, key, httpMethod, method, …)
		{Name: "callAPI", Origin: provider.OriginAPI, Mode: endpointscan.Method, Arg: 4}, // p.callAPI(ctx, role, tokens, httpMethod, method, …)
		{Name: "apiURL", Origin: provider.OriginAPI, Mode: endpointscan.Method, Arg: 0},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range probs {
		t.Error(p)
	}
}

// FR-REC-02, runtime half: a method off the allow-list (or on it for another role) is refused
// before a token is requested or anything is sent.
func TestEndpointAllowListRuntime(t *testing.T) {
	hits := 0
	p := standalone(t, func(w http.ResponseWriter, _ *http.Request) { hits++; _, _ = w.Write([]byte(`{"ok":true}`)) })
	tokens := 0
	tok := TokenFunc(func(context.Context) (string, error) { tokens++; return testCollectToken, nil })
	p.SeedTokens, p.CollectTokens = tok, tok
	for _, c := range []struct {
		role       provider.Role
		httpMethod string
		method     string
	}{
		{provider.RoleCollect, http.MethodGet, "users.list"},             // other data
		{provider.RoleCollect, http.MethodGet, "search.messages"},        // a different collection method
		{provider.RoleCollect, http.MethodPost, "chat.postMessage"},      // a seeding write from the collector
		{provider.RoleCollect, http.MethodGet, "files.info"},             // the seeder's read-back
		{provider.RoleCollect, http.MethodPost, "conversations.history"}, // listed for GET only
		{provider.RoleSeed, http.MethodPost, "admin.conversations.delete"},
	} {
		_, err := p.callAPI(context.Background(), c.role, tok, c.httpMethod, c.method, url.Values{})
		var ee *provider.EndpointError
		if !errors.As(err, &ee) {
			t.Errorf("%s %s %s: %v", c.role, c.httpMethod, c.method, err)
		}
	}
	if hits != 0 || tokens != 0 {
		t.Fatalf("%d requests sent, %d tokens requested for refused endpoints", hits, tokens)
	}
	// File hosts: the collector may only GET, the seeder may only POST (upload).
	if err := Endpoints().Check(provider.RoleCollect, provider.OriginFiles, http.MethodPost, "/upload/v1/x"); err == nil {
		t.Error("collector POST to a file host accepted")
	}
	if err := Endpoints().Check(provider.RoleSeed, provider.OriginFiles, http.MethodGet, "/files-pri/T-F/a"); err == nil {
		t.Error("seeder GET from a file host accepted")
	}
	if err := Endpoints().Check(provider.RoleCollect, provider.OriginFiles, http.MethodGet, "/files-pri/T-F/a"); err != nil {
		t.Errorf("collector download refused: %v", err)
	}
}
