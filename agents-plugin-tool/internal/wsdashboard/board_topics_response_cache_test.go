package wsdashboard

import (
	"fmt"
	"net/http"
	"net/http/httptest"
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
	raw := c.answer(key, marshal, now)
	c.answer(key, marshal, now)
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
		c.answer(fmt.Sprint(i), func() []byte { return make([]byte, 300000) }, now)
	}
	if len(c.entries) > 16 || c.bytes > 4<<20 {
		t.Fatal("unbounded cache")
	}
	c.answer("idle", func() []byte { return nil }, now.Add(boardTopicsResponseIdle))
	if len(c.entries) != 1 {
		t.Fatal("idle entries retained")
	}
	c.answer("oversized", func() []byte { return make([]byte, boardTopicsResponseMaxBytes+1) }, now.Add(boardTopicsResponseIdle))
	if len(c.entries) != 1 {
		t.Fatal("oversized response cached")
	}
}
