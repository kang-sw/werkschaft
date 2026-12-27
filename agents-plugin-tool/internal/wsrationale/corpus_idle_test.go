package wsrationale

import (
	"maps"
	"slices"
	"testing"
	"time"
)

// idleClock stands in for CorpusCache.afterFunc. Time moves only through
// advance, on the test goroutine.
type idleClock struct {
	now    time.Duration
	timers []*idleTimer // every arming, in order
}

type idleTimer struct {
	d, deadline    time.Duration
	fn             func()
	stopped, fired bool
}

func (t *idleTimer) Stop() bool {
	active := !t.stopped && !t.fired
	t.stopped = true
	return active
}

// advance moves the clock by d and runs every armed timer that came due.
func (k *idleClock) advance(d time.Duration) {
	k.now += d
	for _, timer := range k.timers {
		if !timer.stopped && !timer.fired && timer.deadline <= k.now {
			timer.fired = true
			timer.fn()
		}
	}
}

// armed counts the timers that can still fire.
func (k *idleClock) armed() int {
	n := 0
	for _, timer := range k.timers {
		if !timer.stopped && !timer.fired {
			n++
		}
	}
	return n
}

func (k *idleClock) last() *idleTimer { return k.timers[len(k.timers)-1] }

func idleCache(t *testing.T, limits CorpusCacheLimits) (*CorpusCache, *idleClock) {
	c, clock := NewCorpusCache(limits), &idleClock{}
	c.afterFunc = func(d time.Duration, f func()) interface{ Stop() bool } {
		timer := &idleTimer{d: d, deadline: clock.now + d, fn: f}
		clock.timers = append(clock.timers, timer)
		return timer
	}
	t.Cleanup(c.Clear)
	return c, clock
}

func idleKey(root string) corpusCacheKey { return corpusCacheKey{root: root} }

// idlePut stores a fresh entry and returns the timer armed for it.
func idlePut(c *CorpusCache, clock *idleClock, root string, size int64) *idleTimer {
	c.put(&corpusCacheEntry{key: idleKey(root), size: size})
	return clock.last()
}

// idleRequire checks the retained roots (MRU first), their accounted bytes,
// the idle eviction count and that exactly the retained entries have a live
// timer. It reads without lookup, which would refresh a deadline.
func idleRequire(t *testing.T, c *CorpusCache, clock *idleClock, bytes, idle int64, roots ...string) {
	t.Helper()
	c.mu.Lock()
	var got []string
	for el := c.order.Front(); el != nil; el = el.Next() {
		got = append(got, el.Value.(*corpusCacheEntry).key.root)
	}
	c.mu.Unlock()
	if !slices.Equal(got, roots) {
		t.Fatalf("retained roots = %v, want %v", got, roots)
	}
	counts := c.Counters()
	if counts["entries"] != int64(len(roots)) || counts["bytes"] != bytes || counts["idle_evictions"] != idle {
		t.Fatalf("counters = %v, want entries %d, bytes %d, idle_evictions %d", counts, len(roots), bytes, idle)
	}
	if n := clock.armed(); n != len(roots) {
		t.Fatalf("armed timers = %d, want %d", n, len(roots))
	}
}

func TestCorpusCacheIdleTTL(t *testing.T) {
	for _, tc := range []struct {
		name      string
		ttl, want time.Duration
	}{
		{"zero selects default", 0, 5 * time.Minute},
		{"negative selects default", -time.Second, 5 * time.Minute},
		{"custom", 90 * time.Second, 90 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, clock := idleCache(t, CorpusCacheLimits{IdleTTL: tc.ttl})
			timer := idlePut(c, clock, "a", 10)
			if timer.d != tc.want {
				t.Fatalf("armed for %v, want %v", timer.d, tc.want)
			}
			clock.advance(tc.want - 1)
			idleRequire(t, c, clock, 10, 0, "a")
			clock.advance(1)
			idleRequire(t, c, clock, 0, 1)
		})
	}
}

func TestCorpusCacheIdleRefreshAndIndependentExpiry(t *testing.T) {
	c, clock := idleCache(t, CorpusCacheLimits{IdleTTL: 5 * time.Minute})
	idlePut(c, clock, "a", 10) // due at 5m
	clock.advance(time.Minute)
	idlePut(c, clock, "b", 20) // due at 6m
	clock.advance(time.Minute)
	idlePut(c, clock, "c", 40) // due at 7m
	clock.advance(time.Minute)
	if c.lookup(idleKey("a")) == nil { // now due at 8m
		t.Fatal("lookup a = nil")
	}
	idleRequire(t, c, clock, 70, 0, "a", "c", "b")

	clock.advance(3*time.Minute - 1) // past a's first deadline
	idleRequire(t, c, clock, 70, 0, "a", "c", "b")
	clock.advance(1) // 6m
	idleRequire(t, c, clock, 50, 1, "a", "c")

	idlePut(c, clock, "c", 80) // replacement at 6m, now due at 11m
	idleRequire(t, c, clock, 90, 1, "c", "a")
	clock.advance(2 * time.Minute) // 8m
	idleRequire(t, c, clock, 80, 2, "c")
	clock.advance(3*time.Minute - 1)
	idleRequire(t, c, clock, 80, 2, "c")
	clock.advance(1) // 11m
	idleRequire(t, c, clock, 0, 3)
}

func TestCorpusCacheIdleRearmAndRemovalStopTimers(t *testing.T) {
	requireStopped := func(t *testing.T, timer *idleTimer) {
		t.Helper()
		if !timer.stopped {
			t.Fatal("superseded or removed timer was not stopped")
		}
	}
	t.Run("lookup rearm", func(t *testing.T) {
		c, clock := idleCache(t, CorpusCacheLimits{})
		old := idlePut(c, clock, "a", 10)
		c.lookup(idleKey("a"))
		requireStopped(t, old)
		idleRequire(t, c, clock, 10, 0, "a")
	})
	t.Run("same key replacement", func(t *testing.T) {
		c, clock := idleCache(t, CorpusCacheLimits{})
		old := idlePut(c, clock, "a", 10)
		idlePut(c, clock, "a", 30)
		requireStopped(t, old)
		idleRequire(t, c, clock, 30, 0, "a")
	})
	t.Run("entry capacity", func(t *testing.T) {
		c, clock := idleCache(t, CorpusCacheLimits{MaxEntries: 1})
		old := idlePut(c, clock, "a", 10)
		idlePut(c, clock, "b", 20)
		requireStopped(t, old)
		idleRequire(t, c, clock, 20, 0, "b")
	})
	t.Run("byte capacity", func(t *testing.T) {
		c, clock := idleCache(t, CorpusCacheLimits{MaxBytes: 25})
		old := idlePut(c, clock, "a", 10)
		idlePut(c, clock, "b", 20)
		requireStopped(t, old)
		idleRequire(t, c, clock, 20, 0, "b")
	})
	stats := bm25{idf: map[string]float64{"term": 1}}
	for _, tc := range []struct {
		name, repriced, evicted, kept string
	}{
		{"stats repricing evicts another", "b", "a", "b"},
		{"stats repricing evicts itself", "a", "a", "b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, clock := idleCache(t, CorpusCacheLimits{MaxBytes: 20 + bm25Size(stats) - 1})
			timers := map[string]*idleTimer{}
			entries := map[string]*corpusCacheEntry{}
			for _, root := range []string{"a", "b"} {
				entries[root] = &corpusCacheEntry{key: idleKey(root), size: 10}
				c.put(entries[root])
				timers[root] = clock.last()
			}
			c.putStats(entries[tc.repriced], stats)
			requireStopped(t, timers[tc.evicted])
			bytes := int64(10)
			if tc.repriced == tc.kept {
				bytes += bm25Size(stats)
			}
			idleRequire(t, c, clock, bytes, 0, tc.kept)
		})
	}
	t.Run("idle expiry", func(t *testing.T) {
		c, clock := idleCache(t, CorpusCacheLimits{})
		timer := idlePut(c, clock, "a", 10)
		clock.advance(defaultCorpusCacheIdleTTL)
		requireStopped(t, timer)
		idleRequire(t, c, clock, 0, 1)
	})
	t.Run("clear", func(t *testing.T) {
		c, clock := idleCache(t, CorpusCacheLimits{})
		a := idlePut(c, clock, "a", 10)
		b := idlePut(c, clock, "b", 20)
		c.Clear()
		requireStopped(t, a)
		requireStopped(t, b)
		idleRequire(t, c, clock, 0, 0)
	})
}

// A callback that was already running when its timer was stopped must not
// remove whatever now holds its key.
func TestCorpusCacheIdleStaleCallbacks(t *testing.T) {
	c, clock := idleCache(t, CorpusCacheLimits{})
	runAll := func(timers []*idleTimer) {
		for _, timer := range timers {
			timer.fn()
		}
	}

	idlePut(c, clock, "a", 10)
	c.lookup(idleKey("a"))
	runAll(clock.timers[:1]) // after refresh
	idleRequire(t, c, clock, 10, 0, "a")

	idlePut(c, clock, "a", 20)
	runAll(clock.timers[:2]) // after replacement
	idleRequire(t, c, clock, 20, 0, "a")

	c.Clear()
	runAll(clock.timers) // after Clear, nothing retained
	idleRequire(t, c, clock, 0, 0)

	old := slices.Clone(clock.timers)
	current := idlePut(c, clock, "a", 30)
	runAll(old) // after Clear and reinsert
	idleRequire(t, c, clock, 30, 0, "a")

	clock.advance(defaultCorpusCacheIdleTTL)
	idleRequire(t, c, clock, 0, 1)
	current.fn() // a repeated delivery counts nothing
	runAll(old)
	idleRequire(t, c, clock, 0, 1)
}

func idleCounts(entries, bytes, stores, evictions, idle, hits, misses, bypasses, shared, waits int64) map[string]int64 {
	return map[string]int64{
		"entries":             entries,
		"bytes":               bytes,
		"stores":              stores,
		"evictions":           evictions,
		"idle_evictions":      idle,
		"hits":                hits,
		"misses":              misses,
		"bypasses":            bypasses,
		"singleflight_shared": shared,
		"build_waits":         waits,
	}
}

func idleRequireCounts(t *testing.T, got, want map[string]int64) {
	t.Helper()
	if !maps.Equal(got, want) {
		t.Fatalf("Counters() = %v, want %v", got, want)
	}
}

// idleDistinctCache holds two entries and a different value in every counter,
// so a swapped or dropped key cannot go unnoticed.
func idleDistinctCache(t *testing.T) (*CorpusCache, *idleClock) {
	c, clock := idleCache(t, CorpusCacheLimits{})
	idlePut(c, clock, "a", 100)
	idlePut(c, clock, "b", 200)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stores, c.evictions, c.idleEvictions = 3, 4, 5
	c.hits, c.misses, c.bypasses, c.shared, c.buildWaits = 6, 7, 8, 9, 10
	return c, clock
}

func TestCorpusCacheCountersSnapshot(t *testing.T) {
	var none *CorpusCache
	if got := none.Counters(); got != nil {
		t.Fatalf("nil cache Counters() = %v, want nil", got)
	}
	zero := idleCounts(0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	idleRequireCounts(t, (&CorpusCache{}).Counters(), zero)
	idleRequireCounts(t, NewCorpusCache(CorpusCacheLimits{}).Counters(), zero)

	c, clock := idleDistinctCache(t)
	want := idleCounts(2, 300, 3, 4, 5, 6, 7, 8, 9, 10)
	got := c.Counters()
	idleRequireCounts(t, got, want)

	// Writes to a snapshot do not reach the cache.
	for name := range got {
		got[name] = -1
	}
	got["extra"] = 1
	held := c.Counters()
	idleRequireCounts(t, held, want)

	// Later cache changes do not reach a snapshot.
	idlePut(c, clock, "c", 50)
	idleRequireCounts(t, held, want)
	idleRequireCounts(t, c.Counters(), idleCounts(3, 350, 4, 4, 5, 6, 7, 8, 9, 10))
}

func TestCorpusCacheCountersClearPreservesCumulative(t *testing.T) {
	c, clock := idleDistinctCache(t)
	want := idleCounts(0, 0, 3, 4, 5, 6, 7, 8, 9, 10)
	c.Clear()
	idleRequireCounts(t, c.Counters(), want)
	c.Clear()
	clock.advance(defaultCorpusCacheIdleTTL)
	idleRequireCounts(t, c.Counters(), want)
}
