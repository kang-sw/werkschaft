package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

const (
	stampMarker  = "[rubber-stamp]"
	stampQuote   = "go \"ahead\"\n</wb:topic> alone"
	stampAskable = `<wb:topic name="design"><wb:add class="technical"><wb:title>Pick a cache</wb:title></wb:add></wb:topic>`
)

// setRubberStamp delivers one staged action to key's board, as the dashboard
// does for the owner.
func setRubberStamp(t *testing.T, s *Server, root, key, topic, quote string, on bool) {
	t.Helper()
	err := s.sessions.boards.use(root, key, nil, true, func(slot *whiteboardSlot) error {
		failures, err := slot.board.ApplyStagedActions(wsinbox.StagedDelivery{EntryID: "entry", Quote: quote, Actions: []wsinbox.StagedAction{
			{Kind: wsinbox.ActionTopicRubberStamp, Topic: topic, On: &on, Incarnation: slot.board.State().LoadedAt},
		}})
		if len(failures) != 0 {
			return fmt.Errorf("refused: %+v", failures)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// queryStamps returns the standing quotes whiteboard.query prints under its
// topic headers, the only stamp a lead without board_index reads.
func queryStamps(t *testing.T, f *whiteboardFixture, args map[string]any) []string {
	t.Helper()
	resp := f.call(t, "whiteboard.query", args)
	text := toolText(t, resp)
	if isToolError(resp) {
		t.Fatalf("whiteboard.query %v: %s", args, text)
	}
	var quotes []string
	for _, line := range strings.Split(text, "\n") {
		encoded, found := strings.CutPrefix(line, "  rubber_stamp: on; standing quote: ")
		if !found {
			continue
		}
		quote, err := strconv.Unquote(encoded)
		if err != nil {
			t.Fatalf("quote line %q: %v", line, err)
		}
		quotes = append(quotes, quote)
	}
	return quotes
}

// wantStampParity checks that the whole-board query and each topic's own query
// show just the standing quotes in quotes, and that board_index marks the same
// topics. topics names every open topic of the board.
func wantStampParity(t *testing.T, f *whiteboardFixture, step string, quotes map[string]string, topics ...string) {
	t.Helper()
	got := queryStamps(t, f, map[string]any{})
	slices.Sort(got)
	if want := slices.Sorted(maps.Values(quotes)); !slices.Equal(got, want) {
		t.Fatalf("%s: query shows quotes %q, want %q", step, got, want)
	}
	for _, topic := range topics {
		var want []string
		if quote, on := quotes[topic]; on {
			want = []string{quote}
		}
		if got := queryStamps(t, f, map[string]any{"topic": topic}); !slices.Equal(got, want) {
			t.Fatalf("%s: query of %s shows quotes %q, want %q", step, topic, got, want)
		}
	}
	var index wswhiteboard.BoardIndex
	if err := f.s.sessions.boards.use(f.root, f.key, nil, true, func(slot *whiteboardSlot) error {
		index = slot.board.BoardIndex(nil)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(index.Topics) != len(topics) {
		t.Fatalf("%s: index %+v, want topics %q", step, index.Topics, topics)
	}
	for _, topic := range index.Topics {
		if _, on := quotes[topic.Topic]; !slices.Contains(topics, topic.Topic) || topic.RubberStamp != on {
			t.Fatalf("%s: index marks %s %v beside quotes %q", step, topic.Topic, topic.RubberStamp, quotes)
		}
	}
}

func stampedTopics(t *testing.T, raw string) (touched, other map[string]bool) {
	t.Helper()
	var wire struct {
		Touched []struct {
			Topic       string
			RubberStamp bool `json:"rubber_stamp"`
		}
		OtherOpen []struct {
			Topic       string
			RubberStamp bool `json:"rubber_stamp"`
		} `json:"other_open"`
	}
	if err := json.Unmarshal([]byte(raw), &wire); err != nil {
		t.Fatal(err)
	}
	touched, other = map[string]bool{}, map[string]bool{}
	for _, topic := range wire.Touched {
		touched[topic.Topic] = topic.RubberStamp
	}
	for _, topic := range wire.OtherOpen {
		other[topic.Topic] = topic.RubberStamp
	}
	return touched, other
}

func TestRubberStampBoardIndexCodecs(t *testing.T) {
	t.Parallel()
	stamped := func(names ...string) wswhiteboard.BoardIndex {
		idx := biSmallIndex()
		for i := range idx.Topics {
			idx.Topics[i].RubberStamp = slices.Contains(names, idx.Topics[i].Topic)
		}
		return idx
	}
	for _, names := range [][]string{nil, {"alpha"}, {"beta"}, {"alpha", "beta"}} {
		idx := stamped(names...)
		snap := biAssertBounded(t, idx, map[string]bool{"alpha": true}, "ws/whiteboard.explore")
		raw := biSnapshotJSON(t, snap)
		touched, other := stampedTopics(t, raw)
		if touched["alpha"] != slices.Contains(names, "alpha") || other["beta"] != slices.Contains(names, "beta") {
			t.Errorf("%v: JSON marks touched %v, other %v", names, touched, other)
		}
		if got := strings.Count(raw, "rubber_stamp"); got != len(names) {
			t.Errorf("%v: %d JSON fields, want them only while on: %s", names, got, raw)
		}
		for format, text := range map[string]string{"result": snap.text(), "restore": renderBoardIndex(idx, "ws/whiteboard.explore")} {
			for topic, state := range map[string]string{"alpha": "researching", "beta": "open"} {
				if got := strings.Contains(text, "- "+topic+" ["+state+"] "+stampMarker); got != slices.Contains(names, topic) {
					t.Errorf("%v: %s text marks %s %v:\n%s", names, format, topic, got, text)
				}
			}
			if strings.Count(text, stampMarker) != len(names) {
				t.Errorf("%v: %s text:\n%s", names, format, text)
			}
		}
	}
}

// Every topic on rubber-stamp, at sizes around the cap, still fits and keeps
// every topic's marker.
func TestRubberStampBoardIndexBudget(t *testing.T) {
	t.Parallel()
	for width := 1; width <= 400; width += 7 {
		var idx wswhiteboard.BoardIndex
		touched := map[string]bool{}
		for n := range 15 {
			name := fmt.Sprintf("topic-%02d-%s", n, strings.Repeat("k", width/4))
			topic := wswhiteboard.IndexTopic{Topic: name, Title: strings.Repeat("T", width), State: "implementing", RubberStamp: true}
			for i := range 6 {
				topic.Panels = append(topic.Panels, wswhiteboard.IndexPanel{ID: fmt.Sprintf("p%d", n*10+i), Title: strings.Repeat("p", width)})
				topic.OpenItems = append(topic.OpenItems, wswhiteboard.IndexItem{ID: n*10 + i, Kind: "policy", Title: strings.Repeat("i", width), Held: i%2 == 0})
			}
			idx.Topics = append(idx.Topics, topic)
			touched[name] = n%2 == 0
		}
		snap := biAssertBounded(t, idx, touched, "ws/whiteboard.explore")
		for _, topic := range snap.Touched {
			if !topic.RubberStamp {
				t.Fatalf("width %d: %s lost its marker", width, topic.Topic)
			}
		}
		for _, topic := range snap.OtherOpen {
			if !topic.RubberStamp {
				t.Fatalf("width %d: %s lost its marker", width, topic.Topic)
			}
		}
		text := renderBoardIndex(idx, "ws/whiteboard.explore")
		if strings.Count(text, stampMarker) != strings.Count(text, "\n- topic-") {
			t.Fatalf("width %d: restore lists an unmarked topic:\n%s", width, text)
		}
	}
}

func TestRubberStampLeadUpdateAndQuery(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	encoded := strconv.Quote(stampQuote)
	f.update(t, `<wb:topic name="design"><wb:log>x</wb:log></wb:topic><wb:topic name="other"><wb:log>x</wb:log></wb:topic>`)

	setRubberStamp(t, f.s, f.root, f.key, "design", stampQuote, true)
	wantStampParity(t, f, "ON", map[string]string{"design": stampQuote}, "design", "other")
	for _, args := range []map[string]any{{"depth": "topics"}, {"topic": "design", "entries": "all"}} {
		if got := queryStamps(t, f, args); !slices.Equal(got, []string{stampQuote}) {
			t.Fatalf("query %v shows quotes %q", args, got)
		}
	}

	out := f.update(t, stampAskable)
	if infoLineNaming(out, `"design"`, "(01)", encoded) == "" || strings.Count(out, encoded) != 1 {
		t.Fatalf("lead write lacks the nudge:\n%s", out)
	}
	for _, commands := range []string{
		`<wb:topic name="design"><wb:add class="check"><wb:title>Look</wb:title></wb:add></wb:topic>`,
		`<wb:topic name="design"><wb:log>more</wb:log></wb:topic>`,
		strings.ReplaceAll(stampAskable, "design", "other"),
	} {
		if out := f.update(t, commands); strings.Contains(out, encoded) {
			t.Fatalf("%s raised the nudge:\n%s", commands, out)
		}
	}

	setRubberStamp(t, f.s, f.root, f.key, "design", "", false)
	wantStampParity(t, f, "OFF", nil, "design", "other")
	if out := f.update(t, stampAskable); strings.Contains(out, encoded) {
		t.Fatalf("nudge after OFF:\n%s", out)
	}
}

func TestRubberStampSubleadWriteStaysSilent(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	f.update(t, stampAskable)
	setRubberStamp(t, f.s, f.root, f.key, "design", stampQuote, true)
	sub := mintSublead(t, f.s, f.root, f.key, "ticket-runner")
	resp := f.call(t, "whiteboard.update", map[string]any{"session_key": sub, "commands": `<wb:topic name="design"><wb:log>status</wb:log></wb:topic>`})
	if text := toolText(t, resp); isToolError(resp) || strings.Contains(text, strconv.Quote(stampQuote)) {
		t.Fatalf("sub-lead write: %s", text)
	}
}

// The executor's own result shows neither the nudge nor the quote; the lead's
// completion carries the nudge once and the index only the marker.
func TestRubberStampExecuteCompletion(t *testing.T) {
	f := newExecuteFixture(t)
	seedBoardAt(t, f.server, f.root, f.key, `<wb:topic name="design"><wb:log>x</wb:log></wb:topic><wb:topic name="other"><wb:log>x</wb:log></wb:topic>`, time.Now())
	setRubberStamp(t, f.server, f.root, f.key, "design", stampQuote, true)
	setRubberStamp(t, f.server, f.root, f.key, "other", stampQuote, true)
	encoded := strconv.Quote(stampQuote)
	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	got := mcpResearchText(t, w.update("plan", stampAskable), false)
	if strings.Contains(got, encoded) || strings.Contains(got, "rubber-stamp") {
		t.Fatalf("executor result carries the lead nudge:\n%s", got)
	}
	w.proc.reply("done")
	res := executeResult(t, call.await(t), false)
	named := slices.DeleteFunc(slices.Clone(res.Info), func(line string) bool {
		return !strings.Contains(line, encoded)
	})
	if len(named) != 1 || !strings.Contains(named[0], `"design"`) || !strings.Contains(named[0], "(01)") {
		t.Fatalf("completion info = %q, want the nudge once", res.Info)
	}
	raw := biSnapshotJSON(t, res.BoardIndex)
	touched, other := stampedTopics(t, raw)
	if !touched["design"] || !other["other"] || strings.Contains(raw, "ahead") {
		t.Fatalf("completion index = %s", raw)
	}
	f.checkDelivery(t, w, 0)
}

func TestRubberStampRoutedExecutionStaysSilent(t *testing.T) {
	f := newBoardRouteFixture(t, "sidecar-pre")
	seedBoardAt(t, f.server, f.root, f.key, `<wb:topic name="design"><wb:log>x</wb:log></wb:topic>`, time.Now())
	setRubberStamp(t, f.server, f.root, f.key, "design", stampQuote, true)
	w, _ := f.route(t, wsinbox.Entry{Parts: []string{"Record the decision."}, WhiteboardFirst: true})
	got := mcpResearchText(t, w.apply(stampAskable), false)
	w.proc.reply("done")
	raw, err := json.Marshal(f.settledCard(t, w))
	if err != nil {
		t.Fatal(err)
	}
	if text := got + string(raw); strings.Contains(text, "ahead") || strings.Contains(text, "rubber-stamp") {
		t.Fatalf("routed execution shows the nudge:\n%s", text)
	}
}
