package reconcile

import (
	"fmt"
	"sort"
	"strconv"
	"time"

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
	// NotObservable lists the deleted seeded items that are not required to read back because the
	// provider's catalogue declares deleted items of their kind not visible
	// (DeletedNotObservable), sorted by key then provider ID. They are not counted in Items. Rule
	// sets from rs-1.6.0 only; absent when empty.
	NotObservable []SeedIssue `json:"notObservable,omitempty"`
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
//
// settle is the settle window the plan pre-registered (nil: none). The read-back must record that
// it followed exactly this window (provider.SeedReadBack.Settle), or no item counts as proven; a
// read made in a re-read round counts only if the round started by the recorded deadline.
//
// CheckSeed applies the current rule set (RuleSetVersion): a deleted item that the provider's
// catalogue declares not visible is not required (DeletedNotObservable). The engine applies the
// rule set a pack names (checkSeed).
func CheckSeed(gt *provider.GroundTruth, rb *provider.SeedReadBack, settle *provider.SeedSettle) *SeedCheck {
	return checkSeed(gt, rb, settle, CurrentRuleSet().DeletedNotObservable)
}

// checkSeed is CheckSeed under a rule set with (hidden) or without (before rs-1.6.0) the
// DeletedNotObservable behaviour.
func checkSeed(gt *provider.GroundTruth, rb *provider.SeedReadBack, settle *provider.SeedSettle, hidden bool) *SeedCheck {
	return checkReadBack(gt, nil, rb, settle, seedTexts, hidden)
}

// DeletedNotObservable reports whether a seeded item is deleted and the provider's catalogue
// declares deleted items of its kind not visible (model.Observability.DeletedVisible false). Under
// rule sets with DeletedNotObservable (from rs-1.6.0) such an item need not be read back: a
// provider whose reads do not return deleted items cannot prove it present as planted, and a
// correct collection does not return it either. Seed verifiers use it to skip the read.
func DeletedNotObservable(gt *provider.GroundTruth, it model.Item) bool {
	return it.Deleted && !gt.Cat[it.Kind].Observability.DeletedVisible
}

// CheckStability is the stability check of PRD FR-SEED-05: the items the collection missed
// (keys, the item keys of COMP-001 findings) must still read back as planted after collection.
// An item that does not is tenant instability suspected, not provider drift. It is a pure
// function with CheckSeed's rules (no settle window). A nil read-back leaves every key missing.
func CheckStability(gt *provider.GroundTruth, keys []string, rb *provider.SeedReadBack) *StabilityCheck {
	return checkStability(gt, keys, rb, CurrentRuleSet().DeletedNotObservable)
}

// checkStability is CheckStability under a rule set with or without DeletedNotObservable. The
// stability keys come from COMP-001 findings, which a deleted item whose kind does not show deleted
// items never has, so the switch only matters for keys given by hand.
func checkStability(gt *provider.GroundTruth, keys []string, rb *provider.SeedReadBack, hidden bool) *StabilityCheck {
	only := make(map[string]bool, len(keys))
	sorted := []string{}
	for _, k := range keys {
		if !only[k] {
			only[k] = true
			sorted = append(sorted, k)
		}
	}
	sort.Strings(sorted)
	sc := &StabilityCheck{SeedCheck: *checkReadBack(gt, only, rb, nil, stabilityTexts, hidden), Keys: sorted}
	if !sc.Complete() {
		sc.Label = TenantInstabilitySuspected
	}
	return sc
}

// TenantInstabilitySuspected is the label PRD FR-SEED-05 gives an item the collection missed that
// is also absent (or changed) on the stability re-read.
const TenantInstabilitySuspected = "tenant-instability-suspected"

// readBackTexts are the fixed explanations of one kind of read-back check.
type readBackTexts struct {
	noProviderID, notRecorded, notCovered, notFound, notFoundInWindow, mismatch, settleNotFollowed, lateRound, notObservable string
}

var seedTexts = readBackTexts{
	noProviderID:      "No provider ID was recorded for this item at seed time, so it cannot be read back.",
	notRecorded:       "Seed verification was pre-registered in the plan but no read-back was recorded.",
	notCovered:        "The read-back does not cover this item's recorded provider ID.",
	notFound:          "The seeded item could not be read back by its recorded provider ID%s.",
	notFoundInWindow:  "The seeded item could not be read back by its recorded provider ID within the pre-registered settle window%s.",
	mismatch:          "The seeded item reads back with a different %s than the ground truth records.",
	settleNotFollowed: "The read-back does not record following the settle window pre-registered in the plan, so it proves nothing.",
	lateRound:         "The seeded item was read back only in a re-read round that the pre-registered settle window does not cover.",
	notObservable: "The seeded item is deleted and the provider's catalogue declares deleted items of its kind not visible " +
		"(deletedVisible=false), so no read can prove it as planted; it is not required.",
}

var stabilityTexts = readBackTexts{
	noProviderID: "No provider ID was recorded for this item at seed time, so it cannot be re-read.",
	notRecorded:  "The stability re-read was pre-registered in the plan but no re-read was recorded for this item the collection missed.",
	notCovered:   "The stability re-read does not cover this item's recorded provider ID.",
	notFound: "The item the collection missed could not be read back by its recorded provider ID after collection either%s: " +
		TenantInstabilitySuspected + ", not provider drift.",
	mismatch: "The item the collection missed reads back after collection with a different %s than the ground truth records: " +
		TenantInstabilitySuspected + ", not provider drift.",
	// No settle window applies to the stability re-read.
	settleNotFollowed: "The stability re-read records a settle window, which the plan does not pre-register for it.",
	lateRound:         "The item was re-read in a settle round, which the plan does not pre-register for the stability re-read.",
	notObservable: "The item is deleted and the provider's catalogue declares deleted items of its kind not visible " +
		"(deletedVisible=false), so no re-read can prove it as planted; it is not required.",
}

// settleFollowed reports whether a read-back's settle record matches the pre-registered window,
// and returns the deadline when one applies.
func settleFollowed(settle *provider.SeedSettle, rec *provider.SeedSettleRecord) (time.Time, bool) {
	if settle == nil || rec == nil {
		return time.Time{}, settle == nil && rec == nil
	}
	start, err1 := time.Parse(time.RFC3339Nano, rec.StartedAt)
	deadline, err2 := time.Parse(time.RFC3339Nano, rec.Deadline)
	if err1 != nil || err2 != nil || rec.Window != *settle || rec.Rounds < 1 ||
		!deadline.Equal(start.Add(time.Duration(settle.WindowMillis)*time.Millisecond)) {
		return time.Time{}, false
	}
	return deadline, true
}

// checkReadBack is CheckSeed and CheckStability: only, when not nil, restricts the check to those
// item keys (the full ground truth is still used to resolve parents). hidden switches on the
// DeletedNotObservable behaviour (rule sets from rs-1.6.0).
func checkReadBack(gt *provider.GroundTruth, only map[string]bool, rb *provider.SeedReadBack, settle *provider.SeedSettle, tx readBackTexts, hidden bool) *SeedCheck {
	c := &SeedCheck{Compared: []string{}, Missing: []SeedIssue{}, Mismatched: []SeedIssue{}}
	reads := map[string]provider.SeedRead{} // key → read
	compared := map[string]bool{}
	var deadline time.Time
	followed := true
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
		deadline, followed = settleFollowed(settle, rb.Settle)
	}
	pidByKey := map[string]string{}
	for _, it := range gt.Items {
		pidByKey[it.Key] = it.ProviderID
	}
	var items []model.Item
	for _, it := range gt.Items {
		if only == nil || only[it.Key] {
			items = append(items, it)
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Key != items[j].Key {
			return items[i].Key < items[j].Key
		}
		return items[i].ProviderID < items[j].ProviderID
	})
	for _, it := range items {
		// A deleted item whose kind does not show deleted items cannot be proven by any read: it
		// is listed, not required, and any read recorded for it is ignored (rs-1.6.0 on).
		if hidden && DeletedNotObservable(gt, it) {
			c.NotObservable = append(c.NotObservable, SeedIssue{Key: it.Key, ProviderID: it.ProviderID, Explanation: tx.notObservable})
			continue
		}
		c.Items++
		miss := SeedIssue{Key: it.Key, ProviderID: it.ProviderID}
		r, ok := reads[it.Key]
		switch {
		case it.ProviderID == "":
			miss.Explanation = tx.noProviderID
		case rb == nil:
			miss.Explanation = tx.notRecorded
		case !followed:
			miss.Explanation = tx.settleNotFollowed
		case !ok || r.ProviderID != it.ProviderID:
			miss.Explanation = tx.notCovered
		case r.Round > 1 && !inWindow(r, settle, deadline):
			miss.Status, miss.RawRef = r.Status, r.CaptureRef
			miss.Explanation = tx.lateRound
		case !r.Found && settle != nil:
			miss.Status, miss.RawRef = r.Status, r.CaptureRef
			miss.Explanation = fmt.Sprintf(tx.notFoundInWindow, statusText(r.Status))
		case !r.Found:
			miss.Status, miss.RawRef = r.Status, r.CaptureRef
			miss.Explanation = fmt.Sprintf(tx.notFound, statusText(r.Status))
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
					Explanation: fmt.Sprintf(tx.mismatch, field)})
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

// inWindow reports whether a read made in a re-read round (Round > 1) is covered by the settle
// window: a window was pre-registered and the round started by its deadline.
func inWindow(r provider.SeedRead, settle *provider.SeedSettle, deadline time.Time) bool {
	if settle == nil {
		return false
	}
	at, err := time.Parse(time.RFC3339Nano, r.ReadAt)
	return err == nil && !at.After(deadline)
}

// StabilityCheck is the outcome of the stability re-read (PRD FR-SEED-05). Keys lists the items
// that had to be re-read: the item keys of the run's COMP-001 findings (not those reclassified as
// documented limitations), sorted. The embedded check says which of them still read back as
// planted; any that do not are labelled tenant-instability-suspected (Label) and make the run
// SEED_INCOMPLETE.
type StabilityCheck struct {
	SeedCheck
	Keys  []string `json:"keys"`
	Label string   `json:"label,omitempty"`
}

// Complete reports whether every item the collection missed read back as planted (nil: no
// stability check, which is not complete).
func (s *StabilityCheck) Complete() bool { return s != nil && s.SeedCheck.Complete() }

// IncompleteKeys returns the sorted keys labelled tenant-instability-suspected (nil-safe).
func (s *StabilityCheck) IncompleteKeys() []string {
	if s == nil {
		return nil
	}
	return s.SeedCheck.IncompleteKeys()
}

// VerifiedKeys returns the keys that read back as planted on the stability re-read, sorted.
func (s *StabilityCheck) VerifiedKeys() []string {
	if s == nil {
		return nil
	}
	bad := map[string]bool{}
	for _, k := range s.IncompleteKeys() {
		bad[k] = true
	}
	var out []string
	for _, k := range s.Keys {
		if !bad[k] {
			out = append(out, k)
		}
	}
	return out
}

func statusText(status int) string {
	if status == 0 {
		return ""
	}
	return fmt.Sprintf(" (HTTP %d)", status)
}
