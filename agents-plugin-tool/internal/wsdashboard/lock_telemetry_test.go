package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

func telemetryFixture(t *testing.T) (*Daemon, *metricsFakeClock) {
	t.Helper()
	d, _, c := metricsFixture(t)
	d.endpoint.Token = "secret"
	profiles := []string{"builder", "other", "absent"}
	d.lockProfiles.Store(&profiles)
	return d, c
}

func telemetryRequest(d *Daemon, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+LockTelemetryPath, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Set("Authorization", "Bearer "+d.endpoint.Token)
	w := httptest.NewRecorder()
	d.Handler().ServeHTTP(w, r)
	return w
}

func telemetryBody() LockTelemetryBody {
	return LockTelemetryBody{Profile: "builder", Frame: wslockremote.TelemetryFrame{
		SampledAt: 1, // Deliberately unrelated to the daemon's receive clock.
		Host: wslockremote.TelemetryHost{CPUPct: 42.34, MemPct: 25.04, MemUsedBytes: 128, MemTotalBytes: 512,
			DiskReadBps: 111.16, DiskWriteBps: 222.24, DiskUnavailableReason: "warming_up"},
		Slots: []wslockremote.TelemetrySlot{
			{Lane: "default", Attempt: "one", Capacity: 1, CPUPct: 120.34, MemBytes: 123,
				IOReadBps: 10.16, IOWriteBps: 20.24, Procs: 2, Breakaway: true, UnavailableReason: "job_breakaway"},
			{Lane: "parallel", Attempt: "two", Slot: 1, Capacity: 2},
			{Lane: "multi", Attempt: "three", Slot: 0, Slots: []int{1, 2}, Capacity: 3},
		},
		Lanes: json.RawMessage(`{"parallel":{"capacity":2}}`),
	}}
}

func sendTelemetry(t *testing.T, d *Daemon, body LockTelemetryBody) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	w := telemetryRequest(d, string(raw))
	if w.Code != http.StatusNoContent || w.Body.Len() != 0 {
		t.Fatalf("telemetry: %d %s", w.Code, w.Body.String())
	}
}

func TestLockTelemetryGuards(t *testing.T) {
	d, _ := telemetryFixture(t)
	for _, tc := range []struct {
		name, method, token, peer, origin, body, code string
		status                                        int
	}{
		{name: "method", method: "GET", status: 405, code: "method_not_allowed"},
		{name: "missing bearer", status: 401, code: "unauthorized"},
		{name: "wrong bearer", token: "wrong", status: 401, code: "unauthorized"},
		{name: "non-loopback", token: "secret", peer: "192.0.2.1:12", status: 403, code: "forbidden"},
		{name: "origin", token: "secret", origin: "http://127.0.0.1", status: 403, code: "forbidden"},
		{name: "malformed", token: "secret", body: "{", status: 400, code: "bad_json"},
		{name: "trailing value", token: "secret", body: `{"profile":"builder"} {}`, status: 400, code: "bad_json"},
		{name: "trailing garbage", token: "secret", body: `{"profile":"builder"} x`, status: 400, code: "bad_json"},
		{name: "oversized value", token: "secret", body: `{"profile":"builder","padding":"` + strings.Repeat("x", 256<<10) + `"}`, status: 400, code: "bad_json"},
		{name: "oversized whitespace", token: "secret", body: `{"profile":"builder"}` + strings.Repeat(" ", 256<<10), status: 400, code: "bad_json"},
		{name: "empty profile", token: "secret", body: "{}", status: 400, code: "bad_profile"},
		{name: "unknown profile", token: "secret", body: `{"profile":"stray"}`, status: 404, code: "unknown_profile"},
		{name: "local profile", token: "secret", body: `{"profile":"local"}`, status: 404, code: "unknown_profile"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			method, peer := tc.method, tc.peer
			if method == "" {
				method = http.MethodPost
			}
			if peer == "" {
				peer = "127.0.0.1:12"
			}
			r := httptest.NewRequest(method, "http://127.0.0.1"+LockTelemetryPath, strings.NewReader(tc.body))
			r.RemoteAddr = peer
			r.Header.Set("Origin", tc.origin)
			if tc.token != "" {
				r.Header.Set("Authorization", "Bearer "+tc.token)
			}
			w := httptest.NewRecorder()
			// Exercise the handler directly: the outer access gate intentionally
			// refuses non-machine callers before routing, as it does for wakes.
			d.handleLockTelemetry(w, r)
			var answer struct{ Code string }
			if w.Code != tc.status || json.Unmarshal(w.Body.Bytes(), &answer) != nil || answer.Code != tc.code {
				t.Fatalf("got %d %s, want %d %s", w.Code, w.Body.String(), tc.status, tc.code)
			}
			if len(d.lockMetrics.hosts) != 1 {
				t.Fatal("guarded request allocated remote entry")
			}
		})
	}
	// Full routing must accept the machine bearer without a browser cookie.
	w := telemetryRequest(d, `{"profile":"stray"}`)
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "unknown_profile") {
		t.Fatalf("registered route: %d %s", w.Code, w.Body.String())
	}
	r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+LockTelemetryPath, nil)
	r.RemoteAddr = "127.0.0.1:12"
	if !accessExempt(r) {
		t.Fatal("machine route requires browser credentials")
	}
	for _, path := range []string{LockTelemetryPath, LockTelemetryPath + "/child", strings.ToUpper(LockTelemetryPath) + "/child"} {
		if !isDaemonCurlForbiddenPath(path) {
			t.Fatalf("self curl permits %s", path)
		}
	}
	if _, err := d.DaemonCurl(context.Background(), DaemonCurlRequest{Method: "POST", Path: LockTelemetryPath}); err == nil {
		t.Fatal("self curl accepted machine route")
	}
	d.lockProfiles.Store(nil)
	if w := telemetryRequest(d, `{"profile":"builder"}`); w.Code != 404 {
		t.Fatalf("unconfigured profiles: %d", w.Code)
	}
}

func TestLockTelemetryIngestOnlyProfileWhileIdle(t *testing.T) {
	d, c := telemetryFixture(t)
	pill := metricsAnswer(t, d, "")
	pillKey := lockMetricsCacheKey{scope: lockMetricsScopePill}
	cachedPill := d.lockMetrics.cache[pillKey]
	modalKey := lockMetricsCacheKey{scope: lockMetricsScopeModal, window: time.Hour}
	d.lockMetrics.cache[modalKey] = lockMetricsCached{}
	body := telemetryBody()
	sendTelemetry(t, d, body)
	m := d.lockMetrics
	if !m.modalAt.IsZero() || len(m.active) != 0 || len(m.hosts) != 2 || m.hosts["other"] != nil || m.hosts["absent"] != nil {
		t.Fatal("ingestion activated modal or allocated unrelated entries")
	}
	if _, ok := m.hosts["local"].ring.Latest(); ok {
		t.Fatal("remote frame wrote into local ring")
	}
	if _, ok := m.cache[modalKey]; ok {
		t.Fatal("remote frame retained modal cache")
	}
	if !reflect.DeepEqual(m.cache[pillKey], cachedPill) || !reflect.DeepEqual(metricsAnswer(t, d, ""), pill) {
		t.Fatal("remote frame invalidated pill cache")
	}
	h := m.hosts["builder"]
	if h.status != lockHostOK || !h.sampledAt.Equal(c.now()) || !h.latest.At.Equal(c.now()) || string(h.lanes) != string(body.Frame.Lanes) {
		t.Fatalf("latest = %+v", h)
	}
	point, ok := h.ring.Latest()
	if !ok || point.TS != c.now().UnixMilli() || tenth(point.CPUPct) != 42.3 || tenth(point.MemPct) != 25 ||
		tenth(point.DiskReadBps) != 111.2 || tenth(point.DiskWriteBps) != 222.2 {
		t.Fatalf("receive-time point = %+v", point)
	}
	if len(h.slots) != 3 || h.slots["parallel#1"].AttemptID != "two" || h.slots["multi#1"].AttemptID != "three" {
		t.Fatal(h.slots)
	}
	want := lockMetricsSlot{AttemptID: "one", CPUPct: 120.3, MemBytes: 123, IOReadBps: 10.2, IOWriteBps: 20.2,
		Procs: 2, Breakaway: true, UnavailableReason: "job_breakaway"}
	if h.slots["default"] != want {
		t.Fatalf("single slot = %+v", h.slots["default"])
	}
	before := append([]wsostelemetry.SeriesPoint(nil), h.ring.Window(c.now(), time.Hour, wsostelemetry.SeriesMaxPoints)...)
	other := body
	other.Profile = "other"
	other.Frame.Host.CPUPct = 99
	sendTelemetry(t, d, other)
	if !reflect.DeepEqual(h.ring.Window(c.now(), time.Hour, wsostelemetry.SeriesMaxPoints), before) || h.latest.CPUPct != 42.34 {
		t.Fatal("another profile changed builder telemetry")
	}
}

func TestLockTelemetryModalFreshStaleAndGaps(t *testing.T) {
	d, c := telemetryFixture(t)
	empty := metricsAnswer(t, d, "?scope=modal&window=15m")
	for _, profile := range []string{"builder", "other", "absent"} {
		h := empty.Hosts[profile]
		if h == nil || h.Status != lockHostUnavailable || h.Series == nil || h.Slots == nil || len(h.Series) != 0 || len(h.Slots) != 0 {
			t.Fatalf("absent %s = %+v", profile, h)
		}
		if d.lockMetrics.hosts[profile] != nil {
			t.Fatal("modal allocated absent profile ring")
		}
	}
	body := telemetryBody()
	firstAt := c.now()
	sendTelemetry(t, d, body)
	body.Profile = "other"
	sendTelemetry(t, d, body)
	first := metricsAnswer(t, d, "?scope=modal&window=15m")
	if first.Hosts["builder"].Status != lockHostOK {
		t.Fatal("ingestion did not invalidate modal cache")
	}
	c.advance(20 * time.Second) // Distinct job spans leave three empty 5s buckets.
	body.Profile = "builder"
	body.Frame.SampledAt = c.now().Add(365 * 24 * time.Hour).UnixMilli()
	sendTelemetry(t, d, body)
	modal := metricsAnswer(t, d, "?scope=modal&window=15m")
	h := modal.Hosts["builder"]
	if h.Status != lockHostOK || h.SampledAt == nil || !h.SampledAt.Equal(c.now()) || h.CPUPct != 42.3 ||
		h.MemUsedBytes != 128 || h.MemTotalBytes != 512 || h.MemPct != 25 || h.DiskReadBps != 111.2 ||
		h.DiskWriteBps != 222.2 || h.DiskUnavailableReason != "warming_up" || len(h.Slots) != 3 {
		t.Fatalf("fresh host = %+v", h)
	}
	if len(h.Series) != 2 || h.Series[0].TS != firstAt.UnixMilli() || h.Series[1].TS != c.now().UnixMilli() {
		t.Fatalf("job spans = %+v", h.Series)
	}
	stale := modal.Hosts["other"]
	if !reflect.DeepEqual(*stale, lockMetricsHost{Status: lockHostUnavailable, Slots: map[string]lockMetricsSlot{}, Series: first.Hosts["other"].Series}) {
		t.Fatalf("stale live values retained: %+v", stale)
	}
	// Replacing a frame must not mutate previously returned slot maps.
	body.Frame.Slots = nil
	sendTelemetry(t, d, body)
	if got := metricsAnswer(t, d, "?scope=modal&window=15m").Hosts["builder"]; len(got.Slots) != 0 || len(h.Slots) != 3 {
		t.Fatal("slot snapshot replacement mutated prior answer")
	}
	c.advance(15 * time.Second)
	if got := metricsAnswer(t, d, "?scope=modal&window=15m").Hosts["builder"]; got.Status != lockHostOK {
		t.Fatal("frame expired before 15s boundary")
	}
	c.advance(time.Second)
	if got := metricsAnswer(t, d, "?scope=modal&window=15m").Hosts["builder"]; got.Status != lockHostUnavailable || got.SampledAt != nil || got.CPUPct != 0 || len(got.Series) != 2 || len(got.Slots) != 0 {
		t.Fatalf("expired = %+v", got)
	}
	if got := metricsAnswer(t, d, "?scope=pill"); got.Hosts != nil {
		t.Fatal("remote hosts leaked into pill")
	}
}

type telemetryCountingService struct {
	wakeLockService
	projections int
}

func (s *telemetryCountingService) LockProjection() *wslockview.Projector {
	s.projections++
	return s.p
}

func TestLockTelemetryLeavesProjectionAndHistoryUnchanged(t *testing.T) {
	d, p, history, _ := lockHistoryFixture(t)
	c := newMetricsFakeClock()
	d.lockMetrics = newLockMetricsManager(&metricsFakeSampler{}, c.clock())
	t.Cleanup(d.lockMetrics.close)
	d.SetLockProfiles([]string{"builder"})
	domain := uuid.NewString()
	p.Track(domain, execjob.LockMeta{ExecID: "remote-job", Lane: "parallel", Profile: "builder"})
	if w := releaseLockWake(t, d, fmt.Sprintf(`{"domain":%q,"lane":"parallel","profile":"builder","event":"running","remote":{"state":"running","capacity":2,"slot":1,"slots":[1]}}`, domain)); w.Code != 204 {
		t.Fatalf("seed wake: %d %s", w.Code, w.Body.String())
	}
	service := &telemetryCountingService{wakeLockService: wakeLockService{p}}
	d.SetLockService(service)
	before := lockRequest(d, http.MethodGet, "/api/locks", "", "127.0.0.1:12", "")
	state, watch := p.Watch()
	rawState, err := json.Marshal(state)
	if err != nil || before.Code != 200 {
		t.Fatal(err, before.Code, before.Body.String())
	}
	ops, revision := history.Ops(), p.Revision()
	service.projections = 0
	body := telemetryBody()
	body.Frame.Slots[1].Attempt = domain
	for i := 0; i < 3; i++ {
		sendTelemetry(t, d, body)
	}
	// Any Wake or refresh would first obtain the concrete projector through
	// this service. Zero lookups also rules out projector filesystem work.
	if service.projections != 0 || history.Ops() != ops || p.Revision() != revision {
		t.Fatal("ingestion touched projection or history", service.projections, history.Ops(), p.Revision())
	}
	select {
	case <-watch:
		t.Fatal("ingestion woke lock streams")
	default:
	}
	afterState, _ := p.Watch()
	rawAfter, _ := json.Marshal(afterState)
	after := lockRequest(d, http.MethodGet, "/api/locks", "", "127.0.0.1:12", "")
	if after.Code != 200 || !reflect.DeepEqual(rawState, rawAfter) || !reflect.DeepEqual(before.Body.Bytes(), after.Body.Bytes()) {
		t.Fatalf("locks changed: %s -> %s; projection %s -> %s", before.Body.String(), after.Body.String(), rawState, rawAfter)
	}
	if status, _ := p.Status("parallel", domain); status != "running" {
		t.Fatalf("wake state = %s", status)
	}
}

func TestSendLockTelemetry(t *testing.T) {
	body := telemetryBody()
	for _, status := range []int{http.StatusNoContent, http.StatusNotFound, http.StatusInternalServerError, http.StatusOK} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			var got LockTelemetryBody
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != LockTelemetryPath || r.Header.Get("Authorization") != "Bearer secret" ||
					r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Origin") != "" {
					t.Errorf("request = %+v", r)
				}
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
					t.Error(err)
				}
				w.WriteHeader(status)
			}))
			defer server.Close()
			u, err := url.Parse(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			port, err := strconv.Atoi(u.Port())
			if err != nil {
				t.Fatal(err)
			}
			err = SendLockTelemetry(context.Background(), server.Client(), Endpoint{Port: port, Token: "secret"}, body)
			switch status {
			case http.StatusNoContent:
				if err != nil {
					t.Fatal(err)
				}
			case http.StatusNotFound:
				if !errors.Is(err, ErrLockTelemetryUnsupported) {
					t.Fatalf("404 = %v", err)
				}
			default:
				if err == nil || errors.Is(err, ErrLockTelemetryUnsupported) {
					t.Fatalf("status %d = %v", status, err)
				}
			}
			if !reflect.DeepEqual(body, got) {
				t.Fatalf("body = %+v", got)
			}
		})
	}
	if err := SendLockTelemetry(context.Background(), http.DefaultClient, Endpoint{}, body); err == nil {
		t.Fatal("missing port accepted")
	}
}

func TestLockTelemetryUnavailableHostAndRecovery(t *testing.T) {
	d, c := telemetryFixture(t)
	body := telemetryBody()
	body.Frame.Host.Status = lockHostUnavailable
	sendTelemetry(t, d, body)
	h := metricsAnswer(t, d, "?scope=modal").Hosts["builder"]
	if h.Status != lockHostUnavailable || h.SampledAt == nil || h.CPUPct != 0 || h.MemPct != 0 || h.MemUsedBytes != 0 || h.MemTotalBytes != 0 || h.DiskReadBps != 0 || h.DiskWriteBps != 0 || len(h.Series) != 0 || len(h.Slots) != 3 {
		t.Fatalf("unavailable host = %+v", h)
	}
	if entry := d.lockMetrics.hosts["builder"]; entry.status != lockHostUnavailable || entry.latest.Status != lockHostUnavailable {
		t.Fatal("sampling status discarded", entry)
	}
	c.advance(5 * time.Second)
	body.Frame.Host.Status = lockHostOK
	sendTelemetry(t, d, body)
	h = metricsAnswer(t, d, "?scope=modal").Hosts["builder"]
	if h.Status != lockHostOK || h.CPUPct != 42.3 || h.MemUsedBytes != 128 || len(h.Series) != 1 || h.Series[0].TS != c.now().UnixMilli() || len(h.Slots) != 3 {
		t.Fatalf("recovery = %+v", h)
	}
}
