package mcp

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Phase 1 of 261225-bug-whiteboard-execute-zero-commit-failure-detection:
// a public execution whose turn ended cleanly but committed nothing for a
// key settles that key failed (not noop) when there is failure evidence —
// an update that reached no intent, harness-reported tool failures, or no
// daemon-observed board call at all. Routed executions and failed or
// interrupted turns are untouched.

func zeroCommitTwoKeyArgs(format string) map[string]any {
	args := map[string]any{"intents": map[string]string{"plan": "Add a check and panel.", "next": "Record the follow-up."}}
	if format != "" {
		args["format"] = format
	}
	return args
}

// zeroCommitRawJSON returns the raw JSON text of a non-error execute
// result, so absent fields (retryable) can be checked on the wire.
func zeroCommitRawJSON(t *testing.T, res response) (string, boardExecuteResult) {
	t.Helper()
	text := mcpResearchText(t, res, false)
	var got boardExecuteResult
	if err := json.Unmarshal([]byte(text), &got); err != nil || got.RequestID == "" {
		t.Fatalf("result %q: %v", text, err)
	}
	return text, got
}

// requirePromotedFailure checks the turn-wide promotion: every key failed
// with the top-level guidance, failure_reason set, retryable absent.
func requirePromotedFailure(t *testing.T, got boardExecuteResult, reason string, keys ...string) {
	t.Helper()
	if got.Status != "failed" || got.FailureReason != reason || got.Retryable || got.Error == "" || len(got.Results) != len(keys) {
		t.Fatalf("want failed/%s: %+v", reason, got)
	}
	for _, key := range keys {
		item := got.Results[key]
		if item.Status != "failed" || item.Error != got.Error || len(item.IDs)+len(item.Panels)+len(item.Entries) != 0 {
			t.Fatalf("key %s not promoted with the turn guidance: %+v", key, got)
		}
	}
}

// emitToolBatch pushes one finished root tool batch through the executor's
// harness event stream, as a mapped harness reports it before TurnEnd.
func (w *executeWorker) emitToolBatch(t *testing.T, calls, failed int) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"epoch": "zc", "seq": 1, "toolNames": []string{"mcp__ws__whiteboard_update"},
		"callCount": calls, "failed": failed, "startedAt": 1001, "endedAt": 2001})
	if err != nil {
		t.Fatal(err)
	}
	w.proc.mu.Lock()
	defer w.proc.mu.Unlock()
	if w.proc.closed {
		t.Fatal("executor process closed before the tool batch")
	}
	w.proc.events <- wsagent.Event{ToolBoundary: true, Live: &wslive.Event{Kind: wslive.KindAgent, Batches: []json.RawMessage{raw}}}
}

// (a) A clean turn with zero board tool calls fails every key with
// no_board_tool_calls, in both JSON and text forms.
func TestWhiteboardExecuteZeroCommitNoBoardCalls(t *testing.T) {
	t.Run("json", func(t *testing.T) {
		f := newExecuteFixture(t)
		call := f.execute(t, context.Background(), zeroCommitTwoKeyArgs("json"))
		w := f.worker(t, call)
		w.proc.reply("## Changes\nAdded the check.")
		raw, got := zeroCommitRawJSON(t, call.await(t))
		requirePromotedFailure(t, got, boardFailureNoBoardCalls, "plan", "next")
		if !strings.Contains(got.Error, "made no board tool calls") || !strings.Contains(got.Error, "replace_executor: true") ||
			strings.Contains(raw, `"retryable"`) || !strings.Contains(raw, `"failure_reason":"no_board_tool_calls"`) ||
			!strings.Contains(got.Report, "Added the check.") {
			t.Fatalf("json form: %s", raw)
		}
		f.checkDelivery(t, w, 0)
	})
	t.Run("text", func(t *testing.T) {
		f := newExecuteFixture(t)
		call := f.execute(t, context.Background(), zeroCommitTwoKeyArgs(""))
		w := f.worker(t, call)
		w.proc.reply("Nothing done.")
		text := mcpResearchText(t, call.await(t), false)
		head, _ := splitReportSection(t, text)
		lines := strings.Split(head, "\n")
		errLine, reasonLine := -1, -1
		for i, line := range lines {
			switch {
			case strings.HasPrefix(line, "error: "):
				errLine = i
			case line == "failure_reason: no_board_tool_calls":
				reasonLine = i
			}
		}
		if lines[0] != "status: failed" || errLine < 0 || reasonLine != errLine+1 ||
			!strings.Contains(lines[errLine], "made no board tool calls") || strings.Contains(head, "retryable:") ||
			!strings.Contains(head, "\nnext: failed") || !strings.Contains(head, "\nplan: failed") ||
			strings.Contains(head, "plan: failed — ") || strings.Contains(head, "next: failed — ") {
			t.Fatalf("text form: %q", text)
		}
		f.checkDelivery(t, w, 0)
	})
}

// (b) A daemon-observed executor board read makes an uncommitted key a
// legitimate noop with no failure_reason.
func TestWhiteboardExecuteZeroCommitBoardReadNoop(t *testing.T) {
	f := newExecuteFixture(t)
	call := f.execute(t, context.Background(), zeroCommitTwoKeyArgs("json"))
	w := f.worker(t, call)
	w.readBoard(t)
	w.proc.reply("Board already correct.")
	raw, got := zeroCommitRawJSON(t, call.await(t))
	if got.Status != "noop" || got.Error != "" || got.FailureReason != "" || strings.Contains(raw, "failure_reason") ||
		got.Results["plan"].Status != "noop" || got.Results["next"].Status != "noop" {
		t.Fatalf("read-only turn must stay noop: %s", raw)
	}
	f.checkDelivery(t, w, 0)
}

// (c) A well-formed update whose header names another request or an
// undeclared key reaches no intent: unmatched_update_header.
func TestWhiteboardExecuteZeroCommitUnmatchedHeader(t *testing.T) {
	for _, tc := range []struct {
		name   string
		header func(w *executeWorker) string
	}{
		{"wrong request", func(w *executeWorker) string { return "intent 00000000-0000-0000-0000-000000000000 plan" }},
		{"unknown key", func(w *executeWorker) string { return "intent " + w.request + " unknown" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newExecuteFixture(t)
			call := f.execute(t, context.Background(), zeroCommitTwoKeyArgs("json"))
			w := f.worker(t, call)
			text := mcpResearchText(t, w.rpc("whiteboard.update", map[string]any{"commands": tc.header(w) + "\n" + executeCommands}), true)
			if !strings.Contains(text, "no matching whiteboard intent") {
				t.Fatalf("unmatched update refusal changed: %q", text)
			}
			w.proc.reply("## Changes\nAdded the check.")
			_, got := zeroCommitRawJSON(t, call.await(t))
			requirePromotedFailure(t, got, boardFailureUnmatchedHeader, "plan", "next")
			if !strings.Contains(got.Error, "matched no intent") || got.BoardIndex != nil {
				t.Fatalf("unmatched header settlement: %+v", got)
			}
			f.checkDelivery(t, w, 0)
		})
	}
}

// (d) A matched, well-formed update that commits cleanly with zero
// effects is legitimate executor work: the key settles noop.
func TestWhiteboardExecuteZeroCommitCleanZeroEffectUpdate(t *testing.T) {
	t.Run("end-to-end", func(t *testing.T) {
		f := newExecuteFixture(t)
		call := f.execute(t, context.Background(), executeArgs())
		w := f.worker(t, call)
		// On the empty board the first floor raises the ID counter, a
		// committed change; re-sending it in the next request is a
		// semantic no-op that still commits cleanly.
		mcpResearchText(t, w.update("plan", `<wb:floor id="1"/>`), false)
		w.proc.reply("Raised the floor.")
		if got := executeResult(t, call.await(t), false); got.Status != "completed" || got.FailureReason != "" {
			t.Fatalf("first floor: %+v", got)
		}
		call = f.execute(t, context.Background(), executeArgs())
		w.next(t)
		mcpResearchText(t, w.update("plan", `<wb:floor id="1"/>`), false)
		w.proc.reply("Board already correct.")
		_, got := zeroCommitRawJSON(t, call.await(t))
		if got.Status != "noop" || got.Error != "" || got.FailureReason != "" ||
			!reflect.DeepEqual(got.Results["plan"], boardIntentResult{Status: "noop"}) {
			t.Fatalf("clean zero-effect update must settle noop: %+v", got)
		}
		f.checkDelivery(t, w, 0)
	})
	t.Run("prepare", func(t *testing.T) {
		p := zeroCommitExecution(t, "json", "plan")
		p.boardUpdateCalls = 1
		p.items["plan"].observe(wswhiteboard.Outcome{Accepted: 1}, true, nil, nil)
		got := settleZeroCommit(t, p, wsagent.TurnResult{Status: wsagent.TurnDone, Message: "Done."})
		if got.Status != "noop" || got.Error != "" || got.FailureReason != "" || got.Results["plan"].Status != "noop" {
			t.Fatalf("committed zero-effect update: %+v", got)
		}
	})
}

// (e) An executor update that carries the retired payload argument or a
// non-string commands value charges no key: unmatched_update_header.
func TestWhiteboardExecuteZeroCommitUnattributedRefusals(t *testing.T) {
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"payload without intent header", map[string]any{"payload": map[string]any{"add": []any{}}, "commands": executeCommands}, "payload: no longer accepted"},
		{"non-string commands", map[string]any{"commands": []any{executeCommands}}, "commands: must be a string"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newExecuteFixture(t)
			call := f.execute(t, context.Background(), executeArgs())
			w := f.worker(t, call)
			if text := mcpResearchText(t, w.rpc("whiteboard.update", tc.args), true); !strings.Contains(text, tc.want) {
				t.Fatalf("refusal text changed: %q", text)
			}
			w.proc.reply("## Changes\nTried the update.")
			_, got := zeroCommitRawJSON(t, call.await(t))
			requirePromotedFailure(t, got, boardFailureUnmatchedHeader, "plan")
			if strings.Contains(got.Results["plan"].Error, tc.want) {
				t.Fatalf("unattributed refusal charged the key: %+v", got)
			}
			f.checkDelivery(t, w, 0)
		})
	}
}

// Harness-reported tool failures flow from the executor's live state
// through wsagent.TurnResult.ToolFailures into the persistent prepare
// callback: a turn that read the board but whose tool calls failed is
// failed, not noop.
func TestWhiteboardExecuteZeroCommitToolFailuresEndToEnd(t *testing.T) {
	f := newExecuteFixture(t)
	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	w.readBoard(t)
	w.emitToolBatch(t, 2, 2)
	w.proc.reply("The board update failed twice.")
	_, got := zeroCommitRawJSON(t, call.await(t))
	requirePromotedFailure(t, got, boardFailureToolFailures, "plan")
	if !strings.Contains(got.Error, "replace_executor") {
		t.Fatalf("tool-failure guidance: %+v", got)
	}
	f.checkDelivery(t, w, 0)
}

func zeroCommitExecution(t *testing.T, format string, keys ...string) *boardExecution {
	t.Helper()
	intents := make(map[string]any, len(keys))
	for _, key := range keys {
		intents[key] = "Handle " + key + "."
	}
	args := map[string]any{"intents": intents}
	if format != "" {
		args["format"] = format
	}
	p, _, _, err := parseBoardExecution("board-key", args)
	if err != nil {
		t.Fatal(err)
	}
	p.childKey = "child-x"
	return p
}

func settleZeroCommit(t *testing.T, p *boardExecution, turn wsagent.TurnResult) boardExecuteResult {
	t.Helper()
	out := p.prepare(turn)
	var got boardExecuteResult
	if err := json.Unmarshal([]byte(out.Message), &got); err != nil {
		t.Fatalf("result %q: %v", out.Message, err)
	}
	return got
}

// Tool failures with a board read and no commit fail the key with
// guidance that names replace_executor; the text form prints the reason.
func TestWhiteboardExecuteZeroCommitToolFailuresPrepare(t *testing.T) {
	p := zeroCommitExecution(t, "json", "plan")
	p.boardReadCalls = 1
	got := settleZeroCommit(t, p, wsagent.TurnResult{Status: wsagent.TurnDone, Message: "Tried.", ToolFailures: 1})
	requirePromotedFailure(t, got, boardFailureToolFailures, "plan")
	if !strings.Contains(got.Error, "tool calls failed") || !strings.Contains(got.Error, "replace_executor: true") {
		t.Fatalf("tool-failure guidance: %+v", got)
	}

	p = zeroCommitExecution(t, "", "plan")
	p.boardReadCalls = 1
	text := p.prepare(wsagent.TurnResult{Status: wsagent.TurnDone, Message: "Tried.", ToolFailures: 1}).Message
	if !strings.Contains(text, "\nfailure_reason: tool_failures_without_commit") || strings.Contains(text, "retryable:") ||
		!strings.Contains(text, "status: failed") {
		t.Fatalf("text form: %q", text)
	}
}

// failure_reason precedence: unmatched_update_header >
// tool_failures_without_commit > no_board_tool_calls.
func TestWhiteboardExecuteZeroCommitPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		reads, updates, unattributed int
		toolFailures                 int
		want                         string
	}{
		{"unattributed beats tool failures", 0, 1, 1, 2, boardFailureUnmatchedHeader},
		{"unattributed beats a read", 1, 1, 1, 0, boardFailureUnmatchedHeader},
		{"tool failures beat zero calls", 0, 0, 0, 1, boardFailureToolFailures},
		{"zero calls alone", 0, 0, 0, 0, boardFailureNoBoardCalls},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := zeroCommitExecution(t, "json", "plan")
			p.boardReadCalls, p.boardUpdateCalls, p.boardUnattributedUpdates = tc.reads, tc.updates, tc.unattributed
			got := settleZeroCommit(t, p, wsagent.TurnResult{Status: wsagent.TurnDone, Message: "Done.", ToolFailures: tc.toolFailures})
			requirePromotedFailure(t, got, tc.want, "plan")
		})
	}
}

// A mixed turn keeps the committed key completed; failure evidence fails
// only the uncommitted key, and without evidence that key is noop.
func TestWhiteboardExecuteZeroCommitMixedTurn(t *testing.T) {
	commit := func(p *boardExecution) {
		p.boardUpdateCalls = 1
		p.items["plan"].observe(wswhiteboard.Outcome{IDs: []int{41}}, true, nil, nil)
	}

	p := zeroCommitExecution(t, "json", "plan", "next")
	commit(p)
	got := settleZeroCommit(t, p, wsagent.TurnResult{Status: wsagent.TurnDone, Message: "Half done.", ToolFailures: 1})
	plan, next := got.Results["plan"], got.Results["next"]
	if got.Status != "partial" || got.FailureReason != boardFailureToolFailures || got.Retryable || got.Error == "" ||
		!reflect.DeepEqual(plan, boardIntentResult{Status: "completed", IDs: []int{41}}) ||
		next.Status != "failed" || next.Error != got.Error {
		t.Fatalf("mixed turn with failure evidence: %+v", got)
	}

	p = zeroCommitExecution(t, "json", "plan", "next")
	commit(p)
	got = settleZeroCommit(t, p, wsagent.TurnResult{Status: wsagent.TurnDone, Message: "Half done."})
	if got.Status != "completed" || got.FailureReason != "" || got.Error != "" ||
		got.Results["plan"].Status != "completed" || !reflect.DeepEqual(got.Results["next"], boardIntentResult{Status: "noop"}) {
		t.Fatalf("mixed turn without failure evidence: %+v", got)
	}
}

// Failed and interrupted turns keep their existing error and never carry
// a failure_reason, even with every piece of failure evidence present.
func TestWhiteboardExecuteZeroCommitTerminalTurnsUnchanged(t *testing.T) {
	for _, tc := range []struct {
		status, want string
	}{
		{wsagent.TurnFailed, "executor turn failed — fixture boom"},
		{wsagent.TurnInterrupted, "executor turn interrupted — fixture boom"},
	} {
		t.Run(tc.status, func(t *testing.T) {
			p := zeroCommitExecution(t, "json", "plan")
			p.boardUnattributedUpdates = 1
			got := settleZeroCommit(t, p, wsagent.TurnResult{Status: tc.status, Error: "fixture boom", Message: "Stopped.", ToolFailures: 2})
			if got.Status != "failed" || got.Error != tc.want || got.FailureReason != "" || got.Retryable ||
				got.Results["plan"].Status != "failed" || got.Results["plan"].Error != tc.want {
				t.Fatalf("terminal turn settlement changed: %+v", got)
			}
		})
	}
}

// Routed executions never promote: read-only and direct answers
// legitimately make no board call, so zero counters (and even tool
// failures) still settle noop with no failure_reason.
func TestWhiteboardExecuteZeroCommitRoutedNoPromotion(t *testing.T) {
	for _, tc := range []struct {
		name       string
		checkpoint func(string) error
	}{
		{"checkpoint route", func(string) error { return nil }},
		{"direct route", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := zeroCommitExecution(t, "json", "board")
			route := &boardRouteExecution{stores: &WhiteboardStores{}, readOnly: true, checkpoint: tc.checkpoint}
			p.route, route.p = route, p
			got := settleZeroCommit(t, p, wsagent.TurnResult{Status: wsagent.TurnDone, Message: "The board already answers this.", ToolFailures: 2})
			if got.Status != "noop" || got.Error != "" || got.FailureReason != "" || got.Retryable || got.Report != "" ||
				!reflect.DeepEqual(got.Results["board"], boardIntentResult{Status: "noop"}) {
				t.Fatalf("routed execution promoted: %+v", got)
			}
		})
	}
}

// A nested whiteboard.explore from the executor is a board read. No explorer
// harness exists in these fixtures, so the handler's own call
// (whiteboard_explore.go: noteBoardExecutorCall(sidecar, boardExecutorRead))
// is driven directly with the executor's sidecar board.
func TestWhiteboardExecuteZeroCommitExploreReadNoop(t *testing.T) {
	f := newExecuteFixture(t)
	call := f.execute(t, context.Background(), zeroCommitTwoKeyArgs("json"))
	w := f.worker(t, call)
	w.Server.noteBoardExecutorCall(&subleadBoard{sidecar: true, callerKey: w.key, boardKey: f.key}, boardExecutorRead)
	w.proc.reply("Explorer confirmed the board already matches.")
	raw, got := zeroCommitRawJSON(t, call.await(t))
	if got.Status != "noop" || got.Error != "" || got.FailureReason != "" || strings.Contains(raw, "failure_reason") ||
		got.Results["plan"].Status != "noop" || got.Results["next"].Status != "noop" {
		t.Fatalf("explore-then-no-change must stay noop: %s", raw)
	}
	f.checkDelivery(t, w, 0)
}

// An attributed refusal charges only its own key: the sibling that read the
// board and wrote nothing settles noop, with no turn-wide
// unmatched_update_header promotion.
func TestWhiteboardExecuteZeroCommitAttributedRefusalSiblingNoop(t *testing.T) {
	f := newExecuteFixture(t)
	call := f.execute(t, context.Background(), zeroCommitTwoKeyArgs("json"))
	w := f.worker(t, call)
	w.readBoard(t)
	text := mcpResearchText(t, w.rpc("whiteboard.update", map[string]any{"commands": "intent " + w.request + " plan"}), true)
	if !strings.Contains(text, "start commands with intent") {
		t.Fatalf("early refusal text changed: %q", text)
	}
	w.proc.reply("## Changes\nTried the plan update.")
	raw, got := zeroCommitRawJSON(t, call.await(t))
	plan, next := got.Results["plan"], got.Results["next"]
	if plan.Status != "failed" || !strings.Contains(plan.Error, "start commands with intent") ||
		next.Status != "noop" || next.Error != "" || got.FailureReason != "" || strings.Contains(raw, "unmatched_update_header") {
		t.Fatalf("sibling must settle noop without promotion: %s", raw)
	}
	f.checkDelivery(t, w, 0)
}

// noteBoardExecutorCall charges only the live, unsealed execution owned by
// the authenticated executor caller: a successor-owned or sealed
// execution, a non-sidecar board, and a non-executor connection are never
// charged. Counters are per request: a read in one request does not make
// the next request's zero-call turn a noop.
func TestWhiteboardExecuteZeroCommitCounterAttribution(t *testing.T) {
	f := newExecuteFixture(t)
	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	f.boards.mu.Lock()
	p := f.boards.executions[f.key]
	f.boards.mu.Unlock()
	if p == nil {
		t.Fatal("no live execution")
	}
	counters := func() [3]int {
		p.mu.Lock()
		defer p.mu.Unlock()
		return [3]int{p.boardReadCalls, p.boardUpdateCalls, p.boardUnattributedUpdates}
	}
	board := &subleadBoard{sidecar: true, callerKey: w.key, boardKey: f.key}
	noteAll := func(s *Server, b *subleadBoard) {
		for _, kind := range []boardExecutorCall{boardExecutorRead, boardExecutorUpdate, boardExecutorUnattributedUpdate} {
			s.noteBoardExecutorCall(b, kind)
		}
	}

	w.readBoard(t)
	if got := counters(); got != [3]int{1, 0, 0} {
		t.Fatalf("live executor read not charged: %v", got)
	}

	// Successor-owned execution: the stale caller charges nothing.
	p.mu.Lock()
	owner := p.childKey
	p.childKey = "successor-child"
	p.mu.Unlock()
	w.readBoard(t)
	noteAll(w.Server, board)
	p.mu.Lock()
	p.childKey = owner
	p.mu.Unlock()
	if got := counters(); got != [3]int{1, 0, 0} {
		t.Fatalf("successor-owned execution charged: %v", got)
	}

	// Sealed execution: settlement already took its snapshot.
	p.mu.Lock()
	p.sealed = true
	p.mu.Unlock()
	w.readBoard(t)
	noteAll(w.Server, board)
	p.mu.Lock()
	p.sealed = false
	p.mu.Unlock()
	if got := counters(); got != [3]int{1, 0, 0} {
		t.Fatalf("sealed execution charged: %v", got)
	}

	// Neither a non-sidecar board nor a non-executor connection charges.
	noteAll(w.Server, &subleadBoard{callerKey: w.key, boardKey: f.key})
	noteAll(f.server, board)
	if got := counters(); got != [3]int{1, 0, 0} {
		t.Fatalf("non-executor call charged: %v", got)
	}

	w.proc.reply("Board already correct.")
	if got := executeResult(t, call.await(t), false); got.Status != "noop" || got.FailureReason != "" {
		t.Fatalf("first request: %+v", got)
	}

	// The same executor's next request starts from zero counters.
	call = f.execute(t, context.Background(), executeArgs())
	w.next(t)
	w.proc.reply("Nothing to do.")
	got := executeResult(t, call.await(t), false)
	requirePromotedFailure(t, got, boardFailureNoBoardCalls, "plan")
	if got.RequestID != w.request {
		t.Fatalf("second request id: %+v", got)
	}
	f.checkDelivery(t, w, 0)
}
