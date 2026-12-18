package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspricing"
	"github.com/kang-sw/devenv/internal/wspricingcache"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type openRouterPricingObservedStore struct {
	*wsmeta.Store
	loads atomic.Int64
	saves atomic.Int64
}

func (s *openRouterPricingObservedStore) LoadPricingCatalog(ctx context.Context) (wsmeta.PricingCatalogCache, bool, error) {
	s.loads.Add(1)
	return s.Store.LoadPricingCatalog(ctx)
}

func (s *openRouterPricingObservedStore) SavePricingCatalog(ctx context.Context, c wsmeta.PricingCatalogCache) error {
	s.saves.Add(1)
	return s.Store.SavePricingCatalog(ctx, c)
}

func (s *openRouterPricingObservedStore) LoadOpenRouterPricingCatalog(ctx context.Context) (wsmeta.PricingCatalogCache, bool, error) {
	s.loads.Add(1)
	return s.Store.LoadOpenRouterPricingCatalog(ctx)
}

func (s *openRouterPricingObservedStore) SaveOpenRouterPricingCatalog(ctx context.Context, c wsmeta.PricingCatalogCache) error {
	s.saves.Add(1)
	return s.Store.SaveOpenRouterPricingCatalog(ctx, c)
}

type openRouterPricingHTTPFunc func(*http.Request) (*http.Response, error)

func (f openRouterPricingHTTPFunc) Do(r *http.Request) (*http.Response, error) { return f(r) }

type openRouterPricingTimer struct {
	tick    chan time.Time
	stopped atomic.Bool
}

func (t *openRouterPricingTimer) C() <-chan time.Time { return t.tick }
func (t *openRouterPricingTimer) Stop() bool          { return !t.stopped.Swap(true) }

func TestOpenRouterPricingCatalogDashboardStartupResolvesTokenMatrixWithoutIO(t *testing.T) {
	ctx := context.Background()
	meta, err := wsmeta.Open(t.TempDir(), wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer meta.Close()
	if _, err := meta.Cutover(ctx, wsmeta.CutoverOptions{}); err != nil {
		t.Fatal(err)
	}
	snap, err := meta.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	asOf := now.UTC().Format(time.RFC3339Nano)
	legacyPayload := []byte(`{"openai":{"models":{"gpt-5":{"cost":{"input":7,"output":10}}}}}`)
	orPayload := []byte(`{"data":[{"id":"deepseek/deepseek-v4.1-flash-1214","pricing":{"prompt":"0.00000027","completion":"0.0000011","input_cache_read":"0","input_cache_write":"0"}}]}`)
	if err := meta.SavePricingCatalog(ctx, wsmeta.PricingCatalogCache{Payload: legacyPayload, ETag: `"legacy"`, AsOf: asOf}); err != nil {
		t.Fatal(err)
	}
	if err := meta.SaveOpenRouterPricingCatalog(ctx, wsmeta.PricingCatalogCache{Payload: orPayload, ETag: `"openrouter"`, AsOf: asOf}); err != nil {
		t.Fatal(err)
	}
	s, err := newPlanUsageStoreFromMeta(meta.Dir(), t.TempDir(), func(string) string { return "" }, meta, snap)
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return now }
	s.tokenFlushDebounce = time.Hour
	defer s.close(context.Background())
	observed := &openRouterPricingObservedStore{Store: meta}
	var network, timers atomic.Int64
	s.startPricing(wspricingcache.Options{
		Store:            observed,
		EnableOpenRouter: true,
		HTTP: openRouterPricingHTTPFunc(func(*http.Request) (*http.Response, error) {
			network.Add(1)
			return nil, errors.New("unexpected live pricing request")
		}),
		Now: func() time.Time { return now },
		NewTimer: func(time.Duration) wspricingcache.Timer {
			timers.Add(1)
			return &openRouterPricingTimer{tick: make(chan time.Time, 1)}
		},
	})
	if got := observed.loads.Load(); got != 2 {
		t.Fatalf("startup pricing reads=%d, want 2", got)
	}
	if observed.saves.Load() != 0 || network.Load() != 0 {
		t.Fatalf("startup saves=%d HTTP=%d", observed.saves.Load(), network.Load())
	}
	wstestutil.Wait(t, "two pricing refresh timers", func() (bool, string) {
		if timers.Load() == 2 {
			return true, ""
		}
		return false, fmt.Sprintf("timers=%d", timers.Load())
	})
	if network.Load() != 0 {
		t.Fatalf("fresh startup fetched %d times", network.Load())
	}
	cat := s.pricingCatalog()
	estimate := cat.Estimate("openrouter/deepseek/deepseek-v4.1-flash-1214", wspricing.Tokens{Input: 1_000_000, Output: 1_000_000})
	if !estimate.Matched || estimate.PricedTokens != 2_000_000 || estimate.UnpricedTokens != 0 || math.Abs(estimate.PricedUSD-1.37) > 1e-9 || estimate.InputSource != wspricing.SourceOpenRouter || estimate.OutputSource != wspricing.SourceOpenRouter {
		t.Fatalf("catalog estimate = %+v", estimate)
	}
	if meta := cat.Metadata(); meta.OpenRouterAsOf != asOf || meta.OpenRouterURL != wspricing.OpenRouterModelsURL {
		t.Fatalf("catalog metadata = %+v", meta)
	}
	s.recordTokenUsage(HarnessTokenUsageDelta{AtMs: now.UnixMilli(), Harness: "pi-rpc", Model: "openrouter/deepseek/deepseek-v4.1-flash-1214", Input: 1_000_000, Output: 1_000_000})
	view := s.tokenMatrixView(nil, now.UnixMilli())
	totals := view.Harnesses["pi-rpc"].Rolling["7d"].Totals
	if math.Abs(totals.PricedUSD-1.37) > 1e-9 || totals.PricedTokens != 2_000_000 || totals.UnpricedTokens != 0 || totals.UnmatchedModelRows != 0 {
		t.Fatalf("token matrix totals = %+v", totals)
	}
	foundModel := false
	for _, row := range view.Harnesses["pi-rpc"].Rolling["7d"].Models {
		if row.Model == "openrouter/deepseek/deepseek-v4.1-flash-1214" {
			foundModel = true
			if math.Abs(row.PricedUSD-1.37) > 1e-9 || row.PricedTokens != 2_000_000 || row.UnmatchedModelRows != 0 {
				t.Fatalf("token matrix model row = %+v", row)
			}
		}
	}
	if !foundModel {
		t.Fatalf("missing OpenRouter model row: %+v", view.Harnesses["pi-rpc"].Rolling["7d"].Models)
	}
	for i := 0; i < 20; i++ {
		_ = s.tokenMatrixView(nil, now.UnixMilli())
	}
	if observed.loads.Load() != 2 || observed.saves.Load() != 0 || network.Load() != 0 {
		t.Fatalf("hot projection I/O: loads=%d saves=%d HTTP=%d", observed.loads.Load(), observed.saves.Load(), network.Load())
	}
	s.beginClose()
	wstestutil.WaitSignal(t, "pricing service stopped", s.pricingDone)
}
