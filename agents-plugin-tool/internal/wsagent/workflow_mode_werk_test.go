package wsagent

import (
	"io"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wslive"
)

// workflowModeAcceptanceWerkLead starts a durable (Werk) fake lead with a
// mode-marker manual renderer and a fresh-catalog restore bundle, idle on
// its minted session after one turn.
func workflowModeAcceptanceWerkLead(t *testing.T) (*Runner, *fakeDurableBrainBackend, *conv, string, string, wsconfig.Options) {
	t.Helper()
	root := t.TempDir()
	initGitRepo(t, root)
	fb := &fakeDurableBrainBackend{}
	builtin := BuiltinBackendRegistrations()[BackendWerk]
	reg := BackendRegistration{
		Backend:          fb,
		ProcessKind:      ProcessDurable,
		Permission:       builtin.Permission,
		Lifecycle:        builtin.Lifecycle,
		Catalog:          builtin.Catalog,
		LeadProfile:      builtin.LeadProfile,
		PermissionModes:  builtin.PermissionModes,
		Profiles:         builtin.Profiles,
		PlaybookCommands: true,
	}
	cfgOpts := wsconfig.Options{RepoRoot: root, CacheHome: t.TempDir(), ConfigHome: t.TempDir()}
	runner := NewRunner(Options{
		Dir:      t.TempDir(),
		Config:   cfgOpts,
		Keys:     &fakeKeys{},
		LeadKeys: &fakeLeadKeys{},
		DaemonMCP: func(string) (MCPCommand, error) {
			return MCPCommand{Env: map[string]string{}}, nil
		},
		LeadManualWithMode: func(_, _, _ string, mode wsflowmode.ModeID) (string, error) {
			return "MANUAL-MODE-" + string(mode) + "-MARKER", nil
		},
		RestoreBundle: func(_, _, _ string, _ RestoreCause, _ []AgentChild) (string, error) {
			return "<ws-restore cause=\"compaction\">\nFRESH-WERK-CATALOG-SENTINEL\n</ws-restore>\n", nil
		},
		Log:      io.Discard,
		Backends: map[string]BackendRegistration{BackendWerk: reg},
	})
	runner.SetEndpoint("http://127.0.0.1:1")
	runner.Start(nil)
	t.Cleanup(runner.Close)

	st, err := runner.CreateLead(BackendWerk, root, LeadOptions{Model: "test-model"})
	if err != nil {
		t.Fatal(err)
	}
	id := st.ID
	if _, err := runner.Send(id, "hello werk acceptance"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "werk acceptance initial turn", func() bool {
		fb.mu.Lock()
		var p *fakeDurableBrainProc
		if len(fb.procs) == 1 {
			p = fb.procs[0]
		}
		fb.mu.Unlock()
		return p != nil && durableSendCount(p) == 1
	})
	fb.mu.Lock()
	p1 := fb.procs[0]
	wantSID := fb.starts[0].SessionID
	fb.mu.Unlock()
	if wantSID == "" {
		wantSID = "werk-sess-1"
	}
	p1.events <- Event{SessionID: wantSID, TurnID: p1.turnID()}
	p1.events <- Event{TurnID: p1.turnID(), TurnEnd: true}
	waitWSCompact(t, "werk acceptance idle", func() bool {
		s, err := runner.Get(id)
		return err == nil && s.Status == StatusIdle
	})
	return runner, fb, runner.conv(id), id, wantSID, cfgOpts
}

// TestWorkflowModeAcceptanceWerkDurableSameSessionRestart drives a forced
// apply on a durable Werk lead through the real checkpoint + restartProcess
// path: the restart reuses the same backend session, the instructions the
// replacement process starts with carry the new mode's manual only, the
// first send after the restart resolves the fresh restore catalog, and a
// later config revert is a fresh mismatch with no extra restart.
func TestWorkflowModeAcceptanceWerkDurableSameSessionRestart(t *testing.T) {
	runner, fb, c, id, wantSID, cfgOpts := workflowModeAcceptanceWerkLead(t)
	fb.mu.Lock()
	p1 := fb.procs[0]
	firstInstructions := fb.instructions[0]
	fb.mu.Unlock()
	if !strings.Contains(firstInstructions, "MANUAL-MODE-wsflow-MARKER") {
		t.Fatalf("werk launch instructions = %q, want wsflow manual", firstInstructions)
	}
	if got := appliedWorkflowMode(c.record()); got != wsflowmode.ModeWSFlow {
		t.Fatalf("werk launch stamp = %q, want wsflow", got)
	}

	setWorkflowMode(t, cfgOpts, wsconfig.ScopeGlobal, "vanilla")
	got, err := runner.ApplyWorkflowMode(id, "", false)
	if err != nil || got.Status != "queued" {
		t.Fatalf("werk admission = %+v err=%v", got, err)
	}
	waitWSCompact(t, "werk checkpoint dispatched", func() bool {
		return durableCompactCalls(p1) == 1
	})
	if got := appliedWorkflowMode(c.record()); got != wsflowmode.ModeWSFlow {
		t.Fatalf("werk stamp moved during checkpoint: %q", got)
	}
	p1.events <- Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd, Trigger: wslive.TriggerManual}, compactCommandDone: true}
	waitWSCompact(t, "werk same-session restart landed", func() bool {
		fb.mu.Lock()
		defer fb.mu.Unlock()
		if len(fb.starts) != 2 {
			return false
		}
		return appliedWorkflowMode(c.record()) == wsflowmode.ModeVanilla
	})
	c.do(func() {})
	fb.mu.Lock()
	starts := append([]StartSpec(nil), fb.starts...)
	restartedInstructions := fb.instructions[1]
	p2 := fb.procs[1]
	fb.mu.Unlock()
	if starts[1].SessionID != wantSID {
		t.Fatalf("werk restart session = %q, want same session %q", starts[1].SessionID, wantSID)
	}
	if !strings.Contains(restartedInstructions, "MANUAL-MODE-vanilla-MARKER") || strings.Contains(restartedInstructions, "MANUAL-MODE-wsflow-MARKER") {
		t.Fatalf("werk restarted instructions incoherent:\n%s", restartedInstructions)
	}
	if rec := c.record(); rec.PendingWorkflowMode != nil {
		t.Fatalf("werk intent survived restart: %+v", rec.PendingWorkflowMode)
	}

	// First genuine send on the restarted process resolves the fresh
	// restore bundle exactly once.
	if _, err := runner.Send(id, "werk after restart input"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "werk first send after restart", func() bool {
		p2.mu.Lock()
		defer p2.mu.Unlock()
		for _, s := range p2.sends {
			if strings.Contains(s, "werk after restart input") {
				return true
			}
		}
		return false
	})
	p2.mu.Lock()
	var delivered string
	for _, s := range p2.sends {
		if strings.Contains(s, "werk after restart input") {
			delivered = s
		}
	}
	p2.mu.Unlock()
	if strings.Count(delivered, "FRESH-WERK-CATALOG-SENTINEL") != 1 {
		t.Fatalf("werk first send = %q, want fresh restore catalog exactly once", delivered)
	}

	// Restore-after-config-change: reverting config is a fresh mismatch
	// on the retained vanilla stamp; no third start.
	p2.events <- Event{TurnID: p2.turnID(), TurnEnd: true}
	waitWSCompact(t, "werk post-restart turn settled", func() bool {
		s, err := runner.Get(id)
		return err == nil && s.Status == StatusIdle
	})
	setWorkflowMode(t, cfgOpts, wsconfig.ScopeGlobal, "wsflow")
	runner.RefreshWorkflowModes()
	waitWSCompact(t, "werk state projects revert mismatch", func() bool {
		st, err := runner.Get(id)
		return err == nil && st.WorkflowModeApplied == "vanilla" &&
			st.WorkflowModeEffective == "wsflow" && st.WorkflowModeStale
	})
	c.do(func() {})
	fb.mu.Lock()
	n := len(fb.starts)
	fb.mu.Unlock()
	if n != 2 {
		t.Fatalf("werk config revert produced %d starts, want 2", n)
	}
}
