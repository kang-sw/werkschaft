package wslock

import (
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

type elasticTestSampler struct {
	calls, closes int
	read          func(time.Time) wsostelemetry.HostSample
}

func (s *elasticTestSampler) Sample(now time.Time, disk bool) wsostelemetry.HostSample {
	s.calls++
	if disk {
		panic("admission must not sample disk")
	}
	return s.read(now)
}
func (s *elasticTestSampler) Close() error { s.closes++; return nil }
func elasticOK(now time.Time) wsostelemetry.HostSample {
	return wsostelemetry.HostSample{At: now, Status: wsostelemetry.StatusOK, CPUPct: 20, MemTotalBytes: 64 << 30, MemUsedBytes: 16 << 30}
}
func TestElasticWindow(t *testing.T) {
	now := time.Unix(100, 0)
	s := &elasticTestSampler{read: elasticOK}
	var w elasticWindow
	check := func(n int, warm bool) {
		t.Helper()
		_, _, got := w.headroom()
		if len(w.samples) != n || got != warm {
			t.Fatalf("samples=%d warm=%v want %d/%v", len(w.samples), got, n, warm)
		}
	}
	w.sample(s, now, time.Second)
	check(0, false) // discarded baseline
	w.sample(s, now.Add(499*time.Millisecond), time.Second)
	if s.calls != 1 {
		t.Fatal("unthrottled sampling", s.calls)
	}
	w.sample(s, now.Add(500*time.Millisecond), time.Second)
	check(1, false)
	w.sample(s, now.Add(time.Second), time.Second)
	check(2, true)
	cpu, ram, _ := w.headroom()
	if cpu != 80 || ram != 48*(1<<30) {
		t.Fatal(cpu, ram)
	}
	// Pruning happens even on a throttled iteration, without a sampler read.
	w.sample(s, now.Add(1100*time.Millisecond), 500*time.Millisecond)
	check(1, false)
	if s.calls != 3 {
		t.Fatal(s.calls)
	}
	s.read = func(at time.Time) wsostelemetry.HostSample {
		return wsostelemetry.HostSample{At: at, Status: wsostelemetry.StatusUnavailable}
	}
	w.sample(s, now.Add(1500*time.Millisecond), time.Second)
	check(0, false)
	s.read = elasticOK
	w.sample(s, now.Add(2*time.Second), time.Second)
	check(1, false)
	w.sample(s, now.Add(2500*time.Millisecond), time.Second)
	check(2, true)
	w.sample(s, now.Add(4*time.Second), time.Second)
	check(1, false)
}
func TestElasticWindowSpanAndMeans(t *testing.T) {
	now := time.Unix(100, 0)
	w := elasticWindow{samples: []wsostelemetry.HostSample{
		{At: now, CPUPct: 20, MemTotalBytes: 10, MemUsedBytes: 4},
		{At: now.Add(499 * time.Millisecond), CPUPct: 60, MemTotalBytes: 3, MemUsedBytes: 5},
	}}
	cpu, ram, warm := w.headroom()
	if warm || cpu != 60 || ram != 3 {
		t.Fatal(cpu, ram, warm)
	}
	w.samples[1].At = now.Add(500 * time.Millisecond)
	if _, _, warm = w.headroom(); !warm {
		t.Fatal("500ms span not warm")
	}
}
