package build

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/thought-machine/please/src/core"
	"github.com/thought-machine/please/src/fs"
)

func newFilegroupTarget(state *core.BuildState, label string) *core.BuildTarget {
	target := core.NewBuildTarget(core.ParseBuildLabel(label, ""))
	target.IsFilegroup = true
	state.Graph.AddTarget(target)
	return target
}

func writeTestFile(t *testing.T, path, contents string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), core.DirPermissions))
	require.NoError(t, os.WriteFile(path, []byte(contents), 0644))
}

func TestFilegroupBuilderDistinctPathsConcurrently(t *testing.T) {
	state, _ := newState("//fg_distinct:all")
	target := newFilegroupTarget(state, "//fg_distinct:fg")
	builder := newFilegroupBuilder()
	dir := t.TempDir()

	const n = 64
	for i := 0; i < n; i++ {
		writeTestFile(t, filepath.Join(dir, "src", fmt.Sprintf("f%d", i)), fmt.Sprintf("file %d", i))
	}
	var wg sync.WaitGroup
	results := make([]bool, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = builder.Build(state, target, filepath.Join(dir, "src", fmt.Sprintf("f%d", i)), filepath.Join(dir, "out", fmt.Sprintf("f%d", i)))
		}(i)
	}
	wg.Wait()
	for i := 0; i < n; i++ {
		assert.NoError(t, errs[i])
		assert.True(t, results[i], "file %d should have been built", i)
		b, err := os.ReadFile(filepath.Join(dir, "out", fmt.Sprintf("f%d", i)))
		assert.NoError(t, err)
		assert.Equal(t, fmt.Sprintf("file %d", i), string(b))
	}
	assert.Len(t, builder.built, n)
	assert.Empty(t, builder.pending)
}

// TestFilegroupBuilderDoesNotSerialiseDistinctPaths checks that an in-progress build of one output
// does not block building a different one, and that callers for the in-progress output wait for it.
func TestFilegroupBuilderDoesNotSerialiseDistinctPaths(t *testing.T) {
	state, _ := newState("//fg_serial:all")
	target := newFilegroupTarget(state, "//fg_serial:fg")
	builder := newFilegroupBuilder()
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	writeTestFile(t, src, "contents")
	blocked := filepath.Join(dir, "blocked")
	free := filepath.Join(dir, "free")

	// Simulate another goroutine being midway through building 'blocked'.
	ch := make(chan struct{})
	builder.pending[blocked] = ch

	waiterDone := make(chan bool, 1)
	go func() {
		changed, err := builder.Build(state, target, src, blocked)
		assert.NoError(t, err)
		waiterDone <- changed
	}()

	// Building a different path must complete while 'blocked' is still in progress.
	freeDone := make(chan struct{})
	go func() {
		changed, err := builder.Build(state, target, src, free)
		assert.NoError(t, err)
		assert.True(t, changed)
		close(freeDone)
	}()
	select {
	case <-freeDone:
	case <-time.After(10 * time.Second):
		t.Fatal("building a distinct path was blocked by an in-progress build")
	}
	assert.True(t, fs.FileExists(free))

	// The caller for 'blocked' must still be waiting.
	select {
	case <-waiterDone:
		t.Fatal("caller for an in-progress output didn't wait for it")
	case <-time.After(50 * time.Millisecond):
	}

	// Now "finish" the original build. The waiter should take its result rather than building again.
	builder.mutex.Lock()
	builder.built[blocked] = true
	delete(builder.pending, blocked)
	builder.mutex.Unlock()
	close(ch)
	select {
	case changed := <-waiterDone:
		assert.True(t, changed)
	case <-time.After(10 * time.Second):
		t.Fatal("waiter never returned")
	}
	assert.False(t, fs.PathExists(blocked), "waiter should not have built the file itself")
}

// TestFilegroupBuilderSerialisesDirectoryOutputs checks that a directory output waits for in-flight file
// outputs, since another filegroup's output file may live inside the directory being replaced.
func TestFilegroupBuilderSerialisesDirectoryOutputs(t *testing.T) {
	state, _ := newState("//fg_tree:all")
	target := newFilegroupTarget(state, "//fg_tree:fg")
	builder := newFilegroupBuilder()
	dir := t.TempDir()
	srcDir := filepath.Join(dir, "srcdir")
	writeTestFile(t, filepath.Join(srcDir, "x.txt"), "contents")

	// Simulate a file output being midway through building.
	builder.treeLock.RLock()
	done := make(chan error, 1)
	go func() {
		_, err := builder.Build(state, target, srcDir, filepath.Join(dir, "out"))
		done <- err
	}()
	select {
	case <-done:
		builder.treeLock.RUnlock()
		t.Fatal("directory output built while a file output was in progress")
	case <-time.After(50 * time.Millisecond):
	}
	builder.treeLock.RUnlock()
	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("directory output never built")
	}
	assert.True(t, fs.FileExists(filepath.Join(dir, "out", "x.txt")))
}

func TestFilegroupBuilderSameDestinationBuiltOnce(t *testing.T) {
	state, _ := newState("//fg_same:all")
	builder := newFilegroupBuilder()
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	writeTestFile(t, src, "shared contents")
	out := filepath.Join(dir, "out", "shared")

	const n = 64
	var wg sync.WaitGroup
	results := make([]bool, n)
	errs := make([]error, n)
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		// Many distinct filegroups all outputting the same file.
		target := newFilegroupTarget(state, fmt.Sprintf("//fg_same:fg%d", i))
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i], errs[i] = builder.Build(state, target, src, out)
		}(i)
	}
	close(start)
	wg.Wait()
	for i := 0; i < n; i++ {
		assert.NoError(t, errs[i])
		// If the file had been built more than once, later builds would have found it already
		// in place and reported it unchanged. All callers must get the first build's result.
		assert.True(t, results[i], "caller %d should see the file as changed", i)
	}
	b, err := os.ReadFile(out)
	assert.NoError(t, err)
	assert.Equal(t, "shared contents", string(b))
	assert.Equal(t, map[string]bool{out: true}, builder.built)
	assert.Empty(t, builder.pending)

	// A later build of the same output still returns the original result.
	changed, err := builder.Build(state, newFilegroupTarget(state, "//fg_same:late"), src, out)
	assert.NoError(t, err)
	assert.True(t, changed)
}

func TestFilegroupBuilderUnchanged(t *testing.T) {
	state, _ := newState("//fg_unchanged:all")
	target := newFilegroupTarget(state, "//fg_unchanged:fg")
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	writeTestFile(t, src, "contents")
	out := filepath.Join(dir, "out")

	changed, err := newFilegroupBuilder().Build(state, target, src, out)
	assert.NoError(t, err)
	assert.True(t, changed)
	// A subsequent build finds the hardlinked output and does nothing.
	// Each step uses a fresh state to simulate a new build (the PathHasher memoises hashes within one).
	state, _ = newState("//fg_unchanged:all")
	changed, err = newFilegroupBuilder().Build(state, target, src, out)
	assert.NoError(t, err)
	assert.False(t, changed)

	// A separate file with identical contents is also considered unchanged.
	require.NoError(t, os.Remove(out))
	writeTestFile(t, out, "contents")
	state, _ = newState("//fg_unchanged:all")
	changed, err = newFilegroupBuilder().Build(state, target, src, out)
	assert.NoError(t, err)
	assert.False(t, changed)

	// Different contents get replaced.
	require.NoError(t, os.Remove(out))
	writeTestFile(t, out, "different")
	state, _ = newState("//fg_unchanged:all")
	changed, err = newFilegroupBuilder().Build(state, target, src, out)
	assert.NoError(t, err)
	assert.True(t, changed)
	b, err := os.ReadFile(out)
	assert.NoError(t, err)
	assert.Equal(t, "contents", string(b))
}

func TestFilegroupBuilderSymlinkAndDirectory(t *testing.T) {
	state, _ := newState("//fg_symlink:all")
	target := newFilegroupTarget(state, "//fg_symlink:fg")
	dir := t.TempDir()
	srcDir := filepath.Join(dir, "srcdir")
	writeTestFile(t, filepath.Join(srcDir, "a"), "a")
	writeTestFile(t, filepath.Join(srcDir, "sub", "b"), "b")
	require.NoError(t, os.Symlink("a", filepath.Join(srcDir, "link")))
	require.NoError(t, os.Symlink("srcdir/a", filepath.Join(dir, "toplink")))

	builder := newFilegroupBuilder()
	changed, err := builder.Build(state, target, srcDir, filepath.Join(dir, "outdir"))
	assert.NoError(t, err)
	assert.True(t, changed)
	assert.True(t, fs.FileExists(filepath.Join(dir, "outdir", "a")))
	assert.True(t, fs.FileExists(filepath.Join(dir, "outdir", "sub", "b")))
	assert.True(t, fs.IsSymlink(filepath.Join(dir, "outdir", "link")))

	// A symlink source is recreated as an equivalent symlink.
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "linkout"), core.DirPermissions))
	changed, err = builder.Build(state, target, filepath.Join(dir, "toplink"), filepath.Join(dir, "linkout", "toplink"))
	assert.NoError(t, err)
	assert.True(t, changed)
	dest, err := os.Readlink(filepath.Join(dir, "linkout", "toplink"))
	assert.NoError(t, err)
	assert.Equal(t, "srcdir/a", dest)
}

func TestFilegroupBuilderMissingInput(t *testing.T) {
	state, _ := newState("//fg_missing:all")
	target := newFilegroupTarget(state, "//fg_missing:fg")
	dir := t.TempDir()
	builder := newFilegroupBuilder()
	_, err := builder.Build(state, target, filepath.Join(dir, "nope"), filepath.Join(dir, "out"))
	assert.Error(t, err)
	assert.Empty(t, builder.built)
	assert.Empty(t, builder.pending)
}

func TestFilegroupOutputHashIsLazy(t *testing.T) {
	state, target := newState("//package1:fg_lazy_hash")
	target.IsFilegroup = true
	target.AddSource(core.FileLabel{File: "src5", Package: "package1"})
	require.NoError(t, os.RemoveAll("plz-out/gen/package1/src5"))

	require.NoError(t, buildTarget(t.Context(), state, target, false))
	assert.Equal(t, core.Built, target.State())

	// The output hash should not have been eagerly calculated...
	hasher := state.TargetHasher.(*targetHasher)
	hasher.mutex.RLock()
	_, present := hasher.hashes[target]
	hasher.mutex.RUnlock()
	assert.False(t, present, "output hash should not be calculated eagerly")

	// ...but is still available on demand.
	h, err := state.TargetHasher.OutputHash(target)
	assert.NoError(t, err)
	expected, err := outputHash(target, target.FullOutputs(state.Graph), state.PathHasher, nil)
	assert.NoError(t, err)
	assert.Equal(t, expected, h)
}

func TestFilegroupHashesStillVerified(t *testing.T) {
	state, target := newState("//package1:fg_bad_hash")
	state.VerifyHashes = true
	target.IsFilegroup = true
	target.AddSource(core.FileLabel{File: "src5", Package: "package1"})
	target.Hashes = []string{"0000000000000000000000000000000000000000"}
	require.NoError(t, os.RemoveAll("plz-out/gen/package1/src5"))

	assert.Error(t, buildTarget(t.Context(), state, target, false))
}

func TestCheckFilegroupOutputsSetsBinaryPermissions(t *testing.T) {
	state, target := newState("//package1:fg_bin_perms")
	target.IsFilegroup = true
	target.IsBinary = true
	// Filegroup outputs are derived from their sources.
	target.AddSource(core.FileLabel{File: "fg_bin_perms_out", Package: "package1"})
	target.AddSource(core.FileLabel{File: "fg_bin_perms_dir", Package: "package1"})
	file := "plz-out/bin/package1/fg_bin_perms_out"
	nested := "plz-out/bin/package1/fg_bin_perms_dir/nested"
	writeTestFile(t, file, "#!/bin/sh")
	writeTestFile(t, nested, "#!/bin/sh")
	t.Cleanup(func() {
		os.RemoveAll(file)
		os.RemoveAll(filepath.Dir(nested))
	})

	require.NoError(t, checkFilegroupOutputs(state, target))
	for _, path := range []string{file, nested} {
		info, err := os.Stat(path)
		require.NoError(t, err)
		assert.Equal(t, target.OutMode(), info.Mode().Perm(), path)
	}
}
