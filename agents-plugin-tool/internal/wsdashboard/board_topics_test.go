package wsdashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestSplitBoardTopics(t *testing.T) {
	a := `<section class="topic" data-topic="a&amp;b" data-th="h1"><template><section>nested</section></template><input><div data-srcdoc="&lt;section&gt;"></div></section>`
	b := `<section class="topic closed" data-topic="b" data-th="h2"></section>`
	tail := `<template data-history-topic="older"><section class="topic" data-topic="older" data-th="h3"></section></template><div class="reply"><textarea></textarea></div>`
	got := splitBoardTopics("\n" + a + b + tail)
	if got == nil || !reflect.DeepEqual(got.order, []string{"a&b", "b"}) || got.topics["a&b"].HTML != a || got.topics["b"].Hash != "h2" {
		t.Fatalf("split = %+v", got)
	}
	// The shell excludes only direct topic sections, never deferred topics.
	if got.shell != "\n"+tail {
		t.Fatalf("shell = %q", got.shell)
	}
	for _, raw := range []string{
		`<section class="topic" data-topic="a"></section>`,
		a + a,
		a + `<div>interleaved</div>` + b,
		`<section class="topic" data-topic="a" data-th="h">`,
	} {
		if splitBoardTopics(raw) != nil {
			t.Errorf("accepted unsafe board %q", raw)
		}
	}
	if empty := splitBoardTopics(`<div class="reply"></div>`); empty == nil || len(empty.order) != 0 {
		t.Fatalf("empty board = %+v", empty)
	}
}

func TestBoardTopicsPreCanceledReturns503AndDoesNotPoison(t *testing.T) {
	f, _, _, _, _ := boardTopicsDemandFixture(t)
	boardTopicsDemandSet(f, "canceled-topic")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, "/s/livesession/board/topics?name=main", nil).WithContext(ctx)
	w := httptest.NewRecorder()
	f.d.handleBoardTopics(w, req, "livesession")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("pre-canceled status = %d, want %d (body=%q)", w.Code, http.StatusServiceUnavailable, w.Body.String())
	}

	boardTopicsDemandAnswer(t, boardTopicsDemandRequest(f.d), "canceled-topic")
}

func TestBoardTopicsCanceledDuringCacheWaitReturns503AndDoesNotPoison(t *testing.T) {
	f, _, _, _, _ := boardTopicsDemandFixture(t)
	boardTopicsDemandSet(f, "wait-topic")
	probeReq := httptest.NewRequest(http.MethodGet, "/s/livesession/board/topics?name=main", nil)
	lang, _ := requestLang(probeReq)
	theme := requestTheme(probeReq)
	src := f.d.sessionPageSourceWith("livesession", lang, theme, false, nil)
	src.onDemand = true
	page := f.d.cache.acquire(src.key, nil)
	pr, _ := f.d.cache.get(page, src, false)
	f.d.cache.release(src.key, page)
	status, etag := boardTopicsETag(pr, []string{"main"})
	if status != http.StatusOK || etag == "" {
		t.Fatalf("etag lookup = (%d, %q)", status, etag)
	}

	flight := &boardTopicsFlight{done: make(chan struct{})}
	boardTopicResponses.mu.Lock()
	if boardTopicResponses.flights == nil {
		boardTopicResponses.flights = make(map[string]*boardTopicsFlight)
	}
	boardTopicResponses.flights[etag] = flight
	boardTopicResponses.mu.Unlock()
	released := false
	releaseFlight := func() {
		if released {
			return
		}
		released = true
		boardTopicResponses.mu.Lock()
		delete(boardTopicResponses.flights, etag)
		delete(boardTopicResponses.entries, etag)
		close(flight.done)
		boardTopicResponses.mu.Unlock()
	}
	defer releaseFlight()

	ctx, cancel := context.WithCancel(context.Background())
	entered, done := make(chan struct{}), make(chan struct{})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/s/livesession/board/topics?name=main", nil).WithContext(boardTopicsWaitContext{Context: ctx, entered: entered})
	go func() {
		defer close(done)
		f.d.handleBoardTopics(w, req, "livesession")
	}()
	wstestutil.WaitSignal(t, "board topics cache waiter entered", entered)
	cancel()
	wstestutil.WaitSignal(t, "board topics canceled waiter returned", done)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("cache-wait canceled status = %d, want %d (body=%q)", w.Code, http.StatusServiceUnavailable, w.Body.String())
	}

	releaseFlight()
	boardTopicsDemandAnswer(t, boardTopicsDemandRequest(f.d), "wait-topic")
}
