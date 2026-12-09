package wsagent

import (
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type foldClosingProcess struct {
	Process
	entered, release chan struct{}
	once             sync.Once
}

func (p *foldClosingProcess) Close() error {
	p.once.Do(func() { close(p.entered); <-p.release })
	return p.Process.Close()
}

func submitLifecycleFold(child *conv, id string) {
	a := ApprovalRequest{ID: id, Tool: "Read", ToolUseID: id, Input: []byte(`{}`), DecisionReasonType: "classifier"}
	child.do(func() { child.handle(Event{Approval: &a}) })
}

func TestRootEscalationRunnerRootStopWindow(t *testing.T) {
	for _, exit := range []bool{false, true} {
		t.Run(map[bool]string{false: "stop", true: "exit"}[exit], func(t *testing.T) {
			h, root, child, proc, _ := rootFoldHarness(t)
			submitLifecycleFold(child, "before")
			a := rootFoldPending(t, h, root)
			var closing *foldClosingProcess
			root.do(func() {
				closing = &foldClosingProcess{Process: root.proc, entered: make(chan struct{}), release: make(chan struct{})}
				root.setStatus(func() { root.proc = closing })
			})
			done := make(chan struct{})
			var release sync.Once
			unblock := func() { release.Do(func() { close(closing.release) }) }
			t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "root stop joined", done) })
			go func() {
				root.do(func() {
					if exit {
						root.processExitedWithoutRecovery()
					} else {
						root.stopProcess("")
					}
				})
				close(done)
			}()
			wstestutil.WaitSignal(t, "root Close entered", closing.entered)
			submitLifecycleFold(child, "during")
			b := h.runner.escalations
			if b.PendingForChild(child.id) != 0 {
				t.Error("fold survived root Close window")
			}
			if _, err := b.Resolve(root.id, a.ID, a.Nonce, true, ""); err == nil {
				t.Error("retiring root resolved fold")
			}
			unblock()
			wstestutil.WaitSignal(t, "root stop completed", done)
			eventually(t, "both child approvals denied", func() bool { return len(proc.snapshot()) == 2 })
			for _, a := range proc.snapshot() {
				if a.allow {
					t.Error("root exit allowed child")
				}
			}
			if b.PendingForChild(child.id) != 0 {
				t.Fatal("fold survived root exit")
			}
			if _, err := h.runner.AnswerApprovalWithNonce(root.id, a.ID, true, "", a.Nonce); err == nil {
				t.Fatal("stopped root answered")
			}
			// A real fresh launch must reopen admission for the same address.
			h.send(root.id, "restart root")
			h.holder(root.id)
			submitLifecycleFold(child, "fresh")
			fresh := rootFoldPending(t, h, root)
			if _, err := h.runner.AnswerApprovalWithNonce(root.id, fresh.ID, true, "", fresh.Nonce); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRootEscalationRunnerChildCancellation(t *testing.T) {
	for _, turnEnd := range []bool{false, true} {
		t.Run(map[bool]string{false: "ApprovalDone", true: "TurnEnd"}[turnEnd], func(t *testing.T) {
			h, root, child, proc, _ := rootFoldHarness(t)
			submitLifecycleFold(child, "cancel")
			a := rootFoldPending(t, h, root)
			child.do(func() {
				if turnEnd {
					child.handle(Event{TurnEnd: true})
				} else {
					child.handle(Event{ApprovalDone: a.ID})
				}
			})
			child.do(func() {})
			if h.runner.escalations.PendingForChild(child.id) != 0 {
				t.Fatal("child event left pending fold")
			}
			if _, err := h.runner.AnswerApprovalWithNonce(root.id, a.ID, true, "", a.Nonce); err == nil {
				t.Fatal("canceled fold resolved")
			}
			if len(proc.snapshot()) != 0 {
				t.Fatal("cancellation answered withdrawn operation")
			}
		})
	}
}

func TestRootEscalationRunnerDelayedChildCleanupAfterRootRestart(t *testing.T) {
	h, root, child, proc, _ := rootFoldHarness(t)
	submitLifecycleFold(child, "old")
	root.do(func() { root.stopProcess("") })
	eventually(t, "old approval denied", func() bool { return len(proc.snapshot()) == 1 })

	observed, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "delayed child cleanup joined", done) })
	go func() {
		defer close(done)
		child.do(func() {
			// Reproduce the post-submit dead-root observation, then hold its
			// cleanup until the real root actor has installed a fresh process.
			if _, alive := h.runner.rootConversationID(child.record()); alive {
				t.Error("stopped root still alive")
				return
			}
			close(observed)
			<-release
			h.runner.escalations.rootUnavailable(child.id, "old")
		})
	}()
	wstestutil.WaitSignal(t, "child observed unavailable root", observed)
	h.send(root.id, "restart root")
	h.holder(root.id)
	if id, alive := h.runner.rootConversationID(child.record()); !alive || id != root.id {
		t.Fatal("fresh root is unavailable")
	}
	unblock()
	wstestutil.WaitSignal(t, "delayed child cleanup completed", done)
	submitLifecycleFold(child, "fresh")
	fresh := rootFoldPending(t, h, root)
	if _, err := h.runner.AnswerApprovalWithNonce(root.id, fresh.ID, true, "", fresh.Nonce); err != nil {
		t.Fatal(err)
	}
	eventually(t, "fresh approval answered", func() bool { return len(proc.snapshot()) == 2 })
	if answers := proc.snapshot(); answers[0].allow || !answers[1].allow || answers[1].request.ID != "fresh" {
		t.Fatalf("answers after delayed cleanup: %+v", answers)
	}
}
