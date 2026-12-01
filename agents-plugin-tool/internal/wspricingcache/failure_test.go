package wspricingcache_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspricing"
	"github.com/kang-sw/devenv/internal/wspricingcache"
)

func TestRefreshFailureRetainsLastValidWithoutWrites(t *testing.T) {
	for _, tc := range []struct {
		name    string
		http    httpFunc
		saveErr error
	}{
		{name: "offline", http: func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") }},
		{name: "status", http: func(*http.Request) (*http.Response, error) { return response(503, "", ""), nil }},
		{name: "malformed", http: func(*http.Request) (*http.Response, error) { return response(200, `{"openai":`, "bad"), nil }},
		{name: "schema", http: func(*http.Request) (*http.Response, error) {
			return response(200, `{"openai":{"models":[]}}`, "bad"), nil
		}},
		{name: "negative", http: func(*http.Request) (*http.Response, error) { return response(200, payload(-1), "bad"), nil }},
		{name: "null", http: func(*http.Request) (*http.Response, error) {
			return response(200, `{"openai":{"models":{"gpt-5":{"cost":{"input":null}}}}}`, "bad"), nil
		}},
		{name: "persistence", saveErr: errors.New("disk unavailable"), http: func(*http.Request) (*http.Response, error) { return response(200, payload(9), "changed"), nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newClock()
			c.now = c.now.Add(25 * time.Hour)
			store := &memoryStore{found: true, cache: wsmeta.PricingCatalogCache{Payload: []byte(payload(7)), ETag: "cached", AsOf: initialAsOf}, saveErr: tc.saveErr}
			m := wspricingcache.New(context.Background(), wspricingcache.Options{Store: store, HTTP: tc.http, Now: c.Now, NewTimer: c.NewTimer})
			run(t, m)
			c.next(t, 24*time.Hour)
			cost(t, m.Catalog(), 7)
			if m.Catalog().Metadata().AsOf != initialAsOf {
				t.Fatal("failure changed asOf")
			}
			if loads, writes := store.counts(); loads != 1 || writes != 0 {
				t.Fatalf("loads=%d writes=%d", loads, writes)
			}
		})
	}
}

func TestFallbackWithMissingInvalidOrUnreadableCache(t *testing.T) {
	for _, store := range []*memoryStore{
		{},
		{loadErr: errors.New("unavailable")},
		{found: true, cache: wsmeta.PricingCatalogCache{Payload: []byte(`{}`), AsOf: initialAsOf, ETag: "invalid"}},
		{found: true, cache: wsmeta.PricingCatalogCache{Payload: []byte(payload(7)), AsOf: "invalid", ETag: "invalid"}},
	} {
		c := newClock()
		var requests atomic.Int32
		m := wspricingcache.New(context.Background(), wspricingcache.Options{Store: store, Now: c.Now, NewTimer: c.NewTimer, HTTP: httpFunc(func(r *http.Request) (*http.Response, error) {
			requests.Add(1)
			if r.Header.Get("If-None-Match") != "" {
				t.Error("invalid cache ETag was reused")
			}
			return nil, errors.New("offline")
		})})
		run(t, m)
		c.next(t, 24*time.Hour)
		if m.Catalog().Metadata() != wspricing.Builtin().Metadata() {
			t.Fatal("offline startup lost fallback")
		}
		if requests.Load() != 1 {
			t.Fatal("expected best-effort startup attempt")
		}
		if loads, writes := store.counts(); loads != 1 || writes != 0 {
			t.Fatalf("loads=%d writes=%d", loads, writes)
		}
	}
}

func TestTimeoutAndCancellationKeepCatalogReadsInRAM(t *testing.T) {
	for _, cancelRequest := range []bool{false, true} {
		t.Run(map[bool]string{false: "timeout", true: "shutdown"}[cancelRequest], func(t *testing.T) {
			c := newClock()
			store := &memoryStore{}
			started := make(chan struct{})
			observed := make(chan error, 1)
			client := httpFunc(func(r *http.Request) (*http.Response, error) {
				deadline, ok := r.Context().Deadline()
				if !ok || time.Until(deadline) > wspricingcache.RequestTimeout {
					t.Error("unbounded request")
				}
				close(started)
				<-r.Context().Done()
				observed <- r.Context().Err()
				return nil, r.Context().Err()
			})
			timeout := 50 * time.Millisecond
			if cancelRequest {
				timeout = time.Hour
			} // must clamp to the production bound
			m := wspricingcache.New(context.Background(), wspricingcache.Options{Store: store, HTTP: client, Now: c.Now, NewTimer: c.NewTimer, Timeout: timeout})
			cancel, done := run(t, m)
			await(t, started)
			// Hundreds of projections can finish while HTTP is still waiting.
			for i := 0; i < 1000; i++ {
				if m.Catalog().Metadata() != wspricing.Builtin().Metadata() {
					t.Fatal("unvalidated catalog")
				}
			}
			if loads, writes := store.counts(); loads != 1 || writes != 0 {
				t.Fatalf("RAM reads did I/O: %d/%d", loads, writes)
			}
			if cancelRequest {
				cancel()
				await(t, done)
			} else {
				c.next(t, 24*time.Hour)
			}
			select {
			case err := <-observed:
				want := context.DeadlineExceeded
				if cancelRequest {
					want = context.Canceled
				}
				if !errors.Is(err, want) {
					t.Fatalf("request ended with %v, want %v", err, want)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("HTTP context not cancelled")
			}
		})
	}
}

func TestCancellationStopsScheduledRefresh(t *testing.T) {
	c := newClock()
	store := &memoryStore{found: true, cache: wsmeta.PricingCatalogCache{Payload: []byte(payload(7)), AsOf: initialAsOf}}
	var requests atomic.Int32
	m := wspricingcache.New(context.Background(), wspricingcache.Options{Store: store, Now: c.Now, NewTimer: c.NewTimer, HTTP: httpFunc(func(*http.Request) (*http.Response, error) { requests.Add(1); return nil, errors.New("unexpected") })})
	cancel, done := run(t, m)
	timer := c.next(t, 24*time.Hour)
	cancel()
	await(t, done)
	if !timer.stopped.Load() || requests.Load() != 0 {
		t.Fatal("shutdown left timer/network active")
	}
}

type countingReader struct{ remaining, read int64 }

func (r *countingReader) Read(p []byte) (int, error) {
	if r.remaining == 0 {
		return 0, io.EOF
	}
	n := int64(len(p))
	if n > r.remaining {
		n = r.remaining
	}
	for i := range p[:int(n)] {
		p[i] = ' '
	}
	r.remaining -= n
	r.read += n
	return int(n), nil
}

func TestResponseBodyBoundAndLargeValidCatalog(t *testing.T) {
	t.Run("larger than 4MiB is accepted", func(t *testing.T) {
		c := newClock()
		store := &memoryStore{}
		body := strings.TrimSuffix(payload(7), "}") + `,"reseller":{"padding":"` + strings.Repeat("x", 5<<20) + `"}}`
		m := wspricingcache.New(context.Background(), wspricingcache.Options{Store: store, Now: c.Now, NewTimer: c.NewTimer, HTTP: httpFunc(func(*http.Request) (*http.Response, error) { return response(200, body, "large"), nil })})
		run(t, m)
		c.next(t, 24*time.Hour)
		cost(t, m.Catalog(), 7)
		if _, writes := store.counts(); writes != 1 {
			t.Fatal("valid large response not saved")
		}
	})
	for _, knownLength := range []bool{false, true} {
		t.Run(map[bool]string{false: "stream limited", true: "content length refused"}[knownLength], func(t *testing.T) {
			c := newClock()
			store := &memoryStore{}
			reader := &countingReader{remaining: wspricingcache.MaxBodyBytes + 1000}
			m := wspricingcache.New(context.Background(), wspricingcache.Options{Store: store, Now: c.Now, NewTimer: c.NewTimer, HTTP: httpFunc(func(*http.Request) (*http.Response, error) {
				res := response(200, "", "")
				res.Body = io.NopCloser(reader)
				if knownLength {
					res.ContentLength = reader.remaining
				}
				return res, nil
			})})
			run(t, m)
			c.next(t, 24*time.Hour)
			want := int64(wspricingcache.MaxBodyBytes + 1)
			if knownLength {
				want = 0
			}
			if reader.read != want {
				t.Fatalf("read %d bytes, want %d", reader.read, want)
			}
			if _, writes := store.counts(); writes != 0 {
				t.Fatal("oversized response persisted")
			}
			if m.Catalog().Metadata() != wspricing.Builtin().Metadata() {
				t.Fatal("oversized response replaced fallback")
			}
		})
	}
}
