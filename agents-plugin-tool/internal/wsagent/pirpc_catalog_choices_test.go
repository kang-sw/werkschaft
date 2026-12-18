package wsagent

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

const piCatalogStrictToolsJSON = `{"data":[
 {"id":"vendor/tools-reasoning","context_length":1000,"supported_parameters":["tools","reasoning"]},
 {"id":"vendor/tools-include","context_length":1100,"supported_parameters":["tools","include_reasoning"]},
 {"id":"vendor/tools-only","context_length":1200,"supported_parameters":["tools"]},
 {"id":"vendor/absent","context_length":1300},
 {"id":"vendor/empty","context_length":1400,"supported_parameters":[]},
 {"id":"vendor/reasoning-only","context_length":1500,"supported_parameters":["reasoning"]},
 {"id":"bad/too/many","context_length":1600,"supported_parameters":["tools"]},
 {"id":"vendor/tools-reasoning","context_length":9999,"supported_parameters":["tools"]}
]}`

func isolatePiRPCChoicesForTest(t *testing.T) {
	t.Helper()
	pirpcChoices.Lock()
	saved := pirpcChoices.byHome
	pirpcChoices.byHome = nil
	pirpcChoices.Unlock()
	t.Cleanup(func() {
		pirpcChoices.Lock()
		pirpcChoices.byHome = saved
		pirpcChoices.Unlock()
	})
}

func catalogHTTPResponse(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func findChoice(models []ModelChoice, id string) (ModelChoice, bool) {
	for _, model := range models {
		if model.ID == id {
			return model, true
		}
	}
	return ModelChoice{}, false
}

func choiceIDs(models []ModelChoice) []string {
	out := make([]string, 0, len(models))
	for _, model := range models {
		out = append(out, model.ID)
	}
	return out
}

// TestPiRPCCatalogParseStrictToolsAndThinking checks that the shared parser
// keeps Werk's permissive list while Pi admits only explicit tool support, and
// derives Thinking from reasoning/include_reasoning without inventing it for
// absent or empty capability metadata.
func TestPiRPCCatalogParseStrictToolsAndThinking(t *testing.T) {
	raw := []byte(piCatalogStrictToolsJSON)
	snap, err := parseOpenRouterCatalog(raw)
	if err != nil {
		t.Fatalf("parseOpenRouterCatalog: %v", err)
	}
	wantWerk := []string{
		"bad/too/many",
		"vendor/absent",
		"vendor/empty",
		"vendor/tools-include",
		"vendor/tools-only",
		"vendor/tools-reasoning",
	}
	if got := choiceIDs(snap.choices); !slices.Equal(got, wantWerk) {
		t.Fatalf("Werk permissive choices = %v, want %v", got, wantWerk)
	}
	wantPi := []string{
		"vendor/tools-include",
		"vendor/tools-only",
		"vendor/tools-reasoning",
	}
	if got := choiceIDs(snap.piChoices); !slices.Equal(got, wantPi) {
		t.Fatalf("Pi strict choices = %v, want %v", got, wantPi)
	}
	werk, err := parseWerkModels(raw)
	if err != nil || !slices.Equal(choiceIDs(werk), wantWerk) {
		t.Fatalf("parseWerkModels = %v, %v", choiceIDs(werk), err)
	}
	boolPtr := func(v bool) *bool { return &v }
	for _, tc := range []struct {
		id       string
		inPi     bool
		thinking *bool
	}{
		{"vendor/tools-reasoning", true, boolPtr(true)},
		{"vendor/tools-include", true, boolPtr(true)},
		{"vendor/tools-only", true, boolPtr(false)},
		{"vendor/absent", false, nil},
		{"vendor/empty", false, nil},
	} {
		model, ok := findChoice(snap.choices, tc.id)
		if !ok {
			t.Fatalf("Werk choices missing %s", tc.id)
		}
		if (tc.thinking == nil) != (model.Thinking == nil) || tc.thinking != nil && *tc.thinking != *model.Thinking {
			t.Errorf("%s Thinking = %v, want %v", tc.id, model.Thinking, tc.thinking)
		}
		piModel, piOK := findChoice(snap.piChoices, tc.id)
		if piOK != tc.inPi {
			t.Errorf("%s in Pi choices = %v, want %v", tc.id, piOK, tc.inPi)
		}
		if piOK && tc.thinking != nil && (piModel.Thinking == nil || *piModel.Thinking != *tc.thinking) {
			t.Errorf("%s Pi Thinking = %v, want %v", tc.id, piModel.Thinking, *tc.thinking)
		}
	}
	if model, _ := findChoice(snap.choices, "vendor/tools-reasoning"); model.contextWindow != 1000 {
		t.Fatalf("duplicate catalog entry did not keep the first: %+v", model)
	}
	if _, ok := findChoice(snap.choices, "vendor/reasoning-only"); ok {
		t.Fatal("explicit non-tool model entered Werk choices")
	}
}

// TestPiRPCCatalogMergeBundledPrecedenceAndClone checks canonical dedup with
// bundled entries winning and returned choices isolated from cached inputs.
func TestPiRPCCatalogMergeBundledPrecedenceAndClone(t *testing.T) {
	thinkingTrue, thinkingFalse := true, false
	bundled := []ModelChoice{
		{ID: "openrouter/vendor/shared", DisplayName: "Bundled Shared", contextWindow: 111, Thinking: &thinkingTrue, Efforts: []string{"low"}},
		{ID: "openrouter/vendor/shared", DisplayName: "Duplicate Bundled"},
		{ID: "plain/model", DisplayName: "Plain"},
	}
	snap := openRouterSnapshot{piChoices: []ModelChoice{
		{ID: "vendor/shared", DisplayName: "Catalog Shared", contextWindow: 999, Thinking: &thinkingFalse},
		{ID: "vendor/new", DisplayName: "Catalog New", contextWindow: 222, Thinking: &thinkingFalse},
		{ID: "vendor/new", DisplayName: "Catalog Duplicate", contextWindow: 333},
	}}
	merged := mergePiRPCOpenRouterChoices(bundled, snap)
	want := []string{"openrouter/vendor/shared", "plain/model", "openrouter/vendor/new"}
	if got := choiceIDs(merged); !slices.Equal(got, want) {
		t.Fatalf("merged ids = %v, want %v", got, want)
	}
	shared := merged[0]
	if shared.DisplayName != "Bundled Shared" || shared.contextWindow != 111 || shared.Thinking == nil || !*shared.Thinking || !slices.Equal(shared.Efforts, []string{"low"}) {
		t.Fatalf("bundled precedence lost metadata: %+v", shared)
	}
	fresh := merged[2]
	if fresh.DisplayName != "Catalog New" || fresh.contextWindow != 222 || fresh.Thinking == nil || *fresh.Thinking {
		t.Fatalf("new catalog entry = %+v", fresh)
	}
	// Returned entries own their optional fields.
	*merged[0].Thinking = false
	merged[0].Efforts[0] = "mutated"
	*merged[2].Thinking = true
	merged[0].ID = "mutated"
	if !thinkingTrue || bundled[0].Efforts[0] != "low" || bundled[0].ID != "openrouter/vendor/shared" || thinkingFalse || snap.piChoices[1].ID != "vendor/new" {
		t.Fatal("merged choices shared mutable state with inputs")
	}
}

func newPiStandinCatalogBackend(t *testing.T) (PiRPCBackend, *piCatalogFixture, string, string) {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}
	isolatePiRPCChoicesForTest(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(t.TempDir(), "probe.jsonl")
	t.Setenv(pirpcStandinLogEnv, logPath)
	f := newPiCatalogFixture(t)
	home := f.backend.resolvedPiHome()
	b := f.backend
	b.Command = exe
	b.ResolveHome = func() string { return home }
	return b, f, home, logPath
}

// TestPiRPCChoicesCatalogMergeCacheAndWarmCall checks cold discovery merges
// OpenRouter entries beside bundled ones, retains original efforts, records
// only the bundled inventory in the per-home cache, and serves warm calls
// without spawning another probe.
func TestPiRPCChoicesCatalogMergeCacheAndWarmCall(t *testing.T) {
	b, f, home, logPath := newPiStandinCatalogBackend(t)
	wantBundled := []string{"openrouter/anthropic/claude-3.7-sonnet", "openai/gpt-5"}
	wantMerged := []string{
		"openrouter/anthropic/claude-3.7-sonnet",
		"openai/gpt-5",
		"openrouter/deepseek/deepseek-v4.1-flash-1214",
		"openrouter/test/bundled",
		"openrouter/test/second",
	}
	wantEfforts := []string{"off", "low", "medium", "high", "xhigh"}

	models, efforts, err := b.Choices(context.Background())
	if err != nil {
		t.Fatalf("cold Choices: %v", err)
	}
	if got := choiceIDs(models); !slices.Equal(got, wantMerged) {
		t.Fatalf("cold merged ids = %v, want %v", got, wantMerged)
	}
	if !slices.Equal(efforts, wantEfforts) {
		t.Fatalf("cold efforts = %v, want %v", efforts, wantEfforts)
	}
	if f.calls.Load() != 1 {
		t.Fatalf("cold catalog calls = %d, want 1", f.calls.Load())
	}
	bundled, cachedEfforts, ok := cachedPiRPCChoices(home)
	if !ok || !slices.Equal(choiceIDs(bundled), wantBundled) || !slices.Equal(cachedEfforts, wantEfforts) {
		t.Fatalf("bundled-only cache = %v %v ok=%v", choiceIDs(bundled), cachedEfforts, ok)
	}
	if _, ok := bundledPiRPCModel(home, "openrouter/test/second"); ok {
		t.Fatal("merged OpenRouter model acquired bundled trust")
	}
	if _, ok := bundledPiRPCModel(home, "openrouter/anthropic/claude-3.7-sonnet"); !ok {
		t.Fatal("bundled model lost from bundled trust")
	}

	// Returned slices and pointers are independent from the caches.
	models[0].ID = "mutated"
	*models[0].Thinking = false
	efforts[0] = "mutated"
	if err := os.Remove(logPath); err != nil {
		t.Fatal(err)
	}
	warm, warmEfforts, err := b.Choices(context.Background())
	if err != nil {
		t.Fatalf("warm Choices: %v", err)
	}
	if got := choiceIDs(warm); !slices.Equal(got, wantMerged) {
		t.Fatalf("warm merged ids = %v, want %v", got, wantMerged)
	}
	if warm[0].Thinking == nil || !*warm[0].Thinking || !slices.Equal(warmEfforts, wantEfforts) {
		t.Fatalf("warm choices mutated: %+v efforts=%v", warm[0], warmEfforts)
	}
	if _, statErr := os.Stat(logPath); !os.IsNotExist(statErr) {
		t.Fatal("warm Choices spawned another probe")
	}
	if f.calls.Load() != 1 {
		t.Fatalf("warm catalog calls = %d, want cached 1", f.calls.Load())
	}

	// Expiring the catalog TTL refreshes only the catalog, not the bundled probe.
	f.advance(choicesTTL)
	if _, _, err := b.Choices(context.Background()); err != nil {
		t.Fatalf("post-TTL warm Choices: %v", err)
	}
	if f.calls.Load() != 2 {
		t.Fatalf("post-TTL catalog calls = %d, want 2", f.calls.Load())
	}
	if _, statErr := os.Stat(logPath); !os.IsNotExist(statErr) {
		t.Fatal("post-TTL warm Choices re-probed bundled models")
	}
}

// TestPiRPCChoicesCatalogRetainsBundledOnFailure checks that network failures
// and timeout-shaped catalog errors degrade to bundled choices and their cache.
func TestPiRPCChoicesCatalogRetainsBundledOnFailure(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"network", errors.New("synthetic network failure")},
		{"timeout", context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, _, home, logPath := newPiStandinCatalogBackend(t)
			var calls atomic.Int32
			b.catalog.client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls.Add(1)
				deadline, ok := req.Context().Deadline()
				if !ok || time.Until(deadline) > werkModelsTimeout {
					t.Errorf("catalog request is not bounded by werkModelsTimeout")
				}
				return nil, tc.err
			})}
			wantBundled := []string{"openrouter/anthropic/claude-3.7-sonnet", "openai/gpt-5"}
			wantEfforts := []string{"off", "low", "medium", "high", "xhigh"}
			models, efforts, err := b.Choices(context.Background())
			if err != nil {
				t.Fatalf("Choices on catalog failure: %v", err)
			}
			if got := choiceIDs(models); !slices.Equal(got, wantBundled) || !slices.Equal(efforts, wantEfforts) {
				t.Fatalf("partial bundled choices = %v %v", got, efforts)
			}
			if calls.Load() != 1 {
				t.Fatalf("catalog calls = %d, want 1", calls.Load())
			}
			if err := os.Remove(logPath); err != nil {
				t.Fatal(err)
			}
			warm, warmEfforts, err := b.Choices(context.Background())
			if err != nil {
				t.Fatalf("warm Choices on catalog failure: %v", err)
			}
			if got := choiceIDs(warm); !slices.Equal(got, wantBundled) || !slices.Equal(warmEfforts, wantEfforts) {
				t.Fatalf("warm partial bundled choices = %v %v", got, warmEfforts)
			}
			if _, statErr := os.Stat(logPath); !os.IsNotExist(statErr) {
				t.Fatal("warm failure Choices re-probed bundled models")
			}
			if _, _, ok := cachedPiRPCChoices(home); !ok {
				t.Fatal("bundled choices were not retained in cache")
			}
			if calls.Load() != 1 {
				t.Fatalf("catalog failure window refetched: calls=%d", calls.Load())
			}
		})
	}
}

func newPiCatalogRefreshSupport(t *testing.T, b PiRPCBackend, now *time.Time, extra map[string]BackendRegistration) *Support {
	t.Helper()
	stubLookPath(t)
	backends := map[string]BackendRegistration{}
	name, reg := b.registration()
	reg.Backend = b
	backends[name] = reg
	for key, value := range extra {
		backends[key] = value
	}
	r := NewRunner(Options{Dir: t.TempDir(), Config: testConfig(t), Backends: backends})
	t.Cleanup(r.Close)
	return NewSupport(SupportOptions{Runner: r, Dir: t.TempDir(), Now: func() time.Time { return *now }})
}

func postSupportChoicesRefresh(s *Support, harness string) *httptest.ResponseRecorder {
	body := "{}"
	if harness != "" {
		body = fmt.Sprintf(`{"harness":%q}`, harness)
	}
	req := httptest.NewRequest(http.MethodPost, "/support/choices/refresh", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}

// TestSupportManualRefreshPiCatalogForcedBypass checks that an explicit refresh
// clears the bundled cache and bypasses the fresh OpenRouter snapshot TTL.
func TestSupportManualRefreshPiCatalogForcedBypass(t *testing.T) {
	b, _, home, logPath := newPiStandinCatalogBackend(t)
	var mu sync.Mutex
	calls := 0
	b.catalog.client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 1 {
			return catalogHTTPResponse(piCatalogJSON), nil
		}
		return catalogHTTPResponse(`{"data":[{"id":"test/refreshed","context_length":4096,"supported_parameters":["tools","reasoning"]}]}`), nil
	})}
	now := time.Now()
	s := newPiCatalogRefreshSupport(t, b, &now, nil)
	wantEfforts := []string{"off", "low", "medium", "high", "xhigh"}
	initial := harnessByName(t, s.Choices(context.Background()), BackendPiRPC)
	if initial.Error != "" || len(initial.Models) != 5 || !slices.Equal(initial.Efforts, wantEfforts) {
		t.Fatalf("initial Pi choices = %+v", initial)
	}
	if calls != 1 {
		t.Fatalf("initial catalog calls = %d, want 1", calls)
	}
	if err := os.Remove(logPath); err != nil {
		t.Fatal(err)
	}
	w := postSupportChoicesRefresh(s, BackendPiRPC)
	if w.Code != http.StatusOK {
		t.Fatalf("manual refresh: %d %s", w.Code, w.Body)
	}
	mu.Lock()
	gotCalls := calls
	mu.Unlock()
	if gotCalls != 2 {
		t.Fatalf("forced refresh catalog calls = %d, want 2", gotCalls)
	}
	recs := readPirpcLog(t, logPath)
	if pirpcLogCount(recs, "boot", "") != 1 || pirpcLogCount(recs, "in", "get_available_models") != 1 {
		t.Fatalf("forced refresh did not re-probe bundled inventory: %+v", recs)
	}
	refreshed := harnessByName(t, s.Choices(context.Background()), BackendPiRPC)
	wantIDs := []string{"openrouter/anthropic/claude-3.7-sonnet", "openai/gpt-5", "openrouter/test/refreshed"}
	if refreshed.Error != "" || !slices.Equal(choiceIDs(refreshed.Models), wantIDs) || !slices.Equal(refreshed.Efforts, wantEfforts) {
		t.Fatalf("refreshed Pi choices = %+v", refreshed)
	}
	mu.Lock()
	gotCalls = calls
	mu.Unlock()
	if gotCalls != 2 {
		t.Fatalf("selector read after refresh refetched catalog: calls=%d", gotCalls)
	}
	bundled, _, ok := cachedPiRPCChoices(home)
	if !ok || len(bundled) != 2 {
		t.Fatalf("bundled-only cache after refresh = %v ok=%v", choiceIDs(bundled), ok)
	}
}

type standinProbeGate struct {
	ln      net.Listener
	entered chan struct{}
	release chan struct{}
	done    chan struct{}
	once    sync.Once
}

func startStandinProbeGate(t *testing.T) *standinProbeGate {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen probe gate: %v", err)
	}
	g := &standinProbeGate{
		ln:      ln,
		entered: make(chan struct{}),
		release: make(chan struct{}),
		done:    make(chan struct{}),
	}
	go func() {
		defer close(g.done)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		line, err := bufio.NewReader(conn).ReadString('\n')
		if err != nil || strings.TrimSpace(line) != "entered" {
			t.Errorf("probe gate handshake = %q, %v", line, err)
			return
		}
		close(g.entered)
		<-g.release
		_, _ = conn.Write([]byte{'1'})
	}()
	t.Cleanup(func() {
		g.once.Do(func() { close(g.release) })
		_ = ln.Close()
		<-g.done
	})
	return g
}

func (g *standinProbeGate) addr() string { return g.ln.Addr().String() }
func (g *standinProbeGate) releaseOnce() { g.once.Do(func() { close(g.release) }) }

// TestPiRPCChoicesCatalogConcurrentUnderSupportDeadline gates both the bundled
// probe and the OpenRouter request and requires both to enter concurrently
// under Support's single listing deadline.
func TestPiRPCChoicesCatalogConcurrentUnderSupportDeadline(t *testing.T) {
	b, _, _, logPath := newPiStandinCatalogBackend(t)
	probeGate := startStandinProbeGate(t)
	t.Setenv(pirpcStandinProbeGateEnv, probeGate.addr())
	catalogEntered := make(chan struct{})
	releaseCatalog := make(chan struct{})
	var catalogReleaseOnce sync.Once
	t.Cleanup(func() { catalogReleaseOnce.Do(func() { close(releaseCatalog) }) })
	deadlineCh := make(chan time.Duration, 1)
	var catalogOnce sync.Once
	b.catalog.client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		catalogOnce.Do(func() {
			remaining := time.Duration(-1)
			if deadline, ok := req.Context().Deadline(); ok {
				remaining = time.Until(deadline)
			}
			deadlineCh <- remaining
			close(catalogEntered)
		})
		<-releaseCatalog
		return catalogHTTPResponse(piCatalogJSON), nil
	})}
	now := time.Now()
	s := newPiCatalogRefreshSupport(t, b, &now, nil)
	resultCh := make(chan ChoicesAnswer, 1)
	go func() { resultCh <- s.Choices(context.Background()) }()
	t.Cleanup(func() {
		probeGate.releaseOnce()
		catalogReleaseOnce.Do(func() { close(releaseCatalog) })
	})
	wstestutil.WaitSignal(t, "bundled probe discovery entered", probeGate.entered)
	wstestutil.WaitSignal(t, "catalog discovery entered while probe held", catalogEntered)
	if remaining := <-deadlineCh; remaining <= 0 || remaining > choicesTimeout {
		t.Fatalf("catalog request deadline remaining = %v, want within %v", remaining, choicesTimeout)
	}
	probeGate.releaseOnce()
	catalogReleaseOnce.Do(func() { close(releaseCatalog) })
	answer, ok := wstestutil.WaitSignalOr(t, "concurrent discovery answer", nil, resultCh)
	if !ok {
		t.Fatal("discovery answer was not returned")
	}
	h := harnessByName(t, answer, BackendPiRPC)
	wantIDs := []string{
		"openrouter/anthropic/claude-3.7-sonnet",
		"openai/gpt-5",
		"openrouter/deepseek/deepseek-v4.1-flash-1214",
		"openrouter/test/bundled",
		"openrouter/test/second",
	}
	if h.Error != "" || !slices.Equal(choiceIDs(h.Models), wantIDs) || !slices.Equal(h.Efforts, []string{"off", "low", "medium", "high", "xhigh"}) {
		t.Fatalf("concurrent discovery choices = %+v", h)
	}
	if recs := readPirpcLog(t, logPath); pirpcLogCount(recs, "boot", "") != 1 {
		t.Fatalf("expected one bundled probe, log = %+v", recs)
	}
}

// TestSupportManualRefreshPiCoalescesAndUnrelatedHarnessProgress holds the Pi
// catalog fetch, checks an unrelated harness refresh completes meanwhile, and
// checks concurrent manual refreshes share the one Pi flight.
func TestSupportManualRefreshPiCoalescesAndUnrelatedHarnessProgress(t *testing.T) {
	b, _, _, logPath := newPiStandinCatalogBackend(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	var mu sync.Mutex
	calls := 0
	b.catalog.client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 1 {
			close(entered)
			<-release
		}
		return catalogHTTPResponse(piCatalogJSON), nil
	})}
	emptyHostedChoices(t)
	listing := stubListing(t, syntheticAgyModels, nil)
	_, agyReg := AgyBackend{Command: "fixture-agy"}.registration()
	now := time.Now()
	s := newPiCatalogRefreshSupport(t, b, &now, map[string]BackendRegistration{BackendAgy: agyReg})
	done1 := make(chan *httptest.ResponseRecorder, 1)
	go func() { done1 <- postSupportChoicesRefresh(s, "") }()
	wstestutil.WaitSignal(t, "pi refresh catalog entered", entered)
	wstestutil.Wait(t, "unrelated agy refresh completes while pi is held", func() (bool, string) {
		s.choicesMu.Lock()
		c, ok := s.cache[BackendAgy]
		s.choicesMu.Unlock()
		done := ok && c.err == "" && len(c.models) == 2
		return done, fmt.Sprintf("agy cached=%v models=%d err=%q listing=%d", ok, len(c.models), c.err, listing.count())
	})
	if listing.count() != 1 {
		t.Fatalf("agy listings while pi held = %d, want 1", listing.count())
	}
	// A canceled concurrent waiter still joins the active Pi refresh.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodPost, "/support/choices/refresh", strings.NewReader(`{"harness":"pi-rpc"}`)).WithContext(canceledCtx)
	req.Header.Set("Content-Type", "application/json")
	canceled := httptest.NewRecorder()
	s.ServeHTTP(canceled, req)
	if canceled.Code != http.StatusGatewayTimeout {
		t.Fatalf("canceled coalesced waiter = %d", canceled.Code)
	}
	// A synchronous canceled all-harness waiter registers on the outer refresh
	// before release, so completion is not a race with a second request start.
	canceledAllCtx, cancelAll := context.WithCancel(context.Background())
	cancelAll()
	allReq := httptest.NewRequest(http.MethodPost, "/support/choices/refresh", strings.NewReader(`{}`)).WithContext(canceledAllCtx)
	allReq.Header.Set("Content-Type", "application/json")
	canceledAll := httptest.NewRecorder()
	s.ServeHTTP(canceledAll, allReq)
	if canceledAll.Code != http.StatusGatewayTimeout {
		t.Fatalf("canceled coalesced all-harness waiter = %d", canceledAll.Code)
	}
	releaseOnce.Do(func() { close(release) })
	w1, ok := wstestutil.WaitSignalOr(t, "first manual refresh", nil, done1)
	if !ok || w1.Code != http.StatusOK {
		t.Fatalf("first manual refresh = %+v", w1)
	}
	mu.Lock()
	gotCalls := calls
	mu.Unlock()
	if gotCalls != 1 {
		t.Fatalf("coalesced Pi catalog calls = %d, want 1", gotCalls)
	}
	if listing.count() != 1 {
		t.Fatalf("coalesced Agy listings = %d, want 1", listing.count())
	}
	if recs := readPirpcLog(t, logPath); pirpcLogCount(recs, "boot", "") != 1 {
		t.Fatalf("coalesced Pi probes = %+v", recs)
	}
	wstestutil.Wait(t, "refresh map idle", func() (bool, string) {
		s.refreshMu.Lock()
		defer s.refreshMu.Unlock()
		return len(s.refresh) == 0, fmt.Sprintf("active refreshes=%d", len(s.refresh))
	})
	answer := s.Choices(context.Background())
	if pi := harnessByName(t, answer, BackendPiRPC); pi.Error != "" || len(pi.Models) != 5 {
		t.Fatalf("Pi choices after coalesced refresh = %+v", pi)
	}
	if agy := harnessByName(t, answer, BackendAgy); agy.Error != "" || len(agy.Models) != 2 {
		t.Fatalf("Agy choices after refresh = %+v", agy)
	}
}

type catalogLoadResult struct {
	snap openRouterSnapshot
	err  error
}

func isolateSharedOpenRouterCatalogForTest(t *testing.T, url string, client *http.Client, now func() time.Time) {
	t.Helper()
	sharedOpenRouterCatalog.mu.Lock()
	savedURL, savedClient, savedNow := sharedOpenRouterCatalog.url, sharedOpenRouterCatalog.client, sharedOpenRouterCatalog.now
	savedSnapshot, savedRefreshAt, savedErr := sharedOpenRouterCatalog.snapshot, sharedOpenRouterCatalog.refreshAt, sharedOpenRouterCatalog.err
	savedGeneration, savedPending := sharedOpenRouterCatalog.generation, sharedOpenRouterCatalog.pending
	sharedOpenRouterCatalog.url = url
	sharedOpenRouterCatalog.client = client
	sharedOpenRouterCatalog.now = now
	sharedOpenRouterCatalog.snapshot = openRouterSnapshot{}
	sharedOpenRouterCatalog.refreshAt = time.Time{}
	sharedOpenRouterCatalog.err = nil
	sharedOpenRouterCatalog.generation = 0
	sharedOpenRouterCatalog.pending = nil
	sharedOpenRouterCatalog.mu.Unlock()
	t.Cleanup(func() {
		sharedOpenRouterCatalog.mu.Lock()
		sharedOpenRouterCatalog.url = savedURL
		sharedOpenRouterCatalog.client = savedClient
		sharedOpenRouterCatalog.now = savedNow
		sharedOpenRouterCatalog.snapshot = savedSnapshot
		sharedOpenRouterCatalog.refreshAt = savedRefreshAt
		sharedOpenRouterCatalog.err = savedErr
		sharedOpenRouterCatalog.generation = savedGeneration
		sharedOpenRouterCatalog.pending = savedPending
		sharedOpenRouterCatalog.mu.Unlock()
	})
}

// TestSupportManualRefreshPiAndWerkShareOneCatalogFetch blocks Pi before its
// catalog load, lets Werk finish and publish the shared snapshot, then releases
// Pi. One all-harness manual refresh must fetch the shared catalog only once
// even though the two harness calls do not overlap.
func TestSupportManualRefreshPiAndWerkShareOneCatalogFetch(t *testing.T) {
	b, _, home, _ := newPiStandinCatalogBackend(t)
	var calls atomic.Int32
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		return catalogHTTPResponse(piCatalogJSON), nil
	})}
	isolateSharedOpenRouterCatalogForTest(t, "http://catalog.invalid/models", client, time.Now)
	b.catalog = &sharedOpenRouterCatalog
	gate := make(chan struct{})
	entered := make(chan struct{})
	var enteredOnce, releaseOnce sync.Once
	var resolveCalls atomic.Int32
	b.ResolveHome = func() string {
		// InvalidateChoices and choiceContext resolve the home while holding
		// choicesMu; block only the later Choices call so Werk can finish first.
		if resolveCalls.Add(1) <= 2 {
			return home
		}
		enteredOnce.Do(func() { close(entered) })
		<-gate
		return home
	}
	_, werkReg := WerkBackend{}.registration()
	now := time.Now()
	s := newPiCatalogRefreshSupport(t, b, &now, map[string]BackendRegistration{BackendWerk: werkReg})
	t.Cleanup(func() { releaseOnce.Do(func() { close(gate) }) })
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- postSupportChoicesRefresh(s, "") }()
	wstestutil.WaitSignal(t, "pi refresh blocked before catalog load", entered)
	wstestutil.Wait(t, "werk refresh published shared catalog while pi blocked", func() (bool, string) {
		s.choicesMu.Lock()
		c, ok := s.cache[BackendWerk]
		s.choicesMu.Unlock()
		return ok && c.err == "" && len(c.models) > 0, fmt.Sprintf("werk cached=%v err=%q models=%d calls=%d", ok, c.err, len(c.models), calls.Load())
	})
	if calls.Load() != 1 {
		t.Fatalf("werk catalog calls = %d, want 1", calls.Load())
	}
	releaseOnce.Do(func() { close(gate) })
	w, ok := wstestutil.WaitSignalOr(t, "manual refresh completion", nil, done)
	if !ok || w.Code != http.StatusOK {
		t.Fatalf("manual refresh = %+v", w)
	}
	if calls.Load() != 1 {
		t.Fatalf("one all-harness refresh fetched shared catalog %d times, want 1", calls.Load())
	}
	wstestutil.Wait(t, "refresh idle", func() (bool, string) {
		s.refreshMu.Lock()
		defer s.refreshMu.Unlock()
		return len(s.refresh) == 0, fmt.Sprintf("active refreshes=%d", len(s.refresh))
	})
}

// TestSupportRefreshUnforcedKeepsSharedCatalog checks that account-change
// refreshes and invalidations do not expire the public OpenRouter snapshot.
func TestSupportRefreshUnforcedKeepsSharedCatalog(t *testing.T) {
	b, _, home, _ := newPiStandinCatalogBackend(t)
	var calls atomic.Int32
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		return catalogHTTPResponse(piCatalogJSON), nil
	})}
	isolateSharedOpenRouterCatalogForTest(t, "http://catalog.invalid/models", client, time.Now)
	if _, err := sharedOpenRouterCatalog.load(context.Background()); err != nil {
		t.Fatalf("initial shared catalog load: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("initial catalog calls = %d, want 1", calls.Load())
	}
	b.catalog = &sharedOpenRouterCatalog
	b.ResolveHome = func() string { return home }
	_, werkReg := WerkBackend{}.registration()
	now := time.Now()
	s := newPiCatalogRefreshSupport(t, b, &now, map[string]BackendRegistration{BackendWerk: werkReg})
	s.RefreshChoices(BackendWerk)
	if calls.Load() != 1 {
		t.Fatalf("unforced werk refresh refetched public catalog: calls=%d", calls.Load())
	}
	s.InvalidateChoices(BackendPiRPC)
	if _, err := sharedOpenRouterCatalog.load(context.Background()); err != nil {
		t.Fatalf("shared catalog load after unforced pi invalidation: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("unforced pi invalidation refetched public catalog: calls=%d", calls.Load())
	}
}

// TestPiRPCCatalogInvalidateBypassAndStaleFlightProtection checks invalidation
// bypasses a fresh snapshot and superseded flights cannot overwrite newer state.
func TestPiRPCCatalogInvalidateBypassAndStaleFlightProtection(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	enteredNormal := make(chan struct{})
	releaseNormal := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(releaseNormal) }) })
	c := &openRouterCatalog{
		url: "http://catalog.invalid/models",
		now: func() time.Time { return time.Unix(1000, 0) },
		client: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			mu.Lock()
			calls++
			call := calls
			mu.Unlock()
			if call == 1 {
				close(enteredNormal)
				<-releaseNormal
				return catalogHTTPResponse(`{"data":[{"id":"old/model","context_length":1000,"supported_parameters":["tools"]}]}`), nil
			}
			return catalogHTTPResponse(`{"data":[{"id":"new/model","context_length":2000,"supported_parameters":["tools"]}]}`), nil
		})},
	}
	normalCh := make(chan catalogLoadResult, 1)
	go func() {
		snap, err := c.load(context.Background())
		normalCh <- catalogLoadResult{snap, err}
	}()
	wstestutil.WaitSignal(t, "normal catalog flight entered", enteredNormal)
	c.invalidate()
	refreshed, err := c.load(context.Background())
	if err != nil || !slices.Equal(choiceIDs(refreshed.choices), []string{"new/model"}) {
		t.Fatalf("post-invalidate load = %v, %v", choiceIDs(refreshed.choices), err)
	}
	releaseOnce.Do(func() { close(releaseNormal) })
	stale, ok := wstestutil.WaitSignalOr(t, "superseded normal flight return", nil, normalCh)
	if !ok || stale.err != nil || !slices.Equal(choiceIDs(stale.snap.choices), []string{"new/model"}) {
		t.Fatalf("superseded flight = %v, %v", choiceIDs(stale.snap.choices), stale.err)
	}
	mu.Lock()
	gotCalls := calls
	mu.Unlock()
	if gotCalls != 2 {
		t.Fatalf("catalog calls = %d, want 2", gotCalls)
	}
	cached, err := c.load(context.Background())
	if err != nil || !slices.Equal(choiceIDs(cached.choices), []string{"new/model"}) {
		t.Fatalf("cached snapshot = %v, %v", choiceIDs(cached.choices), err)
	}
	mu.Lock()
	gotCalls = calls
	mu.Unlock()
	if gotCalls != 2 {
		t.Fatalf("fresh cached read fetched again: calls=%d", gotCalls)
	}
	c.invalidate()
	refreshed, err = c.load(context.Background())
	if err != nil || !slices.Equal(choiceIDs(refreshed.choices), []string{"new/model"}) {
		t.Fatalf("invalidate fresh read = %v, %v", choiceIDs(refreshed.choices), err)
	}
	mu.Lock()
	gotCalls = calls
	mu.Unlock()
	if gotCalls != 3 {
		t.Fatalf("invalidate did not bypass TTL: calls=%d", gotCalls)
	}
}

type manualCatalogContext struct {
	done chan struct{}
	once sync.Once
	mu   sync.Mutex
	err  error
}

func newManualCatalogContext() *manualCatalogContext {
	return &manualCatalogContext{done: make(chan struct{})}
}

func (c *manualCatalogContext) Deadline() (time.Time, bool) { return time.Time{}, false }
func (c *manualCatalogContext) Done() <-chan struct{}       { return c.done }
func (c *manualCatalogContext) Value(any) any               { return nil }

func (c *manualCatalogContext) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *manualCatalogContext) cancel(err error) {
	c.once.Do(func() {
		c.mu.Lock()
		c.err = err
		c.mu.Unlock()
		close(c.done)
	})
}

type catalogErrObservedContext struct {
	context.Context
	once     sync.Once
	observed chan struct{}
}

func (c *catalogErrObservedContext) Err() error {
	c.once.Do(func() { close(c.observed) })
	return c.Context.Err()
}

// TestPiRPCCatalogCanceledOwnerReleasesPendingForWerkWaiter verifies a
// Pi-owned fetch canceled by account-change invalidation does not cache a
// failure TTL that blocks a live Werk caller waiting on the same catalog. The
// waiter must elect a fresh owner and receive fresh choices without another
// invalidate.
func TestPiRPCCatalogCanceledOwnerReleasesPendingForWerkWaiter(t *testing.T) {
	const oldJSON = `{"data":[{"id":"old/model","context_length":1000,"supported_parameters":["tools"]}]}`
	const newJSON = `{"data":[{"id":"new/model","context_length":2000,"supported_parameters":["tools"]}]}`
	for _, tc := range []struct {
		name  string
		cause error
	}{
		{"canceled", context.Canceled},
		{"exhausted deadline", context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Unix(1000, 0)
			var calls atomic.Int32
			ownerEntered := make(chan struct{})
			ownerCtx := newManualCatalogContext()
			t.Cleanup(func() { ownerCtx.cancel(tc.cause) })
			c := &openRouterCatalog{
				url: "http://catalog.invalid/models",
				now: func() time.Time { return now },
				client: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					switch calls.Add(1) {
					case 1:
						return catalogHTTPResponse(oldJSON), nil
					case 2:
						close(ownerEntered)
						<-req.Context().Done()
						return nil, req.Context().Err()
					default:
						return catalogHTTPResponse(newJSON), nil
					}
				})},
			}
			initial, err := c.load(context.Background())
			if err != nil || !slices.Equal(choiceIDs(initial.choices), []string{"old/model"}) {
				t.Fatalf("initial load = %v, %v", choiceIDs(initial.choices), err)
			}
			c.invalidate()
			ownerCh := make(chan catalogLoadResult, 1)
			go func() {
				snap, err := c.load(ownerCtx)
				ownerCh <- catalogLoadResult{snap, err}
			}()
			wstestutil.WaitSignal(t, "new-generation owner fetch entered", ownerEntered)
			waiterCtx := &catalogErrObservedContext{Context: context.Background(), observed: make(chan struct{})}
			waiterCh := make(chan catalogLoadResult, 1)
			go func() {
				snap, err := c.load(waiterCtx)
				waiterCh <- catalogLoadResult{snap, err}
			}()
			wstestutil.WaitSignal(t, "Werk waiter joined pending flight", waiterCtx.observed)
			ownerCtx.cancel(tc.cause)
			owner, ok := wstestutil.WaitSignalOr(t, "canceled owner return", nil, ownerCh)
			if !ok || !errors.Is(owner.err, tc.cause) {
				t.Fatalf("canceled owner = %v, %v; want cause %v", choiceIDs(owner.snap.choices), owner.err, tc.cause)
			}
			if !slices.Equal(choiceIDs(owner.snap.choices), []string{"old/model"}) {
				t.Fatalf("canceled owner snapshot = %v, want last good", choiceIDs(owner.snap.choices))
			}
			waiter, ok := wstestutil.WaitSignalOr(t, "live Werk waiter returns", nil, waiterCh)
			if !ok || waiter.err != nil || !slices.Equal(choiceIDs(waiter.snap.choices), []string{"new/model"}) {
				t.Fatalf("live Werk waiter = %v, %v; want fresh choices", choiceIDs(waiter.snap.choices), waiter.err)
			}
			if got := calls.Load(); got != 3 {
				t.Fatalf("catalog calls = %d, want 3", got)
			}
			subsequent, err := c.load(context.Background())
			if err != nil || !slices.Equal(choiceIDs(subsequent.choices), []string{"new/model"}) {
				t.Fatalf("subsequent load = %v, %v", choiceIDs(subsequent.choices), err)
			}
			if got := calls.Load(); got != 3 {
				t.Fatalf("subsequent load refetched: calls=%d", got)
			}
		})
	}
}

// TestPiRPCChoicesCanceledRecordDoesNotPublishAfterClear checks cancellation is
// evaluated under the same lock ClearPiRPCChoices uses.
func TestPiRPCChoicesCanceledRecordDoesNotPublishAfterClear(t *testing.T) {
	isolatePiRPCChoicesForTest(t)
	home := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ClearPiRPCChoices(home)
	recordPiRPCChoicesContext(ctx, binaryGeneration.Load(), home, []ModelChoice{{ID: "openrouter/test/model"}}, []string{"low"})
	if _, _, ok := cachedPiRPCChoices(home); ok {
		t.Fatal("canceled record published after clear")
	}
}

// TestPiRPCChoicesCatalogCanceledColdListingDoesNotRecordAfterInvalidation
// holds the OpenRouter fetch while the bundled probe succeeds, proves the raw
// bundled inventory is published before HTTP finishes, then cancels and clears
// the cache before releasing the old HTTP wait. The superseded listing must not
// restore stale bundled choices.
func TestPiRPCChoicesCatalogCanceledColdListingDoesNotRecordAfterInvalidation(t *testing.T) {
	b, _, home, _ := newPiStandinCatalogBackend(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	var enteredOnce sync.Once
	b.catalog.client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		enteredOnce.Do(func() { close(entered) })
		<-release
		return nil, context.Canceled
	})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type coldResult struct {
		models  []ModelChoice
		efforts []string
		err     error
	}
	resultCh := make(chan coldResult, 1)
	go func() {
		models, efforts, err := b.Choices(ctx)
		resultCh <- coldResult{models, efforts, err}
	}()
	wstestutil.WaitSignal(t, "cold catalog fetch entered", entered)
	wstestutil.Wait(t, "raw bundled inventory published while HTTP held", func() (bool, string) {
		models, efforts, ok := cachedPiRPCChoices(home)
		wantModels := []string{"openrouter/anthropic/claude-3.7-sonnet", "openai/gpt-5"}
		wantEfforts := []string{"off", "low", "medium", "high", "xhigh"}
		return ok && slices.Equal(choiceIDs(models), wantModels) && slices.Equal(efforts, wantEfforts),
			fmt.Sprintf("cached=%v models=%v efforts=%v", ok, choiceIDs(models), efforts)
	})
	cancel()
	ClearPiRPCChoices(home)
	b.catalog.invalidate()
	if _, _, ok := cachedPiRPCChoices(home); ok {
		t.Fatal("invalidation did not clear bundled choices")
	}
	releaseOnce.Do(func() { close(release) })
	if _, ok := wstestutil.WaitSignalOr(t, "canceled cold listing return", nil, resultCh); !ok {
		t.Fatal("canceled cold listing did not return")
	}
	if _, _, ok := cachedPiRPCChoices(home); ok {
		t.Fatal("canceled cold listing recorded stale bundled choices after forced invalidation")
	}
}

// TestSupportRefreshPiDisabledMidFlightHidesAndRestores proves a harness
// disabled while its listing is in flight is hidden, does not publish cached or
// raw bundled choices, is skipped by dirty retries and disabled refreshes
// (including catalog invalidation), and restores merged choices with one new
// probe after re-enable.
func TestSupportRefreshPiDisabledMidFlightHidesAndRestores(t *testing.T) {
	b, f, home, logPath := newPiStandinCatalogBackend(t)
	probeGate := startStandinProbeGate(t)
	t.Setenv(pirpcStandinProbeGateEnv, probeGate.addr())
	now := time.Now()
	s := newPiCatalogRefreshSupport(t, b, &now, nil)
	cfg := s.opts.Runner.opts.Config

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- postSupportChoicesRefresh(s, BackendPiRPC) }()
	t.Cleanup(func() { probeGate.releaseOnce() })
	wstestutil.WaitSignal(t, "pi probe entered", probeGate.entered)

	// Coalesce an unforced account-change refresh while the forced listing is
	// in flight so the disabled retry path runs after the policy change.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.refreshChoices(canceledCtx, BackendPiRPC, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("coalesced canceled refresh = %v, want context.Canceled", err)
	}

	setDisabledHarnessPolicy(t, cfg, BackendPiRPC)
	t.Cleanup(func() { clearDisabledHarnessPolicy(t, cfg) })
	probeGate.releaseOnce()

	w, ok := wstestutil.WaitSignalOr(t, "mid-flight disabled refresh completion", nil, done)
	if !ok || w.Code != http.StatusOK {
		t.Fatalf("mid-flight disabled refresh = %+v", w)
	}
	if models, efforts, ok := cachedPiRPCChoices(home); ok {
		t.Fatalf("disabled mid-flight probe published raw bundled choices: models=%v efforts=%v", choiceIDs(models), efforts)
	}
	s.choicesMu.Lock()
	_, cached := s.cache[BackendPiRPC]
	s.choicesMu.Unlock()
	if cached {
		t.Fatal("disabled mid-flight probe published Support cache entry")
	}
	hidden := s.Choices(context.Background())
	if _, ok := findHarness(hidden.Harnesses, BackendPiRPC); ok {
		t.Fatalf("disabled Pi stayed visible: %+v", hidden.Harnesses)
	}
	if !slices.Equal(hidden.DisabledHarnesses, []string{BackendPiRPC}) {
		t.Fatalf("disabled_harnesses = %v, want [%s]", hidden.DisabledHarnesses, BackendPiRPC)
	}
	if got := readPirpcLog(t, logPath); pirpcLogCount(got, "boot", "") != 1 || pirpcLogCount(got, "in", "get_available_models") != 1 {
		t.Fatalf("disabled dirty retry re-probed Pi: %+v", got)
	}

	// Disabled explicit and all-harness refreshes must not re-probe Pi or
	// invalidate its catalog (observable when re-enabled below).
	for _, harness := range []string{BackendPiRPC, ""} {
		if w := postSupportChoicesRefresh(s, harness); w.Code != http.StatusOK {
			t.Fatalf("refresh disabled harness %q = %d %s", harness, w.Code, w.Body)
		}
	}
	if models, efforts, ok := cachedPiRPCChoices(home); ok {
		t.Fatalf("disabled refresh published raw bundled choices: models=%v efforts=%v", choiceIDs(models), efforts)
	}
	if got := readPirpcLog(t, logPath); pirpcLogCount(got, "boot", "") != 1 || pirpcLogCount(got, "in", "get_available_models") != 1 {
		t.Fatalf("disabled refresh re-probed Pi: %+v", got)
	}

	t.Setenv(pirpcStandinProbeGateEnv, "")
	clearDisabledHarnessPolicy(t, cfg)
	restored := s.Choices(context.Background())
	pi := harnessByName(t, restored, BackendPiRPC)
	wantModels := []string{
		"openrouter/anthropic/claude-3.7-sonnet",
		"openai/gpt-5",
		"openrouter/deepseek/deepseek-v4.1-flash-1214",
		"openrouter/test/bundled",
		"openrouter/test/second",
	}
	wantEfforts := []string{"off", "low", "medium", "high", "xhigh"}
	if pi.Error != "" || !slices.Equal(choiceIDs(pi.Models), wantModels) || !slices.Equal(pi.Efforts, wantEfforts) {
		t.Fatalf("restored Pi choices = %+v, want models=%v efforts=%v", pi, wantModels, wantEfforts)
	}
	if restored.DisabledHarnesses == nil || len(restored.DisabledHarnesses) != 0 {
		t.Fatalf("restored disabled_harnesses = %#v, want empty non-nil", restored.DisabledHarnesses)
	}
	bundled, cachedEfforts, ok := cachedPiRPCChoices(home)
	if !ok || !slices.Equal(choiceIDs(bundled), wantModels[:2]) || !slices.Equal(cachedEfforts, wantEfforts) {
		t.Fatalf("restored raw bundled inventory = %v %v ok=%v", choiceIDs(bundled), cachedEfforts, ok)
	}
	if _, ok := bundledPiRPCModel(home, "openrouter/test/second"); ok {
		t.Fatal("merged catalog model contaminated trusted bundled inventory")
	}
	if got := f.calls.Load(); got != 1 {
		t.Fatalf("catalog calls = %d, want 1 (disabled retry must not invalidate the catalog)", got)
	}
	warm := harnessByName(t, s.Choices(context.Background()), BackendPiRPC)
	if !slices.Equal(choiceIDs(warm.Models), wantModels) {
		t.Fatalf("warm restored Pi choices = %v, want %v", choiceIDs(warm.Models), wantModels)
	}
	if got := readPirpcLog(t, logPath); pirpcLogCount(got, "boot", "") != 2 || pirpcLogCount(got, "in", "get_available_models") != 2 {
		t.Fatalf("restored Pi probes = boot:%d models:%d, want one new probe", pirpcLogCount(got, "boot", ""), pirpcLogCount(got, "in", "get_available_models"))
	}
	if got := f.calls.Load(); got != 1 {
		t.Fatalf("warm restored choices refetched catalog: calls=%d", got)
	}
}

// TestSupportRefreshPiDisabledPreservesWerkSharedCatalog checks that a
// disabled Pi harness is skipped without suppressing the shared public catalog
// refresh for an enabled Werk registration.
func TestSupportRefreshPiDisabledPreservesWerkSharedCatalog(t *testing.T) {
	b, _, home, logPath := newPiStandinCatalogBackend(t)
	var calls atomic.Int32
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		return catalogHTTPResponse(piCatalogJSON), nil
	})}
	isolateSharedOpenRouterCatalogForTest(t, "http://catalog.invalid/models", client, time.Now)
	b.catalog = &sharedOpenRouterCatalog
	_, werkReg := WerkBackend{}.registration()
	now := time.Now()
	s := newPiCatalogRefreshSupport(t, b, &now, map[string]BackendRegistration{BackendWerk: werkReg})
	cfg := s.opts.Runner.opts.Config
	setDisabledHarnessPolicy(t, cfg, BackendPiRPC)
	t.Cleanup(func() { clearDisabledHarnessPolicy(t, cfg) })

	w := postSupportChoicesRefresh(s, "")
	if w.Code != http.StatusOK {
		t.Fatalf("all-harness refresh with disabled Pi = %d %s", w.Code, w.Body)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("shared catalog calls = %d, want 1 for enabled Werk", got)
	}
	wstestutil.Wait(t, "werk refresh cached shared catalog", func() (bool, string) {
		s.choicesMu.Lock()
		c, ok := s.cache[BackendWerk]
		s.choicesMu.Unlock()
		return ok && c.err == "" && len(c.models) > 0, fmt.Sprintf("werk cached=%v err=%q models=%d", ok, c.err, len(c.models))
	})
	if _, statErr := os.Stat(logPath); !os.IsNotExist(statErr) {
		t.Fatal("disabled Pi was probed during all-harness refresh")
	}
	if models, efforts, ok := cachedPiRPCChoices(home); ok {
		t.Fatalf("disabled Pi published raw choices: %v %v", choiceIDs(models), efforts)
	}
	hidden := s.Choices(context.Background())
	if _, ok := findHarness(hidden.Harnesses, BackendPiRPC); ok || !slices.Equal(hidden.DisabledHarnesses, []string{BackendPiRPC}) {
		t.Fatalf("disabled Pi remained visible: %+v", hidden)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("shared catalog calls after choices = %d, want 1", got)
	}
}

// TestPiRPCChoicesCatalogPolicyInvalidationDoesNotPublishDelayedInventory
// disables pi-rpc through the real scalar config write while a Support listing
// probe is blocked. The policy hook clears Pi choices and bumps binaryGeneration
// without canceling the listing; releasing the probe must not republish the raw
// bundled inventory after that clear.
func TestPiRPCChoicesCatalogPolicyInvalidationDoesNotPublishDelayedInventory(t *testing.T) {
	b, _, home, _ := newPiStandinCatalogBackend(t)
	probeGate := startStandinProbeGate(t)
	t.Setenv(pirpcStandinProbeGateEnv, probeGate.addr())
	now := time.Now()
	s := newPiCatalogRefreshSupport(t, b, &now, nil)
	cfg := s.opts.Runner.opts.Config
	t.Cleanup(func() { probeGate.releaseOnce() })
	resultCh := make(chan ChoicesAnswer, 1)
	go func() { resultCh <- s.Choices(context.Background()) }()
	wstestutil.WaitSignal(t, "pi probe entered", probeGate.entered)
	before := binaryGeneration.Load()
	setDisabledHarnessPolicy(t, cfg, BackendPiRPC)
	t.Cleanup(func() { clearDisabledHarnessPolicy(t, cfg) })
	if binaryGeneration.Load() == before {
		t.Fatal("scalar write did not run the policy cache invalidation hook")
	}
	probeGate.releaseOnce()
	if _, ok := wstestutil.WaitSignalOr(t, "mid-flight listing completion", nil, resultCh); !ok {
		t.Fatal("mid-flight listing did not return")
	}
	if models, efforts, ok := cachedPiRPCChoices(home); ok {
		t.Fatalf("delayed probe republished raw bundled choices after policy invalidation: models=%v efforts=%v", choiceIDs(models), efforts)
	}
	s.choicesMu.Lock()
	_, cached := s.cache[BackendPiRPC]
	s.choicesMu.Unlock()
	if cached {
		t.Fatal("policy-invalidated listing published Support cache entry")
	}
}
