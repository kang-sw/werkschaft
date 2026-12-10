package wsostelemetry

import "runtime/metrics"

// RuntimeStats reads Go gauges through preallocated samples. Not safe for concurrent use.
type RuntimeStats struct{ samples []metrics.Sample }

func NewRuntimeStats() *RuntimeStats {
	return &RuntimeStats{samples: []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}, {Name: "/sched/goroutines:goroutines"}}}
}
func (r *RuntimeStats) Read() SelfRuntime {
	metrics.Read(r.samples)
	var s SelfRuntime
	if r.samples[0].Value.Kind() == metrics.KindUint64 {
		s.HeapAllocBytes = r.samples[0].Value.Uint64()
	}
	if r.samples[1].Value.Kind() == metrics.KindUint64 {
		s.Goroutines = r.samples[1].Value.Uint64()
	}
	return s
}
