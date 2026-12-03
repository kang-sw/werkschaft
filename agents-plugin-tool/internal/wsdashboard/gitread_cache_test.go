package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type gitJoinedContext struct {
	context.Context
	joined chan struct{}
}

func (c gitJoinedContext) Done() <-chan struct{} {
	close(c.joined)
	return c.Context.Done()
}

func TestGitReadCacheCoalescesAndCancelsWaiter(t *testing.T) {
	for _, endpoint := range []string{"status", "log:0"} {
		t.Run(endpoint, func(t *testing.T) {
			var c gitReadCache
			var calls atomic.Int32
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			defer unblock()
			read := func() (any, error) {
				calls.Add(1)
				close(entered)
				<-release
				return endpoint, nil
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			first := make(chan struct{})
			go func() {
				defer close(first)
				_, err := c.get(ctx, "/repo\x00"+endpoint, read)
				if !errors.Is(err, context.Canceled) {
					t.Errorf("cancelled waiter: %v", err)
				}
			}()
			wstestutil.WaitSignal(t, "read entered", entered)
			cancel()
			wstestutil.WaitSignal(t, "cancelled waiter returned", first)
			// Join through the same entry while the detached reader remains blocked.
			c.mu.Lock()
			e := c.entries["/repo\x00"+endpoint]
			c.mu.Unlock()
			if e == nil {
				t.Fatal("cancel removed active read")
			}
			const waiters = 12
			var wg sync.WaitGroup
			joined := make([]chan struct{}, waiters)
			for i := 0; i < waiters; i++ {
				wg.Add(1)
				joined[i] = make(chan struct{})
				ctx := gitJoinedContext{context.Background(), joined[i]}
				go func() {
					defer wg.Done()
					v, err := c.get(ctx, "/repo\x00"+endpoint, read)
					if err != nil || v != endpoint {
						t.Errorf("sibling: %v %v", v, err)
					}
				}()
			}
			for _, ch := range joined {
				wstestutil.WaitSignal(t, "sibling joined active read", ch)
			}
			unblock()
			wg.Wait()
			for i := 0; i < 3; i++ {
				if _, err := c.get(context.Background(), "/repo\x00"+endpoint, read); err != nil {
					t.Fatal(err)
				}
			}
			if calls.Load() != 1 {
				t.Fatalf("executions = %d", calls.Load())
			}
			c.invalidate("/repo")
			n := func() (any, error) { calls.Add(1); return endpoint, nil }
			c.get(context.Background(), "/repo\x00"+endpoint, n)
			if calls.Load() != 2 {
				t.Fatal("refresh did not invalidate")
			}
			c.mu.Lock()
			c.entries["/repo\x00"+endpoint].expires = time.Now().Add(-time.Second)
			c.mu.Unlock()
			c.get(context.Background(), "/repo\x00"+endpoint, n)
			if calls.Load() != 3 {
				t.Fatal("expired result reused")
			}
		})
	}
}

func TestGitReadCacheBounded(t *testing.T) {
	var c gitReadCache
	for i := 0; i < gitReadCacheMax*2; i++ {
		if _, err := c.get(context.Background(), fmt.Sprint(i), func() (any, error) { return i, nil }); err != nil {
			t.Fatal(err)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) > gitReadCacheMax {
		t.Fatalf("entries = %d", len(c.entries))
	}
}

// Seed an active read at the execution boundary, then prove HTTP callers join
// it and reuse the resulting TTL entry without invoking real git.
func TestGitHTTPReadsShareCache(t *testing.T) {
	f := startPageFixture(t)
	for _, endpoint := range []string{"status", "log"} {
		t.Run(endpoint, func(t *testing.T) {
			key := gitKey(f.project) + "\x00" + endpoint
			var value any = GitChanges{Branch: "fixture"}
			handler := f.d.handleGitStatus
			if endpoint == "log" {
				key += ":0"
				value = GitLog{Head: "fixture"}
				handler = f.d.handleGitLog
			}
			entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			defer unblock()
			go func() {
				defer close(finished)
				f.d.gitReads.get(context.Background(), key, func() (any, error) { close(entered); <-release; return value, nil })
			}()
			wstestutil.WaitSignal(t, "shared execution entered", entered)
			var wg sync.WaitGroup
			joins := make([]chan struct{}, 8)
			for i := range joins {
				joins[i] = make(chan struct{})
				ctx := gitJoinedContext{context.Background(), joins[i]}
				wg.Add(1)
				go func() {
					defer wg.Done()
					req := httptest.NewRequest(http.MethodGet, "/s/livesession/git/"+endpoint, nil).WithContext(ctx)
					rec := httptest.NewRecorder()
					handler(rec, req, "livesession")
					if rec.Code != http.StatusOK {
						t.Errorf("HTTP %s: %d", endpoint, rec.Code)
					}
				}()
			}
			for _, ch := range joins {
				wstestutil.WaitSignal(t, "HTTP waiter joined", ch)
			}
			unblock()
			wg.Wait()
			wstestutil.WaitSignal(t, "shared execution finished", finished)
			rec := httptest.NewRecorder()
			handler(rec, httptest.NewRequest(http.MethodGet, "/s/livesession/git/"+endpoint, nil), "livesession")
			if rec.Code != http.StatusOK {
				t.Fatalf("cached HTTP: %d", rec.Code)
			}
		})
	}
}
