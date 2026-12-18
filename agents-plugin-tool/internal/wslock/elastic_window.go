package wslock

import (
	"time"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

const elasticSampleInterval = 500 * time.Millisecond

// elasticWindow is attempt-local, bounded by the configured time window and
// sampling cadence. It adds no timers, processes, or protocol file operations.
type elasticWindow struct {
	sampled bool
	last    time.Time
	samples []wsostelemetry.HostSample
}

func (w *elasticWindow) prune(now time.Time, span time.Duration) {
	cutoff := now.Add(-span)
	n := 0
	for _, sample := range w.samples {
		if !sample.At.Before(cutoff) {
			w.samples[n] = sample
			n++
		}
	}
	w.samples = w.samples[:n]
}

func (w *elasticWindow) sample(s wsostelemetry.Sampler, now time.Time, span time.Duration) {
	w.prune(now, span)
	if w.sampled && now.Sub(w.last) < elasticSampleInterval {
		return
	}
	p := s.Sample(now, false)
	first := !w.sampled
	w.sampled, w.last = true, now
	// The first delta is a CPU baseline, never headroom evidence.
	if first || p.Status != wsostelemetry.StatusOK {
		w.samples = w.samples[:0]
		return
	}
	w.samples = append(w.samples, p)
	w.prune(now, span)
}

func (w *elasticWindow) headroom() (freeCPU, freeRAM float64, warm bool) {
	if len(w.samples) < 2 {
		return 0, 0, false
	}
	first, last := w.samples[0].At, w.samples[0].At
	var cpu, ram float64
	for _, p := range w.samples {
		if p.At.Before(first) {
			first = p.At
		}
		if p.At.After(last) {
			last = p.At
		}
		cpu += p.CPUPct
		if p.MemTotalBytes > p.MemUsedBytes {
			ram += float64(p.MemTotalBytes - p.MemUsedBytes)
		}
	}
	n := float64(len(w.samples))
	return 100 - cpu/n, ram / n, last.Sub(first) >= elasticSampleInterval
}

func withinCooldown(now time.Time, acquiredAt int64, cooldown time.Duration) bool {
	return acquiredAt > 0 && now.Sub(time.UnixMilli(acquiredAt)) < cooldown
}

func (a *Lease) elasticGuard(w *elasticWindow, acquiredAt int64) bool {
	if a.sampler == nil {
		a.sampler = a.lock.options.HostSampler()
	}
	now := a.lock.options.Clock()
	// Warm-up overlaps cooldown, including iterations that cannot yet admit.
	w.sample(a.sampler, now, a.elastic.SampleWindow)
	cpu, ram, warm := w.headroom()
	return warm && !withinCooldown(now, acquiredAt, a.elastic.Cooldown) &&
		cpu >= a.elastic.MinFreeCPUPct && ram >= a.elastic.MinFreeRAMGB*(1<<30)
}

// Per (4403)=a, safety holds for arbitrary gate delays; weak-fair progress
// assumes an eventually stable suffix where each tentative guard completes
// gate validation within its positive cooldown. The independent gate timeout
// fails the attempt if validation stalls, even when the cooldown is longer.
func (a *Lease) cooldownConflict(o laneOccupancy) bool {
	return a.guardPath && a.elastic != nil &&
		withinCooldown(a.lock.options.Clock(), o.maxAcquiredAt, a.elastic.Cooldown)
}

func keepSamplerWhileHeld(l *Lease) bool {
	_, ok := l.domain.(elasticQoSDomain)
	return l.elastic != nil && ok
}

func (a *Lease) closeSampler() {
	if a.sampler != nil {
		_ = a.sampler.Close()
		a.sampler = nil
	}
}
