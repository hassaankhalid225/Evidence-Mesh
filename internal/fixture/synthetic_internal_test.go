package fixture

import "testing"

// Generated values combine template text (checked by the loader) with the built-in vocabulary and
// corpora, so those must pass the same check.
func TestBuiltInVocabularyIsSynthetic(t *testing.T) {
	c, err := newSynthChecker(Policy{})
	if err != nil {
		t.Fatal(err)
	}
	for _, list := range [][]string{words, unicodeCorpus, dstCorpus} {
		for _, s := range list {
			if code, msg := c.checkText(s); code != "" {
				t.Errorf("%q: %s %s", s, code, msg)
			}
		}
	}
}
