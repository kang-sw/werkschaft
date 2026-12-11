package wsdashboard

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type metricsFakeClock struct {
	mu      sync.Mutex
	at      time.Time
	ticks   chan time.Time
	delays  chan time.Duration
	stopped chan struct{}
}

func newMetricsFakeClock() *metricsFakeClock {
	return &metricsFakeClock{at: time.Unix(1700000000, 0).UTC(), ticks: make(chan time.Time, 1), delays: make(chan time.Duration, 100), stopped: make(chan struct{})}
}
func (c *metricsFakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}
func (c *metricsFakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}
func (c *metricsFakeClock) clock() lockMetricsClock {
	return lockMetricsClock{now: c.now, timer: func(d time.Duration) lockMetricsTimer {
		c.delays <- d
		return &metricsFakeTimer{clock: c}
	}}
}

type metricsFakeTimer struct {
	clock *metricsFakeClock
	once  sync.Once
}

func (t *metricsFakeTimer) C() <-chan time.Time        { return t.clock.ticks }
func (t *metricsFakeTimer) Reset(d time.Duration) bool { t.clock.delays <- d; return true }
func (t *metricsFakeTimer) Stop() bool                 { t.once.Do(func() { close(t.clock.stopped) }); return true }
func (c *metricsFakeClock) wantDelay(t *testing.T, want time.Duration) {
	t.Helper()
	budget := time.NewTimer(time.Until(wstestutil.Deadline(t, 5*time.Second)))
	defer budget.Stop()
	select {
	case got := <-c.delays:
		if got != want {
			t.Fatalf("timer delay = %s, want %s", got, want)
		}
	case <-budget.C:
		t.Fatal("sampler did not schedule next tick")
	}
}
func startMetricsLoop(t *testing.T, m *lockMetricsManager) func() {
	t.Helper()
	stop := make(chan struct{})
	var once sync.Once
	shutdown := func() { once.Do(func() { close(stop) }); wstestutil.WaitSignal(t, "metrics loop joined", m.done) }
	t.Cleanup(shutdown)
	go m.run(stop)
	return shutdown
}

func TestLockMetricsSamplerCadenceIdleAndReset(t *testing.T) {
	d, s, c := metricsFixture(t)
	m := d.lockMetrics
	// Arm the read-path sentinel after service attachment; attachment now
	// legitimately consults the projector to propagate configured profiles.
	forbidden := LockService(metricsForbiddenService{})
	d.lockService.Store(&forbidden)
	startMetricsLoop(t, m)
	c.wantDelay(t, 5*time.Second)
	c.advance(5 * time.Second)
	c.ticks <- c.now()
	c.wantDelay(t, 5*time.Second)
	if !reflect.DeepEqual(s.calls(), []bool{true}) {
		t.Fatal(s.calls())
	}
	if _, ok := m.hosts["local"].ring.Latest(); !ok {
		t.Fatal("idle tick did not populate ring")
	}
	d.SetLockService(nil)
	metricsAnswer(t, d, "?scope=modal")
	c.wantDelay(t, 1500*time.Millisecond)
	m.mu.Lock()
	m.deltas.Rates("attempt", c.now(), time.Second, 10, 10)
	m.hosts["local"].slots["slot"] = lockMetricsSlot{AttemptID: "attempt"}
	m.mu.Unlock()
	c.advance(59 * time.Second)
	c.ticks <- c.now()
	c.wantDelay(t, time.Second) // schedule the exact idle deadline, not a late fine tick
	c.advance(time.Second)
	c.ticks <- c.now()
	c.wantDelay(t, 5*time.Second)
	m.mu.Lock()
	if len(m.hosts["local"].slots) != 0 {
		t.Error("idle retained slots")
	}
	cpu, read, write := m.deltas.Rates("attempt", c.now(), 100*time.Second, 1000, 1000)
	if cpu != 0 || read != 0 || write != 0 {
		t.Error("idle retained delta baseline")
	}
	if len(m.cache) != 0 {
		t.Error("idle retained modal answers")
	}
	m.mu.Unlock()
	s.mu.Lock()
	closes := s.closes
	s.mu.Unlock()
	if closes != 0 {
		t.Fatal("idle closed sampler")
	}
	metricsAnswer(t, d, "?scope=modal")
	c.wantDelay(t, 1500*time.Millisecond)
}

func TestLockMetricsModalCachedPollExtendsIdle(t *testing.T) {
	d, _, c := metricsFixture(t)
	m := d.lockMetrics
	startMetricsLoop(t, m)
	c.wantDelay(t, 5*time.Second)
	first := metricsAnswer(t, d, "?scope=modal")
	c.wantDelay(t, lockMetricsFine)
	c.advance(500 * time.Millisecond)
	if got := metricsAnswer(t, d, "?scope=modal"); !reflect.DeepEqual(first, got) {
		t.Fatal("cached poll resampled")
	}
	c.advance(59500 * time.Millisecond)
	c.ticks <- c.now()
	c.wantDelay(t, 500*time.Millisecond)
	c.advance(500 * time.Millisecond)
	c.ticks <- c.now()
	c.wantDelay(t, 5*time.Second)
}

func TestLockMetricsSamplerFineTicksFoldAndStop(t *testing.T) {
	d, s, c := metricsFixture(t)
	m := d.lockMetrics
	stop := startMetricsLoop(t, m)
	c.wantDelay(t, lockMetricsCoarse)
	metricsAnswer(t, d, "?scope=modal")
	c.wantDelay(t, lockMetricsFine)
	for i := 0; i < 3; i++ {
		c.advance(lockMetricsFine)
		c.ticks <- c.now()
		c.wantDelay(t, lockMetricsFine)
	}
	m.mu.Lock()
	series := m.hosts["local"].ring.Window(c.now(), time.Hour, wsostelemetry.SeriesMaxPoints)
	m.mu.Unlock()
	if len(series) != 1 {
		t.Fatalf("fine ticks used %d buckets", len(series))
	}
	stop()
	wstestutil.WaitSignal(t, "metrics timer stopped", c.stopped)
	if len(s.calls()) != 4 {
		t.Fatal(s.calls())
	}
}

func TestLockMetricsDaemonCloseAndRegisteredRoute(t *testing.T) {
	d := startTestDaemon(t, t.TempDir(), "1.0.0")
	m := d.lockMetrics
	if m == nil {
		t.Fatal("daemon did not create metrics manager")
	}
	s := &metricsFakeSampler{}
	m.mu.Lock()
	_ = m.sampler.Close()
	m.sampler = s
	m.mu.Unlock()
	r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+LockMetricsPath, nil)
	r.RemoteAddr = "127.0.0.1:123"
	r.AddCookie(authCookie(t, d))
	w := httptest.NewRecorder()
	d.Handler().ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("registered route: %d %s", w.Code, w.Body.String())
	}
	d.Close()
	wstestutil.WaitSignal(t, "daemon metrics sampler joined", m.done)
	wstestutil.WaitSignal(t, "daemon close finished", d.Done())
	s.mu.Lock()
	closes := s.closes
	s.mu.Unlock()
	if closes != 1 {
		t.Fatalf("sampler closed %d times", closes)
	}
	d.Close()
}
