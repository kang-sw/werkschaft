package wsdashboard

import (
	"fmt"
	"testing"
)

func BenchmarkInsightsDrain(b *testing.B) {
	for _, size := range []int{16, 10000} {
		b.Run(fmt.Sprintf("known_%d", size), func(b *testing.B) {
			h := &insightsHost{
				known: make(map[string]bool, size), knownSnapshot: make(map[string]bool, size),
				knownCount: size, dirtyOverflow: map[string]bool{},
			}
			for i := 0; i < size; i++ {
				id := fmt.Sprintf("session%05d", i)
				h.known[id], h.knownSnapshot[id] = true, true
			}
			d := &Daemon{insights: h}
			// Warm an already-published history; measure only repeated empty
			// drains, without startup, backfill, aggregate work, or new IDs.
			d.insightsDrain(h)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				d.insightsDrain(h)
			}
			b.StopTimer()
			if h.knownCount != size || len(h.knownSnapshot) != size || !h.knownSnapshot["session00000"] {
				b.Fatal("empty drain changed the published history")
			}
			b.ReportMetric(float64(size), "known_ids")
		})
	}
}
