package wsdashboard

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestAllocDietLeaf5BoardJSONPayloadParity(t *testing.T) {
	first := boardJSONPage(t, "one", 1).BoardProjection
	second := boardJSONPage(t, "two", 2).BoardProjection
	third := boardJSONPage(t, "three", 3).BoardProjection

	var cache boardJSONPayloadCache
	for _, theme := range []string{"", "light", "dark"} {
		uncached := &boardJSONState{initial: true}
		cachedA := &boardJSONState{initial: true, cache: &cache}
		cachedB := &boardJSONState{initial: true, cache: &cache}

		for _, proj := range []*wswhiteboard.BoardProjection{first, first, second, third, third} {
			sU, sA, sB := &boardJSONFlushSink{}, &boardJSONFlushSink{}, &boardJSONFlushSink{}
			var rU, rA, rB []string
			sentU, okU := uncached.send(sU, proj, theme, &rU)
			sentA, okA := cachedA.send(sA, proj, theme, &rA)
			sentB, okB := cachedB.send(sB, proj, theme, &rB)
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
}

func TestAllocDietLeaf5BoardJSONPayloadCacheCapsAndLRU(t *testing.T) {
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

func TestAllocDietLeaf5BoardJSONPayloadCacheConcurrent(t *testing.T) {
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
