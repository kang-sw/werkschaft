package wscompact

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestFoldWindowDefaultsAndKeys(t *testing.T) {
	for key, want := range map[WindowKey]int{
		{Harness: "claude", Model: "haiku"}:                   200_000,
		{Harness: "agy", Model: "gemini-flash"}:               200_000,
		{Harness: "codex", Model: "mini"}:                     128_000,
		{Harness: "werk", Provider: "openai", Model: "small"}: 128_000,
		{Harness: "pi-rpc"}:                                   128_000,
		{}:                                                    128_000,
	} {
		if got := DefaultFoldWindow(key); got != want {
			t.Errorf("default for %+v = %d, want %d", key, got, want)
		}
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var cache WindowCache
	key := WindowKey{Harness: "werk", Provider: "local/a", Model: "small"}
	cache.Observe(WindowKey{Harness: " werk ", Provider: "local/a ", Model: " small"}, 1_000_000)
	if got := cache.Resolve(ctx, key, nil); got != 1_000_000 {
		t.Fatalf("native window = %d", got)
	}
	cache.Observe(key, 1_048_576)
	cache.Observe(key, math.MaxInt64)
	if got := cache.Resolve(ctx, key, nil); got != 1_048_576 {
		t.Fatalf("latest valid window = %d", got)
	}
	cache.Tighten(key, 65_536)
	cache.Observe(key, 1_000_000)
	cache.Tighten(key, 96_000)
	if got := cache.Resolve(ctx, key, nil); got != 65_536 {
		t.Fatalf("loosened overflow bound to %d", got)
	}
	for _, other := range []WindowKey{
		{Harness: "pi", Provider: key.Provider, Model: key.Model},
		{Harness: key.Harness, Provider: "local/b", Model: key.Model},
		{Harness: key.Harness, Provider: key.Provider, Model: "other"},
	} {
		if got := cache.Resolve(ctx, other, nil); got != 128_000 {
			t.Fatalf("window leaked to %+v: %d", other, got)
		}
	}
	var fresh WindowCache
	fresh.Tighten(key, 82_000)
	if got := fresh.Resolve(ctx, key, nil); got != 82_000 {
		t.Fatalf("tightened cold default = %d", got)
	}
}

func TestFoldWindowResolution(t *testing.T) {
	t.Parallel()
	var cache WindowCache
	key := WindowKey{Harness: "agy", Model: "small"}
	check := func(observed, effective int, source string) {
		t.Helper()
		want := WindowResolution{Observed: observed, Effective: effective, Source: source}
		if got := cache.ResolveWindow(context.Background(), key, nil); got != want {
			t.Fatalf("window resolution = %+v, want %+v", got, want)
		}
	}
	check(0, 200_000, "fallback")
	cache.Tighten(key, 120_000)
	check(0, 120_000, "overflow")
	cache.Observe(key, 1_048_576)
	cache.Observe(key, math.MaxInt64)
	check(1_048_576, 120_000, "overflow")
	cache.Observe(key, 80_000)
	check(80_000, 80_000, "observed")
}

func TestFoldWindowProbeOnce(t *testing.T) {
	for _, tc := range []struct {
		name   string
		window int64
		err    error
		want   int
	}{
		{"zero", 0, nil, 128_000},
		{"error", 88_000, errors.New("metadata unavailable"), 128_000},
		{"negative", -1, nil, 128_000},
		{"overflow", math.MaxInt64, nil, 128_000},
		{"native", 1_000_000, nil, 1_000_000},
		{"huge", math.MaxInt32, nil, math.MaxInt32},
		{"smaller", 32_768, nil, 32_768},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			var cache WindowCache
			key := WindowKey{Harness: "codex", Model: "small"}
			cache.Observe(key, 0)
			if got := cache.Resolve(ctx, key, nil); got != 128_000 {
				t.Fatalf("cold read = %d", got)
			}
			var calls atomic.Int32
			probe := func(context.Context) (int64, error) {
				calls.Add(1)
				return tc.window, tc.err
			}
			for range 3 {
				if got := cache.Resolve(ctx, key, probe); got != tc.want {
					t.Fatalf("Resolve = %d, want %d", got, tc.want)
				}
			}
			cache.Observe(key, 30_000)
			if got := cache.Resolve(ctx, key, probe); got != 30_000 || calls.Load() != 1 {
				t.Fatalf("window after live observation = %d, probe calls = %d", got, calls.Load())
			}
		})
	}
}

// Done is read on entry to Resolve's wait select. Expiring the embedded
// context simulates a deadline without testing goroutine scheduling speed.
type foldWaitContext struct {
	context.Context
	waiting chan struct{}
	once    sync.Once
}

func (c *foldWaitContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

func (c *foldWaitContext) Err() error {
	if c.Context.Err() != nil {
		return context.DeadlineExceeded
	}
	return nil
}

func TestFoldWindowJoinsAndDeadline(t *testing.T) {
	for _, tc := range []struct {
		name   string
		expire bool
		want   int
	}{
		{"shared result", false, 96_000},
		{"tighten during probe", false, 64_000},
		{"deadline while probe blocked", true, 128_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cache WindowCache
			key := WindowKey{Harness: "codex", Model: "small"}
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			owner, expire := context.WithCancel(ctx)
			defer expire()
			entered, release, returned := make(chan struct{}), make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			var calls atomic.Int32
			probe := func(context.Context) (int64, error) {
				if calls.Add(1) != 1 {
					return 0, errors.New("duplicate probe")
				}
				close(entered)
				<-release
				close(returned)
				return 96_000, nil
			}
			leaderDone, joinDone := make(chan struct{}), make(chan struct{})
			var first, second int
			go func() {
				defer close(leaderDone)
				first = cache.Resolve(&foldWaitContext{Context: owner, waiting: make(chan struct{})}, key, probe)
			}()
			wstestutil.WaitSignal(t, "cold probe started", entered)
			join := &foldWaitContext{Context: ctx, waiting: make(chan struct{})}
			go func() {
				defer close(joinDone)
				second = cache.Resolve(join, key, probe)
			}()
			wstestutil.WaitSignal(t, "second caller joined the running probe", join.waiting)
			if tc.expire {
				expire()
			} else {
				if tc.want == 64_000 {
					cache.Tighten(key, 64_000)
				}
				unblock()
			}
			wstestutil.WaitSignal(t, "owner returned", leaderDone)
			wstestutil.WaitSignal(t, "joiner returned", joinDone)
			unblock()
			wstestutil.WaitSignal(t, "probe returned", returned)
			if got := cache.Resolve(ctx, key, probe); got != tc.want || first != tc.want || second != tc.want || calls.Load() != 1 {
				t.Fatalf("owner=%d joiner=%d cached=%d want=%d probes=%d", first, second, got, tc.want, calls.Load())
			}
		})
	}
}

func TestFoldWindowBoundedAdmission(t *testing.T) {
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var cache WindowCache
	var calls atomic.Int32
	probe := func(context.Context) (int64, error) { calls.Add(1); return 32_000, nil }
	large := WindowKey{Harness: "pi", Model: strings.Repeat("x", maxWindowKeyBytes)}
	cache.Observe(large, 64_000)
	cache.Tighten(large, 32_000)
	if got := cache.Resolve(ctx, large, probe); got != 128_000 || len(cache.entries) != 0 || calls.Load() != 0 {
		t.Fatalf("oversize key admitted: got %d, entries %d, calls %d", got, len(cache.entries), calls.Load())
	}
	first := WindowKey{Harness: "pi", Model: "initial"}
	if got := cache.Resolve(ctx, first, probe); got != 32_000 {
		t.Fatalf("initial window = %d", got)
	}
	for i := 1; i < maxWindowEntries; i++ {
		cache.Observe(WindowKey{Harness: "pi", Model: fmt.Sprint(i)}, 65_536)
	}
	excess := WindowKey{Harness: "pi", Model: "overflow"}
	cache.Observe(excess, 65_536)
	cache.Tighten(excess, 50_000)
	if got := cache.Resolve(ctx, excess, probe); got != 128_000 || len(cache.entries) != maxWindowEntries {
		t.Fatalf("full cache window = %d, retained %d entries", got, len(cache.entries))
	}
	if got := cache.Resolve(ctx, first, probe); got != 32_000 || calls.Load() != 1 {
		t.Fatalf("original key evicted or re-probed: got %d, calls %d", got, calls.Load())
	}
}
