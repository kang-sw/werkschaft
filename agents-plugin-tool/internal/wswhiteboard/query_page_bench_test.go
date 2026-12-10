package wswhiteboard

import (
	"fmt"
	"strings"
	"testing"
)

func BenchmarkFormatQueryOutputZeroMatchHeaders(b *testing.B) {
	for _, n := range []int{100, 500, 1000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			r := QueryResult{Depth: DepthFull, MaxBytes: 16384, Limit: 20, Total: 3}
			for i := 0; i < n; i++ {
				r.Topics = append(r.Topics, QueryTopic{Label: fmt.Sprintf("zero-%04d", i)})
			}
			r.Topics = append(r.Topics, QueryTopic{Label: "open", Items: []Item{
				{ID: 1, Status: StatusOpen, Title: "one", Rationale: strings.Repeat("x", 3000)},
				{ID: 2, Status: StatusOpen, Title: "two", Rationale: strings.Repeat("y", 3000)},
				{ID: 3, Status: StatusOpen, Title: "three", Rationale: strings.Repeat("z", 3000)},
			}})
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				FormatQueryOutput(r)
			}
		})
	}
}
