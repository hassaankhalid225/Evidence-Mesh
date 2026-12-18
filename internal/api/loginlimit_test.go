package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/auditlog"
)

func pendingCount(s *Server) int {
	s.auth.mu.Lock()
	defer s.auth.mu.Unlock()
	n := len(s.auth.pending)
	if s.auth.saml != nil {
		n += len(s.auth.saml.pending)
	}
	return n
}

// One address cannot start more than LoginBurst sign-ins at once, OIDC and SAML together; a
// refused start creates no state, answers 429 with Retry-After and is audited as rate-limited.
func TestLoginStartLimits(t *testing.T) {
	s, logs, clk := samlServer(t, func(o *Options) { o.OIDC = testOIDC(nil) })
	const a, b = "203.0.113.7:4000", "203.0.113.8:4000"
	for i := 0; i < LoginBurst; i++ {
		if rec := getFrom(t, s, PathSAMLLogin, a); rec.Code != http.StatusFound {
			t.Fatalf("start %d: %d", i, rec.Code)
		}
	}
	before := pendingCount(s)
	for _, path := range []string{PathSAMLLogin, PathLogin} {
		rec := getFrom(t, s, path, a)
		problem(t, rec, http.StatusTooManyRequests, ProblemRateLimited)
		if rec.Header().Get("Retry-After") != "3" {
			t.Errorf("%s: Retry-After %q", path, rec.Header().Get("Retry-After"))
		}
	}
	if pendingCount(s) != before {
		t.Fatal("a refused start left state")
	}
	es := entriesOf(t, s.audit)
	if last := es[len(es)-1]; last.Outcome != auditlog.OutcomeRateLimited || last.Action != "auth.login" || last.ClientIP != "203.0.113.7" {
		t.Fatalf("audit: %+v", last)
	}
	if !strings.Contains(logs.String(), "sign-in start refused") {
		t.Fatal("not logged")
	}
	// Another address is not affected; the bucket refills one start per LoginRefill.
	if rec := getFrom(t, s, PathSAMLLogin, b); rec.Code != http.StatusFound {
		t.Fatalf("other client: %d", rec.Code)
	}
	clk.Add(LoginRefill)
	if rec := getFrom(t, s, PathSAMLLogin, a); rec.Code != http.StatusFound {
		t.Fatalf("after refill: %d", rec.Code)
	}
	problem(t, getFrom(t, s, PathSAMLLogin, a), http.StatusTooManyRequests, ProblemRateLimited)
}

// One address cannot hold more than MaxPendingPerClient sign-ins in progress, so it cannot fill
// the server-wide pool (MaxPendingLogins) however slowly it goes.
func TestPendingPerClient(t *testing.T) {
	s, _, clk := samlServer(t, nil)
	const a = "[2001:db8:1:2::5]:4000"
	for i := 0; i < MaxPendingPerClient; i++ {
		clk.Add(LoginRefill)
		// Any address of the same /64 counts as the same client.
		from := fmt.Sprintf("[2001:db8:1:2::%x]:4000", i+10)
		if rec := getFrom(t, s, PathSAMLLogin, from); rec.Code != http.StatusFound {
			t.Fatalf("start %d: %d", i, rec.Code)
		}
	}
	clk.Add(LoginRefill)
	rec := getFrom(t, s, PathSAMLLogin, a)
	p := problem(t, rec, http.StatusTooManyRequests, ProblemRateLimited)
	if !strings.Contains(p.Detail, "in progress") || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("%+v %q", p, rec.Header().Get("Retry-After"))
	}
	// Another /64 is not affected.
	if rec := getFrom(t, s, PathSAMLLogin, "[2001:db8:1:3::5]:4000"); rec.Code != http.StatusFound {
		t.Fatalf("other /64: %d", rec.Code)
	}
	// Once the sign-ins expire, the client may start again.
	clk.Add(PendingLoginTTL)
	if rec := getFrom(t, s, PathSAMLLogin, a); rec.Code != http.StatusFound {
		t.Fatalf("after expiry: %d", rec.Code)
	}
}

func TestLoginClient(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("fd00::/8")}
	for name, c := range map[string]struct {
		trusted []netip.Prefix
		remote  string
		xff     []string
		want    string
	}{
		"peer":                          {nil, "192.0.2.1:1", nil, "192.0.2.1"},
		"peer, XFF ignored untrusted":   {nil, "192.0.2.1:1", []string{"198.51.100.9"}, "192.0.2.1"},
		"IPv4-mapped IPv6":              {nil, "[::ffff:192.0.2.1]:1", nil, "192.0.2.1"},
		"IPv6 by /64":                   {nil, "[2001:db8::1234]:1", nil, "2001:db8::/64"},
		"trusted proxy":                 {trusted, "10.0.0.1:1", []string{"198.51.100.9"}, "198.51.100.9"},
		"trusted chain, spoofed left":   {trusted, "10.0.0.1:1", []string{"1.2.3.4, 198.51.100.9, 10.0.0.2"}, "198.51.100.9"},
		"two headers":                   {trusted, "10.0.0.1:1", []string{"1.2.3.4", "198.51.100.9"}, "198.51.100.9"},
		"trusted proxy, no XFF":         {trusted, "10.0.0.1:1", nil, "10.0.0.1"},
		"trusted proxy, malformed XFF":  {trusted, "10.0.0.1:1", []string{"198.51.100.9, nonsense"}, "10.0.0.1"},
		"trusted proxy, IPv6 client":    {trusted, "[fd00::1]:1", []string{"2001:db8:5:6::7"}, "2001:db8:5:6::/64"},
		"untrusted peer behind trusted": {trusted, "192.0.2.1:1", []string{"198.51.100.9"}, "192.0.2.1"},
		"unparsable peer":               {nil, "pipe", nil, "unknown"},
	} {
		s := &Server{opts: Options{TrustedProxies: c.trusted}}
		r := httptest.NewRequest(http.MethodGet, PathLogin, nil)
		r.RemoteAddr = c.remote
		for _, v := range c.xff {
			r.Header.Add("X-Forwarded-For", v)
		}
		if got := s.loginClient(r); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// The bucket table is bounded: idle buckets are dropped to make room; when every bucket is busy,
// a new client gets 503 busy (not an unbounded table).
func TestLoginBucketTableBound(t *testing.T) {
	s, _, clk := samlServer(t, nil)
	now := clk.Now()
	fill := func() {
		s.auth.mu.Lock()
		defer s.auth.mu.Unlock()
		for i := 0; len(s.auth.buckets) < maxLoginClients; i++ {
			s.auth.buckets[fmt.Sprintf("x%d", i)] = &loginBucket{tokens: 0, at: now}
		}
	}
	fill()
	problem(t, getFrom(t, s, PathSAMLLogin, "192.0.2.50:1"), http.StatusServiceUnavailable, ProblemBusy)
	clk.Add(time.Duration(LoginBurst) * LoginRefill) // every bucket is idle (full) again
	if rec := getFrom(t, s, PathSAMLLogin, "192.0.2.50:1"); rec.Code != http.StatusFound {
		t.Fatalf("after idle: %d", rec.Code)
	}
	s.auth.mu.Lock()
	n := len(s.auth.buckets)
	s.auth.mu.Unlock()
	if n != 1 {
		t.Fatalf("%d buckets", n)
	}
}
