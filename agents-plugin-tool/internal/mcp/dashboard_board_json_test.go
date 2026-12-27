package mcp

import (
	"fmt"
	"html/template"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestDashboardBoardJSONMutationReuseAndParity(t *testing.T) {
	t.Setenv("WS_MCP_NO_DASHBOARD", "1")
	f := newWhiteboardFixture(t)
	src := dashboardPageSource(t, nil, f.s.sessions.boards)
	src.boards.topicRenders = map[string]int{}
	counts := map[string]int{}
	src.boards.observe = func(stage string) { counts[stage]++ }
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	f.update(t, `<wb:topic name="active"><wb:body>Stable document</wb:body><wb:panel name="design" title="first">First body</wb:panel><wb:panel name="design" title="second">Second body</wb:panel><wb:log>Initial log</wb:log><wb:add class="policy"><wb:title>Question</wb:title><wb:option>a</wb:option><wb:option>b</wb:option></wb:add></wb:topic><wb:topic name="other"><wb:body>Other document</wb:body></wb:topic>`)
	read := func() wsdashboard.PageContent {
		t.Helper()
		p, ok, err := src.ReadPageBoardJSON(reg, "ko", nil)
		if err != nil || !ok || p.BoardProjection == nil {
			t.Fatalf("JSON page: ok=%t err=%v", ok, err)
		}
		if p.Board.Board != "" || p.BoardUnits != nil {
			t.Fatal("JSON read materialized legacy board")
		}
		return p
	}
	var before wsdashboard.PageContent
	for i := 0; i < 3; i++ {
		before = read()
	}
	if next := read(); next.BoardProjection != before.BoardProjection {
		t.Fatal("unchanged page missed JSON memo")
	}
	parity := func(p wsdashboard.PageContent) {
		t.Helper()
		legacy, ok, err := src.ReadPageLang(reg, "ko")
		if err != nil || !ok {
			t.Fatal("legacy page", err)
		}
		got, want := string(wswhiteboard.ThemeFrames(template.HTML(p.BoardProjection.AssembleBoardHTML()), "")), string(pageBoardHTML(legacy))
		if got != want {
			i := 0
			for i < len(got) && i < len(want) && got[i] == want[i] {
				i++
			}
			t.Fatalf("served JSON/legacy board differ at %d: lengths %d/%d; got=%q want=%q", i, len(got), len(want), got[max(0, i-50):min(len(got), i+160)], want[max(0, i-50):min(len(want), i+160)])
		}
		if !strings.Contains(got, `<template data-history-images=`) {
			t.Fatal("history image marker missing from shell")
		}
		if p.Board.Panels != legacy.Board.Panels {
			t.Fatal("panels differ")
		}
	}
	if counts["render/panel-body"] == 0 {
		t.Fatalf("fixture has no rendered panel: %v", counts)
	}
	parity(before)
	for _, command := range []string{
		`<wb:topic name="active"><wb:log>Appended log</wb:log></wb:topic>`,
		`<wb:topic name="active"><wb:relate topic="other"/><wb:state value="researching" owner="worker" eta_minutes="5"/></wb:topic>`,
	} {
		counts = map[string]int{}
		legacyCounts := topicRenderCounts(src)
		f.update(t, command)
		next := read()
		if delta, changed := next.BoardProjection.DeltaFrom(before.BoardProjection); !changed || len(delta.TopicUpserts) == 0 {
			t.Fatal("mutation produced no delta")
		}
		if counts["render/topic-html"] != 0 || counts["render/panel-body"] != 0 || counts["render/doc-body"] != 0 {
			t.Fatalf("untouched rich bodies rendered: %v", counts)
		}
		if !reflect.DeepEqual(legacyCounts, topicRenderCounts(src)) {
			t.Fatal("JSON read used legacy topic renderer")
		}
		parity(next)
		before = next
	}
	counts = map[string]int{}
	legacyCounts := topicRenderCounts(src)
	if err := f.s.sessions.boards.use(f.root, f.key, nil, true, func(slot *whiteboardSlot) error {
		return slot.board.Update(func(s *wswhiteboard.State) error {
			s.Items[0].Status = wswhiteboard.StatusAnswered
			s.Items[0].Answer = "a"
			s.Items[0].Settled = s.Seq
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	next := read()
	if _, changed := next.BoardProjection.DeltaFrom(before.BoardProjection); !changed {
		t.Fatal("item answer produced no delta")
	}
	if counts["render/topic-html"] != 0 || counts["render/panel-body"] != 0 || counts["render/doc-body"] != 0 || !reflect.DeepEqual(legacyCounts, topicRenderCounts(src)) {
		t.Fatalf("item mutation rendered untouched bodies: %v", counts)
	}
	parity(next)
	// Evict the source's real fragment entries by byte pressure. A subsequent
	// topic mutation must build evicted bodies afresh, rather than find stale
	// values in a second unbounded node map.
	for i := 0; i < 40; i++ {
		src.boards.nodes.put(fmt.Sprintf("churn:%d", i), wswhiteboard.NodeRender{Fragment: wswhiteboard.RenderedFragment{Kind: "node", HTML: strings.Repeat("x", 1<<20)}}, nil)
	}
	// Drop the higher-level current-board/topic memo as well: it legitimately
	// retains immutable current fragments independently of the historical LRU.
	src.boards.mu.Lock()
	clear(src.boards.jsonEntries)
	src.boards.mu.Unlock()
	counts = map[string]int{}
	f.update(t, `<wb:topic name="active"><wb:log>After eviction</wb:log></wb:topic>`)
	evicted := read()
	if counts["render/panel-body"] == 0 {
		t.Fatal("evicted panel body did not re-render")
	}
	if src.boards.nodes.bytes > boardNodeCacheMaxBytes || len(src.boards.nodes.entries) > boardNodeCacheMaxEntries {
		t.Fatal("source LRU exceeded caps")
	}
	parity(evicted)
}

func TestDashboardBoardJSONNodeLRUBounds(t *testing.T) {
	t.Parallel()

	var c boardNodeCache
	value := wswhiteboard.NodeRender{Fragment: wswhiteboard.RenderedFragment{Kind: "node", HTML: "small"}}
	c.put("keep", value, []string{"image.png"})
	for i := 0; i < boardNodeCacheMaxEntries-1; i++ {
		c.put(fmt.Sprint(i), value, nil)
	}
	if _, watch, ok := c.get("keep"); !ok || !slices.Equal(watch, []string{"image.png"}) {
		t.Fatal("cache lost value/watch")
	}
	c.put("new", value, nil)
	if _, _, ok := c.get("0"); ok {
		t.Fatal("least recently used entry survived")
	}
	if _, _, ok := c.get("keep"); !ok {
		t.Fatal("recent hit was evicted")
	}
	for i := 0; i < 100; i++ {
		v := value
		v.Fragment.HTML = strings.Repeat("x", 1<<20)
		c.put(fmt.Sprintf("large:%d", i), v, nil)
		if c.bytes > boardNodeCacheMaxBytes || len(c.entries) > boardNodeCacheMaxEntries {
			t.Fatal("LRU exceeded caps")
		}
	}
	if _, _, ok := c.get("keep"); ok {
		t.Fatal("byte churn did not evict old small value")
	}
	// A miss must render afresh; a different asset namespace cannot find it.
	c.put("assets/1/node", value, nil)
	if _, _, ok := c.get("assets/2/node"); ok {
		t.Fatal("asset revision reused stale entry")
	}
	c.forget("assets/")
	if _, _, ok := c.get("assets/1/node"); ok {
		t.Fatal("forget retained entry")
	}
}

func TestDashboardBoardJSONWatchAndAssetNamespaces(t *testing.T) {
	t.Setenv("WS_MCP_NO_DASHBOARD", "1")
	f := newWhiteboardFixture(t)
	src := dashboardPageSource(t, nil, f.s.sessions.boards)
	counts := map[string]int{}
	src.boards.observe = func(stage string) { counts[stage]++ }
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	mustWrite(t, f.root, "a.png", "image")
	f.update(t, `<wb:topic name="A"><wb:body>![image](a.png)</wb:body></wb:topic><wb:topic name="B"><wb:log>one</wb:log></wb:topic>`)
	read := func() wsdashboard.PageContent {
		t.Helper()
		p, ok, err := src.ReadPageBoardJSON(reg, "", nil)
		if err != nil || !ok {
			t.Fatal(err)
		}
		return p
	}
	for i := 0; i < 3; i++ {
		read()
	}
	f.update(t, `<wb:topic name="B"><wb:log>two</wb:log></wb:topic>`)
	p := read()
	if !slices.Contains(p.Watch, filepath.Join(f.root, "a.png")) {
		t.Fatal("topic reuse lost image watch")
	}
	before := maps.Clone(counts)
	assets := snapshotMemoRoot(t)
	defer wsdevassets.Revert()
	wsdevassets.Swap(assets)
	read()
	if counts["render/panel-body"] <= before["render/panel-body"] {
		t.Fatal("asset revision reused body cache")
	}
}
