package detrand

import "testing"

func TestDeterministic(t *testing.T) {
	a, b := NewFromStrings("set", "gen"), NewFromStrings("set", "gen")
	for i := 0; i < 1000; i++ {
		if a.Uint64() != b.Uint64() {
			t.Fatal("same seed must give same stream")
		}
	}
	if NewFromStrings("set", "gen").Uint64() == NewFromStrings("set", "gen2").Uint64() {
		t.Fatal("different seeds should differ")
	}
}

// Golden: pins the algorithm so an accidental change breaks CI (fixture hashes depend on it).
func TestGolden(t *testing.T) {
	s := NewFromStrings("evidencemesh")
	got := []int{s.IntN(1000), s.IntN(1000), s.IntN(1000), s.IntN(1000), s.IntN(1000)}
	want := goldenIntN
	if want == nil {
		t.Fatalf("golden not set; got %v", got)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("stream changed: got %v want %v", got, want)
		}
	}
}

func TestIntNRange(t *testing.T) {
	s := New([]byte{1})
	for i := 0; i < 10000; i++ {
		if v := s.IntN(7); v < 0 || v >= 7 {
			t.Fatal(v)
		}
	}
}
