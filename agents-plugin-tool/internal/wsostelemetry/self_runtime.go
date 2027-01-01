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
	rtGCHeapLive
	rtAllocBytes
	rtGCCycles
	rtGoroutines
	rtTotal
	rtMSpanInuse
	rtMSpanFree
	rtMCacheInuse
	rtMCacheFree
	rtMetadataOther
	rtOSStacks
	rtProfBuckets
	rtOtherSys
	rtGOGC
	rtGOMEMLIMIT
	rtSampleCount
)

var runtimeSampleNames = [rtSampleCount]string{
	rtHeapObjects:   "/memory/classes/heap/objects:bytes",
	rtHeapUnused:    "/memory/classes/heap/unused:bytes",
	rtHeapFree:      "/memory/classes/heap/free:bytes",
	rtHeapReleased:  "/memory/classes/heap/released:bytes",
	rtHeapStacks:    "/memory/classes/heap/stacks:bytes",
	rtGCHeapGoal:    "/gc/heap/goal:bytes",
	rtGCHeapLive:    "/gc/heap/live:bytes",
	rtAllocBytes:    "/gc/heap/allocs:bytes",
	rtGCCycles:      "/gc/cycles/total:gc-cycles",
	rtGoroutines:    "/sched/goroutines:goroutines",
	rtTotal:         "/memory/classes/total:bytes",
	rtMSpanInuse:    "/memory/classes/metadata/mspan/inuse:bytes",
	rtMSpanFree:     "/memory/classes/metadata/mspan/free:bytes",
	rtMCacheInuse:   "/memory/classes/metadata/mcache/inuse:bytes",
	rtMCacheFree:    "/memory/classes/metadata/mcache/free:bytes",
	rtMetadataOther: "/memory/classes/metadata/other:bytes",
	rtOSStacks:      "/memory/classes/os-stacks:bytes",
	rtProfBuckets:   "/memory/classes/profiling/buckets:bytes",
	rtOtherSys:      "/memory/classes/other:bytes",
	rtGOGC:          "/gc/gogc:percent",
	rtGOMEMLIMIT:    "/gc/gomemlimit:bytes",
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
	inuse := objects + r.u64(rtHeapUnused)
	idle := r.u64(rtHeapFree) + released
	return SelfRuntime{
		GOGCPercent:          r.u64(rtGOGC),
		GOMEMLIMITBytes:      r.u64(rtGOMEMLIMIT),
		HeapAllocBytes:       objects,
		HeapInuseBytes:       inuse,
		HeapIdleBytes:        idle,
		HeapSysBytes:         inuse + idle,
		RuntimeTotalBytes:    r.u64(rtTotal),
		MSpanInuseBytes:      r.u64(rtMSpanInuse),
		MSpanFreeBytes:       r.u64(rtMSpanFree),
		MCacheInuseBytes:     r.u64(rtMCacheInuse),
		MCacheFreeBytes:      r.u64(rtMCacheFree),
		MetadataOtherBytes:   r.u64(rtMetadataOther),
		OSStacksBytes:        r.u64(rtOSStacks),
		ProfilingBucketBytes: r.u64(rtProfBuckets),
		OtherSysBytes:        r.u64(rtOtherSys),
		HeapReleasedBytes:    released,
		HeapStacksBytes:      r.u64(rtHeapStacks),
		GCHeapGoalBytes:      r.u64(rtGCHeapGoal),
		GCHeapLiveBytes:      r.u64(rtGCHeapLive),
		AllocBytesTotal:      r.u64(rtAllocBytes),
		GCCyclesTotal:        r.u64(rtGCCycles),
		Goroutines:           r.u64(rtGoroutines),
	}
}
