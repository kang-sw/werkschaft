package wsdashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

type metricsFakeSampler struct {
	mu     sync.Mutex
	disks  []bool
	closes int
	status string
}

func (s *metricsFakeSampler) Sample(now time.Time, disk bool) wsostelemetry.HostSample {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.disks = append(s.disks, disk)
	status := s.status
	if status == "" {
		status = wsostelemetry.StatusOK
	}
	// Deliberately return disk values even when false: the pill must omit them.
	return wsostelemetry.HostSample{At: now, Status: status, CPUPct: 12.34, MemUsedBytes: 128, MemTotalBytes: 512,
		MemPct: 25.04, Disk: disk, DiskReadBps: 111.16, DiskWriteBps: 222.24, DiskUnavailableReason: "warming_up"}
}
func (s *metricsFakeSampler) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closes++
	return nil
}
func (s *metricsFakeSampler) calls() []bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]bool(nil), s.disks...)
}

func metricsFixture(t *testing.T) (*Daemon, *metricsFakeSampler, *metricsFakeClock) {
	t.Helper()
	s := &metricsFakeSampler{}
	c := newMetricsFakeClock()
	d := &Daemon{lockMetrics: newLockMetricsManager(s, c.clock())}
	t.Cleanup(d.lockMetrics.close)
	return d, s, c
}
func metricsRequest(d *Daemon, query string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+LockMetricsPath+query, nil)
	r.RemoteAddr = "127.0.0.1:1234"
	w := httptest.NewRecorder()
	d.handleLockMetrics(w, r)
	return w
}
func metricsAnswer(t *testing.T, d *Daemon, query string) lockMetricsResponse {
	t.Helper()
	w := metricsRequest(d, query)
	var answer lockMetricsResponse
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &answer) != nil {
		t.Fatalf("metrics: %d %s", w.Code, w.Body.String())
	}
	if w.Header().Get("Content-Type") != "application/json" || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers = %v", w.Header())
	}
	return answer
}

type metricsForbiddenService struct{ wakeLockService }

func (metricsForbiddenService) LockProjection() *wslockview.Projector {
	panic("pill touched projector")
}

func TestLockMetricsGuards(t *testing.T) {
	d, s, _ := metricsFixture(t)
	for _, tc := range []struct {
		name, method, query, peer, origin, site string
		status                                  int
	}{
		{name: "non-local", method: "GET", peer: "192.0.2.1:123", status: 403},
		{name: "post", method: "POST", status: 405},
		{name: "cross-site", method: "GET", site: "cross-site", status: 405},
		{name: "foreign-origin", method: "GET", origin: "https://foreign.invalid", status: 405},
		{name: "scope", method: "GET", query: "?scope=unknown", status: 400},
		{name: "window", method: "GET", query: "?scope=modal&window=7m", status: 400},
		{name: "pill-window", method: "GET", query: "?window=bad", status: 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, "http://127.0.0.1"+LockMetricsPath+tc.query, nil)
			r.RemoteAddr = "127.0.0.1:123"
			if tc.peer != "" {
				r.RemoteAddr = tc.peer
			}
			r.Header.Set("Origin", tc.origin)
			r.Header.Set("Sec-Fetch-Site", tc.site)
			w := httptest.NewRecorder()
			d.handleLockMetrics(w, r)
			if w.Code != tc.status {
				t.Fatalf("got %d: %s", w.Code, w.Body.String())
			}
		})
	}
	if len(s.calls()) != 0 {
		t.Fatal("guarded request sampled host")
	}
}

func TestLockMetricsPillAndReuse(t *testing.T) {
	d, s, c := metricsFixture(t)
	// Arm the read-path sentinel after service attachment; attachment now
	// legitimately consults the projector to propagate configured profiles.
	forbidden := LockService(metricsForbiddenService{})
	d.lockService.Store(&forbidden)
	first := metricsAnswer(t, d, "")
	if first.Scope != "pill" || first.Local.Status != "ok" || first.Local.CPUPct != 12.3 || first.Local.MemPct != 25 || first.Local.MemUsedBytes != 128 || first.Local.MemTotalBytes != 512 || first.Hosts != nil || first.Local.DiskReadBps != 0 || first.Local.DiskWriteBps != 0 || first.Local.DiskUnavailableReason != "" {
		t.Fatalf("pill = %+v", first)
	}
	var raw map[string]json.RawMessage
	_ = json.Unmarshal(metricsRequest(d, "").Body.Bytes(), &raw)
	if _, ok := raw["hosts"]; ok {
		t.Fatal("pill contains hosts")
	}
	c.advance(999 * time.Millisecond)
	if got := metricsAnswer(t, d, "?scope=pill&window=24h"); !reflect.DeepEqual(first, got) {
		t.Fatal("pill cache not reused")
	}
	if got := s.calls(); !reflect.DeepEqual(got, []bool{false}) {
		t.Fatal(got)
	}
	c.advance(time.Millisecond)
	if got := metricsAnswer(t, d, ""); !got.CollectedAt.After(first.CollectedAt) {
		t.Fatal("stale cache")
	}
	if got := s.calls(); !reflect.DeepEqual(got, []bool{false, false}) {
		t.Fatal(got)
	}
}

func TestLockMetricsModalShapeWindowsAndReuse(t *testing.T) {
	d, s, c := metricsFixture(t)
	now := c.now()
	ring := d.lockMetrics.hosts["local"].ring
	for _, age := range []time.Duration{2 * time.Hour, 30 * time.Minute, 10 * time.Minute} {
		ring.Put(wsostelemetry.SeriesPoint{TS: now.Add(-age).UnixMilli(), CPUPct: 40})
	}
	pill := metricsAnswer(t, d, "")
	first := metricsAnswer(t, d, "?scope=modal&window=15m")
	h := first.Hosts["local"]
	if first.Scope != "modal" || len(first.Hosts) != 1 || h == nil || h.Status != "ok" || h.SampledAt == nil || !h.SampledAt.Equal(now) || h.Slots == nil || len(h.Slots) != 0 || h.Series == nil || len(h.Series) != 2 || h.DiskReadBps != 111.2 || h.DiskWriteBps != 222.2 || h.DiskUnavailableReason != "warming_up" || first.Local.DiskUnavailableReason != h.DiskUnavailableReason {
		t.Fatalf("modal = %+v / %+v", first, h)
	}
	if len(d.lockMetrics.active) != 1 {
		t.Fatal("modal did not signal loop")
	}
	for i := 0; i < 20; i++ {
		if got := metricsAnswer(t, d, "?scope=modal&window=15m"); !reflect.DeepEqual(got, first) {
			t.Fatal("modal cache not reused")
		}
	}
	if !reflect.DeepEqual(s.calls(), []bool{false, true}) {
		t.Fatal(s.calls())
	}
	for _, tc := range []struct {
		query string
		count int
	}{{"?scope=modal", 3}, {"?scope=modal&window=6h", 4}, {"?scope=modal&window=24h", 4}} {
		if got := len(metricsAnswer(t, d, tc.query).Hosts["local"].Series); got != tc.count {
			t.Fatalf("%s series = %d", tc.query, got)
		}
	}
	if !reflect.DeepEqual(pill, metricsAnswer(t, d, "")) {
		t.Fatal("modal contaminated pill cache")
	}
	c.advance(time.Second)
	if got := metricsAnswer(t, d, "?scope=modal&window=15m"); !got.CollectedAt.After(first.CollectedAt) {
		t.Fatal("stale modal cache")
	}
	s.mu.Lock()
	s.status = wsostelemetry.StatusUnavailable
	s.mu.Unlock()
	c.advance(time.Second)
	if got := metricsAnswer(t, d, "?scope=modal"); got.Local.Status != "unavailable" || got.Hosts["local"].Status != "unavailable" {
		t.Fatal(got)
	}
}

func TestLockMetricsPublicHandlerLocalOnly(t *testing.T) {
	f := startPageFixture(t, lanMode)
	token := readLANToken(t, f.dir)
	for _, tc := range []struct {
		name string
		v    viewer
		want int
	}{
		{"remote anonymous", viewer{peer: "192.0.2.1:1234", host: "localhost"}, http.StatusForbidden},
		{"remote token", viewer{peer: "192.0.2.1:1234", host: "localhost", query: token}, http.StatusForbidden},
		{"remote cookie", viewer{peer: "192.0.2.1:1234", host: "localhost", cookie: token}, http.StatusForbidden},
		{"local anonymous", viewer{peer: "127.0.0.1:1234", host: "localhost"}, http.StatusUnauthorized},
		{"local authenticated", viewer{peer: "127.0.0.1:1234", host: "localhost", localCookie: true}, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := serve(f.d, tc.v, http.MethodGet, LockMetricsPath, "")
			if rec.Code != tc.want {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if tc.want == http.StatusForbidden {
				var answer struct{ Code string }
				if rec.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(rec.Body.Bytes(), &answer) != nil || answer.Code != "forbidden" {
					t.Fatalf("denial=%v %s", rec.Header(), rec.Body.String())
				}
			}
		})
	}
	req := httptest.NewRequest(http.MethodGet, LockMetricsPath, nil)
	if accessExempt(req) {
		t.Fatal("metrics became an authentication exemption")
	}
}

func TestLockMetricsStep(t *testing.T) {
	d, _, _ := metricsFixture(t)
	for _, tc := range []struct {
		window string
		step   int64
	}{{"15m", 5000}, {"1h", 5000}, {"6h", 30000}, {"24h", 120000}} {
		answer := metricsAnswer(t, d, "?scope=modal&window="+tc.window)
		if answer.StepMS != tc.step {
			t.Fatalf("%s: step=%d", tc.window, answer.StepMS)
		}
	}
}

func TestLockMetricsPartialGroupGap(t *testing.T) {
	for _, name := range []string{"6h", "24h"} {
		t.Run(name, func(t *testing.T) {
			d, _, c := metricsFixture(t)
			window, _ := wsostelemetry.ParseWindow(name)
			r := d.lockMetrics.hosts["local"].ring
			step := r.WindowStep(c.now(), window, wsostelemetry.SeriesMaxPoints)
			base := c.now().Add(-window).Truncate(wsostelemetry.RingBucket).Add(wsostelemetry.RingBucket).UnixMilli()
			for ts := base; ts < base+step; ts += 5000 {
				r.Put(wsostelemetry.SeriesPoint{TS: ts})
			}
			r.Put(wsostelemetry.SeriesPoint{TS: base + 2*step})
			answer := metricsAnswer(t, d, "?scope=modal&window="+name)
			points := answer.Hosts["local"].Series
			if answer.StepMS != step || len(points) < 2 || points[0].GapBefore || !points[1].GapBefore || points[1].TS != base+2*step {
				t.Fatalf("answer=%+v points=%+v", answer, points)
			}
		})
	}
}
