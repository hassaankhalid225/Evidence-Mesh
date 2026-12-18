package provider

import (
	"net/http"
	"strings"
	"testing"
)

func TestSafeResponseHeadersDropsSecrets(t *testing.T) {
	h := http.Header{}
	h.Set("Authorization", "Bearer secret")
	h.Set("Set-Cookie", "session=secret")
	h.Set("WWW-Authenticate", "Bearer realm=x")
	h.Set("X-Custom-Token", "secret")
	h.Set("Content-Type", "application/json")
	h.Set("Retry-After", "5")
	h.Set("Deprecation", "true")
	h.Set("X-RateLimit-Remaining", "10")
	h.Add("Warning", "a")
	h.Add("Warning", "b")
	got := SafeResponseHeaders(h)
	for _, k := range []string{"authorization", "set-cookie", "www-authenticate", "x-custom-token"} {
		if _, ok := got[k]; ok {
			t.Errorf("%s must not be recorded", k)
		}
	}
	want := map[string]string{"content-type": "application/json", "retry-after": "5", "deprecation": "true",
		"x-ratelimit-remaining": "10", "warning": "a, b"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if SafeResponseHeaders(http.Header{"Set-Cookie": {"x"}}) != nil {
		t.Error("no safe headers should give nil (omitted in JSON)")
	}
}

// CheckRecipe compares the declared parameters of PRD FR-REC-01 with the provider's collection
// methods; a recipe built in code may leave endpoint, ID type and settle time undeclared.
func TestCheckRecipe(t *testing.T) {
	ms := []MethodSpec{
		{Method: "list", Endpoint: "GET /items", IDType: "id", MaxPageSize: 50},
		{Method: "export", Endpoint: "GET /export", IDType: "id"},
	}
	settle := &SeedSettle{WindowMillis: 2000, FirstBackoffMillis: 100, MaxBackoffMillis: 500, Source: "doc"}
	ok := []Recipe{
		{Name: "a", Method: "list", PageSize: 50},
		{Name: "b", Method: "list", PageSize: 1, Endpoint: "GET /items", IDType: "id", SettleMillis: 2000},
		{Name: "c", Method: "export"},
	}
	for _, r := range ok {
		if err := CheckRecipe(r, ms, settle); err != nil {
			t.Errorf("%s: %v", r.Name, err)
		}
	}
	bad := map[string]Recipe{
		"not a collection method": {Name: "x", Method: "delta", PageSize: 5},
		"not the one method":      {Name: "x", Method: "list", PageSize: 5, Endpoint: "GET /export"},
		"idType":                  {Name: "x", Method: "list", PageSize: 5, IDType: "other"},
		"pageSize must be 1..50":  {Name: "x", Method: "list", PageSize: 51},
		"does not page":           {Name: "x", Method: "export", PageSize: 5},
		"query":                   {Name: "x", Method: "list", PageSize: 5, Query: "q"},
		"date range":              {Name: "x", Method: "list", PageSize: 5, DateRange: &DateRange{From: "2026-01-01T00:00:00Z"}},
		"seed settle window":      {Name: "x", Method: "list", PageSize: 5, SettleMillis: 1000},
		"negative":                {Name: "x", Method: "list", PageSize: 5, SettleMillis: -1},
	}
	for want, r := range bad {
		if err := CheckRecipe(r, ms, settle); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err %v", want, err)
		}
	}
	if err := CheckRecipe(Recipe{Name: "x", Method: "list", PageSize: 5, SettleMillis: 2000}, ms, nil); err == nil {
		t.Error("a settle time for a provider without a settle window was accepted")
	}
	if PageTokenHash("") != "" || len(PageTokenHash("cursor")) != 64 || PageTokenHash("cursor") == PageTokenHash("cursor2") {
		t.Error("PageTokenHash")
	}
}
