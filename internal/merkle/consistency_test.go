package merkle

import (
	"encoding/json"
	"math"
	"os"
	"testing"
)

// Independent consistency-proof vectors: the probes of the transparency-dev/merkle reference
// implementation (testdata/transparency-dev-consistency-probes.json records the source commit,
// access date and licence). Each probe is two tree sizes, two roots and a proof, valid or
// deliberately broken (swapped roots, bit flips, truncated or padded proofs, wrong sizes).
type consistencyProbeFile struct {
	Source string `json:"source"`
	Probes []struct {
		File    string   `json:"file"`
		Size1   uint64   `json:"size1"`
		Size2   uint64   `json:"size2"`
		Root1   []byte   `json:"root1"`
		Root2   []byte   `json:"root2"`
		Proof   [][]byte `json:"proof"`
		Desc    string   `json:"desc"`
		WantErr bool     `json:"wantErr"`
	} `json:"probes"`
}

func TestVerifyConsistency_TransparencyDevProbes(t *testing.T) {
	raw, err := os.ReadFile("testdata/transparency-dev-consistency-probes.json")
	if err != nil {
		t.Fatal(err)
	}
	var pf consistencyProbeFile
	if err := json.Unmarshal(raw, &pf); err != nil {
		t.Fatal(err)
	}
	if len(pf.Probes) < 90 {
		t.Fatalf("only %d probes loaded", len(pf.Probes))
	}
	happy, generated := 0, 0
	for _, p := range pf.Probes {
		r1, ok1 := toHash(p.Root1)
		r2, ok2 := toHash(p.Root2)
		ok := ok1 && ok2 && p.Size1 <= math.MaxInt32 && p.Size2 <= math.MaxInt32
		proof := make([]Hash, 0, len(p.Proof))
		for _, c := range p.Proof {
			h, okC := toHash(c)
			ok = ok && okC
			proof = append(proof, h)
		}
		if !ok {
			// One reference probe uses equal placeholder roots that are not 32 bytes long ("don't
			// care") to say that equal sizes, equal roots and an empty proof are consistent; our
			// API takes 32-byte roots, so the same case is checked with two equal hashes.
			if !p.WantErr && p.Size1 == p.Size2 && string(p.Root1) == string(p.Root2) && len(p.Proof) == 0 {
				var same Hash
				if err := VerifyConsistency(int(p.Size1), int(p.Size2), nil, same, same); err != nil {
					t.Errorf("%s (%s): %v", p.File, p.Desc, err)
				}
				continue
			}
			if !p.WantErr {
				t.Errorf("%s (%s): valid probe that cannot be expressed", p.File, p.Desc)
			}
			continue
		}
		m, n := int(p.Size1), int(p.Size2)
		got := VerifyConsistency(m, n, proof, r1, r2)
		if (got != nil) != p.WantErr {
			t.Errorf("%s (%s): VerifyConsistency error %v, reference wantErr %v", p.File, p.Desc, got, p.WantErr)
		}
		if p.WantErr {
			continue
		}
		happy++
		// Where both trees are prefixes of the CT reference leaves, our generator must produce
		// exactly the reference proof and roots.
		if n > len(ctLeaves) {
			continue
		}
		hashes := make([]Hash, n)
		for i := range hashes {
			hashes[i] = LeafHash(ctLeaves[i])
		}
		if RootFromLeafHashes(hashes[:m]) != r1 || RootFromLeafHashes(hashes) != r2 {
			continue
		}
		generated++
		mine, err := ConsistencyProof(hashes, m)
		if err != nil {
			t.Fatal(err)
		}
		if len(mine) != len(proof) {
			t.Errorf("%s: generated proof has %d components, reference %d", p.File, len(mine), len(proof))
			continue
		}
		for i := range mine {
			if mine[i] != proof[i] {
				t.Errorf("%s: generated proof component %d differs from the reference", p.File, i)
			}
		}
	}
	if happy < 5 || generated < 4 {
		t.Fatalf("too few valid probes exercised: %d valid, %d compared with the generator", happy, generated)
	}
}

// Every proof our generator makes verifies, and any change to it, to a root or to a size fails.
func TestConsistencyProof_AllSizesAndTampering(t *testing.T) {
	const max = 70
	hashes := make([]Hash, max)
	for i := range hashes {
		hashes[i] = LeafHash([]byte{byte(i), byte(i >> 8), 0x5a})
	}
	for n := 1; n <= max; n++ {
		newRoot := RootFromLeafHashes(hashes[:n])
		for m := 1; m <= n; m++ {
			oldRoot := RootFromLeafHashes(hashes[:m])
			proof, err := ConsistencyProof(hashes[:n], m)
			if err != nil {
				t.Fatal(err)
			}
			if err := VerifyConsistency(m, n, proof, oldRoot, newRoot); err != nil {
				t.Fatalf("m=%d n=%d: %v", m, n, err)
			}
			if m == n {
				if len(proof) != 0 {
					t.Fatalf("m=n=%d: non-empty proof", n)
				}
				continue
			}
			// A different old root (another history) fails.
			bad := oldRoot
			bad[0] ^= 1
			if VerifyConsistency(m, n, proof, bad, newRoot) == nil {
				t.Fatalf("m=%d n=%d: accepted a changed old root", m, n)
			}
			bad = newRoot
			bad[31] ^= 0x80
			if VerifyConsistency(m, n, proof, oldRoot, bad) == nil {
				t.Fatalf("m=%d n=%d: accepted a changed new root", m, n)
			}
			for i := range proof {
				p2 := append([]Hash(nil), proof...)
				p2[i][7] ^= 4
				if VerifyConsistency(m, n, p2, oldRoot, newRoot) == nil {
					t.Fatalf("m=%d n=%d: accepted a proof with component %d changed", m, n, i)
				}
			}
			if VerifyConsistency(m, n, proof[:len(proof)-1], oldRoot, newRoot) == nil {
				t.Fatalf("m=%d n=%d: accepted a truncated proof", m, n)
			}
			if VerifyConsistency(m, n, append(append([]Hash(nil), proof...), newRoot), oldRoot, newRoot) == nil {
				t.Fatalf("m=%d n=%d: accepted a padded proof", m, n)
			}
			// The same proof does not link the old head to the next, larger tree.
			if n < max && VerifyConsistency(m, n+1, proof, oldRoot, RootFromLeafHashes(hashes[:n+1])) == nil {
				t.Fatalf("m=%d n=%d: accepted the proof for a larger tree", m, n)
			}
			// An edited leaf inside the old tree: the new tree no longer extends the old one.
			edited := append([]Hash(nil), hashes[:n]...)
			edited[m-1][3] ^= 1
			if VerifyConsistency(m, n, proof, oldRoot, RootFromLeafHashes(edited)) == nil {
				t.Fatalf("m=%d n=%d: accepted a new tree whose old part was edited", m, n)
			}
		}
	}
	if _, err := ConsistencyProof(hashes[:3], 0); err == nil {
		t.Fatal("a proof from size 0 was produced")
	}
	if _, err := ConsistencyProof(hashes[:3], 4); err == nil {
		t.Fatal("a proof with m > n was produced")
	}
}
