package cpubudget

import "time"

// Monitor is a single-owner advisory latch. Unlike Watch it includes CPU spent
// before the first tick and preserves positive deltas across group resets.
// A counter decrease resets only the rolling window, never accrued CPU.
type Monitor struct {
	breaker     *Breaker
	last, total time.Duration
	at          time.Time
	tripped     bool
}

func NewMonitor(cfg Config, started time.Time) *Monitor {
	m := &Monitor{breaker: NewBreaker(cfg), at: started}
	m.breaker.Observe(started, 0)
	return m
}

func (m *Monitor) Observe(now time.Time, cpu time.Duration) bool {
	if m.tripped || cpu < 0 || now.Before(m.at) || now.Equal(m.at) && cpu <= m.last {
		return false
	}
	if cpu >= m.last {
		m.total += cpu - m.last
	}
	m.last, m.at = cpu, now
	_, rolling := m.breaker.observe(now, cpu, true)
	if rolling || m.total >= 20*time.Second {
		m.tripped = true
		return true
	}
	return false
}

// Finish merges an absolute post-wait accounting lower bound, never adding it
// to sampled CPU. Observe the final group sample first to check rolling usage.
func (m *Monitor) Finish(cpu time.Duration) bool {
	m.total = max(m.total, cpu)
	if m.tripped {
		return false
	}
	if m.total >= 20*time.Second {
		m.tripped = true
		return true
	}
	return false
}

// FinishAt also assesses the final window when a group has already disappeared
// and only post-wait CPU remains. Add only previously unobserved absolute CPU
// to the current counter epoch; departed members' accrued deltas stay counted
// exactly once. No final sample may trigger process reprioritization.
func (m *Monitor) FinishAt(now time.Time, cpu time.Duration) bool {
	if m.tripped {
		return false
	}
	endpoint := m.last + max(cpu-m.total, 0)
	tripped := m.Observe(now, endpoint)
	finalTrip := m.Finish(cpu)
	return tripped || finalTrip
}

func (m *Monitor) CPUTime() time.Duration { return m.total }
