// Package wspricingcache owns background catalog refresh and SQLite recovery.
// Projections consume only its immutable, atomically published RAM snapshot.
package wspricingcache

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspricing"
)

const (
	RefreshInterval = 24 * time.Hour
	RequestTimeout  = 30 * time.Second
	MaxBodyBytes    = 32 << 20
	catalogURL      = "https://models.dev/api.json"
)

type Store interface {
	LoadPricingCatalog(context.Context) (wsmeta.PricingCatalogCache, bool, error)
	SavePricingCatalog(context.Context, wsmeta.PricingCatalogCache) error
}
type HTTPClient interface {
	Do(*http.Request) (*http.Response, error)
}
type Timer interface {
	C() <-chan time.Time
	Stop() bool
}
type wallTimer struct{ *time.Timer }

func (t wallTimer) C() <-chan time.Time { return t.Timer.C }

// Options are dependency seams. Production uses the fixed HTTPS URL and a
// bounded request context even when an injected client has no timeout.
// EnableOpenRouter adds the independent OpenRouter public pricing refresh; it
// defaults to false so single-source consumers and legacy store fakes keep
// their models.dev-only behavior.
type Options struct {
	Store            Store
	HTTP             HTTPClient
	Now              func() time.Time
	NewTimer         func(time.Duration) Timer
	Timeout          time.Duration
	EnableOpenRouter bool
}

// refreshSource describes one catalog endpoint and its optional persistence.
type refreshSource struct {
	url   string
	parse func([]byte, string) (wspricing.Catalog, error)
	load  func(context.Context) (wsmeta.PricingCatalogCache, bool, error)
	save  func(context.Context, wsmeta.PricingCatalogCache) error
}

// refreshState belongs exclusively to one refresh loop goroutine (or startup
// before Run begins). No lock is needed for its cache or schedule.
type refreshState struct {
	cache   wsmeta.PricingCatalogCache
	catalog wspricing.Catalog
	loaded  bool
	next    time.Time
}

// Manager's active catalog is immutable and safe for concurrent readers.
// Cache and scheduling state belong exclusively to each source's refresh
// goroutine; publishMu guards composition only, never HTTP or SQLite I/O.
type Manager struct {
	active        atomic.Pointer[wspricing.Catalog]
	opts          Options
	primary       refreshState
	openRouter    refreshState
	primarySource refreshSource
	orSource      refreshSource
	publishMu     sync.Mutex
	base          wspricing.Catalog
	overlay       wspricing.Catalog
}

// New reads the held store once, off request paths. Invalid/unavailable cache
// state silently falls back to the built-in catalog. It performs no HTTP I/O.
func New(ctx context.Context, opts Options) *Manager {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.NewTimer == nil {
		opts.NewTimer = func(d time.Duration) Timer { return wallTimer{time.NewTimer(d)} }
	}
	if opts.HTTP == nil {
		opts.HTTP = &http.Client{Timeout: RequestTimeout}
	}
	if opts.Timeout <= 0 || opts.Timeout > RequestTimeout {
		opts.Timeout = RequestTimeout
	}
	m := &Manager{opts: opts, base: wspricing.Builtin()}
	m.primarySource = refreshSource{url: catalogURL, parse: wspricing.ParseModelsDev}
	if opts.Store != nil {
		m.primarySource.load = opts.Store.LoadPricingCatalog
		m.primarySource.save = opts.Store.SavePricingCatalog
	}
	m.loadState(ctx, m.primarySource, &m.primary)
	if m.primary.loaded {
		m.base = m.primary.catalog
	}
	if opts.EnableOpenRouter {
		var orStore openRouterStore
		if st, ok := opts.Store.(openRouterStore); ok {
			orStore = st
		}
		m.orSource = openRouterRefreshSource(orStore)
		m.loadState(ctx, m.orSource, &m.openRouter)
		if m.openRouter.loaded {
			m.overlay = m.openRouter.catalog
		}
	}
	active := m.compose()
	m.active.Store(&active)
	return m
}

func (m *Manager) loadState(ctx context.Context, src refreshSource, state *refreshState) {
	now := m.opts.Now()
	state.next = now
	if src.load == nil {
		return
	}
	c, found, err := src.load(ctx)
	if err != nil || !found || len(c.Payload) > MaxBodyBytes {
		return
	}
	catalog, err := src.parse(c.Payload, c.AsOf)
	if err != nil {
		return
	}
	payload, err := canonical(c.Payload)
	if err != nil {
		return
	}
	c.Payload = payload
	state.cache = c
	state.catalog = catalog
	state.loaded = true
	// asOf is the first validated fetch, not the last check. A cache older
	// than 24h therefore gets an immediate conditional request.
	asOf, _ := time.Parse(time.RFC3339, c.AsOf)
	state.next = asOf.Add(RefreshInterval)
	if latest := now.Add(RefreshInterval); state.next.After(latest) {
		state.next = latest
	}
}

func (m *Manager) compose() wspricing.Catalog {
	if !m.opts.EnableOpenRouter {
		return m.base
	}
	return m.base.WithOpenRouter(m.overlay)
}

func (m *Manager) publishBase(catalog wspricing.Catalog) {
	m.publishMu.Lock()
	defer m.publishMu.Unlock()
	m.base = catalog
	active := m.compose()
	m.active.Store(&active)
}

func (m *Manager) publishOpenRouter(catalog wspricing.Catalog) {
	m.publishMu.Lock()
	defer m.publishMu.Unlock()
	m.overlay = catalog
	active := m.compose()
	m.active.Store(&active)
}

// Catalog performs zero file operations and zero network waits, including
// while a refresh or SQLite write is blocked. A returned snapshot never changes.
func (m *Manager) Catalog() wspricing.Catalog { return *m.active.Load() }

// Run is called once by the owner, which joins it before closing the store.
// Every attempt, successful or not, schedules the next check 24h later. A 304
// or equal canonical payload changes neither persistence nor original asOf.
// With EnableOpenRouter, the models.dev and OpenRouter schedules run
// independently and one shared cancellation stops and joins both refreshes.
func (m *Manager) Run(ctx context.Context) {
	if !m.opts.EnableOpenRouter {
		m.runSource(ctx, m.primarySource, &m.primary, m.publishBase)
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		m.runSource(runCtx, m.primarySource, &m.primary, m.publishBase)
	}()
	go func() {
		defer wg.Done()
		m.runSource(runCtx, m.orSource, &m.openRouter, m.publishOpenRouter)
	}()
	wg.Wait()
}

func (m *Manager) runSource(ctx context.Context, src refreshSource, state *refreshState, publish func(wspricing.Catalog)) {
	for {
		if ctx.Err() != nil {
			return
		}
		delay := state.next.Sub(m.opts.Now())
		if delay > 0 {
			timer := m.opts.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C():
				timer.Stop()
			}
			continue
		}
		if catalog, changed := m.refresh(ctx, src, state); changed {
			publish(catalog)
		}
		state.next = m.opts.Now().Add(RefreshInterval)
	}
}

func (m *Manager) refresh(ctx context.Context, src refreshSource, state *refreshState) (wspricing.Catalog, bool) {
	ctx, cancel := context.WithTimeout(ctx, m.opts.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.url, nil)
	if err != nil {
		return wspricing.Catalog{}, false
	}
	if state.cache.ETag != "" {
		req.Header.Set("If-None-Match", state.cache.ETag)
	}
	resp, err := m.opts.HTTP.Do(req)
	if err != nil {
		return wspricing.Catalog{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified {
		if etag := resp.Header.Get("ETag"); etag != "" {
			state.cache.ETag = etag
		}
		return wspricing.Catalog{}, false
	}
	if resp.StatusCode != http.StatusOK || resp.ContentLength > MaxBodyBytes {
		return wspricing.Catalog{}, false
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxBodyBytes+1))
	if err != nil || len(raw) > MaxBodyBytes || ctx.Err() != nil {
		return wspricing.Catalog{}, false
	}
	asOf := m.opts.Now().UTC().Format(time.RFC3339Nano)
	catalog, err := src.parse(raw, asOf)
	if err != nil {
		return wspricing.Catalog{}, false
	}
	payload, err := canonical(raw)
	if err != nil {
		return wspricing.Catalog{}, false
	}
	if bytes.Equal(payload, state.cache.Payload) {
		state.cache.ETag = resp.Header.Get("ETag")
		return wspricing.Catalog{}, false
	}
	cache := wsmeta.PricingCatalogCache{Payload: payload, ETag: resp.Header.Get("ETag"), AsOf: asOf}
	if ctx.Err() != nil {
		return wspricing.Catalog{}, false
	}
	if src.save != nil {
		if err := src.save(ctx, cache); err != nil {
			return wspricing.Catalog{}, false
		}
	}
	state.cache = cache
	return catalog, true
}

// Canonical JSON makes whitespace and object-key ordering irrelevant to the
// single-row write budget. UseNumber preserves numeric precision in recovery.
func canonical(raw []byte) ([]byte, error) {
	var value any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&value); err != nil {
		return nil, err
	}
	return json.Marshal(value)
}
