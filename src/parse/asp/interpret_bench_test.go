package asp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/thought-machine/please/rules"
	"github.com/thought-machine/please/src/core"
)

// BenchmarkInterpretBuildRules measures interpreting a BUILD file containing many build_rule
// calls with label-heavy arguments, with metadata tracking disabled (the normal case).
func BenchmarkInterpretBuildRules(b *testing.B) {
	const numTargets = 200
	var sb strings.Builder
	for i := 0; i < numTargets; i++ {
		fmt.Fprintf(&sb, "build_rule(name = \"t%d\", cmd = \"true\", outs = [\"o%d\"], deps = [\":t%d\", \"//src/core:core\", \"///go//tools:please_go\"], srcs = [\"//src/core:core|go_src\"], visibility = [\"PUBLIC\"])\n", i, i, (i+1)%numTargets)
	}
	filename := filepath.Join(b.TempDir(), "BUILD")
	if err := os.WriteFile(filename, []byte(sb.String()), 0644); err != nil {
		b.Fatal(err)
	}

	state := core.NewDefaultBuildState()
	parser := NewParser(state, nil)
	src, err := rules.ReadAsset("builtins.build_defs")
	if err != nil {
		b.Fatal(err)
	}
	parser.MustLoadBuiltins("builtins.build_defs", src)
	statements, err := parser.parse(nil, filename)
	if err != nil {
		b.Fatal(err)
	}
	statements = parser.optimise(statements)
	parser.interpreter.optimiseExpressions(statements)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pkg := core.NewPackage(fmt.Sprintf("bench/pkg%d", i))
		if _, err := parser.interpreter.interpretAll(context.Background(), pkg, nil, nil, statements); err != nil {
			b.Fatal(err)
		}
	}
}
