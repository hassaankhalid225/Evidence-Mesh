package canon

import (
	"errors"
	"math/rand"
	"strconv"
	"strings"
	"testing"
	"testing/quick"
)

func TestCanonicalize_Golden(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"empty object", `{}`, `{}`},
		{"whitespace removed", " { \"b\" : 1 , \"a\" : [ true , false , null ] } ", `{"a":[true,false,null],"b":1}`},
		{"nested sort", `{"z":{"y":1,"x":2},"a":0}`, `{"a":0,"z":{"x":2,"y":1}}`},
		{"escapes", `"\u0041\u000a\u001f\"\\\/"`, `"A\n\u001f\"\\/"`},
		{"short escapes", `"\b\f\n\r\t"`, `"\b\f\n\r\t"`},
		{"non-ascii raw", `"\u00e9\u20ac"`, "\"é€\""},
		{"negative int", `-42`, `-42`},
		{"max safe int", `9007199254740991`, `9007199254740991`},
		{"surrogate pair escape becomes raw UTF-8", `"\ud83d\ude00"`, "\"😀\""},
		{"array order preserved", `[3,1,2]`, `[3,1,2]`},
		// RFC 8785 §3.2.3 sorting example (values shortened): keys sort by UTF-16 code units.
		{
			"rfc8785 sort example",
			`{"\u20ac":1,"\r":2,"\ufb33":3,"1":4,"\ud83d\ude00":5,"\u0080":6,"\u00f6":7}`,
			"{\"\\r\":2,\"1\":4,\"\u0080\":6,\"ö\":7,\"€\":1,\"😀\":5,\"\ufb33\":3}",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Canonicalize([]byte(tc.in))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if string(got) != tc.want {
				t.Fatalf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestCanonicalize_RejectsOutsideProfile(t *testing.T) {
	bad := map[string]string{
		"float":            `1.5`,
		"exponent":         `1e3`,
		"negative zero":    `-0`,
		"too large":        `9007199254740992`,
		"duplicate key":    `{"a":1,"a":2}`,
		"trailing data":    `{} {}`,
		"lone high":        `"\ud800"`,
		"lone low":         `"\udc00"`,
		"high then normal": `"\ud800\u0041"`,
		"invalid utf8":     "\"\xff\"",
		"truncated":        `{"a":`,
	}
	for name, in := range bad {
		t.Run(name, func(t *testing.T) {
			_, err := Canonicalize([]byte(in))
			if err == nil {
				t.Fatalf("expected error for %q", in)
			}
			if !errors.Is(err, ErrNotCanonicalisable) {
				t.Fatalf("error should wrap ErrNotCanonicalisable: %v", err)
			}
		})
	}
}

// Property: canonicalisation is idempotent and independent of input key order.
func TestCanonicalize_Properties(t *testing.T) {
	f := func(keys []string, vals []int32, seed int64) bool {
		n := min(len(keys), len(vals))
		obj := map[string]int32{}
		for i := 0; i < n; i++ {
			obj[keys[i]] = vals[i]
		}
		a, err := Marshal(obj)
		if err != nil {
			return false
		}
		// Build the same object with shuffled member order by hand.
		ks := make([]string, 0, len(obj))
		for k := range obj {
			ks = append(ks, k)
		}
		r := rand.New(rand.NewSource(seed))
		r.Shuffle(len(ks), func(i, j int) { ks[i], ks[j] = ks[j], ks[i] })
		var sb strings.Builder
		sb.WriteByte('{')
		for i, k := range ks {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(strconv.Quote(k))
			sb.WriteByte(':')
			sb.WriteString(strconv.Itoa(int(obj[k])))
		}
		sb.WriteByte('}')
		b, err := Canonicalize([]byte(sb.String()))
		if err != nil {
			// strconv.Quote may emit \x escapes for invalid UTF-8 keys; those are not JSON.
			return true
		}
		again, err := Canonicalize(a)
		if err != nil {
			return false
		}
		return string(a) == string(b) && string(a) == string(again)
	}
	if err := quick.Check(f, &quick.Config{MaxCount: 500}); err != nil {
		t.Fatal(err)
	}
}

func TestLessUTF16_DiffersFromByteOrder(t *testing.T) {
	// U+FB33 (BMP, high) vs U+1F600 (astral, encoded with surrogate 0xD83D): UTF-16 puts the emoji
	// first, while UTF-8 byte order puts U+FB33 first.
	if !lessUTF16("😀", "\ufb33") {
		t.Fatal("emoji must sort before U+FB33 in UTF-16 order")
	}
	if "😀" < "\ufb33" {
		t.Fatal("sanity: Go byte order should disagree")
	}
}
