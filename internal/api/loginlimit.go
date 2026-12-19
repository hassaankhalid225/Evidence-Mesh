package api

import (
	"fmt"
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// Sign-in start limits (ADR-0010 "Note (2026-12-18)", ADR-0025 §4), one mechanism for both
// GET /auth/login (OIDC) and GET /auth/saml/login (SAML). Each start costs server state (a pending
// sign-in, at most MaxPendingLogins per method) and, for SAML, an RSA signature, and needs no
// credential. Without a per-client limit, 1000 cookieless requests from one address would fill
// the pool for PendingLoginTTL and every real sign-in would get 503.
//
//   - A token bucket per client: LoginBurst starts at once, then one more per LoginRefill.
//   - At most MaxPendingPerClient sign-ins in progress per client, OIDC and SAML together.
//
// Over either limit the start answers 429 rate-limited with Retry-After, before any work is done.
// The global MaxPendingLogins cap stays as the last line.
const (
	LoginBurst          = 20
	LoginRefill         = 3 * time.Second // 20 a minute once the burst is spent
	MaxPendingPerClient = 50
	// maxLoginClients bounds the bucket table. When it is full, idle buckets (refilled to the
	// burst) are dropped; if it is still full, starts from new clients answer 503 busy.
	maxLoginClients = 10000
)

// ProblemRateLimited is 429: too many sign-in starts, or sign-ins in progress, from one client.
const ProblemRateLimited = problemBase + "rate-limited"

type loginBucket struct {
	tokens float64
	at     time.Time
}

// loginClient names the client a sign-in start is counted against: the IP address of the TCP
// peer (the address the audit log records), or, when the peer is one of Options.TrustedProxies,
// the right-most X-Forwarded-For address that is not itself a trusted proxy. IPv6 clients are
// counted by their /64, which one subscriber usually holds whole. An address that does not parse
// counts as the peer's.
func (s *Server) loginClient(r *http.Request) string {
	peer, ok := parseHostAddr(r.RemoteAddr)
	if !ok {
		return "unknown"
	}
	client := peer
	if s.trustedProxy(peer) {
		hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
		for i := len(hops) - 1; i >= 0; i-- {
			a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
			if err != nil {
				break // a malformed entry: do not look further left, where a client writes
			}
			a = a.Unmap()
			client = a
			if !s.trustedProxy(a) {
				break
			}
		}
	}
	if client.Is6() {
		p, _ := client.Prefix(64)
		return p.String()
	}
	return client.String()
}

func parseHostAddr(remote string) (netip.Addr, bool) {
	if ap, err := netip.ParseAddrPort(remote); err == nil {
		return ap.Addr().Unmap(), true
	}
	a, err := netip.ParseAddr(remote)
	if err != nil {
		return netip.Addr{}, false
	}
	return a.Unmap(), true
}

func (s *Server) trustedProxy(a netip.Addr) bool {
	for _, p := range s.opts.TrustedProxies {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// admitLogin applies the sign-in start limits to r's client and returns the client's name, to be
// stored with the pending sign-in. On refusal it sets Retry-After and returns the problem.
func (s *Server) admitLogin(w http.ResponseWriter, r *http.Request, now time.Time) (string, *Problem) {
	client := s.loginClient(r)
	a := s.auth
	a.mu.Lock()
	defer a.mu.Unlock()
	refuse := func(why string, wait time.Duration) *Problem {
		secs := int(math.Ceil(wait.Seconds()))
		if secs < 1 {
			secs = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		s.log.Warn("sign-in start refused", "reason", why, "client", client)
		return newProblem(http.StatusTooManyRequests, ProblemRateLimited, fmt.Sprintf("too many sign-ins from your address (%s); try again in %d s", why, secs))
	}
	// Sign-ins in progress from this client, both methods.
	n := 0
	oldest := now
	count := func(c string, created time.Time) {
		if c == client && now.Sub(created) < PendingLoginTTL {
			n++
			if created.Before(oldest) {
				oldest = created
			}
		}
	}
	for _, p := range a.pending {
		count(p.client, p.created)
	}
	if a.saml != nil {
		for _, p := range a.saml.pending {
			count(p.client, p.created)
		}
	}
	if n >= MaxPendingPerClient {
		return "", refuse("sign-ins in progress", oldest.Add(PendingLoginTTL).Sub(now))
	}
	// The token bucket.
	b := a.buckets[client]
	if b == nil {
		if len(a.buckets) >= maxLoginClients {
			for k, ob := range a.buckets {
				if ob.tokens+now.Sub(ob.at).Seconds()/LoginRefill.Seconds() >= LoginBurst {
					delete(a.buckets, k)
				}
			}
		}
		if len(a.buckets) >= maxLoginClients {
			s.log.Warn("sign-in start refused: too many clients starting sign-ins", "limit", maxLoginClients)
			return "", newProblem(http.StatusServiceUnavailable, ProblemBusy, "too many sign-ins in progress; try again in a few minutes")
		}
		b = &loginBucket{tokens: LoginBurst, at: now}
		a.buckets[client] = b
	}
	if now.After(b.at) {
		b.tokens = math.Min(LoginBurst, b.tokens+now.Sub(b.at).Seconds()/LoginRefill.Seconds())
		b.at = now
	}
	if b.tokens < 1 {
		return "", refuse("sign-in starts", time.Duration((1-b.tokens)*float64(LoginRefill)))
	}
	b.tokens--
	return client, nil
}
