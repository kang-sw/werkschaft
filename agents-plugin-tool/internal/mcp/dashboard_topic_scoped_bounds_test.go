package mcp

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// A real registry close/reopen proves every /topic mode admits only metadata
// and reads requested-topic rows plus explicit point lookups.
func TestDashboardTopicHydrationColdBoundEveryMode(t *testing.T) {
	f := newWhiteboardFixture(t)
	dir := f.s.sessions.boards.dashboardDir
	if err := f.s.sessions.boards.Close(); err != nil {
		t.Fatal(err)
	}
	state := wswhiteboard.State{Seq: 12, LoadedAt: "2026-12-06T00:00:00Z", PanelCounter: 1}
	for i := 0; i < 3; i++ {
		doc := wswhiteboard.TopicDoc{Name: fmt.Sprint("t", i)}
		for j := 0; j < 1800; j++ {
			state.EntrySeq++
			e := wswhiteboard.Entry{ID: fmt.Sprint("e", state.EntrySeq), Seq: 2, Kind: wswhiteboard.EntrySystem, Text: fmt.Sprint("row ", j)}
			if i == 0 && j == 0 {
				e.Seq = 1
				e.Kind = wswhiteboard.EntryPanel
				e.PanelID = "p1"
				e.PanelName = "plan"
				e.Text = "old panel"
			}
			doc.Entries = append(doc.Entries, e)
		}
		state.Topics = append(state.Topics, doc)
	}
	db, err := wswhiteboard.CreateBoardDB(f.pageDir(), &state, wswhiteboard.BoardDBOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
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
	registry.options.Observe, registry.options.ObserveRows = observer.stage, observer.row
	src := dashboardPageSource(t, nil, registry)
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	var fullViews, topicViews int
	src.SetTopicHistoryObserver(func(stage string) {
		if stage == "build-view/full" || stage == "build-projected-view/full" {
			fullViews++
		}
		if stage == "build-topic-view" {
			topicViews++
		}
	})
	queries := []struct {
		q          topicReadRequest
		maxPayload int
	}{
		{topicReadRequest{Mode: "full", Names: []string{"t0"}}, 1800},
		{topicReadRequest{Mode: "tail", Names: []string{"t0"}, Tail: 7}, 8},
		{topicReadRequest{Mode: "range", Names: []string{"t0"}, Range: wsdashboard.TopicRangeQuery{Before: true, Cursor: 1801, Limit: 7}}, 7},
		{topicReadRequest{Mode: "entry", Names: []string{"t0"}, Entry: "e1"}, 1},
		{topicReadRequest{Mode: "full", Target: "p1"}, 0}, // already-cached full-topic answer
	}
	for _, query := range queries {
		observer.reset()
		before := topicViews
		first, ok := src.readTopicRequest(reg, "en", query.q)
		if !ok || len(first) != 1 {
			t.Fatalf("%s missing", query.q.Mode)
		}
		observer.mu.Lock()
		payload := observer.rows["entry-point-read"] + observer.rows["entry-range-read"] + observer.rows["topic-entries-read"]
		for _, stage := range []string{"state-snapshot", "entries-full-load", "display-summary-rebuild"} {
			if observer.stages[stage] != 0 {
				t.Errorf("%s %s=%d", query.q.Mode, stage, observer.stages[stage])
			}
		}
		t.Logf("%s payload rows=%d derived facts=%d tail shells=%d topic views=%d", query.q.Mode, payload, observer.rows["range-facts-read"], observer.rows["tail-shells-read"], topicViews-before)
		observer.mu.Unlock()
		if payload > query.maxPayload {
			t.Fatalf("%s payload bound %d>%d", query.q.Mode, payload, query.maxPayload)
		}
		if topicViews-before > 1 || fullViews != 0 {
			t.Fatalf("topic views=%d full=%d", topicViews-before, fullViews)
		}
		observer.reset()
		second, ok := src.readTopicRequest(reg, "en", query.q)
		if !ok || !reflect.DeepEqual(first, second) {
			t.Fatal("memo changed bytes")
		}
		observer.check(t, 0)
	}
	// A different target that owns no cached topic still resolves through exactly
	// one point read, then loads that topic alone.
	observer.reset()
	got, ok := src.ReadTopicHistory(reg, "en", nil, "e2000")
	if !ok || len(got) != 1 || got[0].Name != "t1" {
		t.Fatal("entry point target")
	}
	observer.mu.Lock()
	if observer.rows["entry-point-read"] != 1 || observer.rows["topic-entries-read"] != 1800 {
		t.Errorf("target rows=%v", observer.rows)
	}
	observer.mu.Unlock()
}
