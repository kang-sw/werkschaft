package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	piDeepSeek      = "deepseek/deepseek-v4.1-flash-1214"
	piDeepSeekModel = "openrouter/" + piDeepSeek
	piCatalogJSON   = `{"data":[
 {"id":"` + piDeepSeek + `","context_length":1000000,"top_provider":{"max_completion_tokens":65536},
 "architecture":{"input_modalities":["text","image","audio"]},"supported_parameters":["tools","reasoning"],
 "pricing":{"prompt":"0.0000001","completion":"0.0000005","input_cache_read":"0.00000002","input_cache_write":"0.00000025"}},
 {"id":"` + piDeepSeek + `","context_length":262144,"supported_parameters":["tools"]},
 {"id":"test/no-tools","context_length":96000,"supported_parameters":["reasoning"]},
 {"id":"test/second","context_length":512000,"supported_parameters":["tools"]},
 {"id":"test/bundled","context_length":900000,"supported_parameters":["tools"]}
 ]}`
)

type piCatalogFixture struct {
	backend PiRPCBackend
	offline atomic.Bool
	calls   atomic.Int32
	elapsed atomic.Int64
}

func newPiCatalogFixture(t *testing.T) *piCatalogFixture {
	t.Helper()
	f := new(piCatalogFixture)
	home := t.TempDir()
	t.Cleanup(func() { ClearPiRPCChoices(home) })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		if r.Method != "GET" || r.URL.RequestURI() != "/models" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("catalog request was not a credential-free GET /models")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if f.offline.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		io.WriteString(w, piCatalogJSON)
	}))
	t.Cleanup(srv.Close)
	f.backend = PiRPCBackend{Command: fakeHarness("pi"), ResolveHome: func() string { return home },
		catalog: &openRouterCatalog{url: srv.URL + "/models", client: srv.Client(), now: func() time.Time { return time.Unix(1000, f.elapsed.Load()) }}}
	return f
}

func (f *piCatalogFixture) advance(d time.Duration) { f.elapsed.Add(int64(d + time.Second)) }

func TestPiRPCMetadataIdentityAndBounds(t *testing.T) {
	for _, tc := range []struct{ provider, model, want string }{
		{"", piDeepSeekModel, piDeepSeek}, {"openrouter", piDeepSeek, piDeepSeek}, {"openrouter", piDeepSeekModel, piDeepSeek},
		{"", piDeepSeek, ""}, {"other", piDeepSeekModel, ""}, {"openrouter", "only", ""}, {"openrouter", "vendor/", ""},
		{"openrouter", "/slug", ""}, {"openrouter", "vendor/sub/slug", ""}, {"openrouter", "vendor/x\ny", ""},
		{"openrouter", "a/" + strings.Repeat("x", 511), ""},
	} {
		if got := openRouterModelID(tc.provider, tc.model); got != tc.want {
			t.Errorf("provider=%q model=%q got %q, want %q", tc.provider, tc.model, got, tc.want)
		}
	}
	valid := piModelMetadata{Provider: "openrouter", ID: piDeepSeek, Source: "catalog", ContextWindow: 1_000_000, MaxTokens: 65536}
	neutral := piProvisionalMetadata(piDeepSeek)
	if !validPiModelMetadata(&valid) || !validPiModelMetadata(neutral) || validPiModelMetadata(nil) {
		t.Fatal("invalid metadata admission")
	}
	for name, change := range map[string]func(*piModelMetadata){
		"provider":              func(m *piModelMetadata) { m.Provider = "other" },
		"id":                    func(m *piModelMetadata) { m.ID = "a/b/c" },
		"source":                func(m *piModelMetadata) { m.Source = "bundled" },
		"zero":                  func(m *piModelMetadata) { m.ContextWindow = 0 },
		"window":                func(m *piModelMetadata) { m.ContextWindow = 100_000_001 },
		"max":                   func(m *piModelMetadata) { m.MaxTokens = 100_000_001 },
		"negative":              func(m *piModelMetadata) { m.MaxTokens = -1 },
		"input":                 func(m *piModelMetadata) { m.Input = []string{"audio"} },
		"cost":                  func(m *piModelMetadata) { m.Cost = &piModelCost{Input: -1} },
		"infinite":              func(m *piModelMetadata) { m.Cost = &piModelCost{Output: math.Inf(1)} },
		"nan":                   func(m *piModelMetadata) { m.Cost = &piModelCost{CacheWrite: math.NaN()} },
		"provisional limits":    func(m *piModelMetadata) { m.Source = "provisional" },
		"provisional price":     func(m *piModelMetadata) { *m = *neutral; m.Cost = &piModelCost{} },
		"provisional reasoning": func(m *piModelMetadata) { *m = *neutral; m.Reasoning = new(bool) },
	} {
		m := valid
		change(&m)
		if validPiModelMetadata(&m) {
			t.Errorf("accepted invalid %s", name)
		}
	}
	spec := StartSpec{Ephemeral: true, Model: piDeepSeekModel, AccountConfigDir: t.TempDir(), wsManagedCompaction: true}
	raw, err := pirpcOpenLineWithMetadata(spec, t.TempDir(), &valid)
	var open piFixtureOpen
	if err != nil || json.Unmarshal(raw, &open) != nil || !open.WSManagedCompaction || open.ModelMetadata == nil || open.ModelMetadata.MaxTokens != 65536 || !slices.Contains(open.Args, piDeepSeekModel) {
		t.Fatalf("invalid private open, err=%v", err)
	}
	spec.Model = "openrouter/other/model"
	if _, err := pirpcOpenLineWithMetadata(spec, t.TempDir(), &valid); err == nil {
		t.Fatal("mismatched launch accepted")
	}
	for _, bad := range []string{`{"data":null}`, `{"data":[` + strings.Repeat("{},", maxOpenRouterModels) + `{}]}`} {
		if _, err := parseOpenRouterCatalog([]byte(bad)); err == nil {
			t.Error("accepted invalid catalog")
		}
	}
}

func TestPiRPCMetadataCacheAndInventory(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	f := newPiCatalogFixture(t)
	b := f.backend
	home := b.resolvedPiHome()
	models := parsePiRPCModels(json.RawMessage(`{"models":[
 {"id":"test/bundled","provider":"openrouter","contextWindow":123456},
 {"id":"openrouter/test/bundled","contextWindow":262144},
 {"id":"` + piDeepSeek + `","provider":"openrouter","wsMetadata":{"source":"provisional"}},
 {"id":"test/second","provider":"openrouter","wsMetadata":{"source":"catalog"}}]}`))
	if len(models) != 1 || models[0].ID != "openrouter/test/bundled" {
		t.Fatalf("original inventory=%+v", models)
	}
	recordPiRPCChoices(home, models, nil)
	if b.modelMetadata(ctx, home, "openrouter", "test/bundled") != nil || b.summaryContextWindow(ctx, "", "openrouter/test/bundled") != 123456 || f.calls.Load() != 0 {
		t.Fatal("bundled model was replaced or fetched")
	}
	other := b.modelMetadata(ctx, t.TempDir(), "openrouter", "test/bundled")
	if other == nil || other.ContextWindow != 900000 {
		t.Fatalf("another home inherited bundled limits: %+v", other)
	}
	snap, err := b.catalog.load(ctx)
	if err != nil || len(snap.choices) != 3 || snap.choices[0].ID != piDeepSeek || snap.choices[0].Thinking == nil || !*snap.choices[0].Thinking || snap.choices[2].ID != "test/second" || snap.choices[2].Thinking == nil || *snap.choices[2].Thinking {
		t.Fatalf("picker=%+v err=%v", snap.choices, err)
	}
	if m := b.modelMetadata(ctx, home, "openrouter", "test/no-tools"); m == nil || m.ContextWindow != 96000 || slices.ContainsFunc(snap.choices, func(c ModelChoice) bool { return c.ID == "test/no-tools" }) {
		t.Fatal("direct metadata bypassed tool admission or was lost")
	}
	m := b.modelMetadata(ctx, home, "", piDeepSeekModel)
	if m == nil || m.Source != "catalog" || m.ID != piDeepSeek || m.ContextWindow != 1_000_000 || m.MaxTokens != 65536 || m.Cost == nil || m.Reasoning == nil || !*m.Reasoning || !slices.Equal(m.Input, []string{"text", "image"}) {
		t.Fatalf("model=%+v", m)
	}
	if math.Abs(m.Cost.Input-0.1) > 1e-12 || math.Abs(m.Cost.Output-0.5) > 1e-12 || math.Abs(m.Cost.CacheRead-0.02) > 1e-12 || math.Abs(m.Cost.CacheWrite-0.25) > 1e-12 {
		t.Fatalf("rates per million = %+v", m.Cost)
	}
	m.Cost.Input = 99
	*m.Reasoning = false
	m.Input[0] = "audio"
	f.offline.Store(true)
	f.advance(choicesTTL)
	stale := b.modelMetadata(ctx, home, "openrouter", piDeepSeek)
	if stale == nil || stale.Source != "stale" || stale.Cost == nil || math.Abs(stale.Cost.Input-0.1) > 1e-12 || stale.Reasoning == nil || !*stale.Reasoning || stale.Input[0] != "text" || b.summaryContextWindow(ctx, "", piDeepSeekModel) != 1_000_000 || f.calls.Load() != 2 {
		t.Fatalf("stale=%+v calls=%d", stale, f.calls.Load())
	}
	f.offline.Store(false)
	f.advance(choicesFailTTL)
	if m := b.modelMetadata(ctx, home, "", piDeepSeekModel); m == nil || m.Source != "catalog" || f.calls.Load() != 3 {
		t.Fatalf("recovery=%+v calls=%d", m, f.calls.Load())
	}
	if _, ok := bundledPiRPCModel(home, piDeepSeekModel); ok {
		t.Fatal("injected model acquired bundled trust")
	}
}

func TestPiRPCMetadataColdFailures(t *testing.T) {
	for _, tc := range []string{"deadline", "oversized", "offline"} {
		t.Run(tc, func(t *testing.T) {
			f := newPiCatalogFixture(t)
			b := f.backend
			var calls atomic.Int32
			b.catalog.client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls.Add(1)
				if _, ok := req.Context().Deadline(); !ok {
					t.Error("unbounded request")
				}
				if tc == "deadline" {
					return nil, context.DeadlineExceeded
				}
				// Stream padding after valid JSON. Ignoring the byte cap would accept it.
				return &http.Response{StatusCode: 200, Body: io.NopCloser(io.MultiReader(strings.NewReader(piCatalogJSON), io.LimitReader(piPaddingReader{}, maxModelList)))}, nil
			})}
			if tc == "offline" {
				b.catalog = nil
			}
			ctx := context.Background()
			m := b.modelMetadata(ctx, "", "openrouter", piDeepSeek)
			if m == nil || m.Source != "provisional" || m.ContextWindow != 128000 || m.MaxTokens != 8192 || m.Cost != nil || m.Reasoning != nil || b.summaryContextWindow(ctx, "", piDeepSeekModel) != 0 {
				t.Fatalf("unsafe cold fallback: %+v", m)
			}
			if tc == "offline" {
				return
			}
			_, err := b.catalog.load(ctx)
			if calls.Load() != 1 || err == nil || tc == "deadline" && !errors.Is(err, context.DeadlineExceeded) || tc == "oversized" && !strings.Contains(err.Error(), "too large") {
				t.Fatalf("calls=%d err=%v", calls.Load(), err)
			}
		})
	}
}

type piPaddingReader struct{}

func (piPaddingReader) Read(buf []byte) (int, error) {
	for i := range buf {
		buf[i] = ' '
	}
	return len(buf), nil
}

// Only metadata comes from Pi. No path through this pool can start a real
// provider, including the fallback probe if a live catalog is incomplete.
type piMetadataBackend struct {
	*fakeEphemeralBackend
	summaryWindowMetadata
}

func TestPiRPCWindowNonOpenRouterProbe(t *testing.T) {
	f := newPiCatalogFixture(t)
	fake := foldLiveBackend(81000, nil)
	b := piMetadataBackend{fake, f.backend}
	pool := newFoldPool(t, EphemeralPoolOptions{Backends: map[string]Backend{BackendPiRPC: b}})
	spec := AcquireSpec{Harness: BackendPiRPC, Provider: "other", Model: "test/second", Mode: PureOneShot}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if got := resolveSummaryWindow(ctx, pool, spec); got.Observed != 81000 || fake.startCount() != 1 || f.calls.Load() != 0 {
		t.Fatalf("window=%+v starts=%d catalog=%d", got, fake.startCount(), f.calls.Load())
	}
}

func TestPiRPCWindowCatalogRecovery(t *testing.T) {
	f := newPiCatalogFixture(t)
	f.offline.Store(true)
	fake := foldLiveBackend(0, nil)
	pool := newFoldPool(t, EphemeralPoolOptions{Backends: map[string]Backend{BackendPiRPC: piMetadataBackend{fake, f.backend}}})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	spec := AcquireSpec{Harness: BackendPiRPC, Model: piDeepSeekModel, Mode: PureOneShot}
	if got := resolveSummaryWindow(ctx, pool, spec); got.Observed != 0 || got.Source != "fallback" || fake.startCount() != 1 {
		t.Fatalf("cold window=%+v starts=%d", got, fake.startCount())
	}
	tightenSummaryWindow(pool, spec, 64000)
	f.advance(choicesFailTTL)
	f.offline.Store(false)
	spec.Provider, spec.Model = "openrouter", piDeepSeek
	if got := resolveSummaryWindow(ctx, pool, spec); got.Observed != 1_000_000 || got.Effective != 64000 || fake.startCount() != 1 || f.calls.Load() != 2 {
		t.Fatalf("recovered window=%+v starts=%d calls=%d", got, fake.startCount(), f.calls.Load())
	}
}

func TestPiRPCWindowSinglePass(t *testing.T) {
	f := newPiCatalogFixture(t)
	checkPiSinglePass(t, f.backend, piDeepSeek, 1_000_000)
}

// Share the exact cache populated by resolveSummaryWindow. Only the summary
// response is stubbed, so fold planning still reads the real acquisition key.
type piLocalFoldPool struct {
	summaryWindowPool
	werkSummaryPool
}

func checkPiSinglePass(t *testing.T, b PiRPCBackend, slug string, want int) {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	fake := &fakeEphemeralBackend{startErr: errors.New("unexpected inference probe")}
	pool := newFoldPool(t, EphemeralPoolOptions{Backends: map[string]Backend{BackendPiRPC: piMetadataBackend{fake, b}}})
	req := foldDriverRequest(BackendPiRPC)
	req.Acquire.Provider, req.Acquire.Model = "openrouter", slug
	got := resolveSummaryWindow(ctx, pool, req.Acquire)
	if got.Observed != want || got.Effective != want || fake.startCount() != 0 {
		t.Fatalf("resolved=%+v want=%d starts=%d", got, want, fake.startCount())
	}
	// Render adds a newline after each event.
	sizes := slices.Repeat([]int{(8 << 10) - 1}, 97)
	span := foldDriverSpan(t, append(sizes, (3<<10)-1)...)
	full, _ := span.Render(1)
	calls := 0
	run := func(_ context.Context, r EphemeralRequest) (string, error) {
		calls++
		_, delta := summaryPromptParts(t, r.Prompt)
		if delta != full {
			t.Fatalf("pass %d covered %d/%d bytes", calls, len(delta), len(full))
		}
		return fmt.Sprintf(`{"current_work":"merged-%d"}`, calls), nil
	}
	result := runSummaryFold(ctx, summaryFold{Pool: piLocalFoldPool{pool, werkSummaryPool{run: run}}, Request: req, Input: externalFoldInput(externalRotationInput{span: span})})
	if len(full) != 779<<10 || !result.Accepted || result.Pass != 1 || result.Attempts != 1 || calls != 1 {
		t.Fatalf("delta=%d accepted=%v passes=%d attempts=%d calls=%d", len(full), result.Accepted, result.Pass, result.Attempts, calls)
	}
	t.Logf("model=openrouter/%s observed=%d effective=%d bytes=%d passes=%d", slug, got.Observed, got.Effective, len(full), result.Pass)
}
