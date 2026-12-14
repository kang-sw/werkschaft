package wsagent

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

const rotationStaticPrompt = "unique-worker-static-instructions-rotation"

func rotationWorker(t *testing.T, backend, mode string) (*Runner, *wsCompactBackend, *conv) {
	t.Helper()
	return rotationWorkerWith(t, backend, mode, nil)
}

// rotationWorkerWith is rotationWorker with the runner options adjusted by
// configure (when set).
func rotationWorkerWith(t *testing.T, backend, mode string, configure func(*Options)) (*Runner, *wsCompactBackend, *conv) {
	t.Helper()
	root := t.TempDir()
	r, b, parentID := newWSCompactTestRunnerWith(t, root, backend, wsconfig.CompactionModeWS,
		func(string, string, string, RestoreCause, []AgentChild) (string, error) {
			return "<ws-restore cause=\"compaction\">dynamic session recovery</ws-restore>\n", nil
		}, configure, nil)
	resolver := wsconfig.NewResolver(r.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemCompactionWorkerMode+"."+backend, mode, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if err := resolver.SetStructured(ProfilePrefix+"rotation-worker", json.RawMessage("{\"backend\":\""+backend+"\"}"), wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
	worker, err := r.Spawn(SpawnSpec{Profile: "rotation-worker", Root: root, Prompt: "original worker task", SystemPrompt: rotationStaticPrompt, Parent: &ParentRef{Kind: ParentLead, ReplyID: parentID}, PermissionLevel: PermissionWorkdirWrite, delegatedAuthority: true})
	if err != nil {
		t.Fatal(err)
	}
	c := r.conv(worker.ID)
	waitWSCompact(t, "worker initial input", func() bool {
		p := b.latest()
		if p == nil {
			return false
		}
		sends, _ := p.sent()
		var turn bool
		c.do(func() { turn = c.turn })
		return len(sends) == 1 && turn
	})
	c.do(func() { c.handle(Event{SessionID: "original-native-session"}) })
	return r, b, c
}

func assertRotationLaunch(t *testing.T, b *wsCompactBackend, c *conv, old *wsCompactProc, delivered bool) string {
	t.Helper()
	waitWSCompact(t, "replacement worker session", func() bool {
		starts, _, _ := b.snapshot()
		if len(starts) != 2 {
			return false
		}
		sends, _ := b.latest().sent()
		return !delivered || len(sends) > 0
	})
	// Backend.Start records its launch before the actor commits the new session
	// binding and delivery receipt. Join that actor action before asserting them.
	c.do(func() {})
	starts, _, _ := b.snapshot()
	instructions, err := os.ReadFile(starts[1].Instructions)
	if err != nil {
		t.Fatal(err)
	}
	if starts[1].SessionID != "" || strings.Count(string(instructions), rotationStaticPrompt) != 1 {
		t.Fatalf("fresh launch must reinstall static instructions exactly once: session=%q instructions=%s", starts[1].SessionID, instructions)
	}
	if rec := c.record(); rec.SessionID != "" {
		t.Fatalf("native session identity survived rotation: %q", rec.SessionID)
	}
	if _, commands := old.sent(); len(commands) != 0 {
		t.Fatalf("ws-mode session sent native commands: %+v", commands)
	}
	sends, _ := b.latest().sent()
	if !delivered {
		if len(sends) != 0 {
			t.Fatalf("resume=false reopened worker: %q", sends)
		}
		return ""
	}
	if strings.Contains(sends[0], rotationStaticPrompt) || !strings.Contains(sends[0], "<ws-restore") {
		t.Fatalf("delivered recovery duplicated static instructions or lost dynamic recovery: %s", sends[0])
	}
	return sends[0]
}

func TestWSWorkerSummarylessCompactRotatesAcrossHarnesses(t *testing.T) {
	for _, backend := range []string{BackendCodex, BackendClaude, BackendAgy, BackendPiRPC} {
		t.Run(backend, func(t *testing.T) {
			r, b, c := rotationWorker(t, backend, wsconfig.CompactionModeWS)
			old := b.latest()
			before := c.record()
			if res := r.Compact(before.WSKey, "", nil); res.Status != "queued" || !strings.Contains(res.Reason, "ws-managed") {
				t.Fatal(res)
			}
			c.do(func() { c.handle(Event{TurnEnd: true}) })
			first := assertRotationLaunch(t, b, c, old, true)
			if !strings.Contains(first, "original worker task") || !strings.Contains(first, "Continue the work that was pending.") {
				t.Fatalf("rotation lost task/continuation: %s", first)
			}
			after := c.record()
			if after.WSKey != before.WSKey || after.ReplyID != before.ReplyID || after.Root != before.Root {
				t.Fatal("rotation changed logical identity or worktree")
			}
		})
	}
}

func TestNativeWorkerModeInPlaceCompactionResendsStaticPrompt(t *testing.T) {
	r, b, c := rotationWorker(t, BackendCodex, wsconfig.CompactionModeNative)
	old := b.latest()
	if res := r.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
		t.Fatal(res)
	}
	c.do(func() { c.handle(Event{TurnEnd: true}) })
	waitWSCompact(t, "native compact command", func() bool { _, commands := old.sent(); return len(commands) == 1 })
	c.do(func() {
		c.handle(Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd}})
		c.handle(Event{TurnEnd: true})
	})
	waitWSCompact(t, "native recovery delivered", func() bool { sends, _ := old.sent(); return len(sends) > 1 })
	starts, _, _ := b.snapshot()
	sends, commands := old.sent()
	if len(starts) != 1 || c.record().SessionID != "original-native-session" || len(commands) != 1 || commands[0].Name != "compact" {
		t.Fatalf("explicit native mode unexpectedly rotated: starts=%d commands=%+v", len(starts), commands)
	}
	if !strings.Contains(sends[1], rotationStaticPrompt) {
		t.Fatalf("in-place Codex compaction lost its static prompt: %s", sends[1])
	}
}

func TestWSWorkerDashboardCompactRotates(t *testing.T) {
	r, b, c := rotationWorker(t, BackendCodex, wsconfig.CompactionModeWS)
	old := b.latest()
	c.do(func() { c.handle(Event{TurnEnd: true}) })
	if _, _, err := wsinbox.Send(c.inbox, wsinbox.Entry{Command: &wsinbox.Command{Name: "compact"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	c.signalInbox()
	assertRotationLaunch(t, b, c, old, false)
	c.do(func() {
		if c.compactPending != nil {
			t.Error("dashboard worker compact entered the lead Stage-1 round trip")
		}
	})
	if _, err := r.Send(c.record().ReplyID, "next worker task"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "recovery with next input", func() bool { sends, _ := b.latest().sent(); return len(sends) == 1 })
	first := assertRotationLaunch(t, b, c, old, true)
	if !strings.Contains(first, "next worker task") {
		t.Fatalf("next input lost: %s", first)
	}
}

func TestColdRestartAccountSlotNoStaticPromptDuplication(t *testing.T) {
	r, b, c := rotationWorker(t, BackendCodex, wsconfig.CompactionModeWS)
	old := b.latest()
	var restartErr error
	c.do(func() {
		c.handle(Event{TurnEnd: true})
		restartErr = c.coldRestartPendingAccountSlot("test_account_boundary")
	})
	if restartErr != nil {
		t.Fatal(restartErr)
	}
	assertRotationLaunch(t, b, c, old, false)
	if _, err := r.Send(c.record().ReplyID, "work after cold restart"); err != nil {
		t.Fatal(err)
	}
	assertRotationLaunch(t, b, c, old, true)
}

func TestWSRotationPreservesNestedToolEnvelopeCut(t *testing.T) {
	h := compactionHarness(t)
	id, holder := h.runLead("work")
	key := h.record(id).WSKey
	// ws/compact is accepted while its enclosing exec and a sibling tool
	// are still running; neither the acceptance nor a partial batch may cut.
	nested := strings.Replace(cutToolStart, "mcp__ws__compact", "mcp__ws__exec", 1)
	h.holders.out(holder, stateLine(HarnessRunning), initLine("old-native", "auto"), nested)
	h.sync(id, holder)
	if res := h.runner.Compact(key, "", nil); res.Status != "queued" {
		t.Fatal(res)
	}
	h.holders.out(holder, cutToolResult("a"))
	h.sync(id, holder)
	if cutInterrupts(h, holder) != 0 {
		t.Fatal("partial enclosing tool batch was cut")
	}
	h.holders.out(holder, cutToolResult("b"), cutToolResult("b"))
	h.sync(id, holder)
	if cutInterrupts(h, holder) != 1 {
		t.Fatal("complete tool batch must cut exactly once")
	}
	h.holders.out(holder, cutAbort, stateLine(HarnessIdle))
	next := waitHolderSwap(t, h, id, holder)
	if !strings.Contains(waitFirstInput(t, h, next), "Continue the work that was pending.") {
		t.Fatal("accepted nested cut lost its continuation")
	}
	h.runner.conv(id).do(func() {
		c := h.runner.conv(id)
		if c.cmpCount != 1 || c.compactCut.issued != nil {
			t.Error("rotation retained an accepted cut or compacted twice")
		}
	})
}

func TestWSRotationDeliversMailArrivingDuringRotation(t *testing.T) {
	h := compactionHarness(t)
	pool := newControlledSummaryPool()
	installPooledSummary(t, h.runner, pool)
	id, holder := h.runLead("work")
	key := h.record(id).WSKey
	if res := h.runner.Compact(key, "", nil); res.Status != "queued" {
		t.Fatal(res)
	}
	h.holders.out(holder, resultLine())
	awaitSummaryRequest(t, pool) // Rotation is parked on the summary job.
	h.mail.deliver(key, "mail arriving during rotation")
	h.mailSettled(id)
	close(pool.release)
	next := waitHolderSwap(t, h, id, holder)
	input := waitFirstInput(t, h, next)
	if strings.Count(input, "mail arriving during rotation") != 1 {
		t.Fatalf("continuation must deliver held mail once: %s", input)
	}
	h.holders.out(next, resultLine())
	h.sync(id, next)
	if inputs := h.userInputs(next); len(inputs) != 1 {
		t.Fatalf("held mail delivered again: %q", inputs)
	}
	h.quiesce(id)
	c := h.runner.conv(id)
	c.do(func() {
		if len(c.rec.Mail) != 0 {
			t.Errorf("mail remained stranded after delivery: %q", c.rec.Mail)
		}
	})
}
