package mcp

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func boardSnoozes(t *testing.T, s *Server, key string) map[string]string {
	t.Helper()
	rec, err := s.sessions.readWhiteboard(key)
	if err != nil {
		t.Fatal(err)
	}
	return rec.boardSnoozes
}

// topicLineOf returns the query line of the topic whose key or name is name.
func topicLineOf(text, name string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "topic ") && strings.Contains(line, name) {
			return line
		}
	}
	return ""
}

func TestWhiteboardSnoozeUpdateAndQuery(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	// The first batch creates the board, the second writes the snooze alone.
	out := f.update(t, `<wb:topic name="keep"><wb:log>x</wb:log><wb:snooze for="pinned"/></wb:topic><wb:topic name="plain"><wb:log>x</wb:log></wb:topic>`)
	if !strings.Contains(out, "keep (pinned)") {
		t.Fatalf("first batch does not report the snooze:\n%s", out)
	}
	if got := boardSnoozes(t, f.s, f.key); len(got) != 1 || got["keep"] != "pinned" {
		t.Fatalf("first batch stored %v", got)
	}
	out = f.update(t, `<wb:topic name="plain"><wb:snooze for="14d"/></wb:topic>`)
	until := boardSnoozes(t, f.s, f.key)["plain"]
	if until == "" || !strings.Contains(out, until) {
		t.Fatalf("snooze-only batch stored %q and reported:\n%s", until, out)
	}
	query := func() string { return toolText(t, f.call(t, "whiteboard.query", map[string]any{})) }
	text := query()
	if line := topicLineOf(text, "keep"); !strings.Contains(line, "pinned") {
		t.Errorf("pinned topic line = %q", line)
	}
	if line := topicLineOf(text, "plain"); !strings.Contains(line, until) {
		t.Errorf("timed topic line = %q", line)
	}
	f.update(t, `<wb:topic name="keep"><wb:snooze for="none"/></wb:topic>`)
	if line := topicLineOf(query(), "keep"); line == "" || strings.Contains(line, "snooze") {
		t.Errorf("cleared topic line = %q", line)
	}
}

func TestWhiteboardSnoozeRefusedForSublead(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	f.update(t, `<wb:topic name="keep"><wb:log>x</wb:log></wb:topic>`)
	sub := mintSublead(t, f.s, f.root, f.key, "ticket-runner")
	resp := f.call(t, "whiteboard.update", map[string]any{"session_key": sub, "commands": `<wb:topic name="keep"><wb:snooze for="pinned"/></wb:topic>`})
	if !isToolError(resp) {
		t.Fatalf("sub-lead snooze accepted: %s", toolText(t, resp))
	}
	if got := boardSnoozes(t, f.s, f.key); len(got) != 0 {
		t.Fatalf("sub-lead stored %v", got)
	}
}

func TestWhiteboardExecuteSnoozeOnlySettlesCompleted(t *testing.T) {
	f := newExecuteFixture(t)
	seedStaleTopics(t, f.server, f.root, f.key)
	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	for _, value := range []string{"72h", "pinned"} {
		got := mcpResearchText(t, w.update("plan", `<wb:topic name="s1"><wb:snooze for="`+value+`"/></wb:topic>`), false)
		if !strings.Contains(got, "s1 (") {
			t.Fatalf("executor result does not report the snooze:\n%s", got)
		}
	}
	rec, ok := f.owner.RecordByReplyID(w.id)
	if !ok {
		t.Fatal("no executor record")
	}
	var checkpoint boardExecuteResult
	if err := json.Unmarshal([]byte(rec.BoardSidecarInterruption), &checkpoint); err != nil {
		t.Fatalf("checkpoint %q: %v", rec.BoardSidecarInterruption, err)
	}
	w.proc.reply("done")
	res := executeResult(t, call.await(t), false)
	want := []string{"s1 (pinned)"} // the last value only
	if item := res.Results["plan"]; res.Status != "completed" || item.Status != "completed" || !slices.Equal(item.Snoozes, want) {
		t.Fatalf("result = %+v", res)
	}
	if item := checkpoint.Results["plan"]; item.Status != "partial" || !slices.Equal(item.Snoozes, want) {
		t.Fatalf("checkpoint = %+v", checkpoint)
	}
	if len(res.Info) != 0 || staleNudgeRevision(t, f.server, f.key) != "" {
		t.Fatalf("snooze-only intent consumed the stale nudge: %q", res.Info)
	}
	f.checkDelivery(t, w, 0)
}

func TestWhiteboardExecuteSnoozeResultText(t *testing.T) {
	p := zeroCommitExecution(t, "text", "plan", "other")
	long := strings.Repeat("n", 300)
	p.items["plan"].observe(wswhiteboard.Outcome{Accepted: 2, Snoozes: []wswhiteboard.TopicSnooze{{Topic: "deploy", Until: "pinned"}, {Topic: long, Until: "pinned"}}}, true, nil, nil)
	text := p.result("completed")
	text.Results = map[string]boardIntentResult{"plan": p.items["plan"].boardIntentResult}
	if got := text.format(false); !strings.Contains(got, "snoozes=deploy (pinned)") {
		t.Fatalf("text result:\n%s", got)
	}
	// The restart checkpoint has a hard size cap, so it drops an overlong line.
	p.mu.Lock()
	defer p.mu.Unlock()
	got := p.interruptionLocked()
	if !strings.Contains(got, "deploy (pinned)") || strings.Contains(got, long) || !strings.Contains(got, "truncated") {
		t.Fatalf("checkpoint:\n%s", got)
	}
}

func TestWhiteboardQueryOmitsExpiredSnooze(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	f.update(t, `<wb:topic name="keep"><wb:log>x</wb:log></wb:topic>`)
	err := f.s.sessions.boards.use(f.root, f.key, nil, true, func(slot *whiteboardSlot) error {
		_, _, _, err := slot.board.Apply(`<wb:topic name="keep"><wb:snooze for="6h"/></wb:topic>`, wswhiteboard.Env{Now: time.Now().Add(-7 * time.Hour)}, nil)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	text := toolText(t, f.call(t, "whiteboard.query", map[string]any{}))
	if line := topicLineOf(text, "keep"); line == "" || strings.Contains(line, "snooze") {
		t.Fatalf("expired topic line = %q", line)
	}
}
