package wsagent

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

func agySendSteerEntry(t *testing.T, h *leadHarness, id string, entry wsinbox.Entry) (string, string) {
	t.Helper()
	now := time.Now()
	entry.Steer = true
	entry.SentAt = now.UnixMilli()
	for i := range entry.Chips {
		if entry.Chips[i].SentAt == 0 {
			entry.Chips[i].SentAt = entry.SentAt
		}
	}
	inbox := wsinbox.Dir(wsdashboard.SessionDir(h.dir, id))
	name, _, err := wsinbox.Send(inbox, entry, now)
	if err != nil {
		t.Fatal(err)
	}
	h.runner.InboxChanged(id)
	return name, strings.TrimSpace(entry.Text())
}

// TestAcpMapperReverseOrderSteerResponse pins ACP prompt-response correlation
// when a steer's own response arrives before the earlier running prompt's
// response: the steer is acknowledged directly instead of being skipped or
// mis-attributed to a later steer.
func TestAcpMapperReverseOrderSteerResponse(t *testing.T) {
	m := newAgyMapper("s")
	replies := &agyRun{m: m, answers: map[string]controlAnswer{}}
	m.promptSentText("ws-p-e-1", "initial work")
	m.promptSentSteer("ws-p-e-2", "steer one")
	m.promptSentSteer("ws-p-e-3", "steer two")

	// S1 responds before P1 with no error.
	evs := m.mapLine([]byte(`{"jsonrpc":"2.0","id":"ws-p-e-2","result":{"stopReason":"end_turn"}}`), replies)
	if !slices.ContainsFunc(evs, func(ev Event) bool {
		return ev.SteerAnswer != nil && ev.SteerAnswer.Refusal == "" && ev.SteerAnswer.Text == "steer one"
	}) {
		t.Fatalf("reverse-order S1 response did not emit matching SteerAnswer: %+v", evs)
	}
	if !slices.ContainsFunc(evs, func(ev Event) bool { return ev.UserTaken == "steer one" }) {
		t.Fatalf("reverse-order S1 response did not emit UserTaken for steer one: %+v", evs)
	}
	if slices.ContainsFunc(evs, func(ev Event) bool { return ev.TurnEnd }) {
		t.Fatalf("reverse-order S1 response ended turn while P1 and S2 remained outstanding: %+v", evs)
	}

	// P1 responds next: only S2 remains in steerOrder, so S2 is acknowledged.
	evs = m.mapLine([]byte(`{"jsonrpc":"2.0","id":"ws-p-e-1","result":{"stopReason":"end_turn"}}`), replies)
	if !slices.ContainsFunc(evs, func(ev Event) bool {
		return ev.SteerAnswer != nil && ev.SteerAnswer.Refusal == "" && ev.SteerAnswer.Text == "steer two"
	}) || !slices.ContainsFunc(evs, func(ev Event) bool { return ev.UserTaken == "steer two" }) {
		t.Fatalf("P1 response did not acknowledge S2: %+v", evs)
	}
	if slices.ContainsFunc(evs, func(ev Event) bool { return ev.TurnEnd }) {
		t.Fatalf("P1 response ended turn while S2 remained outstanding: %+v", evs)
	}

	// S2 finishes the turn cleanly with no duplicate steer signals.
	evs = m.mapLine([]byte(`{"jsonrpc":"2.0","id":"ws-p-e-3","result":{"stopReason":"end_turn"}}`), replies)
	if !slices.ContainsFunc(evs, func(ev Event) bool { return ev.TurnEnd && ev.TurnError == "" }) {
		t.Fatalf("S2 response did not end turn cleanly: %+v", evs)
	}
	if slices.ContainsFunc(evs, func(ev Event) bool { return ev.SteerAnswer != nil || ev.UserTaken != "" }) {
		t.Fatalf("final S2 response emitted duplicate steer events: %+v", evs)
	}
}

// TestAcpMapperPromptErrors pins error handling on ACP session/prompt
// responses:
//   - an ordinary prompt error ends the turn with TurnError when no other prompt remains;
//   - an ordinary prompt error while a steer is still outstanding does not falsely acknowledge that steer;
//   - a steer prompt error (-32603) emits an explicit refusal carrying the steer text without ending the running turn;
//   - a steer prompt error during a reattached/untracked active turn also refuses without ending the turn.
func TestAcpMapperPromptErrors(t *testing.T) {
	t.Run("ordinary prompt error ends turn", func(t *testing.T) {
		m := newAgyMapper("s")
		replies := &agyRun{m: m, answers: map[string]controlAnswer{}}
		m.promptSentText("ws-p-e-1", "initial work")
		evs := m.mapLine([]byte(`{"jsonrpc":"2.0","id":"ws-p-e-1","error":{"code":-32603,"message":"backend failure"}}`), replies)
		if slices.ContainsFunc(evs, func(ev Event) bool { return ev.SteerAnswer != nil }) {
			t.Fatalf("ordinary prompt error emitted SteerAnswer: %+v", evs)
		}
		if !slices.ContainsFunc(evs, func(ev Event) bool { return ev.TurnEnd && strings.Contains(ev.TurnError, "backend failure") }) {
			t.Fatalf("ordinary prompt error did not emit TurnEnd with error: %+v", evs)
		}
	})

	t.Run("ordinary prompt error does not falsely acknowledge pending steer", func(t *testing.T) {
		m := newAgyMapper("s")
		replies := &agyRun{m: m, answers: map[string]controlAnswer{}}
		m.promptSentText("ws-p-e-1", "initial work")
		m.promptSentSteer("ws-p-e-2", "pending steer")

		evs := m.mapLine([]byte(`{"jsonrpc":"2.0","id":"ws-p-e-1","error":{"code":-32603,"message":"upstream error"}}`), replies)
		if slices.ContainsFunc(evs, func(ev Event) bool { return ev.SteerAnswer != nil || ev.UserTaken != "" || ev.TurnEnd }) {
			t.Fatalf("P1 error falsely acknowledged S1 or ended turn: %+v", evs)
		}
		// S1 then succeeds on its own response -> acknowledged and ends turn.
		evs = m.mapLine([]byte(`{"jsonrpc":"2.0","id":"ws-p-e-2","result":{"stopReason":"end_turn"}}`), replies)
		if !slices.ContainsFunc(evs, func(ev Event) bool {
			return ev.SteerAnswer != nil && ev.SteerAnswer.Refusal == "" && ev.SteerAnswer.Text == "pending steer"
		}) || !slices.ContainsFunc(evs, func(ev Event) bool { return ev.UserTaken == "pending steer" }) ||
			!slices.ContainsFunc(evs, func(ev Event) bool { return ev.TurnEnd && ev.TurnError == "" }) {
			t.Fatalf("S1 completion after P1 error did not ack steer and end turn: %+v", evs)
		}
	})

	t.Run("steer -32603 refusal keeps running prompt alive", func(t *testing.T) {
		m := newAgyMapper("s")
		replies := &agyRun{m: m, answers: map[string]controlAnswer{}}
		m.promptSentText("ws-p-e-1", "initial work")
		m.promptSentSteer("ws-p-e-2", "board answer (45)=b")

		evs := m.mapLine([]byte(`{"jsonrpc":"2.0","id":"ws-p-e-2","error":{"code":-32603,"message":"Can't add this prompt to session s: waiting for a permission or question answer"}}`), replies)
		if !slices.ContainsFunc(evs, func(ev Event) bool {
			return ev.SteerAnswer != nil &&
				strings.Contains(ev.SteerAnswer.Refusal, "waiting for a permission or question answer") &&
				ev.SteerAnswer.Text == "board answer (45)=b"
		}) {
			t.Fatalf("rejected steer did not emit matching refusal SteerAnswer: %+v", evs)
		}
		if slices.ContainsFunc(evs, func(ev Event) bool { return ev.TurnEnd || ev.UserTaken != "" }) {
			t.Fatalf("rejected steer ended running turn or emitted UserTaken: %+v", evs)
		}

		// P1 finishes cleanly with no error and no stray steer acknowledgement.
		evs = m.mapLine([]byte(`{"jsonrpc":"2.0","id":"ws-p-e-1","result":{"stopReason":"end_turn"}}`), replies)
		if !slices.ContainsFunc(evs, func(ev Event) bool { return ev.TurnEnd && ev.TurnError == "" }) {
			t.Fatalf("P1 completion after steer refusal did not end cleanly: %+v", evs)
		}
		if slices.ContainsFunc(evs, func(ev Event) bool { return ev.SteerAnswer != nil || ev.UserTaken != "" }) {
			t.Fatalf("P1 completion emitted stray steer events after refusal: %+v", evs)
		}
	})

	t.Run("steer refusal on reattached untracked turn keeps turn open", func(t *testing.T) {
		m := newAgyMapper("s")
		replies := &agyRun{m: m, answers: map[string]controlAnswer{}}
		start := uint64(1)
		m.reattachedPromptAfter = &start
		m.promptSentSteer("ws-p-e-9", "reattached steer")

		evs := m.mapLine([]byte(`{"jsonrpc":"2.0","id":"ws-p-e-9","error":{"code":-32603,"message":"waiting for a permission or question answer"}}`), replies)
		if !slices.ContainsFunc(evs, func(ev Event) bool {
			return ev.SteerAnswer != nil && ev.SteerAnswer.Refusal != "" && ev.SteerAnswer.Text == "reattached steer"
		}) {
			t.Fatalf("reattached steer refusal missing SteerAnswer: %+v", evs)
		}
		if slices.ContainsFunc(evs, func(ev Event) bool { return ev.TurnEnd }) {
			t.Fatalf("reattached steer refusal prematurely ended reattached turn: %+v", evs)
		}
	})
}

// TestAgyLeadSteerRejected32603RequeuesForNextIdleTurn reproduces the live
// ACP -32603 rejection incident end-to-end on a hosted agy lead: a dashboard
// board-answer steer rejected while Turn 1 is waiting on a permission/question
// stays staged in runner-claims/ (never drained prematurely), leaves Turn 1
// running, requeues its exact original text for Turn 2, delivers it once on
// idle, and records a single user chat bubble with zero loss.
func TestAgyLeadSteerRejected32603RequeuesForNextIdleTurn(t *testing.T) {
	h, f := newAgyLeadHarness(t)
	h.startAt("http://127.0.0.1:1")
	id := h.lead(BackendAgy, LeadOptions{}).ID
	f.replyID = id
	inbox := wsinbox.Dir(wsdashboard.SessionDir(h.dir, id))

	h.send(id, "turn one")
	holder := h.holder(id)
	eventually(t, "Turn 1 prompt", func() bool { return len(agyPromptIDs(h, holder)) == 1 })
	h.quiesce(id)

	// Submit a steered dashboard board answer while Turn 1 is active.
	entry := wsinbox.Entry{
		Parts: []string{"answers"},
		Chips: []wsinbox.Chip{{ID: "45", Answer: "b"}},
	}
	claimName, wantAnswerText := agySendSteerEntry(t, h, id, entry)
	eventually(t, "steer prompt sent", func() bool { return len(agyPromptIDs(h, holder)) == 2 })
	h.quiesce(id)

	// Before ACP confirms acceptance: claim is staged in runner-claims/, not drained/,
	// and no duplicate/premature user bubble has been appended to the ring yet.
	if claims, err := wsinbox.ClaimNames(inbox); err != nil || !slices.Equal(claims, []string{claimName}) {
		t.Fatalf("in-flight steer claims = %v (%v), want [%s]", claims, err, claimName)
	}
	if drained, err := wsinbox.Drained(inbox); err != nil || len(drained) != 1 {
		t.Fatalf("drained count while steer is unconfirmed = %d (%v), want 1 (only Turn 1)", len(drained), err)
	}
	if got := ringTexts(h.ring(id), wslive.RingUser); len(got) != 1 {
		t.Fatalf("ring user bubbles before steer confirmation = %q, want only Turn 1", got)
	}

	// ACP rejects the steer with -32603 (permission/question pending).
	ids := agyPromptIDs(h, holder)
	h.holders.out(holder, `{"jsonrpc":"2.0","id":"`+ids[1]+`","error":{"code":-32603,"message":"Can't add this prompt to session agy-s1: the session is waiting for a permission or question answer. Answer the pending request before sending another prompt."}}`)
	eventually(t, "requeued input after refusal", func() bool { return len(h.record(id).Queued) == 1 })
	h.quiesce(id)

	// Turn 1 stays alive; the steer is requeued with its exact original text and claim intact.
	if st := h.state(id); st.Status != StatusRunning {
		t.Fatalf("status after steer refusal = %q, want %q", st.Status, StatusRunning)
	}
	rec := h.record(id)
	if len(rec.Queued) != 1 || rec.Queued[0].Text != wantAnswerText || !slices.Equal(rec.Queued[0].InboxClaims, []string{claimName}) {
		t.Fatalf("requeued input after refusal = %+v, want text %q with claim %q", rec.Queued, wantAnswerText, claimName)
	}
	if claims, err := wsinbox.ClaimNames(inbox); err != nil || !slices.Equal(claims, []string{claimName}) {
		t.Fatalf("claims after steer refusal = %v (%v), want [%s]", claims, err, claimName)
	}
	if drained, err := wsinbox.Drained(inbox); err != nil || len(drained) != 1 {
		t.Fatalf("drained after steer refusal = %d (%v), want 1 (rejected steer must not enter drained/)", len(drained), err)
	}

	// Turn 1 finishes -> Turn 2 automatically starts with the exact requeued answer.
	h.holders.out(holder, `{"jsonrpc":"2.0","id":"`+ids[0]+`","result":{"stopReason":"end_turn"}}`)
	eventually(t, "Turn 2 prompt after idle requeue", func() bool { return len(agyPromptIDs(h, holder)) == 3 })
	h.quiesce(id)

	prompts := agyPromptTexts(h, holder)
	if len(prompts) != 3 || !strings.Contains(prompts[2], wantAnswerText) {
		t.Fatalf("Turn 2 prompt = %q, want exact requeued answer %q", prompts, wantAnswerText)
	}
	if claims, err := wsinbox.ClaimNames(inbox); err != nil || len(claims) != 0 {
		t.Fatalf("claims after Turn 2 send = %v (%v), want empty", claims, err)
	}
	if drained, err := wsinbox.Drained(inbox); err != nil || len(drained) != 2 {
		t.Fatalf("drained after Turn 2 send = %d (%v), want 2", len(drained), err)
	}

	// Finish Turn 2 and verify exactly two user bubbles total (zero duplicates).
	ids = agyPromptIDs(h, holder)
	h.holders.out(holder, `{"jsonrpc":"2.0","id":"`+ids[2]+`","result":{"stopReason":"end_turn"}}`)
	h.idle(id)
	if got := ringTexts(h.ring(id), wslive.RingUser); len(got) != 2 {
		t.Fatalf("ring user bubbles after Turn 2 = %d (%q), want 2", len(got), got)
	}
}

// TestAgyLeadSteerHeldWhilePermissionPending verifies that when an ACP lead
// already has a known-pending permission request, a steered dashboard message
// stays held in the inbox until the approval is answered, then steers cleanly
// and acknowledges its claim upon acceptance.
func TestAgyLeadSteerHeldWhilePermissionPending(t *testing.T) {
	h, f := newAgyLeadHarness(t)
	h.startAt("http://127.0.0.1:1")
	id := h.lead(BackendAgy, LeadOptions{}).ID
	f.replyID = id
	inbox := wsinbox.Dir(wsdashboard.SessionDir(h.dir, id))

	h.send(id, "turn one")
	holder := h.holder(id)
	eventually(t, "Turn 1 prompt", func() bool { return len(agyPromptIDs(h, holder)) == 1 })

	// Emit a pending permission request on Turn 1.
	h.holders.out(holder,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-s1","update":{"sessionUpdate":"tool_call","toolCallId":"c-perm","name":"run_command","status":"in_progress","args":{"CommandLine":"ls"}}}}`,
		`{"jsonrpc":"2.0","method":"session/request_permission","params":{"sessionId":"agy-s1","toolCall":{"toolCallId":"c-perm","name":"run_command","title":"ls","args":{"CommandLine":"ls"}},"options":[{"optionId":"allow","kind":"allow_once"},{"optionId":"deny","kind":"reject_once"}]},"id":"perm-1"}`,
	)
	eventually(t, "pending approval", func() bool { return len(h.state(id).Approvals) == 1 })

	// Send a steered dashboard message while approval is pending -> must stay held.
	_, _ = agySendSteerEntry(t, h, id, wsinbox.Entry{
		Parts: []string{"answers"},
		Chips: []wsinbox.Chip{{ID: "12", Answer: "yes"}},
	})
	h.quiesce(id)
	if got := len(agyPromptIDs(h, holder)); got != 1 {
		t.Fatalf("prompts written while approval pending = %d, want 1 (steer must be held)", got)
	}
	if held, err := wsinbox.Held(inbox); err != nil || len(held) != 1 {
		t.Fatalf("held entries while approval pending = %d (%v), want 1", len(held), err)
	}

	// Answer the approval -> held steer is dispatched into the running turn.
	if _, err := h.runner.AnswerApproval(id, "c-perm", true, ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "held steer dispatched after approval clears", func() bool { return len(agyPromptIDs(h, holder)) == 2 })

	// Accept the steer via P1 completion and finish S1.
	ids := agyPromptIDs(h, holder)
	h.holders.out(holder, `{"jsonrpc":"2.0","id":"`+ids[0]+`","result":{"stopReason":"end_turn"}}`)
	eventually(t, "accepted steer claim moved to drained", func() bool {
		claims, _ := wsinbox.ClaimNames(inbox)
		drained, _ := wsinbox.Drained(inbox)
		return len(claims) == 0 && len(drained) == 2
	})
	h.holders.out(holder, `{"jsonrpc":"2.0","id":"`+ids[1]+`","result":{"stopReason":"end_turn"}}`)
	h.idle(id)

	if got := ringTexts(h.ring(id), wslive.RingUser); len(got) != 2 {
		t.Fatalf("ring user bubbles = %d (%q), want 2", len(got), got)
	}
}

// TestAgyLeadFailedSteerTransportWriteRequeuesCleanly verifies that a broken
// pipe / write error on st.Steer(text) for a confirmed-steer ACP lead cleanly
// requeues the exact user input into Record.Queued, keeps its claim out of
// drained/, restarts the process, and delivers it once with no duplicate bubble.
func TestAgyLeadFailedSteerTransportWriteRequeuesCleanly(t *testing.T) {
	h, f := newAgyLeadHarness(t)
	h.startAt("http://127.0.0.1:1")
	id := h.lead(BackendAgy, LeadOptions{}).ID
	f.replyID = id
	inbox := wsinbox.Dir(wsdashboard.SessionDir(h.dir, id))

	h.send(id, "turn one")
	holder1 := h.holder(id)
	eventually(t, "Turn 1 prompt", func() bool { return len(agyPromptIDs(h, holder1)) == 1 })
	h.quiesce(id)

	// Fail the very next ACP Input write (the steer's session/prompt).
	h.holders.failInputs("", 1)
	entry := wsinbox.Entry{
		Parts: []string{"retry this answer"},
		Chips: []wsinbox.Chip{{ID: "77", Answer: "b"}},
	}
	_, wantText := agySendSteerEntry(t, h, id, entry)

	// The runner stops the broken holder, starts a fresh holder, and delivers the requeued answer.
	eventually(t, "replacement holder starts and delivers recovered steer", func() bool {
		holder2 := h.holder(id)
		return holder2 != "" && holder2 != holder1 && len(agyPromptIDs(h, holder2)) == 1
	})
	holder2 := h.holder(id)
	prompts := agyPromptTexts(h, holder2)
	if len(prompts) != 1 || !strings.Contains(prompts[0], wantText) {
		t.Fatalf("recovered prompt on holder2 = %q, want %q", prompts, wantText)
	}
	if claims, err := wsinbox.ClaimNames(inbox); err != nil || len(claims) != 0 {
		t.Fatalf("claims after recovered send = %v (%v), want empty", claims, err)
	}
	if drained, err := wsinbox.Drained(inbox); err != nil || len(drained) != 2 {
		t.Fatalf("drained after recovered send = %d (%v), want 2", len(drained), err)
	}

	h.holders.out(holder2, `{"jsonrpc":"2.0","id":"`+agyPromptIDs(h, holder2)[0]+`","result":{"stopReason":"end_turn"}}`)
	h.idle(id)
	if got := ringTexts(h.ring(id), wslive.RingUser); len(got) != 2 {
		t.Fatalf("ring user bubbles = %d (%q), want 2", len(got), got)
	}
}

// TestAgyLeadProcessExitWithUnconfirmedSteerRequeuesCleanly verifies that when
// the holder/process exits while an unconfirmed dashboard steer is in flight,
// processEnded requeues the steer cleanly into Record.Queued and the next
// restarted process delivers the exact original message with zero loss and a
// single chat bubble.
func TestAgyLeadProcessExitWithUnconfirmedSteerRequeuesCleanly(t *testing.T) {
	h, f := newAgyLeadHarness(t)
	h.startAt("http://127.0.0.1:1")
	id := h.lead(BackendAgy, LeadOptions{}).ID
	f.replyID = id
	inbox := wsinbox.Dir(wsdashboard.SessionDir(h.dir, id))

	h.send(id, "turn one")
	holder1 := h.holder(id)
	eventually(t, "Turn 1 prompt", func() bool { return len(agyPromptIDs(h, holder1)) == 1 })
	h.quiesce(id)

	entry := wsinbox.Entry{
		Parts: []string{"survive process exit"},
		Chips: []wsinbox.Chip{{ID: "88", Answer: "a"}},
	}
	claimName, wantText := agySendSteerEntry(t, h, id, entry)
	eventually(t, "steer prompt written to holder1", func() bool { return len(agyPromptIDs(h, holder1)) == 2 })
	h.quiesce(id)

	// Confirm it is still staged in runner-claims/ before the crash.
	if claims, err := wsinbox.ClaimNames(inbox); err != nil || !slices.Equal(claims, []string{claimName}) {
		t.Fatalf("claims before holder exit = %v (%v), want [%s]", claims, err, claimName)
	}

	// Crash/exit holder1 before ACP responds to either P1 or S1.
	h.holders.exit(holder1, 1)

	eventually(t, "holder2 starts and delivers requeued unconfirmed steer", func() bool {
		holder2 := h.holder(id)
		return holder2 != "" && holder2 != holder1 && len(agyPromptIDs(h, holder2)) == 1
	})
	holder2 := h.holder(id)
	prompts := agyPromptTexts(h, holder2)
	if len(prompts) != 1 || !strings.Contains(prompts[0], wantText) {
		t.Fatalf("recovered prompt after holder exit = %q, want %q", prompts, wantText)
	}
	if claims, err := wsinbox.ClaimNames(inbox); err != nil || len(claims) != 0 {
		t.Fatalf("claims after recovery send = %v (%v), want empty", claims, err)
	}
	if drained, err := wsinbox.Drained(inbox); err != nil || len(drained) != 2 {
		t.Fatalf("drained after recovery send = %d (%v), want 2", len(drained), err)
	}

	h.holders.out(holder2, `{"jsonrpc":"2.0","id":"`+agyPromptIDs(h, holder2)[0]+`","result":{"stopReason":"end_turn"}}`)
	h.idle(id)
	if got := ringTexts(h.ring(id), wslive.RingUser); len(got) != 2 {
		t.Fatalf("ring user bubbles after exit recovery = %d (%q), want 2", len(got), got)
	}
}

// TestAgyLeadConsecutiveDashboardAndMailboxSteers exercises mixed and combined
// outcomes when a dashboard steer and a mailbox steer are both in flight on an
// active ACP lead turn.
func TestAgyLeadConsecutiveDashboardAndMailboxSteers(t *testing.T) {
	t.Run("dashboard rejected and mail accepted", func(t *testing.T) {
		h, f := newAgyLeadHarness(t)
		h.startAt("http://127.0.0.1:1")
		id := h.lead(BackendAgy, LeadOptions{}).ID
		f.replyID = id
		inbox := wsinbox.Dir(wsdashboard.SessionDir(h.dir, id))

		h.send(id, "turn one")
		holder := h.holder(id)
		eventually(t, "Turn 1 prompt", func() bool { return len(agyPromptIDs(h, holder)) == 1 })
		h.quiesce(id)

		// Steer D1 (dashboard) then M1 (mailbox).
		entry := wsinbox.Entry{Parts: []string{"answers"}, Chips: []wsinbox.Chip{{ID: "31", Answer: "alpha"}}}
		claimName, wantDash := agySendSteerEntry(t, h, id, entry)
		eventually(t, "D1 sent", func() bool { return len(agyPromptIDs(h, holder)) == 2 })

		c := h.runner.conv(id)
		steered := false
		c.do(func() { steered = c.steerMail(ClaimedMail{Text: "peer status update", Sender: "worker-1"}) })
		if !steered {
			t.Fatal("M1 mailbox steer was not accepted for write")
		}
		eventually(t, "M1 sent", func() bool { return len(agyPromptIDs(h, holder)) == 3 })
		h.quiesce(id)

		ids := agyPromptIDs(h, holder)
		// Reject D1 (-32603); P1 completes and accepts M1; M1 completes Turn 1.
		h.holders.out(holder,
			`{"jsonrpc":"2.0","id":"`+ids[1]+`","error":{"code":-32603,"message":"waiting for a permission or question answer"}}`,
			`{"jsonrpc":"2.0","id":"`+ids[0]+`","result":{"stopReason":"end_turn"}}`,
			`{"jsonrpc":"2.0","id":"`+ids[2]+`","result":{"stopReason":"end_turn"}}`,
		)

		// Turn 2 starts automatically with D1 ONLY (M1 was already accepted in Turn 1).
		eventually(t, "Turn 2 delivers requeued D1", func() bool { return len(agyPromptIDs(h, holder)) == 4 })
		h.quiesce(id)

		prompts := agyPromptTexts(h, holder)
		if !strings.Contains(prompts[3], wantDash) {
			t.Fatalf("Turn 2 prompt = %q, want dashboard answer %q", prompts[3], wantDash)
		}
		if strings.Contains(prompts[3], "peer status update") {
			t.Fatalf("Turn 2 prompt duplicated accepted mailbox steer: %q", prompts[3])
		}
		if claims, err := wsinbox.ClaimNames(inbox); err != nil || len(claims) != 0 {
			t.Fatalf("claims after Turn 2 = %v (%v), want empty (claim %s acked)", claims, err, claimName)
		}

		ids = agyPromptIDs(h, holder)
		h.holders.out(holder, `{"jsonrpc":"2.0","id":"`+ids[3]+`","result":{"stopReason":"end_turn"}}`)
		h.idle(id)
		if rec := h.record(id); len(rec.Mail) != 0 || len(rec.Queued) != 0 {
			t.Fatalf("record still has leftover mail/queued: mail=%q queued=%+v", rec.Mail, rec.Queued)
		}
		if got := ringTexts(h.ring(id), wslive.RingUser); len(got) != 2 {
			t.Fatalf("ring user bubbles = %d (%q), want 2", len(got), got)
		}
	})

	t.Run("both dashboard and mail rejected requeue cleanly without duplicate legend", func(t *testing.T) {
		h, f := newAgyLeadHarness(t)
		h.startAt("http://127.0.0.1:1")
		id := h.lead(BackendAgy, LeadOptions{}).ID
		f.replyID = id
		inbox := wsinbox.Dir(wsdashboard.SessionDir(h.dir, id))

		h.send(id, "turn one")
		holder := h.holder(id)
		eventually(t, "Turn 1 prompt", func() bool { return len(agyPromptIDs(h, holder)) == 1 })
		h.quiesce(id)

		entry := wsinbox.Entry{Parts: []string{"answers"}, Chips: []wsinbox.Chip{{ID: "32", Answer: "beta"}}}
		_, wantDash := agySendSteerEntry(t, h, id, entry)
		eventually(t, "D1 sent", func() bool { return len(agyPromptIDs(h, holder)) == 2 })

		c := h.runner.conv(id)
		steered := false
		c.do(func() { steered = c.steerMail(ClaimedMail{Text: "peer follow-up", Sender: "worker-2"}) })
		if !steered {
			t.Fatal("M1 mailbox steer was not accepted for write")
		}
		eventually(t, "M1 sent", func() bool { return len(agyPromptIDs(h, holder)) == 3 })
		h.quiesce(id)

		ids := agyPromptIDs(h, holder)
		// Reject both D1 and M1, then finish P1.
		h.holders.out(holder,
			`{"jsonrpc":"2.0","id":"`+ids[1]+`","error":{"code":-32603,"message":"waiting for a permission or question answer"}}`,
			`{"jsonrpc":"2.0","id":"`+ids[2]+`","error":{"code":-32603,"message":"waiting for a permission or question answer"}}`,
			`{"jsonrpc":"2.0","id":"`+ids[0]+`","result":{"stopReason":"end_turn"}}`,
		)

		eventually(t, "Turn 2 delivers both requeued steers", func() bool { return len(agyPromptIDs(h, holder)) == 4 })
		h.quiesce(id)

		prompts := agyPromptTexts(h, holder)
		if !strings.Contains(prompts[3], wantDash) || !strings.Contains(prompts[3], "peer follow-up") {
			t.Fatalf("Turn 2 prompt missing requeued dashboard or mail text: %q", prompts[3])
		}
		if strings.Count(prompts[3], "peer follow-up") != 1 {
			t.Fatalf("Turn 2 prompt duplicated mail text: %q", prompts[3])
		}
		if strings.Count(prompts[3], "ws-mail-legend") > 1 {
			t.Fatalf("Turn 2 prompt duplicated mail legend: %q", prompts[3])
		}
		if claims, err := wsinbox.ClaimNames(inbox); err != nil || len(claims) != 0 {
			t.Fatalf("claims after Turn 2 = %v (%v), want empty", claims, err)
		}

		ids = agyPromptIDs(h, holder)
		h.holders.out(holder, `{"jsonrpc":"2.0","id":"`+ids[3]+`","result":{"stopReason":"end_turn"}}`)
		h.idle(id)
		if got := ringTexts(h.ring(id), wslive.RingUser); len(got) != 2 {
			t.Fatalf("ring user bubbles = %d (%q), want 2", len(got), got)
		}
	})
}
