// Package detrand is a tiny deterministic pseudo-random generator used to expand fixture
// generators. It is deliberately simple so an independent verifier can re-implement it:
//
//	block_i = SHA-256(seed || uint64_be(i))   for i = 0, 1, 2, …
//
// and each Uint64 call consumes the next 8 bytes (big-endian) of the concatenated blocks.
// It is NOT cryptographically secure randomness and must never be used for keys or nonces.
package detrand

import (
	"crypto/sha256"
	"encoding/binary"
)

// Source is a deterministic stream of pseudo-random values.
type Source struct {
	seed  []byte
	block [sha256.Size]byte
	ctr   uint64
	off   int
}

// New returns a Source for the given seed bytes.
func New(seed []byte) *Source {
	s := &Source{seed: append([]byte(nil), seed...), off: sha256.Size}
	return s
}

// NewFromStrings derives a seed from the SHA-256 of the parts joined with a 0x00 separator.
func NewFromStrings(parts ...string) *Source {
	h := sha256.New()
	for i, p := range parts {
		if i > 0 {
			h.Write([]byte{0})
		}
		h.Write([]byte(p))
	}
	return New(h.Sum(nil))
}

func (s *Source) refill() {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], s.ctr)
	h := sha256.New()
	h.Write(s.seed)
	h.Write(buf[:])
	copy(s.block[:], h.Sum(nil))
	s.ctr++
	s.off = 0
}

// Uint64 returns the next 64 pseudo-random bits.
func (s *Source) Uint64() uint64 {
	if s.off+8 > sha256.Size {
		s.refill()
	}
	v := binary.BigEndian.Uint64(s.block[s.off : s.off+8])
	s.off += 8
	return v
}

// IntN returns a value in [0, n) using rejection sampling (no modulo bias). n must be > 0.
func (s *Source) IntN(n int) int {
	if n <= 0 {
		panic("detrand: IntN with n <= 0")
	}
	un := uint64(n)
	limit := ^uint64(0) - (^uint64(0) % un)
	for {
		v := s.Uint64()
		if v < limit {
			return int(v % un) //nolint:gosec // v % un < n, and n is an int
		}
	}
}

// Pick returns a pseudo-random element of xs.
func Pick[T any](s *Source, xs []T) T {
	return xs[s.IntN(len(xs))]
}
