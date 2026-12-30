package wsauditstore

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func idleSegmentStore(t *testing.T, ringTTL time.Duration) (*Store, *fakeClock) {
	t.Helper()
	clock := &fakeClock{now: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	s, _ := openTest(t, tempRoot(t), func(o *Options) {
		o.Now = clock.Now
		o.IdleTTL = ringTTL
		o.IdleCheckInterval = -1
	})
	return s, clock
}

func idleSegmentKey(info *sessionInfo, seq int) pageSegmentKey {
	return pageSegmentKey{info: info, id: segmentIdentity{dir: info.dir, seq: uint64(seq), seal: int64(seq)}, name: fmt.Sprint(seq)}
}

func unloadIdle(t *testing.T, s *Store) {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if err := s.UnloadIdle(ctx); err != nil {
		t.Fatal(err)
	}
}

// hasSegment observes residency without the hit that would refresh last use.
func hasSegment(s *Store, key pageSegmentKey) bool {
	s.reads.mu.Lock()
	defer s.reads.mu.Unlock()
	_, ok := s.reads.segments[key]
	return ok
}

func TestSegmentCacheIdleExpiryFollowsStoreClockAndHits(t *testing.T) {
	s, clock := idleSegmentStore(t, 24*time.Hour)
	info := &sessionInfo{dir: "sess"}
	hit, cold := idleSegmentKey(info, 1), idleSegmentKey(info, 2)
	s.cacheSegment(hit, &pageSegment{bytes: 100}, 0)
	s.cacheSegment(cold, &pageSegment{bytes: 200}, 0)

	clock.Advance(10 * time.Minute)
	if s.cachedSegment(hit) == nil {
		t.Fatal("cached segment missed")
	}
	clock.Advance(5*time.Minute - time.Nanosecond)
	unloadIdle(t, s)
	if !hasSegment(s, hit) || !hasSegment(s, cold) {
		t.Fatal("segment expired before its idle TTL")
	}
	clock.Advance(time.Nanosecond)
	unloadIdle(t, s)
	if !hasSegment(s, hit) || hasSegment(s, cold) {
		t.Fatalf("at 15m: hit=%v cold=%v, want only the hit entry", hasSegment(s, hit), hasSegment(s, cold))
	}
	if _, _, n, bytes := assertPageCacheAccounting(t, s); n != 1 || bytes != 100 {
		t.Fatalf("entries/bytes = %d/%d, want 1/100", n, bytes)
	}

	// The hit at +10m moved its deadline to +25m.
	clock.Advance(10*time.Minute - time.Nanosecond)
	unloadIdle(t, s)
	if !hasSegment(s, hit) {
		t.Fatal("hit entry expired before 15m after the hit")
	}
	clock.Advance(time.Nanosecond)
	unloadIdle(t, s)
	assertReadCachesEmpty(t, s)
}

func TestSegmentCacheIdleTTLIndependentOfRingTTL(t *testing.T) {
	for _, tc := range []struct {
		name       string
		ringTTL    time.Duration
		ringLoaded bool // after the segment has expired
	}{
		{"ring unloads first", time.Minute, false},
		{"ring outlives segment", time.Hour, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, clock := idleSegmentStore(t, tc.ringTTL)
			mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolCall))
			flush(t, s)
			key := idleSegmentKey(&sessionInfo{dir: sessionDirName("sess")}, 1)
			s.cacheSegment(key, &pageSegment{bytes: 100}, 0)

			clock.Advance(2 * time.Minute)
			unloadIdle(t, s)
			if got := isRingLoaded(t, s, "sess"); got != tc.ringLoaded {
				t.Fatalf("ring loaded = %v at 2m, want %v", got, tc.ringLoaded)
			}
			if !hasSegment(s, key) {
				t.Fatal("ring idle pass dropped segment metadata")
			}
			clock.Advance(13 * time.Minute)
			unloadIdle(t, s)
			if hasSegment(s, key) || isRingLoaded(t, s, "sess") != tc.ringLoaded {
				t.Fatalf("at 15m: segment=%v ring=%v", hasSegment(s, key), isRingLoaded(t, s, "sess"))
			}
			assertPageCacheAccounting(t, s)
		})
	}
}

func TestSegmentCacheIdleExpiryCoexistsWithPinAndHeldReader(t *testing.T) {
	s, clock := idleSegmentStore(t, time.Minute)
	s.PinCapture("sess")
	t.Cleanup(func() { s.UnpinCapture("sess") })
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolCall))
	flush(t, s)
	key := idleSegmentKey(&sessionInfo{dir: sessionDirName("sess")}, 1)
	s.cacheSegment(key, &pageSegment{bytes: 100, events: []eventIndex{{ID: "held"}}}, 0)
	held := s.cachedSegment(key)
	if held == nil {
		t.Fatal("cached segment missed")
	}

	clock.Advance(segmentCacheIdleTTL)
	unloadIdle(t, s)
	if !isRingLoaded(t, s, "sess") {
		t.Fatal("pinned ring unloaded")
	}
	if s.cachedSegment(key) != nil {
		t.Fatal("capture pin retained an idle segment")
	}
	// Eviction releases cache ownership only; a reader's snapshot stays usable.
	var ids []string
	if err := visitPageSegment(context.Background(), retainedSegment{id: key.id}, held, func(_ readMetadata, ref recordRef) (bool, error) {
		if ref.indexed {
			ids = append(ids, ref.entry.ID)
		}
		return true, nil
	}); err != nil || len(ids) != 1 || ids[0] != "held" {
		t.Fatalf("held snapshot ids = %v, err = %v", ids, err)
	}
	assertPageCacheAccounting(t, s)
}

// A zero cache takes a nil clock in other fixtures; here the clock is explicit.
func TestSegmentCacheIdleTrimAndByteLimitAccounting(t *testing.T) {
	var c pageCaches
	clock := &fakeClock{now: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	start := clock.Now()
	info := &sessionInfo{dir: "sess"}
	key := func(i int) pageSegmentKey { return idleSegmentKey(info, i) }
	check := func(want ...int) {
		t.Helper()
		bytes := 0
		for _, i := range want {
			v, ok := c.segments[key(i)]
			if !ok {
				t.Fatalf("segment %d missing", i)
			}
			bytes += v.bytes
		}
		if len(c.segments) != len(want) || c.segmentUse.Len() != len(want) || c.segmentBytes != bytes {
			t.Fatalf("entries/uses/bytes = %d/%d/%d, want %d/%d/%d", len(c.segments), c.segmentUse.Len(), c.segmentBytes, len(want), len(want), bytes)
		}
	}

	c.trimSegments(start)
	c.putSegment(key(1), &pageSegment{bytes: 10}, 30, clock.Now)
	clock.Advance(time.Minute)
	c.putSegment(key(2), &pageSegment{bytes: 20}, 30, clock.Now)
	check(1, 2) // an exact fit evicts nothing
	clock.Advance(time.Minute)
	c.putSegment(key(3), &pageSegment{bytes: 5}, 30, clock.Now)
	check(2, 3)
	// Replacement recharges the entry instead of adding to it.
	c.putSegment(key(3), &pageSegment{bytes: 7}, 30, clock.Now)
	check(2, 3)
	c.trimSegments(start.Add(time.Minute + segmentCacheIdleTTL))
	check(3)
	c.trimSegments(start.Add(2*time.Minute + segmentCacheIdleTTL))
	check()
}

func TestSegmentCacheIdleConcurrentReuseAndTrim(t *testing.T) {
	s, clock := idleSegmentStore(t, 24*time.Hour)
	info := &sessionInfo{dir: "sess"}
	const workers, rounds, keys = 4, 200, 8
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := range rounds {
				key := idleSegmentKey(info, (w+n)%keys)
				if c := s.cachedSegment(key); c == nil {
					s.cacheSegment(key, &pageSegment{bytes: 100}, 0)
				} else if c.bytes != 100 {
					t.Errorf("reused segment bytes = %d", c.bytes)
				}
			}
		}()
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	for range 20 {
		clock.Advance(segmentCacheIdleTTL / 2)
		unloadIdle(t, s)
	}
	wstestutil.WaitSignal(t, "segment cache workers", done)
	if _, _, n, bytes := assertPageCacheAccounting(t, s); n > keys || bytes != n*100 {
		t.Fatalf("entries/bytes = %d/%d", n, bytes)
	}
	clock.Advance(segmentCacheIdleTTL)
	unloadIdle(t, s)
	assertReadCachesEmpty(t, s)
}
