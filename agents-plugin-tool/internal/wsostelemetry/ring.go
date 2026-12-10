package wsostelemetry

import (
	"math"
	"sync"
	"time"
)

// ringEntry is 24 bytes. Timestamps are reconstructed as bucket starts, so
// fine ticks overwrite without an extra per-entry timestamp or validity bit.
type ringEntry struct {
	idx                   int64
	cpu, mem, read, write float32
}

// Ring is a fixed-capacity, in-memory history. Methods may be used concurrently.
type Ring struct {
	mu       sync.RWMutex
	bucketMS int64
	entries  []ringEntry
	newest   int64
	written  bool
}

// NewRing preallocates all entries. Invalid bucket/capacity use standard defaults;
// buckets must be at least one millisecond because SeriesPoint uses epoch ms.
func NewRing(bucket time.Duration, capacity int) *Ring {
	if bucket.Milliseconds() <= 0 {
		bucket = RingBucket
	}
	if capacity <= 0 {
		capacity = RingCapacity
	}
	r := &Ring{bucketMS: bucket.Milliseconds(), entries: make([]ringEntry, capacity)}
	for i := range r.entries {
		r.entries[i].idx = math.MinInt64
	}
	return r
}

func floorDiv(n, d int64) int64 {
	q := n / d
	if n%d < 0 {
		q--
	}
	return q
}
func (r *Ring) slot(idx int64) int {
	i := idx % int64(len(r.entries))
	if i < 0 {
		i += int64(len(r.entries))
	}
	return int(i)
}

// Put overwrites the current bucket with the latest arrival. Older samples
// outside the newest capacity buckets cannot revive stale slots.
func (r *Ring) Put(p SeriesPoint) {
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := floorDiv(p.TS, r.bucketMS)
	if r.written && idx <= r.newest-int64(len(r.entries)) {
		return
	}
	r.entries[r.slot(idx)] = ringEntry{idx, float32(p.CPUPct), float32(p.MemPct), float32(p.DiskReadBps), float32(p.DiskWriteBps)}
	if !r.written || idx > r.newest {
		r.newest, r.written = idx, true
	}
}
func (r *Ring) point(e ringEntry) SeriesPoint {
	return SeriesPoint{TS: e.idx * r.bucketMS, CPUPct: float64(e.cpu), MemPct: float64(e.mem), DiskReadBps: float64(e.read), DiskWriteBps: float64(e.write)}
}

// WindowStep returns the resolution used by Window, including empty rings.
// It uses only bucket arithmetic and performs no I/O.
func (r *Ring) WindowStep(now time.Time, window time.Duration, maxPoints int) int64 {
	if maxPoints <= 0 {
		maxPoints = SeriesMaxPoints
	}
	n := floorDiv(now.UnixMilli(), r.bucketMS) - floorDiv(now.Add(-window).UnixMilli(), r.bucketMS)
	if n <= 0 {
		return r.bucketMS
	}
	return ((n + int64(maxPoints) - 1) / int64(maxPoints)) * r.bucketMS
}

// Window returns bucket starts in (now-window, now]. Downsampling groups
// consecutive buckets, averaging only written members, and uses the latest
// member's bucket start as TS. Empty groups produce no points; no gaps are filled.
// A nonpositive maxPoints uses SeriesMaxPoints.
func (r *Ring) Window(now time.Time, window time.Duration, maxPoints int) []SeriesPoint {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]SeriesPoint, 0)
	if !r.written || window <= 0 {
		return out
	}
	if maxPoints <= 0 {
		maxPoints = SeriesMaxPoints
	}
	first := floorDiv(now.Add(-window).UnixMilli(), r.bucketMS) + 1
	last := floorDiv(now.UnixMilli(), r.bucketMS)
	n := last - first + 1
	if n <= 0 {
		return out
	}
	group := r.WindowStep(now, window, maxPoints) / r.bucketMS
	start := first
	if oldest := r.newest - int64(len(r.entries)) + 1; start < oldest {
		start = oldest
	}
	if last > r.newest {
		last = r.newest
	}
	var sum SeriesPoint
	var count int64
	var current int64 = -1
	var previousWritten int64
	havePrevious := false
	flush := func() {
		if count == 0 {
			return
		}
		v := float64(count)
		sum.CPUPct /= v
		sum.MemPct /= v
		sum.DiskReadBps /= v
		sum.DiskWriteBps /= v
		out = append(out, sum)
		sum, count = SeriesPoint{}, 0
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
		if count == 0 && havePrevious {
			sum.GapBefore = (idx-previousWritten)*r.bucketMS > (20 * time.Second).Milliseconds()
		}
		previousWritten, havePrevious = idx, true
		sum.TS = idx * r.bucketMS
		sum.CPUPct += float64(e.cpu)
		sum.MemPct += float64(e.mem)

		sum.DiskReadBps += float64(e.read)
		sum.DiskWriteBps += float64(e.write)
		count++
	}
	flush()
	return out
}

func (r *Ring) Latest() (SeriesPoint, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.written {
		return SeriesPoint{}, false
	}
	e := r.entries[r.slot(r.newest)]
	if e.idx != r.newest {
		return SeriesPoint{}, false
	}
	return r.point(e), true
}

func ParseWindow(s string) (time.Duration, bool) {
	switch s {
	case "15m":
		return 15 * time.Minute, true
	case "", "1h":
		return time.Hour, true
	case "6h":
		return 6 * time.Hour, true
	case "24h":
		return 24 * time.Hour, true
	default:
		return 0, false
	}
}
