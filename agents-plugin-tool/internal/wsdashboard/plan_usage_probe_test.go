package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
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

func waitUsageProbes(t *testing.T, s *planUsageStore) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		s.probes.Wait()
		close(done)
	}()
	wstestutil.WaitSignal(t, "usage probes joined", done)
}

func coldUsageRequest(ctx context.Context, force bool) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/rail/usage", nil).WithContext(ctx)
	if force {
		req.URL.RawQuery = "refresh=1"
		req.Header.Set("X-WS-Usage-Refresh", "1")
	}
	return req
}

type coldUsageProbe struct {
	d       *Daemon
	calls   atomic.Int32
	release func()
}

// Hold the first transport until every viewer has received a response.
// Later probes succeed so the error cases can exercise retry cadence.
func blockedColdUsage(t *testing.T, viewer context.Context, force bool, status int) (*coldUsageProbe, *httptest.ResponseRecorder) {
	t.Helper()
	s := usageTestStore(t)
	setCodexUsageAuth(t, s, fixtureCodexLogin)
	entered, release := make(chan struct{}), make(chan struct{})
	probe := &coldUsageProbe{d: &Daemon{planUsage: s}, release: sync.OnceFunc(func() { close(release) })}
	s.client.Transport = usageRoundTrip(func(r *http.Request) (*http.Response, error) {
		if deadline, ok := r.Context().Deadline(); !ok || time.Until(deadline) > 10*time.Second {
			t.Error("Codex query missing its ten-second bound")
		}
		code := http.StatusOK
		if probe.calls.Add(1) == 1 {
			close(entered)
			select {
			case <-r.Context().Done():
				return nil, r.Context().Err()
			case <-release:
				if err := r.Context().Err(); err != nil {
					return nil, err
				}
			}
			code = status
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(weeklyUsageBody))}, nil
	})
	t.Cleanup(func() { probe.release(); s.close(context.Background()) })
	w := probe.get(t, viewer, force)
	wstestutil.WaitSignal(t, "Codex transport entered", entered)
	return probe, w
}

func (p *coldUsageProbe) get(t *testing.T, viewer context.Context, force bool) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		p.d.handlePlanUsage(w, coldUsageRequest(viewer, force))
	}()
	t.Cleanup(func() {
		p.release()
		wstestutil.WaitSignal(t, "usage handler joined", returned)
	})
	wstestutil.WaitSignal(t, "usage handler returned", returned)
	return w
}

func (p *coldUsageProbe) complete(t *testing.T) {
	t.Helper()
	p.release()
	waitUsageProbes(t, p.d.planUsage)
	if p.calls.Load() != 1 {
		t.Fatalf("Codex calls = %d, want one", p.calls.Load())
	}
}

func TestPlanUsageCancelledViewerStoresSuccess(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	probe, w := blockedColdUsage(t, ctx, false, http.StatusOK)
	cancel()
	completedAfter := time.Now()
	probe.complete(t)
	s := probe.d.planUsage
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

func coldUsageEntry(t *testing.T, w *httptest.ResponseRecorder) planUsageEntry {
	t.Helper()
	var body struct{ Entries []planUsageEntry }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &body) != nil || len(body.Entries) != 1 || body.Entries[0].Harness != "codex" {
		t.Fatalf("cold usage: %d %s", w.Code, w.Body)
	}
	return body.Entries[0]
}

func TestPlanUsageColdProbeReturnsPendingUntilNextPoll(t *testing.T) {
	for _, tc := range []struct {
		name   string
		force  bool
		status int
	}{
		{"ordinary", false, http.StatusOK},
		{"forced", true, http.StatusOK},
		{"ordinary-error", false, http.StatusBadGateway},
		{"forced-error", true, http.StatusBadGateway},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			probe, first := blockedColdUsage(t, ctx, tc.force, tc.status)
			s := probe.d.planUsage
			for _, w := range []*httptest.ResponseRecorder{first, probe.get(t, ctx, false), probe.get(t, ctx, true)} {
				e := coldUsageEntry(t, w)
				if !e.Pending || e.Status != "" || len(e.Windows) != 0 || currentUsage(e, time.Now().UnixMilli()).Status != "" {
					t.Fatalf("expected pending Codex before completion: %+v", e)
				}
			}

			// Another provider may save while the Codex request is outstanding.
			s.mu.Lock()
			s.saveLocked()
			s.mu.Unlock()
			raw, err := os.ReadFile(filepath.Join(s.dir, planUsageCache))
			if err != nil || !json.Valid(raw) || strings.Contains(string(raw), `"pending"`) {
				t.Fatalf("mid-probe cache: %s, %v", raw, err)
			}

			completedAfter := time.Now()
			probe.complete(t)
			if s.lastQuery.Before(completedAfter) {
				t.Fatal("retry cadence did not start at completion")
			}
			poll := func(force bool, wantCalls int32) planUsageEntry {
				t.Helper()
				e := coldUsageEntry(t, probe.get(t, ctx, force))
				waitUsageProbes(t, s)
				if e.Pending || probe.calls.Load() != wantCalls {
					t.Fatalf("force=%t: %+v calls=%d want=%d", force, e, probe.calls.Load(), wantCalls)
				}
				return e
			}
			want := int32(1)
			if tc.status != http.StatusOK {
				for _, force := range []bool{false, true} {
					if e := poll(force, 1); e.Status != "usage unavailable" || len(e.Windows) != 0 {
						t.Fatalf("failed probe: %+v", e)
					}
				}
				// After the forced debounce, only a trusted refresh can retry early.
				s.lastQuery = time.Now().Add(-time.Minute)
				poll(false, 1)
				probe.get(t, ctx, true)
				waitUsageProbes(t, s)
				want++
			}
			if e := poll(false, want); e.Status != "" || len(e.Windows) != 1 || e.Windows[0].Percent != 41 {
				t.Fatalf("expected completed Codex on next poll: %+v", e)
			}
		})
	}
}

func TestPlanUsageShutdownCancelsAndJoinsColdProbe(t *testing.T) {
	s := usageTestStore(t)
	setCodexUsageAuth(t, s, fixtureCodexLogin)
	entered, cancelled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	var calls atomic.Int32
	s.client.Transport = usageRoundTrip(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) != 1 {
			return nil, errPlanUsage
		}
		close(entered)
		<-r.Context().Done()
		if r.Context().Err() != context.Canceled {
			t.Errorf("transport ended with %v", r.Context().Err())
		}
		close(cancelled)
		<-release
		return nil, r.Context().Err()
	})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	defer func() {
		unblock()
		s.beginClose()
		waitUsageProbes(t, s)
	}()
	s.refresh(ctx, false)
	wstestutil.WaitSignal(t, "cold transport entered", entered)
	closed := make(chan struct{})
	go func() {
		s.close(ctx)
		s.mu.Lock()
		if s.probing {
			t.Error("close returned before the worker cleared probing")
		}
		s.mu.Unlock()
		close(closed)
	}()
	defer func() { unblock(); wstestutil.WaitSignal(t, "store close returned", closed) }()
	wstestutil.WaitSignal(t, "shutdown cancelled transport", cancelled)
	select {
	case <-closed:
		t.Fatal("shutdown returned while the transport was still blocked")
	default:
	}
	unblock()
	wstestutil.WaitSignal(t, "store joined transport", closed)
	s.refresh(ctx, true)
	waitUsageProbes(t, s)
	if ctx.Err() != nil || calls.Load() != 1 || s.probing || !s.lastQuery.IsZero() || s.gpt.Status != "" || len(s.gpt.Windows) != 0 {
		t.Fatalf("shutdown retried or published: calls=%d probing=%t gpt=%+v", calls.Load(), s.probing, s.gpt)
	}
}

func TestPlanUsageViewerRouteAndMethods(t *testing.T) {
	s := usageTestStore(t)
	defer s.close(context.Background())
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

func TestPlanUsageColdKeychainSingleOwner(t *testing.T) {
	for _, tc := range []struct {
		name        string
		werk, force bool
	}{
		{"ordinary", false, false},
		{"ordinary_werk", true, false},
		{"forced", false, true},
		{"forced_werk", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The fake override and both homes are private; no host credentials
			// or OS Keychain commands participate in this test.
			fk := newFileBackedFakeKeychain(t)
			s := usageTestStore(t)
			const account = "cold-keychain-workspace"
			writeCodexAuth(t, filepath.Join(s.home, ".codex"), account)
			service := wscred.ClaudeKeychainServiceName(filepath.Join(s.home, ".claude"))
			if err := fk.Write(service, []byte(`{"claudeAiOauth":{"accessToken":"fixture","subscriptionType":"max"}}`)); err != nil {
				t.Fatal(err)
			}
			entered, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			var reads, network atomic.Int32
			var first sync.Once
			fk.afterRead = func(string) {
				reads.Add(1)
				first.Do(func() { close(entered) })
				<-release
			}
			s.client.Transport = usageRoundTrip(func(*http.Request) (*http.Response, error) {
				network.Add(1)
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(weeklyUsageBody))}, nil
			})
			werk := &fakeOpenAIUsageStore{identity: wscred.OpenAIUsageIdentity{
				Configured: true, ClientID: "cold-werk", MatchToken: wscred.AccountMatchToken(account),
				HasAccountClaim: true, PlanEnabled: true, BackgroundConsent: true,
			}}
			if tc.werk {
				s.credentials = werk
			}
			d := &Daemon{planUsage: s}
			var handlers []chan struct{}
			t.Cleanup(func() {
				// Release before joining even when a response assertion times out.
				unblock()
				for _, done := range handlers {
					wstestutil.WaitSignal(t, "cold Keychain handler joined", done)
				}
				waitUsageProbes(t, s)
				s.close(context.Background())
			})
			get := func(force, history bool) *httptest.ResponseRecorder {
				req := coldUsageRequest(context.Background(), force)
				if history {
					q := req.URL.Query()
					q.Set("history", "1")
					req.URL.RawQuery = q.Encode()
				}
				w := httptest.NewRecorder()
				done := make(chan struct{})
				handlers = append(handlers, done)
				go func() {
					defer close(done)
					d.handlePlanUsage(w, req)
				}()
				wstestutil.WaitSignal(t, "cold Keychain HTTP response before release", done)
				if w.Code != http.StatusOK {
					t.Fatalf("HTTP status = %d, body %s", w.Code, w.Body)
				}
				return w
			}
			decode := func(w *httptest.ResponseRecorder) []planUsageEntry {
				var payload struct {
					Entries []planUsageEntry `json:"entries"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
					t.Fatal(err)
				}
				return payload.Entries
			}
			initial := decode(get(tc.force, false))
			wstestutil.WaitSignal(t, "cold Keychain read entered", entered)
			pending := false
			for _, entry := range initial {
				pending = pending || entry.Pending
			}
			if !pending {
				t.Fatalf("cold response has no pending entry: %+v", initial)
			}
			// A history poll must project the same pending state without
			// becoming a second detection owner.
			get(false, true)
			if got := reads.Load(); got != 1 {
				t.Fatalf("Keychain reads while blocked = %d, want 1", got)
			}
			unblock()
			waitUsageProbes(t, s)
			completed := decode(get(false, true))
			wantHarness := "codex"
			if tc.werk {
				wantHarness = codexOpenAIUnifiedHarness
			}
			found := false
			for _, entry := range completed {
				if entry.Harness == wantHarness {
					found = !entry.Pending && len(entry.Windows) == 1 && entry.Windows[0].Percent == 41
				}
				if tc.werk && (entry.Harness == "codex" || entry.Harness == werkOpenAIHarness) {
					t.Fatalf("published exact workspace match stayed separate: %+v", completed)
				}
			}
			if !found || network.Load() != 1 || reads.Load() != 1 || werk.calls.Load() != 0 {
				t.Fatalf("completion entries=%+v, Codex probes=%d, Keychain reads=%d, Werk probes=%d",
					completed, network.Load(), reads.Load(), werk.calls.Load())
			}
		})
	}
}

func TestPlanUsageWarmForcedProjectionReusesCredentialBodies(t *testing.T) {
	s := usageTestStore(t)
	claude := filepath.Join(s.home, ".claude", ".credentials.json")
	codex := filepath.Join(s.home, ".codex", "auth.json")
	usageWrite(t, claude, `{"claudeAiOauth":{"subscriptionType":"max"}}`)
	usageWrite(t, codex, `{"auth_mode":"chatgpt","tokens":{}}`)
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	var reads atomic.Int32
	s.readFile = func(path string) ([]byte, error) {
		if path == claude || path == codex {
			if reads.Add(1) == 3 {
				close(entered)
				<-release
			}
		}
		return os.ReadFile(path)
	}
	warm := s.projectedDetection()
	if !warm.ok || warm.plan != "max" || !warm.codex || reads.Load() != 2 {
		t.Fatalf("warm detection=%+v reads=%d", warm, reads.Load())
	}
	s.gpt = planUsageEntry{Harness: "codex", Windows: []planUsageWindow{{Kind: "seven_day", Percent: 37}}}
	var done chan struct{}
	t.Cleanup(func() {
		unblock()
		if done != nil {
			wstestutil.WaitSignal(t, "warm forced HTTP joined", done)
		}
		waitUsageProbes(t, s)
		s.close(context.Background())
	})
	s.refresh(context.Background(), true)
	wstestutil.WaitSignal(t, "warm forced worker read entered", entered)
	w := httptest.NewRecorder()
	done = make(chan struct{})
	go func() {
		defer close(done)
		(&Daemon{planUsage: s}).handlePlanUsage(w, coldUsageRequest(context.Background(), true))
	}()
	wstestutil.WaitSignal(t, "warm forced projection returned before release", done)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"percent":37`) {
		t.Fatalf("cached response: %d %s", w.Code, w.Body)
	}
	if got := reads.Load(); got != 3 {
		t.Fatalf("credential reads=%d, want 3 (two warm plus blocked worker; zero projection reads)", got)
	}
	s.mu.Lock()
	memo, generation := s.detected, s.detectGeneration
	s.mu.Unlock()
	if memo != warm || memo.generation == generation {
		t.Fatal("projection published old credentials as current")
	}
	unblock()
	waitUsageProbes(t, s)
}
