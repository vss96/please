package build

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/thought-machine/please/src/core"
)

// hashFilegroupCommand is the command from hash_filegroup() in rules/misc_rules.build_defs.
const hashFilegroupCommand = `mkdir _out && ` +
	`SHA256CMD="$(command -v sha256sum || echo shasum)" && ` +
	`SHA256ARGS="$(command -v sha256sum >/dev/null || echo '-a 256')" && ` +
	`for S in $SRCS; do ` +
	`    B="$(basename $S)" && ` +
	`    HASH="$(${SHA256CMD} ${SHA256ARGS} $S | cut -d " " -f 1)" && ` +
	`    mv "$S" "_out/${B%.*}-${HASH}.${B##*.}"; ` +
	`done`

func TestHashedFilename(t *testing.T) {
	const h = "abc123"
	for base, expected := range map[string]string{
		"test.txt":    "test-abc123.txt",
		"noext":       "noext-abc123.noext",
		".dotfile":    "-abc123.dotfile",
		"x.tar.gz":    "x.tar-abc123.gz",
		"trailing.":   "trailing-abc123.",
		"a.b.c.d.txt": "a.b.c.d-abc123.txt",
	} {
		assert.Equal(t, expected, hashedFilename(base, h), base)
	}
}

func TestSha256File(t *testing.T) {
	// This is the same file and hash as test/filegroup/hash_filegroup_test.sh uses.
	dir := t.TempDir()
	filename := filepath.Join(dir, "f")
	require.NoError(t, os.WriteFile(filename, []byte("abc"), 0644))
	hash, err := sha256File(filename)
	require.NoError(t, err)
	assert.Equal(t, "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad", hash)
}

// TestHashFilegroupMatchesCommand builds the same hash_filegroup in-process and via its shell
// command and checks the outputs are identical.
func TestHashFilegroupMatchesCommand(t *testing.T) {
	files := map[string]string{
		"test.txt":      "wibble",
		"noext":         "wobble",
		".dotfile":      "dot",
		"x.tar.gz":      "not really a tarball",
		"sub/dup.txt":   "same",
		"other/dup.txt": "same",
	}
	srcs := []string{"test.txt", "noext", ".dotfile", "x.tar.gz", "sub/dup.txt", "other/dup.txt"}

	build := func(pkg string, native bool) map[string]string {
		for name, content := range files {
			path := filepath.Join(pkg, name)
			require.NoError(t, os.MkdirAll(filepath.Dir(path), core.DirPermissions))
			require.NoError(t, os.WriteFile(path, []byte(content), 0644))
		}
		require.NoError(t, os.WriteFile(filepath.Join(pkg, "BUILD_FILE"), nil, 0644))
		state, target := newState("//" + pkg + ":hashed")
		target.Command = hashFilegroupCommand
		target.IsHashFilegroup = native
		target.AddOutputDirectory("_out")
		for _, src := range srcs {
			target.AddSource(core.FileLabel{File: src, Package: pkg})
		}
		require.NoError(t, buildTarget(t.Context(), state, target, false))

		outs := target.Outputs(state.Graph)
		sort.Strings(outs)
		ret := make(map[string]string, len(outs))
		for _, out := range outs {
			content, err := os.ReadFile(filepath.Join(target.OutDir(), out))
			require.NoError(t, err)
			ret[out] = string(content)
		}
		return ret
	}

	native := build("hash_filegroup_native", true)
	shell := build("hash_filegroup_shell", false)
	assert.Equal(t, shell, native)
	assert.Len(t, native, 5) // the two dup.txt files have identical content so share an output
	assert.Equal(t, "wibble", native["test-"+mustSha256(t, "wibble")+".txt"])
	assert.Equal(t, "same", native["dup-"+mustSha256(t, "same")+".txt"])
	assert.Equal(t, "dot", native["-"+mustSha256(t, "dot")+".dotfile"])
	assert.Equal(t, "wobble", native["noext-"+mustSha256(t, "wobble")+".noext"])
	assert.Equal(t, "not really a tarball", native["x.tar-"+mustSha256(t, "not really a tarball")+".gz"])
}

func mustSha256(t *testing.T, content string) string {
	t.Helper()
	filename := filepath.Join(t.TempDir(), "f")
	require.NoError(t, os.WriteFile(filename, []byte(content), 0644))
	hash, err := sha256File(filename)
	require.NoError(t, err)
	return hash
}
