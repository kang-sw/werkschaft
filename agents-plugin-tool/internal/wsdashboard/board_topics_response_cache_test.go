package wsdashboard

import (
	"context"
	"fmt"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestBoardTopicsEarlyValidatorAndCache(t *testing.T) {
	pr := pageRender{ok: true, regions: regionSet{}, board: splitBoardTopics(
		`<section class="topic" data-topic="a" data-th="h1">body</section>`)}
	_, key := boardTopicsETag(pr, []string{"a"})
	_, normalized := boardTopicsETag(pr, []string{"unknown", "a", "a"})
	if key != normalized {
		t.Fatal("names not normalized")
	}
	var c boardTopicsResponseCache
	calls := 0
	marshal := func() []byte { calls++; _, raw := boardTopicsAnswer(pr, []string{"a"}); return raw }
	now := time.Now()
	raw := c.answer(context.Background(), key, marshal, now)
	c.answer(context.Background(), key, marshal, now)
	if calls != 1 {
		t.Fatal("cache marshaled twice")
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("If-None-Match", key)
	w := httptest.NewRecorder()
	serveRevalidatedJSONWithETag(w, r, nil, key)
	if w.Code != 304 || w.Body.Len() != 0 {
		t.Fatal("not an early 304")
	}
	if len(raw) == 0 {
		t.Fatal("empty JSON")
	}
	topic := pr.board.topics["a"]
	topic.Hash = "h2"
	pr.board.topics["a"] = topic
	_, changed := boardTopicsETag(pr, []string{"a"})
	if key == changed {
		t.Fatal("hash change retained validator")
	}
	for i := 0; i < 20; i++ {
		c.answer(context.Background(), fmt.Sprint(i), func() []byte { return make([]byte, 300000) }, now)
	}
	if len(c.entries) > 16 || c.bytes > 4<<20 {
		t.Fatal("unbounded cache")
	}
	c.answer(context.Background(), "idle", func() []byte { return nil }, now.Add(boardTopicsResponseIdle))
	if len(c.entries) != 1 {
		t.Fatal("idle entries retained")
	}
	c.answer(context.Background(), "oversized", func() []byte { return make([]byte, boardTopicsResponseMaxBytes+1) }, now.Add(boardTopicsResponseIdle))
	if len(c.entries) != 1 {
		t.Fatal("oversized response cached")
	}
}

// Done records entry into the flight select without a timing guess.
type boardTopicsWaitContext struct {
	context.Context
	entered chan struct{}
}

func (c boardTopicsWaitContext) Done() <-chan struct{} { close(c.entered); return c.Context.Done() }

func TestBoardTopicsConcurrentMiss(t *testing.T) {
	var c boardTopicsResponseCache
	now := time.Now()
	c.answer(context.Background(), "hot", func() []byte { return []byte("hot") }, now)
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	go func() {
		defer close(done)
		c.answer(context.Background(), "cold", func() []byte { calls.Add(1); close(started); <-release; return []byte("cold") }, now)
	}()
	wstestutil.WaitSignal(t, "assembly entered", started)
	defer func() { close(release); wstestutil.WaitSignal(t, "assembly joined", done) }()
	hit := make(chan struct{})
	go func() {
		defer close(hit)
		c.answer(context.Background(), "hot", func() []byte { panic("cached hit rebuilt") }, now)
	}()
	wstestutil.WaitSignal(t, "unrelated cached hit", hit)
	ctx, cancel := context.WithCancel(context.Background())
	entered, waited := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(waited)
		c.answer(boardTopicsWaitContext{ctx, entered}, "cold", func() []byte { calls.Add(1); return nil }, now)
	}()
	wstestutil.WaitSignal(t, "singleflight waiter entered", entered)
	cancel()
	wstestutil.WaitSignal(t, "cancelled waiter returned", waited)
	if calls.Load() != 1 {
		t.Fatal("duplicate assembly")
	}
}
