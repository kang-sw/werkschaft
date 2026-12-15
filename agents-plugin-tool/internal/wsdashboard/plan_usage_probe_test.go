package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPlanUsageWindowClassification(t *testing.T) {
	for _, body := range []string{
		`{"primary":{"usedPercent":31,"windowDurationMins":10080,"resetsAt":2100000000},"secondary":{"usedPercent":82,"windowDurationMins":300,"resetsAt":2099000000}}`,
		`{"secondary":{"usedPercent":31,"windowDurationMins":10080,"resetsAt":"2036-07-18T13:20:00Z"},"primary":{"usedPercent":82,"windowDurationMins":300,"resetsAt":2099000000}}`,
	} {
		var limits codexUsageLimits
		if err := json.Unmarshal([]byte(body), &limits); err != nil {
			t.Fatal(err)
		}
		e, err := codexUsageEntry(limits, "fake")
		if err != nil || len(e.Windows) != 2 ||
			e.Windows[0].Kind != "five_hour" || e.Windows[0].Percent != 82 || e.Windows[0].ResetsAt != 2099000000000 ||
			e.Windows[1].Kind != "seven_day" || e.Windows[1].Percent != 31 || e.Windows[1].ResetsAt != 2100000000000 {
			t.Fatalf("window classification failed: %+v %v", e, err)
		}
	}
	var only5h codexUsageLimits
	_ = json.Unmarshal([]byte(`{"primary":{"usedPercent":4,"windowDurationMins":300}}`), &only5h)
	if e, err := codexUsageEntry(only5h, "fake"); err != nil || len(e.Windows) != 1 || e.Windows[0].Kind != "five_hour" || e.Windows[0].Percent != 4 {
		t.Fatalf("five-hour-only window rejected: %+v %v", e, err)
	}
	for _, body := range []string{`{}`, `{"primary":{"usedPercent":4,"windowDurationMins":180}}`, `{"primary":{"windowDurationMins":10080}}`, `{"primary":{"usedPercent":101,"windowDurationMins":10080}}`} {
		var limits codexUsageLimits
		_ = json.Unmarshal([]byte(body), &limits)
		if _, err := codexUsageEntry(limits, "fake"); err == nil {
			t.Error("invalid window accepted")
		}
	}
}

func TestPlanUsageCodexMalformedAndTimeout(t *testing.T) {
	s := usageTestStore(t)
	setCodexUsageAuth(t, s, `{"auth_mode":"chatgpt","tokens":{"access_token":"fake-access"}}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer server.Close()
	s.usageURL = server.URL
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := s.queryCodex(ctx); err != errPlanUsage || time.Since(start) > 3*time.Second {
		t.Fatal("codex HTTP query was not bounded")
	}
}

// Hold the transport until the handler has returned, then join publication
// before inspecting the store. Release the transport on every failure path.
func blockedColdUsage(t *testing.T, viewer context.Context) (*Daemon, *httptest.ResponseRecorder, func()) {
	t.Helper()
	s := usageTestStore(t)
	setCodexUsageAuth(t, s, fixtureCodexLogin)
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	var calls atomic.Int32
	s.client.Transport = usageRoundTrip(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(entered)
		}
		if deadline, ok := r.Context().Deadline(); !ok || time.Until(deadline) > 10*time.Second {
			t.Error("Codex query missing its ten-second bound")
		}
		select {
		case <-r.Context().Done():
			return nil, r.Context().Err()
		case <-release:
			if err := r.Context().Err(); err != nil {
				return nil, err
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(weeklyUsageBody))}, nil
		}
	})
	d := &Daemon{planUsage: s}
	w := httptest.NewRecorder()
	returned, completed := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() {
		unblock()
		wstestutil.WaitSignal(t, "handler and Codex probe joined", completed)
		s.close(context.Background())
	})
	go func() {
		d.handlePlanUsage(w, httptest.NewRequest(http.MethodGet, "/rail/usage", nil).WithContext(viewer))
		close(returned)
		s.probes.Wait()
		close(completed)
	}()
	wstestutil.WaitSignal(t, "Codex transport entered", entered)
	wstestutil.WaitSignal(t, "cold handler returned while transport blocked", returned)
	return d, w, func() {
		unblock()
		wstestutil.WaitSignal(t, "Codex result published", completed)
		if calls.Load() != 1 {
			t.Fatalf("Codex calls = %d, want one", calls.Load())
		}
	}
}

func TestPlanUsageCancelledViewerStoresSuccess(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d, w, complete := blockedColdUsage(t, ctx)
	cancel()
	completedAfter := time.Now()
	complete()
	s := d.planUsage
	if w.Code != http.StatusOK || s.gpt.Status != "" || len(s.gpt.Windows) != 1 || s.gpt.Windows[0].Percent != 41 {
		t.Fatal("cancelled viewer poisoned usage")
	}
	if s.lastQuery.Before(completedAfter) {
		t.Fatal("query cadence starts before completion")
	}
	restored := newTestPlanUsageStore(s.dir, s.home, s.getenv)
	if restored.gpt.Status != "" || len(restored.gpt.Windows) != 1 || restored.gpt.Windows[0].Percent != 41 {
		t.Fatal("successful result not persisted")
	}
}

func TestPlanUsageCodexCompletionCadence(t *testing.T) {
	s := usageTestStore(t)
	setCodexUsageAuth(t, s, `{"auth_mode":"chatgpt","tokens":{"access_token":"fake-access"}}`)
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	s.client.Transport = usageRoundTrip(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(weeklyUsageBody))}, nil
	})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); s.query(context.Background(), false) }()
	<-started
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); s.query(context.Background(), true) }()
	}
	completedAfter := time.Now()
	close(release)
	wg.Wait()
	if calls.Load() != 1 || s.lastQuery.Before(completedAfter) {
		t.Fatal("concurrent viewers were not completion-coalesced")
	}
	for _, tc := range []struct {
		age   time.Duration
		force bool
		want  int32
	}{
		{4 * time.Second, true, 1}, {6 * time.Second, false, 1}, {6 * time.Second, true, 2},
		{4 * time.Minute, false, 2}, {6 * time.Minute, false, 3},
	} {
		s.lastQuery = time.Now().Add(-tc.age)
		s.query(context.Background(), tc.force)
		if calls.Load() != tc.want {
			t.Fatal("ordinary/forced cadence changed")
		}
	}
}

func TestPlanUsageRefreshSameOrigin(t *testing.T) {
	for _, tc := range []struct {
		name, site, origin, refreshHeader string
		wantCalls                         int32
	}{
		{"foreign", "cross-site", "http://foreign.example", "", 0},
		{"same-site", "same-site", "http://other.example", "", 0},
		{"missing", "", "", "", 0}, {"opaque", "", "null", "", 0},
		{"fetch-same-origin", "same-origin", "", "", 1},
		{"matching-origin", "", "http://dashboard.example", "", 1},
		{"refresh-header", "", "", "1", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := usageTestStore(t)
			setCodexUsageAuth(t, s, fixtureCodexLogin)
			var calls atomic.Int32
			release := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				_, _ = fmt.Fprint(w, `{"rate_limit":{"primary_window":{"used_percent":23,"limit_window_seconds":604800,"reset_at":2100000000}}}`)
				<-release
			}))
			defer server.Close()
			s.usageURL = server.URL
			s.gpt = planUsageEntry{Harness: "codex", Source: "via Pi", Windows: []planUsageWindow{{Kind: "seven_day", Percent: 37}}}
			s.lastQuery = time.Now().Add(-time.Minute)
			previous := s.lastQuery
			d := &Daemon{planUsage: s}
			r := httptest.NewRequest("GET", "http://dashboard.example/rail/usage?refresh=1", nil)
			r.Header.Set("Sec-Fetch-Site", tc.site)
			r.Header.Set("Origin", tc.origin)
			r.Header.Set("X-WS-Usage-Refresh", tc.refreshHeader)
			w := httptest.NewRecorder()
			d.handlePlanUsage(w, r)
			close(release)
			s.probes.Wait()
			if w.Code != http.StatusOK || calls.Load() != tc.wantCalls {
				t.Fatalf("refresh calls = %d, want %d; status %d", calls.Load(), tc.wantCalls, w.Code)
			}
			// Either way the request itself answers from the cached value.
			if !strings.Contains(w.Body.String(), `"percent":37`) {
				t.Fatal("refresh did not serve the cached result")
			}
			if tc.wantCalls == 0 {
				if !s.lastQuery.Equal(previous) {
					t.Fatal("untrusted refresh probed")
				}
				return
			}
			w = httptest.NewRecorder()
			d.handlePlanUsage(w, httptest.NewRequest("GET", "http://dashboard.example/rail/usage", nil))
			if calls.Load() != 1 || !strings.Contains(w.Body.String(), `"percent":23`) {
				t.Fatal("same-origin refresh did not deliver the new result to the next request")
			}
		})
	}
}

func TestPlanUsageStaleCacheAnswersWhileOneProbeRuns(t *testing.T) {
	s := usageTestStore(t)
	setCodexUsageAuth(t, s, `{"auth_mode":"chatgpt","tokens":{"access_token":"fake-access"}}`)
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	s.client.Transport = usageRoundTrip(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-release
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(weeklyUsageBody))}, nil
	})
	s.gpt = planUsageEntry{Harness: "codex", Source: codexUsageSource, AsOf: 123, Windows: []planUsageWindow{{Kind: "seven_day", Percent: 37, ResetsAt: 2100000000000, AsOf: 123}}}
	s.lastQuery = time.Now().Add(-6 * time.Minute)
	d := &Daemon{planUsage: s}
	get := func(url string) string {
		t.Helper()
		done := make(chan string, 1)
		go func() {
			r := httptest.NewRequest("GET", "http://dashboard.example"+url, nil)
			r.Header.Set("X-WS-Usage-Refresh", "1")
			w := httptest.NewRecorder()
			d.handlePlanUsage(w, r)
			done <- w.Body.String()
		}()
		select {
		case body := <-done:
			return body
		case <-time.After(5 * time.Second):
			t.Fatal("viewer waited on the upstream probe")
			return ""
		}
	}
	if body := get("/rail/usage"); !strings.Contains(body, `"percent":37`) {
		t.Fatalf("stale request did not answer from cache: %s", body)
	}
	<-started
	// While the probe is in flight, ordinary and forced viewers neither wait
	// nor start a second probe.
	for _, url := range []string{"/rail/usage", "/rail/usage?refresh=1", "/rail/usage?history=1&refresh=1"} {
		if body := get(url); !strings.Contains(body, `"percent":37`) {
			t.Fatalf("in-flight probe blocked or changed the cached answer: %s", body)
		}
	}
	close(release)
	s.probes.Wait()
	if calls.Load() != 1 {
		t.Fatalf("probes = %d, want one", calls.Load())
	}
	if body := get("/rail/usage"); !strings.Contains(body, `"percent":41`) || calls.Load() != 1 {
		t.Fatalf("background result not served next: %s", body)
	}
}

func TestPlanUsageColdProbeReturnsPendingUntilNextPoll(t *testing.T) {
	d, first, complete := blockedColdUsage(t, context.Background())
	var body struct{ Entries []planUsageEntry }
	if first.Code != http.StatusOK || json.Unmarshal(first.Body.Bytes(), &body) != nil || len(body.Entries) != 1 {
		t.Fatalf("cold usage: %d %s", first.Code, first.Body)
	}
	if e := body.Entries[0]; e.Harness != "codex" || !e.Pending || e.Status != "" || len(e.Windows) != 0 {
		t.Fatalf("expected pending Codex before completion: %+v", e)
	}
	complete()
	next := httptest.NewRecorder()
	d.handlePlanUsage(next, httptest.NewRequest(http.MethodGet, "/rail/usage", nil))
	var poll struct{ Entries []planUsageEntry }
	if next.Code != http.StatusOK || json.Unmarshal(next.Body.Bytes(), &poll) != nil || len(poll.Entries) != 1 {
		t.Fatalf("next poll: %d %s", next.Code, next.Body)
	}
	if e := poll.Entries[0]; e.Harness != "codex" || e.Pending || e.Status != "" || len(e.Windows) != 1 || e.Windows[0].Percent != 41 {
		t.Fatalf("expected completed Codex on next poll: %+v", e)
	}
}

func TestPlanUsageViewerRouteAndMethods(t *testing.T) {
	s := usageTestStore(t)
	d := &Daemon{planUsage: s}
	w := httptest.NewRecorder()
	d.handlePlanUsage(w, httptest.NewRequest("GET", "/rail/usage", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"entries":[]`) || !strings.Contains(w.Body.String(), `"warnPercent":80`) {
		t.Fatalf("route shape: %s", w.Body.String())
	}
	w = httptest.NewRecorder()
	d.handlePlanUsage(w, httptest.NewRequest("POST", "/rail/usage", nil))
	if w.Code != 405 {
		t.Fatal("mutating method accepted")
	}
}

const fixtureCodexLogin = `{"auth_mode":"chatgpt","tokens":{"access_token":"fake-access"}}`

func TestPlanUsageIgnoresPiLogin(t *testing.T) {
	s := usageTestStore(t)
	usageWrite(t, filepath.Join(s.home, ".pi", "agent", "auth.json"), `{"openai-codex":{"access":"unused"}}`)
	s.client.Transport = usageRoundTrip(func(*http.Request) (*http.Response, error) {
		t.Error("Pi credentials triggered a usage request")
		return nil, errPlanUsage
	})
	s.refresh(context.Background(), true)
	s.probes.Wait()
	if got := s.gpt; len(got.Windows) != 0 || got.Source != "" {
		t.Fatalf("Pi login initialized usage: %+v", got)
	}
}
