package wsagent

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

func genuine(evs []Event) int {
	return countEvents(evs, func(ev Event) bool { return ev.GenuineActivity })
}

func claudeAssistantLine(uuid string, fields, message map[string]any) string {
	msg := map[string]any{"id": "msg-" + uuid, "content": []map[string]any{{"type": "text", "text": "words"}}}
	for k, v := range message {
		msg[k] = v
	}
	line := map[string]any{"type": "assistant", "uuid": uuid, "message": msg}
	for k, v := range fields {
		line[k] = v
	}
	return jsonLine(line)
}

// TestAuthRefreshClaudeMapperMarksGenuineActivity: a real assistant reply
// and a tool result count as genuine activity; a typed failure, a synthetic
// or local-command line, an error line and a bare tool call do not.
func TestAuthRefreshClaudeMapperMarksGenuineActivity(t *testing.T) {
	t.Parallel()
	mapLines := func(lines ...string) []Event {
		m := newClaudeMapper(leadSpec())
		var evs []Event
		for _, l := range lines {
			evs = append(evs, m.mapLine([]byte(l), nopReplies{})...)
		}
		return evs
	}
	evs := mapLines(replyLine("u1", "real words"))
	if genuine(evs) == 0 {
		t.Fatalf("a real reply is genuine activity: %+v", evs)
	}
	for _, ev := range evs {
		if ev.GenuineActivity && (ev.Live == nil || ev.Live.Kind != wslive.KindReply) {
			t.Fatalf("only the reply event is marked: %+v", ev)
		}
	}
	for name, line := range map[string]string{
		"login failure":   failureLine(map[string]any{"error": "authentication_failed"}, "Not logged in · Please run /login"),
		"synthetic model": claudeAssistantLine("u2", nil, map[string]any{"model": "<synthetic>"}),
		"synthetic line":  claudeAssistantLine("u3", map[string]any{"isSynthetic": true}, nil),
		"local command":   claudeAssistantLine("u4", map[string]any{"local_command_source": "slash"}, nil),
		"error line":      claudeAssistantLine("u5", map[string]any{"error": "server_error"}, nil),
		"api error line":  claudeAssistantLine("u6", map[string]any{"api_error": map[string]any{"type": "overloaded"}}, nil),
		"tool call":       toolUseLine("u7", "tool-1"),
	} {
		if evs := mapLines(line); genuine(evs) != 0 {
			t.Fatalf("%s is no genuine activity: %+v", name, evs)
		}
	}
	login := mapLines(failureLine(map[string]any{"error": "authentication_failed"}, "Not logged in"))
	if countEvents(login, func(ev Event) bool { return ev.Alert != nil && ev.Alert.Kind == wslive.NoticeLogin }) != 1 ||
		countEvents(login, func(ev Event) bool { return ev.TurnStart }) != 1 {
		t.Fatalf("the login failure's line is an alert and turn output: %+v", login)
	}
	evs = mapLines(toolUseLine("u8", "tool-2"), toolResultLine("tool-2"))
	if genuine(evs) == 0 {
		t.Fatalf("a tool result is genuine activity: %+v", evs)
	}
}

// TestAuthRefreshCodexMapperMarksGenuineActivity: streamed and completed
// replies and finished tool calls are genuine activity; blank deltas, tool
// starts, an unauthorized error and a failed turn's replay are not.
func TestAuthRefreshCodexMapperMarksGenuineActivity(t *testing.T) {
	t.Parallel()
	r := newCodexRun("s")
	r.feed(`{"method":"turn/started","params":{"threadId":"s","turn":{"id":"t"}}}`)
	if evs := r.feed(`{"method":"item/agentMessage/delta","params":{"threadId":"s","turnId":"t","itemId":"blank","delta":"  "}}`); genuine(evs) != 0 {
		t.Fatalf("a blank delta is no activity: %+v", evs)
	}
	if evs := r.feed(`{"method":"item/agentMessage/delta","params":{"threadId":"s","turnId":"t","itemId":"a","delta":"hello"}}`); genuine(evs) != 1 {
		t.Fatalf("a streamed reply is activity: %+v", evs)
	}
	if evs := r.feed(`{"method":"item/completed","params":{"threadId":"s","turnId":"t","item":{"id":"a","type":"agentMessage","text":"hello"}}}`); genuine(evs) != 1 {
		t.Fatalf("a completed reply is activity: %+v", evs)
	}
	if evs := r.feed(`{"method":"item/started","params":{"threadId":"s","turnId":"t","item":{"id":"c1","type":"commandExecution","command":"ls","status":"inProgress"}}}`); genuine(evs) != 0 {
		t.Fatalf("a tool start is no completion: %+v", evs)
	}
	if evs := r.feed(`{"method":"item/completed","params":{"threadId":"s","turnId":"t","item":{"id":"c1","type":"commandExecution","command":"ls","status":"completed","exitCode":0,"aggregatedOutput":"ok"}}}`); genuine(evs) == 0 {
		t.Fatalf("a finished tool call is activity: %+v", evs)
	}
	evs := r.feed(`{"method":"error","params":{"threadId":"s","turnId":"t","error":{"message":"login needed","codexErrorInfo":"unauthorized"},"willRetry":false}}`)
	if countEvents(evs, func(ev Event) bool { return ev.Alert != nil && ev.Alert.Kind == wslive.NoticeLogin }) != 1 || genuine(evs) != 0 {
		t.Fatalf("an unauthorized error is an alert, no activity: %+v", evs)
	}
	evs = r.feed(`{"method":"turn/completed","params":{"threadId":"s","turn":{"id":"t","status":"failed","error":{"message":"login needed","codexErrorInfo":"unauthorized"},"items":[{"id":"z","type":"agentMessage","text":"final"}]}}}`)
	if genuine(evs) != 0 || countEvents(evs, func(ev Event) bool { return ev.TurnEnd }) != 1 {
		t.Fatalf("a failed turn's replayed reply is no activity: %+v", evs)
	}
}

// loginFailedLead is a Claude lead whose first turn ended in a login
// failure through the real mapper.
func loginFailedLead(t *testing.T) (h *leadHarness, id, holder string) {
	t.Helper()
	h = newLeadHarness(t).start()
	id, holder = h.runLead("one")
	login := failureLine(map[string]any{"error": "authentication_failed"}, "Not logged in · Please run /login")
	h.holders.out(holder, stateLine(HarnessRunning), initLine("sess-1", "auto"), login,
		jsonLine(map[string]any{"type": "result", "subtype": "success", "is_error": true, "result": "Not logged in · Please run /login"}), stateLine(HarnessIdle))
	h.idle(id)
	if st := h.state(id); st.Failure == nil || st.Failure.Kind != wslive.NoticeLogin {
		t.Fatalf("login failure state = %+v", st)
	}
	return h, id, holder
}

func loginFailure(h *leadHarness, id string) bool {
	st := h.state(id)
	return st.Failure != nil && st.Failure.Kind == wslive.NoticeLogin
}

func hostLoginFailure(h *leadHarness, id string) bool {
	host := h.snapshot(id).Host
	return host != nil && host.Failure != nil && host.Failure.Kind == wslive.NoticeLogin
}

func (h *leadHarness) turnOpen(id string) (open bool) {
	c := h.runner.conv(id)
	c.do(func() { open = c.turn })
	return open
}

// TestAuthRefreshLoginFailureStaysDuringAlertedTurn: within the turn that
// raised the login failure, its own turn start, init, later replies and
// tool results do not clear it, and the failed turn's end keeps it.
func TestAuthRefreshLoginFailureStaysDuringAlertedTurn(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t).start()
	id, holder := h.runLead("one")
	h.holders.out(holder, stateLine(HarnessRunning), initLine("sess-1", "auto"),
		failureLine(map[string]any{"error": "authentication_failed"}, "Not logged in · Please run /login"),
		replyLine("u1", "words after the alert"), toolUseLine("u2", "tool-1"), toolResultLine("tool-1"))
	h.sync(id, holder)
	if !h.turnOpen(id) || !loginFailure(h, id) {
		t.Fatalf("the alerted turn cleared its own failure: %+v", h.state(id))
	}
	h.holders.out(holder, jsonLine(map[string]any{"type": "result", "subtype": "success", "is_error": true, "result": "Not logged in"}), stateLine(HarnessIdle))
	h.idle(id)
	if !loginFailure(h, id) || !hostLoginFailure(h, id) {
		t.Fatalf("the alerted turn's end cleared the failure: %+v", h.state(id))
	}
}

// TestAuthRefreshLoginFailureClearsOnResumedActivity: in a later turn the
// failure stays through the turn's start and init and a bare tool call,
// and clears at the first genuine reply or tool result, before the turn
// ends, in the state and the snapshot.
func TestAuthRefreshLoginFailureClearsOnResumedActivity(t *testing.T) {
	t.Parallel()
	for name, activity := range map[string][]string{
		"reply":       {replyLine("u2", "back to work")},
		"tool result": {toolResultLine("tool-1")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h, id, holder := loginFailedLead(t)
			h.send(id, "two")
			h.holders.out(holder, stateLine(HarnessRunning), initLine("sess-1", "auto"), toolUseLine("u1", "tool-1"))
			h.sync(id, holder)
			if !h.turnOpen(id) || !loginFailure(h, id) {
				t.Fatalf("turn start, init and a tool call cleared the failure: %+v", h.state(id))
			}
			h.holders.out(holder, activity...)
			eventually(t, "the failure to clear", func() bool { return !loginFailure(h, id) })
			if !h.turnOpen(id) {
				t.Fatal("the failure clears before the turn ends")
			}
			if hostLoginFailure(h, id) {
				t.Fatalf("the snapshot keeps the failure: %+v", h.snapshot(id).Host)
			}
		})
	}
}

// TestAuthRefreshRestartClearsLoginFailure: a refresh restart of an idle
// lead with a login failure clears it in the state and the snapshot.
func TestAuthRefreshRestartClearsLoginFailure(t *testing.T) {
	t.Parallel()
	h, id, holder := loginFailedLead(t)
	st, err := h.runner.AuthRefresh(id, authRefreshNow, 0)
	if err != nil {
		t.Fatal(err)
	}
	if st.Failure != nil || !st.Process || h.holders.opCount("stop "+holder) != 1 || h.holders.opCount("launch") != 2 {
		t.Fatalf("refresh: %+v, holder calls %v", st, h.holders.opList())
	}
	if hostLoginFailure(h, id) {
		t.Fatalf("the snapshot keeps the failure: %+v", h.snapshot(id).Host)
	}
	if _, err := h.runner.AuthRefresh(id, authRefreshNow, 0); err != nil || h.holders.opCount("launch") != 2 {
		t.Fatalf("a repeated refresh = %v, holder calls %v", err, h.holders.opList())
	}
}

// TestAuthRefreshLoginOnlyQueueEndsClean: a refresh queued only for a login
// failure survives the failure clearing on resumed activity, restarts once
// at the turn end and leaves nothing queued or failed.
func TestAuthRefreshLoginOnlyQueueEndsClean(t *testing.T) {
	t.Parallel()
	h, id, holder := loginFailedLead(t)
	h.send(id, "two")
	h.holders.out(holder, stateLine(HarnessRunning), initLine("sess-1", "auto"))
	h.sync(id, holder)
	st, err := h.runner.AuthRefresh(id, authRefreshQueue, 0)
	if err != nil || !st.AuthRefreshQueued || st.CredentialStale {
		t.Fatalf("queue for a login failure = %+v, %v", st, err)
	}
	h.holders.out(holder, replyLine("u2", "back to work"))
	eventually(t, "the failure to clear", func() bool { return !loginFailure(h, id) })
	if st := h.state(id); !st.AuthRefreshQueued || h.holders.opCount("launch") != 1 {
		t.Fatalf("the cleared failure dropped the queued refresh: %+v", st)
	}
	h.holders.out(holder, resultLine(), stateLine(HarnessIdle))
	eventually(t, "the queued restart", func() bool { return h.holders.opCount("stop "+holder) == 1 && h.holders.opCount("launch") == 2 })
	var next string
	eventually(t, "the new process", func() bool {
		next = h.record(id).HolderID
		return h.state(id).Process && next != "" && next != holder
	})
	h.quiesce(id)
	if st := h.state(id); st.AuthRefreshQueued || st.Failure != nil || st.CredentialStale {
		t.Fatalf("after the queued restart: %+v", st)
	}
	h.send(id, "three")
	h.holders.out(next, turnLines("sess-1", "u3", "fine")...)
	h.idle(id)
	if h.holders.opCount("launch") != 2 {
		t.Fatalf("a later turn restarted again: %v", h.holders.opList())
	}
}
