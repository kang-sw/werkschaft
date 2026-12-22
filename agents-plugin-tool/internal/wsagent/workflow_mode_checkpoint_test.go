package wsagent

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wslive"
)

// durableWorkflowLead starts a durable (Werk) fake lead, runs one turn to
// idle on wantSID, and returns the runner pieces. The caller flips the
// configured mode when ready.
func durableWorkflowLead(t *testing.T) (*Runner, *fakeDurableBrainBackend, *conv, string, string, wsconfig.Options) {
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
	if _, err := runner.Send(id, "hello werk"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "werk initial turn", func() bool {
		fb.mu.Lock()
		defer fb.mu.Unlock()
		return len(fb.procs) == 1 && len(fb.procs[0].sends) == 1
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
	waitWSCompact(t, "werk idle", func() bool {
		s, err := runner.Get(id)
		return err == nil && s.Status == StatusIdle
	})
	return runner, fb, runner.conv(id), id, wantSID, cfgOpts
}

// durableCompactCalls counts the /compact lines the dispatch fallthrough
// sends to a fake durable proc (the fake has no command runner, so the
// checkpoint command arrives as a Send, exactly as a native command would).
func durableCompactCalls(p *fakeDurableBrainProc) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, s := range p.sends {
		if s == "/compact" {
			n++
		}
	}
	return n
}

// A durable apply dispatched onto a live process clears c.compactPending and
// runs its checkpoint asynchronously. A duplicate apply during that window
// must coalesce and a config revert must be busy — never clear the accepted
// intent as already applied. The fresh CompactEnd then queues the restart
// and persists the completed mirror.
func TestWorkflowModeDurableFreshCompactEndQueuesRestart(t *testing.T) {
	runner, fb, c, id, wantSID, cfgOpts := durableWorkflowLead(t)
	fb.mu.Lock()
	p1 := fb.procs[0]
	fb.mu.Unlock()

	setWorkflowMode(t, cfgOpts, wsconfig.ScopeGlobal, "vanilla")
	got, err := runner.ApplyWorkflowMode(id, "", false)
	if err != nil || got.Status != "queued" {
		t.Fatalf("admission = %+v err=%v", got, err)
	}
	// Dispatch ran the checkpoint command async on the live process.
	waitWSCompact(t, "fresh durable checkpoint dispatched", func() bool {
		return durableCompactCalls(p1) == 1
	})
	if rec := c.record(); appliedWorkflowMode(rec) != wsflowmode.ModeWSFlow {
		t.Fatalf("stamp moved during checkpoint: %q", rec.WorkflowModeApplied)
	}

	// Duplicate same-target apply coalesces onto the in-flight checkpoint.
	got, err = runner.ApplyWorkflowMode(id, "", false)
	if err != nil || got.Status != "queued" || got.ToMode != "vanilla" {
		t.Fatalf("duplicate during async checkpoint = %+v err=%v", got, err)
	}
	// A config revert to the applied mode is busy, never an intent clear.
	setWorkflowMode(t, cfgOpts, wsconfig.ScopeGlobal, "wsflow")
	_, err = runner.ApplyWorkflowMode(id, "wsflow", true)
	requestErr(t, err, http.StatusConflict, "conversation_busy")
	if rec := c.record(); rec.PendingWorkflowMode == nil || rec.PendingWorkflowMode.Target != wsflowmode.ModeVanilla {
		t.Fatalf("accepted intent lost on revert: %+v", rec.PendingWorkflowMode)
	}
	setWorkflowMode(t, cfgOpts, wsconfig.ScopeGlobal, "vanilla")

	// The real CompactEnd lands the checkpoint, queues the restart, and
	// persists the completed mirror (clearing the queued stage).
	// The real Werk mapper delivers the checkpoint as a CompactEnd carrying
	// compactCommandDone, which clears compactCommand and kicks dispatch.
	p1.events <- Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd, Trigger: wslive.TriggerManual}, compactCommandDone: true}
	waitWSCompact(t, "durable restart after fresh checkpoint", func() bool {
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
	fb.mu.Unlock()
	if starts[1].SessionID != wantSID {
		t.Fatalf("restart session = %q, want %q", starts[1].SessionID, wantSID)
	}
	if calls := durableCompactCalls(p1); calls != 1 {
		t.Fatalf("fresh checkpoint compact calls = %d, want exactly 1", calls)
	}
	rec := c.record()
	if rec.PendingWorkflowMode != nil {
		t.Fatalf("intent survived restart: %+v", rec.PendingWorkflowMode)
	}
	if rec.PendingCompaction == nil || rec.PendingCompaction.Stage != compactStageCompleted {
		t.Fatalf("mirror after fresh checkpoint = %+v, want completed", rec.PendingCompaction)
	}
}

// A recovered queued durable apply has no process: dispatch must start one
// on the recorded session and checkpoint there before restarting onto the
// accepted mode — restarting straight away would skip the checkpoint.
func TestWorkflowModeDurableRecoveredQueuedCheckpointsBeforeRestart(t *testing.T) {
	runner, fb, c, id, wantSID, cfgOpts := durableWorkflowLead(t)
	_ = runner
	_ = id
	setWorkflowMode(t, cfgOpts, wsconfig.ScopeGlobal, "vanilla")

	var recoveredStarts, recoveredCalls int
	var recoveredSession string
	var recoveredApplied string
	c.doT(t, func(failf func(string, ...any)) {
		_ = c.update(func(rec *Record) {
			rec.PendingWorkflowMode = &workflowModeIntent{Target: wsflowmode.ModeVanilla, ForceRotate: true, TriggerPath: workflowModeApplyTriggerPath}
			rec.PendingCompaction = &PendingCompaction{Resume: false, Origin: "manual", Stage: compactStageQueued, AfterSeq: c.seq}
		})
		c.compactPending = newWorkflowModeApplyRequest(wsflowmode.ModeVanilla, workflowModeApplyTriggerPath)
		c.proc = nil
		c.events = nil
		if !c.compactIdle() {
			// compactIdle reports handled work by returning before postCompact
			// only when a dispatch stays in flight; a completed fresh
			// dispatch returns true here (checkpoint running async).
			failf("recovered dispatch was not handled in flight")
		}
		fb.mu.Lock()
		recoveredStarts = len(fb.starts)
		if len(fb.starts) > 1 {
			recoveredSession = fb.starts[1].SessionID
		}
		var p2 *fakeDurableBrainProc
		if len(fb.procs) > 1 {
			p2 = fb.procs[1]
		}
		fb.mu.Unlock()
		if p2 != nil {
			recoveredCalls = durableCompactCalls(p2)
		}
		recoveredApplied = string(appliedWorkflowMode(c.record()))
	})
	if recoveredStarts != 2 {
		t.Fatalf("recovered checkpoint starts = %d, want start on the recorded session", recoveredStarts)
	}
	if recoveredSession != wantSID {
		t.Fatalf("recovered checkpoint session = %q, want %q", recoveredSession, wantSID)
	}
	if recoveredCalls != 1 {
		t.Fatalf("recovered checkpoint compact calls = %d, want 1 before restart", recoveredCalls)
	}
	if recoveredApplied != string(wsflowmode.ModeWSFlow) {
		t.Fatalf("stamp moved before checkpoint+restart: %q", recoveredApplied)
	}

	// The checkpoint's CompactEnd queues the restart onto the accepted mode.
	fb.mu.Lock()
	p2 := fb.procs[1]
	fb.mu.Unlock()
	p2.events <- Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd, Trigger: wslive.TriggerManual}, compactCommandDone: true}
	waitWSCompact(t, "recovered restart after checkpoint", func() bool {
		fb.mu.Lock()
		defer fb.mu.Unlock()
		return len(fb.starts) == 3 && appliedWorkflowMode(c.record()) == wsflowmode.ModeVanilla
	})
	c.do(func() {})
	rec := c.record()
	if rec.PendingWorkflowMode != nil {
		t.Fatalf("intent survived recovered restart: %+v", rec.PendingWorkflowMode)
	}
	if rec.PendingCompaction == nil || rec.PendingCompaction.Stage != compactStageCompleted {
		t.Fatalf("mirror after recovered rotation = %+v, want completed", rec.PendingCompaction)
	}
}

// An external rotation that reuses a completed checkpoint note must deliver
// the note's actual body (stale instructions stripped) instead of replacing
// it with queueRestore's marker plus a checkpoint rebuilt from the prior
// summary. The audit cut still records the rebuilt checkpoint.
func TestWorkflowModeExternalReusesCompletedNoteBody(t *testing.T) {
	runner, b, c, id := workflowModeLead(t)
	const bodySentinel = "WORKFLOW-REUSED-NOTE-SENTINEL-7f3a"
	const staleSentinel = "STALE-MANUAL-SENTINEL-9b1c"
	c.do(func() {
		_ = c.update(func(rec *Record) {
			rec.PendingCompaction = &PendingCompaction{
				Note:   compactionRestoreMarker + "checkpoint " + bodySentinel + "\n" + staleSentinel,
				Stage:  compactStageCompleted,
				Resume: true,
				Origin: "manual",
			}
		})
		c.compactNoteStatic = staleSentinel
	})
	setModeGlobal(t, runner, "vanilla")
	got, err := runner.ApplyWorkflowMode(id, "", false)
	if err != nil || got.Status != "queued" {
		t.Fatalf("admission = %+v err=%v", got, err)
	}
	p1 := b.latest()
	p1.events <- Event{TurnEnd: true}
	waitWSCompact(t, "external rotation on reused note", func() bool {
		starts, _, _ := b.snapshot()
		return len(starts) == 2 && appliedWorkflowMode(c.record()) == wsflowmode.ModeVanilla
	})
	c.do(func() {})
	rec := c.record()
	if rec.PendingCompaction == nil || !strings.Contains(rec.PendingCompaction.Note, bodySentinel) {
		t.Fatalf("delivered mirror lost the actual note body: %+v", rec.PendingCompaction)
	}
	if strings.Contains(rec.PendingCompaction.Note, staleSentinel) {
		t.Fatalf("delivered mirror kept stale instructions: %q", rec.PendingCompaction.Note)
	}
	var note string
	c.do(func() { note = c.compactNote })
	if !strings.Contains(note, bodySentinel) || strings.Contains(note, staleSentinel) {
		t.Fatalf("compactNote = %q, want body sentinel present and stale span absent", note)
	}
	// The audit checkpoint comes from the rebuilt summary, not the note body.
	p2 := b.latest()
	_, envs := p2.audits()
	found := false
	for _, env := range envs {
		text := env.Out
		if strings.Contains(text, bodySentinel) || strings.Contains(text, staleSentinel) {
			t.Fatalf("audit checkpoint embeds the reused note/stale span: %q", text)
		}
		if env.Out != "" {
			found = true
		}
	}
	if !found {
		t.Fatal("no audit checkpoint recorded for the rotation")
	}
	// Zero-delta reuse never starts a pooled summary.
	var summaryPending bool
	c.do(func() { summaryPending = c.summaryPending != nil })
	if summaryPending {
		t.Fatal("reused-note rotation left a pooled summary pending")
	}
}

// The external settlement publish must never expose the staged stamp in
// c.rec before its write lands: on an injected write failure the previous
// applied stamp — raw and logical — survives, the replacement is retired,
// and the intent clears.
func TestWorkflowModeExternalStampFailureRollsBackLogicalMode(t *testing.T) {
	runner, b, c, id := workflowModeLead(t)
	setModeGlobal(t, runner, "vanilla")
	if got, err := runner.ApplyWorkflowMode(id, "", false); err != nil || got.Status != "queued" {
		t.Fatalf("admission = %+v err=%v", got, err)
	}
	var mu sync.Mutex
	var transient string
	c.do(func() {
		c.onPersistRecord = func(rec Record) error {
			if rec.WorkflowModeApplied == string(wsflowmode.ModeVanilla) {
				mu.Lock()
				transient = c.record().WorkflowModeApplied
				mu.Unlock()
				return errors.New("injected stamp publish failure")
			}
			return nil
		}
	})
	p1 := b.latest()
	p1.events <- Event{TurnEnd: true}
	waitWSCompact(t, "stamp publish failure rolled back", func() bool {
		starts, _, _ := b.snapshot()
		if len(starts) != 2 {
			return false
		}
		rec := c.record()
		return rec.PendingWorkflowMode == nil && rec.WorkflowModeApplied == string(wsflowmode.ModeWSFlow)
	})
	c.do(func() { c.onPersistRecord = nil })
	mu.Lock()
	seen := transient
	mu.Unlock()
	if seen != string(wsflowmode.ModeWSFlow) {
		t.Fatalf("transient applied stamp during failed publish = %q, want wsflow", seen)
	}
	rec := c.record()
	if appliedWorkflowMode(rec) != wsflowmode.ModeWSFlow {
		t.Fatalf("logical applied after rollback = %q (binding %+v)", rec.WorkflowModeApplied, rec.WorkflowModeBinding)
	}
	var procNil bool
	c.do(func() { procNil = c.proc == nil })
	if !procNil {
		t.Fatal("replacement process survived a failed stamp publish")
	}
}

// A durable stamp publish failure retires the replacement process (which
// already runs the new mode's instructions) and restores the logical old
// mode whole.
func TestWorkflowModeDurableStampFailureRetiresReplacement(t *testing.T) {
	runner, fb, c, id, _, cfgOpts := durableWorkflowLead(t)
	c.do(func() {
		_ = c.update(func(rec *Record) {
			rec.PendingCompaction = &PendingCompaction{
				Note: "completed checkpoint prose", Stage: compactStageCompleted, Resume: true, Origin: "manual",
			}
		})
		c.r.opts.beforeDurableWrite = func(rec Record) error {
			if rec.WorkflowModeApplied == string(wsflowmode.ModeVanilla) {
				return errors.New("injected durable stamp publish failure")
			}
			return nil
		}
	})
	defer c.do(func() { c.r.opts.beforeDurableWrite = nil })
	setWorkflowMode(t, cfgOpts, wsconfig.ScopeGlobal, "vanilla")
	got, err := runner.ApplyWorkflowMode(id, "", false)
	// Admission kicks dispatch synchronously on the loop, so the injected
	// stamp failure surfaces as the admission error (req.err) even though
	// the intent persist itself succeeded; the rollback assertions below
	// are what prove the settlement stayed atomic.
	if err != nil && err.Error() != "injected durable stamp publish failure" {
		t.Fatalf("admission = %+v err=%v", got, err)
	}
	waitWSCompact(t, "durable stamp failure settled", func() bool {
		fb.mu.Lock()
		starts := len(fb.starts)
		fb.mu.Unlock()
		return starts == 2 && c.record().PendingWorkflowMode == nil
	})
	c.do(func() {})
	fb.mu.Lock()
	p2 := fb.procs[1]
	fb.mu.Unlock()
	p2.mu.Lock()
	closed := p2.closed
	p2.mu.Unlock()
	if !closed {
		t.Fatal("durable replacement was not retired after stamp publish failure")
	}
	rec := c.record()
	if rec.WorkflowModeApplied != string(wsflowmode.ModeWSFlow) || appliedWorkflowMode(rec) != wsflowmode.ModeWSFlow {
		t.Fatalf("logical old mode lost: raw=%q binding=%+v", rec.WorkflowModeApplied, rec.WorkflowModeBinding)
	}
	var procNil bool
	c.do(func() { procNil = c.proc == nil })
	if !procNil {
		t.Fatal("durable replacement process still live after stamp failure")
	}
}

// A retired handoff restored under a live workflow intent keeps the
// workflow_mode_apply trigger, with the retired-summary routes preserved
// through the retiredSummary flag.
func TestWorkflowModeRetiredRestoreRetainsTrigger(t *testing.T) {
	reg := BuiltinBackendRegistrations()[BackendClaude]
	r := &Runner{opts: Options{Log: io.Discard, Backends: map[string]BackendRegistration{BackendClaude: reg}}}
	c := &conv{r: r, rec: Record{
		ReplyID: "reply-1", Backend: BackendClaude, Lead: true,
		PendingWorkflowMode: &workflowModeIntent{Target: wsflowmode.ModeVanilla, ForceRotate: true, TriggerPath: workflowModeApplyTriggerPath},
		PendingCompaction:   &PendingCompaction{Stage: compactStageRetired, Origin: "manual"},
	}}
	c.restorePendingCompaction(c.rec.PendingCompaction)
	req := c.compactPending
	if req == nil {
		t.Fatal("no request reconstructed from retired handoff")
	}
	if req.triggerPath != workflowModeApplyTriggerPath {
		t.Fatalf("triggerPath = %q, want %q", req.triggerPath, workflowModeApplyTriggerPath)
	}
	if !req.retiredSummary {
		t.Fatal("retiredSummary route flag lost across restore")
	}
	if req.workflowModeTarget != wsflowmode.ModeVanilla || !req.forceRotate || !req.rotate || req.resume {
		t.Fatalf("reconstructed request mangled: %+v", req)
	}
}
