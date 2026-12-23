package wsagent

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

// workflow_mode_switch_test.go pins the launch-pin authority across
// harness switches and ordinary (non-apply) external rotations: a failed
// switch/rotation must restore the source pin exactly (stamp, binding,
// durable-fresh marker, intent) and never publish the replacement's fresh
// stamp or projection, while a successful switch captures the effective
// mode fresh on the target — including a durable Werk target whose
// preassigned session id is a first launch, not a resume.

// stagedWorkflowStampPresent reports (on the conv loop) whether a deferred
// workflow stamp is still staged. A staged stamp left behind by a settled
// rotation would keep the kick gate held.
func stagedWorkflowStampPresent(c *conv) bool {
	present := false
	c.do(func() { present = c.workflowModeStagedStamp != nil })
	return present
}

func requireWorkflowPin(t *testing.T, rec Record, wantMode wsflowmode.ModeID, wantBackend string) {
	t.Helper()
	if rec.WorkflowModeApplied != string(wantMode) {
		t.Fatalf("raw workflow stamp = %q, want %q (binding=%+v)", rec.WorkflowModeApplied, wantMode, rec.WorkflowModeBinding)
	}
	if rec.WorkflowModeBinding == nil || rec.WorkflowModeBinding.Backend != wantBackend {
		t.Fatalf("workflow binding = %+v, want backend %q", rec.WorkflowModeBinding, wantBackend)
	}
	if got := appliedWorkflowMode(rec); got != wantMode {
		t.Fatalf("validated applied mode = %q, want %q (rec=%+v binding=%+v)", got, wantMode, rec, rec.WorkflowModeBinding)
	}
}

// workflowSwitchPinLead builds a git-backed claude lead pinned at wsflow,
// then flips the effective config to vanilla and waits for the stale
// projection (applied wsflow vs effective vanilla).
func workflowSwitchPinLead(t *testing.T, env *switchTestEnv) (string, *conv, Record) {
	t.Helper()
	initGitRepo(t, env.root)
	setModeGlobal(t, env.runner, string(wsflowmode.ModeWSFlow))
	st := env.createLead(BackendClaude, LeadOptions{})
	env.sendAndSettle(st.ID, "pin source context", env.claude, "claude-sid-pin")
	c := env.runner.conv(st.ID)
	if c == nil {
		t.Fatal("resident conv missing")
	}
	before := c.record()
	requireWorkflowPin(t, before, wsflowmode.ModeWSFlow, BackendClaude)

	setModeGlobal(t, env.runner, string(wsflowmode.ModeVanilla))
	env.runner.RefreshWorkflowModes()
	eventually(t, "stale projection before switch", func() bool {
		got, err := env.runner.Get(st.ID)
		return err == nil && got.WorkflowModeApplied == string(wsflowmode.ModeWSFlow) &&
			got.WorkflowModeEffective == string(wsflowmode.ModeVanilla) && got.WorkflowModeStale
	})
	return st.ID, c, before
}

func TestWorkflowModeFailedSwitchAuditRestoresPin(t *testing.T) {
	env := newSwitchTestEnv(t, nil)
	id, c, before := workflowSwitchPinLead(t, env)

	env.codex.mu.Lock()
	env.codex.failAuditErr = errors.New("audit disk full")
	env.codex.mu.Unlock()

	if err := env.runner.SwitchHarness(context.Background(), id, HarnessSwitchSpec{Backend: BackendCodex}); err == nil {
		t.Fatal("expected audit failure to abort the switch")
	}
	c.do(func() {})
	after := c.record()
	if after.WorkflowModeApplied != before.WorkflowModeApplied ||
		!reflect.DeepEqual(after.WorkflowModeBinding, before.WorkflowModeBinding) ||
		after.WorkflowModeDurableFreshSessionID != before.WorkflowModeDurableFreshSessionID ||
		!reflect.DeepEqual(after.PendingWorkflowMode, before.PendingWorkflowMode) {
		t.Fatalf("failed switch changed workflow authority\nbefore applied=%q binding=%+v marker=%q intent=%+v\nafter  applied=%q binding=%+v marker=%q intent=%+v",
			before.WorkflowModeApplied, before.WorkflowModeBinding, before.WorkflowModeDurableFreshSessionID, before.PendingWorkflowMode,
			after.WorkflowModeApplied, after.WorkflowModeBinding, after.WorkflowModeDurableFreshSessionID, after.PendingWorkflowMode)
	}
	requireWorkflowPin(t, after, wsflowmode.ModeWSFlow, BackendClaude)
	if after.Backend != BackendClaude || after.SessionID != before.SessionID {
		t.Fatalf("failed switch changed source identity: backend=%q session=%q, want %q/%q",
			after.Backend, after.SessionID, BackendClaude, before.SessionID)
	}
	disk := env.diskRecord(id)
	requireWorkflowPin(t, disk, wsflowmode.ModeWSFlow, BackendClaude)
	if stagedWorkflowStampPresent(c) {
		t.Fatal("staged workflow stamp survived the failed switch (kick gate would stick)")
	}
	// The projection must never have published the target's vanilla stamp:
	// it still reads the source pin against the vanilla effective mode.
	eventually(t, "projection retains source pin after failed switch", func() bool {
		got, err := env.runner.Get(id)
		return err == nil && got.WorkflowModeApplied == string(wsflowmode.ModeWSFlow) &&
			got.WorkflowModeEffective == string(wsflowmode.ModeVanilla) && got.WorkflowModeStale
	})
	// And the source session still resumes: no staged stamp gates the kick.
	env.sendAndSettle(id, "resume after failed switch", env.claude, "claude-sid-pin")
}

func TestWorkflowModeSuccessfulSwitchCapturesFreshMode(t *testing.T) {
	env := newSwitchTestEnv(t, nil)
	id, c, before := workflowSwitchPinLead(t, env)

	if err := env.runner.SwitchHarness(context.Background(), id, HarnessSwitchSpec{Backend: BackendCodex}); err != nil {
		t.Fatalf("switch: %v", err)
	}
	c.do(func() {})
	rec := c.record()
	if rec.Backend != BackendCodex {
		t.Fatalf("backend after switch = %q, want %q", rec.Backend, BackendCodex)
	}
	requireWorkflowPin(t, rec, wsflowmode.ModeVanilla, BackendCodex)
	if rec.WorkflowModeBinding.HolderID == "" || rec.WorkflowModeBinding.HolderID != rec.HolderID {
		t.Fatalf("switched binding holder = %q, record holder = %q", rec.WorkflowModeBinding.HolderID, rec.HolderID)
	}
	if rec.WorkflowModeDurableFreshSessionID != before.WorkflowModeDurableFreshSessionID {
		t.Fatalf("durable fresh marker after switch = %q, want source %q",
			rec.WorkflowModeDurableFreshSessionID, before.WorkflowModeDurableFreshSessionID)
	}
	if stagedWorkflowStampPresent(c) {
		t.Fatal("staged workflow stamp survived the successful switch")
	}
	eventually(t, "projection settles on switched pin", func() bool {
		got, err := env.runner.Get(id)
		return err == nil && got.WorkflowModeApplied == string(wsflowmode.ModeVanilla) &&
			got.WorkflowModeEffective == string(wsflowmode.ModeVanilla) && !got.WorkflowModeStale
	})
}

func TestWorkflowModeSwitchToWerkCapturesFreshMode(t *testing.T) {
	env, _, durable := newDurableSwitchFaultEnv(t, wsmeta.Options{})
	id, c, _ := workflowSwitchPinLead(t, env)

	if err := env.runner.SwitchHarness(context.Background(), id, HarnessSwitchSpec{Backend: BackendWerk}); err != nil {
		t.Fatalf("switch to werk: %v", err)
	}
	spec, _ := durable.last(t)
	rec := c.record()
	if rec.Backend != BackendWerk {
		t.Fatalf("backend after switch = %q, want %q", rec.Backend, BackendWerk)
	}
	// The preassigned durable id is a genuine first launch on the target:
	// it captures the effective mode fresh (vanilla), it is not mistaken
	// for a resume of the claude session (whose binding cannot validate
	// under the werk backend and would read the wsflow baseline).
	requireWorkflowPin(t, rec, wsflowmode.ModeVanilla, BackendWerk)
	if spec.SessionID == "" || rec.SessionID != spec.SessionID {
		t.Fatalf("durable session after switch = record %q spec %q, want the preassigned id", rec.SessionID, spec.SessionID)
	}
	if rec.WorkflowModeBinding.SessionID != spec.SessionID {
		t.Fatalf("binding session = %q, want preassigned %q", rec.WorkflowModeBinding.SessionID, spec.SessionID)
	}
	if rec.WorkflowModeDurableFreshSessionID != "" {
		t.Fatalf("durable fresh marker survived the successful first launch: %q", rec.WorkflowModeDurableFreshSessionID)
	}
	if stagedWorkflowStampPresent(c) {
		t.Fatal("staged workflow stamp survived the successful switch")
	}
	eventually(t, "projection settles on werk pin", func() bool {
		got, err := env.runner.Get(id)
		return err == nil && got.WorkflowModeApplied == string(wsflowmode.ModeVanilla) &&
			got.WorkflowModeEffective == string(wsflowmode.ModeVanilla) && !got.WorkflowModeStale
	})
}

// TestWorkflowModeFailedOrdinaryRotationRetainsPin covers the non-apply,
// non-switch external rotation: its start captures the effective mode
// fresh (the rotation record clears the session), but that stamp must
// publish only when the audit checkpoint and settlement succeed. A failed
// audit retains the previous pin and projection; a successful retry then
// stamps the fresh mode.
func TestWorkflowModeFailedOrdinaryRotationRetainsPin(t *testing.T) {
	runner, b, c, id := workflowModeAcceptanceLead(t, "wsflow", wsconfig.CompactionModeWS)
	b.latest().events <- Event{TurnEnd: true}
	waitWSCompact(t, "acceptance lead idle", func() bool {
		st, err := runner.Get(id)
		return err == nil && st.Status == StatusIdle
	})
	before := c.record()
	requireWorkflowPin(t, before, wsflowmode.ModeWSFlow, BackendClaude)

	setModeGlobal(t, runner, string(wsflowmode.ModeVanilla))
	runner.RefreshWorkflowModes()
	waitWSCompact(t, "stale projection before ordinary rotation", func() bool {
		st, err := runner.Get(id)
		return err == nil && st.WorkflowModeApplied == string(wsflowmode.ModeWSFlow) &&
			st.WorkflowModeEffective == string(wsflowmode.ModeVanilla) && st.WorkflowModeStale
	})

	b.mu.Lock()
	b.failAuditErr = errors.New("audit disk full")
	b.mu.Unlock()
	res := runner.CompactWithSummary(before.WSKey, "", nil, testLeadSummary())
	if res.Status != "error" {
		t.Fatalf("ordinary rotation with failing audit = %+v, want error", res)
	}
	c.do(func() {})
	after := c.record()
	if after.WorkflowModeApplied != before.WorkflowModeApplied ||
		!reflect.DeepEqual(after.WorkflowModeBinding, before.WorkflowModeBinding) ||
		after.WorkflowModeDurableFreshSessionID != before.WorkflowModeDurableFreshSessionID ||
		!reflect.DeepEqual(after.PendingWorkflowMode, before.PendingWorkflowMode) {
		t.Fatalf("failed ordinary rotation changed workflow authority\nbefore applied=%q binding=%+v marker=%q intent=%+v\nafter  applied=%q binding=%+v marker=%q intent=%+v",
			before.WorkflowModeApplied, before.WorkflowModeBinding, before.WorkflowModeDurableFreshSessionID, before.PendingWorkflowMode,
			after.WorkflowModeApplied, after.WorkflowModeBinding, after.WorkflowModeDurableFreshSessionID, after.PendingWorkflowMode)
	}
	requireWorkflowPin(t, after, wsflowmode.ModeWSFlow, BackendClaude)
	if stagedWorkflowStampPresent(c) {
		t.Fatal("staged workflow stamp survived the failed ordinary rotation (kick gate would stick)")
	}
	waitWSCompact(t, "projection retains source pin after failed rotation", func() bool {
		st, err := runner.Get(id)
		return err == nil && st.WorkflowModeApplied == string(wsflowmode.ModeWSFlow) &&
			st.WorkflowModeEffective == string(wsflowmode.ModeVanilla) && st.WorkflowModeStale
	})

	// Successful retry: wake the retired session back up, let it idle,
	// then rotate for real — the fresh capture (vanilla) publishes only
	// at settlement.
	b.mu.Lock()
	b.failAuditErr = nil
	b.mu.Unlock()
	if _, err := runner.Send(id, "wake after failed rotation"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "wake send on resumed session", func() bool {
		p := b.latest()
		if p == nil {
			return false
		}
		sends, _ := p.sent()
		for _, s := range sends {
			if strings.Contains(s, "wake after failed rotation") {
				return true
			}
		}
		return false
	})
	b.latest().events <- Event{TurnEnd: true}
	waitWSCompact(t, "resumed session idle", func() bool {
		st, err := runner.Get(id)
		return err == nil && st.Status == StatusIdle
	})
	_ = runner.CompactWithSummary(c.record().WSKey, "", nil, testLeadSummary())
	waitWSCompact(t, "successful ordinary rotation stamps fresh mode", func() bool {
		return appliedWorkflowMode(c.record()) == wsflowmode.ModeVanilla
	})
	c.do(func() {})
	requireWorkflowPin(t, c.record(), wsflowmode.ModeVanilla, BackendClaude)
	if stagedWorkflowStampPresent(c) {
		t.Fatal("staged workflow stamp survived the successful ordinary rotation")
	}
}
