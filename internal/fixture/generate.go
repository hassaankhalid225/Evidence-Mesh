package fixture

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/detrand"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
)

// maxGenerated bounds a single generator to keep seeding cost predictable.
const maxGenerated = 5000

// runGenerator expands one generator into ItemDefs (and containers for pageEdges) and feeds them
// through the same validation path as hand-written items.
func (x *expander) runGenerator(g Generator) {
	where := fmt.Sprintf("generator %q", g.Key)
	if !keyRE.MatchString(g.Key) {
		x.fail("%s: key must match %s", where, keyRE)
		return
	}
	if len(g.Template) == 0 {
		x.fail("%s: template is required", where)
		return
	}
	rng := detrand.NewFromStrings(x.set.Metadata.Name, x.set.Metadata.Version, strconv.FormatInt(x.set.Spec.Seed, 10), g.Key)

	modes := 0
	if g.Count > 0 {
		modes++
	}
	if g.PageEdges != nil {
		modes++
	}
	if g.Corpus != "" {
		modes++
	}
	if modes != 1 {
		x.fail("%s: exactly one of count, pageEdges, corpus must be set", where)
		return
	}

	switch {
	case g.PageEdges != nil:
		pe := g.PageEdges
		if pe.PageSize < 1 || g.ContainerKind == "" {
			x.fail("%s: pageEdges needs pageSize >= 1 and containerKind", where)
			return
		}
		var counts []int
		for _, off := range pe.Offsets {
			counts = append(counts, pe.PageSize+off)
		}
		if pe.ManyPages > 0 {
			counts = append(counts, pe.ManyPages*pe.PageSize+1)
		}
		for _, n := range counts {
			if n < 0 || n > maxGenerated {
				x.fail("%s: container size %d out of range [0,%d]", where, n, maxGenerated)
				return
			}
			ck := fmt.Sprintf("%s-n%d", g.Key, n)
			x.addContainer(Container{Key: ck, Kind: g.ContainerKind, Name: fmt.Sprintf("PageEdge n=%d (page %d)", n, pe.PageSize)})
			x.emit(where, g, rng, ck, ck, n, nil)
		}
	case g.Count > 0:
		if g.Count > maxGenerated {
			x.fail("%s: count %d exceeds %d", where, g.Count, maxGenerated)
			return
		}
		x.emit(where, g, rng, g.Container, g.Key, g.Count, nil)
	case g.Corpus == "unicode":
		x.emit(where, g, rng, g.Container, g.Key, len(unicodeCorpus), unicodeCorpus)
	case g.Corpus == "dst":
		x.emit(where, g, rng, g.Container, g.Key, len(dstCorpus), dstCorpus)
	default:
		x.fail("%s: unknown corpus %q (known: unicode, dst)", where, g.Corpus)
	}
}

// emit creates n items in container with keys "<prefix>-<nnnn>". corpus, if set, supplies
// {{unicode}} (and {{time}} for the dst corpus) per item.
func (x *expander) emit(where string, g Generator, rng *detrand.Source, container, prefix string, n int, corpus []string) {
	var base time.Time
	if g.BaseTime != "" {
		t, err := time.Parse(time.RFC3339Nano, g.BaseTime)
		if err != nil {
			x.fail("%s: baseTime: %v", where, err)
			return
		}
		base = t
	}
	for i := 0; i < n; i++ {
		vars := map[string]string{
			"index": fmt.Sprintf("%04d", i),
		}
		if !base.IsZero() {
			vars["time"] = model.FormatTime(base.Add(time.Duration(int64(i)*g.StepSeconds) * time.Second))
		}
		if corpus != nil {
			vars["unicode"] = corpus[i]
			if g.Corpus == "dst" {
				vars["time"] = corpus[i]
			}
		}
		fields := map[string]any{}
		for _, fname := range sortedKeys(g.Template) {
			fields[fname] = render(g.Template[fname], vars, rng)
		}
		// Typed fields from templates: ints and bools are parsed; lists are not supported in templates.
		if spec, ok := x.cat[g.Kind]; ok {
			for name, v := range fields {
				fs, known := spec.Field(name)
				if !known {
					continue
				}
				s := v.(string)
				switch fs.Type {
				case model.Int:
					if iv, err := strconv.Atoi(s); err == nil {
						fields[name] = iv
					}
				case model.Bool:
					if bv, err := strconv.ParseBool(s); err == nil {
						fields[name] = bv
					}
				}
			}
		}
		x.addItem(ItemDef{
			Key:       fmt.Sprintf("%s-%04d", prefix, i),
			Kind:      g.Kind,
			Container: container,
			Fields:    fields,
		})
	}
}

// render replaces placeholders. {{word}} and {{sentence}} draw from rng in left-to-right order.
func render(tpl string, vars map[string]string, rng *detrand.Source) string {
	var b strings.Builder
	for {
		i := strings.Index(tpl, "{{")
		if i < 0 {
			b.WriteString(tpl)
			return b.String()
		}
		j := strings.Index(tpl[i:], "}}")
		if j < 0 {
			b.WriteString(tpl)
			return b.String()
		}
		b.WriteString(tpl[:i])
		name := tpl[i+2 : i+j]
		switch name {
		case "word":
			b.WriteString(detrand.Pick(rng, words))
		case "sentence":
			n := 6 + rng.IntN(7)
			ws := make([]string, n)
			for k := range ws {
				ws[k] = detrand.Pick(rng, words)
			}
			s := strings.Join(ws, " ")
			b.WriteString(strings.ToUpper(s[:1]) + s[1:] + ".")
		default:
			if v, ok := vars[name]; ok {
				b.WriteString(v)
			} else {
				b.WriteString("{{" + name + "}}")
			}
		}
		tpl = tpl[i+j+2:]
	}
}

func sortedKeys(m map[string]string) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
