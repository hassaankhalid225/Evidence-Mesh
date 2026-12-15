package provider

import (
	"net/http"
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
