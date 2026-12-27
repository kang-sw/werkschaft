package wstasks

import (
	"math"
	"time"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

const (
	historyWindow = time.Minute
	// Host samples are more than reuseWindow apart, so this many cover the window.
	livePoints = int(historyWindow / reuseWindow)
	// One point for each native ring bucket, so no value is an average.
	aggregatePoints = int(historyWindow / wsostelemetry.RingBucket)

	noCore = math.MaxUint16
)

// aggregateWindow reads the last minute of the host ring that the dashboard
// already keeps. Missing buckets stay missing. The ring stores an unavailable
// disk rate as zero, which is why History.DiskValidityKnown is always false.
func aggregateWindow(ring *wsostelemetry.Ring, now time.Time) ([]wsostelemetry.SeriesPoint, int64) {
	if ring == nil {
		return []wsostelemetry.SeriesPoint{}, wsostelemetry.RingBucket.Milliseconds()
	}
	return ring.Window(now, historyWindow, aggregatePoints), ring.WindowStep(now, historyWindow, aggregatePoints)
}

// liveRing keeps the core and network rates of the last minute. The zero value
// is ready and allocates on the first add. With maxCores CPUs it stays below
// 64 KiB.
type liveRing struct {
	points   []livePoint
	first, n int
}

type livePoint struct {
	ts     int64
	rx, tx float64  // NaN is nil
	cores  []uint16 // hundredths of a percent, noCore is nil
}

func (r *liveRing) at(i int) *livePoint {
	return &r.points[(r.first+i)%len(r.points)]
}

func (r *liveRing) add(p LivePoint) {
	if r.points == nil {
		r.points = make([]livePoint, livePoints)
	}
	if r.n > 0 && p.TS <= r.at(r.n-1).ts {
		r.n = 0 // the wall clock was set back
	}
	if r.n == len(r.points) {
		r.first = (r.first + 1) % len(r.points)
		r.n--
	}
	slot := r.at(r.n)
	r.n++
	slot.ts, slot.rx, slot.tx = p.TS, math.NaN(), math.NaN()
	if p.RX != nil && p.TX != nil {
		slot.rx, slot.tx = *p.RX, *p.TX
	}
	if cap(slot.cores) < len(p.Cores) {
		slot.cores = make([]uint16, len(p.Cores))
	}
	slot.cores = slot.cores[:len(p.Cores)]
	for i, v := range p.Cores {
		slot.cores[i] = noCore
		if v != nil {
			slot.cores[i] = uint16(math.Round(*v * 100))
		}
	}
}

// window returns a copy of the points of the last minute, oldest first.
func (r *liveRing) window(now time.Time) []LivePoint {
	to := now.UnixMilli()
	from := to - historyWindow.Milliseconds()
	out := make([]LivePoint, 0, r.n)
	cores := 0
	for i := range r.n {
		cores += len(r.at(i).cores)
	}
	// One block for all core values instead of one allocation for each.
	values, refs := make([]float64, cores), make([]*float64, cores)
	for i := range r.n {
		p := r.at(i)
		if p.ts <= from || p.ts > to {
			continue
		}
		n := len(p.cores)
		for k, v := range p.cores {
			if v != noCore {
				values[k] = float64(v) / 100
				refs[k] = &values[k]
			}
		}
		ok := !math.IsNaN(p.rx)
		out = append(out, LivePoint{TS: p.ts, Cores: refs[:n:n], RX: known(p.rx, ok), TX: known(p.tx, ok)})
		values, refs = values[n:], refs[n:]
	}
	return out
}
