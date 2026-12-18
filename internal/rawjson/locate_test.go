package rawjson

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestLocate(t *testing.T) {
	// A list page in the simulator's shape, with spacing and a large number kept as written.
	page := []byte(`{"items": [
  {"id":"it-1","fields":{"body":"a"},"n":12345678901234567890},
  {"id": "it-2", "fields": {"body": "b/c ~x"}, "children": [{"id":"ch-1"}]}
], "nextCursor": null}`)
	cases := []struct {
		id, ptr, by string
		raw         string
		ok          bool
	}{
		{"it-1", "/items/0", "id", `{"id":"it-1","fields":{"body":"a"},"n":12345678901234567890}`, true},
		{"it-2", "/items/1", "id", `{"id": "it-2", "fields": {"body": "b/c ~x"}, "children": [{"id":"ch-1"}]}`, true},
		{"ch-1", "/items/1/children/0", "id", `{"id":"ch-1"}`, true},
		{"it-3", "", "", "", false},
		{"", "", "", "", false},
	}
	for _, c := range cases {
		m, ok, err := Locate(page, c.id)
		if err != nil || ok != c.ok {
			t.Fatalf("%q: ok=%v err=%v", c.id, ok, err)
		}
		if !ok {
			continue
		}
		if m.Pointer != c.ptr || m.MatchedBy != c.by || string(m.Raw) != c.raw || m.Matches != 1 {
			t.Errorf("%q: %+v (raw %s)", c.id, m, m.Raw)
		}
		// The bytes are a slice of the page, unchanged.
		if !bytes.Contains(page, m.Raw) {
			t.Errorf("%q: raw is not a slice of the page", c.id)
		}
	}
}

// The whole page is the item (a single-message GET, as Gmail's messages.get).
func TestLocateWholePage(t *testing.T) {
	page := []byte(`{"id":"18c0","threadId":"18c0","payload":{"headers":[]}}`)
	m, ok, err := Locate(page, "18c0")
	if err != nil || !ok || m.Pointer != "" || string(m.Raw) != string(page) {
		t.Fatalf("%+v %v %v", m, ok, err)
	}
}

// Only a string member "id" counts: a number, a nested value, or another member with the value
// does not.
func TestLocateOnlyStringID(t *testing.T) {
	page := []byte(`{"value":[{"id":7},{"other":"7"},{"id":{"x":"7"}},{"id":"7","k":1}]}`)
	m, ok, err := Locate(page, "7")
	if err != nil || !ok || m.Pointer != "/value/3" {
		t.Fatalf("%+v %v %v", m, ok, err)
	}
}

// Duplicates are counted; the first in document order (pre-order) is returned.
func TestLocateDuplicates(t *testing.T) {
	page := []byte(`{"a":{"id":"x","in":{"id":"x"}},"b":[{"id":"x"}]}`)
	m, ok, err := Locate(page, "x")
	if err != nil || !ok || m.Pointer != "/a" || m.Matches != 3 {
		t.Fatalf("%+v %v %v", m, ok, err)
	}
}

// Slack message IDs are "<channel>/<ts>": found by "ts" only when nothing matched "id".
func TestLocateSlackTS(t *testing.T) {
	page := []byte(`{"ok":true,"messages":[{"type":"message","ts":"1700000000.000100","text":"hi"},{"ts":"1700000000.000200"}]}`)
	m, ok, err := Locate(page, "C123/1700000000.000200")
	if err != nil || !ok || m.Pointer != "/messages/1" || m.MatchedBy != "ts" {
		t.Fatalf("%+v %v %v", m, ok, err)
	}
	// An "id" match wins over a "ts" match.
	page = []byte(`{"files":[{"id":"C1/5"}],"messages":[{"ts":"5"}]}`)
	m, ok, err = Locate(page, "C1/5")
	if err != nil || !ok || m.MatchedBy != "id" || m.Pointer != "/files/0" {
		t.Fatalf("%+v %v %v", m, ok, err)
	}
	// No "/": no ts fallback.
	if _, ok, _ := Locate([]byte(`{"ts":"5"}`), "5"); ok {
		t.Fatal("ts fallback without a container prefix")
	}
}

// JSON Pointer escaping (RFC 6901 §3).
func TestLocatePointerEscaping(t *testing.T) {
	page := []byte(`{"a/b":{"c~d":[{"id":"z"}]}}`)
	m, ok, err := Locate(page, "z")
	if err != nil || !ok || m.Pointer != "/a~1b/c~0d/0" {
		t.Fatalf("%+v %v %v", m, ok, err)
	}
}

func TestLocateRefusals(t *testing.T) {
	for _, bad := range []string{``, `{`, `{"id":"x"} trailing`, `<html>`, `{"id":"x",}`} {
		if _, _, err := Locate([]byte(bad), "x"); !errors.Is(err, ErrNotJSON) {
			t.Errorf("%q: err=%v, want ErrNotJSON", bad, err)
		}
	}
	deep := strings.Repeat(`[`, MaxDepth+1) + `{"id":"x"}` + strings.Repeat(`]`, MaxDepth+1)
	if _, _, err := Locate([]byte(deep), "x"); !errors.Is(err, ErrTooDeep) {
		t.Errorf("deep page: err=%v, want ErrTooDeep", err)
	}
	ok := strings.Repeat(`[`, MaxDepth-1) + `{"id":"x"}` + strings.Repeat(`]`, MaxDepth-1)
	if _, found, err := Locate([]byte(ok), "x"); err != nil || !found {
		t.Errorf("page at the depth limit: found=%v err=%v", found, err)
	}
	// Scalars hold no item.
	if _, found, err := Locate([]byte(`"x"`), "x"); err != nil || found {
		t.Errorf("scalar page: found=%v err=%v", found, err)
	}
}
