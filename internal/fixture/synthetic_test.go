package fixture_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
)

// synthYAML is a valid mail set whose subject and sender are replaced per case. Every value
// below is invented for the test; none is a real address, number or person.
func synthYAML(subject, from, author string) string {
	return `apiVersion: evidencemesh.io/v1
kind: FixtureSet
metadata: {name: synth, version: 1.0.0, provider: sim, evidenceType: mail}
spec:
  seed: 1
  containers: [{key: inbox, kind: mail.folder, name: Inbox}, {key: general, kind: chat.channel, name: general}]
  items:
    - key: m1
      kind: mail.message
      container: inbox
      fields: {subject: "` + subject + `", from: "` + from + `", to: [bob@example.test]}
    - key: c1
      kind: chat.message
      container: general
      fields: {text: hi, author: "` + author + `"}
`
}

func TestSyntheticAccepts(t *testing.T) {
	subjects := []string{
		"plain text",
		"mail alice@example.com, alice@mail.example.net, bob@example.org",
		"mail a@x.test, b@x.example, c@host.invalid, d@localhost, e@EXAMPLE.TEST",
		"see https://docs.example.org/a?b=1 and http://user@[2001:db8::1]:8080/x and file:///tmp/x",
		"see www.example.com and https://192.0.2.10/ and 198.51.100.7 and 203.0.113.255",
		"IPv6 2001:db8:0:1::5, loopback ::1, times 14:02 and 00:59:59",
		"dates 2026-03-29, 2026-03-29T00:59:59.250Z, 2026-03-29 10:00, 2026-10-25T02:30:00+02:00",
		"short numbers 100 USD, 1,100, 140, 12 34 56, 123456, version 1.0.0, 0001",
		"Slack mention <@U0123> and @channel",
		"{{index}}{{index}}{{index}}",
	}
	for _, s := range subjects {
		if _, err := fixture.Parse([]byte(synthYAML(s, "alice@example.test", "alice"))); err != nil {
			t.Errorf("%q refused: %v", s, err)
		}
	}
	for _, a := range []string{"alice", "mallory", "oncall", "{{word}}", "", "{{word}} {{word}}"} {
		if _, err := fixture.Parse([]byte(synthYAML("x", "alice@example.test", a))); err != nil {
			t.Errorf("author %q refused: %v", a, err)
		}
	}
}

func TestSyntheticRefuses(t *testing.T) {
	cases := []struct {
		name, subject, from, author, code string
		line                              int
	}{
		{"sender on an unreserved domain", "x", "alice@unreserved-domain.zz", "alice", fixture.CodeEmailDomain, 11},
		{"address in text", "mail bob@unreserved-domain.zz", "alice@example.test", "alice", fixture.CodeEmailDomain, 11},
		{"lookalike of a reserved domain", "x", "alice@example.com.zz", "alice", fixture.CodeEmailDomain, 11},
		{"reserved name as a label, not the TLD", "x", "alice@test.zz", "alice", fixture.CodeEmailDomain, 11},
		{"single-label domain", "x", "alice@intranet", "alice", fixture.CodeEmailDomain, 11},
		{"URL host", "https://unreserved-domain.zz/a", "alice@example.test", "alice", fixture.CodeURLDomain, 11},
		{"URL host with user and port", "ftp://alice@unreserved-domain.zz:21/a", "alice@example.test", "alice", fixture.CodeURLDomain, 11},
		{"www host", "www.unreserved-domain.zz", "alice@example.test", "alice", fixture.CodeURLDomain, 11},
		{"URL with an IP host", "http://10.1.2.3/", "alice@example.test", "alice", fixture.CodeIPAddress, 11},
		{"private IPv4", "host 172.16.0.1", "alice@example.test", "alice", fixture.CodeIPAddress, 11},
		{"IPv6 outside the documentation prefix", "host fe80::1", "alice@example.test", "alice", fixture.CodeIPAddress, 11},
		{"international number", "call +00 000 000 0000", "alice@example.test", "alice", fixture.CodePhoneNumber, 11},
		{"bare digit run", "ref 0000000", "alice@example.test", "alice", fixture.CodePhoneNumber, 11},
		{"grouped number", "(000) 000-0000", "alice@example.test", "alice", fixture.CodePhoneNumber, 11},
		{"number next to a date", "2026-01-01 call 000.000.0000", "alice@example.test", "alice", fixture.CodePhoneNumber, 11},
		{"octets above 255 are a number", "999.999.999.999", "alice@example.test", "alice", fixture.CodePhoneNumber, 11},
		{"author not a persona", "x", "alice@example.test", "Zed Nobody", fixture.CodePersona, 15},
		{"author with literal text around a placeholder", "x", "alice@example.test", "{{word}} Nobody", fixture.CodePersona, 15},
		{"persona names are lower case", "x", "alice@example.test", "Alice", fixture.CodePersona, 15},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, err := fixture.Parse([]byte(synthYAML(tc.subject, tc.from, tc.author)))
			if err == nil || s != nil {
				t.Fatalf("accepted")
			}
			if got := fixture.LoadErrorCode(err); got != tc.code {
				t.Fatalf("code %q, want %q (%v)", got, tc.code, err)
			}
			var le *fixture.LoadError
			if !errors.As(err, &le) || le.Line != tc.line {
				t.Errorf("line: %v, want %d", err, tc.line)
			}
			// The message never repeats the offending local part, number or name.
			for _, secret := range []string{"Zed", "Nobody", "0000", "172.16", "fe80", "10.1.2.3"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("message repeats %q: %v", secret, err)
				}
			}
		})
	}
}

// A configured tenant domain is accepted, but only with a fabricated persona as the local part;
// an allow-listed number is accepted whatever its punctuation.
func TestSyntheticPolicy(t *testing.T) {
	p := fixture.Policy{TenantDomains: []string{"em-test-tenant.zz"}, AllowedNumbers: []string{"+00 000 000 0000"}}
	ok := []string{
		synthYAML("x", "alice@em-test-tenant.zz", "alice"),
		synthYAML("see https://em-test-tenant.zz/x and www.em-test-tenant.zz", "alice@example.test", "alice"),
		synthYAML("call 00-000-000-0000", "alice@example.test", "alice"),
		synthYAML("x", "Oncall@EM-TEST-TENANT.zz", "alice"),
	}
	for _, y := range ok {
		if _, err := fixture.ParseWithPolicy([]byte(y), p); err != nil {
			t.Errorf("refused with policy: %v", err)
		}
	}
	// Without the policy the same files are refused.
	if _, err := fixture.Parse([]byte(ok[0])); fixture.LoadErrorCode(err) != fixture.CodeEmailDomain {
		t.Errorf("tenant address without policy: %v", err)
	}
	if _, err := fixture.Parse([]byte(ok[2])); fixture.LoadErrorCode(err) != fixture.CodePhoneNumber {
		t.Errorf("allow-listed number without policy: %v", err)
	}
	refused := []struct{ y, code string }{
		{synthYAML("x", "j.smith@em-test-tenant.zz", "alice"), fixture.CodePersona},
		{synthYAML("x", "alice@sub.em-test-tenant.zz", "alice"), fixture.CodeEmailDomain},
		{synthYAML("call 00-000-000-0001", "alice@example.test", "alice"), fixture.CodePhoneNumber},
	}
	for _, r := range refused {
		if _, err := fixture.ParseWithPolicy([]byte(r.y), p); fixture.LoadErrorCode(err) != r.code {
			t.Errorf("code %q, want %s (%v)", fixture.LoadErrorCode(err), r.code, err)
		}
	}
	for _, bad := range []fixture.Policy{
		{TenantDomains: []string{"Upper.zz"}},
		{TenantDomains: []string{"localhost"}},
		{TenantDomains: []string{"https://em-test-tenant.zz"}},
		{AllowedNumbers: []string{"12345"}},
		{AllowedNumbers: []string{"0000000 ext"}},
	} {
		_, err := fixture.ParseWithPolicy([]byte(synthYAML("x", "alice@example.test", "alice")), bad)
		if err == nil || fixture.LoadErrorCode(err) != "" {
			t.Errorf("policy %+v: %v", bad, err)
		}
	}
}

// Every fixture set shipped in fixtures/ passes the synthetic-content check with the zero Policy.
func TestShippedFixturesAreSynthetic(t *testing.T) {
	n := 0
	for _, dir := range []string{"sim", "m365", "slack", "gmail", "probes/sim", "probes/m365", "probes/slack", "probes/gmail"} {
		sets, err := fixture.LoadDir(filepath.Join("..", "..", "fixtures", dir))
		if err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
		n += len(sets)
	}
	if n < 13 {
		t.Errorf("only %d shipped fixture sets found", n)
	}
	if _, err := os.Stat(filepath.Join("..", "..", "fixtures", "sim", "sim-mail-core.yaml")); err != nil {
		t.Fatal(err)
	}
}

func TestPersonasSortedAndLowerCase(t *testing.T) {
	ps := fixture.Personas()
	for i, p := range ps {
		if p != strings.ToLower(p) || strings.ContainsAny(p, " .") || (i > 0 && ps[i-1] >= p) {
			t.Errorf("persona %q", p)
		}
	}
}
