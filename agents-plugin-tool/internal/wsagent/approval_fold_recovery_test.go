package wsagent

import (
	"errors"
	"testing"
)

func TestRootEscalationGenerationLifecycle(t *testing.T) {
	t.Parallel()
	b := NewRootEscalationBroker(&foldFakeClock{}, 0, nil, nil)
	sub := foldSubmission("old", func(bool, string, EscalationTerminalReason) {})
	b.SetChildGeneration("child", 1)
	if err := b.Submit(sub); err != nil {
		t.Fatal(err)
	}
	b.OnChildExit("child")
	if len(b.latestGen) != 0 || len(b.entries) != 0 {
		t.Fatal("exited process retained generation or approval")
	}
	// The runner advances procGen across process exits and registers the new
	// process before receiving approvals. A delayed request cannot reopen it.
	b.SetChildGeneration("child", 3)
	b.SetChildGeneration("child", 1)
	if err := b.Submit(sub); !errors.Is(err, ErrEscalationStaleGeneration) {
		t.Fatal("restart accepted stale request", err)
	}
	b.Close()
	b.SetChildGeneration("late", 4)
	if len(b.latestGen) != 0 || len(b.entries) != 0 {
		t.Fatal("closed broker retained or admitted generation")
	}
}

func TestClaudeChildNativeAutoAttachRecovery(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"eligible", "parent-manual", "child-readonly", "scoped"} {
		t.Run(change, func(t *testing.T) {
			backend := &fakeBackend{}
			h, root, child, _, _ := rootFoldHarness(t, backend)
			def := Profile{Backend: BackendClaude, Tools: []string{"Read", "Edit"}}
			childStrategySelection(h.runner, child, PermissionWorkdirWrite)
			var startErr error
			var proc *rootFoldProc
			child.do(func() {
				child.stopProcess("")
				startErr = child.startWorker(child.record(), def, true)
				if startErr != nil {
					return
				}
				proc = &rootFoldProc{Process: child.proc}
				child.setStatus(func() { child.proc = proc; child.activeMode = ""; child.turn = true; child.rec.TurnOpen = true })
				child.replaying = true
			})
			if startErr != nil {
				t.Fatal(startErr)
			}
			if backend.startCount() != 1 {
				t.Fatal("attach did not use worker start")
			}
			if child.effectiveApprovalStrategy() != ApprovalStrategyManual {
				t.Fatal("unobserved attach enabled native auto")
			}
			// Drive the actual Claude replay mapper, including its init mode report.
			spec := backend.start(0)
			mapper := newClaudeMapper(spec)
			child.do(func() {
				for _, ev := range mapper.mapClaudeLine([]byte(`{"type":"system","subtype":"init","tools":["Read","Edit"],"permissionMode":"auto"}`), nopReplies{}, false, true) {
					if ev.Fatal != nil {
						t.Error(ev.Fatal)
					}
					ev.Replay = true
					child.handle(ev)
				}
			})
			switch change {
			case "parent-manual":
				root.do(func() { root.setStatus(func() { root.rec.PermissionMode = "acceptEdits" }) })
			case "child-readonly":
				childStrategySelection(h.runner, child, PermissionReadOnly)
			case "scoped":
				changed := def
				changed.Tools = []string{"Bash(git status)"}
				child.do(func() { child.setStatus(func() { child.workerApprovalProfile = &changed }) })
			}
			h.runner.SetEndpoint("http://127.0.0.1:1")
			rec := child.record()
			session := h.runner.attachMCP(rec.ReplyID, "", map[string]string{}, rec.workDir(), 0, rec.Backend)
			if session == nil {
				t.Fatal("missing trusted session binding")
			}
			session.Started([]string{}, 0)
			hello, _, ok := h.runner.ResolveMCPToken(session.Token)
			if !ok || hello.ApprovalStrategy == nil {
				t.Fatal("missing trusted strategy callback")
			}
			rootFoldFixture(t, child, "claude-2.1.332-classifier-can-use-tool.jsonl", true)
			if len(proc.snapshot()) != 0 || len(h.state(root.id).Approvals) != 0 {
				t.Fatal("replay answered or folded an old approval")
			}
			child.do(func() { child.handle(Event{ReplayDone: true}) })
			if answers := proc.snapshot(); len(answers) != 1 || answers[0].allow {
				t.Fatalf("old pending approval not denied: %+v", answers)
			}
			// This is the trusted callback the MCP indirect-exec gate reads. Its
			// native_auto refusal is separately exercised by the MCP dispatch tests.
			if got := hello.ApprovalStrategy(); got != "native_auto" {
				t.Fatalf("held auto protection = %s", got)
			}
			live := ApprovalRequest{ID: "after-replay", Tool: "Bash", DecisionReasonType: "classifier"}
			child.do(func() { child.handle(Event{Approval: &live}) })
			if change == "eligible" {
				if got := rootFoldPending(t, h, root); got.ID != live.ID {
					t.Fatal(got)
				}
				if len(proc.snapshot()) != 1 {
					t.Fatal("live request auto-answered")
				}
			} else {
				answers := proc.snapshot()
				if len(answers) != 2 || answers[1].allow || len(h.state(root.id).Approvals) != 0 {
					t.Fatalf("ineligible held process escalated: %+v", answers)
				}
				child.do(func() {
					if !child.dirtyPermission {
						t.Error("ineligible held process not marked for relaunch")
					}
				})
				if got := hello.ApprovalStrategy(); got != "native_auto" {
					t.Fatal("lost protection before relaunch", got)
				}
			}
		})
	}
}

func TestRootEscalationDeadBindingRetirement(t *testing.T) {
	t.Parallel()
	h, root, child, _, _ := rootFoldHarness(t)
	rootFoldFixture(t, child, "claude-2.1.332-classifier-can-use-tool.jsonl", false)
	rootFoldPending(t, h, root)
	var closeErr error
	child.do(func() { closeErr = child.closeDeadBinding(deadCheckoutRefusal(h.root)) })
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	b := h.runner.escalations
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.latestGen) != 0 || len(b.entries) != 0 {
		t.Fatal("retired conversation retained broker state")
	}
}
