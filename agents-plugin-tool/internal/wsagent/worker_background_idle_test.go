package wsagent

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// claudeWorkerWithTask is a held Claude worker whose first turn ended while a
// native background task (a Bash run_in_background) still runs: the turn's
// reply and result came, the task list names one task, and the idle timer is
// short. bgResumeGrace is short too, for the wake-up the task's end may bring.
func claudeWorkerWithTask(t *testing.T) (h *leadHarness, got *reports, id, holder string) {
	t.Helper()
	restore := bgResumeGrace
	bgResumeGrace = 150 * time.Millisecond
	t.Cleanup(func() { bgResumeGrace = restore })
	h, got = workerRecoveryHarness(t, BackendClaude, true)
	id, holder = spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
	h.runner.conv(id).do(func() { h.runner.conv(id).idleAfter = 60 * time.Millisecond })
	h.holders.out(holder, tasksLine(1), replyLine("u1", "started"), resultLine())
	wstestutil.Wait(t, "the worker's turn to end with background task", func() (bool, string) {
		c := h.runner.conv(id)
		turn, bg := true, 0
		c.do(func() { turn, bg = c.turn, c.bgTasks })
		return !turn && bg == 1, fmt.Sprintf("turn=%v bg=%d", turn, bg)
	})
	return h, got, id, holder
}

func workerIdleState(h *leadHarness, id string) (proc bool, bg int, idleNow bool) {
	c := h.runner.conv(id)
	c.do(func() { proc, bg, idleNow = c.proc != nil, c.bgTasks, c.idleNow() })
	return
}

// TestClaudeWorkerBackgroundTaskKeepsItAlive: a worker whose harness still
// runs a background task is not idleNow: even when an idle timer is armed and
// fires, it does not stop the process, and its TurnDone mail is suppressed
// while shell-only derived holding stays true. Once the task ends, idle-only
// grace preserves holding until expiry, then holding clears without
// synthesizing fallback mail and the idle timer stops the process.
func TestClaudeWorkerBackgroundTaskKeepsItAlive(t *testing.T) {
	h, got, id, holder := claudeWorkerWithTask(t)
	c := h.runner.conv(id)
	wstestutil.Wait(t, "armed idle timer to fire without stopping worker", func() (bool, string) {
		var idleTimer bool
		c.do(func() { idleTimer = c.idle != nil })
		return !idleTimer, fmt.Sprintf("idleTimer=%v", idleTimer)
	})
	proc, bg, idleNow := workerIdleState(h, id)
	st := h.state(id)
	if !proc || bg != 1 || idleNow || h.holders.opCount("stop") != 0 || !st.Holding || !st.HoldingShell {
		t.Fatalf("worker with running background task: proc=%v bg=%d idleNow=%v ops=%v st=%+v", proc, bg, idleNow, h.holders.opList(), st)
	}
	if n := len(got.list()); n != 0 {
		t.Fatalf("the worker's turn was mailed while its task runs: %+v", got.list())
	}
	waitCtx, waitCancel := wstestutil.WaitContext(t)
	defer waitCancel()
	if res, err := h.runner.Wait(waitCtx, id, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "started" {
		t.Fatalf("settled Wait while background task runs = %+v, err=%v", res, err)
	}
	if rec := h.record(id); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("settled record while background task runs = %+v", rec)
	}

	// The task ends; no wake-up turn follows. Idle-only grace expires, holding
	// clears without fallback mail synthesis, and the idle timer stops the process.
	h.holders.out(holder, tasksLine(0))
	wstestutil.Wait(t, "background grace clears holding and idle timer stops finished worker", func() (bool, string) {
		var grace bool
		c.do(func() { grace = c.bgGraceTimer != nil })
		st := h.state(id)
		stops := h.holders.opCount("stop")
		return !grace && stops == 1 && !st.Process && !st.Holding && !st.HoldingShell, fmt.Sprintf("grace=%v stops=%d st=%+v", grace, stops, st)
	})
	c.do(func() {})
	if n := len(got.list()); n != 0 {
		t.Fatalf("unexpected fallback mail synthesized = %+v", got.list())
	}
	if rec := h.record(id); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("final record = %+v", rec)
	}
}

// TestClaudeWorkerBackgroundWakeTurnReportsOnce: the turn a finished task
// brings on its own (a running state with no send) clears the idle-only grace
// and derived holding and posts one ChildMail envelope to the parent without
// duplicating the suppressed earlier turn.
func TestClaudeWorkerBackgroundWakeTurnReportsOnce(t *testing.T) {
	h, got, id, holder := claudeWorkerWithTask(t)
	h.holders.out(holder, tasksLine(0), stateLine(HarnessRunning), replyLine("u2", "task finished"), resultLine(), stateLine(HarnessIdle))
	wstestutil.Wait(t, "the wake-up turn's mail and idle stop", func() (bool, string) {
		st := h.state(id)
		stops := h.holders.opCount("stop")
		mails := got.lead()
		return len(mails) == 1 && stops == 1 && !st.Process && !st.Holding && !st.HoldingShell,
			fmt.Sprintf("mails=%d stops=%d st=%+v", len(mails), stops, st)
	})
	h.runner.conv(id).do(func() {})
	reps := got.list()
	wantBody := childMailBody(TurnResult{Status: TurnDone, Message: "task finished"})
	if len(reps) != 1 || reps[0].recipient != leadParent.ReplyID || reps[0].env.From != "" || reps[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+id || reps[0].env.Content != wantBody {
		t.Fatalf("child mail = %+v, want one mail to %q replyTo=%q content=%q", reps, leadParent.ReplyID, wsmailbox.ReplyIDPrefix+id, wantBody)
	}
	waitCtx, waitCancel := wstestutil.WaitContext(t)
	defer waitCancel()
	if res, err := h.runner.Wait(waitCtx, id, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "task finished" {
		t.Fatalf("Wait after wake-up turn = %+v, err=%v", res, err)
	}
	if rec := h.record(id); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("record after wake-up turn = %+v", rec)
	}
}

// TestClaudeWorkerBackgroundTaskBlocksStaleRouteRestart: a rejoined worker
// whose recorded ws-mcp route this daemon does not serve restarts at an idle
// point (restartIfDue); one with a background task running is not at one, so
// its process, and the task under it, is left alone. When the task ends and
// grace expires, the restart happens without synthesizing fallback mail.
func TestClaudeWorkerBackgroundTaskBlocksStaleRouteRestart(t *testing.T) {
	h, got, id, holder := claudeWorkerWithTask(t)
	h.runner.Close()
	h.holders.restart()
	h.startAt("http://127.0.0.1:2") // not the route the worker's token was drawn on
	wstestutil.WaitSignal(t, "the rejoin", h.runner.rejoined)
	c := h.runner.conv(id)
	wstestutil.Wait(t, "rejoined replay with background task", func() (bool, string) {
		var replaying bool
		var bg int
		c.do(func() { replaying, bg = c.replaying, c.bgTasks })
		st := h.state(id)
		return !replaying && bg == 1 && st.Holding && st.HoldingShell, fmt.Sprintf("replaying=%v bg=%d st=%+v", replaying, bg, st)
	})
	proc, bg, idleNow := workerIdleState(h, id)
	st := h.state(id)
	if !proc || bg != 1 || idleNow || h.holders.opCount("stop") != 0 || h.holders.opCount("spawn") != 1 || !st.Holding || !st.HoldingShell {
		t.Fatalf("a rejoined worker with a running task was restarted: process %v, tasks %d, idleNow=%v ops %v st=%+v", proc, bg, idleNow, h.holders.opList(), st)
	}
	if n := len(got.list()); n != 0 {
		t.Fatalf("unexpected mail during rejoin with running task = %+v", got.list())
	}
	h.holders.out(holder, tasksLine(0))
	wstestutil.Wait(t, "the stale route's restart once the task ended", func() (bool, string) {
		var grace bool
		c.do(func() { grace = c.bgGraceTimer != nil })
		st := h.state(id)
		stops := h.holders.opCount("stop")
		spawns := h.holders.opCount("spawn")
		return !grace && stops == 1 && spawns == 2 && !st.Holding && !st.HoldingShell, fmt.Sprintf("grace=%v stops=%d spawns=%d st=%+v", grace, stops, spawns, st)
	})
	c.do(func() {})
	if n := len(got.list()); n != 0 {
		t.Fatalf("unexpected fallback mail = %+v", got.list())
	}
}

// TestClaudeWorkerReadsSessionStateAndTasks: only an agent.spawn worker
// (StartSpec.SessionState) asks its harness for session states and reads the
// task list; any other non-lead conversation stays as it was.
func TestClaudeWorkerReadsSessionStateAndTasks(t *testing.T) {
	t.Parallel()
	if env := claudeWorkerEnv([]string{"PATH=/bin", "CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS=0"}); !slices.Contains(env, "CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS=1") || slices.Contains(env, "CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS=0") {
		t.Fatalf("claudeWorkerEnv = %v", env)
	}
	line := []byte(`{"type":"system","subtype":"background_tasks_changed","tasks":[{"task_id":"b","task_type":"local_bash"}]}`)
	spec := claudeSpec(t, `{"backend":"claude"}`)
	if evs := newClaudeMapper(spec).mapLine(line, nopReplies{}); len(evs) != 0 {
		t.Fatalf("a plain profile conversation read the task list: %+v", evs)
	}
	spec.SessionState = true
	evs := newClaudeMapper(spec).mapLine(line, nopReplies{})
	if len(evs) != 1 || evs[0].BackgroundTasks == nil || *evs[0].BackgroundTasks != 1 {
		t.Fatalf("a worker's task list = %+v, want one task", evs)
	}
}
