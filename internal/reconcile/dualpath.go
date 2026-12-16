package reconcile

import (
	"fmt"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// Dual official-path reconciliation (PRD F-REC-04, FR-REC-05; ADR-0017; rule sets with DualPath,
// from rs-1.5.0).
//
// One run collects the same containers through two official paths: path A (the plan's recipe,
// col) and path B (plan.pathB, col.PathB). Each path is reconciled against the same ground truth
// by the same rules, and its findings are tagged with its path. The two paths are then compared
// with each other:
//
//   - XPATH-001: an item (or child object) in scope is returned by one path and not by the other,
//     unless the path that misses it has the miss covered by a documented known limitation (its
//     COMP-001 or COMP-004 finding is classed expected);
//   - XPATH-002: an item (or child) returned by both paths has different canonical values for a
//     field the catalogue compares (mode not ignore), set on at least one path.
//
// Cross-path findings carry no path and link no request rows (the rows are per collection); their
// rawRef is the capture of the observation they cite (the item returned, or path B's item).
//
// The verdict is the worst, in the order FAIL, INCONCLUSIVE, WARN, PASS, of each path's verdict
// (the policy over its own findings) and the cross-path verdict (the policy over the XPATH
// findings, with degraded transport on either path counting as degraded). SEED_INCOMPLETE from
// the shared seed check or stability re-read takes precedence for the run and for each path.

// reconcileDual reconciles a dual-path collection (col.PathB set) under rs.
func reconcileDual(rs RuleSet, gt *provider.GroundTruth, col *provider.Collection, opts Options) *Result {
	a := newEngine(rs, gt, col, opts)
	a.run()
	a.finish()
	// The raw-schema baseline (STRUCT-001) is a fingerprint of path A's responses; path B is not
	// compared with it.
	optsB := opts
	optsB.BaselineSchema, optsB.CurrentSchema, optsB.CurrentSchemaSources = nil, nil, nil
	b := newEngine(rs, gt, col.PathB, optsB)
	b.run()
	b.finish()
	for i := range a.findings {
		a.findings[i].Path = PathA
	}
	for i := range b.findings {
		b.findings[i].Path = PathB
	}
	x, sum := crossPath(rs, gt, opts, a, b)
	degraded := hasTransport(a.findings) || hasTransport(b.findings)
	sum.Verdict = verdictOf(x.findings, degraded)

	all := make([]Finding, 0, len(a.findings)+len(b.findings)+len(x.findings))
	all = append(append(append(all, a.findings...), b.findings...), x.findings...)
	sortFindings(all)
	stats := a.stats
	stats.FindingsByRule = countByRule(all)
	paths := []PathResult{
		{Path: PathA, Recipe: col.Recipe.Name, Method: col.Recipe.Method, Verdict: verdictOf(a.findings, false), Stats: a.stats},
		{Path: PathB, Recipe: col.PathB.Recipe.Name, Method: col.PathB.Recipe.Method, Verdict: verdictOf(b.findings, false), Stats: b.stats},
	}
	res := &Result{RuleSet: rs.ID, Verdict: worstVerdict(paths[0].Verdict, paths[1].Verdict, sum.Verdict),
		Stats: stats, Findings: all, Paths: paths, CrossPath: sum}
	// One seed verification and one stability re-read serve both paths: they check the tenant.
	// The stability keys are the COMP-001 items of either path.
	a.checkSeedAndStability(res)
	if res.Verdict == SeedIncomplete {
		for i := range res.Paths {
			res.Paths[i].Verdict = SeedIncomplete
		}
		res.CrossPath.Verdict = SeedIncomplete
	}
	return res
}

// PathsSummary states a dual-path result in one line (for terminals): each path's recipe, method
// and verdict, and the comparison. Empty for a single-path result.
func PathsSummary(r *Result) string {
	if r == nil || len(r.Paths) == 0 || r.CrossPath == nil {
		return ""
	}
	var parts []string
	for _, p := range r.Paths {
		parts = append(parts, fmt.Sprintf("path %s %s (%s): %s", p.Path, p.Recipe, p.Method, p.Verdict))
	}
	x := r.CrossPath
	return fmt.Sprintf("%s; paths compared: %d of %d items in scope returned by both, %d only by A, %d only by B, %d disagreement(s): %s",
		strings.Join(parts, "; "), x.InBoth, x.ItemsCompared, x.OnlyA, x.OnlyB, x.Disagreements, x.Verdict)
}

// verdictRank orders the conclusive and inconclusive verdicts for combining paths: a conclusive
// FAIL on one path is not hidden by degraded transport (INCONCLUSIVE) on the other.
var verdictRank = map[Verdict]int{Pass: 0, Warn: 1, Inconclusive: 2, Fail: 3}

func worstVerdict(vs ...Verdict) Verdict {
	w := Pass
	for _, v := range vs {
		if verdictRank[v] > verdictRank[w] {
			w = v
		}
	}
	return w
}

func hasTransport(fs []Finding) bool {
	for _, f := range fs {
		if f.Class == Transport {
			return true
		}
	}
	return false
}

// crossPath compares the two finished path engines a and b and returns an engine holding the
// cross-path findings (limitations applied) and the comparison summary.
func crossPath(rs RuleSet, gt *provider.GroundTruth, opts Options, a, b *engine) (*engine, *CrossPathSummary) {
	x := newEngine(rs, gt, nil, opts)
	sum := &CrossPathSummary{}
	nameA := pathName(PathA, a.col.Recipe)
	nameB := pathName(PathB, b.col.Recipe)
	for _, exp := range gt.Items {
		if !a.inScope(exp.Container) {
			continue
		}
		sum.ItemsCompared++
		ga, inA := a.matched[exp.Key]
		gb, inB := b.matched[exp.Key]
		switch {
		case inA && inB:
			sum.InBoth++
		case inA:
			sum.OnlyA++
		case inB:
			sum.OnlyB++
		}
		if inA != inB {
			missing, got, has, lacks := b, ga, nameA, nameB
			if inB {
				missing, got, has, lacks = a, gb, nameB, nameA
			}
			if !missing.coveredMiss("COMP-001", exp.Key, "") {
				x.add(Finding{Rule: "XPATH-001", Container: exp.Container, Key: exp.Key, ProviderID: exp.ProviderID, RawRef: got.RawRef,
					Expected: presence(inA), Observed: presence(inB),
					Explanation: fmt.Sprintf("%s returned %s %q; %s did not.", has, exp.Kind, exp.Key, lacks)})
			}
			continue
		}
		if !inA {
			continue
		}
		spec := gt.Cat[exp.Kind]
		base := Finding{Container: exp.Container, Key: exp.Key, ProviderID: gb.ProviderID, RawRef: gb.RawRef}
		x.compareValues(sum, base, spec, func(fs model.FieldSpec) model.ExpectMode { return a.mode(exp, fs) }, ga.Fields, gb.Fields, nameA, nameB)
		for _, wc := range exp.Children {
			ca, cinA := a.matchedChild[exp.Key][wc.Key]
			cb, cinB := b.matchedChild[exp.Key][wc.Key]
			if !a.expectPresent(exp) {
				continue // children are compared only for items expected present
			}
			sum.ChildrenCompared++
			if cinA != cinB {
				missing, got, has, lacks := b, ca, nameA, nameB
				if cinB {
					missing, got, has, lacks = a, cb, nameB, nameA
				}
				if !missing.coveredMiss("COMP-004", exp.Key, wc.Key) {
					f := base
					f.ChildKey, f.Rule, f.RawRef = wc.Key, "XPATH-001", got.RawRef
					if f.RawRef == "" {
						f.RawRef = gb.RawRef
						if cinA {
							f.RawRef = ga.RawRef
						}
					}
					f.Expected, f.Observed = presence(cinA), presence(cinB)
					f.Explanation = fmt.Sprintf("%s returned %s %q of item %q; %s did not.", has, wc.Kind, wc.Key, exp.Key, lacks)
					x.add(f)
				}
				continue
			}
			if !cinA {
				continue
			}
			cbase := base
			cbase.ChildKey = wc.Key
			x.compareValues(sum, cbase, gt.Cat[wc.Kind], func(fs model.FieldSpec) model.ExpectMode { return fs.Mode }, ca.Fields, cb.Fields, nameA, nameB)
		}
	}
	x.applyLimitations()
	for _, f := range x.findings {
		if f.Class != Expected {
			sum.Disagreements++
		}
	}
	if x.findings == nil {
		x.findings = []Finding{}
	}
	return x, sum
}

// compareValues adds an XPATH-002 finding for every field of spec (mode from modeOf, not ignore)
// whose canonical value differs between path A (fa) and path B (fb), or is set on one path only.
func (e *engine) compareValues(sum *CrossPathSummary, base Finding, spec model.KindSpec, modeOf func(model.FieldSpec) model.ExpectMode,
	fa, fb map[string]string, nameA, nameB string) {
	for _, fs := range spec.Fields {
		if modeOf(fs) == model.Ignore {
			continue
		}
		va, okA := fa[fs.Name]
		vb, okB := fb[fs.Name]
		if !okA && !okB {
			continue
		}
		sum.ValuesCompared++
		if okA == okB && va == vb {
			continue
		}
		f := base
		f.Rule, f.Field, f.Expected, f.Observed = "XPATH-002", fs.Name, valueOrAbsent(va, okA), valueOrAbsent(vb, okB)
		subject := fmt.Sprintf("item %q", base.Key)
		if base.ChildKey != "" {
			subject = fmt.Sprintf("child %q of item %q", base.ChildKey, base.Key)
		}
		f.Explanation = fmt.Sprintf("Field %q of %s differs between %s (value shown as expected) and %s (value shown as observed).", fs.Name, subject, nameA, nameB)
		e.add(f)
	}
}

// coveredMiss reports whether the finished engine e has the absence of key (or of its child
// childKey) as a finding of rule classed expected: a documented known limitation covers it.
func (e *engine) coveredMiss(rule, key, childKey string) bool {
	for _, f := range e.findings {
		if f.Rule == rule && f.Key == key && f.ChildKey == childKey && f.Class == Expected {
			return true
		}
	}
	return false
}

func pathName(path string, r provider.Recipe) string {
	return fmt.Sprintf("path %s (%s, method %s)", path, r.Name, r.Method)
}

func presence(returned bool) string {
	if returned {
		return "returned"
	}
	return "not returned"
}

func valueOrAbsent(v string, ok bool) string {
	if !ok {
		return "(absent)"
	}
	return clip(v)
}
