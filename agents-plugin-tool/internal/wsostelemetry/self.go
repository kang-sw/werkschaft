package wsostelemetry

import "time"

// Self telemetry samples the current process: OS CPU time, OS-attributed I/O
// and resident memory (SelfCollector), Go runtime gauges (RuntimeStats), and
// in-process cumulative counters (SelfCounters). SelfSampler turns successive
// readings into per-second rates (SelfDeltas) and keeps them in a fixed,
// preallocated SelfRing of RingBucket buckets over RingCapacity entries. No
// part of a sample or a Window answer opens, stats, reads or writes a file:
// platform collectors acquire every handle at construction.

// I/O byte semantics reported in SelfCapabilities.IOBytesKind.
const (
	// IOBytesTransfer counts every read/write transfer the OS attributes to
	// the process, page-cache hits, sockets and pipes included (Windows
	// IO_COUNTERS transfer counts, Linux rchar/wchar).
	IOBytesTransfer = "transfer"
	// IOBytesStorage counts only bytes moved to or from storage (macOS
	// ri_diskio_bytesread/ri_diskio_byteswritten).
	IOBytesStorage = "storage"
)

// SelfCapabilities reports which SelfReading fields a collector fills. A
// false capability leaves its fields zero; IOBytesKind is "" when OSIOBytes
// is false.
type SelfCapabilities struct {
	OSCPU         bool   // CPU
	OSIOOps       bool   // ReadOps, WriteOps
	OSIOOther     bool   // OtherOps, OtherBytes
	OSIOBytes     bool   // ReadBytes, WriteBytes
	IOBytesKind   string // IOBytesTransfer, IOBytesStorage, or ""
	RSS           bool   // RSSBytes
	PhysFootprint bool   // PhysFootprintBytes
}

// SelfReading is one reading of the current process. RSSBytes and
// PhysFootprintBytes are gauges. Other fields are cumulative since start.
type SelfReading struct {
	CPU                               time.Duration // user + kernel
	ReadOps, WriteOps, OtherOps       uint64
	ReadBytes, WriteBytes, OtherBytes uint64
	RSSBytes, PhysFootprintBytes      uint64
}

// SelfCollector reads the current process's OS counters. Construction
// (NewSelfCollector) acquires every handle and resolves every system entry
// point it will use, so Read opens no file and loads no library. Capabilities
// is fixed after construction. Calls are serialized by the caller (SelfSampler);
// implementations need not be safe for concurrent use. Read after Close
// returns an error. Close is idempotent.
type SelfCollector interface {
	Capabilities() SelfCapabilities
	// Read returns the fields its capabilities cover. A non-nil error means
	// the reading is unusable as a whole for this tick.
	Read() (SelfReading, error)
	Close() error
}

// SelfCounters are cumulative in-process counters read on each sample.
type SelfCounters struct {
	FileIOTotal          uint64 // wrapper-counted daemon file operations
	AuditRetentionPasses uint64
	AuditRingReloads     uint64
}

// SelfRuntime are Go runtime gauges at one sample, read STW-free from
// runtime/metrics. Unavailable metrics read as 0.
type SelfRuntime struct {
	// Raw GC settings. Zero can mean either a configured zero or a metric
	// unavailable as a uint64 on this runtime.
	GOGCPercent     uint64 // /gc/gogc:percent
	GOMEMLIMITBytes uint64 // /gc/gomemlimit:bytes

	HeapAllocBytes    uint64 // /memory/classes/heap/objects:bytes
	HeapInuseBytes    uint64 // heap objects + /memory/classes/heap/unused:bytes
	HeapIdleBytes     uint64 // /memory/classes/heap/free:bytes + released
	HeapReleasedBytes uint64 // /memory/classes/heap/released:bytes
	HeapStacksBytes   uint64 // /memory/classes/heap/stacks:bytes
	GCHeapGoalBytes   uint64 // /gc/heap/goal:bytes
	GCHeapLiveBytes   uint64 // /gc/heap/live:bytes, as of the last completed GC
	AllocBytesTotal   uint64 // /gc/heap/allocs:bytes, cumulative
	GCCyclesTotal     uint64 // /gc/cycles/total:gc-cycles
	Goroutines        uint64 // /sched/goroutines:goroutines

	// Remaining /memory/classes/* leaves. RuntimeTotalBytes equals the sum of
	// all 13 leaves (heap objects, unused, free, released, stacks, mspan,
	// mcache, metadata-other, os-stacks, profiling-buckets, other).
	RuntimeTotalBytes    uint64 // /memory/classes/total:bytes
	HeapSysBytes         uint64 // HeapInuseBytes + HeapIdleBytes
	MSpanInuseBytes      uint64 // /memory/classes/metadata/mspan/inuse:bytes
	MSpanFreeBytes       uint64 // /memory/classes/metadata/mspan/free:bytes
	MCacheInuseBytes     uint64 // /memory/classes/metadata/mcache/inuse:bytes
	MCacheFreeBytes      uint64 // /memory/classes/metadata/mcache/free:bytes
	MetadataOtherBytes   uint64 // /memory/classes/metadata/other:bytes
	OSStacksBytes        uint64 // /memory/classes/os-stacks:bytes
	ProfilingBucketBytes uint64 // /memory/classes/profiling/buckets:bytes
	OtherSysBytes        uint64 // /memory/classes/other:bytes
}

// SelfSample is one stored sample. Rates are per second over the interval
// since the previous sample and never negative; CPUPct is single-core percent
// (100 = one fully busy logical core; it can exceed 100). Gauges are values at
// TS. Audit fields are count deltas over the same interval, and
// AllocBytesDelta is the heap bytes allocated over it (0 when unknown).
type SelfSample struct {
	TS                                         int64 // Unix epoch ms
	CPUPct                                     float64
	IOReadOpsS, IOWriteOpsS, IOOtherOpsS       float64
	IOReadBytesS, IOWriteBytesS, IOOtherBytesS float64
	RSSBytes, HeapAllocBytes, Goroutines       uint64
	PhysFootprintBytes                         uint64 // newest sample only
	WSFileIOOpsS                               float64
	AuditRetentionPasses, AuditRingReloads     uint64
	AllocBytesDelta                            uint64
}

// SelfSeriesPoint is one SelfRing.Window answer entry, in the self-metrics
// JSON series shape. A downsampled point averages rates and gauges over the
// written member buckets, keeps the members' peaks in the *Max and *_max_bytes
// fields (IOOpsSMax is the peak of per-sample read+write+other ops/s), and sums
// the audit count and alloc byte deltas. TS is the latest member's bucket start.
type SelfSeriesPoint struct {
	TS                   int64   `json:"ts_ms"`
	CPUPct               float64 `json:"cpu_pct"`
	CPUPctMax            float64 `json:"cpu_pct_max"`
	IOReadOpsS           float64 `json:"io_read_ops_s"`
	IOWriteOpsS          float64 `json:"io_write_ops_s"`
	IOOtherOpsS          float64 `json:"io_other_ops_s"`
	IOOpsSMax            float64 `json:"io_ops_s_max"`
	IOReadBytesS         float64 `json:"io_read_bytes_s"`
	IOWriteBytesS        float64 `json:"io_write_bytes_s"`
	RSSBytes             uint64  `json:"rss_bytes"`
	HeapAllocBytes       uint64  `json:"heap_alloc_bytes"`
	RSSMaxBytes          uint64  `json:"rss_max_bytes"`
	GCHeapGoalBytes      uint64  `json:"gc_heap_goal_bytes"`
	GCHeapLiveBytes      uint64  `json:"gc_heap_live_bytes"`
	AllocBytesDelta      uint64  `json:"alloc_bytes_delta"`
	Goroutines           uint64  `json:"goroutines"`
	WSFileIOOpsS         float64 `json:"ws_file_io_ops_s"`
	WSFileIOOpsSMax      float64 `json:"ws_file_io_ops_s_max"`
	AuditRetentionPasses uint64  `json:"audit_retention_passes"`
	AuditRingReloads     uint64  `json:"audit_ring_reloads"`
}
