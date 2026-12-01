package wspricingcache_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspricing"
	"github.com/kang-sw/devenv/internal/wspricingcache"
)

const initialAsOf = "2026-12-01T00:00:00Z"

func payload(rate int) string {
	return fmt.Sprintf(`{"openai":{"models":{"gpt-5":{"cost":{"input":%d,"output":10}}}}}`, rate)
}

type memoryStore struct {
	mu               sync.Mutex
	cache            wsmeta.PricingCatalogCache
	found            bool
	loads, writes    int
	loadErr, saveErr error
}

func (s *memoryStore) LoadPricingCatalog(context.Context) (wsmeta.PricingCatalogCache, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loads++
	c := s.cache
	c.Payload = append([]byte(nil), c.Payload...)
	return c, s.found, s.loadErr
}
func (s *memoryStore) SavePricingCatalog(_ context.Context, c wsmeta.PricingCatalogCache) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveErr != nil {
		return s.saveErr
	}
	s.writes++
	c.Payload = append([]byte(nil), c.Payload...)
	s.cache, s.found = c, true
	return nil
}
func (s *memoryStore) counts() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loads, s.writes
}

type httpFunc func(*http.Request) (*http.Response, error)

func (f httpFunc) Do(r *http.Request) (*http.Response, error) { return f(r) }
func response(status int, body, etag string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{"Etag": []string{etag}}}
}

type manualTimer struct {
	delay   time.Duration
	tick    chan time.Time
	stopped atomic.Bool
}

func (t *manualTimer) C() <-chan time.Time { return t.tick }
func (t *manualTimer) Stop() bool          { return !t.stopped.Swap(true) }

type clock struct {
	mu     sync.Mutex
	now    time.Time
	timers chan *manualTimer
}

func newClock() *clock {
	now, _ := time.Parse(time.RFC3339, initialAsOf)
	return &clock{now: now, timers: make(chan *manualTimer, 16)}
}
func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *clock) NewTimer(d time.Duration) wspricingcache.Timer {
	timer := &manualTimer{delay: d, tick: make(chan time.Time, 1)}
	c.timers <- timer
	return timer
}
func (c *clock) advance(d time.Duration, timer *manualTimer) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	now := c.now
	c.mu.Unlock()
	timer.tick <- now
}
func (c *clock) next(t *testing.T, want time.Duration) *manualTimer {
	t.Helper()
	select {
	case timer := <-c.timers:
		if timer.delay != want {
			t.Fatalf("next refresh in %v, want %v", timer.delay, want)
		}
		return timer
	case <-time.After(3 * time.Second):
		t.Fatal("refresh did not reach its next timer")
		return nil
	}
}

func run(t *testing.T, m *wspricingcache.Manager) (context.CancelFunc, <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); m.Run(ctx) }()
	t.Cleanup(func() { cancel(); await(t, done) })
	return cancel, done
}
func await(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("catalog loop did not terminate")
	}
}
func cost(t *testing.T, c wspricing.Catalog, want float64) {
	t.Helper()
	got := c.Estimate("gpt-5", wspricing.Tokens{Input: 1_000_000})
	if got.PricedUSD != want || !got.Matched {
		t.Fatalf("estimate = %+v, want %v USD", got, want)
	}
}

func TestDailyRefreshETagUnchangedAsOfAndImmutableSnapshot(t *testing.T) {
	c := newClock()
	store := &memoryStore{}
	var requests atomic.Int32
	client := httpFunc(func(r *http.Request) (*http.Response, error) {
		n := requests.Add(1)
		wantTag := ""
		if n > 1 {
			wantTag = `"first"`
		}
		if r.URL.String() != "https://models.dev/api.json" || r.Header.Get("If-None-Match") != wantTag {
			t.Errorf("request %d: %s, ETag %q, want %q", n, r.URL, r.Header.Get("If-None-Match"), wantTag)
		}
		switch n {
		case 1:
			return response(200, payload(7), `"first"`), nil
		case 2:
			return response(304, "", `"first"`), nil
		case 3:
			return response(200, ` { "openai": {"models":{"gpt-5":{"cost":{"output":10,"input":7}}}} } `, `"first"`), nil
		default:
			return response(200, payload(9), `"second"`), nil
		}
	})
	m := wspricingcache.New(context.Background(), wspricingcache.Options{Store: store, HTTP: client, Now: c.Now, NewTimer: c.NewTimer})
	if m.Catalog().Metadata() != wspricing.Builtin().Metadata() || requests.Load() != 0 {
		t.Fatal("startup must use fallback without fetching")
	}
	run(t, m)
	timer := c.next(t, 24*time.Hour)
	old := m.Catalog()
	cost(t, old, 7)
	for i := 0; i < 2; i++ {
		// Wake one hour early: no second request or write is allowed yet.
		c.advance(time.Hour, timer)
		timer = c.next(t, 23*time.Hour)
		if requests.Load() != int32(i+1) {
			t.Fatal("refresh before 24h")
		}
		c.advance(23*time.Hour, timer)
		timer = c.next(t, 24*time.Hour)
		if m.Catalog().Metadata().AsOf != initialAsOf {
			t.Fatal("unchanged response moved asOf")
		}
		if loads, writes := store.counts(); loads != 1 || writes != 1 {
			t.Fatalf("loads=%d writes=%d, want 1/1", loads, writes)
		}
	}
	c.advance(24*time.Hour, timer)
	c.next(t, 24*time.Hour)
	cost(t, m.Catalog(), 9)
	cost(t, old, 7)
	if loads, writes := store.counts(); loads != 1 || writes != 2 {
		t.Fatalf("loads=%d writes=%d, want 1/2", loads, writes)
	}
	if m.Catalog().Metadata().AsOf != c.Now().Format(time.RFC3339) {
		t.Fatal("changed payload did not receive fresh asOf")
	}
}

func TestCacheRestartUsesPayloadAgeRatherThanLastCheck(t *testing.T) {
	for _, age := range []time.Duration{6 * time.Hour, 25 * time.Hour} {
		t.Run(age.String(), func(t *testing.T) {
			c := newClock()
			c.now = c.now.Add(age)
			store := &memoryStore{found: true, cache: wsmeta.PricingCatalogCache{Payload: []byte(payload(7)), ETag: `"cached"`, AsOf: initialAsOf}}
			var requests atomic.Int32
			opts := wspricingcache.Options{Store: store, Now: c.Now, NewTimer: c.NewTimer, HTTP: httpFunc(func(r *http.Request) (*http.Response, error) {
				requests.Add(1)
				if r.Header.Get("If-None-Match") != `"cached"` {
					t.Error("cache ETag missing")
				}
				return response(304, "", ""), nil
			})}
			m := wspricingcache.New(context.Background(), opts)
			cost(t, m.Catalog(), 7)
			cancel, done := run(t, m)
			if age < 24*time.Hour {
				timer := c.next(t, 24*time.Hour-age)
				if requests.Load() != 0 {
					t.Fatal("fresh cache fetched before due")
				}
				c.advance(timer.delay, timer)
			}
			c.next(t, 24*time.Hour)
			if requests.Load() != 1 {
				t.Fatal("expected one conditional request")
			}
			cancel()
			await(t, done)
			// A 304 saved no last-check time. At the same clock a restart is stale
			// again and immediately sends one conditional request.
			restarted := wspricingcache.New(context.Background(), opts)
			run(t, restarted)
			c.next(t, 24*time.Hour)
			if requests.Load() != 2 {
				t.Fatal("stale restart did not fetch immediately")
			}
			if loads, writes := store.counts(); loads != 2 || writes != 0 {
				t.Fatalf("loads=%d writes=%d", loads, writes)
			}
			if restarted.Catalog().Metadata().AsOf != initialAsOf {
				t.Fatal("304 restart changed original asOf")
			}
		})
	}
}
