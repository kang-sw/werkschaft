package wspricingcache_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspricing"
	"github.com/kang-sw/devenv/internal/wspricingcache"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	orInitialAsOf = "2026-12-01T00:00:00Z"
	orModel       = "deepseek/deepseek-v4.1-flash-1214"
)

func openRouterFixture(prompt, completion, cacheRead, cacheWrite string) string {
	return fmt.Sprintf(`{"data":[
		{"id":%q,"pricing":{"prompt":%q,"completion":%q,"input_cache_read":%q,"input_cache_write":%q}},
		{"id":"acme/unrelated","pricing":{"prompt":"0.00000001","completion":"0.00000002"}}
	]}`, orModel, prompt, completion, cacheRead, cacheWrite)
}

func openRouterFixtureReflow(prompt, completion, cacheRead, cacheWrite string) string {
	return fmt.Sprintf(`{ "data" : [
		{ "pricing" : { "prompt" : %q, "completion" : %q, "input_cache_read" : %q, "input_cache_write" : %q }, "id" : %q },
		{ "pricing" : { "prompt" : "0.00000001", "completion" : "0.00000002" }, "id" : "acme/unrelated" }
	] }`, prompt, completion, cacheRead, cacheWrite, orModel)
}

func canonicalJSON(t *testing.T, raw []byte) []byte {
	t.Helper()
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func assertOpenRouterEstimate(t *testing.T, c wspricing.Catalog, input, output, cacheRead, cacheWrite float64) {
	t.Helper()
	got := c.Estimate("openrouter/"+orModel, wspricing.Tokens{Input: 1_000_000, Output: 1_000_000, CacheRead: 1_000_000, CacheWrite: 1_000_000})
	want := input + output + cacheRead + cacheWrite
	if !got.Matched || got.PricedTokens != 4_000_000 || got.UnpricedTokens != 0 || absFloat(got.PricedUSD-want) > 1e-9 {
		t.Fatalf("OpenRouter estimate = %+v, want %v USD", got, want)
	}
	if got.InputSource != wspricing.SourceOpenRouter || got.OutputSource != wspricing.SourceOpenRouter || got.CacheReadSource != wspricing.SourceOpenRouter || got.CacheWriteSource != wspricing.SourceOpenRouter {
		t.Fatalf("OpenRouter estimate sources = %+v", got)
	}
	rates, ok := c.Match(orModel)
	if !ok || !rates.Input.Known || absFloat(rates.Input.USDPerMillion-input) > 1e-9 || !rates.Output.Known || absFloat(rates.Output.USDPerMillion-output) > 1e-9 ||
		!rates.CacheRead.Known || absFloat(rates.CacheRead.USDPerMillion-cacheRead) > 1e-9 || !rates.CacheWrite.Known || absFloat(rates.CacheWrite.USDPerMillion-cacheWrite) > 1e-9 {
		t.Fatalf("OpenRouter exact identity rates = %+v matched=%v", rates, ok)
	}
	if _, ok := c.Match("deepseek-v4.1-flash-1214"); ok {
		t.Fatal("OpenRouter slug-only identity matched")
	}
}

func absFloat(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

type orPricingStore struct {
	mu                                sync.Mutex
	legacy, openRouter                wsmeta.PricingCatalogCache
	legacyFound, openRouterFound      bool
	legacyLoads, legacySaves, orLoads int
	orSaves                           int
	legacyLoadErr, legacySaveErr      error
	orLoadErr, orSaveErr              error
}

type orPricingStoreSnapshot struct {
	legacy, openRouter           wsmeta.PricingCatalogCache
	legacyFound, openRouterFound bool
	legacyLoads, legacySaves     int
	orLoads, orSaves             int
}

func clonePricingCache(c wsmeta.PricingCatalogCache) wsmeta.PricingCatalogCache {
	c.Payload = append([]byte(nil), c.Payload...)
	return c
}

func (s *orPricingStore) LoadPricingCatalog(context.Context) (wsmeta.PricingCatalogCache, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.legacyLoads++
	if s.legacyLoadErr != nil {
		return wsmeta.PricingCatalogCache{}, false, s.legacyLoadErr
	}
	return clonePricingCache(s.legacy), s.legacyFound, nil
}

func (s *orPricingStore) SavePricingCatalog(_ context.Context, c wsmeta.PricingCatalogCache) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.legacySaveErr != nil {
		return s.legacySaveErr
	}
	s.legacySaves++
	s.legacy = clonePricingCache(c)
	s.legacyFound = true
	return nil
}

func (s *orPricingStore) LoadOpenRouterPricingCatalog(context.Context) (wsmeta.PricingCatalogCache, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.orLoads++
	if s.orLoadErr != nil {
		return wsmeta.PricingCatalogCache{}, false, s.orLoadErr
	}
	return clonePricingCache(s.openRouter), s.openRouterFound, nil
}

func (s *orPricingStore) SaveOpenRouterPricingCatalog(_ context.Context, c wsmeta.PricingCatalogCache) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.orSaveErr != nil {
		return s.orSaveErr
	}
	s.orSaves++
	s.openRouter = clonePricingCache(c)
	s.openRouterFound = true
	return nil
}

func (s *orPricingStore) snapshot() orPricingStoreSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return orPricingStoreSnapshot{
		legacy:          clonePricingCache(s.legacy),
		openRouter:      clonePricingCache(s.openRouter),
		legacyFound:     s.legacyFound,
		openRouterFound: s.openRouterFound,
		legacyLoads:     s.legacyLoads,
		legacySaves:     s.legacySaves,
		orLoads:         s.orLoads,
		orSaves:         s.orSaves,
	}
}

type orManualTimer struct {
	delay   time.Duration
	tick    chan time.Time
	stopped atomic.Bool
}

func (t *orManualTimer) C() <-chan time.Time { return t.tick }
func (t *orManualTimer) Stop() bool          { return !t.stopped.Swap(true) }

type orClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*orManualTimer
}

func newORClock() *orClock {
	now, _ := time.Parse(time.RFC3339, orInitialAsOf)
	return &orClock{now: now}
}

func (c *orClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *orClock) NewTimer(d time.Duration) wspricingcache.Timer {
	timer := &orManualTimer{delay: d, tick: make(chan time.Time, 1)}
	c.mu.Lock()
	c.timers = append(c.timers, timer)
	c.mu.Unlock()
	return timer
}

func (c *orClock) take(t *testing.T, want time.Duration, n int) []*orManualTimer {
	t.Helper()
	var matchedTimers []*orManualTimer
	wstestutil.Wait(t, fmt.Sprintf("%d timer(s) of %v", n, want), func() (bool, string) {
		c.mu.Lock()
		defer c.mu.Unlock()
		indexes := make([]int, 0, n)
		for i, timer := range c.timers {
			if timer.delay == want {
				indexes = append(indexes, i)
			}
		}
		if len(indexes) < n {
			return false, fmt.Sprintf("have %d matching timers of %v among %d pending", len(indexes), want, len(c.timers))
		}
		remove := make([]bool, len(c.timers))
		matchedTimers = matchedTimers[:0]
		for _, idx := range indexes[:n] {
			remove[idx] = true
			matchedTimers = append(matchedTimers, c.timers[idx])
		}
		remaining := c.timers[:0]
		for i, timer := range c.timers {
			if !remove[i] {
				remaining = append(remaining, timer)
			}
		}
		c.timers = remaining
		return true, ""
	})
	return matchedTimers
}

func (c *orClock) advance(d time.Duration, timers ...*orManualTimer) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	now := c.now
	c.mu.Unlock()
	for _, timer := range timers {
		timer.tick <- now
	}
}

func startORManager(t *testing.T, m *wspricingcache.Manager) (context.CancelFunc, <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		wstestutil.WaitSignal(t, "OpenRouter catalog manager terminated", done)
	})
	return cancel, done
}

func TestOpenRouterCatalogStartupLoadOnlyNoIOAndImmutableSnapshots(t *testing.T) {
	c := newORClock()
	initialOR := []byte(openRouterFixture("0.00000027", "0.0000011", "0.00000005", "0.0000004"))
	loadedAsOf := "2026-12-01T00:30:00Z"
	store := &orPricingStore{
		legacyFound:     true,
		legacy:          wsmeta.PricingCatalogCache{Payload: []byte(payload(7)), ETag: `"legacy-old"`, AsOf: orInitialAsOf},
		openRouterFound: true,
		openRouter:      wsmeta.PricingCatalogCache{Payload: initialOR, ETag: `"or-old"`, AsOf: loadedAsOf},
	}
	var requests atomic.Int32
	client := httpFunc(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		switch r.URL.String() {
		case "https://models.dev/api.json":
			return response(200, payload(9), `"legacy-new"`), nil
		case wspricing.OpenRouterModelsURL:
			return response(200, openRouterFixture("0.00000033", "0.0000011", "0.00000005", "0.0000004"), `"or-new"`), nil
		default:
			return nil, fmt.Errorf("unexpected URL %s", r.URL)
		}
	})
	m := wspricingcache.New(context.Background(), wspricingcache.Options{
		Store: store, HTTP: client, Now: c.Now, NewTimer: c.NewTimer, EnableOpenRouter: true,
	})
	snap := store.snapshot()
	if snap.legacyLoads != 1 || snap.orLoads != 1 || snap.legacySaves != 0 || snap.orSaves != 0 || requests.Load() != 0 {
		t.Fatalf("startup I/O: loads=%d/%d saves=%d/%d HTTP=%d", snap.legacyLoads, snap.orLoads, snap.legacySaves, snap.orSaves, requests.Load())
	}
	old := m.Catalog()
	meta := old.Metadata()
	if meta.Source != wspricing.SourceModelsDev || meta.AsOf != orInitialAsOf || meta.OpenRouterSource != wspricing.SourceOpenRouter || meta.OpenRouterAsOf != loadedAsOf || meta.OpenRouterURL != wspricing.OpenRouterModelsURL {
		t.Fatalf("startup metadata = %+v", meta)
	}
	cost(t, old, 7)
	assertOpenRouterEstimate(t, old, 0.27, 1.1, 0.05, 0.4)
	for i := 0; i < 1000; i++ {
		if m.Catalog().Metadata() != meta {
			t.Fatal("hot read changed metadata")
		}
	}
	snap = store.snapshot()
	if snap.legacyLoads != 1 || snap.orLoads != 1 || snap.legacySaves != 0 || snap.orSaves != 0 || requests.Load() != 0 {
		t.Fatalf("hot reads made I/O: loads=%d/%d saves=%d/%d HTTP=%d", snap.legacyLoads, snap.orLoads, snap.legacySaves, snap.orSaves, requests.Load())
	}

	cancel, done := startORManager(t, m)
	timers := c.take(t, 24*time.Hour, 2)
	if requests.Load() != 0 || m.Catalog().Metadata() != meta {
		t.Fatal("fresh startup cache fetched before 24h")
	}
	c.advance(24*time.Hour, timers...)
	wstestutil.Wait(t, "both refresh caches saved", func() (bool, string) {
		s := store.snapshot()
		if s.legacySaves == 1 && s.orSaves == 1 && requests.Load() == 2 {
			return true, ""
		}
		return false, fmt.Sprintf("legacySaves=%d orSaves=%d HTTP=%d", s.legacySaves, s.orSaves, requests.Load())
	})
	c.take(t, 24*time.Hour, 2)
	updated := m.Catalog()
	cost(t, updated, 9)
	assertOpenRouterEstimate(t, updated, 0.33, 1.1, 0.05, 0.4)
	if updated.Metadata().OpenRouterAsOf != c.Now().UTC().Format(time.RFC3339Nano) || updated.Metadata().AsOf != c.Now().UTC().Format(time.RFC3339Nano) {
		t.Fatalf("updated metadata = %+v", updated.Metadata())
	}
	cost(t, old, 7)
	assertOpenRouterEstimate(t, old, 0.27, 1.1, 0.05, 0.4)
	if old.Metadata() != meta {
		t.Fatalf("immutable snapshot metadata mutated: %+v", old.Metadata())
	}
	cancel()
	wstestutil.WaitSignal(t, "OpenRouter catalog manager terminated", done)
}

func TestOpenRouterCatalogIndependentRefreshNoCredentialsAndExactPricing(t *testing.T) {
	c := newORClock()
	store := &orPricingStore{}
	var legacyRequests, orRequests atomic.Int32
	client := httpFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet {
			t.Errorf("%s method = %s, want GET", r.URL, r.Method)
		}
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Proxy-Authorization") != "" || r.Header.Get("X-Api-Key") != "" {
			t.Errorf("%s sent credentials: %v", r.URL, r.Header)
		}
		if r.URL.RawQuery != "" || r.URL.ForceQuery {
			t.Errorf("%s sent a query/filter: %q", r.URL, r.URL.RawQuery)
		}
		switch r.URL.String() {
		case "https://models.dev/api.json":
			legacyRequests.Add(1)
			return response(200, payload(7), `"legacy-etag"`), nil
		case wspricing.OpenRouterModelsURL:
			orRequests.Add(1)
			return response(200, openRouterFixture("0.00000027", "0.0000011", "0.00000005", "0.0000004"), `"or-etag"`), nil
		default:
			t.Errorf("unexpected URL %s", r.URL)
			return nil, fmt.Errorf("unexpected URL %s", r.URL)
		}
	})
	m := wspricingcache.New(context.Background(), wspricingcache.Options{
		Store: store, HTTP: client, Now: c.Now, NewTimer: c.NewTimer, EnableOpenRouter: true,
	})
	startup := store.snapshot()
	if startup.legacyLoads != 1 || startup.orLoads != 1 || legacyRequests.Load() != 0 || orRequests.Load() != 0 {
		t.Fatalf("startup loads=%d/%d HTTP=%d/%d", startup.legacyLoads, startup.orLoads, legacyRequests.Load(), orRequests.Load())
	}
	cancel, done := startORManager(t, m)
	wstestutil.Wait(t, "both independent refresh saves", func() (bool, string) {
		s := store.snapshot()
		if s.legacySaves == 1 && s.orSaves == 1 && legacyRequests.Load() == 1 && orRequests.Load() == 1 {
			return true, ""
		}
		return false, fmt.Sprintf("saves=%d/%d HTTP=%d/%d", s.legacySaves, s.orSaves, legacyRequests.Load(), orRequests.Load())
	})
	timers := c.take(t, 24*time.Hour, 2)
	for i := 0; i < 100; i++ {
		_ = m.Catalog()
	}
	if legacyRequests.Load() != 1 || orRequests.Load() != 1 {
		t.Fatalf("coalesced refresh repeated requests: %d/%d", legacyRequests.Load(), orRequests.Load())
	}
	cat := m.Catalog()
	cost(t, cat, 7)
	assertOpenRouterEstimate(t, cat, 0.27, 1.1, 0.05, 0.4)
	meta := cat.Metadata()
	if meta.Source != wspricing.SourceModelsDev || meta.AsOf != orInitialAsOf || meta.OpenRouterSource != wspricing.SourceOpenRouter || meta.OpenRouterAsOf != orInitialAsOf || meta.OpenRouterURL != wspricing.OpenRouterModelsURL {
		t.Fatalf("metadata = %+v", meta)
	}
	snap := store.snapshot()
	if snap.legacyLoads != 1 || snap.orLoads != 1 || snap.legacySaves != 1 || snap.orSaves != 1 || snap.legacy.ETag != `"legacy-etag"` || snap.openRouter.ETag != `"or-etag"` {
		t.Fatalf("store snapshot counts/etags = %+v", snap)
	}
	if !bytes.Equal(snap.legacy.Payload, canonicalJSON(t, []byte(payload(7)))) {
		t.Fatalf("legacy payload = %s", snap.legacy.Payload)
	}
	if !bytes.Equal(snap.openRouter.Payload, canonicalJSON(t, []byte(openRouterFixture("0.00000027", "0.0000011", "0.00000005", "0.0000004")))) {
		t.Fatalf("openrouter payload = %s", snap.openRouter.Payload)
	}
	if bytes.Contains(snap.legacy.Payload, []byte(orModel)) || !bytes.Contains(snap.openRouter.Payload, []byte(orModel)) {
		t.Fatal("caches not isolated to their own source")
	}
	c.advance(time.Hour, timers...)
	c.take(t, 23*time.Hour, 2)
	if legacyRequests.Load() != 1 || orRequests.Load() != 1 {
		t.Fatalf("early wake refreshed: HTTP=%d/%d", legacyRequests.Load(), orRequests.Load())
	}
	cancel()
	wstestutil.WaitSignal(t, "OpenRouter catalog manager terminated", done)
}

func TestOpenRouterCatalogIndependentSchedulesUnchanged304AndBadPayloadFallback(t *testing.T) {
	c := newORClock()
	now := c.Now()
	legacyAsOf := now.Add(-6 * time.Hour).UTC().Format(time.RFC3339)
	orAsOf := now.Add(-25 * time.Hour).UTC().Format(time.RFC3339)
	initialOR := []byte(openRouterFixture("0.00000027", "0.0000011", "0.00000005", "0.0000004"))
	store := &orPricingStore{
		legacyFound:     true,
		legacy:          wsmeta.PricingCatalogCache{Payload: []byte(payload(7)), ETag: `"legacy-1"`, AsOf: legacyAsOf},
		openRouterFound: true,
		openRouter:      wsmeta.PricingCatalogCache{Payload: initialOR, ETag: `"or-1"`, AsOf: orAsOf},
	}
	var legacyRequests, orRequests atomic.Int32
	client := httpFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case "https://models.dev/api.json":
			n := legacyRequests.Add(1)
			switch n {
			case 1:
				if got := r.Header.Get("If-None-Match"); got != `"legacy-1"` {
					t.Errorf("legacy call 1 ETag = %q", got)
				}
				return response(200, ` { "openai": {"models":{"gpt-5":{"cost":{"output":10,"input":7}}}} } `, `"legacy-2"`), nil
			case 2:
				if got := r.Header.Get("If-None-Match"); got != `"legacy-2"` {
					t.Errorf("legacy call 2 ETag = %q", got)
				}
				return response(304, "", `"legacy-3"`), nil
			case 3:
				if got := r.Header.Get("If-None-Match"); got != `"legacy-3"` {
					t.Errorf("legacy call 3 ETag = %q", got)
				}
				return response(200, `{"openai":`, `"legacy-bad"`), nil
			default:
				return nil, fmt.Errorf("unexpected legacy call %d", n)
			}
		case wspricing.OpenRouterModelsURL:
			n := orRequests.Add(1)
			switch n {
			case 1:
				if got := r.Header.Get("If-None-Match"); got != `"or-1"` {
					t.Errorf("openrouter call 1 ETag = %q", got)
				}
				return response(200, openRouterFixture("0.00000033", "0.0000011", "0.00000005", "0.0000004"), `"or-2"`), nil
			case 2:
				if got := r.Header.Get("If-None-Match"); got != `"or-2"` {
					t.Errorf("openrouter call 2 ETag = %q", got)
				}
				return response(304, "", `"or-3"`), nil
			case 3:
				if got := r.Header.Get("If-None-Match"); got != `"or-3"` {
					t.Errorf("openrouter call 3 ETag = %q", got)
				}
				return response(200, openRouterFixture("0.00000055", "0.0000011", "0.00000005", "0.0000004"), `"or-4"`), nil
			default:
				return nil, fmt.Errorf("unexpected openrouter call %d", n)
			}
		default:
			return nil, fmt.Errorf("unexpected URL %s", r.URL)
		}
	})
	m := wspricingcache.New(context.Background(), wspricingcache.Options{
		Store: store, HTTP: client, Now: c.Now, NewTimer: c.NewTimer, EnableOpenRouter: true,
	})
	cancel, done := startORManager(t, m)
	wstestutil.Wait(t, "stale OpenRouter refresh only", func() (bool, string) {
		s := store.snapshot()
		if orRequests.Load() == 1 && s.orSaves == 1 && legacyRequests.Load() == 0 && s.legacySaves == 0 {
			return true, ""
		}
		return false, fmt.Sprintf("legacy=%d/%d openrouter=%d/%d", legacyRequests.Load(), s.legacySaves, orRequests.Load(), s.orSaves)
	})
	legacyTimer := c.take(t, 18*time.Hour, 1)[0]
	orTimer := c.take(t, 24*time.Hour, 1)[0]
	orAsOfAfterUpdate := m.Catalog().Metadata().OpenRouterAsOf
	if orAsOfAfterUpdate != orInitialAsOf {
		t.Fatalf("first OpenRouter refresh asOf = %q", orAsOfAfterUpdate)
	}
	cost(t, m.Catalog(), 7)
	assertOpenRouterEstimate(t, m.Catalog(), 0.33, 1.1, 0.05, 0.4)

	c.advance(18*time.Hour, legacyTimer)
	wstestutil.Wait(t, "legacy unchanged refresh", func() (bool, string) {
		return legacyRequests.Load() == 1, fmt.Sprintf("legacy requests=%d", legacyRequests.Load())
	})
	legacyTimer = c.take(t, 24*time.Hour, 1)[0]
	snap := store.snapshot()
	if legacyRequests.Load() != 1 || orRequests.Load() != 1 || snap.legacySaves != 0 || snap.orSaves != 1 {
		t.Fatalf("independent schedules crossed: legacy HTTP=%d saves=%d or HTTP=%d saves=%d", legacyRequests.Load(), snap.legacySaves, orRequests.Load(), snap.orSaves)
	}
	if m.Catalog().Metadata().AsOf != legacyAsOf || m.Catalog().Metadata().OpenRouterAsOf != orAsOfAfterUpdate {
		t.Fatalf("unchanged asOf moved: %+v", m.Catalog().Metadata())
	}
	cost(t, m.Catalog(), 7)
	assertOpenRouterEstimate(t, m.Catalog(), 0.33, 1.1, 0.05, 0.4)

	c.advance(24*time.Hour, legacyTimer, orTimer)
	wstestutil.Wait(t, "conditional 304 cycle", func() (bool, string) {
		if legacyRequests.Load() == 2 && orRequests.Load() == 2 {
			return true, ""
		}
		return false, fmt.Sprintf("legacy requests=%d or requests=%d", legacyRequests.Load(), orRequests.Load())
	})
	timers := c.take(t, 24*time.Hour, 2)
	snap = store.snapshot()
	if snap.legacySaves != 0 || snap.orSaves != 1 {
		t.Fatalf("304 persisted writes: legacy=%d or=%d", snap.legacySaves, snap.orSaves)
	}
	if snap.legacy.ETag != `"legacy-1"` || snap.openRouter.ETag != `"or-2"` || snap.openRouter.AsOf != orInitialAsOf {
		t.Fatalf("304 changed persisted cache: legacy=%+v or=%+v", snap.legacy, snap.openRouter)
	}
	if m.Catalog().Metadata().AsOf != legacyAsOf || m.Catalog().Metadata().OpenRouterAsOf != orAsOfAfterUpdate {
		t.Fatalf("304 changed asOf: %+v", m.Catalog().Metadata())
	}

	c.advance(24*time.Hour, timers...)
	wstestutil.Wait(t, "bad payload fallback and independent update", func() (bool, string) {
		s := store.snapshot()
		if legacyRequests.Load() == 3 && orRequests.Load() == 3 && s.legacySaves == 0 && s.orSaves == 2 {
			return true, ""
		}
		return false, fmt.Sprintf("HTTP=%d/%d saves=%d/%d", legacyRequests.Load(), orRequests.Load(), s.legacySaves, s.orSaves)
	})
	c.take(t, 24*time.Hour, 2)
	cost(t, m.Catalog(), 7)
	assertOpenRouterEstimate(t, m.Catalog(), 0.55, 1.1, 0.05, 0.4)
	if m.Catalog().Metadata().AsOf != legacyAsOf {
		t.Fatalf("bad legacy payload changed fallback asOf: %+v", m.Catalog().Metadata())
	}
	if m.Catalog().Metadata().OpenRouterAsOf != c.Now().UTC().Format(time.RFC3339Nano) {
		t.Fatalf("OpenRouter update asOf = %q", m.Catalog().Metadata().OpenRouterAsOf)
	}
	snap = store.snapshot()
	if !bytes.Equal(snap.legacy.Payload, []byte(payload(7))) || snap.legacy.ETag != `"legacy-1"` || snap.legacy.AsOf != legacyAsOf {
		t.Fatalf("bad payload changed legacy cache: %+v", snap.legacy)
	}
	cancel()
	wstestutil.WaitSignal(t, "OpenRouter catalog manager terminated", done)
}

func TestOpenRouterCatalogStaleOfflineFallback(t *testing.T) {
	c := newORClock()
	now := c.Now()
	legacyAsOf := now.Add(-48 * time.Hour).UTC().Format(time.RFC3339)
	orAsOf := now.Add(-25 * time.Hour).UTC().Format(time.RFC3339)
	store := &orPricingStore{
		legacyFound:     true,
		legacy:          wsmeta.PricingCatalogCache{Payload: []byte(payload(7)), ETag: `"legacy-cached"`, AsOf: legacyAsOf},
		openRouterFound: true,
		openRouter:      wsmeta.PricingCatalogCache{Payload: []byte(openRouterFixture("0.00000027", "0.0000011", "0.00000005", "0.0000004")), ETag: `"or-cached"`, AsOf: orAsOf},
	}
	var legacyRequests, orRequests atomic.Int32
	client := httpFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case "https://models.dev/api.json":
			if legacyRequests.Add(1) == 1 && r.Header.Get("If-None-Match") != `"legacy-cached"` {
				t.Errorf("legacy conditional ETag = %q", r.Header.Get("If-None-Match"))
			}
			return nil, errors.New("offline")
		case wspricing.OpenRouterModelsURL:
			if orRequests.Add(1) == 1 && r.Header.Get("If-None-Match") != `"or-cached"` {
				t.Errorf("openrouter conditional ETag = %q", r.Header.Get("If-None-Match"))
			}
			return nil, errors.New("offline")
		default:
			return nil, fmt.Errorf("unexpected URL %s", r.URL)
		}
	})
	m := wspricingcache.New(context.Background(), wspricingcache.Options{
		Store: store, HTTP: client, Now: c.Now, NewTimer: c.NewTimer, EnableOpenRouter: true,
	})
	cost(t, m.Catalog(), 7)
	assertOpenRouterEstimate(t, m.Catalog(), 0.27, 1.1, 0.05, 0.4)
	cancel, done := startORManager(t, m)
	wstestutil.Wait(t, "offline attempts", func() (bool, string) {
		return legacyRequests.Load() == 1 && orRequests.Load() == 1, fmt.Sprintf("HTTP=%d/%d", legacyRequests.Load(), orRequests.Load())
	})
	c.take(t, 24*time.Hour, 2)
	snap := store.snapshot()
	if snap.legacySaves != 0 || snap.orSaves != 0 || legacyRequests.Load() != 1 || orRequests.Load() != 1 {
		t.Fatalf("offline wrote or retried: saves=%d/%d HTTP=%d/%d", snap.legacySaves, snap.orSaves, legacyRequests.Load(), orRequests.Load())
	}
	if !bytes.Equal(snap.legacy.Payload, []byte(payload(7))) || !bytes.Equal(snap.openRouter.Payload, []byte(openRouterFixture("0.00000027", "0.0000011", "0.00000005", "0.0000004"))) {
		t.Fatal("offline mutated persisted payloads")
	}
	if m.Catalog().Metadata().AsOf != legacyAsOf || m.Catalog().Metadata().OpenRouterAsOf != orAsOf {
		t.Fatalf("offline changed stale asOf: %+v", m.Catalog().Metadata())
	}
	cost(t, m.Catalog(), 7)
	assertOpenRouterEstimate(t, m.Catalog(), 0.27, 1.1, 0.05, 0.4)
	cancel()
	wstestutil.WaitSignal(t, "OpenRouter catalog manager terminated", done)
}

func TestOpenRouterCatalogCancelJoinsInFlightRefresh(t *testing.T) {
	c := newORClock()
	store := &orPricingStore{}
	var started, observed atomic.Int32
	var mu sync.Mutex
	var ctxErrs []error
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	client := httpFunc(func(r *http.Request) (*http.Response, error) {
		started.Add(1)
		<-r.Context().Done()
		mu.Lock()
		ctxErrs = append(ctxErrs, r.Context().Err())
		mu.Unlock()
		observed.Add(1)
		<-release
		return nil, r.Context().Err()
	})
	m := wspricingcache.New(context.Background(), wspricingcache.Options{
		Store: store, HTTP: client, Now: c.Now, NewTimer: c.NewTimer, EnableOpenRouter: true,
	})
	cancel, done := startORManager(t, m)
	t.Cleanup(releaseAll)
	wstestutil.Wait(t, "both requests in flight", func() (bool, string) {
		return started.Load() == 2, fmt.Sprintf("started=%d", started.Load())
	})
	cancel()
	wstestutil.Wait(t, "both request contexts cancelled", func() (bool, string) {
		return observed.Load() == 2, fmt.Sprintf("observed=%d", observed.Load())
	})
	select {
	case <-done:
		t.Fatal("Run returned before joining in-flight requests")
	default:
	}
	releaseAll()
	wstestutil.WaitSignal(t, "OpenRouter catalog manager terminated", done)
	mu.Lock()
	errs := append([]error(nil), ctxErrs...)
	mu.Unlock()
	if len(errs) != 2 {
		t.Fatalf("request context errors = %v", errs)
	}
	for _, err := range errs {
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("request context error = %v, want context.Canceled", err)
		}
	}
	snap := store.snapshot()
	if snap.legacyLoads != 1 || snap.orLoads != 1 || snap.legacySaves != 0 || snap.orSaves != 0 {
		t.Fatalf("cancelled refresh I/O: loads=%d/%d saves=%d/%d", snap.legacyLoads, snap.orLoads, snap.legacySaves, snap.orSaves)
	}
}

func TestOpenRouterCatalogSQLiteRefreshSeparateRowsAndNoCommitOnUnchanged304(t *testing.T) {
	ctx := context.Background()
	c := newORClock()
	dir := t.TempDir()
	var commits atomic.Int32
	store, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1, Observe: func(stage string) {
		if stage == "before-commit" {
			commits.Add(1)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	legacyInitial := []byte(payload(7))
	orInitial := []byte(openRouterFixture("0.00000027", "0.0000011", "0.00000005", "0.0000004"))
	var legacyRequests, orRequests atomic.Int32
	client := httpFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case "https://models.dev/api.json":
			switch legacyRequests.Add(1) {
			case 1:
				if got := r.Header.Get("If-None-Match"); got != "" {
					t.Errorf("legacy first ETag = %q", got)
				}
				return response(200, string(legacyInitial), `"legacy-1"`), nil
			case 2:
				if got := r.Header.Get("If-None-Match"); got != `"legacy-1"` {
					t.Errorf("legacy second ETag = %q", got)
				}
				return response(200, ` { "openai": {"models":{"gpt-5":{"cost":{"output":10,"input":7}}}} } `, `"legacy-2"`), nil
			case 3:
				if got := r.Header.Get("If-None-Match"); got != `"legacy-2"` {
					t.Errorf("legacy third ETag = %q", got)
				}
				return response(304, "", `"legacy-3"`), nil
			default:
				return nil, fmt.Errorf("unexpected legacy request")
			}
		case wspricing.OpenRouterModelsURL:
			switch orRequests.Add(1) {
			case 1:
				if got := r.Header.Get("If-None-Match"); got != "" {
					t.Errorf("openrouter first ETag = %q", got)
				}
				return response(200, string(orInitial), `"or-1"`), nil
			case 2:
				if got := r.Header.Get("If-None-Match"); got != `"or-1"` {
					t.Errorf("openrouter second ETag = %q", got)
				}
				return response(304, "", `"or-2"`), nil
			case 3:
				if got := r.Header.Get("If-None-Match"); got != `"or-2"` {
					t.Errorf("openrouter third ETag = %q", got)
				}
				return response(200, openRouterFixtureReflow("0.00000027", "0.0000011", "0.00000005", "0.0000004"), `"or-3"`), nil
			default:
				return nil, fmt.Errorf("unexpected openrouter request")
			}
		default:
			return nil, fmt.Errorf("unexpected URL %s", r.URL)
		}
	})
	m := wspricingcache.New(ctx, wspricingcache.Options{
		Store: store, HTTP: client, Now: c.Now, NewTimer: c.NewTimer, EnableOpenRouter: true,
	})
	if commits.Load() != 0 {
		t.Fatalf("startup committed %d", commits.Load())
	}
	cancel, done := startORManager(t, m)
	wstestutil.Wait(t, "initial separate catalog commits", func() (bool, string) {
		if legacyRequests.Load() == 1 && orRequests.Load() == 1 && commits.Load() == 2 {
			return true, ""
		}
		return false, fmt.Sprintf("HTTP=%d/%d commits=%d", legacyRequests.Load(), orRequests.Load(), commits.Load())
	})
	timers := c.take(t, 24*time.Hour, 2)
	legacy, found, err := store.LoadPricingCatalog(ctx)
	if err != nil || !found || !bytes.Equal(legacy.Payload, canonicalJSON(t, legacyInitial)) || legacy.ETag != `"legacy-1"` || legacy.AsOf != orInitialAsOf {
		t.Fatalf("legacy cache = %+v found=%v err=%v", legacy, found, err)
	}
	or, found, err := store.LoadOpenRouterPricingCatalog(ctx)
	if err != nil || !found || !bytes.Equal(or.Payload, canonicalJSON(t, orInitial)) || or.ETag != `"or-1"` || or.AsOf != orInitialAsOf {
		t.Fatalf("openrouter cache = %+v found=%v err=%v", or, found, err)
	}
	if bytes.Contains(legacy.Payload, []byte(orModel)) || !bytes.Contains(or.Payload, []byte(orModel)) || bytes.Contains(or.Payload, []byte("openai")) {
		t.Fatal("SQLite caches mixed models.dev and OpenRouter payloads")
	}

	c.advance(24*time.Hour, timers...)
	wstestutil.Wait(t, "unchanged and 304 cycle", func() (bool, string) {
		return legacyRequests.Load() == 2 && orRequests.Load() == 2, fmt.Sprintf("HTTP=%d/%d", legacyRequests.Load(), orRequests.Load())
	})
	timers = c.take(t, 24*time.Hour, 2)
	if commits.Load() != 2 {
		t.Fatalf("unchanged/304 committed: %d", commits.Load())
	}

	c.advance(24*time.Hour, timers...)
	wstestutil.Wait(t, "304 and unchanged cycle", func() (bool, string) {
		return legacyRequests.Load() == 3 && orRequests.Load() == 3, fmt.Sprintf("HTTP=%d/%d", legacyRequests.Load(), orRequests.Load())
	})
	timers = c.take(t, 24*time.Hour, 2)
	if commits.Load() != 2 {
		t.Fatalf("repeated unchanged/304 committed: %d", commits.Load())
	}
	or, found, err = store.LoadOpenRouterPricingCatalog(ctx)
	if err != nil || !found || !bytes.Equal(or.Payload, canonicalJSON(t, orInitial)) || or.ETag != `"or-1"` || or.AsOf != orInitialAsOf {
		t.Fatalf("unchanged OpenRouter cache = %+v found=%v err=%v", or, found, err)
	}
	if m.Catalog().Metadata().AsOf != orInitialAsOf || m.Catalog().Metadata().OpenRouterAsOf != orInitialAsOf {
		t.Fatalf("unchanged metadata = %+v", m.Catalog().Metadata())
	}
	cancel()
	wstestutil.WaitSignal(t, "OpenRouter catalog manager terminated", done)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	legacy, found, err = reopened.LoadPricingCatalog(ctx)
	if err != nil || !found || !bytes.Equal(legacy.Payload, canonicalJSON(t, legacyInitial)) || legacy.ETag != `"legacy-1"` || legacy.AsOf != orInitialAsOf {
		t.Fatalf("reopened legacy cache = %+v found=%v err=%v", legacy, found, err)
	}
	or, found, err = reopened.LoadOpenRouterPricingCatalog(ctx)
	if err != nil || !found || !bytes.Equal(or.Payload, canonicalJSON(t, orInitial)) || or.ETag != `"or-1"` || or.AsOf != orInitialAsOf {
		t.Fatalf("reopened OpenRouter cache = %+v found=%v err=%v", or, found, err)
	}
}
