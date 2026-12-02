package fs

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHash(t *testing.T) {
	wd, err := os.Getwd()
	require.NoError(t, err)
	h := NewPathHasher(wd, true, sha1.New, "")
	b1, err1 := h.Hash("src/fs/test_data/test_subfolder1/a.txt", false, false, false)
	b2, err2 := h.Hash("src/fs/test_data/test_subfolder1/a.txt", false, false, false)
	assert.NoError(t, err1)
	assert.NoError(t, err2)
	assert.EqualValues(t, b1, b2)
}

func TestCopyHash(t *testing.T) {
	wd, err := os.Getwd()
	require.NoError(t, err)
	h := NewPathHasher(wd, true, sha1.New, "")
	b1, err1 := h.Hash("src/fs/test_data/test_subfolder1/a.txt", false, false, false)
	h.CopyHash("src/fs/test_data/test_subfolder1/a.txt", "doesnt_exist.txt")
	b2, err2 := h.Hash("doesnt_exist.txt", false, false, false)
	assert.NoError(t, err1)
	assert.NoError(t, err2)
	assert.EqualValues(t, b1, b2)
}

func TestSetHash(t *testing.T) {
	wd, err := os.Getwd()
	require.NoError(t, err)
	h := NewPathHasher(wd, true, sha1.New, "")
	b1, err1 := h.Hash("src/fs/test_data/test_subfolder1/a.txt", false, false, false)
	h.SetHash("doesnt_exist.txt", b1)
	b2, err2 := h.Hash("doesnt_exist.txt", false, false, false)
	assert.NoError(t, err1)
	assert.NoError(t, err2)
	assert.EqualValues(t, b1, b2)
}

func TestHashConstructorSHA1(t *testing.T) {
	wd, err := os.Getwd()
	require.NoError(t, err)
	h := NewPathHasher(wd, true, sha1.New, "")
	b, err := h.Hash("src/fs/test_data/test_subfolder1/a.txt", false, false, false)
	assert.NoError(t, err)
	assert.Equal(t, "da39a3ee5e6b4b0d3255bfef95601890afd80709", hex.EncodeToString(b))
}

func TestHashConstructorSHA256(t *testing.T) {
	wd, err := os.Getwd()
	require.NoError(t, err)
	h := NewPathHasher(wd, true, sha256.New, "_256")
	b, err := h.Hash("src/fs/test_data/test_subfolder1/a.txt", false, false, false)
	assert.NoError(t, err)
	assert.Equal(t, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", hex.EncodeToString(b))
}

func TestHashLastModified(t *testing.T) {
	wd, err := os.Getwd()
	require.NoError(t, err)
	h := NewPathHasher(wd, true, sha256.New, "_256")
	path := "src/fs/test_data/test_subfolder1/a.txt"
	// Truncate to seconds since some filesystems seem not to support sub-second precision
	modTime := time.Now().UTC().Truncate(time.Second)
	err = os.Chtimes(path, modTime, modTime)
	require.NoError(t, err)

	sha256Hash := sha256.New()
	sha256Hash.Write([]byte(modTime.Format(timeFormat)))
	expected := sha256Hash.Sum(nil)

	b, err := h.Hash("src/fs/test_data/test_subfolder1/a.txt", false, false, true)
	assert.NoError(t, err)
	assert.Equal(t, hex.EncodeToString(expected), hex.EncodeToString(b))
}

func TestHashConcurrent(t *testing.T) {
	dir := t.TempDir()
	const numFiles = 200
	paths := make([]string, numFiles)
	expected := make([][]byte, numFiles)
	for i := range paths {
		paths[i] = filepath.Join(dir, fmt.Sprintf("file%d", i))
		// Make some of them bigger than a single read buffer.
		contents := bytes.Repeat([]byte(fmt.Sprintf("contents of %d\n", i)), 1+i*100)
		require.NoError(t, os.WriteFile(paths[i], contents, 0644))
		h := sha1.Sum(contents)
		expected[i] = h[:]
	}
	hasher := NewPathHasher("/nonexistent-root", false, sha1.New, "sha1")
	var wg sync.WaitGroup
	for w := 0; w < 16; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for j := 0; j < numFiles*3; j++ {
				i := (j*7 + w) % numFiles
				// Mix of memoised lookups, forced recalculations & hash moves.
				h, err := hasher.Hash(paths[i], j%5 == 0, false, false)
				assert.NoError(t, err)
				assert.Equal(t, expected[i], h)
				if j%11 == 0 {
					hasher.CopyHash(paths[i], paths[i]+".copy")
				}
			}
		}(w)
	}
	wg.Wait()
	for i, path := range paths {
		h, err := hasher.Hash(path, false, false, false)
		require.NoError(t, err)
		assert.Equal(t, expected[i], h)
	}
}
