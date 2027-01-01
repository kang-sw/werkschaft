package wsostelemetry

import (
	"math"
	"sync"
	"time"
)

// selfEntry is 96 bytes: 1,658,880 bytes at RingCapacity, excluding ring metadata.
type selfEntry struct {
	idx                            int64
	rates                          [8]float32
	rss, heap                      uint64
	goroutines, retention, reloads uint32
	goal, live, allocDelta         uint64
}

// SelfRing is fixed-capacity preallocated history. Methods may be used concurrently.
type SelfRing struct {
	mu       sync.RWMutex
	bucketMS int64
	entries  []selfEntry
	newest   int64
	written  bool
	// latestRuntime is the runtime breakdown of the newest bucket's latest
	// sample. It is one value per ring, not per slot, so selfEntry stays 96
	// bytes; it is written only when newest advances or is replaced.
	latestRuntime SelfRuntime
	// Footprint is retained only for current reads, under the same newest-
	// bucket guards as latestRuntime; historical entries stay unchanged.
	latestPhysFootprint uint64
}

func NewSelfRing(bucket time.Duration, capacity int) *SelfRing {
	if bucket.Milliseconds() <= 0 {
		bucket = RingBucket
	}
	if capacity <= 0 {
		capacity = RingCapacity
	}
	r := &SelfRing{bucketMS: bucket.Milliseconds(), entries: make([]selfEntry, capacity)}
	for i := range r.entries {
		r.entries[i].idx = math.MinInt64
	}
	return r
}
func (r *SelfRing) slot(idx int64) int {
	i := idx % int64(len(r.entries))
	if i < 0 {
		i += int64(len(r.entries))
	}
	return int(i)
}
func selfUint32(n uint64) uint32 {
	if n > math.MaxUint32 {
		return math.MaxUint32
	}
	return uint32(n)
}

// Put replaces rates and gauges and accumulates same-bucket audit and alloc
// deltas. It has no runtime reading, so GC goal and live are stored as 0.
func (r *SelfRing) Put(s SelfSample) {
	r.PutWithRuntime(s, SelfRuntime{HeapAllocBytes: s.HeapAllocBytes, Goroutines: s.Goroutines})
}

// PutWithRuntime is Put that also stores rt's GC goal and live bytes in the
// bucket and records rt as the latest runtime breakdown when s lands in the
// newest bucket. Stale and out-of-order samples leave that breakdown untouched
// so LatestWithRuntime never pairs rt with another bucket.
func (r *SelfRing) PutWithRuntime(s SelfSample, rt SelfRuntime) {
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := floorDiv(s.TS, r.bucketMS)
	if r.written && idx <= r.newest-int64(len(r.entries)) {
		return
	}
	old := r.entries[r.slot(idx)]
	e := selfEntry{idx: idx, rates: [8]float32{float32(s.CPUPct), float32(s.IOReadOpsS), float32(s.IOWriteOpsS), float32(s.IOOtherOpsS), float32(s.IOReadBytesS), float32(s.IOWriteBytesS), float32(s.IOOtherBytesS), float32(s.WSFileIOOpsS)}, rss: s.RSSBytes, heap: s.HeapAllocBytes, goroutines: selfUint32(s.Goroutines), retention: selfUint32(s.AuditRetentionPasses), reloads: selfUint32(s.AuditRingReloads), goal: rt.GCHeapGoalBytes, live: rt.GCHeapLiveBytes, allocDelta: s.AllocBytesDelta}
	if old.idx == idx {
		e.retention = selfUint32(uint64(e.retention) + uint64(old.retention))
		e.reloads = selfUint32(uint64(e.reloads) + uint64(old.reloads))
		e.allocDelta += old.allocDelta
	}
	r.entries[r.slot(idx)] = e
	if !r.written || idx >= r.newest {
		r.latestRuntime = rt
		r.latestPhysFootprint = s.PhysFootprintBytes
	}
	if !r.written || idx > r.newest {
		r.newest, r.written = idx, true
	}
}
func (r *SelfRing) point(e selfEntry) SelfSample {
	return SelfSample{TS: e.idx * r.bucketMS, CPUPct: float64(e.rates[0]), IOReadOpsS: float64(e.rates[1]), IOWriteOpsS: float64(e.rates[2]), IOOtherOpsS: float64(e.rates[3]), IOReadBytesS: float64(e.rates[4]), IOWriteBytesS: float64(e.rates[5]), IOOtherBytesS: float64(e.rates[6]), WSFileIOOpsS: float64(e.rates[7]), RSSBytes: e.rss, HeapAllocBytes: e.heap, Goroutines: uint64(e.goroutines), AuditRetentionPasses: uint64(e.retention), AuditRingReloads: uint64(e.reloads), AllocBytesDelta: e.allocDelta}
}
func (r *SelfRing) Latest() (SelfSample, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.written {
		return SelfSample{}, false
	}
	e := r.entries[r.slot(r.newest)]
	if e.idx != r.newest {
		return SelfSample{}, false
	}
	s := r.point(e)
	s.PhysFootprintBytes = r.latestPhysFootprint
	return s, true
}

// LatestWithRuntime is Latest plus the runtime breakdown read on the same
// sample, both under one read lock.
func (r *SelfRing) LatestWithRuntime() (SelfSample, SelfRuntime, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.written {
		return SelfSample{}, SelfRuntime{}, false
	}
	e := r.entries[r.slot(r.newest)]
	if e.idx != r.newest {
		return SelfSample{}, SelfRuntime{}, false
	}
	s := r.point(e)
	s.PhysFootprintBytes = r.latestPhysFootprint
	return s, r.latestRuntime, true
}

// WindowStep uses the same bucket grouping as Ring.
func (r *SelfRing) WindowStep(now time.Time, w time.Duration, n int) int64 {
	if n <= 0 {
		n = SeriesMaxPoints
	}
	count := floorDiv(now.UnixMilli(), r.bucketMS) - floorDiv(now.Add(-w).UnixMilli(), r.bucketMS)
	if count <= 0 {
		return r.bucketMS
	}
	return ((count + int64(n) - 1) / int64(n)) * r.bucketMS
}

// Window averages written members, retains peaks and sums audit counts and
// alloc deltas without filling gaps.
func (r *SelfRing) Window(now time.Time, w time.Duration, n int) []SelfSeriesPoint {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]SelfSeriesPoint, 0)
	if !r.written || w <= 0 {
		return out
	}
	first := floorDiv(now.Add(-w).UnixMilli(), r.bucketMS) + 1
	last := floorDiv(now.UnixMilli(), r.bucketMS)
	group := r.WindowStep(now, w, n) / r.bucketMS
	start := first
	if oldest := r.newest - int64(len(r.entries)) + 1; start < oldest {
		start = oldest
	}
	if last > r.newest {
		last = r.newest
	}
	var sum SelfSeriesPoint
	var rss, heap, goal, live, goroutines, count float64
	current := int64(-1)
	flush := func() {
		if count == 0 {
			return
		}
		sum.CPUPct /= count
		sum.IOReadOpsS /= count
		sum.IOWriteOpsS /= count
		sum.IOOtherOpsS /= count
		sum.IOReadBytesS /= count
		sum.IOWriteBytesS /= count
		sum.WSFileIOOpsS /= count
		sum.RSSBytes = uint64(math.Round(rss / count))
		sum.HeapAllocBytes = uint64(math.Round(heap / count))
		sum.GCHeapGoalBytes = uint64(math.Round(goal / count))
		sum.GCHeapLiveBytes = uint64(math.Round(live / count))
		sum.Goroutines = uint64(math.Round(goroutines / count))
		out = append(out, sum)
		sum = SelfSeriesPoint{}
		rss, heap, goal, live, goroutines, count = 0, 0, 0, 0, 0, 0
	}
	for idx := start; idx <= last; idx++ {
		g := (idx - first) / group
		if g != current {
			flush()
			current = g
		}
		e := r.entries[r.slot(idx)]
		if e.idx != idx {
			continue
		}
		s := r.point(e)
		sum.TS = s.TS
		sum.CPUPct += s.CPUPct
		sum.IOReadOpsS += s.IOReadOpsS
		sum.IOWriteOpsS += s.IOWriteOpsS
		sum.IOOtherOpsS += s.IOOtherOpsS
		sum.IOReadBytesS += s.IOReadBytesS
		sum.IOWriteBytesS += s.IOWriteBytesS
		sum.WSFileIOOpsS += s.WSFileIOOpsS
		sum.CPUPctMax = math.Max(sum.CPUPctMax, s.CPUPct)
		sum.IOOpsSMax = math.Max(sum.IOOpsSMax, s.IOReadOpsS+s.IOWriteOpsS+s.IOOtherOpsS)
		sum.WSFileIOOpsSMax = math.Max(sum.WSFileIOOpsSMax, s.WSFileIOOpsS)
		sum.RSSMaxBytes = max(sum.RSSMaxBytes, s.RSSBytes)
		rss += float64(s.RSSBytes)
		heap += float64(s.HeapAllocBytes)
		goal += float64(e.goal)
		live += float64(e.live)
		goroutines += float64(s.Goroutines)
		sum.AuditRetentionPasses += s.AuditRetentionPasses
		sum.AuditRingReloads += s.AuditRingReloads
		sum.AllocBytesDelta += s.AllocBytesDelta
		count++
	}
	flush()
	return out
}
