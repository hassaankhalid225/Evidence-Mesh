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
