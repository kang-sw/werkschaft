package wsostelemetry

import "runtime/metrics"

// Indexes into RuntimeStats.samples; order matches runtimeSampleNames.
const (
	rtHeapObjects = iota
	rtHeapUnused
	rtHeapFree
	rtHeapReleased
	rtHeapStacks
	rtGCHeapGoal
	rtGCCycles
	rtGoroutines
	rtSampleCount
)

var runtimeSampleNames = [rtSampleCount]string{
	rtHeapObjects:  "/memory/classes/heap/objects:bytes",
	rtHeapUnused:   "/memory/classes/heap/unused:bytes",
	rtHeapFree:     "/memory/classes/heap/free:bytes",
	rtHeapReleased: "/memory/classes/heap/released:bytes",
	rtHeapStacks:   "/memory/classes/heap/stacks:bytes",
	rtGCHeapGoal:   "/gc/heap/goal:bytes",
	rtGCCycles:     "/gc/cycles/total:gc-cycles",
	rtGoroutines:   "/sched/goroutines:goroutines",
}

// RuntimeStats reads Go gauges through preallocated samples in one
// stop-the-world-free metrics.Read. Not safe for concurrent use.
type RuntimeStats struct{ samples []metrics.Sample }

func NewRuntimeStats() *RuntimeStats {
	r := &RuntimeStats{samples: make([]metrics.Sample, rtSampleCount)}
	for i, name := range runtimeSampleNames {
		r.samples[i].Name = name
	}
	return r
}

// u64 returns sample i, or 0 when it is unsupported or not KindUint64.
func (r *RuntimeStats) u64(i int) uint64 {
	if r.samples[i].Value.Kind() != metrics.KindUint64 {
		return 0
	}
	return r.samples[i].Value.Uint64()
}

// Read derives HeapInuse = objects + unused and HeapIdle = free + released,
// matching runtime.MemStats; it does not allocate.
func (r *RuntimeStats) Read() SelfRuntime {
	metrics.Read(r.samples)
	released := r.u64(rtHeapReleased)
	objects := r.u64(rtHeapObjects)
	return SelfRuntime{
		HeapAllocBytes:    objects,
		HeapInuseBytes:    objects + r.u64(rtHeapUnused),
		HeapIdleBytes:     r.u64(rtHeapFree) + released,
		HeapReleasedBytes: released,
		HeapStacksBytes:   r.u64(rtHeapStacks),
		GCHeapGoalBytes:   r.u64(rtGCHeapGoal),
		GCCyclesTotal:     r.u64(rtGCCycles),
		Goroutines:        r.u64(rtGoroutines),
	}
}
