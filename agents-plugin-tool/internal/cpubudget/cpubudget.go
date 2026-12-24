// Package cpubudget monitors cumulative process-tree CPU without acquiring locks.
package cpubudget

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var ErrTreeGone = errors.New("CPU accounting tree gone")
var ErrUnsupported = errors.New("CPU accounting unsupported")
var ErrAccountingUnavailable = errors.New("CPU accounting unavailable")

// Three consecutive failures bound an unmonitored tree to two sample intervals
// after its first failed sample. A successful sample resets the allowance.
const maxSamplingErrors = 3

// Advisory is an immutable snapshot taken once when a local unlocked job
// crosses its CPU budget. CPUTime includes all observed group members.
type Advisory struct {
	CPUTime time.Duration `json:"cpu_ns"`
	Demoted bool          `json:"demoted"`
}

// Sampler reports cumulative user+kernel CPU, including reaped descendants
// where the accounting source retains them. Implementations are single-owner.
type Sampler interface{ CPUTime() (time.Duration, error) }

// Config uses 150 percent, 10 seconds and 1 second for zero fields.
// One fully occupied logical core is 100 percent. Use positive overrides.
type Config struct {
	Percent          int
	Window, Interval time.Duration
}

func (c Config) defaults() Config {
	if c.Percent == 0 {
		c.Percent = 150
	}
	if c.Window == 0 {
		c.Window = 10 * time.Second
	}
	if c.Interval == 0 {
		c.Interval = time.Second
	}
	return c
}

// Trip reports the measured window average and time since the baseline.
type Trip struct {
	CPUPercent      float64
	Window, Elapsed time.Duration
}
type sample struct {
	at  time.Time
	cpu time.Duration
}

// Breaker is single-owner. Counter resets restart the observation window.
// Samples closer than Interval are ignored, bounding storage to Window/Interval+2.
type Breaker struct {
	cfg     Config
	samples []sample
	start   time.Time
	tripped bool
}

func NewBreaker(c Config) *Breaker { return &Breaker{cfg: c.defaults()} }
func (b *Breaker) Observe(now time.Time, cpu time.Duration) (Trip, bool) {
	return b.observe(now, cpu, false)
}

// A monitor's final observation may fall between ticks. Keep that endpoint so
// a just-completed full window is assessed without changing remote Watch.
func (b *Breaker) observe(now time.Time, cpu time.Duration, endpoint bool) (Trip, bool) {
	if b.tripped || cpu < 0 {
		return Trip{}, false
	}
	n := len(b.samples)
	if n > 0 {
		last := b.samples[n-1]
		if !now.After(last.at) {
			if !endpoint || !now.Equal(last.at) || cpu < last.cpu {
				return Trip{}, false
			}
			// A post-wait lower bound can refine a group sample taken at
			// this same instant. Replace its endpoint without adding a tick.
			b.samples = b.samples[:n-1]
		}
		if cpu < last.cpu {
			b.samples = nil
			n = 0
			b.start = time.Time{}
		} else if !endpoint && now.Sub(last.at) < b.cfg.Interval {
			return Trip{}, false
		}
	}
	if b.start.IsZero() {
		b.start = now
	}
	b.samples = append(b.samples, sample{now, cpu})
	cutoff := now.Add(-b.cfg.Window)
	// Keep the closest sample at or before the boundary.
	for len(b.samples) > 1 && !b.samples[1].at.After(cutoff) {
		copy(b.samples, b.samples[1:])
		b.samples = b.samples[:len(b.samples)-1]
	}
	first := b.samples[0]
	wall := now.Sub(first.at)
	if wall < b.cfg.Window {
		return Trip{}, false
	}
	pct := float64(cpu-first.cpu) / float64(wall) * 100
	if pct < float64(b.cfg.Percent) {
		return Trip{}, false
	}
	b.tripped = true
	return Trip{pct, wall, now.Sub(b.start)}, true
}

// Clock and Ticker keep Watch deterministic without depending on lock packages.
type Clock interface {
	Now() time.Time
	NewTicker(time.Duration) Ticker
}
type Ticker interface {
	C() <-chan time.Time
	Stop()
}
type realClock struct{}
type realTicker struct{ *time.Ticker }

func (realClock) Now() time.Time                   { return time.Now() }
func (realClock) NewTicker(d time.Duration) Ticker { return realTicker{time.NewTicker(d)} }
func (t realTicker) C() <-chan time.Time           { return t.Ticker.C }

// Watch takes an immediate baseline, tolerates bounded transient errors, and
// stops on ErrAccountingUnavailable, ErrTreeGone, cancellation, or its first
// trip. The caller owns sampler handles.
// A nil clock uses real time. Invalid negative configuration returns an error.
func Watch(ctx context.Context, cfg Config, s Sampler, clock Clock, onTrip func(Trip)) error {
	cfg = cfg.defaults()
	if cfg.Percent < 0 || cfg.Window < 0 || cfg.Interval < 0 {
		return errors.New("invalid CPU budget")
	}
	if clock == nil {
		clock = realClock{}
	}
	b := NewBreaker(cfg)
	failures := 0
	observe := func(now time.Time) (bool, error) {
		if ctx.Err() != nil {
			return true, ctx.Err()
		}
		cpu, err := s.CPUTime()
		if errors.Is(err, ErrTreeGone) {
			return true, ErrTreeGone
		}
		if err != nil {
			failures++
			if failures >= maxSamplingErrors {
				return true, fmt.Errorf("%w: %v", ErrAccountingUnavailable, err)
			}
			return false, nil
		}
		failures = 0
		if trip, ok := b.Observe(now, cpu); ok {
			onTrip(trip)
			return true, nil
		}
		return false, nil
	}
	if done, err := observe(clock.Now()); done {
		return err
	}
	ticker := clock.NewTicker(cfg.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case now := <-ticker.C():
			if done, err := observe(now); done {
				return err
			}
		}
	}
}
