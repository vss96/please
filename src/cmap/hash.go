package cmap

import (
	"math/bits"

	"github.com/cespare/xxhash/v2"
)

// XXHash calculates xxHash for a string, which is a fast high-quality hash function for a Map.
func XXHash(s string) uint64 {
	return xxhash.Sum64String(s)
}

// combineMultiplier is an odd 64-bit constant (2^64 / golden ratio) used to mix component hashes.
const combineMultiplier = 0x9E3779B97F4A7C15

// XXHashes calculates a hash for a series of strings by combining the xxHash of each one.
//
// The combination is order-dependent: it does not simply XOR the component hashes together,
// since that would make it commutative (so ("a", "b") would collide with ("b", "a")) and would
// cause equal components to cancel out (so every label of the form //foo:foo would hash the same).
func XXHashes(s ...string) uint64 {
	var result uint64
	for _, x := range s {
		result = (bits.RotateLeft64(result, 31) ^ xxhash.Sum64String(x)) * combineMultiplier
	}
	return result
}
