package alert

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"
	"time"
)

// Outbound destinations of webhook and chat alerts (ADR-0023 §5a, THREAT_MODEL R26).
//
// A webhook route can be written through the API by anyone with alerts:admin, and the test-send
// endpoint makes the server POST to it at once, so a route must not be a way to reach the
// server's own network (server-side request forgery). Every webhook and chat delivery made with a
// client from Destinations.Client is checked at dial time, on the IP address actually connected
// to: the name is resolved, every address is checked, and the connection is made to the checked
// address (and checked again in the dialer's Control hook). A name that resolves to a public
// address when the route is saved and to a private one when the alert is sent (DNS rebinding) is
// refused at the second resolution, because no connection is made to an address that was not
// checked. Redirects are never followed (noRedirectClient), so a public endpoint cannot redirect a
// signed alert to a private one: the 3xx answer is the delivery's result.
//
// Allowed: globally reachable unicast addresses only. Refused: every block of the IANA IPv4 and
// IPv6 Special-Purpose Address Registries that is not globally reachable, and some that are but
// can hide another address or are never a webhook receiver (see blockedPrefixes):
//   - IPv4: https://www.iana.org/assignments/iana-ipv4-special-registry/ (accessed 2026-12-18,
//     registry last updated 2026-12-08);
//   - IPv6: https://www.iana.org/assignments/iana-ipv6-special-registry/ (accessed 2026-12-18,
//     registry last updated 2025-10-09).
//
// Deliveries made through such a client do not use HTTP_PROXY/HTTPS_PROXY: a proxy would resolve
// the name itself, and the check would see only the proxy's address.

// ErrDestinationRefused is matched (errors.Is) by every DestinationError.
var ErrDestinationRefused = errors.New("alert: destination refused")

// DestinationError is returned when a webhook or chat destination resolves to an address that
// alerts may not reach. It names the kind of address only: never the URL, the host or the
// address, so an alerts:admin caller cannot use the test-send to map the server's network.
type DestinationError struct{ Kind string }

func (e *DestinationError) Error() string {
	return "alert: destination refused: the destination is a " + e.Kind + " address"
}

// Is makes errors.Is(err, ErrDestinationRefused) true.
func (e *DestinationError) Is(target error) bool { return target == ErrDestinationRefused }

// blockedPrefixes are refused in addition to what netip's predicates catch (loopback, private,
// link-local, multicast, unspecified, the limited broadcast). Each line names its registry entry.
var blockedPrefixes = func() []struct {
	p    netip.Prefix
	kind string
} {
	list := []struct{ cidr, kind string }{
		{"0.0.0.0/8", "this-network"},                     // RFC 791
		{"100.64.0.0/10", "shared address space (CGNAT)"}, // RFC 6598
		{"192.0.0.0/24", "IETF protocol assignments"},     // RFC 6890
		{"192.0.2.0/24", "documentation"},                 // RFC 5737
		{"192.88.99.0/24", "6to4 relay anycast"},          // RFC 7526 (deprecated)
		{"198.18.0.0/15", "benchmarking"},                 // RFC 2544
		{"198.51.100.0/24", "documentation"},              // RFC 5737
		{"203.0.113.0/24", "documentation"},               // RFC 5737
		{"240.0.0.0/4", "reserved"},                       // RFC 1112
		{"64:ff9b::/96", "IPv4/IPv6 translation"},         // RFC 6052: embeds an IPv4 address
		{"64:ff9b:1::/48", "IPv4/IPv6 translation"},       // RFC 8215
		{"100::/64", "discard-only"},                      // RFC 6666
		{"2001::/23", "IETF protocol assignments"},        // RFC 2928 (Teredo, benchmarking, …)
		{"2001:db8::/32", "documentation"},                // RFC 3849
		{"2002::/16", "6to4"},                             // RFC 3056: embeds an IPv4 address
		{"3fff::/20", "documentation"},                    // RFC 9637
		{"5f00::/16", "SRv6 SIDs"},                        // RFC 9602
	}
	out := make([]struct {
		p    netip.Prefix
		kind string
	}, len(list))
	for i, e := range list {
		out[i].p, out[i].kind = netip.MustParsePrefix(e.cidr), e.kind
	}
	return out
}()

// addrKind returns "" for an address alerts may reach, else the kind of address it is.
func addrKind(ip netip.Addr) string {
	ip = ip.Unmap() // ::ffff:10.0.0.1 is 10.0.0.1
	switch {
	case !ip.IsValid():
		return "invalid"
	case ip.IsUnspecified():
		return "unspecified"
	case ip.IsLoopback():
		return "loopback"
	case ip.IsLinkLocalUnicast():
		return "link-local (169.254.0.0/16, fe80::/10)" // cloud instance metadata (169.254.169.254) included
	case ip.IsLinkLocalMulticast(), ip.IsInterfaceLocalMulticast(), ip.IsMulticast():
		return "multicast"
	case ip.IsPrivate():
		if ip.Is6() {
			return "unique-local (fc00::/7)"
		}
		return "private (RFC 1918)"
	case !ip.IsGlobalUnicast():
		return "not global unicast"
	}
	for _, b := range blockedPrefixes {
		if b.p.Contains(ip) {
			return b.kind
		}
	}
	return ""
}

// CheckAddr reports whether an alert may be sent to ip. allowLoopback admits loopback addresses
// too (and nothing else that is not public).
func CheckAddr(ip netip.Addr, allowLoopback bool) error {
	kind := addrKind(ip)
	if kind == "" || (allowLoopback && kind == "loopback") {
		return nil
	}
	return &DestinationError{Kind: kind}
}

// Destinations is the outbound policy of webhook and chat deliveries.
type Destinations struct {
	// AllowLoopback lets a URL whose host is written as a loopback address (127.0.0.0/8, ::1) or
	// "localhost" reach loopback, and only loopback: local receivers and tests (emctl, and emserver
	// with --alert-allow-loopback-webhooks). A host name that merely resolves to loopback is still
	// refused, so DNS cannot turn a public-looking route into a loopback one.
	AllowLoopback bool
	// Lookup resolves a host name to addresses; nil uses net.DefaultResolver. For tests.
	Lookup func(ctx context.Context, host string) ([]netip.Addr, error)
	// Timeout of a whole delivery request; 0 means 10 seconds.
	Timeout time.Duration
}

// Client returns an HTTP client that connects only to addresses the policy allows, uses no proxy
// and follows no redirect.
func (d Destinations) Client() *http.Client {
	timeout := d.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	tr := &http.Transport{
		Proxy:                 nil, // see the package comment above: a proxy would resolve the name itself
		DialContext:           d.dialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          10,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	return noRedirectClient(&http.Client{Transport: tr, Timeout: timeout})
}

// literalLoopback reports whether a URL host is written as a loopback address or "localhost".
func literalLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return err == nil && ip.Unmap().IsLoopback()
}

// dialContext resolves the host, checks every address, and connects to the first allowed one;
// the dialer's Control hook checks the address once more just before the connection is made.
func (d Destinations) dialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	loopbackOK := d.AllowLoopback && literalLoopback(host)
	var addrs []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{ip}
	} else {
		lookup := d.Lookup
		if lookup == nil {
			lookup = func(ctx context.Context, h string) ([]netip.Addr, error) {
				return net.DefaultResolver.LookupNetIP(ctx, "ip", h)
			}
		}
		if addrs, err = lookup(ctx, host); err != nil {
			return nil, err
		}
	}
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, addr string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(addr)
			if err != nil {
				return &DestinationError{Kind: "unparsable"}
			}
			return CheckAddr(ap.Addr(), loopbackOK)
		},
	}
	var refused error
	for _, ip := range addrs {
		if err := CheckAddr(ip, loopbackOK); err != nil {
			refused = err
			continue
		}
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
		refused = err
	}
	if refused == nil {
		refused = errors.New("alert: the destination's name has no address")
	}
	return nil, refused
}
