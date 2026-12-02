// Logic relating to building filegroups.
//
// Unlike most targets, filegroups are special in that (1) they are known to the
// system and have a custom implementation and (2) multiple filegroups can output
// the same file. This does lead to a potential race condition where we have to
// be sure to build each output file only once.
// This is implemented by synchronising on each destination path: the first caller
// to request a given output builds it while any others wait for it to finish, but
// outputs at different paths can be built concurrently.

package build

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/thought-machine/please/src/core"
	"github.com/thought-machine/please/src/fs"
)

// Used to ensure we only write our dummy go.mod once.
var goModOnce sync.Once

// Init initialises common resources for the build package.
func Init(state *core.BuildState) {
	theFilegroupBuilder = newFilegroupBuilder()
	state.TargetHasher = newTargetHasher(state)
}

// A filegroupBuilder is a singleton that we have that builds all filegroups.
// This works around the problem where multiple filegroups can output the same
// file, which means that if built simultaneously they can fight with one another.
type filegroupBuilder struct {
	mutex sync.Mutex
	// built records the outputs that have been successfully built, and whether they changed.
	built map[string]bool
	// pending records outputs that are currently being built by another goroutine.
	pending map[string]chan struct{}
	// treeLock keeps directory (and symlink) outputs from building concurrently with any other output,
	// since one filegroup's output directory may contain another's output file. Plain file outputs
	// share it and so still build in parallel with each other.
	treeLock sync.RWMutex
}

func newFilegroupBuilder() *filegroupBuilder {
	return &filegroupBuilder{
		built:   map[string]bool{},
		pending: map[string]chan struct{}{},
	}
}

var theFilegroupBuilder *filegroupBuilder

// isSameFileContent returns true if the file at 'to' already has the same content as 'from'.
// fromInfo is the result of os.Lstat(from), which the caller has already done.
// It also returns whether 'to' exists at all.
func isSameFileContent(state *core.BuildState, hashTimestamp bool, from, to string, fromInfo os.FileInfo) (same, exists bool, err error) {
	if from == to {
		// from and to are the same path (which handles all dirs cases)
		return true, true, nil
	}
	toInfo, err := os.Lstat(to)
	if err != nil {
		return false, !os.IsNotExist(err), nil
	}
	if sameFile(from, to, fromInfo, toInfo) {
		// same inode (hardlinks to the same file)
		return true, true, nil
	}
	h1, err := state.PathHasher.Hash(from, false, true, hashTimestamp)
	if err != nil {
		return false, true, err
	}
	h2, err := state.PathHasher.Hash(to, false, true, hashTimestamp)
	return bytes.Equal(h1, h2), true, err
}

// sameFile returns true if from and to refer to the same underlying file, following symlinks.
// It is equivalent to fs.IsSameFile but reuses the given Lstat results where they aren't symlinks,
// which avoids re-statting them.
func sameFile(from, to string, fromInfo, toInfo os.FileInfo) bool {
	if fromInfo.Mode()&os.ModeSymlink != 0 {
		info, err := os.Stat(from)
		if err != nil {
			return false
		}
		fromInfo = info
	}
	if toInfo.Mode()&os.ModeSymlink != 0 {
		info, err := os.Stat(to)
		if err != nil {
			return false
		}
		toInfo = info
	}
	return os.SameFile(fromInfo, toInfo)
}

// Build builds a single filegroup file. Returns whether any files are changed or should be if there hadn't been an
// error.
func (builder *filegroupBuilder) Build(state *core.BuildState, target *core.BuildTarget, from, to string) (bool, error) {
	// Verify that the source actually exists. It is otherwise possible to get through here
	// without in certain circumstances (basically if another filegroup outputs the same file
	// from a genrule and has been built already, because we have it in builder.built).
	fromInfo, err := os.Lstat(from)
	if err != nil {
		return true, fmt.Errorf("Can't build %s: input %s does not exist", target, from)
	}
	waited := false
	for {
		builder.mutex.Lock()
		if changed, present := builder.built[to]; present {
			builder.mutex.Unlock()
			return changed, nil // File's already been built.
		}
		ch, present := builder.pending[to]
		if !present {
			// We are responsible for building this file.
			ch = make(chan struct{})
			builder.pending[to] = ch
			builder.mutex.Unlock()
			break
		}
		builder.mutex.Unlock()
		// Someone else is building it; wait for them then check again. If they failed, the file won't be
		// in builder.built and we will attempt to build it ourselves.
		<-ch
		waited = true
	}
	if waited {
		// The source may have changed while we waited for the previous owner.
		if fromInfo, err = os.Lstat(from); err != nil {
			return true, fmt.Errorf("Can't build %s: input %s does not exist", target, from)
		}
	}
	// Release waiters in a defer so a panic in build() (recovered by buildTarget) can't strand them.
	// Only a build that returned without error is recorded; waiters retry otherwise.
	succeeded, changed := false, false
	defer func() {
		builder.mutex.Lock()
		if succeeded {
			builder.built[to] = changed
		}
		ch := builder.pending[to]
		delete(builder.pending, to)
		builder.mutex.Unlock()
		close(ch)
	}()
	if fromInfo.IsDir() || fromInfo.Mode()&os.ModeSymlink != 0 {
		builder.treeLock.Lock()
		defer builder.treeLock.Unlock()
	} else {
		builder.treeLock.RLock()
		defer builder.treeLock.RUnlock()
	}
	changed, err = builder.build(state, target, from, to, fromInfo)
	succeeded = err == nil
	return changed, err
}

// build does the actual work of building a single filegroup file.
// The caller must have exclusive ownership of 'to'.
func (builder *filegroupBuilder) build(state *core.BuildState, target *core.BuildTarget, from, to string, fromInfo os.FileInfo) (bool, error) {
	same, exists, err := isSameFileContent(state, target.HashLastModified(), from, to, fromInfo)
	if err != nil {
		return false, err
	} else if same {
		// File exists already and is the same file. Nothing to do.
		state.PathHasher.CopyHash(from, to)
		return false, nil
	}
	// Must actually build the file.
	if exists {
		if err := fs.RemoveAll(to); err != nil {
			return true, err
		}
	}
	if err := fs.EnsureDir(to); err != nil {
		return true, err
	}
	// Copy source files when they're binary to avoid nuking their permissions.
	isSourceFile := !strings.HasPrefix(from, "plz-out/")
	if err := fs.RecursiveCopyOrLinkFileInfo(from, to, fromInfo, target.OutMode(), !target.IsBinary || !isSourceFile, true); err != nil {
		return true, err
	}
	state.PathHasher.CopyHash(from, to)
	return true, nil
}

// MaterialiseFilegroup creates the outputs of a filegroup in plz-out from the given subset of its sources, which
// must already exist locally. This is used for filegroups built remotely, when their outputs are needed locally.
func MaterialiseFilegroup(state *core.BuildState, target *core.BuildTarget, srcs []core.BuildInput) error {
	_, err := buildFilegroupSources(state, target, srcs)
	return err
}

// buildFilegroup runs the manual build steps for a filegroup rule.
// We don't force this to be done in bash to avoid errors with maximum command lengths,
// and it's actually quite fiddly to get just so there.
func buildFilegroup(state *core.BuildState, target *core.BuildTarget) (bool, error) {
	return buildFilegroupSources(state, target, target.AllSources())
}

func buildFilegroupSources(state *core.BuildState, target *core.BuildTarget, srcs []core.BuildInput) (bool, error) {
	if err := prepareDirectory(target.OutDir(), false); err != nil {
		return true, err
	}
	changed := false
	outDir := target.OutDir()
	for _, src := range srcs {
		localSources := target.SourceLocalPaths(state.Graph, src)
		for i, source := range target.SourceFullPaths(state.Graph, src) {
			out := filepath.Join(outDir, localSources[i])
			fileChanged, err := theFilegroupBuilder.Build(state, target, source, out)
			if err != nil {
				return true, err
			}
			changed = changed || fileChanged
		}
	}

	// When src targets are in the same package as us, the `source` and `out` paths are the same so the files are
	// considered unchanged. We should consider ourselves changed though, as the sources Might indeed have changed.
	for _, bi := range srcs {
		if changed {
			break
		}
		l, ok := bi.Label()
		if !ok || !target.Label.InSamePackageAs(l) {
			continue
		}
		if ok && state.Graph.TargetOrDie(l).State() < core.Unchanged {
			changed = true
		}
	}

	if target.HasLabel("py") && !target.IsBinary {
		// Pre-emptively create __init__.py files so the outputs can be loaded dynamically.
		// It's a bit cheeky to do non-essential language-specific logic but this enables
		// a lot of relatively normal Python workflows.
		// Errors are deliberately ignored.
		if pkg := state.Graph.PackageByLabel(target.Label); pkg == nil || !pkg.HasOutput("__init__.py") {
			// Don't create this if someone else is going to create this in the package.
			createInitPy(outDir)
		}
	}
	if target.HasLabel("go") {
		// Create a dummy go.mod file so Go tooling ignores the contents of plz-out.
		goModOnce.Do(writeGoMod)
	}
	return changed, nil
}

// checkFilegroupOutputs performs the post-build steps for a filegroup whose outputs have changed.
// If the filegroup has hashes to verify, or we're explicitly calculating hashes (i.e. `plz hash`), this
// calculates its output hash immediately and checks it. Otherwise we only need to set permissions on
// binary outputs; the output hash is calculated lazily by the TargetHasher if anything needs it later
// (e.g. $(hash) replacements or --show_hashes), which avoids re-reading every output of every filegroup.
func checkFilegroupOutputs(state *core.BuildState, target *core.BuildTarget) error {
	if len(target.Hashes) > 0 || state.NeedHashesOnly {
		_, err := calculateAndCheckRuleHash(state, target)
		return err
	}
	if !target.IsBinary {
		return nil
	}
	for _, output := range target.FullOutputs(state.Graph) {
		// If the output is a directory, apply the output mode to the files within it instead of the directory.
		if err := fs.Walk(output, func(path string, isDir bool) error {
			if isDir {
				return nil
			}
			return os.Chmod(path, target.OutMode())
		}); err != nil {
			return fmt.Errorf("failed to mark rule output as binary: %w", err)
		}
	}
	return nil
}

// copyFilegroupHashes copies the hashes of the inputs of this filegroup to their outputs.
// This is a small optimisation to ensure we don't need to recalculate them unnecessarily.
func copyFilegroupHashes(state *core.BuildState, target *core.BuildTarget) {
	outDir := target.OutDir()
	localSources := target.AllSourceLocalPaths(state.Graph)
	for i, source := range target.AllSourceFullPaths(state.Graph) {
		if out := filepath.Join(outDir, localSources[i]); out != source {
			state.PathHasher.CopyHash(source, out)
		}
	}
}

func createInitPy(dir string) {
	initPy := filepath.Join(dir, "__init__.py")
	if core.PathExists(initPy) {
		return
	}
	if f, err := os.OpenFile(initPy, os.O_RDONLY|os.O_CREATE, 0444); err == nil {
		f.Close()
	}
	dir = filepath.Dir(dir)
	if dir != core.GenDir && dir != "." && !core.PathExists(filepath.Join(dir, "__init__.py")) {
		createInitPy(dir)
	}
}

func writeGoMod() {
	const contents = "module please-ignore  // Dummy module to exclude this directory from other tools\n"
	const filename = core.OutDir + "/go.mod"
	if !fs.PathExists(filename) {
		os.WriteFile(filename, []byte(contents), 0644)
	}
}
