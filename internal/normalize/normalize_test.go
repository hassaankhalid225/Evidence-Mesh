package normalize

import "testing"

func TestTextV1(t *testing.T) {
	f, _ := Get("text/v1")
	cases := map[string]string{
		"a\r\nb  \r\n\r\n": "a\nb",
		"\n\nx\t\n":        "x",
		"Cafe\u0301":       "Cafe\u0301", // NFD preserved
		"A  b":             "A  b",       // inner whitespace preserved
	}
	for in, want := range cases {
		if got := f(in); got != want {
			t.Errorf("%q \u2192 %q, want %q", in, got, want)
		}
	}
}

func TestHTMLTextV1(t *testing.T) {
	f, _ := Get("html-text/v1")
	in := "<html><head><style>p{}</style></head><body><p>Hello &amp; welcome</p><div>line<br/>two</div></body></html>"
	if got := f(in); got != "Hello & welcome\nline\ntwo" {
		t.Fatalf("got %q", got)
	}
}

func TestUnknown(t *testing.T) {
	if _, err := Get("nope"); err == nil {
		t.Fatal("expected error")
	}
}
