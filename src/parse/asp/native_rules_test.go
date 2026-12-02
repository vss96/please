package asp

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/thought-machine/please/rules"
	"github.com/thought-machine/please/src/core"
)

// parseFileWithRules is like parseFile but also loads the given builtin rule files.
func parseFileWithRules(t *testing.T, filename string, ruleFiles ...string) *scope {
	t.Helper()
	state := core.NewDefaultBuildState()
	parser := NewParser(state, nil)
	for _, f := range append([]string{"builtins.build_defs"}, ruleFiles...) {
		src, err := rules.ReadAsset(f)
		require.NoError(t, err)
		parser.MustLoadBuiltins(f, src)
	}
	statements, err := parser.parse(nil, filename)
	require.NoError(t, err)
	statements = parser.optimise(statements)
	parser.interpreter.optimiseExpressions(statements)
	s, err := parser.interpreter.interpretAll(context.Background(), core.NewPackage("test/package"), nil, nil, statements)
	require.NoError(t, err)
	return s
}

func TestConfigSettingIsTextFile(t *testing.T) {
	s := parseFileWithRules(t, "src/parse/asp/test_data/interpreter/native_rules.build", "config_rules.build_defs", "misc_rules.build_defs")

	on := s.pkg.Target("on")
	require.NotNil(t, on)
	assert.True(t, on.IsTextFile)
	assert.Equal(t, "true\n", on.FileContent)
	assert.Equal(t, []string{"on"}, on.DeclaredOutputs())
	assert.Equal(t, []string{"config:on"}, on.Labels)
	assert.Len(t, on.Visibility, 1)
	assert.False(t, on.IsHashFilegroup)

	off := s.pkg.Target("off")
	require.NotNil(t, off)
	assert.True(t, off.IsTextFile)
	assert.Equal(t, "false\n", off.FileContent)
	assert.Equal(t, []string{"off"}, off.DeclaredOutputs())
	assert.Equal(t, []string{"config:off"}, off.Labels)
}

func TestHashFilegroupIsMarked(t *testing.T) {
	s := parseFileWithRules(t, "src/parse/asp/test_data/interpreter/native_rules.build", "config_rules.build_defs", "misc_rules.build_defs")

	hashed := s.pkg.Target("hashed")
	require.NotNil(t, hashed)
	assert.True(t, hashed.IsHashFilegroup)
	assert.False(t, hashed.IsTextFile)
	// The command is retained for remote execution.
	assert.Contains(t, hashed.Command, "sha256sum")
	require.Len(t, hashed.OutputDirectories, 1)
	assert.Equal(t, "_out", hashed.OutputDirectories[0].Dir())

	text := s.pkg.Target("text")
	require.NotNil(t, text)
	assert.False(t, text.IsHashFilegroup)
	assert.True(t, text.IsTextFile)
}
