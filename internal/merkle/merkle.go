// Package merkle implements the Merkle Tree Hash and inclusion proofs defined in RFC 6962 §2.1
// (Certificate Transparency), using SHA-256.
//
// EvidenceMesh puts one leaf per evidence item (the canonical JSON of the item's record) into a
// tree whose root is written into the signed run manifest. An inclusion proof then shows that a
// single item belonged to a signed run without disclosing the other items.
//
// Domain separation (RFC 6962): leaf = SHA-256(0x00 || data), node = SHA-256(0x01 || left || right).
// This prevents an attacker from presenting an internal node as a leaf (second-preimage attack).
package merkle

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
)

// HashSize is the size of every hash in the tree.
const HashSize = sha256.Size

// Hash is a SHA-256 digest.
type Hash = [HashSize]byte

// LeafHash returns SHA-256(0x00 || data).
func LeafHash(data []byte) Hash {
	h := sha256.New()
	h.Write([]byte{0x00})
	h.Write(data)
	var out Hash
	copy(out[:], h.Sum(nil))
	return out
}

// nodeHash returns SHA-256(0x01 || left || right).
func nodeHash(left, right Hash) Hash {
	h := sha256.New()
	h.Write([]byte{0x01})
	h.Write(left[:])
	h.Write(right[:])
	var out Hash
	copy(out[:], h.Sum(nil))
	return out
}

// Root computes the RFC 6962 Merkle Tree Hash over leaf data in the given order.
// The hash of an empty tree is SHA-256 of the empty string.
func Root(leaves [][]byte) Hash {
	hashes := make([]Hash, len(leaves))
	for i, l := range leaves {
		hashes[i] = LeafHash(l)
	}
	return RootFromLeafHashes(hashes)
}

// RootFromLeafHashes computes the tree hash when leaf hashes are already known.
func RootFromLeafHashes(hashes []Hash) Hash {
	if len(hashes) == 0 {
		return sha256.Sum256(nil)
	}
	return mth(hashes)
}

func mth(h []Hash) Hash {
	if len(h) == 1 {
		return h[0]
	}
	k := splitPoint(len(h))
	return nodeHash(mth(h[:k]), mth(h[k:]))
}

// splitPoint returns the largest power of two strictly less than n (n >= 2).
func splitPoint(n int) int {
	k := 1
	for k<<1 < n {
		k <<= 1
	}
	return k
}

// InclusionProof returns the RFC 6962 audit path for leaf index m in a tree of the given leaf hashes.
func InclusionProof(hashes []Hash, m int) ([]Hash, error) {
	if m < 0 || m >= len(hashes) {
		return nil, fmt.Errorf("merkle: leaf index %d out of range [0,%d)", m, len(hashes))
	}
	return path(m, hashes), nil
}

func path(m int, d []Hash) []Hash {
	if len(d) == 1 {
		return nil
	}
	k := splitPoint(len(d))
	if m < k {
		return append(path(m, d[:k]), mth(d[k:]))
	}
	return append(path(m-k, d[k:]), mth(d[:k]))
}

// ErrProofInvalid is returned when an inclusion proof does not reproduce the expected root.
var ErrProofInvalid = errors.New("merkle: inclusion proof does not match root")

// VerifyInclusion checks that leafHash is at index in a tree of size treeSize with the given root,
// using the verification algorithm from RFC 9162 §2.1.3.2 (equivalent to RFC 6962 audit paths).
func VerifyInclusion(leafHash Hash, index, treeSize int, proof []Hash, root Hash) error {
	if index < 0 || index >= treeSize {
		return fmt.Errorf("merkle: index %d out of range for tree size %d", index, treeSize)
	}
	fn, sn := index, treeSize-1
	r := leafHash
	for _, p := range proof {
		if sn == 0 {
			return ErrProofInvalid // proof longer than the path
		}
		if fn&1 == 1 || fn == sn {
			r = nodeHash(p, r)
			if fn&1 == 0 {
				for fn&1 == 0 && fn != 0 {
					fn >>= 1
					sn >>= 1
				}
			}
		} else {
			r = nodeHash(r, p)
		}
		fn >>= 1
		sn >>= 1
	}
	if sn != 0 || !bytes.Equal(r[:], root[:]) {
		return ErrProofInvalid
	}
	return nil
}

// ConsistencyProof returns the RFC 6962 §2.1.2 consistency proof that the tree of the first m
// leaf hashes is a prefix of the tree of all of hashes: the PROOF(m, D[n]) of the RFC, built with
// its SUBPROOF recursion. It needs 0 < m <= len(hashes); for m == len(hashes) the proof is empty.
// A tree of size 0 has no consistency proof (RFC 6962 defines proofs for 0 < m < n only; every
// tree trivially extends the empty one, and callers handle that case themselves).
func ConsistencyProof(hashes []Hash, m int) ([]Hash, error) {
	if m <= 0 || m > len(hashes) {
		return nil, fmt.Errorf("merkle: consistency proof needs 0 < m <= n (m=%d, n=%d)", m, len(hashes))
	}
	return subproof(m, hashes, true), nil
}

// subproof is SUBPROOF(m, D[n], b) of RFC 6962 §2.1.2. b says whether the subtree D[0:m] is the
// one whose root the verifier already holds (then its hash is not repeated in the proof).
func subproof(m int, d []Hash, b bool) []Hash {
	n := len(d)
	if m == n {
		if b {
			return nil
		}
		return []Hash{mth(d)}
	}
	k := splitPoint(n)
	if m <= k {
		return append(subproof(m, d[:k], b), mth(d[k:]))
	}
	return append(subproof(m-k, d[k:], false), mth(d[:k]))
}

// ErrConsistencyInvalid is returned when a consistency proof does not link the two roots.
var ErrConsistencyInvalid = errors.New("merkle: consistency proof does not link the two tree heads")

// VerifyConsistency checks that a tree of size first with root firstRoot is a prefix of the tree
// of size second with root secondRoot, using the verification algorithm of RFC 9162 §2.1.4.2
// (which checks RFC 6962 consistency proofs). It needs 0 < first <= second; equal sizes need an
// empty proof and equal roots. Following the transparency-dev/merkle reference implementation, a
// first size of 0 is refused: such a "proof" would prove nothing.
func VerifyConsistency(first, second int, proof []Hash, firstRoot, secondRoot Hash) error {
	switch {
	case first <= 0 || second < first:
		return fmt.Errorf("merkle: consistency needs 0 < first <= second (first=%d, second=%d)", first, second)
	case first == second:
		if len(proof) != 0 || firstRoot != secondRoot {
			return ErrConsistencyInvalid
		}
		return nil
	case len(proof) == 0:
		return ErrConsistencyInvalid // RFC 9162 §2.1.4.2 step 1
	}
	// Step 2: when first is an exact power of two, the old root is the first node of the path.
	path := proof
	if first&(first-1) == 0 {
		path = append([]Hash{firstRoot}, proof...)
	}
	// Steps 3-4.
	fn, sn := first-1, second-1
	for fn&1 == 1 {
		fn >>= 1
		sn >>= 1
	}
	// Step 5.
	fr, sr := path[0], path[0]
	// Step 6.
	for _, c := range path[1:] {
		if sn == 0 {
			return ErrConsistencyInvalid // proof longer than the path
		}
		if fn&1 == 1 || fn == sn {
			fr = nodeHash(c, fr)
			sr = nodeHash(c, sr)
			if fn&1 == 0 {
				for fn&1 == 0 && fn != 0 {
					fn >>= 1
					sn >>= 1
				}
			}
		} else {
			sr = nodeHash(sr, c)
		}
		fn >>= 1
		sn >>= 1
	}
	// Step 7.
	if sn != 0 || fr != firstRoot || sr != secondRoot {
		return ErrConsistencyInvalid
	}
	return nil
}
