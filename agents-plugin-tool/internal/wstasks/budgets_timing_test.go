//go:build timing

package wstasks

import (
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	hostBudget    = time.Millisecond      // p95 of a host request
	processBudget = 20 * time.Millisecond // p95 of a host and process request
)

// budgetCPU names the processor where a file or variable has it. macOS only
// offers a sysctl, which this portable file cannot call.
func budgetCPU() string {
	if b, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if key, value, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(key) == "model name" {
				return strings.TrimSpace(value)
			}
		}
	}
	if name := os.Getenv("PROCESSOR_IDENTIFIER"); name != "" {
		return name
	}
	return "unknown"
}

// measureLatency returns the p95 of the samples and logs the distribution.
func measureLatency(t *testing.T, mode, workload string, samples, batch int, tick func()) time.Duration {
	t.Helper()
	took := make([]time.Duration, samples)
	for i := range took {
		start := time.Now()
		for range batch {
			tick()
		}
		took[i] = time.Since(start) / time.Duration(batch)
	}
	slices.Sort(took)
	p95 := took[(95*samples+99)/100-1]
	us := func(d time.Duration) float64 { return float64(d) / float64(time.Microsecond) }
	t.Logf("%s, %s: samples=%d batch=%d p50=%.1fus p95=%.1fus max=%.1fus; %s/%s, %s, cpu=%q, cpus=%d, GOMAXPROCS=%d",
		mode, workload, samples, batch, us(took[(samples+1)/2-1]), us(p95), us(took[samples-1]),
		runtime.GOOS, runtime.GOARCH, runtime.Version(), budgetCPU(), runtime.NumCPU(), runtime.GOMAXPROCS(0))
	return p95
}

// hostBatch is the number of host requests in one sample. The Windows clock
// may be coarser than the budget, so a sample there is a mean of several.
func hostBatch() int {
	if runtime.GOOS == "windows" {
		return 32
	}
	return 1
}

// Gate 8 on a fixed workload, without the cost of the native calls.
func TestTaskBudgetFixtureLatency(t *testing.T) {
	w := budgetWorkload{1000, 8, 12}
	src, tags := w.source()
	r := newBudgetRig(t, func() source { return src }, tags)
	r.tick(true, false, nil)

	const hostSamples, processSamples = 1000, 300
	if p95 := measureLatency(t, "fixture", "host request with 16 cores", hostSamples, hostBatch(), func() { r.tick(false, false, nil) }); p95 > hostBudget {
		t.Errorf("host request p95 %v, want at most %v", p95, hostBudget)
	}
	if src.passes != 1 {
		t.Errorf("host requests listed the processes %d times", src.passes-1)
	}
	workload := "host and process request with 1000 processes, 8 concurrent jobs, 3 agents"
	if p95 := measureLatency(t, "fixture", workload, processSamples, 1, func() { r.tick(true, false, nil) }); p95 > processBudget {
		t.Errorf("process request p95 %v, want at most %v", p95, processBudget)
	}
	w.check(t, r.last.Tree)
	if want := 1 + processSamples; src.passes != want || r.hooks != want {
		t.Errorf("%d enumerations and %d hook calls for %d process passes", src.passes, r.hooks, want)
	}
}

// countingSource counts the process enumerations of a native source.
type countingSource struct {
	source
	passes int
}

func (s *countingSource) processes() ([]processReading, error) {
	s.passes++
	return s.source.processes()
}

// Gate 8 on this machine. The number of processes is not under our control, so
// the process time is only recorded.
func TestTaskBudgetNativeLatency(t *testing.T) {
	src := &countingSource{}
	r := newBudgetRig(t, func() source { src.source = newSource(); return src }, Attribution{})
	measureLatency(t, "native", "first request, which opens the source", 1, 1, func() { r.tick(true, false, nil) })

	if p95 := measureLatency(t, "native", "host request", 500, hostBatch(), func() { r.tick(false, false, nil) }); p95 > hostBudget {
		t.Errorf("host request p95 %v, want at most %v", p95, hostBudget)
	}
	// The core counters may not have moved since the last request, so warming is
	// fine. A failed reading would make the request look cheaper than it is.
	for metric, status := range r.last.Host.Status {
		if status == failed {
			t.Errorf("the host request did not read %s", metric)
		}
	}

	const samples = 100
	low, high := 1<<30, 0
	measureLatency(t, "native", "host and process request", samples, 1, func() {
		r.tick(true, false, nil)
		low, high = min(low, r.last.Total), max(high, r.last.Total)
	})
	tree := r.last.Tree
	t.Logf("native, host and process request: %d to %d processes, %d rows, recorded without a limit", low, high, len(tree.Processes))
	if tree.Status != measured || src.passes != 1+samples || r.hooks != 1+samples {
		t.Errorf("status %s, %d enumerations and %d hook calls for %d process passes", tree.Status, src.passes, r.hooks, 1+samples)
	}
}
