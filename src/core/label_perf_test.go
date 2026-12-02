package core

import (
	"fmt"
	"sync"
	"testing"
)

var sinkString1, sinkString2 string
var sinkBool bool

func BenchmarkSplitLabelAnnotation(b *testing.B) {
	for _, in := range []string{"//src/core:core", "//src/core:core|go_src"} {
		b.Run(in, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				sinkString1, sinkString2 = SplitLabelAnnotation(in)
			}
		})
	}
}

func BenchmarkSplitEntryPoint(b *testing.B) {
	for _, in := range []string{"//src/core:core", "//third_party:tool|bin"} {
		b.Run(in, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				sinkString1, sinkString2 = splitEntryPoint(in)
			}
		})
	}
}

func BenchmarkAnnotatedOutputLabelUnmarshalFlag(b *testing.B) {
	for _, in := range []string{"//src/core:core", "//src/core:core|go_src"} {
		b.Run(in, func(b *testing.B) {
			b.ReportAllocs()
			var l AnnotatedOutputLabel
			for i := 0; i < b.N; i++ {
				if err := l.UnmarshalFlag(in); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkValidateNames(b *testing.B) {
	cases := [][2]string{
		{"src/parse/asp", "asp_test"},
		{"third_party/go/github.com_cespare_xxhash_v2", "v2"},
		{"", "all"},
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		c := cases[i%len(cases)]
		sinkBool = validatePackageName(c[0]) && validateTargetName(c[1])
	}
}

// defaultTargetLabels returns n labels of the form //pkgN:pkgN, i.e. where PackageName == Name,
// which is the common "default target" shape.
func defaultTargetLabels(n int) []BuildLabel {
	labels := make([]BuildLabel, n)
	for i := range labels {
		name := fmt.Sprintf("pkg%d", i)
		labels[i] = BuildLabel{PackageName: name, Name: name}
	}
	return labels
}

// BenchmarkConcurrentDefaultTargetAdd adds //x:x-shaped targets to the graph from many goroutines
// at once; this is sensitive to how evenly the labels spread over the graph's shards.
func BenchmarkConcurrentDefaultTargetAdd(b *testing.B) {
	const n = 4096
	const parallelism = 8
	labels := defaultTargetLabels(n)
	targets := make([]*BuildTarget, n)
	for i, l := range labels {
		targets[i] = NewBuildTarget(l)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		graph := NewGraph()
		var wg sync.WaitGroup
		wg.Add(parallelism)
		for p := 0; p < parallelism; p++ {
			go func(p int) {
				defer wg.Done()
				for j := p; j < n; j += parallelism {
					graph.AddTarget(targets[j])
					graph.Target(targets[(j+n/2)%n].Label)
				}
			}(p)
		}
		wg.Wait()
	}
}
