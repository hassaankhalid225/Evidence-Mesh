// Package faults implements the seeded defect suite (brief §13): it injects known defects into a
// clean collection — or into the HTTP transport of a collector — and measures whether the
// reconciliation engine detects each one with the expected rule.
//
// Two layers:
//   - Item defects mutate a copy of a clean canonical collection (fast, provider-neutral).
//   - Transport defects wrap the collector's http.RoundTripper and corrupt real responses, so the
//     collector's paging/retry code is exercised too.
//
// Control mutations change nothing of evidential meaning (e.g. CRLF vs LF in a normalised body).
// They must produce no findings; they measure false alarms.
//
// All randomness comes from detrand, seeded per (defect, trial), so results are reproducible.
package faults

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/detrand"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// Subject identifies what a defect touched, so detection can be attributed precisely.
type Subject struct {
	Container string `json:"container,omitempty"`
	Key       string `json:"key,omitempty"`
	ChildKey  string `json:"childKey,omitempty"`
}

// Injection is one applied defect.
type Injection struct {
	Defect   string    `json:"defect"`
	Subjects []Subject `json:"subjects"`
	Note     string    `json:"note,omitempty"`
}

// ItemDefect mutates a collection in place. It returns ok=false when the collection has nothing
// suitable (e.g. no edited items); such defects are skipped, not counted.
type ItemDefect struct {
	ID          string
	Description string
	// ExpectRules lists rule IDs any of which counts as detection. Empty for controls.
	ExpectRules []string
	Control     bool
	Apply       func(col *provider.Collection, gt *provider.GroundTruth, rng *detrand.Source) (Injection, bool)
}

// view joins collected items with their fixture keys (via provider ID) for targeting.
type view struct {
	col *provider.Collection
	gt  *provider.GroundTruth
	key map[string]string     // provider ID → key
	exp map[string]model.Item // key → expected item
}

func newView(col *provider.Collection, gt *provider.GroundTruth) *view {
	v := &view{col: col, gt: gt, key: map[string]string{}, exp: map[string]model.Item{}}
	for _, it := range gt.Items {
		v.key[it.ProviderID] = it.Key
		v.exp[it.Key] = it
	}
	return v
}

// pick returns the index of a pseudo-random collected item satisfying pred (or -1).
func (v *view) pick(rng *detrand.Source, pred func(c model.Item, e model.Item) bool) int {
	var idx []int
	for i, c := range v.col.Items {
		k, ok := v.key[c.ProviderID]
		if !ok {
			continue
		}
		if pred(c, v.exp[k]) {
			idx = append(idx, i)
		}
	}
	if len(idx) == 0 {
		return -1
	}
	return idx[rng.IntN(len(idx))]
}

func (v *view) subj(i int) Subject {
	c := v.col.Items[i]
	return Subject{Container: c.Container, Key: v.key[c.ProviderID]}
}

func anyItem(model.Item, model.Item) bool { return true }

func kindHasField(gt *provider.GroundTruth, kind, field string) bool {
	_, ok := gt.Cat[kind].Field(field)
	return ok
}

// ItemDefects is the catalogue of item-level defects and controls.
func ItemDefects() []ItemDefect {
	return []ItemDefect{
		{ID: "drop-item", Description: "Remove one collected item", ExpectRules: []string{"COMP-001"},
			Apply: func(col *provider.Collection, gt *provider.GroundTruth, rng *detrand.Source) (Injection, bool) {
				v := newView(col, gt)
				i := v.pick(rng, anyItem)
				if i < 0 {
					return Injection{}, false
				}
				s := v.subj(i)
				col.Items = append(col.Items[:i], col.Items[i+1:]...)
				return Injection{Subjects: []Subject{s}}, true
			}},
		{ID: "drop-every-nth", Description: "Remove every 7th collected item", ExpectRules: []string{"COMP-001"},
			Apply: func(col *provider.Collection, gt *provider.GroundTruth, rng *detrand.Source) (Injection, bool) {
				v := newView(col, gt)
				var keep []model.Item
				var subs []Subject
				off := rng.IntN(7)
				for i, c := range col.Items {
					if (i+off)%7 == 6 {
						subs = append(subs, v.subj(i))
						continue
					}
					keep = append(keep, c)
				}
				if len(subs) == 0 {
					return Injection{}, false
				}
				col.Items = keep
				return Injection{Subjects: subs}, true
			}},
		{ID: "drop-page-tail", Description: "Remove the last item of every full page in one container (off-by-one paging)", ExpectRules: []string{"COMP-001", "COMP-005"},
			Apply: func(col *provider.Collection, gt *provider.GroundTruth, rng *detrand.Source) (Injection, bool) {
				v := newView(col, gt)
				p := col.PageSize
				byC := map[string]int{}
				for _, c := range col.Items {
					byC[c.Container]++
				}
				var cands []string
				for c, n := range byC {
					if n >= 2*p {
						cands = append(cands, c)
					}
				}
				sort.Strings(cands)
				if len(cands) == 0 {
					return Injection{}, false
				}
				target := cands[rng.IntN(len(cands))]
				var keep []model.Item
				var subs []Subject
				for i, c := range col.Items {
					if c.Container == target && c.Position%p == p-1 && c.Position < (byC[target]/p)*p {
						subs = append(subs, v.subj(i))
						continue
					}
					keep = append(keep, c)
				}
				col.Items = keep
				return Injection{Subjects: subs, Note: "container " + target}, true
			}},
		{ID: "duplicate-item", Description: "Return one item twice", ExpectRules: []string{"COMP-003"},
			Apply: func(col *provider.Collection, gt *provider.GroundTruth, rng *detrand.Source) (Injection, bool) {
				v := newView(col, gt)
				i := v.pick(rng, func(c, _ model.Item) bool { return !c.Deleted })
				if i < 0 {
					return Injection{}, false
				}
				col.Items = append(col.Items, cloneItem(col.Items[i]))
				return Injection{Subjects: []Subject{v.subj(i)}}, true
			}},
		{ID: "alter-marker-field", Description: "Change the text of the marker-bearing field (subject/text/name)", ExpectRules: []string{"MEAN-001"},
			Apply: alterField(func(gt *provider.GroundTruth, kind string) string { return gt.Cat[kind].MarkerField() }, func(s string) string {
				return strings.Replace(s, " [EM1-", " (edited) [EM1-", 1)
			})},
		{ID: "alter-body-words", Description: "Change words in a mail body", ExpectRules: []string{"MEAN-001"},
			Apply: alterField(func(*provider.GroundTruth, string) string { return "body" }, func(s string) string { return s + " Amended." })},
		{ID: "truncate-body", Description: "Truncate a mail body to half its length", ExpectRules: []string{"MEAN-001"},
			Apply: alterFieldIf(func(*provider.GroundTruth, string) string { return "body" }, func(s string) bool { return len(s) >= 8 },
				func(s string) string { return s[:len(s)/2] })},
		{ID: "flatten-edit-flag", Description: "Report an edited item as never edited", ExpectRules: []string{"MEAN-002"},
			Apply: func(col *provider.Collection, gt *provider.GroundTruth, rng *detrand.Source) (Injection, bool) {
				v := newView(col, gt)
				i := v.pick(rng, func(c, e model.Item) bool { return e.Edited && gt.Cat[e.Kind].Observability.EditFlag })
				if i < 0 {
					return Injection{}, false
				}
				col.Items[i].Edited = false
				return Injection{Subjects: []Subject{v.subj(i)}}, true
			}},
		{ID: "drop-edit-history", Description: "Remove prior versions (edit history) of an edited item", ExpectRules: []string{"MEAN-002"},
			Apply: func(col *provider.Collection, gt *provider.GroundTruth, rng *detrand.Source) (Injection, bool) {
				v := newView(col, gt)
				i := v.pick(rng, func(c, e model.Item) bool {
					return len(e.History) > 0 && gt.Cat[e.Kind].Observability.EditHistory && col.Recipe.IncludeHistory
				})
				if i < 0 {
					return Injection{}, false
				}
				col.Items[i].History = nil
				return Injection{Subjects: []Subject{v.subj(i)}}, true
			}},
		{ID: "undelete", Description: "Report a deleted item as live", ExpectRules: []string{"MEAN-003"},
			Apply: func(col *provider.Collection, gt *provider.GroundTruth, rng *detrand.Source) (Injection, bool) {
				v := newView(col, gt)
				i := v.pick(rng, func(c, _ model.Item) bool { return c.Deleted })
				if i < 0 {
					return Injection{}, false
				}
				col.Items[i].Deleted = false
				return Injection{Subjects: []Subject{v.subj(i)}}, true
			}},
		{ID: "drop-child", Description: "Remove one attachment, version or reaction", ExpectRules: []string{"COMP-004"},
			Apply: func(col *provider.Collection, gt *provider.GroundTruth, rng *detrand.Source) (Injection, bool) {
				v := newView(col, gt)
				i := v.pick(rng, func(c, e model.Item) bool { return len(c.Children) > 0 && len(e.Children) > 0 })
				if i < 0 {
					return Injection{}, false
				}
				c := &col.Items[i]
				j := rng.IntN(len(c.Children))
				ck := childKey(v.exp[v.key[c.ProviderID]], c.Children[j])
				c.Children = append(c.Children[:j:j], c.Children[j+1:]...)
				s := v.subj(i)
				s.ChildKey = ck
				return Injection{Subjects: []Subject{s}}, true
			}},
		{ID: "corrupt-child-content", Description: "Change the content hash of an attachment or version", ExpectRules: []string{"MEAN-004", "COMP-004"},
			Apply: func(col *provider.Collection, gt *provider.GroundTruth, rng *detrand.Source) (Injection, bool) {
				v := newView(col, gt)
				i := v.pick(rng, func(c, e model.Item) bool {
					for _, ch := range c.Children {
						if ch.Fields["sha256"] != "" {
							return len(e.Children) > 0
						}
					}
					return false
				})
				if i < 0 {
					return Injection{}, false
				}
				c := &col.Items[i]
				var js []int
				for j, ch := range c.Children {
					if ch.Fields["sha256"] != "" {
						js = append(js, j)
					}
				}
				j := js[rng.IntN(len(js))]
				ck := childKey(v.exp[v.key[c.ProviderID]], c.Children[j])
				c.Children[j].Fields = copyMap(c.Children[j].Fields)
				c.Children[j].Fields["sha256"] = strings.Repeat("0", 64)
				s := v.subj(i)
				s.ChildKey = ck
				return Injection{Subjects: []Subject{s}}, true
			}},
		{ID: "shift-timezone", Description: "Render a sender timestamp one hour off (offset bug)", ExpectRules: []string{"TIME-001"},
			Apply: alterField(func(*provider.GroundTruth, string) string { return "sentAt" }, func(s string) string {
				t, err := time.Parse(time.RFC3339Nano, s)
				if err != nil {
					return s
				}
				return model.FormatTime(t.Add(time.Hour))
			})},
		{ID: "truncate-precision", Description: "Truncate a millisecond timestamp to whole seconds", ExpectRules: []string{"TIME-002"},
			Apply: alterFieldIf(func(*provider.GroundTruth, string) string { return "sentAt" }, func(s string) bool {
				t, err := time.Parse(time.RFC3339Nano, s)
				return err == nil && t.Nanosecond() != 0
			}, func(s string) string {
				t, _ := time.Parse(time.RFC3339Nano, s)
				return model.FormatTime(t.Truncate(time.Second))
			})},
		{ID: "alter-captured", Description: "Change a server-assigned value captured at seed time", ExpectRules: []string{"CAPT-001"},
			Apply: func(col *provider.Collection, gt *provider.GroundTruth, rng *detrand.Source) (Injection, bool) {
				v := newView(col, gt)
				i := v.pick(rng, func(c, e model.Item) bool { return capturedField(gt, e) != "" })
				if i < 0 {
					return Injection{}, false
				}
				c := &col.Items[i]
				f := capturedField(gt, v.exp[v.key[c.ProviderID]])
				c.Fields = copyMap(c.Fields)
				if t, err := time.Parse(time.RFC3339Nano, c.Fields[f]); err == nil {
					c.Fields[f] = model.FormatTime(t.Add(7 * time.Second)) // realistic: server re-stamps
				} else {
					c.Fields[f] += "-reissued"
				}
				return Injection{Subjects: []Subject{v.subj(i)}, Note: f}, true
			}},
		{ID: "change-provider-id", Description: "Return an item under a different provider ID", ExpectRules: []string{"ID-001"},
			Apply: func(col *provider.Collection, gt *provider.GroundTruth, rng *detrand.Source) (Injection, bool) {
				v := newView(col, gt)
				i := v.pick(rng, func(c, _ model.Item) bool { return c.Marker != "" })
				if i < 0 {
					return Injection{}, false
				}
				s := v.subj(i)
				col.Items[i].ProviderID += "-v2"
				return Injection{Subjects: []Subject{s}}, true
			}},
		{ID: "wrong-container", Description: "Report an item in a different container", ExpectRules: []string{"MEAN-005"},
			Apply: func(col *provider.Collection, gt *provider.GroundTruth, rng *detrand.Source) (Injection, bool) {
				v := newView(col, gt)
				i := v.pick(rng, anyItem)
				if i < 0 || len(gt.ContainerIDs) < 2 {
					return Injection{}, false
				}
				s := v.subj(i)
				var others []string
				for k := range gt.ContainerIDs {
					if k != col.Items[i].Container {
						others = append(others, k)
					}
				}
				sort.Strings(others)
				col.Items[i].Container = others[rng.IntN(len(others))]
				return Injection{Subjects: []Subject{s}}, true
			}},
		{ID: "orphan-reply", Description: "Drop the parent link of a threaded reply", ExpectRules: []string{"MEAN-006"},
			Apply: func(col *provider.Collection, gt *provider.GroundTruth, rng *detrand.Source) (Injection, bool) {
				v := newView(col, gt)
				i := v.pick(rng, func(c, e model.Item) bool { return e.Parent != "" })
				if i < 0 {
					return Injection{}, false
				}
				col.Items[i].Parent = ""
				return Injection{Subjects: []Subject{v.subj(i)}}, true
			}},
		{ID: "inject-foreign-item", Description: "Add an item that was never seeded", ExpectRules: []string{"COMP-002"},
			Apply: func(col *provider.Collection, gt *provider.GroundTruth, rng *detrand.Source) (Injection, bool) {
				if len(col.Items) == 0 {
					return Injection{}, false
				}
				src := cloneItem(col.Items[rng.IntN(len(col.Items))])
				src.ProviderID = "foreign_" + strconv.Itoa(rng.IntN(1_000_000))
				src.Marker = ""
				col.Items = append(col.Items, src)
				return Injection{Subjects: []Subject{{Container: src.Container}}}, true
			}},
		{ID: "drop-field", Description: "Remove a compared field from an item", ExpectRules: []string{"FIELD-001"},
			Apply: func(col *provider.Collection, gt *provider.GroundTruth, rng *detrand.Source) (Injection, bool) {
				v := newView(col, gt)
				i := v.pick(rng, func(c, e model.Item) bool {
					return kindHasField(gt, e.Kind, "author") || kindHasField(gt, e.Kind, "from")
				})
				if i < 0 {
					return Injection{}, false
				}
				c := &col.Items[i]
				c.Fields = copyMap(c.Fields)
				delete(c.Fields, "author")
				delete(c.Fields, "from")
				return Injection{Subjects: []Subject{v.subj(i)}}, true
			}},
		{ID: "reorder-ordered", Description: "Swap two items of an ordered kind", ExpectRules: []string{"ORDER-001"},
			Apply: func(col *provider.Collection, gt *provider.GroundTruth, rng *detrand.Source) (Injection, bool) {
				v := newView(col, gt)
				i := v.pick(rng, func(c, e model.Item) bool { return gt.Cat[e.Kind].Ordered && c.Position > 0 })
				if i < 0 {
					return Injection{}, false
				}
				for j := range col.Items {
					if col.Items[j].Container == col.Items[i].Container && col.Items[j].Position == col.Items[i].Position-1 {
						col.Items[i].Position, col.Items[j].Position = col.Items[j].Position, col.Items[i].Position
						return Injection{Subjects: []Subject{{Container: col.Items[i].Container}}}, true
					}
				}
				return Injection{}, false
			}},

		// ---- Controls: must NOT produce findings ----
		{ID: "control-crlf-body", Description: "Line endings of a normalised body changed (CRLF↔LF)", Control: true,
			Apply: alterFieldIf(func(*provider.GroundTruth, string) string { return "body" }, func(s string) bool { return s != "" },
				func(s string) string {
					if strings.Contains(s, "\r\n") {
						return strings.ReplaceAll(s, "\r\n", "\n")
					}
					return strings.ReplaceAll(s, "\n", "\r\n") + "\r\n"
				})},
		{ID: "control-reorder-unordered", Description: "Reverse the order of an unordered kind's items", Control: true,
			Apply: func(col *provider.Collection, gt *provider.GroundTruth, _ *detrand.Source) (Injection, bool) {
				changed := false
				for i := range col.Items {
					if !gt.Cat[col.Items[i].Kind].Ordered {
						col.Items[i].Position = len(col.Items) - col.Items[i].Position
						changed = true
					}
				}
				for i, j := 0, len(col.Items)-1; i < j; i, j = i+1, j-1 {
					col.Items[i], col.Items[j] = col.Items[j], col.Items[i]
				}
				return Injection{}, changed
			}},
		{ID: "control-extra-unknown-field", Description: "Provider adds an unrelated new field to items", Control: true,
			Apply: func(col *provider.Collection, _ *provider.GroundTruth, _ *detrand.Source) (Injection, bool) {
				for i := range col.Items {
					col.Items[i].Fields = copyMap(col.Items[i].Fields)
					col.Items[i].Fields["x-new-field"] = "1"
				}
				return Injection{}, len(col.Items) > 0
			}},
	}
}

func capturedField(gt *provider.GroundTruth, e model.Item) string {
	for _, fs := range gt.Cat[e.Kind].Fields {
		if fs.Mode == model.Captured && e.Fields[fs.Name] != "" {
			return fs.Name
		}
	}
	return ""
}

func alterField(field func(*provider.GroundTruth, string) string, f func(string) string) func(*provider.Collection, *provider.GroundTruth, *detrand.Source) (Injection, bool) {
	return alterFieldIf(field, func(string) bool { return true }, f)
}

func alterFieldIf(field func(*provider.GroundTruth, string) string, ok func(string) bool, f func(string) string) func(*provider.Collection, *provider.GroundTruth, *detrand.Source) (Injection, bool) {
	return func(col *provider.Collection, gt *provider.GroundTruth, rng *detrand.Source) (Injection, bool) {
		v := newView(col, gt)
		i := v.pick(rng, func(c, e model.Item) bool {
			name := field(gt, e.Kind)
			if name == "" {
				return false
			}
			fs, known := gt.Cat[e.Kind].Field(name)
			if !known || fs.Mode == model.Ignore || fs.Mode == model.Presence {
				return false
			}
			w, has := e.Fields[name]
			g := c.Fields[name]
			return has && w == g && ok(g) && f(g) != g
		})
		if i < 0 {
			return Injection{}, false
		}
		c := &col.Items[i]
		name := field(gt, v.exp[v.key[c.ProviderID]].Kind)
		c.Fields = copyMap(c.Fields)
		c.Fields[name] = f(c.Fields[name])
		return Injection{Subjects: []Subject{v.subj(i)}, Note: name}, true
	}
}

// childKey finds the fixture key of a collected child by provider ID or identity field.
func childKey(exp model.Item, c model.Item) string {
	for _, ec := range exp.Children {
		if ec.ProviderID != "" && ec.ProviderID == c.ProviderID {
			return ec.Key
		}
	}
	return ""
}

func copyMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func cloneItem(it model.Item) model.Item {
	b, err := json.Marshal(it)
	if err != nil {
		panic(fmt.Sprintf("faults: clone: %v", err))
	}
	var out model.Item
	if err := json.Unmarshal(b, &out); err != nil {
		panic(fmt.Sprintf("faults: clone: %v", err))
	}
	return out
}

// CloneCollection deep-copies a collection so defects never touch the clean original.
func CloneCollection(c *provider.Collection) *provider.Collection {
	b, err := json.Marshal(c)
	if err != nil {
		panic(fmt.Sprintf("faults: clone: %v", err))
	}
	var out provider.Collection
	if err := json.Unmarshal(b, &out); err != nil {
		panic(fmt.Sprintf("faults: clone: %v", err))
	}
	return &out
}
