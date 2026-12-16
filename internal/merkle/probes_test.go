package merkle

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"testing"
)

// Independent inclusion-proof vectors: the probes of the transparency-dev/merkle reference
// implementation (testdata/transparency-dev-inclusion-probes.json records the source commit,
// access date and licence). Each probe is a leaf hash, index, tree size, root and audit path,
// either valid (happy path) or deliberately broken (wrong leaf, bit flips, inserted or removed
// components, wrong index or size, garbage roots).
type probeFile struct {
	Source string `json:"source"`
	Probes []struct {
		File     string   `json:"file"`
		LeafIdx  uint64   `json:"leafIdx"`
		TreeSize uint64   `json:"treeSize"`
		Root     []byte   `json:"root"`
		LeafHash []byte   `json:"leafHash"`
		Proof    [][]byte `json:"proof"`
		Desc     string   `json:"desc"`
		WantErr  bool     `json:"wantErr"`
	} `json:"probes"`
}

func toHash(b []byte) (Hash, bool) {
	var h Hash
	if len(b) != HashSize {
		return h, false
	}
	copy(h[:], b)
	return h, true
}

func TestVerifyInclusion_TransparencyDevProbes(t *testing.T) {
	raw, err := os.ReadFile("testdata/transparency-dev-inclusion-probes.json")
	if err != nil {
		t.Fatal(err)
	}
	var pf probeFile
	if err := json.Unmarshal(raw, &pf); err != nil {
		t.Fatal(err)
	}
	if len(pf.Probes) < 90 {
		t.Fatalf("only %d probes loaded", len(pf.Probes))
	}
	happy, generated := 0, 0
	for _, p := range pf.Probes {
		leaf, okLeaf := toHash(p.LeafHash)
		root, okRoot := toHash(p.Root)
		ok := okLeaf && okRoot
		path := make([]Hash, 0, len(p.Proof))
		for _, c := range p.Proof {
			h, okC := toHash(c)
			ok = ok && okC
			path = append(path, h)
		}
		if p.LeafIdx > math.MaxInt32 || p.TreeSize > math.MaxInt32 {
			ok = false // far beyond any pack (the reference probes use 2^64-1); must be rejected
		}
		if !ok {
			// An index or size out of int range, or a hash of the wrong length cannot even be expressed as an input: such a probe
			// must be one the reference expects to fail.
			if !p.WantErr {
				t.Errorf("%s (%s): valid probe with a hash that is not 32 bytes", p.File, p.Desc)
			}
			continue
		}
		idx, size := int(p.LeafIdx), int(p.TreeSize)
		got := VerifyInclusion(leaf, idx, size, path, root)
		if (got != nil) != p.WantErr {
			t.Errorf("%s (%s): VerifyInclusion error %v, reference wantErr %v", p.File, p.Desc, got, p.WantErr)
		}
		if p.WantErr {
			continue
		}
		happy++
		// Where the probe's tree is a prefix of the CT reference leaves, our generator must
		// produce exactly the reference audit path and root.
		if size > len(ctLeaves) {
			continue
		}
		hashes := make([]Hash, size)
		for i := range hashes {
			hashes[i] = LeafHash(ctLeaves[i])
		}
		if hashes[idx] != leaf {
			continue
		}
		generated++
		mine, err := InclusionProof(hashes, idx)
		if err != nil {
			t.Fatal(err)
		}
		if len(mine) != len(path) {
			t.Errorf("%s: generated path has %d components, reference %d", p.File, len(mine), len(path))
			continue
		}
		for i := range mine {
			if !bytes.Equal(mine[i][:], path[i][:]) {
				t.Errorf("%s: generated path component %d differs from the reference", p.File, i)
			}
		}
		if RootFromLeafHashes(hashes) != root {
			t.Errorf("%s: root differs from the reference", p.File)
		}
	}
	if happy < 5 || generated < 4 {
		t.Fatalf("too few valid probes exercised: %d valid, %d compared with the generator", happy, generated)
	}
}
