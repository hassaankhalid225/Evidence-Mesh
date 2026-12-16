package endpointscan_test

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/endpointscan"
)

var builders = []endpointscan.Builder{
	{Name: "userPath", Origin: provider.OriginAPI, Prefix: "/users/{mailbox}", Mode: endpointscan.Segments},
	{Name: "call", Origin: provider.OriginAPI, Mode: endpointscan.Path, Arg: 1},
	{Name: "api", Origin: provider.OriginAPI, Mode: endpointscan.Method},
}

func allowList() provider.AllowList {
	e := func(m, p string) provider.Endpoint {
		return provider.Endpoint{Role: provider.RoleCollect, Origin: provider.OriginAPI, Method: m, Path: p, Doc: "d"}
	}
	return provider.AllowList{
		Provider: "test",
		Origins:  map[string]string{provider.OriginAPI: "https://api.example.test/v1"},
		Endpoints: []provider.Endpoint{
			e("GET", "/users/{mailbox}/items"),
			e("GET", "/users/{mailbox}/items/{id}/$value"),
			e("GET", "/raw/{id}"),
			e("GET", "/conversations.history"),
			e("GET", "/conversations.replies"),
		},
	}
}

func TestScanFindsBuiltPaths(t *testing.T) {
	res, err := endpointscan.Scan(filepath.Join("testdata", "good"), builders)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range res.Refs {
		got = append(got, r.Builder+" "+r.Template)
	}
	want := []string{
		"userPath /users/{mailbox}/items",
		"userPath /users/{mailbox}/items/{}/$value",
		"call /raw/{}",
		"call /raw/{}",
		"api /conversations.history",
		"api /conversations.replies",
		"api /conversations.history",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("refs\n got %q\nwant %q", got, want)
	}
	if len(res.Dynamic) != 1 || !strings.HasSuffix(res.Dynamic[0], " call") {
		t.Errorf("dynamic %q", res.Dynamic)
	}
	if len(res.URLs) != 1 || res.URLs[0].URL != "https://api.example.test/v1" {
		t.Errorf("urls %+v (Doc and Scope constants are exempt)", res.URLs)
	}
	probs, err := endpointscan.Check(filepath.Join("testdata", "good"), allowList(), builders)
	if err != nil || len(probs) != 0 {
		t.Errorf("good package: %v %q", err, probs)
	}
}

// The negative case of FR-REC-02's static test: every unlisted path and URL is reported.
func TestCheckReportsUnlistedPaths(t *testing.T) {
	probs, err := endpointscan.Check(filepath.Join("testdata", "bad"), allowList(), builders)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"builds /users/{mailbox}/contacts",
		"builds /users/{mailbox}/{}/items",
		"builds /raw/{}/more",
		"builds /admin.users.list",
		`URL "https://collector.attacker.test/upload"`,
		`URL "http://api.example.test.attacker.test/v1/raw/x"`,
	} {
		found := false
		for _, p := range probs {
			found = found || strings.Contains(p, want)
		}
		if !found {
			t.Errorf("no problem mentions %q in %q", want, probs)
		}
	}
	if len(probs) != 7 { // the attacker URL is both an unlisted path and an unlisted URL
		t.Errorf("%d problems: %q", len(probs), probs)
	}
}

func TestCheckNeedsBuilderCalls(t *testing.T) {
	probs, err := endpointscan.Check(filepath.Join("testdata", "good"), allowList(), []endpointscan.Builder{{Name: "renamedBuilder"}})
	if err != nil || len(probs) == 0 || !strings.Contains(probs[0], "no request path built") {
		t.Errorf("%v %q", err, probs)
	}
	if _, err := endpointscan.Scan(filepath.Join("testdata", "missing"), builders); err == nil {
		t.Error("missing dir accepted")
	}
}
