package authz

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// prdCapability maps each capability row of the PRD §9.11 matrix to its permission (ADR-0013 §2).
var prdCapability = map[string]Permission{
	"View overview, runs, drift":            Read,
	"Generate packs / export Change Events": PackGenerate,
	"Manage subscriptions":                  AlertsAdmin,
	"Request custom scenarios":              ScenariosRequest,
	"Grant External Auditor access":         AuditorsGrant,
	"Manage users, SSO, API keys":           UsersAdmin,
	"View/export audit log":                 AuditRead,
	"Billing":                               BillingAdmin,
	"Read authenticated drift feeds":        FeedRead,
	"Read vendor feed (preview)":            FeedVendor,
}

// TestMatrixMatchesPRD reads the RBAC matrix from docs/product/02-PRD.md and checks the code
// against it: the same roles in the same order, the same capability rows, a permission for each
// ✓ cell and none for any other cell, and token scopes exactly where the service-account column
// says "scoped". A change to the PRD matrix fails this test until the code (and ADR-0013) follow.
func TestMatrixMatchesPRD(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "product", "02-PRD.md"))
	if err != nil {
		t.Fatal(err)
	}
	var header []string
	rows := map[string][]string{}
	var order []string
	in := false
	for _, line := range strings.Split(string(b), "\n") {
		cells := splitRow(line)
		switch {
		case len(cells) > 0 && cells[0] == "Capability":
			header, in = cells, true
		case in && len(cells) == 0:
			in = false
		case in && strings.HasPrefix(cells[0], "---"):
		case in:
			rows[cells[0]] = cells[1:]
			order = append(order, cells[0])
		}
	}
	if header == nil {
		t.Fatal("RBAC matrix not found in the PRD")
	}
	var roles []Role
	for _, h := range header[1:] {
		if h != "Service account" {
			roles = append(roles, Role(h))
		}
	}
	if !reflect.DeepEqual(roles, Roles) {
		t.Fatalf("PRD roles %q, code %q", roles, Roles)
	}
	if len(order) != len(prdCapability) || len(order) != len(Permissions) {
		t.Fatalf("PRD rows %q", order)
	}
	for i, capability := range order {
		p, ok := prdCapability[capability]
		if !ok || Permissions[i] != p {
			t.Fatalf("row %d %q: no permission in the code's order", i, capability)
		}
		cells := rows[capability]
		if len(cells) != len(header)-1 {
			t.Fatalf("row %q has %d cells", capability, len(cells))
		}
		for j, cell := range cells {
			col := header[j+1]
			if col == "Service account" {
				if got := ValidScope(string(p)); got != (cell == "scoped") {
					t.Errorf("%s / service account %q: token scope = %v", capability, cell, got)
				}
				continue
			}
			// "pack-scoped" (ADR-0013 §4) and the audit log grant cell (ADR-0021) are opened by an
			// explicit, expiring grant, never by the role: the role itself must not hold p.
			if cell != "✓" && cell != "—" && cell != "pack-scoped" && cell != auditLogGrantCell {
				t.Errorf("%s / %s: unexpected cell %q (ADR-0013 or ADR-0021 must say how to read it)", capability, col, cell)
			}
			if cell == auditLogGrantCell && (p != AuditRead || col != string(ExternalAuditor)) {
				t.Errorf("%s / %s: %q is only for the External Auditor's audit:read", capability, col, cell)
			}
			if got := Grants(Role(col), p); got != (cell == "✓") {
				t.Errorf("%s / %s %q: granted = %v", capability, col, cell, got)
			}
		}
	}
}

// auditLogGrantCell is the PRD matrix cell for an External Auditor reading the audit log: only
// through a grant made with `emctl grants new --audit-log` (ADR-0021).
const auditLogGrantCell = "grant with `--audit-log` (ADR-0021)"

func splitRow(line string) []string {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "|") || !strings.HasSuffix(line, "|") {
		return nil
	}
	parts := strings.Split(strings.Trim(line, "|"), "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func TestPermissionsAndScopes(t *testing.T) {
	for _, p := range Permissions {
		if !Known(p) {
			t.Errorf("%s unknown", p)
		}
	}
	if Known("write") || Known("") || ValidScope("users:admin") || ValidScope("READ") || ValidScope("") {
		t.Fatal("unknown permission or non-scope accepted")
	}
	if !reflect.DeepEqual(DefaultTokenScopes, []Permission{Read}) {
		t.Fatal("default scopes must be read only")
	}
	got, err := NormalizeScopes([]string{"alerts:admin", "read"})
	if err != nil || !reflect.DeepEqual(got, []Permission{Read, AlertsAdmin}) {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range [][]string{nil, {}, {"read", "read"}, {"write"}, {"pack"}, {"alerts-admin"}, {"Read"}, {"users:admin"}} {
		if _, err := NormalizeScopes(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if !reflect.DeepEqual(Sorted([]Permission{AlertsAdmin, Read, "x"}), []string{"read", "alerts:admin"}) {
		t.Fatal("Sorted")
	}
	if RolePermissions("Superuser") != nil || Grants("Superuser", Read) || ValidRole("viewer") {
		t.Fatal("unknown role grants something")
	}
	if len(RolePermissions(ExternalAuditor)) != 0 {
		t.Fatal("External Auditor must have no permission: its access is run-scoped grants, not a permission (ADR-0013 §4)")
	}
	// The returned slice is a copy.
	ps := RolePermissions(Viewer)
	ps[0] = BillingAdmin
	if Grants(Viewer, BillingAdmin) {
		t.Fatal("RolePermissions returned the internal slice")
	}
}

func TestParseRoles(t *testing.T) {
	ok := `{"version":1,"people":[{"subject":"sub-1","role":"Owner"},{"email":"QA@Example.com","role":"Quality Reviewer"},` +
		`{"subject":"sub-3","role":"External Auditor"}]}`
	tb, err := ParseRoles([]byte(ok))
	if err != nil || tb.Len() != 3 {
		t.Fatalf("%v %v", tb, err)
	}
	for _, c := range []struct {
		sub, email string
		verified   bool
		want       Role
		ok         bool
	}{
		{"sub-1", "", false, Owner, true},
		{"sub-3", "", false, ExternalAuditor, true},
		{"x", "qa@example.com", true, QualityReviewer, true},
		{"x", "QA@EXAMPLE.COM", true, QualityReviewer, true},
		{"x", "qa@example.com", false, "", false},           // email needs email_verified
		{"x", "qa@example.com.evil", true, "", false},       // exact address
		{"x", "qa@examplK.com", true, "", false},            // no Unicode folding (Kelvin sign)
		{"sub-1", "qa@example.com", true, Owner, true},      // subject wins
		{"", "", false, "", false},                          // nobody
		{"SUB-1", "", false, "", false},                     // subjects are exact
		{"unknown", "someone@example.com", true, "", false}, // deny by default
	} {
		r, found := tb.Lookup(c.sub, c.email, c.verified)
		if r != c.want || found != c.ok {
			t.Errorf("%+v: %q %v", c, r, found)
		}
	}
	empty, err := ParseRoles([]byte(`{"version":1,"people":[]}`))
	if err != nil || empty.Len() != 0 {
		t.Fatal("an empty list is valid")
	}
	for name, body := range map[string]string{
		"not json":        "nope",
		"unknown field":   `{"version":1,"people":[],"admins":[]}`,
		"unknown entry":   `{"version":1,"people":[{"subject":"a","role":"Owner","expires":"2027-01-01T00:00:00Z"}]}`,
		"no version":      `{"people":[]}`,
		"version 2":       `{"version":2,"people":[]}`,
		"no people":       `{"version":1}`,
		"null people":     `{"version":1,"people":null}`,
		"unknown role":    `{"version":1,"people":[{"subject":"a","role":"Superuser"}]}`,
		"lower-case role": `{"version":1,"people":[{"subject":"a","role":"viewer"}]}`,
		"service account": `{"version":1,"people":[{"subject":"a","role":"Service account"}]}`,
		"no role":         `{"version":1,"people":[{"subject":"a"}]}`,
		"both":            `{"version":1,"people":[{"subject":"a","email":"a@example.com","role":"Viewer"}]}`,
		"neither":         `{"version":1,"people":[{"role":"Viewer"}]}`,
		"dup subject":     `{"version":1,"people":[{"subject":"a","role":"Viewer"},{"subject":"a","role":"Owner"}]}`,
		"dup email":       `{"version":1,"people":[{"email":"a@example.com","role":"Viewer"},{"email":"A@example.com","role":"Owner"}]}`,
		"bad email":       `{"version":1,"people":[{"email":"alice","role":"Viewer"}]}`,
		"email no domain": `{"version":1,"people":[{"email":"alice@","role":"Viewer"}]}`,
		"spaced subject":  `{"version":1,"people":[{"subject":" a","role":"Viewer"}]}`,
		"trailing data":   `{"version":1,"people":[]} {}`,
		"two objects":     `{"version":1,"people":[]}{"version":1,"people":[]}`,
		"too large":       strings.Repeat(" ", MaxRolesFileBytes+1),
	} {
		if _, err := ParseRoles([]byte(body)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestRoleSetReloadAndFailClosed(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "roles.json")
	if _, err := OpenRoles(path); err == nil {
		t.Fatal("missing file accepted")
	}
	write := func(body string, mtime time.Time) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	base := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	write(`{"version":1,"people":[{"subject":"a","role":"Viewer"}]}`, base)
	s, err := OpenRoles(path)
	if err != nil || s.Len() != 1 || s.Path() != path {
		t.Fatal(err)
	}
	if r, ok, err := s.Lookup("a", "", false); r != Viewer || !ok || err != nil {
		t.Fatalf("%q %v %v", r, ok, err)
	}
	// A change of role takes effect on the next lookup (same size, new mtime).
	write(`{"version":1,"people":[{"subject":"a","role":"Owner"}]}`, base.Add(time.Minute))
	if r, _, _ := s.Lookup("a", "", false); r != Owner {
		t.Fatalf("after change: %q", r)
	}
	// Removing a person removes their role.
	write(`{"version":1,"people":[{"subject":"b","role":"Owner"}]}`, base.Add(2*time.Minute))
	if _, ok, err := s.Lookup("a", "", false); ok || err != nil {
		t.Fatal("removed person still has a role")
	}
	// A broken file: nobody has a role, and the error is reported.
	write(`{"version":1,"people":[{"subject":"b","role":"Root"}]}`, base.Add(3*time.Minute))
	if _, ok, err := s.Lookup("b", "", false); ok || err == nil {
		t.Fatal("broken file must fail closed")
	}
	if s.Len() != 0 {
		t.Fatal("broken file still has entries")
	}
	// A deleted file fails closed too; restoring it recovers.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.Lookup("b", "", false); ok || err == nil {
		t.Fatal("deleted file must fail closed")
	}
	write(`{"version":1,"people":[{"subject":"b","role":"Analyst"}]}`, base.Add(4*time.Minute))
	if r, ok, err := s.Lookup("b", "", false); r != Analyst || !ok || err != nil {
		t.Fatalf("recovered: %q %v %v", r, ok, err)
	}
}

// Read implies FeedRead and nothing else does: a read token keeps the drift feed; a feed-only
// token gets nothing more; the vendor feed is never implied.
func TestExpand(t *testing.T) {
	cases := []struct{ in, want []Permission }{
		{[]Permission{Read}, []Permission{Read, FeedRead}},
		{[]Permission{FeedRead}, []Permission{FeedRead}},
		{[]Permission{FeedVendor, Read}, []Permission{Read, FeedRead, FeedVendor}},
		{[]Permission{AlertsAdmin, FeedRead, Read}, []Permission{Read, AlertsAdmin, FeedRead}},
		{nil, []Permission{}},
	}
	for _, c := range cases {
		if got := Expand(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("Expand(%v) = %v, want %v", c.in, got, c.want)
		}
	}
	// Every role that grants a permission also grants what it implies, so a role's permissions
	// need no expansion (the PRD matrix and implied agree).
	for _, r := range Roles {
		if got := Expand(RolePermissions(r)); !reflect.DeepEqual(got, append([]Permission{}, RolePermissions(r)...)) && len(RolePermissions(r)) > 0 {
			t.Errorf("role %s: permissions %v are not closed under implication (%v)", r, RolePermissions(r), got)
		}
	}
}

func TestRoleEntriesSorted(t *testing.T) {
	tb, err := ParseRoles([]byte(`{"version":1,"people":[{"email":"B@x.com","role":"Viewer"},{"subject":"z","role":"Owner"},{"email":"a@x.com","role":"Admin"},{"subject":"a","role":"Analyst"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	got := tb.Entries()
	want := []RoleAssign{{Subject: "a", Role: Analyst}, {Subject: "z", Role: Owner}, {Email: "a@x.com", Role: Admin}, {Email: "b@x.com", Role: Viewer}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
}
