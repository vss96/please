package build

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/thought-machine/please/src/core"
)

// buildHashFilegroup is the in-process equivalent of the command on hash_filegroup() rules, which
// is used for local builds to avoid spawning several processes per file. Remote builds still run
// the command, so the two must produce identical outputs.
//
// For each source (in $SRCS order) it links the file into the rule's output directory with the
// name that the shell command would produce; see hashedFilename.
func buildHashFilegroup(state *core.BuildState, target *core.BuildTarget) error {
	if len(target.OutputDirectories) != 1 {
		return fmt.Errorf("hash_filegroup %s should have a single output directory, has %d", target.Label, len(target.OutputDirectories))
	}
	outDir := filepath.Join(target.TmpDir(), target.OutputDirectories[0].Dir())
	if err := os.MkdirAll(outDir, core.DirPermissions); err != nil {
		return err
	}
	paths := target.AllSourcePaths(state.Graph)
	fullPaths := target.AllSourceFullPaths(state.Graph)
	for i, path := range paths {
		src := fullPaths[i]
		hash, err := sha256File(src)
		if err != nil {
			return fmt.Errorf("failed to hash %s: %w", src, err)
		}
		dest := filepath.Join(outDir, hashedFilename(filepath.Base(path), hash))
		// The command uses mv, so a later source with the same output name wins. That implies
		// identical content, but replicate it anyway.
		if err := os.Remove(dest); err != nil && !os.IsNotExist(err) {
			return err
		}
		if err := core.PrepareSource(src, dest); err != nil {
			return err
		}
	}
	return nil
}

// hashedFilename returns the output name for a file in a hash_filegroup. It matches the shell
// expansion "${B%.*}-${HASH}.${B##*.}": the stem is everything before the last '.' and the
// extension everything after it. If there is no '.', both are the whole name.
func hashedFilename(base, hash string) string {
	stem, ext := base, base
	if idx := strings.LastIndexByte(base, '.'); idx != -1 {
		stem, ext = base[:idx], base[idx+1:]
	}
	return stem + "-" + hash + "." + ext
}

// sha256File returns the hex-encoded SHA-256 of the given file's contents.
func sha256File(filename string) (string, error) {
	f, err := os.Open(filename)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
