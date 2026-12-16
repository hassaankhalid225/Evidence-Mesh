package fixture

import (
	"fmt"
	"net"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Synthetic-content check (PRD FR-FIX-06, NFR-PRIV-01): fixture content must be provably
// synthetic, so that no real address, name, phone number or network identifier is seeded into a
// test tenant or written into a pack. The check is a fixed set of rules over the text of the
// file; it never guesses. FIXTURE_LANGUAGE.md §1.2 documents it.
//
// Sources (accessed 2026-12-16):
//   - RFC 2606 §2 reserves the TLDs .test, .example, .invalid and .localhost; §3 reserves
//     example.com, example.net and example.org. https://www.rfc-editor.org/rfc/rfc2606.html
//   - RFC 6761 §6.2–6.5 restates them as special-use domain names.
//     https://www.rfc-editor.org/rfc/rfc6761.html
//   - RFC 5737 §3: 192.0.2.0/24, 198.51.100.0/24 and 203.0.113.0/24 "are provided for use in
//     documentation". https://www.rfc-editor.org/rfc/rfc5737.html
//   - RFC 3849: 2001:DB8::/32 "reserved for use in examples in RFCs, books, documentation".
//     https://www.rfc-editor.org/rfc/rfc3849.html
//
// No fictional telephone range is accepted by default: the ranges commonly cited (North American
// 555-0100 to 555-0199, Ofcom's drama numbers) could not be checked against their primary sources
// (UNVERIFIED, FIXTURE_LANGUAGE.md §1.2), so every phone-number-like digit run is refused unless
// the operator allow-lists it explicitly (Policy.AllowedNumbers).

// Policy configures the synthetic-content check. The zero Policy accepts only reserved names
// (RFC 2606 / RFC 6761 domains, RFC 5737 / RFC 3849 addresses) and refuses every
// phone-number-like digit run. No real tenant domain is ever committed: an operator passes their
// own test tenant domains explicitly (emctl fixtures validate --tenant-domain).
type Policy struct {
	// TenantDomains are the EvidenceMesh-owned test tenant domains on which fixture addresses may
	// live. An e-mail domain must match one exactly; a URL or www host may also be under one. An address on one of them must use a
	// fabricated persona as its local part (Personas), because a mailbox there is a real account
	// in a real tenant.
	TenantDomains []string
	// AllowedNumbers are digit runs that may appear although they look like phone numbers or
	// identifiers, compared on their digits only ("+1 (000) 000-0000" and "10000000000" are one
	// entry).
	AllowedNumbers []string
}

// personas is the fabricated-persona list (PRD FR-FIX-06): single lower-case first names from the
// cryptography placeholder cast (Alice, Bob, Carol …) and role words. None is a full name, so none
// identifies a person. Persona fields (personaFields) and the local part of an address on a tenant
// domain must be one of them.
var personas = []string{
	"alice", "bob", "carol", "dave", "erin", "eve", "frank", "grace", "heidi", "ivan", "judy",
	"mallory", "niaj", "olivia", "oscar", "peggy", "rupert", "sybil", "trent", "trudy", "victor",
	"walter", "wendy",
	// role words
	"bulk", "clock", "intl", "oncall", "pager", "sre",
}

// Personas returns the fabricated-persona list, sorted.
func Personas() []string {
	out := append([]string(nil), personas...)
	sort.Strings(out)
	return out
}

// personaFields are the field names (in item fields, lifecycle fields and generator templates)
// that name a person: the chat author and the reacting user.
var personaFields = map[string]bool{"author": true, "user": true}

// reservedTLDs and reservedDomains are the RFC 2606 / RFC 6761 names.
var (
	reservedTLDs    = map[string]bool{"test": true, "example": true, "invalid": true, "localhost": true}
	reservedDomains = []string{"example.com", "example.net", "example.org"}
)

// documentationNets are the RFC 5737 and RFC 3849 documentation ranges.
var documentationNets = func() []*net.IPNet {
	var out []*net.IPNet
	for _, c := range []string{"192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24", "2001:db8::/32"} {
		_, n, err := net.ParseCIDR(c)
		if err != nil {
			panic(err)
		}
		out = append(out, n)
	}
	return out
}()

var (
	placeholderRE = regexp.MustCompile(`\{\{[a-z]+\}\}`)
	urlRE         = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.\-]*://[^\s/?#<>"'` + "`" + `]*`)
	wwwRE         = regexp.MustCompile(`(?i)\bwww\.[a-z0-9\-]+(?:\.[a-z0-9\-]+)+`)
	emailRE       = regexp.MustCompile(`(?i)([a-z0-9.!#$%&'*+/=?^_` + "`" + `{|}~\-]+)@([a-z0-9](?:[a-z0-9\-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9\-]*[a-z0-9])?)*)`)
	ipv4RE        = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}\b`)
	ipv6RE        = regexp.MustCompile(`(?i)[0-9a-f]{0,4}(?::[0-9a-f]{0,4}){2,7}`)
	dateRE        = regexp.MustCompile(`\d{4}-\d{2}-\d{2}(?:[T ]\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?)?(?:Z|[+-]\d{2}:\d{2})?`)
	phoneRE       = regexp.MustCompile(`\+?\(?\d[\d \-.()]*\d`)
	tenantRE      = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9\-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9\-]*[a-z0-9])?)+$`)
)

// minNumberDigits is the shortest digit run treated as a possible phone number or identifier.
// Seven digits is the shortest common subscriber number; longer runs (account, card, national
// identity numbers) are refused by the same rule.
const minNumberDigits = 7

// mask replaces a checked span so that it cannot join a neighbouring digit run.
const mask = "\x00"

// synthChecker applies one Policy.
type synthChecker struct {
	tenants map[string]bool
	numbers map[string]bool
	persona map[string]bool
}

func newSynthChecker(p Policy) (*synthChecker, error) {
	c := &synthChecker{tenants: map[string]bool{}, numbers: map[string]bool{}, persona: map[string]bool{}}
	for _, d := range p.TenantDomains {
		if !tenantRE.MatchString(d) {
			return nil, fmt.Errorf("fixture: tenant domain %q must be a lower-case DNS name with at least two labels", d)
		}
		c.tenants[d] = true
	}
	for _, n := range p.AllowedNumbers {
		ds := digitsOf(n)
		if len(ds) < minNumberDigits || strings.Trim(n, "0123456789 +-.()") != "" {
			return nil, fmt.Errorf("fixture: allowed number %q must hold at least %d digits and only + - . ( ) and spaces", n, minNumberDigits)
		}
		c.numbers[ds] = true
	}
	for _, n := range personas {
		c.persona[n] = true
	}
	return c, nil
}

func digitsOf(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// reserved reports whether domain is an RFC 2606 / RFC 6761 reserved name or under one.
func reserved(domain string) bool {
	d := strings.TrimSuffix(strings.ToLower(domain), ".")
	labels := strings.Split(d, ".")
	if reservedTLDs[labels[len(labels)-1]] {
		return true
	}
	for _, r := range reservedDomains {
		if d == r || strings.HasSuffix(d, "."+r) {
			return true
		}
	}
	return false
}

// tenantHost reports whether a URL or www host is a configured tenant domain or under one. (An
// e-mail domain must match a tenant domain exactly.)
func (c *synthChecker) tenantHost(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(host), ".")
	for t := range c.tenants {
		if h == t || strings.HasSuffix(h, "."+t) {
			return true
		}
	}
	return false
}

func documentationIP(ip net.IP) bool {
	for _, n := range documentationNets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// checkNode walks the parsed document. inFields is true inside a "fields" or "template" mapping,
// where persona fields are checked.
func (c *synthChecker) checkNode(n *yaml.Node, inFields bool) error {
	switch n.Kind {
	case yaml.DocumentNode, yaml.SequenceNode:
		for _, ch := range n.Content {
			if err := c.checkNode(ch, false); err != nil {
				return err
			}
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if inFields && personaFields[k.Value] && v.Kind == yaml.ScalarNode {
				if err := c.checkPersona(k.Value, v); err != nil {
					return err
				}
			}
			if err := c.checkNode(v, k.Value == "fields" || k.Value == "template"); err != nil {
				return err
			}
		}
	case yaml.ScalarNode:
		switch n.Tag {
		case "!!int", "!!bool", "!!null":
			return nil
		}
		if code, msg := c.checkText(n.Value); code != "" {
			return &LoadError{Code: code, Line: n.Line, Msg: msg}
		}
	}
	return nil
}

// checkPersona requires a persona field to name a fabricated persona. A value made only of
// template placeholders ({{word}}) is generated from the built-in vocabulary and accepted; an empty
// value names nobody.
func (c *synthChecker) checkPersona(field string, v *yaml.Node) error {
	rest := strings.TrimSpace(placeholderRE.ReplaceAllString(v.Value, ""))
	if rest == "" || c.persona[rest] {
		return nil
	}
	return &LoadError{Code: CodePersona, Line: v.Line,
		Msg: fmt.Sprintf("field %s does not name a fabricated persona (FIXTURE_LANGUAGE.md §1.2 lists them)", field)}
}

// checkText returns the code and message of the first non-synthetic token in s ("" when none).
// Messages name a domain at most, never the address, number or name itself.
func (c *synthChecker) checkText(s string) (string, string) {
	// Placeholders expand to built-in synthetic vocabulary, counters and timestamps.
	s = placeholderRE.ReplaceAllString(s, mask)

	var code, msg string
	fail := func(cd, m string) {
		if code == "" {
			code, msg = cd, m
		}
	}
	s = urlRE.ReplaceAllStringFunc(s, func(u string) string {
		host := u[strings.Index(u, "://")+3:]
		if at := strings.LastIndex(host, "@"); at >= 0 {
			host = host[at+1:]
		}
		if strings.HasPrefix(host, "[") {
			if end := strings.Index(host, "]"); end > 0 {
				host = host[1:end]
			}
		} else if colon := strings.LastIndex(host, ":"); colon >= 0 {
			host = host[:colon]
		}
		switch ip := net.ParseIP(host); {
		case host == "":
			// no host (file:///path): nothing to resolve
		case ip != nil:
			if !documentationIP(ip) {
				fail(CodeIPAddress, "URL host is an IP address outside the documentation ranges (RFC 5737, RFC 3849)")
			}
		case !reserved(host) && !c.tenantHost(host):
			fail(CodeURLDomain, fmt.Sprintf("URL host %q is not a reserved test domain (RFC 2606, RFC 6761) or a configured tenant domain", strings.ToLower(host)))
		}
		return mask
	})
	s = wwwRE.ReplaceAllStringFunc(s, func(h string) string {
		if !reserved(h) && !c.tenantHost(h) {
			fail(CodeURLDomain, fmt.Sprintf("host %q is not a reserved test domain (RFC 2606, RFC 6761) or a configured tenant domain", strings.ToLower(h)))
		}
		return mask
	})
	s = emailRE.ReplaceAllStringFunc(s, func(a string) string {
		m := emailRE.FindStringSubmatch(a)
		local, domain := strings.ToLower(m[1]), strings.ToLower(m[2])
		switch {
		case reserved(domain):
		case c.tenants[domain]:
			if !c.persona[local] {
				fail(CodePersona, fmt.Sprintf("address on tenant domain %q must use a fabricated persona as its local part", domain))
			}
		default:
			fail(CodeEmailDomain, fmt.Sprintf("e-mail address on %q, which is not a reserved test domain (RFC 2606, RFC 6761) or a configured tenant domain", domain))
		}
		return mask
	})
	s = ipv4RE.ReplaceAllStringFunc(s, func(t string) string {
		ip := net.ParseIP(t)
		if ip == nil {
			return t // not an address (an octet above 255); left to the number check
		}
		if !documentationIP(ip) {
			fail(CodeIPAddress, "IPv4 address outside the documentation ranges (RFC 5737)")
		}
		return mask
	})
	s = ipv6RE.ReplaceAllStringFunc(s, func(t string) string {
		ip := net.ParseIP(t)
		if ip == nil || ip.To4() != nil || ip.IsUnspecified() || ip.IsLoopback() {
			return t
		}
		if !documentationIP(ip) {
			fail(CodeIPAddress, "IPv6 address outside the documentation prefix (RFC 3849)")
		}
		return mask
	})
	// Dates and timestamps are not phone numbers.
	s = dateRE.ReplaceAllString(s, mask)
	for _, run := range phoneRE.FindAllString(s, -1) {
		ds := digitsOf(run)
		if len(ds) >= minNumberDigits && !c.numbers[ds] {
			fail(CodePhoneNumber, fmt.Sprintf("a %d-digit number that may be a real phone number or identifier; allow-list it explicitly if it is synthetic", len(ds)))
		}
	}
	return code, msg
}
