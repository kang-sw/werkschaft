package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func boardSearchRead(t *testing.T, src *DashboardSessionSource, reg wsdashboard.Registration, mode, q string) ([]byte, wswhiteboard.BoardSearchResponse) {
	t.Helper()
	raw, err := src.ReadBoardSearch(context.Background(), reg, mode, q)
	if err != nil {
		t.Fatal(err)
	}
	var response wswhiteboard.BoardSearchResponse
	if err = json.Unmarshal(raw, &response); err != nil {
		t.Fatal(err)
	}
	return raw, response
}

func TestBoardSearchWarmCacheAndRevision(t *testing.T) {
	f := newWhiteboardFixture(t)
	stores := f.s.sessions.boards
	var stages atomic.Int64
	stores.options.Observe = func(string) { stages.Add(1) }
	f.update(t, `<wb:topic name="a"><wb:log>searchable alpha</wb:log></wb:topic>`)
	src := NewDashboardSessionSource(stores)
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	before := stages.Load()
	var batches atomic.Int64
	stores.search.observe = func(stage string) {
		if stage == "batch" {
			batches.Add(1)
		}
	}
	first, r := boardSearchRead(t, src, reg, "quick", "alpha")
	if !r.Complete || len(r.Results) != 1 {
		t.Fatalf("first: %+v", r)
	}
	n := batches.Load()
	second, _ := boardSearchRead(t, src, reg, "quick", " alpha ")
	if n == 0 || batches.Load() != n || !reflect.DeepEqual(first, second) {
		t.Fatal("normalized warm cache miss")
	}
	if stages.Load() != before {
		t.Fatal("warm search performed board I/O/open/rebuild")
	}
	var original uint64
	stores.peekHeldByReplyID(reg.ReplyID, func(b *wswhiteboard.BoardDB) { original = b.Instance() })
	f.update(t, `<wb:topic name="a"><wb:log>searchable alpha second</wb:log></wb:topic>`)
	_, next := boardSearchRead(t, src, reg, "quick", "alpha")
	if next.Revision <= r.Revision || len(next.Results) != 2 || batches.Load() == n {
		t.Fatalf("stale cache: %+v", next)
	}
	stores.peekHeldByReplyID(reg.ReplyID, func(b *wswhiteboard.BoardDB) {
		if b.Instance() != original {
			t.Error("warm instance replaced")
		}
	})
	for k := range stores.search.entries {
		if k.revision != uint64(next.Revision) {
			t.Fatal("stale revision retained")
		}
	}
}

func TestBoardSearchRegistryMutationBarriers(t *testing.T) {
	for _, stage := range []string{"batch", "scanned", "encoded"} {
		for _, scenario := range []string{"one", "repeated", "cancel-retry", "cancel-stage", "replace"} {
			t.Run(stage+"/"+scenario, func(t *testing.T) {
				f := newWhiteboardFixture(t)
				f.update(t, `<wb:topic name="a"><wb:log>needle original</wb:log></wb:topic>`)
				stores := f.s.sessions.boards
				src := NewDashboardSessionSource(stores)
				reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
				ctx, cancel := wstestutil.WaitContext(t)
				defer cancel()
				entered := make(chan struct{}, 4)
				release := make(chan struct{}, 4)
				finished := make(chan struct{})
				var raw []byte
				var err error
				lastBarrierAttempt := int64(-1)
				var retries atomic.Int64
				stores.search.observe = func(s string) {
					if s == "retry" {
						retries.Add(1)
						if scenario == "cancel-retry" {
							cancel()
						}
					}
					if s == stage {
						attempt := retries.Load()
						if attempt != lastBarrierAttempt && (attempt == 0 || scenario == "repeated") {
							lastBarrierAttempt = attempt
							entered <- struct{}{}
							select {
							case <-release:
							case <-ctx.Done():
							}
						}
					}
				}
				// Cancellation always releases observer barriers; join before fixture cleanup.
				t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "search cleanup", finished) })
				go func() { defer close(finished); raw, err = src.ReadBoardSearch(ctx, reg, "quick", "needle") }()
				wstestutil.WaitSignal(t, "released ownership at "+stage, entered)
				if scenario == "cancel-stage" {
					cancel()
				} else if scenario == "replace" {
					// Replace under the real slot admission lock without changing its generation.
					if e := stores.use(f.root, f.key, nil, false, func(slot *whiteboardSlot) error {
						if e := slot.board.Close(); e != nil {
							return e
						}
						b, e := wswhiteboard.OpenBoardDB(stores.boardDirForKey(f.key), nil, stores.options)
						slot.board = b
						return e
					}); e != nil {
						t.Fatal(e)
					}
					release <- struct{}{}
				} else {
					// A real wb:update completes while search is parked outside ownership.
					f.update(t, `<wb:topic name="a"><wb:log>needle changed</wb:log></wb:topic>`)
					release <- struct{}{}
					if scenario == "repeated" {
						wstestutil.WaitSignal(t, "second scan", entered)
						f.update(t, `<wb:topic name="a"><wb:log>needle changed again</wb:log></wb:topic>`)
						release <- struct{}{}
					}
				}
				wstestutil.WaitSignal(t, "search finished", finished)
				if scenario == "cancel-retry" || scenario == "cancel-stage" {
					if !errors.Is(err, context.Canceled) || len(raw) != 0 {
						t.Fatalf("cancel: %v %d", err, len(raw))
					}
					if len(stores.search.entries) != 0 {
						t.Fatal("cancel cached")
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				var r wswhiteboard.BoardSearchResponse
				if e := json.Unmarshal(raw, &r); e != nil {
					t.Fatal(e)
				}
				if retries.Load() != 1 {
					t.Fatalf("retries=%d", retries.Load())
				}
				if scenario == "repeated" {
					if r.Complete || len(r.Results) != 0 || len(stores.search.entries) != 0 {
						t.Fatalf("published mixed result: %+v", r)
					}
				} else {
					want := 2
					if scenario == "replace" {
						want = 1
					}
					if !r.Complete || len(r.Results) != want {
						t.Fatalf("retry: %+v", r)
					}
				}
				if r.Revision != int(stores.Revision(f.root, f.key)) {
					t.Fatal("wrong published revision")
				}
			})
		}
	}
}

func TestBoardSearchCacheBudgetsAndIdle(t *testing.T) {
	c := &boardSearchCache{}
	defer func() { c.close() }()
	key := func(i int) boardSearchCacheKey {
		return boardSearchCacheKey{replyID: "session", instance: 1, revision: 1, mode: "board", query: fmt.Sprint(i)}
	}
	for i := 0; i <= boardSearchCacheEntries; i++ {
		c.store(key(i), []byte("{}"))
	}
	if len(c.entries) != boardSearchCacheEntries || c.lookup(key(0)) != nil {
		t.Fatal("entry cap/LRU failed")
	}
	c.close()
	c = &boardSearchCache{}
	c.store(key(1), make([]byte, boardSearchCacheBytes/2))
	c.store(key(2), make([]byte, boardSearchCacheBytes/2))
	if len(c.entries) != 1 || c.bytes > boardSearchCacheBytes || c.lookup(key(1)) != nil {
		t.Fatal("byte cap failed")
	}
	c.store(key(3), make([]byte, boardSearchCacheBytes+1))
	if c.lookup(key(3)) != nil {
		t.Fatal("oversized cache admission")
	}
	c.mu.Lock()
	now := time.Now()
	for k, e := range c.entries {
		e.used = now.Add(-boardSearchCacheIdle)
		c.entries[k] = e
	}
	c.schedule(now)
	c.mu.Unlock()
	wstestutil.Wait(t, "automatic idle expiry without a lookup", func() (bool, string) {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.entries) == 0 && c.bytes == 0, fmt.Sprintf("entries=%d bytes=%d", len(c.entries), c.bytes)
	})
	c.store(key(4), []byte("{}"))
	changed := key(4)
	changed.instance++
	if c.lookup(changed) != nil || len(c.entries) != 0 {
		t.Fatal("instance invalidation failed")
	}
	c.store(key(4), []byte("{}"))
	changed = key(4)
	changed.revision++
	if c.lookup(changed) != nil || len(c.entries) != 0 {
		t.Fatal("revision invalidation failed")
	}
}

func TestBoardSearchUncappedDeliveryAndBypass(t *testing.T) {
	f := newWhiteboardFixture(t)
	f.update(t, `<wb:topic name="a"><wb:log>seed</wb:log></wb:topic>`)
	stores := f.s.sessions.boards
	query := strings.Repeat("q", 1100)
	text := query + strings.Repeat("x", 140000)
	if err := stores.use(f.root, f.key, nil, false, func(slot *whiteboardSlot) error {
		return slot.board.Update(func(s *wswhiteboard.State) error {
			for i := 0; i < 70; i++ {
				s.EntrySeq++
				s.Topics[0].Entries = append(s.Topics[0].Entries, wswhiteboard.Entry{ID: fmt.Sprintf("e%d", s.EntrySeq), Kind: wswhiteboard.EntryAgent, Text: text})
			}
			s.Seq++
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	var scans atomic.Int64
	stores.search.observe = func(stage string) {
		if stage == "scanned" {
			scans.Add(1)
		}
	}
	src := NewDashboardSessionSource(stores)
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	for i := 0; i < 2; i++ {
		raw, r := boardSearchRead(t, src, reg, "quick", query)
		if !r.Complete || len(r.Results) != 70 || len(raw) <= 8<<20 {
			t.Fatalf("caps applied: complete=%v hits=%d bytes=%d", r.Complete, len(r.Results), len(raw))
		}
		for _, h := range r.Results {
			if h.Title != text {
				t.Fatalf("clipped title: %d", len(h.Title))
			}
		}
	}
	if scans.Load() != 2 || len(stores.search.entries) != 0 {
		t.Fatal("oversized payload was cached")
	}
}

func TestBoardSearchColdMissingAndLazyAdmission(t *testing.T) {
	f := newWhiteboardFixture(t)
	stores := f.s.sessions.boards
	src := NewDashboardSessionSource(stores)
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	_, empty := boardSearchRead(t, src, reg, "board", "")
	if !empty.Complete || empty.Revision != 0 || empty.Results == nil || len(empty.Results) != 0 {
		t.Fatalf("no board: %+v", empty)
	}
	f.update(t, `<wb:topic name="cold"><wb:log>coldneedle</wb:log></wb:topic>`)
	// Expire only this fixture's real slot; preserve the session record and board
	// on disk so the next source read must take normal cold admission.
	dir := stores.boardDirForKey(f.key)
	stores.mu.Lock()
	slot := stores.slots[dir]
	stores.mu.Unlock()
	slot.mu.Lock()
	original := slot.board.Instance()
	if err := slot.board.Close(); err != nil {
		slot.mu.Unlock()
		t.Fatal(err)
	}
	slot.board = nil
	slot.rev.Store(0)
	slot.mu.Unlock()
	var ops atomic.Int64
	stores.options.Observe = func(string) { ops.Add(1) }
	_, cold := boardSearchRead(t, src, reg, "quick", "coldneedle")
	if !cold.Complete || len(cold.Results) != 1 || cold.Revision == 0 {
		t.Fatalf("cold admission: %+v", cold)
	}
	after := ops.Load()
	var admitted uint64
	if !stores.peekHeldByReplyID(reg.ReplyID, func(b *wswhiteboard.BoardDB) { admitted = b.Instance() }) || admitted == original {
		t.Fatal("cold fixture never admitted")
	}
	_, warm := boardSearchRead(t, src, reg, "quick", "coldneedle")
	if ops.Load() != after || !reflect.DeepEqual(cold, warm) {
		t.Fatal("warm reopened or changed cold result")
	}
}

func TestBoardSearchCacheRecencyAndMultipleVictims(t *testing.T) {
	c := &boardSearchCache{}
	defer func() { c.close() }()
	key := func(i int) boardSearchCacheKey {
		return boardSearchCacheKey{replyID: "session", instance: 1, revision: 1, mode: "board", query: fmt.Sprint(i)}
	}
	// A hit promotes the oldest entry, so inserting at capacity evicts key 1.
	for i := 0; i < boardSearchCacheEntries; i++ {
		c.store(key(i), []byte("{}"))
	}
	if c.lookup(key(0)) == nil {
		t.Fatal("oldest entry missing")
	}
	c.store(key(boardSearchCacheEntries), []byte("{}"))
	if c.lookup(key(0)) == nil || c.lookup(key(1)) != nil || c.lookup(key(2)) == nil {
		t.Fatal("hit did not refresh recency")
	}
	c.close()
	c = &boardSearchCache{}
	for i := 0; i < 4; i++ {
		c.store(key(i), make([]byte, boardSearchCacheBytes/5))
	}
	c.lookup(key(0))
	// This insertion needs two victims: 1 and 2, leaving the refreshed 0 and 3.
	c.store(key(4), make([]byte, boardSearchCacheBytes/2))
	if len(c.entries) != 3 || c.lookup(key(1)) != nil || c.lookup(key(2)) != nil || c.lookup(key(0)) == nil || c.lookup(key(3)) == nil {
		t.Fatal("multiple-victim LRU failed")
	}
	c.mu.Lock()
	total := 0
	for _, v := range c.entries {
		total += v.size
	}
	bytes, count, indexed := c.bytes, len(c.entries), c.lru.Len()
	c.mu.Unlock()
	if total != bytes || indexed != count {
		t.Fatalf("accounting bytes=%d want=%d lru=%d entries=%d", bytes, total, indexed, count)
	}
	// Invalidation removes only the changed session, including all of its queries.
	other := key(5)
	other.replyID = "other"
	c.store(other, []byte("{}"))
	changed := key(6)
	changed.revision++
	c.store(changed, []byte("{}"))
	if len(c.entries) != 2 || c.lookup(other) == nil || c.lookup(changed) == nil {
		t.Fatal("session invalidation crossed sessions or retained stale queries")
	}
}

func TestBoardSearchSettledWireShape(t *testing.T) {
	response := wswhiteboard.BoardSearchResponse{Complete: true}
	for _, kind := range []string{"board-item", "board-answer", "board-topic", "board-body", "board-entry", "board-panel"} {
		for _, anchor := range []string{"", "e1"} {
			for _, settled := range []bool{false, true} {
				if settled && kind != "board-item" && kind != "board-answer" {
					continue
				}
				response.Results = append(response.Results, wswhiteboard.BoardSearchHit{Kind: kind, Topic: "a", ID: "1", Entry: anchor, Settled: settled})
			}
		}
	}
	raw, err := encodeBoardSearch(context.Background(), response)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct{ Results []map[string]any }
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	for i, hit := range response.Results {
		value, present := wire.Results[i]["settled"]
		if present != hit.Settled || (present && value != true) {
			t.Fatalf("hit %+v wire %+v", hit, wire.Results[i])
		}
	}
	standard, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	var want any
	var got any
	if err := json.Unmarshal(standard, &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("custom encoding differs: %s vs %s", raw, standard)
	}
}
