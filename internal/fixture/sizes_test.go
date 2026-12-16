package fixture_test

import (
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/m365"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

// sizedCatalogue is the simulator catalogue with small test thresholds: one on the attachment
// child kind and one on a document kind that carries its own content.
func sizedCatalogue() model.Catalogue {
	cat := sim.Catalogue()
	att := cat["mail.attachment"]
	att.SizeThresholds = []model.SizeThreshold{{Name: "inline", Bytes: 100, Source: "test"}}
	cat["mail.attachment"] = att
	doc := cat["file.document"]
	doc.SizeThresholds = []model.SizeThreshold{{Name: "simple-upload", Bytes: 64, Source: "test"}, {Name: "other", Bytes: 10, Source: "test"}}
	cat["file.document"] = doc
	return cat
}

func expandSized(t *testing.T, body string) (*fixture.Expanded, error) {
	t.Helper()
	s, err := fixture.Parse([]byte(doc(3, "1.0.0", body)))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return fixture.Expand(s, sizedCatalogue())
}

const sizesBody = `  generators:
    - key: att
      kind: mail.message
      container: inbox
      sizes:
        threshold: inline
        offsets: [-1, 0, 1]
        child: {kind: mail.attachment, template: {name: "blob-{{size}}.txt", contentType: text/plain}}
      template: {subject: "Attachment of {{size}} bytes", body: "{{sentence}}"}
    - key: doc
      kind: file.document
      container: shared
      sizes: {threshold: simple-upload, offsets: [-64, 0, 5]}
      template: {name: "doc-{{index}}-{{size}}.txt"}
`

func TestSizesGenerator(t *testing.T) {
	x, err := expandSized(t, sizesBody)
	if err != nil {
		t.Fatal(err)
	}
	// Attachments: one message per offset, each with one "content" child of exactly 100+offset bytes.
	for i, want := range []int{99, 100, 101} {
		it := itemByKey(t, x, "att-000"+strconv.Itoa(i))
		if len(it.Children) != 1 {
			t.Fatalf("%s: %d children", it.Key, len(it.Children))
		}
		c := it.Children[0]
		if c.Key != "content" || c.Kind != "mail.attachment" || c.Fields["size"] != strconv.Itoa(want) {
			t.Errorf("%s child %+v", it.Key, c)
		}
		blob, ok := x.Blobs[c.Fields["sha256"]]
		if !ok || len(blob) != want || sha(blob) != c.Fields["sha256"] {
			t.Errorf("%s: blob of %d bytes (present %v)", it.Key, len(blob), ok)
		}
		if c.Fields["name"] != "blob-"+strconv.Itoa(want)+".txt" || !strings.HasPrefix(it.Fields["subject"], "Attachment of "+strconv.Itoa(want)+" bytes [") {
			t.Errorf("%s: templates not rendered with {{size}}: %v / %v", it.Key, it.Fields, c.Fields)
		}
		for _, r := range blob {
			if !strings.ContainsRune("0123456789abcdef", r) {
				t.Fatalf("%s: filler is not lower-case hex", it.Key)
			}
		}
	}
	// Documents carry their own content; a zero-byte item is allowed.
	for i, want := range []int{0, 64, 69} {
		it := itemByKey(t, x, "doc-000"+strconv.Itoa(i))
		if it.Fields["size"] != strconv.Itoa(want) || len(x.Blobs[it.Fields["sha256"]]) != want {
			t.Errorf("%s: size %s, want %d", it.Key, it.Fields["size"], want)
		}
	}
	// No two items share content.
	if a, b := itemByKey(t, x, "doc-0001"), itemByKey(t, x, "att-0000"); a.Fields["sha256"] == b.Children[0].Fields["sha256"] {
		t.Error("shared content")
	}
	// Seeding plan: the sized child is created with its parent, content available to seeders.
	for _, st := range x.Steps {
		if st.Key == "att-0002" && (st.Action != "create" || len(st.Children) != 1 || st.Children[0].Fields["size"] != "101") {
			t.Errorf("step %+v", st)
		}
	}
}

// Expanding the same sizes generator twice gives identical bytes; changing the seed changes the
// content but not the sizes.
func TestSizesGeneratorDeterminism(t *testing.T) {
	a, err := expandSized(t, sizesBody)
	if err != nil {
		t.Fatal(err)
	}
	b, err := expandSized(t, sizesBody)
	if err != nil {
		t.Fatal(err)
	}
	if a.ExpectedHash != b.ExpectedHash || !reflect.DeepEqual(a.Items, b.Items) || !reflect.DeepEqual(a.Blobs, b.Blobs) || !reflect.DeepEqual(a.Steps, b.Steps) {
		t.Fatal("sizes generator is not deterministic")
	}
	s, err := fixture.Parse([]byte(doc(4, "1.0.0", sizesBody)))
	if err != nil {
		t.Fatal(err)
	}
	c, err := fixture.Expand(s, sizedCatalogue())
	if err != nil {
		t.Fatal(err)
	}
	ia, ic := itemByKey(t, a, "doc-0001"), itemByKey(t, c, "doc-0001")
	if ia.Fields["sha256"] == ic.Fields["sha256"] || ia.Fields["size"] != ic.Fields["size"] {
		t.Errorf("seed change: %v vs %v", ia.Fields, ic.Fields)
	}
}

func TestSizesGeneratorRejects(t *testing.T) {
	gen := func(sizes string, extra ...string) string {
		return "  generators:\n    - {key: g, kind: file.document, container: shared, sizes: " + sizes +
			", template: {name: \"n-{{index}}\"" + strings.Join(extra, "") + "}}\n"
	}
	cases := []struct{ name, body, want string }{
		{"threshold not declared", gen("{threshold: huge, offsets: [0]}"), `declares no size threshold "huge" (declared: simple-upload, other)`},
		{"no offsets", gen("{threshold: other, offsets: []}"), "at least one offset"},
		{"duplicate offset", gen("{threshold: other, offsets: [1, 1]}"), "duplicate offset 1"},
		{"negative size", gen("{threshold: other, offsets: [-11]}"), "size -1 (threshold 10 -11) out of range"},
		{"too large", gen("{threshold: other, offsets: [67108865]}"), "out of range"},
		{"too large in total", gen("{threshold: other, offsets: [67108000, 67107000, 67106000, 67105000, 67104000]}"), "in total exceed"},
		{"template sets content", gen("{threshold: other, offsets: [0]}", ", content: x"), "must not set content"},
		{"sizes with count", "  generators:\n    - {key: g, kind: file.document, container: shared, count: 2, sizes: {threshold: other, offsets: [0]}, template: {name: x}}\n", "exactly one of count, pageEdges, corpus, sizes"},
		{"kind without content", "  generators:\n    - {key: g, kind: chat.message, container: general, sizes: {threshold: x, offsets: [0]}, template: {text: x}}\n", `kind "chat.message" has no content`},
		{"child not a child kind", "  generators:\n    - {key: g, kind: chat.message, container: general, sizes: {threshold: inline, offsets: [0], child: {kind: mail.attachment}}, template: {text: x}}\n", "is not a child kind"},
		{"child template sets content", "  generators:\n    - {key: g, kind: mail.message, container: inbox, sizes: {threshold: inline, offsets: [0], child: {kind: mail.attachment, template: {name: a, content: x}}}, template: {subject: x}}\n", "sizes.child.template must not set content"},
		{"unknown kind", "  generators:\n    - {key: g, kind: nope, container: inbox, sizes: {threshold: inline, offsets: [0]}, template: {subject: x}}\n", `unknown kind "nope"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := expandSized(t, tc.body)
			if err == nil {
				t.Fatal("accepted")
			}
			if ps := problems(t, err); !strings.Contains(strings.Join(ps, "\n"), tc.want) {
				t.Errorf("problems %q do not mention %q", ps, tc.want)
			}
		})
	}
}

// The Microsoft 365 catalogue declares the single-request attachment threshold with its source,
// and the seeder's own limit is one byte below it, so a probe at offset -1 is seedable and one at
// 0 is refused before any request is made.
func TestSizesAgainstM365Threshold(t *testing.T) {
	cat := m365.Catalogue()
	th, ok := cat["mail.attachment"].SizeThreshold(m365.ThresholdSingleRequestUpload)
	if !ok || th.Bytes != m365.MaxAttachmentBytes+1 || th.Source != m365.DocAddAttachment || !strings.Contains(th.Note, "under 3 MB") {
		t.Fatalf("threshold %+v", th)
	}
	y := `apiVersion: evidencemesh.io/v1
kind: FixtureSet
metadata: {name: m365-sizes, version: 1.0.0, provider: m365, evidenceType: mail}
spec:
  seed: 1
  containers: [{key: inbox, kind: mail.folder}]
  generators:
    - key: att
      kind: mail.message
      container: inbox
      sizes:
        threshold: single-request-upload
        offsets: [-1, 0]
        child: {kind: mail.attachment, template: {name: "a-{{size}}.txt", contentType: text/plain}}
      template: {subject: "size {{size}}", body: b}
`
	s, err := fixture.Parse([]byte(y))
	if err != nil {
		t.Fatal(err)
	}
	x, err := fixture.Expand(s, cat)
	if err != nil {
		t.Fatal(err)
	}
	below, at := itemByKey(t, x, "att-0000"), itemByKey(t, x, "att-0001")
	if below.Children[0].Fields["size"] != strconv.Itoa(th.Bytes-1) || at.Children[0].Fields["size"] != strconv.Itoa(th.Bytes) {
		t.Fatalf("sizes %s / %s", below.Children[0].Fields["size"], at.Children[0].Fields["size"])
	}
	err = m365.Validate(x)
	if err == nil || !strings.Contains(err.Error(), `attachment "content" is 3145728 bytes`) || strings.Contains(err.Error(), "3145727 bytes") {
		t.Errorf("seeder validation: %v", err)
	}
}
