package allowlists

import (
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// Recorded request URIs (RequestRecord.Endpoint) map back to the allow-list template they were
// checked against, with the origin's base path removed.
func TestTemplate(t *testing.T) {
	cases := []struct {
		provider, method, endpoint, want string
		ok                               bool
	}{
		{"sim", "GET", "/api/containers/c_01/items?limit=5&cursor=abc", "/api/containers/{containerId}/items", true},
		{"sim", "GET", "/api/blobs/0123", "/api/blobs/{sha256}", true},
		{"sim", "POST", "/api/containers/c_01/items", "", false}, // a seed endpoint, not a collect one
		{"m365", "GET", "/v1.0/users/u-1/mailFolders/f-1/messages?$top=10&$skiptoken=X", "/users/{mailbox}/mailFolders/{folderId}/messages", true},
		{"m365", "GET", "/users/u-1/mailFolders/f-1/messages", "/users/{mailbox}/mailFolders/{folderId}/messages", true},
		{"slack", "GET", "/api/conversations.history?channel=C1&cursor=dXNlcg%3D%3D", "/conversations.history", true},
		{"gmail", "GET", "/gmail/v1/users/me/messages?pageToken=1", "/gmail/v1/users/{userId}/messages", true},
		{"sim", "GET", "/api/unknown", "", false},
		{"sim", "GET", "/api/containers/../items", "", false},
	}
	for _, c := range cases {
		al, ok := ByProvider(c.provider)
		if !ok {
			t.Fatalf("no allow-list for %s", c.provider)
		}
		e, ok := al.Template(provider.RoleCollect, c.method, c.endpoint)
		if ok != c.ok || e.Path != c.want {
			t.Errorf("%s %s %s: got %q ok=%v, want %q ok=%v", c.provider, c.method, c.endpoint, e.Path, ok, c.want, c.ok)
		}
	}
	if _, ok := ByProvider("unknown"); ok {
		t.Error("unknown provider has an allow-list")
	}
	// Every collect entry of every provider is found again from a concrete path built from it.
	for _, name := range []string{"sim", "m365", "slack", "gmail"} {
		al, _ := ByProvider(name)
		for _, e := range al.Endpoints {
			if e.Role != provider.RoleCollect || e.Origin != provider.OriginAPI {
				continue
			}
			got, ok := al.Template(provider.RoleCollect, e.Method, concrete(e.Path)+"?x=1")
			if !ok || got.Path != e.Path {
				t.Errorf("%s %s %s: got %q ok=%v", name, e.Method, e.Path, got.Path, ok)
			}
		}
	}
}

// concrete fills every placeholder of a template with a value.
func concrete(tpl string) string {
	out := []byte{}
	in := false
	for i := 0; i < len(tpl); i++ {
		switch c := tpl[i]; {
		case c == '{':
			in = true
			out = append(out, 'v', '1')
		case c == '}':
			in = false
		case !in:
			out = append(out, c)
		}
	}
	return string(out)
}
