package sim

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/capture"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/pagetest"
)

// Every continued page records the SHA-256 of the cursor it sent, linked to the response that
// issued it, and every row the API version the response stated (PRD FR-REC-03).
func TestRequestRowsCarryPageTokenHash(t *testing.T) {
	tn := newTenant(t, DefaultProfile())
	cid, _ := tn.mailbox(7)
	p := &Provider{BaseURL: tn.hs.URL, Client: &http.Client{Timeout: 10 * time.Second}, Tenant: "tenant-unit", MaxRetries: 1}
	store := capture.NewMemory()
	col, err := p.Collect(context.Background(), &provider.GroundTruth{ContainerIDs: map[string]string{"inbox": cid}},
		provider.Recipe{Method: MethodList, PageSize: 3}, store)
	if err != nil {
		t.Fatal(err)
	}
	if n := pagetest.CheckChain(t, col, store, "nextCursor"); n != 2 {
		t.Fatalf("%d continued pages checked, want 2 (7 items, pages of 3)", n)
	}
	for _, r := range col.Telemetry.Requests {
		if r.APIVersion == "" || r.APIVersion != col.Telemetry.APIMeta["X-Sim-Api-Version"] {
			t.Errorf("row %d: apiVersion %q", r.Seq, r.APIVersion)
		}
	}
}
