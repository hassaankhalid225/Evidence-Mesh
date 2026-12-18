// Package pagetest checks the page-token links of a collection's request rows (PRD FR-REC-03) in
// the providers' tests.
package pagetest

import (
	"encoding/json"
	"regexp"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

var hexRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

// CheckChain checks that every request row of a listing page after the first (Page > 0) carries
// a pageTokenHash equal to provider.PageTokenHash of the token the previous page of the same
// container returned (read from that page's raw capture with path, a chain of JSON object keys),
// that no first page (Page 0) carries one, and that no row carries the token itself. It returns the
// number of continued pages checked, so a caller can require that its scenario pages at all.
func CheckChain(t *testing.T, col *provider.Collection, store capture.Store, path ...string) int {
	t.Helper()
	last := map[string]provider.RequestRecord{} // container → last successful row of its listing
	n := 0
	for _, r := range col.Telemetry.Requests {
		if r.PageTokenHash != "" && !hexRE.MatchString(r.PageTokenHash) {
			t.Errorf("row %d: pageTokenHash %q is not 64 lowercase hex characters", r.Seq, r.PageTokenHash)
		}
		switch {
		case r.Page == 0:
			if r.PageTokenHash != "" {
				t.Errorf("row %d: a first page carries pageTokenHash %s", r.Seq, r.PageTokenHash)
			}
		case r.Page > 0:
			prev, ok := last[r.Container]
			if !ok || prev.Page != r.Page-1 {
				t.Errorf("row %d (page %d of %q): no previous page row", r.Seq, r.Page, r.Container)
				break
			}
			tok := token(t, store, prev.CaptureRef, path)
			if tok == "" || r.PageTokenHash != provider.PageTokenHash(tok) {
				t.Errorf("row %d (page %d of %q): pageTokenHash %s, want the hash of the token %q issued by row %d",
					r.Seq, r.Page, r.Container, r.PageTokenHash, tok, prev.Seq)
			}
			if r.PageTokenHash == tok {
				t.Errorf("row %d: the token itself is recorded", r.Seq)
			}
			n++
		}
		if r.Page >= 0 && r.Status == 200 {
			last[r.Container] = r
		}
	}
	return n
}

// token reads the string at path in the JSON capture d.
func token(t *testing.T, store capture.Store, d string, path []string) string {
	t.Helper()
	b, err := store.Get(d)
	if err != nil {
		t.Fatalf("capture %s: %v", d, err)
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return ""
	}
	for _, k := range path {
		m, ok := v.(map[string]any)
		if !ok {
			return ""
		}
		v = m[k]
	}
	s, _ := v.(string)
	return s
}
