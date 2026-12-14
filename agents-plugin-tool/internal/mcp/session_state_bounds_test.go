package mcp

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestSessionTopicBounds(t *testing.T) {
	t.Parallel()

	board := &wswhiteboard.State{}
	for i := 0; i < 55; i++ {
		board.Topics = append(board.Topics, wswhiteboard.TopicDoc{Name: fmt.Sprintf("topic-%02d", i), ChangedAt: fmt.Sprintf("2026-12-09T00:%02d:00Z", i), Entries: []wswhiteboard.Entry{{ID: fmt.Sprintf("e%d", i+1), Kind: wswhiteboard.EntryAgent, Text: strings.Repeat("界", 2000)}}})
	}
	got := renderWhiteboardSummaries(board)
	if len(got) > 4096 || !utf8.ValidString(got) || strings.Count(got, "- topic-") != 15 || !strings.HasSuffix(got, "+40 more open topics — call ws/whiteboard.query\n") {
		t.Fatalf("invalid bounded list (%d bytes): %s", len(got), got)
	}
	if !strings.HasPrefix(got, "\n### Whiteboard topics\n- topic-54:") || strings.Contains(got, "- topic-39:") {
		t.Fatalf("wrong selection: %s", got)
	}
	for i := range board.Topics {
		board.Topics[i].Name += strings.Repeat("界", 1000)
	}
	if got := renderWhiteboardSummaries(board); len(got) > 4096 || !utf8.ValidString(got) || strings.Count(got, "- topic-") != 15 || !strings.HasSuffix(got, "+40 more open topics — call ws/whiteboard.query\n") {
		t.Fatalf("large titles: %d bytes", len(got))
	}
	board.Topics[0].Name = "topic-00"

	board.Topics = board.Topics[:1]
	board.Topics[0].Entries[0].Text = "first\nsecond"
	if got := renderWhiteboardSummaries(board); got != "\n### Whiteboard topics\n- topic-00: first\n  second\n" {
		t.Fatalf("under-cap changed: %q", got)
	}
}

func TestRestoreActiveBounds(t *testing.T) {
	t.Parallel()

	children := childListFixture(30, 24)
	children[0].Activity = &wsagent.AgentChildActivity{LastActiveAt: "2027-01-01T00:00:00Z"}
	got := renderRestoreChildren(children)
	if strings.Count(got, "; tier=") != 15 || !strings.Contains(got, "+9 more active children — call ws/agent.list\n") || !strings.HasPrefix(got, "- id:child-000 ") {
		t.Fatalf("wrong active bounds: %s", got)
	}
	if strings.Count(got, "\n- ") != 17 || !strings.Contains(got, "More children (2 closed, 1 waiting). "+fullAgentListHint) {
		t.Fatalf("inactive cap changed: %s", got)
	}
	small := childListFixture(1, 1)
	small[0].LastReport = ""
	if got := renderRestoreChildren(small); got != "- id:child-000 (worker 000): running; tier=pi.small; authority=read-only\n" {
		t.Fatalf("under-cap changed: %q", got)
	}
}

func TestSessionTopicPriorityAndExclusions(t *testing.T) {
	t.Parallel()

	board := &wswhiteboard.State{ClosedTopics: []string{"closed"}}
	for i := 0; i < 20; i++ {
		board.Topics = append(board.Topics, wswhiteboard.TopicDoc{Name: fmt.Sprintf("t%02d", i), ChangedAt: fmt.Sprintf("2026-12-09T00:%02d:00Z", i), Entries: []wswhiteboard.Entry{{ID: fmt.Sprintf("e%d", i+1), Kind: wswhiteboard.EntryAgent, Text: "summary"}}})
	}
	board.Topics[0].Entries = append(board.Topics[0].Entries, wswhiteboard.Entry{ID: "e21", Kind: wswhiteboard.EntrySystem, At: "2026-12-08T00:00:00Z", TopicState: []byte(`{"v":1,"op":"set","value":"researching"}`)})
	board.Topics = append(board.Topics, wswhiteboard.TopicDoc{Name: "closed", Entries: []wswhiteboard.Entry{{ID: "e22", Kind: wswhiteboard.EntryAgent, Text: "closed summary"}}}, wswhiteboard.TopicDoc{Name: "no-summary"})
	got := renderWhiteboardSummaries(board)
	if !strings.HasPrefix(got, "\n### Whiteboard topics\n- t00: summary\n- t19:") || !strings.HasSuffix(got, "+5 more open topics — call ws/whiteboard.query\n") || strings.Contains(got, "closed summary") {
		t.Fatalf("priority/exclusions: %s", got)
	}
	board.Topics[0].Name = strings.Repeat("界", 2000)
	if got := renderWhiteboardSummaries(board); len(got) > 4096 || !utf8.ValidString(got) {
		t.Fatalf("large title: %d bytes", len(got))
	}
}

func TestBoundedTopicsWorkflowStateParity(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	ordinaryToolInventory(t, f.s)
	var xml strings.Builder
	for i := 0; i < 55; i++ {
		fmt.Fprintf(&xml, `<wb:topic name="topic-%02d"><wb:log>%s</wb:log></wb:topic>`, i, strings.Repeat("summary ", 100))
	}
	f.update(t, xml.String())
	manual := f.call(t, "workflow_manual", map[string]any{})
	state := f.call(t, "workflow_state", map[string]any{})
	manualText := toolText(t, manual)
	stateText := toolText(t, state)
	at := strings.Index(manualText, "## Session State")
	if at < 0 || stateText != manualText[at:] || !strings.Contains(stateText, "+40 more open topics") {
		t.Fatalf("bounded state/manual parity failed: manual=%q state=%q", manualText, stateText)
	}
}

func TestRestoreChildrenPriority(t *testing.T) {
	t.Parallel()

	children := childListFixture(22, 22)
	for i := range children {
		children[i].State = wsagent.AgentBackground
	}
	children[0].State = wsagent.AgentStarting
	children[1].State = wsagent.AgentRunning
	children[2].State = wsagent.AgentWaiting
	children[2].Activity = &wsagent.AgentChildActivity{AwaitingReport: true}
	children[3].Error = "failure"
	got := renderRestoreChildren(children)
	previous := -1
	for _, id := range []string{"003", "002", "001", "000", "021"} {
		at := strings.Index(got, "- id:child-"+id+" ")
		if at <= previous {
			t.Fatalf("wrong priority ordering: %s", got)
		}
		previous = at
	}
	if !strings.HasSuffix(got, "+7 more active children — call ws/agent.list\n") {
		t.Fatalf("wrong omission count: %s", got)
	}
}

func TestRestoreChildrenLiveOnlyMode(t *testing.T) {
	t.Parallel()

	if got := renderRestoreChildrenWithMode(nil, true); got != "" {
		t.Fatalf("empty live-only = %q, want empty", got)
	}
	inactiveOnly := []wsagent.AgentChild{
		{Address: "id:closed-1", State: wsagent.AgentClosed},
		{Address: "id:waiting-1", State: wsagent.AgentWaiting},
		{Address: "id:idle-1", State: wsagent.AgentIdle},
	}
	if got := renderRestoreChildrenWithMode(inactiveOnly, true); got != "" {
		t.Fatalf("inactive-only live-only = %q, want empty", got)
	}

	children := childListFixture(30, 24)
	children[0].Activity = &wsagent.AgentChildActivity{LastActiveAt: "2027-01-01T00:00:00Z"}
	got := renderRestoreChildrenWithMode(children, true)
	if strings.Count(got, "; tier=") != 15 || !strings.HasSuffix(got, "+9 more active children — call ws/agent.list\n") || !strings.HasPrefix(got, "- id:child-000 ") {
		t.Fatalf("wrong live-only active bounds:\n%s", got)
	}
	if strings.Count(got, "\n- ") != 14 {
		t.Fatalf("live-only included inactive lines:\n%s", got)
	}
	for _, unwanted := range []string{"id:child-024", "More children", fullAgentListHint} {
		if strings.Contains(got, unwanted) {
			t.Fatalf("live-only unexpectedly included %q:\n%s", unwanted, got)
		}
	}
}
