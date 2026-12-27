package wsagent

import (
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func owedRestartDenials(r *Runner) []string {
	ids := []string{}
	r.restartDenials.Range(func(id, _ any) bool {
		ids = append(ids, id.(string))
		return true
	})
	slices.Sort(ids)
	return ids
}

func requireOwesRestartDenial(t *testing.T, r *Runner, id string, want bool) {
	t.Helper()
	if got := slices.Contains(owedRestartDenials(r), id); got != want {
		t.Fatalf("%s owes the restart notice = %v, want %v", id, got, want)
	}
}

func awaitApprovalStartup(t *testing.T, r *Runner) {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if err := r.WaitStartupLoaded(ctx); err != nil {
		t.Fatal(err)
	}
}

// restartApprovalChildren restarts the daemon over two sleeping children and
// returns the number of processes started before.
func restartApprovalChildren(t *testing.T, h *harness) (a, b string, started int) {
	t.Helper()
	a, b = settledPair(t, h)
	started = h.backend.startCount()
	h.runner.Close()
	h.start()
	awaitApprovalStartup(t, h.runner)
	return a, b, started
}

func deliverAfterRestart(t *testing.T, h *harness, id, text string) {
	t.Helper()
	if _, err := h.runner.Deliver(id, Delivery{From: leadParent.ReplyID, Text: text}); err != nil {
		t.Fatal(err)
	}
}

func requireRestartDenial(t *testing.T, sent, mail string, want int) {
	t.Helper()
	if !strings.Contains(sent, mail) || strings.Count(sent, restartApprovalDenial) != want {
		t.Fatalf("input = %q, want %q with %d restart notices", sent, mail, want)
	}
}

// The daemon forgot every request, so each child is told with the first input
// it gets anyway, once, and is never woken for it.
func TestRequestApprovalRecoveryNoticeRidesTheFirstInput(t *testing.T) {
	t.Parallel()
	for name, park := range map[string]bool{"resident": false, "parked": true} {
		t.Run(name, func(t *testing.T) {
			h, _ := agentHarness(t, func(o *Options) { o.ParkIdleChildren = park })
			a, b, n := restartApprovalChildren(t, h)
			if owed := owedRestartDenials(h.runner); len(owed) != 2 || !slices.Contains(owed, a) || !slices.Contains(owed, b) {
				t.Fatalf("owed = %v, want %s and %s", owed, a, b)
			}
			if got := h.backend.startCount(); got != n {
				t.Fatalf("the restart woke a child: %d starts, want %d", got, n)
			}
			deliverAfterRestart(t, h, a, "first mail")
			p := h.backend.waitProc(t, n)
			requireRestartDenial(t, p.nextSent(t), "first mail", 1)
			p.reply("ok")
			wstestutil.Wait(t, "turn over", func() (bool, string) {
				rec := h.record(a)
				return !rec.TurnOpen, "turn open"
			})
			requireOwesRestartDenial(t, h.runner, a, false)
			requireOwesRestartDenial(t, h.runner, b, true)
			deliverAfterRestart(t, h, a, "second mail")
			requireRestartDenial(t, p.nextSent(t), "second mail", 0)
			if got := h.backend.startCount(); got != n+1 {
				t.Fatalf("starts = %d, want %d", got, n+1)
			}
		})
	}
}

// An input the process refused told the child nothing: the debt stays until
// one that carries the notice is accepted.
func TestRequestApprovalRecoveryNoticeSurvivesAFailedSend(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	a, _, n := restartApprovalChildren(t, h)
	h.backend.setFailSends(1)
	deliverAfterRestart(t, h, a, "first mail")
	failed := h.backend.waitProc(t, n)
	p := h.backend.waitProc(t, n+1)
	requireRestartDenial(t, p.nextSent(t), "first mail", 1)
	select {
	case text := <-failed.sent:
		t.Fatalf("the refused input was taken: %q", text)
	default:
	}
	p.reply("ok")
	wstestutil.Wait(t, "turn over", func() (bool, string) {
		rec := h.record(a)
		return !rec.TurnOpen, "turn open"
	})
	requireOwesRestartDenial(t, h.runner, a, false)
	deliverAfterRestart(t, h, a, "second mail")
	requireRestartDenial(t, p.nextSent(t), "second mail", 0)
}

// A child that may not use curl now had nothing it could repeat, so it hears
// of the loss once it is writable again.
func TestRequestApprovalRecoveryNoticeWaitsForAWritableChild(t *testing.T) {
	t.Parallel()
	f := newApprovalFixture(t)
	f.r.oweRestartDenials([]Record{f.r.resident("child").record()})
	child := f.r.resident("child")
	child.setStatus(func() { child.workerPermissionLevel = PermissionReadOnly })
	if text := child.restartDenialAmbient(); text != "" {
		t.Fatalf("a read-only child was told %q", text)
	}
	child.restartDenialAccepted()
	requireOwesRestartDenial(t, f.r, "child", true)
	child.setStatus(func() { child.workerPermissionLevel = PermissionWorkdirWrite })
	if text := child.restartDenialAmbient(); text != restartApprovalDenial {
		t.Fatalf("a writable child was told %q", text)
	}
	requireOwesRestartDenial(t, f.r, "child", true)
	child.restartDenialAccepted()
	requireOwesRestartDenial(t, f.r, "child", false)
	if text := child.restartDenialAmbient(); text != "" {
		t.Fatalf("told twice: %q", text)
	}
}

func TestRequestApprovalRecoveryOwesOpenChildrenOnly(t *testing.T) {
	t.Parallel()
	parent := &ParentRef{Kind: ParentLead, ReplyID: "lead"}
	f := newApprovalFixture(t)
	f.r.oweRestartDenials([]Record{
		{ReplyID: "lead", Lead: true},
		{ReplyID: "alone"},
		{ReplyID: "closed", Parent: parent, ClosedAt: "closed"},
		{ReplyID: "moved", Parent: parent, HandedOffAt: "moved"},
		{ReplyID: "open", Parent: parent},
	})
	if owed := owedRestartDenials(f.r); !slices.Equal(owed, []string{"open"}) {
		t.Fatalf("owed = %v", owed)
	}
}

// A restart that skipped the drain keeps nothing: the old ID is unknown and
// the same request opens a new one.
func TestRequestApprovalRecoveryForgetsRequests(t *testing.T) {
	t.Parallel()
	f := newCurlChildFixture(t, nil)
	ask := approvalTestAsk(curlSlotTestID(1), "d")
	id := pendingApproval(t, f.h.runner, f.id, f.gen, ask)
	if err := f.h.runner.DecideOwnerApproval(id, true); err != nil {
		t.Fatal(err)
	}
	awaitApprovalUsable(t, f.h.runner, id)
	f.h.runner.Close()
	f.h.start()
	r := f.h.runner
	awaitApprovalStartup(t, r)
	if err := r.DecideOwnerApproval(id, true); err != errApprovalNotOpen {
		t.Fatalf("answer to a lost request = %v", err)
	}
	if next := pendingApproval(t, r, f.id, f.h.record(f.id).OpenGen, ask); next == id {
		t.Fatal("an approval survived the restart")
	}
}

// A worker process that outlives the daemon is told by the next daemon, with
// the first input that one writes to it.
func TestRequestApprovalRecoveryReachesRejoinedWorkers(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy} {
		t.Run(backend, func(t *testing.T) {
			h, _ := workerRecoveryHarness(t, backend)
			worker, holder := spawnHeldRecoveryWorker(t, h, backend, "workdir-write")
			h.runner.Close()
			h.holders.restart()
			h.startAt("http://127.0.0.1:1")
			wait(t, "holder scan after restart", h.runner.rejoined)
			waitRejoinedReplayFinished(t, h, worker, "the rejoined worker's replay")
			requireOwesRestartDenial(t, h.runner, worker, true)
			completeRecoveryWorker(t, h, backend, holder)
			h.idle(worker)
			if _, err := h.runner.Deliver(worker, Delivery{From: leadParent.ReplyID, Text: "first mail"}); err != nil {
				t.Fatal(err)
			}
			requireRestartDenial(t, awaitHeldInput(t, h, backend, holder, "first mail"), "first mail", 1)
			wstestutil.Wait(t, "notice settled", func() (bool, string) {
				return !slices.Contains(owedRestartDenials(h.runner), worker), "still owed"
			})
			requireHeldAlive(t, h, worker, holder)
		})
	}
}
