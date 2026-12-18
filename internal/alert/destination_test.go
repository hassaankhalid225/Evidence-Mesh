package alert

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Tests of the outbound destination policy (destination.go, ADR-0023 §5a, THREAT_MODEL R26).

func TestCheckAddr(t *testing.T) {
	refused := map[string]string{
		"169.254.169.254":  "link-local", // cloud instance metadata
		"169.254.0.1":      "link-local",
		"10.0.0.1":         "private",
		"10.255.255.255":   "private",
		"172.16.0.1":       "private",
		"172.31.255.254":   "private",
		"192.168.1.1":      "private",
		"100.64.0.1":       "CGNAT",
		"100.127.255.254":  "CGNAT",
		"127.0.0.1":        "loopback",
		"127.1.2.3":        "loopback",
		"::1":              "loopback",
		"::ffff:10.0.0.1":  "private", // IPv4-mapped: the IPv4 address is checked
		"::ffff:127.0.0.1": "loopback",
		"fd00::1":          "unique-local",
		"fc00::1":          "unique-local",
		"fe80::1":          "link-local",
		"0.0.0.0":          "unspecified",
		"0.1.2.3":          "this-network",
		"::":               "unspecified",
		"255.255.255.255":  "not global unicast",
		"224.0.0.1":        "multicast",
		"ff02::1":          "multicast",
		"192.0.0.8":        "IETF protocol",
		"192.0.2.10":       "documentation",
		"198.18.0.1":       "benchmarking",
		"240.0.0.1":        "reserved",
		"64:ff9b::a00:1":   "translation", // NAT64 of 10.0.0.1
		"2002:a00:1::1":    "6to4",        // 6to4 of 10.0.0.1
		"2001:db8::1":      "documentation",
		"2001::1":          "IETF protocol", // Teredo
	}
	for s, kind := range refused {
		err := CheckAddr(netip.MustParseAddr(s), false)
		var de *DestinationError
		if !errors.As(err, &de) || !errors.Is(err, ErrDestinationRefused) || !strings.Contains(de.Kind, kind) {
			t.Errorf("%s: %v, want a refusal naming %q", s, err, kind)
		}
		if strings.Contains(err.Error(), s) {
			t.Errorf("%s: the error repeats the address: %v", s, err)
		}
	}
	for _, s := range []string{"93.184.215.14", "1.1.1.1", "8.8.8.8", "2606:4700:4700::1111", "2a00:1450:4001::1"} {
		if err := CheckAddr(netip.MustParseAddr(s), false); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	// allowLoopback admits loopback and nothing else.
	for _, s := range []string{"127.0.0.1", "::1", "::ffff:127.0.0.1"} {
		if err := CheckAddr(netip.MustParseAddr(s), true); err != nil {
			t.Errorf("%s with loopback allowed: %v", s, err)
		}
	}
	for _, s := range []string{"10.0.0.1", "169.254.169.254", "fd00::1"} {
		if CheckAddr(netip.MustParseAddr(s), true) == nil {
			t.Errorf("%s admitted with loopback allowed", s)
		}
	}
}

// fakeDNS answers every name from a table, and counts lookups.
func fakeDNS(table map[string][]string) func(context.Context, string) ([]netip.Addr, error) {
	return func(_ context.Context, host string) ([]netip.Addr, error) {
		var out []netip.Addr
		for _, a := range table[host] {
			out = append(out, netip.MustParseAddr(a))
		}
		if len(out) == 0 {
			return nil, errors.New("no such host")
		}
		return out, nil
	}
}

// counter is a local receiver that counts the requests it gets.
func counter(t *testing.T, h http.HandlerFunc) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		if h != nil {
			h(w, r)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

func TestDestinationsRefuseAtDialTime(t *testing.T) {
	secret := bytes.Repeat([]byte("k"), MinSecretBytes)
	a := TestAlert(time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC))
	local, hits := counter(t, nil)
	port := mustPort(t, local.URL)

	send := func(d Destinations, endpoint string) error {
		t.Helper()
		wh, err := NewWebhook(endpoint, secret, d.Client(), nil)
		if err != nil {
			t.Fatalf("%s: %v", endpoint, err)
		}
		return wh.Send(context.Background(), a)
	}
	refusedClass := func(name string, err error) {
		t.Helper()
		class, _, retry, _ := Classify(err)
		if !errors.Is(err, ErrDestinationRefused) || class != ClassDestinationRefused || retry {
			t.Fatalf("%s: %v (class %s, retry %v), want destination-refused, not retried", name, err, class, retry)
		}
		for _, leak := range []string{"127.0.0.1", "10.0.0.7", "169.254.169.254", "internal.example", "metadata", port} {
			if strings.Contains(err.Error(), leak) {
				t.Errorf("%s: the error names %q: %v", name, leak, err)
			}
		}
	}

	// Literal addresses: the metadata address, 10/8 and ::1 (no loopback allowed).
	for _, u := range []string{"https://169.254.169.254/latest/meta-data/", "https://10.0.0.7/hook", "http://[::1]:" + port + "/hook",
		"http://127.0.0.1:" + port + "/hook"} {
		refusedClass(u, send(Destinations{}, u))
	}
	// A name that resolves to a private address (and to the metadata address): refused when the
	// delivery resolves it, whatever it resolved to when the route was saved.
	dns := fakeDNS(map[string][]string{
		"internal.example": {"10.0.0.7"},
		"metadata.example": {"169.254.169.254"},
		"rebind.example":   {"127.0.0.1"},           // a public-looking name that points at this host
		"mixed.example":    {"10.0.0.7", "fd00::7"}, // every address is checked
	})
	for _, h := range []string{"internal.example", "metadata.example", "mixed.example"} {
		refusedClass(h, send(Destinations{Lookup: dns}, "https://"+h+"/hook"))
	}
	// Loopback is allowed only for a URL that is written as loopback: a name resolving to
	// loopback is still refused, even with AllowLoopback.
	refusedClass("rebind.example", send(Destinations{AllowLoopback: true, Lookup: dns}, "https://rebind.example:"+port+"/hook"))
	if hits.Load() != 0 {
		t.Fatalf("a refused destination was reached %d times", hits.Load())
	}
	if err := send(Destinations{AllowLoopback: true}, local.URL+"/hook"); err != nil {
		t.Fatalf("a loopback receiver written as loopback, loopback allowed: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("%d deliveries, want 1", hits.Load())
	}
	// The default client of a sink built without one is the same policy (public only).
	wh, _ := NewWebhook(local.URL+"/hook", secret, nil, nil)
	refusedClass("default client", wh.Send(context.Background(), a))
	ch, _ := NewChat(ChatSlack, local.URL+"/services/T/B/X", nil)
	refusedClass("default chat client", ch.Send(context.Background(), a))
	if hits.Load() != 1 {
		t.Fatalf("the default client reached a loopback receiver")
	}
}

// TestDestinationsRedirectToBlocked: a receiver that redirects to a private address does not get
// the alert delivered there: redirects are never followed, the 3xx is the answer.
func TestDestinationsRedirectToBlocked(t *testing.T) {
	inner, innerHits := counter(t, nil)
	outer, _ := counter(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://internal.example:"+mustPort(t, inner.URL)+"/steal", http.StatusTemporaryRedirect)
	})
	dns := fakeDNS(map[string][]string{"internal.example": {"127.0.0.1"}})
	wh, err := NewWebhook(outer.URL+"/hook", bytes.Repeat([]byte("k"), MinSecretBytes), Destinations{AllowLoopback: true, Lookup: dns}.Client(), nil)
	if err != nil {
		t.Fatal(err)
	}
	err = wh.Send(context.Background(), TestAlert(time.Now()))
	class, status, retry, _ := Classify(err)
	if class != ClassHTTPOther || status != http.StatusTemporaryRedirect || retry {
		t.Fatalf("%v: class %s status %d retry %v", err, class, status, retry)
	}
	if innerHits.Load() != 0 {
		t.Fatal("the redirect was followed")
	}
	// And had it been followed, the dial to the redirect's host would be refused.
	req, _ := http.NewRequest(http.MethodGet, "http://internal.example:"+mustPort(t, inner.URL)+"/steal", nil)
	resp, err := (Destinations{AllowLoopback: true, Lookup: dns}).Client().Do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if !errors.Is(err, ErrDestinationRefused) {
		t.Fatalf("direct request to the redirect target: %v", err)
	}
	if innerHits.Load() != 0 {
		t.Fatal("the redirect target was reached")
	}
}

func mustPort(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Port()
}
