package mcp

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// seedIndexBoard installs an other topic with a summary body and a
// summaryless topic carrying only a panel and an open item.
func seedIndexBoard(t *testing.T, f *executeFixture) {
	t.Helper()
	seedLeadBoard(t, f.server, f.key, `<wb:topic name="other"><wb:log>OTHER-SECRET-BODY</wb:log><wb:add class="policy"><wb:title>Other ask</wb:title></wb:add></wb:topic>`+
		`<wb:topic name="bare"><wb:panel name="barepanel" title="Bare recap">BARE-PANEL-BODY</wb:panel><wb:add class="check"><wb:title>Bare open</wb:title></wb:add></wb:topic>`)
}

func indexTopicByStem(t *testing.T, topics []boardIndexTopic, stem string) boardIndexTopic {
	t.Helper()
	for _, tp := range topics {
		if tp.Topic == stem {
			return tp
		}
	}
	t.Fatalf("topic %q missing from %+v", stem, topics)
	return boardIndexTopic{}
}

func indexSummaryByStem(t *testing.T, topics []boardIndexTopicSummary, stem string) boardIndexTopicSummary {
	t.Helper()
	for _, tp := range topics {
		if tp.Topic == stem {
			return tp
		}
	}
	t.Fatalf("topic %q missing from other_open %+v", stem, topics)
	return boardIndexTopicSummary{}
}

func TestWhiteboardExecuteIndexJSON(t *testing.T) {
	f := newExecuteFixture(t)
	seedIndexBoard(t, f)
	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	mcpResearchText(t, w.update("plan", executeCommands), false)
	w.proc.reply("## Changes\n- Added the check and panel.")
	raw := mcpResearchText(t, call.await(t), false)
	got := executeResult(t, call.result, false)
	if got.BoardIndex == nil {
		t.Fatalf("terminal JSON lacks board_index: %+v", got)
	}
	// Post-commit: the touched topic and its new panel/item are present.
	design := indexTopicByStem(t, got.BoardIndex.Touched, "design")
	if len(design.Panels) != 1 || design.Panels[0].ID == "" || design.Panels[0].Title != "plan" ||
		len(design.OpenItems) != 1 || design.OpenItems[0].ID != 41 || design.OpenItems[0].Kind != "check" || design.OpenItems[0].Title != "First" {
		t.Fatalf("touched design = %+v", design)
	}
	// Other topics ride along as summaries: open item IDs only, no panels.
	other := indexSummaryByStem(t, got.BoardIndex.OtherOpen, "other")
	if len(other.OpenItemIDs) != 1 {
		t.Fatalf("other summary = %+v", other)
	}
	bare := indexSummaryByStem(t, got.BoardIndex.OtherOpen, "bare")
	if len(bare.OpenItemIDs) != 1 {
		t.Fatalf("summaryless bare summary = %+v", bare)
	}
	// Metadata-only: no summary, panel body, or recap text anywhere.
	for _, leak := range []string{"OTHER-SECRET-BODY", "BARE-PANEL-BODY", "Bare recap"} {
		if strings.Contains(raw, leak) {
			t.Fatalf("board_index leaked %q: %s", leak, raw)
		}
	}
	f.checkDelivery(t, w, 0)
}

func TestWhiteboardExecuteIndexText(t *testing.T) {
	f := newExecuteFixture(t)
	args := executeArgs()
	delete(args, "format")
	call := f.execute(t, context.Background(), args)
	w := f.worker(t, call)
	mcpResearchText(t, w.update("plan", executeCommands), false)
	w.proc.reply("## Changes\n- Added the check and panel.")
	text := mcpResearchText(t, call.await(t), false)
	keyAt := strings.Index(text, "plan: completed")
	indexAt := strings.Index(text, "\nboard_index:\n- design [")
	reportAt := strings.Index(text, "\nreport:\n")
	if keyAt < 0 || indexAt < 0 || reportAt < 0 || !(keyAt < indexAt && indexAt < reportAt) ||
		!strings.Contains(text, "panels=p1=plan items=(41)check:First") ||
		!strings.HasSuffix(text, "Added the check and panel.") {
		t.Fatalf("text ordering wrong:\n%s", text)
	}
	f.checkDelivery(t, w, 0)
}

func TestWhiteboardExecuteIndexNoopCurrentTopics(t *testing.T) {
	f := newExecuteFixture(t)
	seedIndexBoard(t, f)
	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	w.readBoard(t)
	w.proc.reply("## Changes\nNothing needed.")
	got := executeResult(t, call.await(t), false)
	if got.Status != "noop" || got.BoardIndex == nil || len(got.BoardIndex.Touched) != 0 {
		t.Fatalf("noop index = %+v", got)
	}
	// A clean no-op still reports the current other open topics.
	indexSummaryByStem(t, got.BoardIndex.OtherOpen, "other")
	indexSummaryByStem(t, got.BoardIndex.OtherOpen, "bare")
	f.checkDelivery(t, w, 0)
}

func TestWhiteboardExecuteIndexDetached(t *testing.T) {
	f := newExecuteFixture(t)
	args := executeArgs()
	args["async"] = true
	call := f.execute(t, context.Background(), args)
	w := f.worker(t, call)
	f.detach(t, call, w, false)
	mcpResearchText(t, w.update("plan", executeCommands), false)
	w.proc.reply("## Changes\n- Added the check and panel.")
	got := f.mailed(t, w)
	if got.BoardIndex == nil {
		t.Fatalf("detached completion lacks board_index: %+v", got)
	}
	design := indexTopicByStem(t, got.BoardIndex.Touched, "design")
	if len(design.OpenItems) != 1 || design.OpenItems[0].ID != 41 {
		t.Fatalf("detached touched = %+v", design)
	}
}

func TestBoardExecutionTouchedTopicsFromCommittedEffects(t *testing.T) {
	p, _, _, err := parseBoardExecution("board-key", map[string]any{
		"intents": map[string]any{"plan": "Move and panel.", "skip": "Leave it."}, "format": "json"})
	if err != nil {
		t.Fatal(err)
	}
	// Committed move: destination is Topic, source is Before; both count.
	p.items["plan"].observe(wswhiteboard.Outcome{Effects: []wswhiteboard.Effect{
		{Kind: "item", Field: "topic", Topic: "dest", Before: "src", ID: 7},
		{Kind: "panel", Topic: "panel-topic", PanelID: "p1"},
	}}, true, nil, nil)
	// Uncommitted effects never touch.
	p.items["skip"].observe(wswhiteboard.Outcome{Effects: []wswhiteboard.Effect{
		{Kind: "item", Field: "topic", Topic: "ghost-dest", Before: "ghost-src", ID: 8},
	}}, false, nil, nil)
	p.mu.Lock()
	touched := p.touchedTopicsLocked()
	p.mu.Unlock()
	for _, want := range []string{"dest", "src", "panel-topic"} {
		if !touched[want] {
			t.Fatalf("touched = %v, want %q included", touched, want)
		}
	}
	for _, unwanted := range []string{"ghost-dest", "ghost-src"} {
		if touched[unwanted] {
			t.Fatalf("touched = %v, uncommitted %q included", touched, unwanted)
		}
	}
}

func TestWhiteboardExecuteIndexRestore(t *testing.T) {
	f := newExecuteFixture(t)
	var xml strings.Builder
	xml.WriteString(`<wb:topic name="bare"><wb:panel name="barepanel" title="Bare recap">BARE-PANEL-BODY</wb:panel><wb:add class="check"><wb:title>Bare open</wb:title></wb:add></wb:topic>`)
	for i := 0; i < 15; i++ {
		fmt.Fprintf(&xml, `<wb:topic name="topic-%02d"><wb:log>summary-%d SECRET-BODY</wb:log></wb:topic>`, i, i)
	}
	seedLeadBoard(t, f.server, f.key, xml.String())
	render := HostedRender{Harness: wsagent.BackendClaude, Boards: f.boards, Records: f.owner, Conversation: wsmailbox.ReplyID(f.key)}

	check := func(source, text string) {
		t.Helper()
		if !strings.Contains(text, "\n### Whiteboard topics\n") || !strings.Contains(text, "- bare [") ||
			!strings.Contains(text, "panels=") || !strings.Contains(text, "items=(") ||
			!strings.Contains(text, " more open topics — call ") || !strings.Contains(text, "/whiteboard.explore") {
			t.Fatalf("%s lacks bounded index section:\n%.1200s", source, text)
		}
		if strings.Count(text, "- topic-") > 15 || strings.Contains(text, "SECRET-BODY") || strings.Contains(text, "BARE-PANEL-BODY") {
			t.Fatalf("%s leaked bodies or topic cap:\n%.1200s", source, text)
		}
	}
	for _, cause := range []string{"compaction", "restart"} {
		bundle, err := RenderHostedRestoreBundle(os.Environ(), f.root, render, f.key, cause, nil)
		if err != nil {
			t.Fatal(err)
		}
		check("restore "+cause, bundle)
	}
	start, err := RenderHostedLeadStartState(os.Environ(), f.root, render, f.key)
	if err != nil {
		t.Fatal(err)
	}
	check("start", start.Text)
	for _, name := range []string{"workflow_state", "workflow_manual"} {
		body := mcpResearchText(t, executeRPC(context.Background(), f.server, name, map[string]any{"session_key": f.key}), false)
		check(name, body)
	}
}

func TestWhiteboardIndexRestoreOptOutKeepsSummaries(t *testing.T) {
	f := newParallelWhiteboardFixture(t)
	ordinaryToolInventory(t, f.s)
	f.update(t, `<wb:topic name="plain"><wb:log>SummaryBodyText</wb:log></wb:topic>`)
	state := f.call(t, "workflow_state", map[string]any{})
	if !strings.Contains(state, "- plain: SummaryBodyText") || strings.Contains(state, "[discussing]") {
		t.Fatalf("opt-out state lost summaries: %q", state)
	}
}

type indexObserver struct {
	mu     sync.Mutex
	stages map[string]int
	rows   int
}

func (o *indexObserver) reset() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.stages = map[string]int{}
	o.rows = 0
}

func (o *indexObserver) count(stage string) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.stages[stage]
}

func (o *indexObserver) rowCount() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.rows
}

func (o *indexObserver) options(boards *WhiteboardStores) {
	boards.options.Observe = func(stage string) {
		o.mu.Lock()
		defer o.mu.Unlock()
		if o.stages == nil {
			o.stages = map[string]int{}
		}
		o.stages[stage]++
	}
	boards.options.ObserveRows = func(stage string, n int) {
		o.mu.Lock()
		defer o.mu.Unlock()
		o.rows += n
	}
}

func TestWhiteboardIndexRestoreColdWarmObserver(t *testing.T) {
	f := newExecuteFixture(t)
	var obs indexObserver
	obs.options(f.boards)
	seedLeadBoard(t, f.server, f.key, `<wb:topic name="bare"><wb:panel name="barepanel" title="Bare recap">BARE-PANEL-BODY</wb:panel><wb:add class="check"><wb:title>Bare open</wb:title></wb:add></wb:topic>`)

	state := func() string {
		return mcpResearchText(t, executeRPC(context.Background(), f.server, "workflow_state", map[string]any{"session_key": f.key}), false)
	}
	obs.reset()
	first := state()
	if !strings.Contains(first, "- bare [") || strings.Contains(first, "BARE-PANEL-BODY") {
		t.Fatalf("warm state lacks index or leaked body:\n%.800s", first)
	}
	if obs.count("entries-full-load") != 0 || obs.count("state-snapshot") != 0 {
		t.Fatalf("warm restore stages = entries-full-load %d state-snapshot %d, want 0/0", obs.count("entries-full-load"), obs.count("state-snapshot"))
	}
	obs.reset()
	if again := state(); again != first {
		t.Fatal("warm repeat differs")
	}
	if obs.rowCount() != 0 {
		t.Fatalf("warm repeat read %d entry rows", obs.rowCount())
	}

	// Cold: a fresh shared store over the same dashboard dir must render
	// the same index without a full history load, and repeat warm.
	_ = f.boards.Close()
	f.boards = NewWhiteboardStores(f.dir, nil)
	obs.options(f.boards)
	f.server.sessions.boards = f.boards
	obs.reset()
	cold := state()
	if cold != first {
		t.Fatalf("cold state differs:\ncold %.800s\nwarm %.800s", cold, first)
	}
	if obs.count("entries-full-load") != 0 || obs.count("state-snapshot") != 0 {
		t.Fatalf("cold restore stages = entries-full-load %d state-snapshot %d, want 0/0", obs.count("entries-full-load"), obs.count("state-snapshot"))
	}
	obs.reset()
	if again := state(); again != cold {
		t.Fatal("cold warm-repeat differs")
	}
	if obs.rowCount() != 0 {
		t.Fatalf("cold warm-repeat read %d entry rows", obs.rowCount())
	}
}
