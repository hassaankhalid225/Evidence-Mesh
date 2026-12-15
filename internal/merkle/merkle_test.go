package merkle

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
)

// Test vectors from the Certificate Transparency reference implementation (RFC 6962 trees over
// these eight leaves; root after each prefix length).
var ctLeaves = [][]byte{
	{},
	{0x00},
	{0x10},
	{0x20, 0x21},
	{0x30, 0x31},
	{0x40, 0x41, 0x42, 0x43},
	{0x50, 0x51, 0x52, 0x53, 0x54, 0x55, 0x56, 0x57},
	{0x60, 0x61, 0x62, 0x63, 0x64, 0x65, 0x66, 0x67, 0x68, 0x69, 0x6a, 0x6b, 0x6c, 0x6d, 0x6e, 0x6f},
}

var ctRoots = []string{
	"6e340b9cffb37a989ca544e6bb780a2c78901d3fb33738768511a30617afa01d",
	"fac54203e7cc696cf0dfcb42c92a1d9dbaf70ad9e621f4bd8d98662f00e3c125",
	"aeb6bcfe274b70a14fb067a5e5578264db0fa9b51af5e0ba159158f329e06e77",
	"d37ee418976dd95753c1c73862b9398fa2a2cf9b4ff0fdfe8b30cd95209614b7",
	"4e3bbb1f7b478dcfe71fb631631519a3bca12c9aefca1612bfce4c13a86264d4",
	"76e67dadbcdf1e10e1b74ddc608abd2f98dfb16fbce75277b5232a127f2087ef",
	"ddb89be403809e325750d3d263cd78929c2942b7942a34b77e122c9594a74c8c",
	"5dc9da79a70659a9ad559cb701ded9a2ab9d823aad2f4960cfe370eff4604328",
}

func TestRoot_CTVectors(t *testing.T) {
	for n := 1; n <= len(ctLeaves); n++ {
		got := Root(ctLeaves[:n])
		if hex.EncodeToString(got[:]) != ctRoots[n-1] {
			t.Errorf("size %d: got %x want %s", n, got, ctRoots[n-1])
		}
	}
}

func TestRoot_Empty(t *testing.T) {
	if Root(nil) != sha256.Sum256(nil) {
		t.Fatal("empty tree must hash to SHA-256(\"\")")
	}
}

func TestInclusion_AllIndicesAllSizes(t *testing.T) {
	for size := 1; size <= 70; size++ {
		hashes := make([]Hash, size)
		for i := range hashes {
			hashes[i] = LeafHash([]byte{byte(i), byte(size)})
		}
		root := RootFromLeafHashes(hashes)
		for m := 0; m < size; m++ {
			proof, err := InclusionProof(hashes, m)
			if err != nil {
				t.Fatal(err)
			}
			if err := VerifyInclusion(hashes[m], m, size, proof, root); err != nil {
				t.Fatalf("size %d index %d: %v", size, m, err)
			}
			// Negative cases: wrong leaf, wrong index, tampered proof, truncated proof.
			other := LeafHash([]byte("not in tree"))
			if VerifyInclusion(other, m, size, proof, root) == nil {
				t.Fatalf("size %d index %d: accepted wrong leaf", size, m)
			}
			if size > 1 {
				if VerifyInclusion(hashes[m], (m+1)%size, size, proof, root) == nil && hashes[m] != hashes[(m+1)%size] {
					t.Fatalf("size %d index %d: accepted wrong index", size, m)
				}
				bad := append([]Hash(nil), proof...)
				bad[0][0] ^= 0xff
				if !errors.Is(VerifyInclusion(hashes[m], m, size, bad, root), ErrProofInvalid) {
					t.Fatalf("size %d index %d: accepted tampered proof", size, m)
				}
				if VerifyInclusion(hashes[m], m, size, proof[:len(proof)-1], root) == nil {
					t.Fatalf("size %d index %d: accepted truncated proof", size, m)
				}
			}
		}
	}
}

func TestInclusionProof_OutOfRange(t *testing.T) {
	if _, err := InclusionProof(make([]Hash, 3), 3); err == nil {
		t.Fatal("expected out-of-range error")
	}
}
