package wsagent

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestLeadApprovalIsAnsweredOnce(t *testing.T) {
	shortActionGrace(t)
	h := newLeadHarness(t).start()
	id, holder := h.runLead("go")
	ask := func(holder, uuid, toolUse, request string) {
		t.Helper()
		h.holders.out(holder, stateLine(HarnessRunning), initLine("sess-1", "auto"), toolUseLine(uuid, toolUse), stateLine(HarnessWaiting), canUseToolLine(request, toolUse))
		eventually(t, "the prompt "+request, func() bool {
			st := h.state(id)
			return len(st.Approvals) == 1 && st.Approvals[0].ID == request
		})
	}
	ask(holder, "u1", "toolu_1", "req-1")
	st := h.state(id)
	if a := st.Approvals[0]; st.Status != StatusRunning || a.Tool != "Bash" || a.ToolUseID != "toolu_1" || a.Description != "Print hi" || !sameJSON(t, a.Input, []byte(`{"command":"echo hi"}`)) {
		t.Fatalf("state with a waiting prompt = %+v", st)
	}
	eventually(t, "the permission wait in the snapshot", func() bool {
		lead := h.snapshot(id).Lead
		return lead.Permission != nil && lead.Permission.ToolName == "Bash" && lead.Phase == wslive.PhasePermission
	})
	// The harness's wait is this prompt's: nothing else needs the user.
	time.Sleep(4 * actionGrace)
	if st := h.state(id); st.ActionNeeded != "" {
		t.Fatalf("a waiting prompt is no unanswerable wait: %q", st.ActionNeeded)
	}

	if _, err := h.runner.AnswerApproval(id, "req-1", true, ""); err != nil {
		t.Fatalf("AnswerApproval: %v", err)
	}
	answers := h.holders.inputs(holder, "control_response")
	if len(answers) != 1 || !sameJSON(t, json.RawMessage(answers[0]), []byte(`{"type":"control_response","response":{"subtype":"success","request_id":"req-1","response":{"behavior":"allow","updatedInput":{"command":"echo hi"}}}}`)) {
		t.Fatalf("answers written = %q", answers)
	}
	if _, err := h.runner.AnswerApproval(id, "req-1", true, ""); requestStatus(err) != 409 {
		t.Fatalf("a second answer should be a conflict, got %v", err)
	}
	if _, err := h.runner.AnswerApproval(id, "req-0", false, ""); requestStatus(err) != 409 {
		t.Fatalf("an answer to no prompt should be a conflict, got %v", err)
	}
	if got := h.holders.inputs(holder, "control_response"); len(got) != 1 {
		t.Fatalf("a refused answer writes nothing: %q", got)
	}
	if st := h.state(id); len(st.Approvals) != 0 || st.Status != StatusRunning {
		t.Fatalf("after the answer: %+v", st)
	}
	h.holders.out(holder, stateLine(HarnessRunning), toolResultLine("toolu_1"))
	h.sync(id, holder)
	eventually(t, "the permission wait to end", func() bool { return h.snapshot(id).Lead.Permission == nil })
	if st := h.state(id); st.ActionNeeded != "" || st.Status != StatusRunning {
		t.Fatalf("an answered prompt leaves no wait: %+v", st)
	}
	h.holders.out(holder, replyLine("u2", "done"), resultLine(), stateLine(HarnessIdle))
	h.idle(id)

	// A deny carries the user's message.
	h.send(id, "again")
	ask(holder, "u3", "toolu_2", "req-2")
	if _, err := h.runner.AnswerApproval(id, "req-2", false, "not now"); err != nil {
		t.Fatal(err)
	}
	answers = h.holders.inputs(holder, "control_response")
	if len(answers) != 2 || !sameJSON(t, json.RawMessage(answers[1]), []byte(`{"type":"control_response","response":{"subtype":"success","request_id":"req-2","response":{"behavior":"deny","message":"not now"}}}`)) {
		t.Fatalf("answers written = %q", answers)
	}
	h.holders.out(holder, stateLine(HarnessRunning), replyLine("u4", "ok"), resultLine(), stateLine(HarnessIdle))
	h.idle(id)

	// A stop ends the process and the prompt with it.
	h.send(id, "third")
	ask(holder, "u5", "toolu_3", "req-3")
	if _, err := h.runner.Stop(id); err != nil {
		t.Fatal(err)
	}
	st = h.state(id)
	rec := h.record(id)
	if len(st.Approvals) != 0 || st.Process || st.Status != StatusIdle || rec.HolderID != "" || rec.HostPID != 0 || h.holders.opCount("stop "+holder) != 1 {
		t.Fatalf("after a stop: %+v, record holder %q, holder calls %v", st, rec.HolderID, h.holders.opList())
	}
	if reg := h.row(id); reg.HostPID != 0 || !reg.Hosted {
		t.Fatalf("a stopped session's row names no process: %+v", reg)
	}
	if h.snapshot(id).Lead.Permission != nil {
		t.Fatal("a stopped session waits on no permission")
	}
	if _, err := h.runner.AnswerApproval(id, "req-3", true, ""); requestStatus(err) != 409 {
		t.Fatalf("an answer after the stop should be a conflict, got %v", err)
	}

	// So does the process's own exit.
	h.send(id, "fourth")
	var second string
	eventually(t, "a new holder", func() bool { second = h.record(id).HolderID; return second != "" && second != holder })
	if got, ok := flagValue(h.holders.spawned(second).Argv, "--resume"); !ok || got != "sess-1" {
		t.Fatalf("the next process resumes the session: %v", h.holders.spawned(second).Argv)
	}
	ask(second, "u6", "toolu_4", "req-4")
	h.holders.exit(second, 1)
	eventually(t, "the exit to end the process and its prompt", func() bool {
		st := h.state(id)
		return !st.Process && len(st.Approvals) == 0 && st.Status == StatusIdle && st.Error != "" && h.record(id).HolderID == ""
	})
}
