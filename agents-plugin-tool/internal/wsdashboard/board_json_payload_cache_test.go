package wsdashboard

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestBoardJSONPayloadCacheParity(t *testing.T) {
	first := boardJSONPage(t, "one", 1).BoardProjection
	second := boardJSONPage(t, "two", 2).BoardProjection
	third := boardJSONPage(t, "three", 3).BoardProjection

	var cache boardJSONPayloadCache
	themes := []string{"", "light", "dark"}
	for themeIdx, theme := range themes {
		uncached := &boardJSONState{initial: true}
		cachedA := &boardJSONState{initial: true, cache: &cache}
		cachedB := &boardJSONState{initial: true, cache: &cache}

		steps := []struct {
			proj        *wswhiteboard.BoardProjection
			wantEntries int
		}{
			{first, themeIdx*3 + 1},  // snapshot cached
			{first, themeIdx*3 + 1},  // unchanged rev -> no-op
			{second, themeIdx*3 + 2}, // first->second delta cached
			{third, themeIdx*3 + 3},  // second->third delta cached
			{third, themeIdx*3 + 3},  // unchanged rev -> no-op
		}

		for stepIdx, step := range steps {
			sU, sA, sB := &boardJSONFlushSink{}, &boardJSONFlushSink{}, &boardJSONFlushSink{}
			var rU, rA, rB []string
			sentU, okU := uncached.send(sU, step.proj, theme, &rU)
			sentA, okA := cachedA.send(sA, step.proj, theme, &rA)
			if got := len(cache.entries); got != step.wantEntries {
				t.Fatalf("theme=%q step=%d after cachedA.send: len(cache.entries)=%d, want %d", theme, stepIdx, got, step.wantEntries)
			}
			sentB, okB := cachedB.send(sB, step.proj, theme, &rB)
			if got := len(cache.entries); got != step.wantEntries {
				t.Fatalf("theme=%q step=%d after cachedB.send hit: len(cache.entries)=%d, want %d", theme, stepIdx, got, step.wantEntries)
			}
			if sentU != sentA || sentU != sentB || !okU || !okA || !okB {
				t.Fatalf("theme=%q mismatch sent=(%t,%t,%t) ok=(%t,%t,%t)", theme, sentU, sentA, sentB, okU, okA, okB)
			}
			if len(sU.events) != len(sA.events) || len(sU.events) != len(sB.events) {
				t.Fatalf("theme=%q event counts differ: %d/%d/%d", theme, len(sU.events), len(sA.events), len(sB.events))
			}
			for i := range sU.events {
				if sU.events[i] != sA.events[i] || sU.events[i] != sB.events[i] {
					t.Fatalf("theme=%q event[%d] byte mismatch:\nuncached=%+v\ncachedA =%+v\ncachedB =%+v", theme, i, sU.events[i], sA.events[i], sB.events[i])
				}
			}
		}
	}

	// Verify exact total cache population (3 themes x [1 snapshot + 2 deltas] = 9)
	// and direct lookup hits for both snapshot and delta keys.
	if got := len(cache.entries); got != 9 {
		t.Fatalf("final len(cache.entries) = %d, want 9", got)
	}
	if cache.bytes <= 0 {
		t.Fatalf("final cache.bytes = %d, want > 0", cache.bytes)
	}
	for _, theme := range themes {
		if _, ok := cache.get(boardJSONPayloadKey{delta: false, rev: first.Rev, theme: theme}); !ok {
			t.Fatalf("missing cached snapshot key for theme=%q", theme)
		}
		if _, ok := cache.get(boardJSONPayloadKey{delta: true, baseRev: first.Rev, rev: second.Rev, theme: theme}); !ok {
			t.Fatalf("missing cached delta(first->second) key for theme=%q", theme)
		}
		if _, ok := cache.get(boardJSONPayloadKey{delta: true, baseRev: second.Rev, rev: third.Rev, theme: theme}); !ok {
			t.Fatalf("missing cached delta(second->third) key for theme=%q", theme)
		}
	}
}

func TestBoardJSONPayloadCacheEmptyRevSnapshotVsDeltaDistinct(t *testing.T) {
	base := boardJSONPage(t, "one", 1).BoardProjection
	next := boardJSONPage(t, "two", 2).BoardProjection

	// Synthetic projection with empty Rev so baseRev == "" on delta.
	emptyPrev := *base
	emptyPrev.Rev = ""

	var cache boardJSONPayloadCache

	// 1. Send next as a snapshot.
	snapState := &boardJSONState{initial: true, cache: &cache}
	snapSink := &boardJSONFlushSink{}
	var resumed []string
	if sent, ok := snapState.send(snapSink, next, "", &resumed); !sent || !ok {
		t.Fatalf("snapshot send failed: sent=%t ok=%t", sent, ok)
	}
	if len(snapSink.events) != 1 || snapSink.events[0].name != wswhiteboard.BoardJSONSnapshotEvent {
		t.Fatalf("unexpected snapshot event: %+v", snapSink.events)
	}

	// 2. Send next as a delta from emptyPrev (baseRev == ""). Must NOT alias
	// the cached snapshot key for next.Rev.
	deltaState := &boardJSONState{previous: &emptyPrev, cache: &cache}
	deltaSink := &boardJSONFlushSink{}
	if sent, ok := deltaState.send(deltaSink, next, "", &resumed); !sent || !ok {
		t.Fatalf("delta send failed: sent=%t ok=%t", sent, ok)
	}
	if len(deltaSink.events) != 1 || deltaSink.events[0].name != wswhiteboard.BoardJSONDeltaEvent {
		t.Fatalf("unexpected delta event: %+v", deltaSink.events)
	}
	if deltaSink.events[0].data == snapSink.events[0].data {
		t.Fatal("delta payload aliased cached snapshot payload when baseRev was empty")
	}

	// Compare against uncached delta to confirm byte parity.
	uncachedDelta := &boardJSONState{previous: &emptyPrev}
	uncachedSink := &boardJSONFlushSink{}
	if sent, ok := uncachedDelta.send(uncachedSink, next, "", &resumed); !sent || !ok {
		t.Fatalf("uncached delta send failed: sent=%t ok=%t", sent, ok)
	}
	if deltaSink.events[0] != uncachedSink.events[0] {
		t.Fatalf("cached vs uncached empty-baseRev delta mismatch:\ncached:   %+v\nuncached: %+v", deltaSink.events[0], uncachedSink.events[0])
	}

	if got := len(cache.entries); got != 2 {
		t.Fatalf("len(cache.entries) = %d, want 2 (distinct snapshot and delta keys)", got)
	}
	if _, ok := cache.get(boardJSONPayloadKey{delta: false, baseRev: "", rev: next.Rev, theme: ""}); !ok {
		t.Fatal("missing snapshot cache key")
	}
	if _, ok := cache.get(boardJSONPayloadKey{delta: true, baseRev: "", rev: next.Rev, theme: ""}); !ok {
		t.Fatal("missing delta cache key")
	}
}

func TestBoardJSONPayloadCacheCapsAndLRU(t *testing.T) {
	t.Parallel()

	var c boardJSONPayloadCache
	small := []byte(`{"ok":true}`)

	// Entry cap (32) with LRU promotion.
	kKeep := boardJSONPayloadKey{rev: "keep", theme: ""}
	c.put(kKeep, small)
	for i := 0; i < boardJSONPayloadCacheMaxEntries-1; i++ {
		c.put(boardJSONPayloadKey{rev: fmt.Sprintf("r-%02d", i)}, small)
	}
	if _, ok := c.get(kKeep); !ok {
		t.Fatal("keep missing before eviction")
	}
	c.put(boardJSONPayloadKey{rev: "new"}, small)
	if len(c.entries) != boardJSONPayloadCacheMaxEntries {
		t.Fatalf("entries=%d, want %d", len(c.entries), boardJSONPayloadCacheMaxEntries)
	}
	if _, ok := c.get(kKeep); !ok {
		t.Fatal("recently accessed entry was evicted")
	}
	if _, ok := c.get(boardJSONPayloadKey{rev: "r-00"}); ok {
		t.Fatal("least recently used entry survived")
	}

	// Byte cap (4 MiB).
	chunk := bytes.Repeat([]byte("x"), 1<<20)
	for i := 0; i < 8; i++ {
		c.put(boardJSONPayloadKey{rev: fmt.Sprintf("big-%d", i)}, chunk)
		if c.bytes > boardJSONPayloadCacheMaxBytes || len(c.entries) > boardJSONPayloadCacheMaxEntries {
			t.Fatalf("cap exceeded at i=%d: bytes=%d entries=%d", i, c.bytes, len(c.entries))
		}
	}
	if len(c.entries) != 4 || c.bytes != 4<<20 {
		t.Fatalf("expected exactly 4x1MiB retained, got entries=%d bytes=%d", len(c.entries), c.bytes)
	}

	// Oversized payload (>4 MiB) is skipped without evicting cached entries.
	oversized := bytes.Repeat([]byte("z"), boardJSONPayloadCacheMaxBytes+1)
	c.put(boardJSONPayloadKey{rev: "oversized"}, oversized)
	if _, ok := c.get(boardJSONPayloadKey{rev: "oversized"}); ok {
		t.Fatal("oversized payload was cached")
	}
	if len(c.entries) != 4 || c.bytes != 4<<20 {
		t.Fatalf("oversized insert disturbed retained entries: entries=%d bytes=%d", len(c.entries), c.bytes)
	}

	// Verify oversized payload still sends through boardJSONState.send without caching.
	bigProj := boardJSONPage(t, "base", 1).BoardProjection.WithShellHTML(strings.Repeat("z", boardJSONPayloadCacheMaxBytes+1))
	var singleCache boardJSONPayloadCache
	st := &boardJSONState{initial: true, cache: &singleCache}
	sink := &boardJSONFlushSink{}
	var resumed []string
	if sent, ok := st.send(sink, bigProj, "", &resumed); !sent || !ok {
		t.Fatalf("oversized send failed: sent=%t ok=%t", sent, ok)
	}
	if len(sink.events) != 1 || len(sink.events[0].data) <= boardJSONPayloadCacheMaxBytes {
		t.Fatalf("expected oversized fixture payload >%d bytes, got %d", boardJSONPayloadCacheMaxBytes, len(sink.events[0].data))
	}
	if len(singleCache.entries) != 0 || singleCache.bytes != 0 {
		t.Fatalf("oversized payload was cached: entries=%d bytes=%d", len(singleCache.entries), singleCache.bytes)
	}
}

func TestBoardJSONPayloadCacheConcurrent(t *testing.T) {
	first := boardJSONPage(t, "alpha", 1).BoardProjection
	second := boardJSONPage(t, "beta", 2).BoardProjection
	third := boardJSONPage(t, "gamma", 3).BoardProjection

	var cache boardJSONPayloadCache
	const subs = 16
	var wg sync.WaitGroup
	errs := make(chan string, subs)
	for i := 0; i < subs; i++ {
		theme := []string{"", "light", "dark"}[i%3]
		wg.Add(1)
		go func(id int, th string) {
			defer wg.Done()
			st := &boardJSONState{initial: true, cache: &cache}
			sink := &boardJSONFlushSink{}
			var resumed []string
			for _, p := range []*wswhiteboard.BoardProjection{first, second, second, third} {
				if _, ok := st.send(sink, p, th, &resumed); !ok {
					errs <- fmt.Sprintf("sub %d send failed", id)
					return
				}
			}
			if len(sink.events) != 3 {
				errs <- fmt.Sprintf("sub %d got %d events, want 3", id, len(sink.events))
			}
		}(i, theme)
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Fatal(msg)
	}
}

func boardJSONProjectionForBench(b *testing.B, log string, seq int) *wswhiteboard.BoardProjection {
	b.Helper()
	st := &wswhiteboard.State{Seq: seq, Topics: []wswhiteboard.TopicDoc{{Name: "A", Body: "Stable document", Entries: []wswhiteboard.Entry{{ID: "e1", Kind: wswhiteboard.EntryAgent, Text: log, At: "2026-12-01T00:00:00Z"}}}}}
	_, board, err := wswhiteboard.ProjectBoard(wswhiteboard.BuildView(st, wswhiteboard.ViewInput{LazyHistory: true}), wswhiteboard.BoardJSONReuse{})
	if err != nil {
		b.Fatal(err)
	}
	return board
}

func BenchmarkBoardJSONStateSendMultiSubscriber(b *testing.B) {
	first := boardJSONProjectionForBench(b, strings.Repeat("initial topic content ", 32), 1)
	second := boardJSONProjectionForBench(b, strings.Repeat("updated topic content ", 32), 2)
	const subscribers = 16

	b.Run("uncached", func(b *testing.B) {
		states := make([]boardJSONState, subscribers)
		sinks := make([]boardJSONFlushSink, subscribers)
		var resumed []string
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			proj := first
			if i&1 == 1 {
				proj = second
			}
			for j := range states {
				sinks[j].events = sinks[j].events[:0]
				if _, ok := states[j].send(&sinks[j], proj, "dark", &resumed); !ok {
					b.Fatal("send failed")
				}
			}
		}
	})

	b.Run("cached", func(b *testing.B) {
		var cache boardJSONPayloadCache
		states := make([]boardJSONState, subscribers)
		sinks := make([]boardJSONFlushSink, subscribers)
		for j := range states {
			states[j].cache = &cache
		}
		var resumed []string
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			proj := first
			if i&1 == 1 {
				proj = second
			}
			for j := range states {
				sinks[j].events = sinks[j].events[:0]
				if _, ok := states[j].send(&sinks[j], proj, "dark", &resumed); !ok {
					b.Fatal("send failed")
				}
			}
		}
	})
}
