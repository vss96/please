package core

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// The reference* functions are the original implementations of the functions under test; the
// optimised versions must accept and reject exactly the same inputs.

func referenceValidatePackageName(name string) bool {
	return name == "" || (name[0] != '/' && name[len(name)-1] != '/' && !strings.ContainsAny(name, `|$*?[]{}:()&\`) && !strings.Contains(name, "//"))
}

func referenceValidateTargetName(name string) bool {
	return name != "" && !strings.ContainsAny(name, `|$*?[]{}:()&/\`) && (name[0] != '.' || name == "...") &&
		!strings.HasSuffix(name, buildDirSuffix) && !strings.HasSuffix(name, testDirSuffix)
}

func referenceSplitLabelAnnotation(target string) (string, string) {
	parts := strings.Split(target, "|")
	annotation := ""
	if len(parts) == 2 {
		annotation = parts[1]
	}
	return parts[0], annotation
}

func referenceSplitEntryPoint(label string) (string, string) {
	if strings.Contains(label, "|") {
		parts := strings.Split(label, "|")
		return parts[0], parts[1]
	}
	return label, ""
}

// equivalenceInputs returns every string up to length 4 over an alphabet that covers all the
// special characters plus some ordinary and non-ASCII bytes, and some longer realistic cases.
func equivalenceInputs() []string {
	alphabet := []string{"a", ".", "/", "|", "$", "*", "?", "[", "]", "{", "}", ":", "(", ")", "&", `\`, "_", "-", "é", "\xff"}
	inputs := []string{""}
	prev := []string{""}
	for length := 1; length <= 4; length++ {
		next := make([]string, 0, len(prev)*len(alphabet))
		for _, p := range prev {
			for _, c := range alphabet {
				next = append(next, p+c)
			}
		}
		inputs = append(inputs, next...)
		prev = next
	}
	return append(inputs,
		"...", "..", ".a", "a.", "src/core", "src//core", "/src", "src/", "core._build", "core._test",
		"src/core._build", "a._build/b", "x._test", "third_party/go/github.com_cespare_xxhash_v2",
		"//src/core:core|go_src", "//a:b|c|d", "|", "||", "a||b", "a|", "|a", "日本語/パッケージ",
	)
}

func TestValidateNamesMatchesReference(t *testing.T) {
	for _, in := range equivalenceInputs() {
		if referenceValidatePackageName(in) != validatePackageName(in) {
			t.Errorf("validatePackageName(%q) = %v, reference = %v", in, validatePackageName(in), referenceValidatePackageName(in))
		}
		if referenceValidateTargetName(in) != validateTargetName(in) {
			t.Errorf("validateTargetName(%q) = %v, reference = %v", in, validateTargetName(in), referenceValidateTargetName(in))
		}
	}
}

func TestSplitLabelAnnotationMatchesReference(t *testing.T) {
	for _, in := range equivalenceInputs() {
		l1, a1 := referenceSplitLabelAnnotation(in)
		l2, a2 := SplitLabelAnnotation(in)
		assert.Equal(t, l1, l2, "label for %q", in)
		assert.Equal(t, a1, a2, "annotation for %q", in)
	}
}

func TestSplitEntryPointMatchesReference(t *testing.T) {
	for _, in := range equivalenceInputs() {
		l1, e1 := referenceSplitEntryPoint(in)
		l2, e2 := splitEntryPoint(in)
		assert.Equal(t, l1, l2, "label for %q", in)
		assert.Equal(t, e1, e2, "entry point for %q", in)
	}
}

func TestAnnotatedOutputLabelUnmarshalFlagAnnotation(t *testing.T) {
	var l AnnotatedOutputLabel
	assert.NoError(t, l.UnmarshalFlag("//src/core:core|go_src"))
	assert.Equal(t, AnnotatedOutputLabel{BuildLabel: BuildLabel{PackageName: "src/core", Name: "core"}, Annotation: "go_src"}, l)
	assert.NoError(t, l.UnmarshalFlag("//src/core:core"))
	assert.Equal(t, AnnotatedOutputLabel{BuildLabel: BuildLabel{PackageName: "src/core", Name: "core"}}, l)
}

func TestSplitAllocations(t *testing.T) {
	for _, in := range []string{"//src/core:core", "//src/core:core|go_src", "//a:b|c|d"} {
		assert.Zero(t, testing.AllocsPerRun(100, func() { sinkString1, sinkString2 = SplitLabelAnnotation(in) }), "SplitLabelAnnotation(%q)", in)
		assert.Zero(t, testing.AllocsPerRun(100, func() { sinkString1, sinkString2 = splitEntryPoint(in) }), "splitEntryPoint(%q)", in)
	}
}

func FuzzValidateNamesMatchesReference(f *testing.F) {
	for _, in := range []string{"src/core", "core", "...", "a//b", "x._build", "a|b"} {
		f.Add(in)
	}
	f.Fuzz(func(t *testing.T, in string) {
		assert.Equal(t, referenceValidatePackageName(in), validatePackageName(in))
		assert.Equal(t, referenceValidateTargetName(in), validateTargetName(in))
		l1, a1 := referenceSplitLabelAnnotation(in)
		l2, a2 := SplitLabelAnnotation(in)
		assert.Equal(t, l1, l2)
		assert.Equal(t, a1, a2)
		l1, e1 := referenceSplitEntryPoint(in)
		l2, e2 := splitEntryPoint(in)
		assert.Equal(t, l1, l2)
		assert.Equal(t, e1, e2)
	})
}
