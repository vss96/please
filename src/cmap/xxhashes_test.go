package cmap

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestXXHashesEqualComponentsDoNotCancel(t *testing.T) {
	assert.NotEqual(t, XXHashes("", "foo", "foo"), XXHashes("", "bar", "bar"))
	assert.NotEqual(t, XXHashes("go", "", "go"), XXHashes("python", "", "python"))
}

func TestXXHashesIsOrderDependent(t *testing.T) {
	assert.NotEqual(t, XXHashes("", "a", "b"), XXHashes("", "b", "a"))
	assert.NotEqual(t, XXHashes("a", "b", ""), XXHashes("", "b", "a"))
}

func TestXXHashesDeterministic(t *testing.T) {
	assert.Equal(t, XXHashes("x", "y", "z"), XXHashes("x", "y", "z"))
}

// TestXXHashesDefaultTargetDistribution checks that labels shaped like //pkgN:pkgN (where the
// package and target names are equal) spread evenly over the shards of a map.
func TestXXHashesDefaultTargetDistribution(t *testing.T) {
	const n = 1 << 14
	for _, shards := range []uint64{SmallShardCount, DefaultShardCount} {
		t.Run(fmt.Sprint(shards), func(t *testing.T) {
			counts := make([]int, shards)
			for i := 0; i < n; i++ {
				name := fmt.Sprintf("pkg%d", i)
				counts[XXHashes("", name, name)&(shards-1)]++
			}
			expected := n / int(shards)
			for shard, count := range counts {
				// Allow generous slack; with XOR combination every label landed in a single shard.
				assert.Greater(t, count, expected/2, "shard %d is underpopulated", shard)
				assert.Less(t, count, expected*2, "shard %d is overpopulated", shard)
			}
		})
	}
}
