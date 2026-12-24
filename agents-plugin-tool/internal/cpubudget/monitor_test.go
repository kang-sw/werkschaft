package cpubudget

import (
	"testing"
	"time"
)

func TestCPUMonitorInclusiveThresholds(t *testing.T) {
	start := time.Unix(100, 0)
	for _, tc := range []struct {
		name      string
		wall, cpu time.Duration
		trip      bool
	}{
		{"cumulative below", time.Second, 20*time.Second - time.Nanosecond, false},
		{"cumulative inclusive", time.Second, 20 * time.Second, true},
		{"rolling below", 10 * time.Second, 15*time.Second - time.Nanosecond, false},
		{"rolling inclusive", 10 * time.Second, 15 * time.Second, true},
		{"window incomplete", 10*time.Second - time.Nanosecond, 15 * time.Second, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NewMonitor(Config{}, start)
			if got := m.Observe(start.Add(tc.wall), tc.cpu); got != tc.trip {
				t.Fatalf("trip=%v want %v", got, tc.trip)
			}
			if m.CPUTime() != tc.cpu {
				t.Fatalf("CPU=%v want %v", m.CPUTime(), tc.cpu)
			}
			if tc.trip && (m.Observe(start.Add(30*time.Second), 40*time.Second) || m.FinishAt(start.Add(time.Minute), time.Minute)) {
				t.Fatal("latched monitor tripped twice")
			}
		})
	}
}

func TestCPUMonitorCounterDecrease(t *testing.T) {
	start := time.Unix(100, 0)
	m := NewMonitor(Config{}, start)
	for _, step := range []struct {
		wall, cpu, total time.Duration
		trip             bool
	}{
		{9 * time.Second, 12 * time.Second, 12 * time.Second, false},
		{10 * time.Second, time.Second, 12 * time.Second, false},
		{11 * time.Second, 3 * time.Second, 14 * time.Second, false},
		{12 * time.Second, 0, 14 * time.Second, false},
		{13 * time.Second, 6*time.Second - time.Nanosecond, 20*time.Second - time.Nanosecond, false},
		{14 * time.Second, 6 * time.Second, 20 * time.Second, true},
	} {
		if got := m.Observe(start.Add(step.wall), step.cpu); got != step.trip || m.CPUTime() != step.total {
			t.Fatalf("at %v: trip=%v CPU=%v want trip=%v CPU=%v", step.wall, got, m.CPUTime(), step.trip, step.total)
		}
	}
	// A decrease starts a fresh full rolling window, even with a zero counter.
	m = NewMonitor(Config{}, start)
	if m.Observe(start.Add(9*time.Second), time.Second) || m.Observe(start.Add(10*time.Second), 0) || m.Observe(start.Add(19*time.Second), 14*time.Second) {
		t.Fatal("used the pre-decrease rolling baseline")
	}
	if !m.Observe(start.Add(20*time.Second), 15*time.Second) || m.CPUTime() != 16*time.Second {
		t.Fatal("fresh rolling window did not trip")
	}
}

func TestCPUMonitorFinishAbsoluteAndRolling(t *testing.T) {
	start := time.Unix(100, 0)
	for _, tc := range []struct {
		name                  string
		sampled, final, total time.Duration
		trip                  bool
	}{
		{"overlap", 12 * time.Second, 12 * time.Second, 12 * time.Second, false},
		{"lower bound", 12 * time.Second, 8 * time.Second, 12 * time.Second, false},
		{"final cumulative", 12 * time.Second, 20 * time.Second, 20 * time.Second, true},
		{"final rolling below", 8 * time.Second, 15*time.Second - time.Nanosecond, 15*time.Second - time.Nanosecond, false},
		{"final rolling inclusive", 8 * time.Second, 15 * time.Second, 15 * time.Second, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NewMonitor(Config{}, start)
			if m.Observe(start.Add(9500*time.Millisecond), tc.sampled) {
				t.Fatal("early trip")
			}
			if got := m.FinishAt(start.Add(10*time.Second), tc.final); got != tc.trip || m.CPUTime() != tc.total {
				t.Fatalf("trip=%v CPU=%v want trip=%v CPU=%v", got, m.CPUTime(), tc.trip, tc.total)
			}
			if m.FinishAt(start.Add(10*time.Second), tc.final) {
				t.Fatal("duplicate final latch")
			}
		})
	}
	// Reaped members' deltas overlap the final absolute lower bound.
	m := NewMonitor(Config{}, start)
	m.Observe(start.Add(5*time.Second), 8*time.Second)
	m.Observe(start.Add(6*time.Second), time.Second)
	m.Observe(start.Add(7*time.Second), 5*time.Second)
	if m.FinishAt(start.Add(8*time.Second), 15*time.Second) || m.CPUTime() != 15*time.Second {
		t.Fatalf("double-counted final overlap: %v", m.CPUTime())
	}
	m = NewMonitor(Config{}, start)
	m.Observe(start.Add(9*time.Second), time.Second)
	m.Observe(start.Add(10*time.Second), 0)
	m.Observe(start.Add(19*time.Second), 14*time.Second)
	if !m.FinishAt(start.Add(20*time.Second), 16*time.Second) || m.CPUTime() != 16*time.Second {
		t.Fatalf("final rolling after counter reset: %v", m.CPUTime())
	}
}

func TestCPUMonitorSameTimestampFinalRefinement(t *testing.T) {
	start := time.Unix(100, 0)
	m := NewMonitor(Config{}, start)
	end := start.Add(10 * time.Second)
	if m.Observe(end, 14*time.Second) {
		t.Fatal("below-threshold group sample tripped")
	}
	if !m.FinishAt(end, 15*time.Second) || m.CPUTime() != 15*time.Second {
		t.Fatalf("same-timestamp fallback lost rolling threshold: %v", m.CPUTime())
	}
	if m.FinishAt(end, 15*time.Second) {
		t.Fatal("duplicate latch")
	}
}

func TestCPUMonitorInvalidSamples(t *testing.T) {
	start := time.Unix(100, 0)
	m := NewMonitor(Config{}, start)
	m.Observe(start.Add(time.Second), 2*time.Second)
	for _, point := range []sample{{start, 30 * time.Second}, {start.Add(2 * time.Second), -1}, {start.Add(time.Second), time.Second}} {
		if m.Observe(point.at, point.cpu) || m.CPUTime() != 2*time.Second {
			t.Fatal("invalid sample changed accounting")
		}
	}
	if m.Finish(19*time.Second) || !m.Finish(20*time.Second) || m.Finish(20*time.Second) {
		t.Fatal("absolute final threshold/latch")
	}
}
