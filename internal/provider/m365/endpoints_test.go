package m365

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/endpointscan"
)

// FR-REC-02, static half: every path this package builds is on the allow-list, every URL it
// names is on an allow-listed origin, and every entry cites a Microsoft Learn page.
func TestEndpointAllowListStatic(t *testing.T) {
	al := Endpoints()
	if err := al.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, e := range al.Endpoints {
		if !strings.HasPrefix(e.Doc, "https://learn.microsoft.com/") {
			t.Errorf("%s %s: doc %q is not official Microsoft documentation", e.Method, e.Path, e.Doc)
		}
	}
	probs, err := endpointscan.Check(".", al, []endpointscan.Builder{
		{Name: "userPath", Origin: provider.OriginAPI, Prefix: "/users/{mailbox}", Mode: endpointscan.Segments},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range probs {
		t.Error(p)
	}
}

// FR-REC-02, runtime half: a request off the allow-list (or on it for another role) is refused
// before a token is requested or anything is sent, including a nextLink the server returns.
func TestEndpointAllowListRuntime(t *testing.T) {
	hits := 0
	p := standaloneGraph(t, func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = io.WriteString(w, `{}`)
	})
	tokens := 0
	p.Tokens = TokenFunc(func(context.Context) (string, error) { tokens++; return testToken, nil })
	for _, c := range []struct {
		role   provider.Role
		method string
		url    string
	}{
		{provider.RoleCollect, http.MethodGet, p.userPath("messages")},                                                       // all-mailbox listing: not the recipe's endpoint
		{provider.RoleCollect, http.MethodGet, p.userPath("contacts")},                                                       // other data
		{provider.RoleCollect, http.MethodPost, p.userPath("mailFolders")},                                                   // a seeding write from the collector
		{provider.RoleCollect, http.MethodGet, p.userPath("messages", "m1")},                                                 // the seeder's read-back path
		{provider.RoleSeed, http.MethodDelete, p.userPath("mailFolders", "f1")},                                              // never listed
		{provider.RoleCollect, http.MethodGet, p.BaseURL + "/../v1.0/users/x/mailFolders/f1"},                                // dot segment
		{provider.RoleCollect, http.MethodGet, strings.TrimSuffix(p.BaseURL, "/v1.0") + "/beta" + "/users/x/mailFolders/f1"}, // other API version
	} {
		_, err := p.send(context.Background(), c.role, c.method, c.url, nil)
		var ee *provider.EndpointError
		if !errors.As(err, &ee) {
			t.Errorf("%s %s %s: %v", c.role, c.method, c.url, err)
		}
	}
	if hits != 0 || tokens != 0 {
		t.Fatalf("%d requests sent, %d tokens requested for refused endpoints", hits, tokens)
	}

	// A nextLink on the same origin but off the allow-list stops the collection unsent.
	var base string
	p2 := standaloneGraph(t, func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		if !strings.HasSuffix(r.URL.Path, "/messages") {
			_, _ = io.WriteString(w, `{"id":"f1","displayName":"x","totalItemCount":1}`)
			return
		}
		_, _ = io.WriteString(w, `{"value":[],"@odata.nextLink":"`+base+`/users/`+testMailbox+`/contacts?$skiptoken=A"}`)
	})
	base = p2.BaseURL
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := p2.Collect(ctx, &provider.GroundTruth{ContainerIDs: map[string]string{"inbox": "f1"}}, recipe(), capture.NewMemory())
	var ee *provider.EndpointError
	if !errors.As(err, &ee) || ee.Role != provider.RoleCollect || !strings.Contains(ee.Path, "/contacts") {
		t.Fatalf("err = %v, want an allow-list refusal of the nextLink", err)
	}
	if hits != 2 {
		t.Errorf("%d requests; want the folder and the first page only", hits)
	}
}

// The token request is checked too: a token path other than the documented one is refused.
func TestEndpointAllowListToken(t *testing.T) {
	al := Endpoints()
	if err := al.CheckURL(provider.RoleAuth, provider.OriginAuth, http.MethodPost, DefaultAuthority+"/contoso.example/oauth2/v2.0/token", ""); err != nil {
		t.Errorf("documented token endpoint refused: %v", err)
	}
	for _, u := range []string{DefaultAuthority + "/t/oauth2/token", DefaultAuthority + "/t/oauth2/v2.0/devicecode"} {
		if err := al.CheckURL(provider.RoleAuth, provider.OriginAuth, http.MethodPost, u, ""); err == nil {
			t.Errorf("%s accepted", u)
		}
	}
}
