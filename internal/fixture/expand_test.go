package fixture_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"testing/quick"

	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/model"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

// doc builds a fixture set with the given spec body (indented two spaces under "spec:").
func doc(seed int64, version, body string) string {
	return fmt.Sprintf(`apiVersion: evidencemesh.io/v1
kind: FixtureSet
metadata: {name: unit-set, version: %s, provider: sim, evidenceType: mixed}
spec:
  seed: %d
  containers:
    - {key: general, kind: chat.channel}
    - {key: inbox, kind: mail.folder}
    - {key: archive, kind: mail.folder}
    - {key: shared, kind: file.folder}
%s`, version, seed, body)
}

func expandYAML(t *testing.T, y string) (*fixture.Expanded, error) {
	t.Helper()
	s, err := fixture.Parse([]byte(y))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return fixture.Expand(s, sim.Catalogue())
}

func mustExpand(t *testing.T, body string) *fixture.Expanded {
	t.Helper()
	x, err := expandYAML(t, doc(1, "1.0.0", body))
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func problems(t *testing.T, err error) []string {
	t.Helper()
	var ve *fixture.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("want *ValidationError, got %v", err)
	}
	return ve.Problems
}

func itemByKey(t *testing.T, x *fixture.Expanded, key string) model.Item {
	t.Helper()
	for _, it := range x.Items {
		if it.Key == key {
			return it
		}
	}
	t.Fatalf("no item %q", key)
	return model.Item{}
}

func actions(x *fixture.Expanded) []string {
	var out []string
	for _, s := range x.Steps {
		out = append(out, s.Action)
	}
	return out
}

func sha(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func TestValidationCollectsAllProblems(t *testing.T) {
	y := `apiVersion: evidencemesh.io/v0
kind: Fixture
metadata: {name: Bad_Name, version: "1.0", provider: "", evidenceType: chat}
spec:
  seed: 1
  containers:
    - {key: general, kind: chat.channel}
    - {key: general, kind: chat.channel}
    - {key: weird, kind: chat.galaxy}
    - {key: Bad, kind: chat.channel}
  items:
    - {key: a, kind: chat.message, container: general, fields: {text: hi, colour: red}}
    - {key: b, kind: chat.message, container: general, fields: {text: hi, postedAt: "2026-01-01T00:00:00Z"}}
    - {key: c, kind: chat.blog, container: general}
    - {key: d, kind: mail.message, container: general, fields: {subject: s}, lifecycle: [{op: edit, fields: {subject: t}}]}
    - {key: e, kind: chat.message, container: nowhere}
    - {key: f, kind: chat.message, container: general, fields: {text: one}}
    - {key: f, kind: chat.message, container: general, fields: {text: two}}
`
	_, err := expandYAML(t, y)
	ps := problems(t, err)
	want := []string{
		`apiVersion must be "evidencemesh.io/v1"`,
		"kind must be FixtureSet",
		`metadata.name "Bad_Name"`,
		"MAJOR.MINOR.PATCH",
		"metadata.provider and metadata.evidenceType are required",
		`duplicate container key "general"`,
		`unknown kind "chat.galaxy"`,
		`container key "Bad"`,
		`item "a": unknown field "colour"`,
		`item "b": field "postedAt" is server-assigned`,
		`item "c": unknown kind "chat.blog"`,
		`operation "edit" not supported for kind "mail.message"`,
		`item "e": unknown container "nowhere"`,
		`item "f": duplicate key`,
	}
	joined := strings.Join(ps, "\n")
	for _, w := range want {
		if !strings.Contains(joined, w) {
			t.Errorf("missing problem %q", w)
		}
	}
	if len(ps) != len(want) {
		t.Errorf("%d problems, want %d:\n%s", len(ps), len(want), joined)
	}
	if !strings.HasPrefix(err.Error(), "fixture invalid:\n  - ") {
		t.Errorf("error format: %q", err.Error())
	}
}

func TestValidationProblems(t *testing.T) {
	chat := func(extra string) string {
		return "  items:\n    - {key: m, kind: chat.message, container: general, fields: {text: hi, author: alice}" + extra + "}\n"
	}
	mail := func(fields string) string {
		return "  items:\n    - {key: m, kind: mail.message, container: inbox, fields: {" + fields + "}}\n"
	}
	gen := func(g string) string { return "  generators:\n    - " + g + "\n" }
	cases := []struct{ name, body, want string }{
		{"bad item key", "  items:\n    - {key: Bad, kind: chat.message, container: general}\n", "key must match"},
		{"edit without fields", chat(", lifecycle: [{op: edit}]"), "edit needs at least one field"},
		{"edit of a server-assigned field", chat(`, lifecycle: [{op: edit, fields: {postedAt: "2026-01-01T00:00:00Z"}}]`), `field "postedAt" is server-assigned`},
		{"edit of an unknown field", chat(", lifecycle: [{op: edit, fields: {mood: happy}}]"), `unknown field "mood"`},
		{"delete twice", chat(", lifecycle: [{op: delete}, {op: delete}]"), "already deleted"},
		{"restore not deleted", "  items:\n    - {key: m, kind: mail.message, container: inbox, lifecycle: [{op: restore}]}\n", "restore of an item that is not deleted"},
		{"move to unknown container", "  items:\n    - {key: m, kind: mail.message, container: inbox, lifecycle: [{op: move, to: attic}]}\n", `move to unknown container "attic"`},
		{"op not allowed", chat(", lifecycle: [{op: addVersion}]"), `operation "addVersion" not supported for kind "chat.message"`},
		{"unknown op", chat(", lifecycle: [{op: shred}]"), `operation "shred" not supported`},
		{"react without child", chat(", lifecycle: [{op: react}]"), "react needs child"},
		{"react with a non-child kind", chat(", lifecycle: [{op: react, child: {key: v, kind: file.version}}]"), `kind "file.version" is not a child kind of "chat.message"`},
		{"react with bad child key", chat(", lifecycle: [{op: react, child: {key: R_1, kind: chat.reaction, fields: {emoji: x}}}]"), "key must match"},
		{"react with unknown child field", chat(", lifecycle: [{op: react, child: {key: r, kind: chat.reaction, fields: {colour: x}}}]"), `unknown field "colour"`},
		{"same emoji twice", chat(", lifecycle: [{op: react, child: {key: r1, kind: chat.reaction, fields: {emoji: eyes}}}, {op: react, child: {key: r2, kind: chat.reaction, fields: {emoji: eyes}}}]"), `distinct "emoji" values`},
		{"duplicate child key", "  items:\n    - {key: m, kind: mail.message, container: inbox, children: [{key: a, kind: mail.attachment, fields: {name: x}}, {key: a, kind: mail.attachment, fields: {name: y}}]}\n", `duplicate child key "a"`},
		{"unreact unknown", chat(", lifecycle: [{op: unreact, childKey: nope}]"), `unreact of unknown child "nope"`},
		{"addVersion child of wrong kind", "  items:\n    - {key: f, kind: file.document, container: shared, lifecycle: [{op: addVersion, child: {key: a, kind: mail.attachment}}]}\n", "is not a child kind"},
		{"addVersion without child", "  items:\n    - {key: f, kind: file.document, container: shared, lifecycle: [{op: addVersion, fields: {content: x}}]}\n", "addVersion needs child"},
		{"addVersion setting a server-assigned field", "  items:\n    - {key: f, kind: file.document, container: shared, lifecycle: [{op: addVersion, fields: {modifiedAt: \"2026-01-01T00:00:00Z\"}, child: {key: v2, kind: file.version, fields: {content: x}}}]}\n", `field "modifiedAt" is server-assigned`},
		{"reply before parent", "  items:\n    - {key: r, kind: chat.message, parent: p}\n", `parent "p" must be defined before the reply`},
		{"reply in another container", "  items:\n    - {key: p, kind: chat.message, container: general}\n    - {key: r, kind: chat.message, parent: p, container: inbox}\n", `reply must live in its parent's container "general"`},
		{"expect override on unknown field", chat(", expect: {mood: ignore}"), `expect override for unknown field "mood"`},
		{"invalid expect mode", chat(", expect: {text: fuzzy}"), `invalid expect mode "fuzzy"`},
		{"content on a kind without sha256", chat(", lifecycle: [{op: edit, fields: {content: x}}]"), "pseudo-field content"},
		{"content that is not a string", "  items:\n    - {key: f, kind: file.document, container: shared, fields: {content: [a]}}\n", "pseudo-field content"},
		{"string field given an integer", chat(", lifecycle: [{op: edit, fields: {text: 5}}]"), "expected string, got int"},
		{"int field given text", "  items:\n    - {key: f, kind: file.document, container: shared, fields: {size: big}}\n", "expected integer"},
		{"time field not RFC 3339", mail(`sentAt: "yesterday"`), "expected RFC 3339 timestamp"},
		{"time field given a number", mail(`sentAt: 5`), "expected RFC 3339 timestamp, got int"},
		{"list field given a scalar", mail(`to: bob@example.test`), "expected list of strings"},
		{"list with a non-string element", mail(`to: [1]`), "list elements must be strings"},
		{"generator without template", gen("{key: g, kind: chat.message, container: general, count: 2}"), "template is required"},
		{"generator with two modes", gen("{key: g, kind: chat.message, container: general, count: 2, corpus: unicode, template: {text: x}}"), "exactly one of count, pageEdges, corpus"},
		{"generator with no mode", gen("{key: g, kind: chat.message, container: general, template: {text: x}}"), "exactly one of count, pageEdges, corpus"},
		{"unknown corpus", gen("{key: g, kind: chat.message, container: general, corpus: klingon, template: {text: x}}"), `unknown corpus "klingon"`},
		{"count too large", gen("{key: g, kind: chat.message, container: general, count: 5001, template: {text: x}}"), "count 5001 exceeds 5000"},
		{"pageEdges without containerKind", gen("{key: g, kind: chat.message, pageEdges: {pageSize: 3, offsets: [0]}, template: {text: x}}"), "pageEdges needs pageSize >= 1 and containerKind"},
		{"pageEdges with negative size", gen("{key: g, kind: chat.message, containerKind: chat.channel, pageEdges: {pageSize: 3, offsets: [-4]}, template: {text: x}}"), "container size -1 out of range"},
		{"bad baseTime", gen("{key: g, kind: mail.message, container: inbox, count: 1, baseTime: soon, template: {subject: x}}"), "baseTime"},
		{"bad generator key", gen("{key: G, kind: chat.message, container: general, count: 1, template: {text: x}}"), "key must match"},
		{"generated key collides with an item", "  items:\n    - {key: g-0000, kind: chat.message, container: general}\n" + gen("{key: g, kind: chat.message, container: general, count: 1, template: {text: x}}"), `item "g-0000": duplicate key`},
		{"generator into unknown container", gen("{key: g, kind: chat.message, container: attic, count: 1, template: {text: x}}"), `unknown container "attic"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := expandYAML(t, doc(1, "1.0.0", tc.body))
			if err == nil {
				t.Fatal("accepted")
			}
			joined := strings.Join(problems(t, err), "\n")
			if !strings.Contains(joined, tc.want) {
				t.Errorf("problems %q do not mention %q", joined, tc.want)
			}
		})
	}
}

func TestEditFolding(t *testing.T) {
	x := mustExpand(t, `  items:
    - key: m
      kind: chat.message
      container: general
      fields: {text: Meet at 10., author: carol}
      lifecycle:
        - {op: edit, fields: {text: Meet at 11.}}
        - {op: edit, fields: {text: Meeting cancelled.}}
`)
	it := itemByKey(t, x, "m")
	tag := " [" + it.Marker + "]"
	if !it.Edited || it.Deleted {
		t.Errorf("edited=%v deleted=%v", it.Edited, it.Deleted)
	}
	if it.Fields["text"] != "Meeting cancelled."+tag || it.Fields["author"] != "carol" {
		t.Errorf("final fields %v", it.Fields)
	}
	wantHist := []map[string]string{
		{"text": "Meet at 10." + tag, "author": "carol"},
		{"text": "Meet at 11." + tag, "author": "carol"},
	}
	if !reflect.DeepEqual(it.History, wantHist) {
		t.Errorf("history %v, want %v", it.History, wantHist)
	}
	if got := actions(x); !reflect.DeepEqual(got[4:], []string{"create", "edit", "edit"}) {
		t.Errorf("steps %v", got)
	}
	if st := x.Steps[5]; !reflect.DeepEqual(st.Fields, map[string]string{"text": "Meet at 11." + tag}) || st.Key != "m" || st.Container != "general" {
		t.Errorf("edit step %+v", st)
	}
	for i, st := range x.Steps {
		if st.Seq != i {
			t.Errorf("step %d has seq %d", i, st.Seq)
		}
	}
}

func TestDeleteRestoreMove(t *testing.T) {
	x := mustExpand(t, `  items:
    - {key: del, kind: mail.message, container: inbox, fields: {subject: a}, lifecycle: [{op: delete}]}
    - {key: res, kind: mail.message, container: inbox, fields: {subject: b}, lifecycle: [{op: delete}, {op: restore}]}
    - {key: mov, kind: mail.message, container: inbox, fields: {subject: c}, lifecycle: [{op: move, to: archive}]}
    - {key: del-then-move, kind: mail.message, container: inbox, fields: {subject: d}, lifecycle: [{op: delete}, {op: move, to: archive}]}
`)
	if it := itemByKey(t, x, "del"); !it.Deleted || it.Edited || it.Container != "inbox" {
		t.Errorf("del: %+v", it)
	}
	if it := itemByKey(t, x, "res"); it.Deleted {
		t.Errorf("res still deleted")
	}
	if it := itemByKey(t, x, "mov"); it.Container != "archive" || it.Deleted {
		t.Errorf("mov: container %q", it.Container)
	}
	if it := itemByKey(t, x, "del-then-move"); it.Container != "archive" || !it.Deleted {
		t.Errorf("del-then-move: %+v", it)
	}
	want := []string{"createContainer", "createContainer", "createContainer", "createContainer",
		"create", "delete", "create", "delete", "restore", "create", "move", "create", "delete", "move"}
	if got := actions(x); !reflect.DeepEqual(got, want) {
		t.Errorf("steps %v", got)
	}
	if st := x.Steps[10]; st.Container != "archive" || st.Key != "mov" {
		t.Errorf("move step %+v", st)
	}
	for _, it := range x.Items {
		if len(it.History) != 0 {
			t.Errorf("%s: delete/restore/move must not create history", it.Key)
		}
	}
}

func TestReactUnreact(t *testing.T) {
	x := mustExpand(t, `  items:
    - key: m
      kind: chat.message
      container: general
      fields: {text: "Approved?", author: dave}
      lifecycle:
        - {op: react, child: {key: r-thumbs, kind: chat.reaction, fields: {emoji: thumbsup, user: alice}}}
        - {op: react, child: {key: r-eyes, kind: chat.reaction, fields: {emoji: eyes, user: bob}}}
        - {op: unreact, childKey: r-eyes}
        - {op: react, child: {key: r-eyes-again, kind: chat.reaction, fields: {emoji: eyes, user: carol}}}
`)
	it := itemByKey(t, x, "m")
	var keys []string
	for _, c := range it.Children {
		keys = append(keys, c.Key)
		if c.Kind != "chat.reaction" || c.Position != -1 {
			t.Errorf("child %+v", c)
		}
	}
	if !reflect.DeepEqual(keys, []string{"r-eyes-again", "r-thumbs"}) { // children are sorted by key
		t.Errorf("children %v", keys)
	}
	if it.Edited || len(it.History) != 0 {
		t.Error("reactions are not edits")
	}
	if itemByKey(t, x, "m").Children[1].Fields["emoji"] != "thumbsup" {
		t.Error("reaction emoji must not carry a marker")
	}
	st := x.Steps[len(x.Steps)-2]
	if st.Action != "unreact" || st.ChildKey != "r-eyes" {
		t.Errorf("unreact step %+v", st)
	}
	if st := x.Steps[5]; st.Action != "react" || len(st.Children) != 1 || st.Children[0].Key != "r-thumbs" {
		t.Errorf("react step %+v", st)
	}
}

func TestAddVersionAndContent(t *testing.T) {
	x := mustExpand(t, `  items:
    - key: f
      kind: file.document
      container: shared
      fields: {name: contract.txt, content: "v1: Party A agrees."}
      children:
        - {key: v1, kind: file.version, fields: {content: "v1: Party A agrees."}}
      lifecycle:
        - op: addVersion
          fields: {content: "v2 — Party A and Party B agree."}
          child: {key: v2, kind: file.version, fields: {content: "v2 — Party A and Party B agree."}}
    - key: empty
      kind: file.document
      container: shared
      fields: {name: empty.txt, content: ""}
    - key: m
      kind: mail.message
      container: inbox
      fields: {subject: s}
      children:
        - {key: att, kind: mail.attachment, fields: {name: notes.txt, contentType: text/plain, content: "Draft notes — not final."}}
`)
	v1, v2 := "v1: Party A agrees.", "v2 — Party A and Party B agree."
	f := itemByKey(t, x, "f")
	if f.Fields["sha256"] != sha(v2) || f.Fields["size"] != fmt.Sprint(len(v2)) || len(v2) == len([]rune(v2)) {
		t.Errorf("current content %v", f.Fields)
	}
	if f.Fields["name"] != "contract.txt ["+f.Marker+"]" {
		t.Errorf("marker lost on addVersion: %q", f.Fields["name"])
	}
	if len(f.History) != 1 || f.History[0]["sha256"] != sha(v1) || f.History[0]["size"] != fmt.Sprint(len(v1)) {
		t.Errorf("history %v", f.History)
	}
	if f.Edited {
		t.Error("addVersion is not an edit")
	}
	if len(f.Children) != 2 || f.Children[0].Fields["sha256"] != sha(v1) || f.Children[1].Fields["sha256"] != sha(v2) {
		t.Errorf("versions %+v", f.Children)
	}
	if _, has := f.Fields["content"]; has {
		t.Error("content pseudo-field leaked into fields")
	}
	st := x.Steps[5]
	if st.Action != "addVersion" || st.Fields["sha256"] != sha(v2) || len(st.Children) != 1 || st.Children[0].Key != "v2" {
		t.Errorf("addVersion step %+v", st)
	}
	if e := itemByKey(t, x, "empty"); e.Fields["sha256"] != sha("") || e.Fields["size"] != "0" {
		t.Errorf("empty content %v", e.Fields)
	}
	att := itemByKey(t, x, "m").Children[0]
	if att.Fields["sha256"] != sha("Draft notes — not final.") || att.Fields["size"] != "26" || att.Fields["name"] != "notes.txt" {
		t.Errorf("attachment %v", att.Fields)
	}
	for _, c := range []string{v1, v2, "", "Draft notes — not final."} {
		if got, ok := x.Blobs[sha(c)]; !ok || got != c {
			t.Errorf("blob for %q missing", c)
		}
	}
	if len(x.Blobs) != 4 {
		t.Errorf("%d blobs", len(x.Blobs))
	}
}

func TestMarkers(t *testing.T) {
	x := mustExpand(t, `  items:
    - {key: plain, kind: chat.message, container: general, fields: {text: hello, author: alice}}
    - {key: empty, kind: chat.message, container: general, fields: {text: "", author: alice}}
    - {key: unset, kind: chat.message, container: general, fields: {author: alice}}
    - key: reedited
      kind: chat.message
      container: general
      fields: {text: hello, author: alice}
      lifecycle:
        - {op: edit, fields: {author: bob}}
        - {op: edit, fields: {author: carol}}
    - key: blanked
      kind: chat.message
      container: general
      fields: {text: hello, author: alice}
      lifecycle:
        - {op: edit, fields: {text: ""}}
        - {op: edit, fields: {author: bob}}
    - {key: subj, kind: mail.message, container: inbox, fields: {subject: Quarterly figures}}
`)
	re := regexp.MustCompile(`^EM1-([0-9a-f]{8})-([a-z0-9][a-z0-9-]*)$`)
	for _, it := range x.Items {
		m := re.FindStringSubmatch(it.Marker)
		if m == nil || m[2] != it.Key || m[1] != x.SourceHash[:8] {
			t.Errorf("%s: marker %q", it.Key, it.Marker)
		}
	}
	cases := map[string]string{"plain": "hello [%s]", "empty": "[%s]", "unset": "[%s]", "reedited": "hello [%s]", "blanked": "[%s]"}
	for key, format := range cases {
		it := itemByKey(t, x, key)
		if want := fmt.Sprintf(format, it.Marker); it.Fields["text"] != want {
			t.Errorf("%s: text %q, want %q", key, it.Fields["text"], want)
		}
		if n := strings.Count(it.Fields["text"], it.Marker); n != 1 {
			t.Errorf("%s: marker appears %d times", key, n)
		}
		for i, h := range it.History {
			if strings.Count(h["text"], it.Marker) != 1 {
				t.Errorf("%s history[%d]: %q", key, i, h["text"])
			}
		}
	}
	if it := itemByKey(t, x, "subj"); it.Fields["subject"] != "Quarterly figures ["+it.Marker+"]" {
		t.Errorf("subject %q", it.Fields["subject"])
	}
	if itemByKey(t, x, "plain").Marker == itemByKey(t, x, "empty").Marker {
		t.Error("markers must be unique per key")
	}
}

func TestExpectOverridesAndReplies(t *testing.T) {
	x := mustExpand(t, `  items:
    - {key: root, kind: chat.message, container: general, fields: {text: root}}
    - {key: reply, kind: chat.message, parent: root, fields: {text: re}, expect: {author: ignore, text: presence}}
`)
	r := itemByKey(t, x, "reply")
	if r.Container != "general" || r.Parent != "root" {
		t.Errorf("reply %+v", r)
	}
	if !reflect.DeepEqual(r.Expect, map[string]model.ExpectMode{"author": model.Ignore, "text": model.Presence}) {
		t.Errorf("expect %v", r.Expect)
	}
	if itemByKey(t, x, "root").Expect != nil {
		t.Error("items without overrides must have no Expect map")
	}
	if st := x.Steps[5]; st.Action != "create" || st.Parent != "root" || st.Container != "general" {
		t.Errorf("reply step %+v", st)
	}
}

func TestGenerators(t *testing.T) {
	x := mustExpand(t, `  generators:
    - {key: chatter, kind: chat.message, container: general, count: 3, template: {text: "{{index}} {{word}}: {{sentence}} {{nope}}", author: "{{word}}"}}
    - key: pe
      kind: mail.message
      containerKind: mail.folder
      pageEdges: {pageSize: 4, offsets: [-1, 0, 1], manyPages: 2}
      baseTime: "2026-05-01T09:00:00Z"
      stepSeconds: 61
      template: {subject: "Page edge {{index}}", sentAt: "{{time}}"}
    - {key: uni, kind: chat.message, container: general, corpus: unicode, template: {text: "{{unicode}}"}}
    - {key: dst, kind: mail.message, container: inbox, corpus: dst, template: {subject: "Time edge {{index}}", sentAt: "{{time}}"}}
    - {key: sizes, kind: file.document, container: shared, count: 2, template: {name: "f{{index}}", size: "{{index}}"}}
`)
	perContainer := map[string]int{}
	for _, it := range x.Items {
		perContainer[it.Container]++
	}
	want := map[string]int{"general": 3 + 12, "pe-n3": 3, "pe-n4": 4, "pe-n5": 5, "pe-n9": 9, "inbox": 10, "shared": 2}
	if !reflect.DeepEqual(perContainer, want) {
		t.Errorf("items per container %v, want %v", perContainer, want)
	}
	var cks []string
	for _, c := range x.Containers {
		cks = append(cks, c.Key)
	}
	if !reflect.DeepEqual(cks, []string{"archive", "general", "inbox", "pe-n3", "pe-n4", "pe-n5", "pe-n9", "shared"}) {
		t.Errorf("containers %v", cks)
	}
	for _, c := range x.Containers {
		if c.Key == "pe-n9" && (c.Kind != "mail.folder" || c.Name != "PageEdge n=9 (page 4)") {
			t.Errorf("container %+v", c)
		}
	}

	c0 := itemByKey(t, x, "chatter-0000")
	if !strings.HasPrefix(c0.Fields["text"], "0000 ") || !strings.Contains(c0.Fields["text"], "{{nope}}") || !strings.HasSuffix(c0.Fields["text"], "["+c0.Marker+"]") {
		t.Errorf("chatter text %q", c0.Fields["text"])
	}
	if c0.Fields["author"] == "" || strings.Contains(c0.Fields["author"], "{{") {
		t.Errorf("chatter author %q", c0.Fields["author"])
	}
	if got := itemByKey(t, x, "pe-n9-0008").Fields["sentAt"]; got != "2026-05-01T09:08:08Z" {
		t.Errorf("pe-n9-0008 sentAt %q", got)
	}
	if got := itemByKey(t, x, "pe-n3-0002").Fields["subject"]; !strings.HasPrefix(got, "Page edge 0002 [") {
		t.Errorf("pe-n3-0002 subject %q", got)
	}
	nfc, nfd := false, false
	for i := 0; i < 12; i++ {
		txt := itemByKey(t, x, fmt.Sprintf("uni-%04d", i)).Fields["text"]
		nfc = nfc || strings.HasPrefix(txt, "Caf\u00e9 ")
		nfd = nfd || strings.HasPrefix(txt, "Cafe\u0301 ")
	}
	if !nfc || !nfd {
		t.Errorf("unicode corpus must keep NFC (%v) and NFD (%v) forms distinct", nfc, nfd)
	}
	times := map[string]bool{}
	for i := 0; i < 10; i++ {
		times[itemByKey(t, x, fmt.Sprintf("dst-%04d", i)).Fields["sentAt"]] = true
	}
	for _, want := range []string{"2026-03-29T00:59:59Z", "2028-02-29T12:00:00Z", "2026-06-15T10:00:00.123Z", "2026-06-15T10:00:00.5Z"} {
		if !times[want] {
			t.Errorf("dst corpus missing %s", want)
		}
	}
	if got := itemByKey(t, x, "sizes-0001").Fields["size"]; got != "1" {
		t.Errorf("templated int field %q", got)
	}
}

// Templated values are typed by the kind's catalogue (ints and bools are parsed).
func TestGeneratorTypedFields(t *testing.T) {
	cat := model.Catalogue{
		"box": {Kind: "box"},
		"thing": {Kind: "thing", Fields: []model.FieldSpec{
			{Name: "label", Type: model.String, Mode: model.Exact, Marker: true, Settable: true},
			{Name: "flag", Type: model.Bool, Mode: model.Exact, Settable: true},
			{Name: "n", Type: model.Int, Mode: model.Exact, Settable: true},
			{Name: "ratio", Type: "float", Mode: model.Exact, Settable: true},
		}},
	}
	y := `apiVersion: evidencemesh.io/v1
kind: FixtureSet
metadata: {name: typed, version: 1.0.0, provider: custom, evidenceType: things}
spec:
  seed: 1
  containers: [{key: b, kind: box}]
  items:
    - {key: lit, kind: thing, container: b, fields: {flag: false, n: -7}}
  generators:
    - {key: g, kind: thing, container: b, count: 2, template: {label: "x{{index}}", flag: "true", n: "{{index}}"}}
`
	s, err := fixture.Parse([]byte(y))
	if err != nil {
		t.Fatal(err)
	}
	x, err := fixture.Expand(s, cat)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range x.Items {
		if it.Key == "g-0001" && (it.Fields["flag"] != "true" || it.Fields["n"] != "1") {
			t.Errorf("g-0001 %v", it.Fields)
		}
		if it.Key == "lit" && (it.Fields["flag"] != "false" || it.Fields["n"] != "-7" || it.Fields["label"] != "["+it.Marker+"]") {
			t.Errorf("lit %v", it.Fields)
		}
	}
	for _, bad := range []string{"{flag: yes-please}", "{ratio: 1}", "{n: \"1.5\"}"} {
		s, err := fixture.Parse([]byte(strings.Replace(y, "{flag: false, n: -7}", bad, 1)))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fixture.Expand(s, cat); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	// An unquoted float never reaches expansion: the loader refuses it (FR-FIX-02).
	if _, err := fixture.Parse([]byte(strings.Replace(y, "{flag: false, n: -7}", "{n: 1.5}", 1))); fixture.LoadErrorCode(err) != fixture.CodeFloat {
		t.Errorf("{n: 1.5}: %v", err)
	}
}

const determinismBody = `  items:
    - key: m
      kind: chat.message
      container: general
      fields: {text: hi, author: alice}
      lifecycle:
        - {op: edit, fields: {text: bye}}
        - {op: react, child: {key: r, kind: chat.reaction, fields: {emoji: eyes}}}
    - {key: f, kind: file.document, container: shared, fields: {name: f.txt, content: abc}}
  generators:
    - {key: bulk, kind: chat.message, container: general, count: 25, template: {text: "{{sentence}}", author: "{{word}}"}}
    - {key: pe, kind: mail.message, containerKind: mail.folder, pageEdges: {pageSize: 5, offsets: [-1, 0, 1], manyPages: 2}, template: {body: "{{sentence}}"}}
`

func TestDeterminism(t *testing.T) {
	expand := func(seed int64, version string) *fixture.Expanded {
		t.Helper()
		x, err := expandYAML(t, doc(seed, version, determinismBody))
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	a, b := expand(7, "1.0.0"), expand(7, "1.0.0")
	if a.ExpectedHash != b.ExpectedHash || a.SourceHash != b.SourceHash {
		t.Fatal("same set expanded twice gives different hashes")
	}
	if !reflect.DeepEqual(a.Steps, b.Steps) || !reflect.DeepEqual(a.Items, b.Items) || !reflect.DeepEqual(a.Blobs, b.Blobs) {
		t.Fatal("same set expanded twice gives different steps/items/blobs")
	}
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	if string(ja) != string(jb) || !strings.HasPrefix(string(ja), `{"containers":`) {
		t.Fatalf("canonical JSON differs or is not key-sorted: %.40s", ja)
	}
	if len(a.ExpectedHash) != 64 {
		t.Errorf("expected hash %q", a.ExpectedHash)
	}

	seed := expand(8, "1.0.0")
	if seed.ExpectedHash == a.ExpectedHash {
		t.Error("changing the seed must change ExpectedHash")
	}
	if itemByKey(t, seed, "bulk-0000").Fields["text"] == itemByKey(t, a, "bulk-0000").Fields["text"] {
		t.Error("changing the seed must change generated content")
	}
	if ver := expand(7, "1.0.1"); ver.ExpectedHash == a.ExpectedHash || ver.Items[0].Marker == a.Items[0].Marker {
		t.Error("changing the version must change ExpectedHash and markers")
	}

	// Mapping key order in the file is not significant.
	reordered := strings.Replace(determinismBody, "{text: hi, author: alice}", "{author: alice, text: hi}", 1)
	x, err := expandYAML(t, doc(7, "1.0.0", reordered))
	if err != nil {
		t.Fatal(err)
	}
	if x.ExpectedHash != a.ExpectedHash {
		t.Error("reordering mapping keys changed ExpectedHash")
	}
}

func TestDeterminismProperty(t *testing.T) {
	f := func(seed int32) bool {
		y := doc(int64(seed), "1.0.0", determinismBody)
		x1, err1 := expandYAML(t, y)
		x2, err2 := expandYAML(t, y)
		return err1 == nil && err2 == nil && x1.ExpectedHash == x2.ExpectedHash && reflect.DeepEqual(x1.Steps, x2.Steps)
	}
	if err := quick.Check(f, &quick.Config{MaxCount: 25}); err != nil {
		t.Error(err)
	}
	// Seeds beyond ±(2^53-1) cannot be represented in canonical JSON: rejected, never rounded.
	if _, err := expandYAML(t, doc(1<<60, "1.0.0", determinismBody)); err == nil {
		t.Error("seed outside the canonical JSON integer range accepted")
	}
}

// Golden expected hashes of the shipped simulator fixture sets. These pin the expansion
// algorithm (generators, markers, lifecycle folding, canonical JSON). If you intentionally change
// a fixture file you MUST bump its metadata.version and update the hash here; if this fails
// without a fixture change, expansion is no longer deterministic or backwards compatible.
var goldenExpectedHashes = map[string]struct {
	version, hash string
	items, steps  int
}{
	"sim-chat-core":  {"1.0.0", "1b70f8fa9b420ec560afbc4af8867c59125354a28262345e08b7dc3e8c87b233", 65, 75},
	"sim-files-core": {"1.0.0", "6e8305cec0d31387d53955fb1afad467840e39024c6a26e91ad7565503df6dcf", 5, 13},
	"sim-mail-core":  {"1.0.0", "0f2877c2abd43e3afa95f2707d817052f73770a14f94b6668de1c8ebfdcfb1b2", 209, 219},
}

func TestGoldenExpectedHashes(t *testing.T) {
	sets, err := fixture.LoadDir(filepath.Join("..", "..", "fixtures", "sim"))
	if err != nil {
		t.Fatal(err)
	}
	if len(sets) != len(goldenExpectedHashes) {
		t.Errorf("%d fixture sets on disk, %d golden hashes: add a golden for each new set", len(sets), len(goldenExpectedHashes))
	}
	for _, s := range sets {
		g, ok := goldenExpectedHashes[s.Metadata.Name]
		if !ok {
			t.Errorf("no golden hash for %s", s.Metadata.Name)
			continue
		}
		x, err := fixture.Expand(s, sim.Catalogue())
		if err != nil {
			t.Fatalf("%s: %v", s.Metadata.Name, err)
		}
		if s.Metadata.Version != g.version || x.ExpectedHash != g.hash || len(x.Items) != g.items || len(x.Steps) != g.steps {
			t.Errorf("%s: version %s hash %s items %d steps %d; golden %s %s %d %d",
				s.Metadata.Name, s.Metadata.Version, x.ExpectedHash, len(x.Items), len(x.Steps), g.version, g.hash, g.items, g.steps)
		}
	}
}
