package mcp

import (
	"errors"
	"fmt"
	"regexp"
	"regexp/syntax"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type manifestCacheResult struct {
	re  *regexp.Regexp
	err error
}

func manifestCacheReceive[T any](t *testing.T, name string, ch <-chan T) T {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case v := <-ch:
		return v
	case <-ctx.Done():
		t.Fatalf("waiting for %s: %v", name, ctx.Err())
		var zero T
		return zero
	}
}

// No parallel test may replace the process cache. Top-level sequential tests run
// before the package's parallel tests resume, and cleanup restores the original.
func useManifestPatternCache(t *testing.T, cache *manifestPatternCache) {
	t.Helper()
	previous := manifestPatterns
	manifestPatterns = cache
	t.Cleanup(func() { manifestPatterns = previous })
}

func checkManifestPatternAccounting(t *testing.T, cache *manifestPatternCache) {
	t.Helper()
	cache.mu.Lock()
	defer cache.mu.Unlock()
	var total, pending int64
	seen := map[string]bool{}
	for el := cache.order.Front(); el != nil; el = el.Next() {
		entry := el.Value.(*manifestPatternEntry)
		if seen[entry.key] || cache.items[entry.key] != el || entry.re == nil {
			t.Fatalf("inconsistent LRU entry %q", entry.key)
		}
		seen[entry.key] = true
		charge, admitted := manifestPatternCharge(entry.key)
		if !admitted || charge != entry.charge {
			t.Fatalf("entry %q: charge=%d, want %d; admitted=%v", entry.key, entry.charge, charge, admitted)
		}
		total += entry.charge
	}
	for key := range cache.pending {
		charge, admitted := manifestPatternCharge(key)
		if !admitted {
			t.Fatalf("unadmitted pending key %q", key)
		}
		pending += charge
	}
	if len(seen) != len(cache.items) || cache.order.Len() != len(cache.items) ||
		total != cache.total || pending != cache.pendingBytes ||
		total > cache.maxBytes || pending > cache.maxBytes ||
		len(cache.items) > cache.maxEntries || len(cache.pending) > cache.maxEntries {
		t.Fatalf("accounting: items/list/seen=%d/%d/%d total=%d/%d pending=%d/%d entries=%d limits=%d/%d",
			len(cache.items), cache.order.Len(), len(seen), cache.total, total,
			cache.pendingBytes, pending, len(cache.pending), cache.maxEntries, cache.maxBytes)
	}
}

func mustManifestPattern(t *testing.T, cache *manifestPatternCache, pattern string) *regexp.Regexp {
	t.Helper()
	re, err := cache.compile(pattern)
	if err != nil {
		t.Fatal(err)
	}
	return re
}

func TestManifestPatternCacheConcurrentMiss(t *testing.T) {
	cache := newManifestPatternCache(0, 0)
	const pattern = `^(?:[a-z]+)$`
	var compiles atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	var enteredOnce, releaseOnce sync.Once
	cache.compiler = func(s string) (*regexp.Regexp, error) {
		compiles.Add(1)
		enteredOnce.Do(func() { close(entered) })
		<-release
		return regexp.Compile(s)
	}
	const callers = 32
	var wg sync.WaitGroup
	done := make(chan struct{})
	results := make(chan manifestCacheResult, callers)
	started := make(chan struct{}, callers)
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "compile callers joined", done)
	})
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			started <- struct{}{}
			re, err := cache.compile(pattern)
			results <- manifestCacheResult{re, err}
		}()
	}
	go func() { wg.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "first compiler entered", entered)
	for i := 0; i < callers; i++ {
		wstestutil.WaitSignal(t, "caller reached compile boundary", started)
	}
	checkManifestPatternAccounting(t, cache)
	releaseOnce.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "all callers completed", done)
	var first *regexp.Regexp
	for i := 0; i < callers; i++ {
		result := <-results
		if result.err != nil || result.re == nil {
			t.Fatalf("compile result: %+v", result)
		}
		if first == nil {
			first = result.re
		}
		if result.re != first {
			t.Fatalf("concurrent pointer=%p, want %p", result.re, first)
		}
	}
	if compiles.Load() != 1 || mustManifestPattern(t, cache, pattern) != first {
		t.Fatalf("actual compiler calls=%d, want 1", compiles.Load())
	}
	checkManifestPatternAccounting(t, cache)
}

func TestManifestPatternCacheBlockedMissAllowsHit(t *testing.T) {
	cache := newManifestPatternCache(0, 0)
	const hot = `^(?:hot)$`
	const cold = `^(?:cold)$`
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	var compiles atomic.Int32
	cache.compiler = func(s string) (*regexp.Regexp, error) {
		compiles.Add(1)
		if s == cold {
			close(entered)
			<-release
		}
		return regexp.Compile(s)
	}
	hotRE := mustManifestPattern(t, cache, hot)
	coldDone := make(chan manifestCacheResult, 1)
	hitDone := make(chan manifestCacheResult, 1)
	joined := make(chan struct{})
	var wg sync.WaitGroup
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "hit and miss joined", joined)
	})
	wg.Add(2)
	go func() {
		defer wg.Done()
		re, err := cache.compile(cold)
		coldDone <- manifestCacheResult{re, err}
	}()
	go func() {
		defer wg.Done()
		<-entered
		re, err := cache.compile(hot)
		hitDone <- manifestCacheResult{re, err}
	}()
	go func() { wg.Wait(); close(joined) }()
	wstestutil.WaitSignal(t, "cold compiler blocked", entered)
	// This completion is the causal proof: the cold compiler is still gated.
	hit := manifestCacheReceive(t, "unrelated hit before compiler release", hitDone)
	if hit.err != nil || hit.re != hotRE || compiles.Load() != 2 {
		t.Fatalf("hit=%+v hot=%p compiler calls=%d", hit, hotRE, compiles.Load())
	}
	releaseOnce.Do(func() { close(release) })
	if result := manifestCacheReceive(t, "cold result", coldDone); result.err != nil {
		t.Fatal(result.err)
	}
	checkManifestPatternAccounting(t, cache)
}

func TestManifestPatternCachePendingCapacityAndErrors(t *testing.T) {
	for _, mode := range []string{"entries", "bytes"} {
		t.Run(mode, func(t *testing.T) {
			const count = 8
			patterns := make([]string, count)
			for i := range patterns {
				patterns[i] = fmt.Sprintf("^(?:p%02d)$", i)
			}
			charge, admitted := manifestPatternCharge(patterns[0])
			if !admitted {
				t.Fatal("fixture not admitted")
			}
			cache := newManifestPatternCache(2, 0)
			if mode == "bytes" {
				cache = newManifestPatternCache(256, 2*charge)
			}
			entered := make(chan string, count)
			releases := map[string]chan struct{}{}
			for _, pattern := range patterns {
				releases[pattern] = make(chan struct{})
				if got, ok := manifestPatternCharge(pattern); !ok || got != charge {
					t.Fatal("pending fixture charges must be equal")
				}
			}
			abort := make(chan struct{})
			var abortOnce sync.Once
			failure := errors.New("injected admitted compilation failure")
			var failFirst atomic.Bool
			failFirst.Store(true)
			var calls atomic.Int32
			var peak atomic.Int32
			violations := make(chan string, count)
			cache.compiler = func(pattern string) (*regexp.Regexp, error) {
				calls.Add(1)
				cache.mu.Lock()
				n, bytes := len(cache.pending), cache.pendingBytes
				cache.mu.Unlock()
				for old := peak.Load(); int32(n) > old && !peak.CompareAndSwap(old, int32(n)); old = peak.Load() {
				}
				if n > 2 || bytes > 2*charge {
					violations <- fmt.Sprintf("pending=%d bytes=%d", n, bytes)
				}
				entered <- pattern
				select {
				case <-releases[pattern]:
				case <-abort:
				}
				if pattern == patterns[0] && failFirst.Swap(false) {
					return nil, failure
				}
				return regexp.Compile(pattern)
			}
			var wg sync.WaitGroup
			results := make(chan manifestCacheResult, count)
			joined := make(chan struct{})
			t.Cleanup(func() {
				abortOnce.Do(func() { close(abort) })
				wstestutil.WaitSignal(t, "pending workers joined", joined)
			})
			for _, pattern := range patterns {
				wg.Add(1)
				go func(pattern string) {
					defer wg.Done()
					re, err := cache.compile(pattern)
					results <- manifestCacheResult{re, err}
				}(pattern)
			}
			go func() { wg.Wait(); close(joined) }()
			// Hold the initial pair together to prove both capacity reservations.
			active := []string{
				manifestCacheReceive(t, "first pending compile", entered),
				manifestCacheReceive(t, "second pending compile", entered),
			}
			cache.mu.Lock()
			initialPending, initialBytes := len(cache.pending), cache.pendingBytes
			cache.mu.Unlock()
			if active[0] == active[1] || initialPending != 2 || initialBytes != 2*charge || peak.Load() != 2 {
				t.Fatalf("initial compiles=%v pending=%d bytes=%d peak=%d", active, initialPending, initialBytes, peak.Load())
			}
			checkManifestPatternAccounting(t, cache)
			for _, pattern := range active {
				close(releases[pattern])
			}
			// A waiter can follow a newly admitted flight before the other old
			// flight publishes. Release each later entry without assuming waves.
			for i := len(active); i < count; i++ {
				pattern := manifestCacheReceive(t, "next pending compile", entered)
				checkManifestPatternAccounting(t, cache)
				close(releases[pattern])
			}
			wstestutil.WaitSignal(t, "all pending calls finished", joined)
			failures := 0
			for i := 0; i < count; i++ {
				result := <-results
				if errors.Is(result.err, failure) {
					failures++
				} else if result.err != nil || result.re == nil {
					t.Fatalf("unexpected compile result: %+v", result)
				}
			}
			if failures != 1 || calls.Load() != count || peak.Load() != 2 || len(violations) != 0 {
				t.Fatalf("failures=%d calls=%d peak=%d violations=%d", failures, calls.Load(), peak.Load(), len(violations))
			}
			checkManifestPatternAccounting(t, cache)
			cache.mu.Lock()
			pending, bytes := len(cache.pending), cache.pendingBytes
			cache.mu.Unlock()
			if pending != 0 || bytes != 0 {
				t.Fatalf("reservations leaked: %d/%d", pending, bytes)
			}
			// The failed key is retried through the real compiler and can be kept.
			retry := mustManifestPattern(t, cache, patterns[0])
			if !retry.MatchString("p00") || calls.Load() != count+1 {
				t.Fatalf("failed key was cached or not retried: calls=%d", calls.Load())
			}
			checkManifestPatternAccounting(t, cache)
		})
	}
}

func TestManifestPatternCacheLRUEntryLimit(t *testing.T) {
	cache := newManifestPatternCache(0, 0)
	if cache.maxEntries != 256 || cache.maxBytes != 4<<20 {
		t.Fatalf("default limits=%d/%d", cache.maxEntries, cache.maxBytes)
	}
	compiles := 0
	cache.compiler = func(pattern string) (*regexp.Regexp, error) {
		compiles++
		return regexp.Compile(pattern)
	}
	pattern := func(i int) string { return fmt.Sprintf("^(?:item%03d)$", i) }
	refs := make([]*regexp.Regexp, 256)
	for i := range refs {
		refs[i] = mustManifestPattern(t, cache, pattern(i))
		checkManifestPatternAccounting(t, cache)
	}
	if mustManifestPattern(t, cache, pattern(0)) != refs[0] {
		t.Fatal("touch did not retain pointer")
	}
	mustManifestPattern(t, cache, pattern(256))
	checkManifestPatternAccounting(t, cache)
	cache.mu.Lock()
	_, oldestPresent := cache.items[pattern(1)]
	_, touchedPresent := cache.items[pattern(0)]
	entries := len(cache.items)
	cache.mu.Unlock()
	if oldestPresent || !touchedPresent || entries != 256 || compiles != 257 {
		t.Fatalf("LRU: oldest=%v touched=%v entries=%d calls=%d", oldestPresent, touchedPresent, entries, compiles)
	}
	evicted := refs[1]
	recompiled := mustManifestPattern(t, cache, pattern(1))
	if recompiled == evicted || !evicted.MatchString("item001") || evicted.MatchString("xitem001") ||
		!recompiled.MatchString("item001") || compiles != 258 {
		t.Fatalf("evicted ownership/recompile: old=%p new=%p calls=%d", evicted, recompiled, compiles)
	}
	checkManifestPatternAccounting(t, cache)
}

func TestManifestPatternCacheLRUByteLimit(t *testing.T) {
	for _, mode := range []string{"default", "lowered"} {
		t.Run(mode, func(t *testing.T) {
			pattern := func(i int) string { return fmt.Sprintf("^(?:[a-z]{1000}%03d)$", i) }
			charge, admitted := manifestPatternCharge(pattern(0))
			if !admitted {
				t.Fatal("byte fixture not admitted")
			}
			budget := int64(4 << 20)
			if mode == "lowered" {
				budget = 2 * charge
			}
			cache := newManifestPatternCache(256, budget)
			capacity := int(budget / charge)
			if capacity < 2 || capacity >= 256 {
				t.Fatalf("fixture does not isolate byte eviction: capacity=%d", capacity)
			}
			compiles := 0
			cache.compiler = func(pattern string) (*regexp.Regexp, error) {
				compiles++
				return regexp.Compile(pattern)
			}
			refs := make([]*regexp.Regexp, capacity)
			for i := range refs {
				if got, _ := manifestPatternCharge(pattern(i)); got != charge {
					t.Fatal("byte fixture charge changed")
				}
				refs[i] = mustManifestPattern(t, cache, pattern(i))
				checkManifestPatternAccounting(t, cache)
			}
			mustManifestPattern(t, cache, pattern(0)) // make entry 1 the LRU
			mustManifestPattern(t, cache, pattern(capacity))
			checkManifestPatternAccounting(t, cache)
			cache.mu.Lock()
			_, oldestPresent := cache.items[pattern(1)]
			_, touchedPresent := cache.items[pattern(0)]
			entries, total := len(cache.items), cache.total
			cache.mu.Unlock()
			if oldestPresent || !touchedPresent || entries != capacity ||
				total != int64(capacity)*charge || compiles != capacity+1 {
				t.Fatalf("byte eviction: oldest=%v touched=%v entries=%d bytes=%d calls=%d",
					oldestPresent, touchedPresent, entries, total, compiles)
			}
			recompiled := mustManifestPattern(t, cache, pattern(1))
			value := strings.Repeat("a", 1000) + "001"
			if recompiled == refs[1] || !refs[1].MatchString(value) || refs[1].MatchString(value+"x") {
				t.Fatal("eviction invalidated retained pointer or failed to recompile")
			}
			checkManifestPatternAccounting(t, cache)
		})
	}
}

func TestManifestPatternCacheChargeUnits(t *testing.T) {
	for _, tc := range []struct {
		pattern                       string
		instructions, runes, captures int64
	}{
		{`^(?:a)$`, 5, 1, 1},
		{`^(?:[a-z]{2,4})$`, 10, 8, 1},
		{`^(?:(a){0})$`, 5, 0, 2},
		{`^(?:(a))$`, 7, 1, 2},
	} {
		t.Run(tc.pattern, func(t *testing.T) {
			want := 512 + 2*int64(len(tc.pattern)) + 256*tc.instructions + 16*tc.runes + 32*tc.captures
			got, admitted := manifestPatternCharge(tc.pattern)
			if !admitted || got != want {
				t.Fatalf("estimated bytes=%d admitted=%v, want %d", got, admitted, want)
			}
		})
	}
	// A compact counted repeat has few source bytes, but thousands of expanded
	// cost units; its conservative byte charge is a third, separate quantity.
	pattern := `^(?:[ab]{1000})$`
	parsed, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		t.Fatal(err)
	}
	size := manifestPatternExpandedSize(parsed)
	cost := size.instructions + 2 + size.runes
	charge, admitted := manifestPatternCharge(pattern)
	if !admitted || cost != 3004 || charge <= cost || cost <= int64(len(pattern)) {
		t.Fatalf("source bytes=%d expanded=%d retained bytes=%d admitted=%v", len(pattern), cost, charge, admitted)
	}
}

func TestManifestPatternCacheAdmissionBoundaries(t *testing.T) {
	exactLength := "^(?:" + strings.Repeat("a", 16384-6) + ")$"
	// Each [ab] copy costs one instruction plus two rune slots; the anchors,
	// fail, and match add four: 21844*3+4 = 65536.
	exactExpanded := "^(?:" + strings.Repeat("[ab]{1000}", 21) + "[ab]{844})$"
	overExpanded := "^(?:" + strings.Repeat("[ab]{1000}", 21) + "[ab]{845})$"
	for _, tc := range []struct {
		name, pattern, value string
		admitted             bool
	}{
		{"length_equal", exactLength, strings.Repeat("a", 16384-6), true},
		{"length_over", "^(?:" + strings.Repeat("a", 16385-6) + ")$", strings.Repeat("a", 16385-6), false},
		{"expanded_equal", exactExpanded, strings.Repeat("a", 21844), true},
		{"expanded_over", overExpanded, strings.Repeat("a", 21845), false},
		{"invalid", `^(?:[)$`, "", false},
		{"invalid_over_length", exactLength + "[", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			charge, admitted := manifestPatternCharge(tc.pattern)
			if admitted != tc.admitted {
				t.Fatalf("admitted=%v, want %v; length=%d charge=%d", admitted, tc.admitted, len(tc.pattern), charge)
			}
			cache := newManifestPatternCache(256, 64<<20) // isolate per-pattern admission from byte budget
			calls := 0
			cache.compiler = func(pattern string) (*regexp.Regexp, error) {
				calls++
				return regexp.Compile(pattern)
			}
			want, wantErr := regexp.Compile(tc.pattern)
			var first *regexp.Regexp
			for i := 0; i < 2; i++ {
				got, err := cache.compile(tc.pattern)
				if wantErr != nil {
					if got != nil || err == nil || err.Error() != wantErr.Error() {
						t.Fatal("invalid pattern did not preserve the exact regexp.Compile error")
					}
				} else {
					if err != nil || got.String() != want.String() {
						t.Fatalf("valid bypass failed: %v", err)
					}
					for _, value := range []string{tc.value, "x" + tc.value, tc.value + "x", ""} {
						if got.MatchString(value) != want.MatchString(value) {
							t.Fatalf("matching differs for value of length %d", len(value))
						}
					}
					if i == 0 {
						first = got
					} else if (got == first) != admitted {
						t.Fatalf("pointer reuse=%v admitted=%v", got == first, admitted)
					}
				}
				checkManifestPatternAccounting(t, cache)
			}
			wantCalls := 2
			if admitted {
				wantCalls = 1
			}
			if calls != wantCalls {
				t.Fatalf("compiler calls=%d, want %d", calls, wantCalls)
			}
			cache.mu.Lock()
			entries := len(cache.items)
			cache.mu.Unlock()
			if (!admitted && entries != 0) || (admitted && entries != 1) {
				t.Fatalf("retained entries=%d admitted=%v", entries, admitted)
			}
		})
	}
}
