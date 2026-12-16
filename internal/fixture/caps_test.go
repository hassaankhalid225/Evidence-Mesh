package fixture_test

import (
	"strings"
	"testing"

	"github.com/hassaankhalid225/evidence-mesh/internal/fixture"
	"github.com/hassaankhalid225/evidence-mesh/internal/provider/sim"
)

const capsBody = `  generators:
    - key: cap
      kind: chat.message
      containerKind: chat.channel
      caps: {cap: sim-chat-listing-cap, items: 4, offsets: [-1, 0, 1]}
      template: {text: "Cap probe {{index}}", author: bulk}
`

func TestCapsGenerator(t *testing.T) {
	x := mustExpand(t, capsBody)
	perContainer := map[string]int{}
	for _, it := range x.Items {
		perContainer[it.Container]++
	}
	for ck, want := range map[string]int{"cap-n3": 3, "cap-n4": 4, "cap-n5": 5} {
		if perContainer[ck] != want {
			t.Errorf("%s holds %d items, want %d", ck, perContainer[ck], want)
		}
	}
	var created []string
	for _, c := range x.Containers {
		if strings.HasPrefix(c.Key, "cap-") {
			created = append(created, c.Key+"/"+c.Name+"/"+c.Kind)
		}
	}
	want := []string{"cap-n3/cap-n3/chat.channel", "cap-n4/cap-n4/chat.channel", "cap-n5/cap-n5/chat.channel"}
	if strings.Join(created, ",") != strings.Join(want, ",") {
		t.Errorf("containers %v, want %v", created, want)
	}
	it := itemByKey(t, x, "cap-n5-0004")
	if !strings.HasPrefix(it.Fields["text"], "Cap probe 0004 [") || it.Container != "cap-n5" {
		t.Errorf("item %+v", it)
	}
}

// Expansion of a caps generator is a pure function of the file (PRD FR-FIX-01).
func TestCapsGeneratorDeterminism(t *testing.T) {
	a, b := mustExpand(t, capsBody), mustExpand(t, capsBody)
	if a.ExpectedHash != b.ExpectedHash || a.SourceHash != b.SourceHash {
		t.Fatal("caps expansion is not deterministic")
	}
	other := mustExpand(t, strings.Replace(capsBody, "items: 4", "items: 5", 1))
	if other.ExpectedHash == a.ExpectedHash {
		t.Fatal("a different cap gives the same expected hash")
	}
}

func TestCapsGeneratorRejects(t *testing.T) {
	for name, tc := range map[string]struct{ body, want string }{
		"bad cap id":         {strings.Replace(capsBody, "sim-chat-listing-cap", "Listing Cap", 1), "registry cap ID"},
		"no items":           {strings.Replace(capsBody, "items: 4", "items: 0", 1), "out of range"},
		"too many items":     {strings.Replace(capsBody, "items: 4", "items: 10001", 1), "out of range"},
		"no container kind":  {strings.Replace(capsBody, "containerKind: chat.channel", "containerKind: \"\"", 1), "containerKind"},
		"container set":      {strings.Replace(capsBody, "containerKind: chat.channel", "containerKind: chat.channel\n      container: general", 1), "container must not be set"},
		"no offsets":         {strings.Replace(capsBody, "[-1, 0, 1]", "[]", 1), "at least one offset"},
		"duplicate offset":   {strings.Replace(capsBody, "[-1, 0, 1]", "[0, 0]", 1), "duplicate offset"},
		"negative container": {strings.Replace(capsBody, "[-1, 0, 1]", "[-5]", 1), "out of range"},
		"two modes":          {strings.Replace(capsBody, "      caps:", "      count: 3\n      caps:", 1), "exactly one of"},
		"unknown kind":       {strings.Replace(capsBody, "containerKind: chat.channel", "containerKind: chat.nothing", 1), "unknown kind"},
	} {
		t.Run(name, func(t *testing.T) {
			s, err := fixture.Parse([]byte(doc(1, "1.0.0", tc.body)))
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			_, err = fixture.Expand(s, sim.Catalogue())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %v, want %q", err, tc.want)
			}
		})
	}
}

// One past the largest documented cap (Graph's 5,000-message delta cap) is reachable.
func TestCapsGeneratorReachesPastFiveThousand(t *testing.T) {
	x := mustExpand(t, strings.Replace(strings.Replace(capsBody, "items: 4", "items: 5000", 1), "[-1, 0, 1]", "[1]", 1))
	if len(x.Items) != 5001 {
		t.Fatalf("%d items, want 5001", len(x.Items))
	}
}
