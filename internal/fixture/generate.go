package fixture

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hassaankhalid225/evidence-mesh/internal/detrand"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
)

// maxGenerated bounds a single generator to keep seeding cost predictable.
const maxGenerated = 5000

// maxCapItems bounds one container of the caps generator. It is larger than maxGenerated because
// a probe must reach one item past a documented cap (Microsoft Graph's 5,000-message delta cap).
const maxCapItems = 10000

// capIDRE is the shape of a registry cap ID (internal/limits): lower-case words joined by '-'.
var capIDRE = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)+$`)

// Bounds of the sizes generator: the content of one item, and all content of one generator. The
// expanded set keeps every blob in memory and seeders upload each one.
const (
	maxSizedBytes = 64 << 20
	maxSizedTotal = 256 << 20
)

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
	if g.Sizes != nil {
		modes++
	}
	if g.Caps != nil {
		modes++
	}
	if modes != 1 {
		x.fail("%s: exactly one of count, pageEdges, corpus, sizes, caps must be set", where)
		return
	}

	switch {
	case g.Sizes != nil:
		x.emitSizes(where, g, rng)
	case g.Caps != nil:
		x.emitCaps(where, g, rng)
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

// emitCaps creates one container per offset holding cap+offset items (FIXTURE_LANGUAGE.md §5.1).
// Containers are keyed and named "<generator key>-n<count>", a name every provider accepts for a
// folder, label or channel.
func (x *expander) emitCaps(where string, g Generator, rng *detrand.Source) {
	c := g.Caps
	switch {
	case !capIDRE.MatchString(c.Cap):
		x.fail("%s: caps.cap %q must be a registry cap ID (lower-case words joined by '-')", where, c.Cap)
		return
	case c.Items < 1 || c.Items > maxCapItems:
		x.fail("%s: caps.items %d out of range [1,%d]", where, c.Items, maxCapItems)
		return
	case g.ContainerKind == "":
		x.fail("%s: caps needs containerKind", where)
		return
	case g.Container != "":
		x.fail("%s: caps creates its own containers; container must not be set", where)
		return
	case len(c.Offsets) == 0:
		x.fail("%s: caps needs at least one offset", where)
		return
	}
	seen := map[int]bool{}
	for _, off := range c.Offsets {
		n := c.Items + off
		switch {
		case seen[off]:
			x.fail("%s: duplicate offset %d", where, off)
			return
		case n < 0 || n > maxCapItems:
			x.fail("%s: container size %d (cap %d %+d) out of range [0,%d]", where, n, c.Items, off, maxCapItems)
			return
		}
		seen[off] = true
	}
	for _, off := range c.Offsets {
		n := c.Items + off
		ck := fmt.Sprintf("%s-n%d", g.Key, n)
		x.addContainer(Container{Key: ck, Kind: g.ContainerKind, Name: ck})
		x.emit(where, g, rng, ck, ck, n, nil)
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
		x.addItem(ItemDef{
			Key:       fmt.Sprintf("%s-%04d", prefix, i),
			Kind:      g.Kind,
			Container: container,
			Fields:    x.renderFields(g.Kind, g.Template, vars, rng),
		})
	}
}

// renderFields renders a template for kind. Typed fields from templates: ints and bools are
// parsed; lists are not supported in templates.
func (x *expander) renderFields(kind string, tpl map[string]string, vars map[string]string, rng *detrand.Source) map[string]any {
	fields := map[string]any{}
	for _, fname := range sortedKeys(tpl) {
		fields[fname] = render(tpl[fname], vars, rng)
	}
	spec, ok := x.cat[kind]
	if !ok {
		return fields
	}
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
	return fields
}

// emitSizes creates one item per offset whose content is exactly threshold+offset bytes. The
// threshold must be declared by the sized kind in the catalogue, so every size a fixture probes
// traces back to a cited provider document (model.SizeThreshold.Source).
func (x *expander) emitSizes(where string, g Generator, rng *detrand.Source) {
	sz := g.Sizes
	parent, ok := x.cat[g.Kind]
	if !ok {
		x.fail("%s: unknown kind %q", where, g.Kind)
		return
	}
	sizedKind := g.Kind
	if sz.Child != nil {
		if !contains(parent.ChildKinds, sz.Child.Kind) {
			x.fail("%s: sizes.child kind %q is not a child kind of %q", where, sz.Child.Kind, g.Kind)
			return
		}
		sizedKind = sz.Child.Kind
		if _, set := sz.Child.Template["content"]; set {
			x.fail("%s: sizes.child.template must not set content (the generator writes it)", where)
			return
		}
	}
	if _, set := g.Template["content"]; set {
		x.fail("%s: template must not set content (the generator writes it)", where)
		return
	}
	spec, ok := x.cat[sizedKind]
	if !ok {
		x.fail("%s: unknown kind %q", where, sizedKind)
		return
	}
	if _, ok := spec.Field("sha256"); !ok {
		x.fail("%s: kind %q has no content (sha256 field) to size", where, sizedKind)
		return
	}
	th, ok := spec.SizeThreshold(sz.Threshold)
	if !ok {
		declared := make([]string, 0, len(spec.SizeThresholds))
		for _, t := range spec.SizeThresholds {
			declared = append(declared, t.Name)
		}
		x.fail("%s: kind %q declares no size threshold %q (declared: %s)", where, sizedKind, sz.Threshold, strings.Join(declared, ", "))
		return
	}
	if len(sz.Offsets) == 0 {
		x.fail("%s: sizes needs at least one offset", where)
		return
	}
	seen := map[int]bool{}
	total := 0
	for _, off := range sz.Offsets {
		n := th.Bytes + off
		switch {
		case seen[off]:
			x.fail("%s: duplicate offset %d", where, off)
			return
		case n < 0 || n > maxSizedBytes:
			x.fail("%s: size %d (threshold %d %+d) out of range [0,%d]", where, n, th.Bytes, off, maxSizedBytes)
			return
		}
		seen[off] = true
		total += n
	}
	if total > maxSizedTotal {
		x.fail("%s: %d content bytes in total exceed %d", where, total, maxSizedTotal)
		return
	}
	for i, off := range sz.Offsets {
		n := th.Bytes + off
		vars := map[string]string{"index": fmt.Sprintf("%04d", i), "size": strconv.Itoa(n)}
		key := fmt.Sprintf("%s-%04d", g.Key, i)
		content := filler(n, x.set.Metadata.Name, x.set.Metadata.Version, strconv.FormatInt(x.set.Spec.Seed, 10), key)
		def := ItemDef{Key: key, Kind: g.Kind, Container: g.Container, Fields: x.renderFields(g.Kind, g.Template, vars, rng)}
		if sz.Child == nil {
			def.Fields["content"] = content
		} else {
			cf := x.renderFields(sz.Child.Kind, sz.Child.Template, vars, rng)
			cf["content"] = content
			def.Children = []ItemDef{{Key: "content", Kind: sz.Child.Kind, Fields: cf}}
		}
		x.addItem(def)
	}
}

// filler returns exactly n bytes of printable ASCII determined by parts: the lower-case hex of a
// SHA-256 chain seeded with the parts. It is plain text, so every provider stores it unchanged,
// and differs per item, so no two sized items share content.
func filler(n int, parts ...string) string {
	var b strings.Builder
	b.Grow(n)
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	for b.Len() < n {
		chunk := hex.EncodeToString(h[:])
		if rem := n - b.Len(); rem < len(chunk) {
			chunk = chunk[:rem]
		}
		b.WriteString(chunk)
		h = sha256.Sum256(h[:])
	}
	return b.String()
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
