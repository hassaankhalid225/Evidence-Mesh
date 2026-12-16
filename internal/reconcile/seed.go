package reconcile

import (
	"fmt"
	"sort"
	"strconv"

	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// SeedCheck is the deterministic outcome of seed verification (PRD FR-SEED-02): whether every
// seeded item of the ground truth was read back, by the provider ID recorded at seed time, with
// the identity the ground truth records. It is computed by CheckSeed from the ground truth and the
// provider's read-back observations only, so a verifier can recompute it from a pack.
type SeedCheck struct {
	// Method is the read path the provider used (provider.SeedReadBack.Method); "" when the plan
	// pre-registered seed verification but no read-back was recorded.
	Method string `json:"method"`
	// Compared lists the identity fields compared, sorted.
	Compared []string `json:"compared"`
	// Items is the number of ground-truth items that had to be read back; Verified of them were.
	Items    int `json:"items"`
	Verified int `json:"verified"`
	// Missing lists items that could not be read back; Mismatched lists identity fields that read
	// back differently. Both are sorted by key, provider ID, then field.
	Missing    []SeedIssue `json:"missing"`
	Mismatched []SeedIssue `json:"mismatched"`
}

// SeedIssue is one seeded item that is not proven present as planted.
type SeedIssue struct {
	Key        string `json:"key"`
	ProviderID string `json:"providerId,omitempty"`
	Field      string `json:"field,omitempty"` // Mismatched only
	Expected   string `json:"expected,omitempty"`
	Observed   string `json:"observed,omitempty"`
	Status     int    `json:"status,omitempty"` // HTTP status of the read, when one was made
	RawRef     string `json:"rawRef,omitempty"` // capture digest of the read's raw response
	// Explanation is fixed text chosen by the outcome, never free-form judgement.
	Explanation string `json:"explanation"`
}

// Complete reports whether every seeded item was read back as planted.
func (c *SeedCheck) Complete() bool {
	return c != nil && len(c.Missing) == 0 && len(c.Mismatched) == 0
}

// IncompleteKeys returns the sorted, unique keys of the items that are missing or mismatched.
func (c *SeedCheck) IncompleteKeys() []string {
	if c == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, xs := range [][]SeedIssue{c.Missing, c.Mismatched} {
		for _, x := range xs {
			if !seen[x.Key] {
				seen[x.Key] = true
				out = append(out, x.Key)
			}
		}
	}
	sort.Strings(out)
	return out
}

// CheckSeed compares a seed read-back with the ground truth. It is a pure function. A nil
// read-back (verification pre-registered but not recorded) leaves every item missing. Reads for
// keys or provider IDs the ground truth does not hold are ignored; a ground-truth item with no
// matching read is missing. Only the identity fields the read path declares (Compared) are
// compared: content is what reconciliation tests, not seed verification.
func CheckSeed(gt *provider.GroundTruth, rb *provider.SeedReadBack) *SeedCheck {
	c := &SeedCheck{Compared: []string{}, Missing: []SeedIssue{}, Mismatched: []SeedIssue{}}
	reads := map[string]provider.SeedRead{} // key → read
	compared := map[string]bool{}
	if rb != nil {
		c.Method = rb.Method
		for _, f := range rb.Compared {
			if !compared[f] {
				compared[f] = true
				c.Compared = append(c.Compared, f)
			}
		}
		sort.Strings(c.Compared)
		for _, r := range rb.Items {
			if _, dup := reads[r.Key]; !dup {
				reads[r.Key] = r
			}
		}
	}
	pidByKey := map[string]string{}
	for _, it := range gt.Items {
		pidByKey[it.Key] = it.ProviderID
	}
	items := append([]model.Item(nil), gt.Items...)
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Key != items[j].Key {
			return items[i].Key < items[j].Key
		}
		return items[i].ProviderID < items[j].ProviderID
	})
	c.Items = len(items)
	for _, it := range items {
		miss := SeedIssue{Key: it.Key, ProviderID: it.ProviderID}
		r, ok := reads[it.Key]
		switch {
		case it.ProviderID == "":
			miss.Explanation = "No provider ID was recorded for this item at seed time, so it cannot be read back."
		case rb == nil:
			miss.Explanation = "Seed verification was pre-registered in the plan but no read-back was recorded."
		case !ok || r.ProviderID != it.ProviderID:
			miss.Explanation = "The read-back does not cover this item's recorded provider ID."
		case !r.Found:
			miss.Status, miss.RawRef = r.Status, r.CaptureRef
			miss.Explanation = "The seeded item could not be read back by its recorded provider ID" + statusText(r.Status) + "."
		}
		if miss.Explanation != "" {
			c.Missing = append(c.Missing, miss)
			continue
		}
		before := len(c.Mismatched)
		mismatch := func(field, want, got string) {
			if compared[field] && want != got {
				c.Mismatched = append(c.Mismatched, SeedIssue{Key: it.Key, ProviderID: it.ProviderID, Field: field,
					Expected: want, Observed: got, Status: r.Status, RawRef: r.CaptureRef,
					Explanation: "The seeded item reads back with a different " + field + " than the ground truth records."})
			}
		}
		// Fields in sorted order, so Mismatched stays sorted by key then field.
		mismatch(provider.SeedFieldContainer, gt.ContainerIDs[it.Container], r.ContainerID)
		mismatch(provider.SeedFieldDeleted, strconv.FormatBool(it.Deleted), strconv.FormatBool(r.Deleted))
		mismatch(provider.SeedFieldKind, it.Kind, r.Kind)
		parent := ""
		if it.Parent != "" {
			parent = pidByKey[it.Parent]
		}
		mismatch(provider.SeedFieldParent, parent, r.ParentID)
		if len(c.Mismatched) == before {
			c.Verified++
		}
	}
	return c
}

func statusText(status int) string {
	if status == 0 {
		return ""
	}
	return fmt.Sprintf(" (HTTP %d)", status)
}
