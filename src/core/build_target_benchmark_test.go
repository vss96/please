package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Use this to prevent compiler optimisations from removing anything.
var result []BuildLabel //nolint:unused

func BenchmarkProvideFor(b *testing.B) {
	target1 := NewBuildTarget(BuildLabel{PackageName: "src/core", Name: "target1"})
	target2 := NewBuildTarget(BuildLabel{PackageName: "src/core", Name: "target2"})
	target3 := NewBuildTarget(BuildLabel{PackageName: "src/core", Name: "target3"})
	target4 := NewBuildTarget(BuildLabel{PackageName: "src/core", Name: "target4"})
	target5 := NewBuildTarget(BuildLabel{PackageName: "src/core", Name: "target5"})

	b.Run("Simple", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			result, _ = target1.provideFor(target2)
		}
	})

	target1.Requires = []string{"go"}
	target2.AddProvide("py", []BuildLabel{target3.Label})
	b.Run("NoMatch", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			result, _ = target2.provideFor(target1)
		}
	})

	target2.AddProvide("go", []BuildLabel{target3.Label})
	target2.AddProvide("go_src", []BuildLabel{target4.Label})
	b.Run("OneMatch", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			result, _ = target2.provideFor(target1)
		}
	})

	target1.Requires = []string{"go", "go_src"}
	b.Run("TwoMatches", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			result, _ = target2.provideFor(target1)
		}
	})

	target1.Requires = []string{"go", "go_src", "py", "py_src"}
	target2.AddProvide("py_src", []BuildLabel{target5.Label})
	b.Run("FourMatches", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			result, _ = target2.provideFor(target1)
		}
	})

	target1.AddDatum(target2.Label)
	b.Run("IsData", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			result, _ = target2.provideFor(target1)
		}
	})
}

// setUpOwnershipBenchmark creates a small package (with a subpackage) in a temp dir and changes into it.
func setUpOwnershipBenchmark(b *testing.B) *BuildState {
	b.Helper()
	dir := b.TempDir()
	for _, f := range []string{"pkg/BUILD", "pkg/a.txt", "pkg/b.txt", "pkg/c.txt", "pkg/sub/BUILD", "pkg/sub/x.txt"} {
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(f)), 0755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0644); err != nil {
			b.Fatal(err)
		}
	}
	b.Chdir(dir)
	state := NewDefaultBuildState()
	state.Config.Parse.BuildFileName = []string{"BUILD", "BUILD.plz"}
	return state
}

func BenchmarkCheckTargetOwnsBuildOutputs(b *testing.B) {
	state := setUpOwnershipBenchmark(b)
	target := NewBuildTarget(BuildLabel{PackageName: "pkg", Name: "target"})
	target.AddOutput("out1.txt")
	target.AddOutput("out2.txt")
	target.AddOutput("nested/out3.txt")
	state.Graph.AddTarget(target)
	b.ReportAllocs()
	for b.Loop() {
		if err := target.CheckTargetOwnsBuildOutputs(state); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCheckTargetOwnsBuildInputs(b *testing.B) {
	state := setUpOwnershipBenchmark(b)
	target := NewBuildTarget(BuildLabel{PackageName: "pkg", Name: "target"})
	for _, f := range []string{"a.txt", "b.txt", "c.txt"} {
		target.AddSource(FileLabel{File: f, Package: "pkg"})
	}
	state.Graph.AddTarget(target)
	b.ReportAllocs()
	for b.Loop() {
		if err := target.CheckTargetOwnsBuildInputs(state); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLookPath(b *testing.B) {
	paths := []string{"/usr/local/sbin:/usr/local/bin", "/usr/sbin", "/usr/bin", "/sbin", "/bin"}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := LookPath("sh", paths); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkOutputs(b *testing.B) {
	target := NewBuildTarget(BuildLabel{PackageName: "pkg", Name: "target"})
	for i := 0; i < 5; i++ {
		target.AddOutput(fmt.Sprintf("out%d.txt", i))
	}
	b.ReportAllocs()
	for b.Loop() {
		resultStrings = target.Outputs(nil)
	}
}

var resultStrings []string //nolint:unused
var resultString string    //nolint:unused

func BenchmarkReplaceSequences(b *testing.B) {
	state := NewDefaultBuildState()
	dep := NewBuildTarget(BuildLabel{PackageName: "pkg", Name: "dep"})
	dep.AddOutput("dep.txt")
	state.Graph.AddTarget(dep)
	target := NewBuildTarget(BuildLabel{PackageName: "pkg", Name: "target"})
	target.AddDependency(dep.Label)
	state.Graph.AddTarget(target)

	text := strings.Repeat("some fairly ordinary file content with $VARS and ${OTHER_VARS} in it\n", 64)
	b.Run("NoSequences", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			resultString, _ = ReplaceSequences(state, target, text)
		}
	})
	b.Run("OneLocation", func(b *testing.B) {
		cmd := "cp $(location :dep) $OUT && echo done"
		b.ReportAllocs()
		for b.Loop() {
			resultString, _ = ReplaceSequences(state, target, cmd)
		}
	})
	b.Run("WorkerNoWorker", func(b *testing.B) {
		target.Command = "cp $(location :dep) $OUT && echo done"
		b.ReportAllocs()
		for b.Loop() {
			_, _, resultString, _ = WorkerCommandAndArgs(state, target)
		}
	})
}

func BenchmarkIterAllRuntimeDependenciesEmpty(b *testing.B) {
	graph := NewGraph()
	target := NewBuildTarget(BuildLabel{PackageName: "pkg", Name: "target"})
	graph.AddTarget(target)
	b.ReportAllocs()
	for b.Loop() {
		for l := range target.IterAllRuntimeDependencies(graph) {
			result = append(result[:0], l)
		}
	}
}
