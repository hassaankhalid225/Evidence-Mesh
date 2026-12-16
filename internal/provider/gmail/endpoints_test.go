package gmail

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/endpointscan"
)

// FR-REC-02, static half: every path this package builds is on the allow-list, every URL it
// names is on an allow-listed origin, and every entry cites Google's documentation.
func TestEndpointAllowListStatic(t *testing.T) {
	al := Endpoints()
	if err := al.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, e := range al.Endpoints {
		if !strings.HasPrefix(e.Doc, "https://developers.google.com/") {
			t.Errorf("%s %s: doc %q is not official Google documentation", e.Method, e.Path, e.Doc)
		}
	}
	probs, err := endpointscan.Check(".", al, []endpointscan.Builder{
		{Name: "apiPath", Origin: provider.OriginAPI, Prefix: "/gmail/v1/users/{userId}", Mode: endpointscan.Segments},
		{Name: "uploadPath", Origin: provider.OriginAPI, Prefix: "/upload/gmail/v1/users/{userId}", Mode: endpointscan.Segments},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range probs {
		t.Error(p)
	}
}

// FR-REC-02, runtime half: a request off the allow-list (or on it for another role) is refused
// before a token is requested or anything is sent.
func TestEndpointAllowListRuntime(t *testing.T) {
	hits := 0
	p := standalone(t, func(w http.ResponseWriter, _ *http.Request) { hits++; _, _ = io.WriteString(w, `{}`) })
	tokens := 0
	p.Tokens = TokenFunc(func(context.Context) (string, error) { tokens++; return testToken, nil })
	for _, c := range []struct {
		role   provider.Role
		method string
		url    string
	}{
		{provider.RoleCollect, http.MethodGet, p.apiPath("threads")},                     // not used by any recipe
		{provider.RoleCollect, http.MethodGet, p.apiPath("settings", "filters")},         // other data
		{provider.RoleCollect, http.MethodPost, p.apiPath("messages", "m1", "trash")},    // a seeding write from the collector
		{provider.RoleCollect, http.MethodDelete, p.apiPath("messages", "m1")},           // permanent delete: never listed
		{provider.RoleSeed, http.MethodPost, p.uploadPath("messages", "import")},         // import is not the seeding method
		{provider.RoleCollect, http.MethodGet, p.BaseURL + "/gmail/v2/users/x/messages"}, // other API version
	} {
		_, err := p.send(context.Background(), c.role, c.method, c.url, nil, "")
		var ee *provider.EndpointError
		if !errors.As(err, &ee) {
			t.Errorf("%s %s %s: %v", c.role, c.method, c.url, err)
		}
	}
	if hits != 0 || tokens != 0 {
		t.Fatalf("%d requests sent, %d tokens requested for refused endpoints", hits, tokens)
	}
	// The token request is checked too.
	sa := &ServiceAccount{TokenURL: "http://127.0.0.1:1/oauth2/v4/token"}
	if err := Endpoints().CheckURL(provider.RoleAuth, provider.OriginAuth, http.MethodPost, sa.TokenURL, ""); err == nil {
		t.Error("undocumented token path accepted")
	}
	if err := Endpoints().CheckURL(provider.RoleAuth, provider.OriginAuth, http.MethodPost, DefaultTokenURL, ""); err != nil {
		t.Errorf("documented token endpoint refused: %v", err)
	}
}
