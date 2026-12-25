package mcp

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

type pageProjectionObserver struct {
	mu     sync.Mutex
	stages map[string]int
	rows   map[string]int
}

func (o *pageProjectionObserver) stage(s string) { o.mu.Lock(); defer o.mu.Unlock(); o.stages[s]++ }
func (o *pageProjectionObserver) row(s string, n int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.rows[s] += n
}
func (o *pageProjectionObserver) reset() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.stages = map[string]int{}
	o.rows = map[string]int{}
}
func (o *pageProjectionObserver) check(t *testing.T, maxRows int) {
	t.Helper()
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, s := range []string{"state-snapshot", "entries-full-load", "display-summary-rebuild"} {
		if o.stages[s] != 0 {
			t.Fatalf("%s=%d", s, o.stages[s])
		}
	}
	n := 0
	for _, v := range o.rows {
		n += v
	}
	t.Logf("decoded rows=%d stages=%v rows=%v", n, o.stages, o.rows)
	if n > maxRows {
		t.Fatalf("row bound %d > %d", n, maxRows)
	}
}

// A real close/reopen validates the stamped cold-load path through the MCP
// registry, including its related-agent indexing and retirement hooks.
func TestDashboardProjectionColdAndWarmBounded(t *testing.T) {
	f := newWhiteboardFixture(t)
	at := "2026-12-06T00:00:00Z"
	state := wswhiteboard.State{Seq: 900, LoadedAt: at, Counter: 24, PanelCounter: 12, Labels: map[string]string{}}
	oldIDs := []string{}
	for i := 0; i < 12; i++ {
		name := fmt.Sprintf("long-%02d", i)
		doc := wswhiteboard.TopicDoc{Name: name}
		state.Labels[name] = "Label " + name
		state.Items = append(state.Items, wswhiteboard.Item{ID: i + 1, Topic: name, Status: wswhiteboard.StatusOpen, Class: "policy", Title: fmt.Sprintf("Open %d", i), Changed: 1, ReaskedAt: at})
		state.Items = append(state.Items, wswhiteboard.Item{ID: i + 13, Topic: name, Status: "answered", Class: "check", Title: "Answered", Answer: "yes"})
		for j := 0; j < 460; j++ {
			state.EntrySeq++
			e := wswhiteboard.Entry{ID: fmt.Sprintf("e%d", state.EntrySeq), Kind: wswhiteboard.EntrySystem, Seq: 900, At: at, Text: fmt.Sprintf("history %d/%d", i, j)}
			if j == 0 {
				e.Kind = wswhiteboard.EntryPanel
				e.PanelID = fmt.Sprintf("p%d", i+1)
				e.PanelName = "current"
				e.Text = "<p>Old current panel</p>"
				oldIDs = append(oldIDs, e.ID)
			}
			if j == 1 {
				e.ItemID = i + 1
				e.Text = fmt.Sprintf("Item {{%d}} added [policy]: question.", i+1)
			}
			if j == 3 {
				e.Kind = wswhiteboard.EntryPanel
				e.PanelID = fmt.Sprintf("p%d", i+1)
				e.PanelName = "current"
				e.Text = "<p>Old current panel v2</p>"
			}
			if j == 2 {
				e.Kind = wswhiteboard.EntryAgent
				e.Text = "Old agent"
			}
			if j == 459 {
				e.Text = `Recent <ws:wref e="1"/> <ws:wref q="1"/>`
			}
			doc.Entries = append(doc.Entries, e)
		}
		if i >= 8 {
			state.ClosedTopics = append(state.ClosedTopics, name)
		}
		state.Topics = append(state.Topics, doc)
	}
	dir := f.s.sessions.boards.dashboardDir
	if err := f.s.sessions.boards.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := wswhiteboard.CreateBoardDB(f.pageDir(), &state, wswhiteboard.BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetHold(1, true); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	registry := NewWhiteboardStores(dir, nil)
	t.Cleanup(func() {
		if err := registry.Close(); err != nil {
			t.Error(err)
		}
	})
	observer := &pageProjectionObserver{}
	observer.reset()
	registry.options.Observe = observer.stage
	registry.options.ObserveRows = observer.row
	src := dashboardPageSource(t, nil, registry)
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	page, ok, err := src.ReadPageLangTiming(reg, "en", nil)
	if err != nil || !ok {
		t.Fatalf("cold read: %v %v", ok, err)
	}
	observer.check(t, 12*(wswhiteboard.DisplayTail+8))
	if page.Board.Board != "" || page.BoardUnits == nil || page.BoardUnits.SerializationCount() != 0 {
		t.Fatal("ReadPageLangTiming materialized aggregate board")
	}
	if !page.HasBoard || page.BoardUnits == nil {
		t.Fatal("missing board")
	}
	if page.BoardTargets.Resolve("e2") == "" {
		t.Fatal("old entry destination missing")
	}
	system, ok := page.SystemEntries.Lookup("e2")
	if !ok || system.ItemID != 1 {
		t.Fatalf("old system authority: %+v %v", system, ok)
	}
	refs := page.ResolveReferences(`<ws:wref e="2"/>`)
	if !refs["e:e2"].Resolved {
		t.Fatal("conversation reference missing")
	}
	// Selected old targets are cached before the unchanged-generation assertion.
	for _, id := range oldIDs {
		_ = page.BoardTargets.Resolve(id)
	}
	observer.reset()
	for i := 0; i < 3; i++ {
		next, ok, err := src.ReadPageLangTiming(reg, "en", nil)
		if err != nil || !ok || next.Board != page.Board {
			t.Fatalf("warm read: %v %v", ok, err)
		}
		_, _ = next.SystemEntries.Lookup("e2")
		_ = next.ResolveReferences(`<ws:wref e="2"/>`)
	}
	observer.check(t, 0)
	// Only now load complete history as the differential oracle.
	key, _, full, ok, err := src.lookupRecordMode(reg, boardReadFull, true, false)
	if err != nil || !ok {
		t.Fatal(err)
	}
	want, ok := src.renderBoardNow(key, full, reg.ReplyID, "en")
	if !ok || page.Board != want.regions || !reflect.DeepEqual(page.BoardUnits, want.units) {
		t.Fatal("projection regions/units/data-th differ from full render")
	}
	if page.Seq != full.Whiteboard.Seq || page.BoardIncarnation != full.Whiteboard.LoadedAt || !reflect.DeepEqual(page.Reasked, full.Whiteboard.ReaskTimes()) || !reflect.DeepEqual(page.BoardItemStates, wsdashboard.BoardItemStates(full.Whiteboard)) {
		t.Fatal("page metadata differs")
	}
	targets := wsdashboard.BoardNavigationTargets(full.Whiteboard)
	for _, id := range append(oldIDs, "e2", "item-1", "item-13", "p1", "e999999", "missing") {
		if got := page.BoardTargets.Resolve(id); got != targets[id] {
			t.Fatalf("target %s: %s != %s", id, got, targets[id])
		}
	}
	for _, doc := range full.Whiteboard.Topics {
		for _, e := range doc.Entries[:3] {
			got, ok := page.SystemEntries.Lookup(e.ID)
			if ok != (e.Kind == wswhiteboard.EntrySystem) || ok && !reflect.DeepEqual(got, e) {
				t.Fatalf("system entry %s differs", e.ID)
			}
		}
	}
	allRefs := wswhiteboard.NewReferenceLookup(full.Whiteboard)
	for key, got := range page.References {
		if got != allRefs[key] {
			t.Fatalf("board ref %s differs", key)
		}
	}
	for _, id := range []string{"1", "2", "460", "461"} {
		lookup := page.ResolveReferences(fmt.Sprintf(`<ws:wref e="%s"/>`, id))
		if lookup["e:e"+id] != allRefs["e:e"+id] {
			t.Fatalf("reference e%s differs", id)
		}
	}
	e := wsdashboard.ConvEntry{Answers: []wsinbox.AnswerLine{{IDs: "1,13", Value: "yes"}}, Mentions: []wsinbox.Mention{{Topic: "old", Entry: "e2"}, {ID: "1"}}}
	e.BoardTargets = page.BoardTargets
	answer, mention := e.AnswerChips(), e.MentionChips()
	e.BoardTargets = targets
	if !reflect.DeepEqual(answer, e.AnswerChips()) || !reflect.DeepEqual(mention, e.MentionChips()) {
		t.Fatal("conversation chips differ")
	}
	in := servedViewInput(full, reg.ReplyID)
	in.Agents = src.boardAgents(reg.ReplyID)
	in.Closed = &wswhiteboard.ClosedWindow{From: 0, N: 12}
	view := wswhiteboard.BuildView(full.Whiteboard, in)
	view.Lang = "en"
	closed, err := wswhiteboard.RenderClosedTopics(view)
	if err != nil {
		t.Fatal(err)
	}
	gotClosed, ok := src.ReadClosedTopics(reg, "en", 0, 12)
	if !ok || gotClosed != closed {
		t.Fatal("lazy closed-topic output differs")
	}
	// Source-owned functions must stay out of transport JSON.
	if raw, err := json.Marshal(page); err != nil || strings.Contains(string(raw), "ResolveReferences") {
		t.Fatalf("page JSON: %v", err)
	}
}

// Readers with no board dependency must not open an existing board at all.
func TestDashboardRecordModesAvoidUnneededBoardReads(t *testing.T) {
	f := newWhiteboardFixture(t)
	f.update(t, `<wb:topic name="topic"><wb:log>question</wb:log></wb:topic>`)
	src := dashboardPageSource(t, nil, f.s.sessions.boards)
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	for _, mode := range []boardReadMode{boardReadNone, boardReadMetadata, boardReadDisplay, boardReadFull} {
		_, _, rec, ok, err := src.lookupRecordMode(reg, mode, true, false)
		if err != nil || !ok {
			t.Fatalf("mode %d: %v", mode, err)
		}
		switch mode {
		case boardReadNone:
			if rec.Whiteboard != nil || rec.boardDisplay != nil || rec.boardInstance != 0 {
				t.Fatal("none read board")
			}
		case boardReadMetadata:
			if rec.Whiteboard == nil || rec.boardDisplay != nil {
				t.Fatal("missing metadata")
			}
			for _, d := range rec.Whiteboard.Topics {
				if len(d.Entries) != 0 {
					t.Fatal("metadata has history")
				}
			}
		case boardReadDisplay:
			if rec.Whiteboard != nil || rec.boardDisplay == nil {
				t.Fatal("display cloned state")
			}
		case boardReadFull:
			if rec.Whiteboard == nil || len(rec.Whiteboard.Topics[0].Entries) == 0 {
				t.Fatal("full omitted entries")
			}
		}
	}
}

func TestDashboardSessionUnheldAcknowledgements(t *testing.T) {
	f := newWhiteboardFixture(t)
	state := wswhiteboard.State{Items: []wswhiteboard.Item{
		{ID: 1, Topic: "t", Class: "policy", Status: "open"},
		{ID: 2, Topic: "t", Class: "technical", Status: "open"},
		{ID: 3, Topic: "t", Class: "announced", Status: "open"},
		{ID: 4, Topic: "t", Class: "announced", Status: "answered"},
	}, Counter: 4}
	dir := f.s.sessions.boards.dashboardDir
	if err := f.s.sessions.boards.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := wswhiteboard.CreateBoardDB(f.pageDir(), &state, wswhiteboard.BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetHold(2, true); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	registry := NewWhiteboardStores(dir, nil)
	t.Cleanup(func() { _ = registry.Close() })
	src := dashboardPageSource(t, nil, registry)
	got, ok, err := src.ReadSession(wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root})
	if err != nil || !ok {
		t.Fatalf("read: %v %v", ok, err)
	}
	if got.CountPolicy != 1 || got.OpenAskIDs != "1" || got.OpenUnheldAskIDs != "1" || got.CountUnheldAcks != 1 || got.OpenAckIDs != "3" {
		t.Fatalf("counts: %+v", got)
	}
}
