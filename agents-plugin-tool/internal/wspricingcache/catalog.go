// Package wspricingcache owns background catalog refresh and SQLite recovery.
// Projections consume only its immutable, atomically published RAM snapshot.
package wspricingcache

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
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
type Options struct {
	Store    Store
	HTTP     HTTPClient
	Now      func() time.Time
	NewTimer func(time.Duration) Timer
	Timeout  time.Duration
}

// Manager's active catalog is immutable and safe for concurrent readers.
// Cache and scheduling state belong exclusively to its single Run goroutine.
type Manager struct {
	active atomic.Pointer[wspricing.Catalog]
	opts   Options
	cache  wsmeta.PricingCatalogCache
	next   time.Time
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
	m := &Manager{opts: opts, next: opts.Now()}
	builtin := wspricing.Builtin()
	m.active.Store(&builtin)
	if opts.Store != nil {
		if c, found, err := opts.Store.LoadPricingCatalog(ctx); err == nil && found && len(c.Payload) <= MaxBodyBytes {
			if catalog, err := wspricing.ParseModelsDev(c.Payload, c.AsOf); err == nil {
				if payload, err := canonical(c.Payload); err == nil {
					c.Payload = payload
					m.cache = c
					m.active.Store(&catalog)
					// asOf is the first validated fetch, not the last check. A cache
					// older than 24h therefore gets an immediate conditional request.
					asOf, _ := time.Parse(time.RFC3339, c.AsOf)
					m.next = asOf.Add(RefreshInterval)
					if latest := opts.Now().Add(RefreshInterval); m.next.After(latest) {
						m.next = latest
					}
				}
			}
		}
	}
	return m
}

// Catalog performs zero file operations and zero network waits, including
// while a refresh or SQLite write is blocked. A returned snapshot never changes.
func (m *Manager) Catalog() wspricing.Catalog { return *m.active.Load() }

// Run is called once by the owner, which joins it before closing the store.
// Every attempt, successful or not, schedules the next check 24h later. A 304
// or equal canonical payload changes neither persistence nor original asOf.
func (m *Manager) Run(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		delay := m.next.Sub(m.opts.Now())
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
		m.refresh(ctx)
		m.next = m.opts.Now().Add(RefreshInterval)
	}
}

func (m *Manager) refresh(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, m.opts.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, catalogURL, nil)
	if err != nil {
		return
	}
	if m.cache.ETag != "" {
		req.Header.Set("If-None-Match", m.cache.ETag)
	}
	resp, err := m.opts.HTTP.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified {
		if etag := resp.Header.Get("ETag"); etag != "" {
			m.cache.ETag = etag
		}
		return
	}
	if resp.StatusCode != http.StatusOK || resp.ContentLength > MaxBodyBytes {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxBodyBytes+1))
	if err != nil || len(raw) > MaxBodyBytes || ctx.Err() != nil {
		return
	}
	asOf := m.opts.Now().UTC().Format(time.RFC3339Nano)
	catalog, err := wspricing.ParseModelsDev(raw, asOf)
	if err != nil {
		return
	}
	payload, err := canonical(raw)
	if err != nil {
		return
	}
	if bytes.Equal(payload, m.cache.Payload) {
		m.cache.ETag = resp.Header.Get("ETag")
		return
	}
	cache := wsmeta.PricingCatalogCache{Payload: payload, ETag: resp.Header.Get("ETag"), AsOf: asOf}
	if ctx.Err() != nil {
		return
	}
	if m.opts.Store != nil {
		if err := m.opts.Store.SavePricingCatalog(ctx, cache); err != nil {
			return
		}
	}
	m.cache = cache
	m.active.Store(&catalog)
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
