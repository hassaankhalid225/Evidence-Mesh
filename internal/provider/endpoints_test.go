package provider_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

func testList() provider.AllowList {
	return provider.AllowList{
		Provider: "test",
		Origins:  map[string]string{provider.OriginAPI: "https://api.example.test/v1", provider.OriginFiles: "https://files.example.test"},
		Endpoints: []provider.Endpoint{
			{Role: provider.RoleCollect, Origin: provider.OriginAPI, Method: "GET", Path: "/users/{u}/items", Doc: "d"},
			{Role: provider.RoleCollect, Origin: provider.OriginAPI, Method: "GET", Path: "/users/{u}/items/{id}/$value", Doc: "d"},
			{Role: provider.RoleSeed, Origin: provider.OriginAPI, Method: "POST", Path: "/users/{u}/items", Doc: "d"},
			{Role: provider.RoleCollect, Origin: provider.OriginFiles, Method: "GET", Path: "/{any...}", Doc: "d"},
		},
	}
}

func TestAllowListCheck(t *testing.T) {
	a := testList()
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
	ok := []struct {
		role         provider.Role
		origin, m, p string
	}{
		{provider.RoleCollect, provider.OriginAPI, "GET", "/users/a%40b.test/items"},
		{provider.RoleCollect, provider.OriginAPI, "get", "/users/x/items"},
		{provider.RoleCollect, provider.OriginAPI, "GET", "/users/x/items/AAMk%2Fz%3D%3D/$value"},
		{provider.RoleSeed, provider.OriginAPI, "POST", "/users/x/items"},
		{provider.RoleCollect, provider.OriginFiles, "GET", "/files-pri/T1-F1/download/a.txt"},
	}
	for _, c := range ok {
		if err := a.Check(c.role, c.origin, c.m, c.p); err != nil {
			t.Errorf("%s %s %s refused: %v", c.role, c.m, c.p, err)
		}
	}
	bad := []struct {
		name         string
		role         provider.Role
		origin, m, p string
	}{
		{"collector may not call a seeding endpoint", provider.RoleCollect, provider.OriginAPI, "POST", "/users/x/items"},
		{"seeder entry is not a collect entry", provider.RoleSeed, provider.OriginAPI, "GET", "/users/x/items"},
		{"unlisted path", provider.RoleCollect, provider.OriginAPI, "GET", "/users/x/contacts"},
		{"extra segment", provider.RoleCollect, provider.OriginAPI, "GET", "/users/x/items/y"},
		{"missing segment", provider.RoleCollect, provider.OriginAPI, "GET", "/users/x"},
		{"empty placeholder segment", provider.RoleCollect, provider.OriginAPI, "GET", "/users//items"},
		{"trailing slash", provider.RoleCollect, provider.OriginAPI, "GET", "/users/x/items/"},
		{"dot segment", provider.RoleCollect, provider.OriginAPI, "GET", "/users/x/items/../items"},
		{"encoded dot segment", provider.RoleCollect, provider.OriginAPI, "GET", "/users/%2E%2E/items"},
		{"relative path", provider.RoleCollect, provider.OriginAPI, "GET", "users/x/items"},
		{"literal differs in case", provider.RoleCollect, provider.OriginAPI, "GET", "/Users/x/items"},
		{"file host entry is for collect GET only", provider.RoleSeed, provider.OriginFiles, "GET", "/files-pri/a"},
		{"api entry is not a file host entry", provider.RoleSeed, provider.OriginFiles, "POST", "/users/x/items"},
		{"rest needs a segment", provider.RoleCollect, provider.OriginFiles, "GET", "/"},
		{"unknown role", provider.RoleAuth, provider.OriginAPI, "GET", "/users/x/items"},
	}
	for _, c := range bad {
		err := a.Check(c.role, c.origin, c.m, c.p)
		var ee *provider.EndpointError
		if !errors.As(err, &ee) {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if !strings.Contains(err.Error(), "not on the allow-list for "+string(c.role)) {
			t.Errorf("%s: message %q", c.name, err)
		}
	}
}

func TestAllowListCheckURL(t *testing.T) {
	a := testList()
	for _, u := range []string{"https://api.example.test/v1/users/x/items?$top=5", "/v1/users/x/items", "http://127.0.0.1:9/v1/users/x/items"} {
		if err := a.CheckURL(provider.RoleCollect, provider.OriginAPI, "GET", u, "/v1/"); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	for _, u := range []string{"https://api.example.test/v2/users/x/items", "https://api.example.test/v1users/x/items", "https://api.example.test/users/x/items", "%zz"} {
		if err := a.CheckURL(provider.RoleCollect, provider.OriginAPI, "GET", u, "/v1"); err == nil {
			t.Errorf("%s accepted", u)
		}
	}
}

func TestAllowListMatchesTemplates(t *testing.T) {
	a := testList()
	for _, tpl := range []string{"/users/{}/items", "/users/me/items", "/users/{}/items/{}/$value"} {
		if !a.Matches(provider.OriginAPI, tpl) {
			t.Errorf("%s not matched", tpl)
		}
	}
	for _, tpl := range []string{"/users/{}/{}", "/users/{}/items/{}", "/users/{}/items/{}/{}", "/users/{}/contacts"} {
		if a.Matches(provider.OriginAPI, tpl) {
			t.Errorf("%s matched", tpl)
		}
	}
	if !a.Matches(provider.OriginFiles, "/{}/x") || a.Matches(provider.OriginFiles, "/") {
		t.Error("rest placeholder")
	}
}

func TestAllowListValidate(t *testing.T) {
	mut := func(f func(*provider.Endpoint)) provider.AllowList {
		a := testList()
		f(&a.Endpoints[0])
		return a
	}
	cases := map[string]provider.AllowList{
		"role":          mut(func(e *provider.Endpoint) { e.Role = "admin" }),
		"origin":        mut(func(e *provider.Endpoint) { e.Origin = "auth" }),
		"method":        mut(func(e *provider.Endpoint) { e.Method = "get" }),
		"doc":           mut(func(e *provider.Endpoint) { e.Doc = "" }),
		"relative":      mut(func(e *provider.Endpoint) { e.Path = "users/{u}" }),
		"query":         mut(func(e *provider.Endpoint) { e.Path = "/users?x=1" }),
		"partial":       mut(func(e *provider.Endpoint) { e.Path = "/users/x{u}" }),
		"empty name":    mut(func(e *provider.Endpoint) { e.Path = "/users/{}" }),
		"rest not last": mut(func(e *provider.Endpoint) { e.Path = "/{a...}/items" }),
		"empty segment": mut(func(e *provider.Endpoint) { e.Path = "/users//items" }),
		"duplicate":     mut(func(e *provider.Endpoint) { e.Path = "/users/{u}/items/{id}/$value" }),
	}
	for name, a := range cases {
		if err := a.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
