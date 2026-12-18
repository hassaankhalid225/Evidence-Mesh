package slack

import (
	"context"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider/pagetest"
)

// Every continued listing page records the SHA-256 of the page token it sent, never the token,
// linked to the response that issued it; rows record the API version their path names (PRD
// FR-REC-03).
func TestRequestRowsCarryPageTokenHash(t *testing.T) {
	r := newRig(t)
	gt := r.seed(t)
	col, err := r.p.Collect(context.Background(), gt, recipe(), r.store)
	if err != nil {
		t.Fatal(err)
	}
	if n := pagetest.CheckChain(t, col, r.store, "response_metadata", "next_cursor"); n == 0 {
		t.Fatal("the scenario continues no listing, so no page token was checked")
	}
	for _, row := range col.Telemetry.Requests {
		if row.APIVersion != "" {
			t.Errorf("row %d (%s): apiVersion %q, want %q", row.Seq, row.Endpoint, row.APIVersion, "")
			break
		}
	}
}
