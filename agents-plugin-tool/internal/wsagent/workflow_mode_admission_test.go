package wsagent

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// workflowModeLead starts a ws-managed fake lead in a Git root (so the
// builtin wsflow mode is effective, never the plain-folder fallback),
// leaves one turn running, and returns its pieces. The caller flips the
// configured mode and ends the turn when ready.
func workflowModeLead(t *testing.T) (*Runner, *wsCompactBackend, *conv, string) {
	t.Helper()
	root := t.TempDir()
	initGitRepo(t, root)
	runner, b, id := newWSCompactTestRunner(t, root, BackendClaude, wsconfig.CompactionModeWS, nil)
	if _, err := runner.Send(id, "hello mode"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "initial send", func() bool {
		p := b.latest()
		if p == nil {
			return false
		}
		sends, _ := p.sent()
		return len(sends) == 1
	})
	c := runner.conv(id)
	if c == nil {
		t.Fatal("no conv for lead")
	}
	p1 := b.latest()
	p1.events <- Event{SessionID: "sess-mode-1"}
	waitWSCompact(t, "turn running", func() bool {
		var turn bool
		c.do(func() { turn = c.turn })
		return turn
	})
	return runner, b, c, id
}

func setModeGlobal(t *testing.T, r *Runner, value string) {
	t.Helper()
	setWorkflowMode(t, r.opts.Config, wsconfig.ScopeGlobal, value)
}

func requestErr(t *testing.T, err error, status int, msg string) {
	t.Helper()
	var re *requestError
	if !errors.As(err, &re) {
		t.Fatalf("err = %v, want requestError %d %q", err, status, msg)
	}
	if re.status != status || re.msg != msg {
		t.Fatalf("err = %d %q, want %d %q", re.status, re.msg, status, msg)
	}
}

func TestWorkflowModeApplyAdmissionCoalesceAndRotation(t *testing.T) {
	runner, b, c, id := workflowModeLead(t)
	rec := c.record()
	if appliedWorkflowMode(rec) != wsflowmode.ModeWSFlow {
		t.Fatalf("launch stamp = %q, want wsflow", rec.WorkflowModeApplied)
	}
	setModeGlobal(t, runner, "vanilla")

	// A stale expected mode is a literal 409 mismatch.
	_, err := runner.ApplyWorkflowMode(id, "wsflow", true)
	requestErr(t, err, http.StatusConflict, "expected_mode_mismatch")

	// Admission captures the effective target and persists intent +
	// queued mirror before acknowledging; the applied stamp is untouched.
	got, err := runner.ApplyWorkflowMode(id, "vanilla", true)
	if err != nil {
		t.Fatal(err)
	}
	if !got.OK || got.Status != "queued" || got.FromMode != "wsflow" || got.ToMode != "vanilla" {
		t.Fatalf("admission = %+v", got)
	}
	rec = c.record()
	if rec.PendingWorkflowMode == nil || rec.PendingWorkflowMode.Target != wsflowmode.ModeVanilla ||
		!rec.PendingWorkflowMode.ForceRotate || rec.PendingWorkflowMode.TriggerPath != workflowModeApplyTriggerPath {
		t.Fatalf("persisted intent = %+v", rec.PendingWorkflowMode)
	}
	if rec.PendingCompaction == nil || rec.PendingCompaction.Stage != compactStageQueued {
		t.Fatalf("queued mirror = %+v", rec.PendingCompaction)
	}
	if appliedWorkflowMode(rec) != wsflowmode.ModeWSFlow {
		t.Fatalf("stamp moved at admission: %q", rec.WorkflowModeApplied)
	}

	// A duplicate same-target apply coalesces onto the one request.
	got, err = runner.ApplyWorkflowMode(id, "", false)
	if err != nil || got.Status != "queued" || got.ToMode != "vanilla" {
		t.Fatalf("coalesced admission = %+v err=%v", got, err)
	}

	// A newer config edit while the accepted rotation is pending is
	// busy, never an overwrite of the accepted target.
	setModeGlobal(t, runner, "wsflow")
	_, err = runner.ApplyWorkflowMode(id, "wsflow", true)
	requestErr(t, err, http.StatusConflict, "conversation_busy")
	if rec := c.record(); rec.PendingWorkflowMode == nil || rec.PendingWorkflowMode.Target != wsflowmode.ModeVanilla {
		t.Fatalf("accepted intent overwritten: %+v", rec.PendingWorkflowMode)
	}
	setModeGlobal(t, runner, "vanilla")

	// Ending the turn dispatches the rotation onto the accepted target,
	// even though the live config was edited and restored meanwhile.
	p1 := b.latest()
	p1.events <- Event{TurnEnd: true}
	waitWSCompact(t, "rotated process", func() bool {
		starts, _, _ := b.snapshot()
		return len(starts) == 2
	})
	c.do(func() {})
	rec = c.record()
	if appliedWorkflowMode(rec) != wsflowmode.ModeVanilla {
		t.Fatalf("applied after rotation = %q (%+v)", rec.WorkflowModeApplied, rec.WorkflowModeBinding)
	}
	if rec.PendingWorkflowMode != nil {
		t.Fatalf("intent survived rotation: %+v", rec.PendingWorkflowMode)
	}
	if rec.PendingCompaction == nil || rec.PendingCompaction.Stage != compactStageCompleted {
		t.Fatalf("pending after rotation = %+v", rec.PendingCompaction)
	}
	if rec.WorkflowModeBinding == nil || rec.WorkflowModeBinding.HolderID != rec.HolderID {
		t.Fatalf("stamp binding = %+v holder %q", rec.WorkflowModeBinding, rec.HolderID)
	}

	// Now applied: a fresh admission is already_applied.
	got, err = runner.ApplyWorkflowMode(id, "", false)
	if err != nil || got.Status != "already_applied" || got.Mode != "vanilla" {
		t.Fatalf("post-rotation admission = %+v err=%v", got, err)
	}
}

func TestWorkflowModeApplyPersistFailureRollsBack(t *testing.T) {
	runner, _, c, id := workflowModeLead(t)
	setModeGlobal(t, runner, "vanilla")
	c.do(func() {
		c.onPersistRecord = func(rec Record) error {
			if rec.PendingWorkflowMode != nil {
				return errors.New("injected record write failure")
			}
			return nil
		}
	})
	_, err := runner.ApplyWorkflowMode(id, "", false)
	if err == nil {
		t.Fatal("admission acknowledged despite persist failure")
	}
	rec := c.record()
	if rec.PendingWorkflowMode != nil || rec.PendingCompaction != nil {
		t.Fatalf("failed admission left state: intent=%+v pending=%+v", rec.PendingWorkflowMode, rec.PendingCompaction)
	}
	var pending bool
	c.do(func() {
		c.onPersistRecord = nil
		pending = c.compactPending != nil
	})
	if pending {
		t.Fatal("failed admission queued a request")
	}

	// An ordinary queued compaction is incompatible: busy, not queued over.
	key := c.record().WSKey
	if res := runner.Compact(key, "", nil); res.Status != "queued" {
		t.Fatalf("ordinary compact = %+v", res)
	}
	_, err = runner.ApplyWorkflowMode(id, "", false)
	requestErr(t, err, http.StatusConflict, "conversation_busy")
}

func TestWorkflowModeApplyAuditFailureRetainsStamp(t *testing.T) {
	runner, b, c, id := workflowModeLead(t)
	setModeGlobal(t, runner, "vanilla")
	got, err := runner.ApplyWorkflowMode(id, "", false)
	if err != nil || got.Status != "queued" {
		t.Fatalf("admission = %+v err=%v", got, err)
	}
	b.mu.Lock()
	b.failAuditErr = errors.New("injected audit failure")
	b.mu.Unlock()
	p1 := b.latest()
	p1.events <- Event{TurnEnd: true}
	// The replacement starts (stamp staged) but the checkpoint commit
	// fails, so the rotation rolls back: previous stamp intact, intent
	// cleared, no completed handoff.
	waitWSCompact(t, "rotation attempted and rolled back", func() bool {
		starts, _, _ := b.snapshot()
		if len(starts) != 2 {
			return false
		}
		rec := c.record()
		return rec.PendingWorkflowMode == nil && appliedWorkflowMode(rec) == wsflowmode.ModeWSFlow
	})
	c.do(func() {})
	rec := c.record()
	if rec.WorkflowModeApplied != "wsflow" {
		t.Fatalf("stamp after failed checkpoint = %q", rec.WorkflowModeApplied)
	}
	if rec.PendingCompaction != nil && rec.PendingCompaction.Stage == compactStageCompleted {
		t.Fatalf("failed rotation left completed handoff: %+v", rec.PendingCompaction)
	}
}

func TestWorkflowModeApplyHTTPGateAndStrictBody(t *testing.T) {
	if !leadControl("apply-workflow-mode") {
		t.Fatal("apply-workflow-mode missing from leadControl")
	}
	root := t.TempDir()
	initGitRepo(t, root)
	runner, _, id := newWSCompactTestRunnerWith(t, root, BackendClaude, wsconfig.CompactionModeWS, nil, func(opts *Options) {
		opts.Trusted = func(*http.Request) (bool, bool) { return true, true }
	}, nil)
	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/agents/"+id+"/apply-workflow-mode", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		runner.Handler().ServeHTTP(rec, req)
		return rec
	}
	if rec := post(`{"bogus":1}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field = %d %s", rec.Code, rec.Body.String())
	}
	if rec := post(`{"expected_mode":null}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("null field = %d %s", rec.Code, rec.Body.String())
	}
	rec := post(`{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("empty body = %d %s", rec.Code, rec.Body.String())
	}
	var out workflowModeApplyResult
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.OK || out.Status != "already_applied" || out.Mode != "wsflow" {
		t.Fatalf("empty body result = %+v", out)
	}
}

func TestWorkflowModeRestoreReconstructsIntent(t *testing.T) {
	for _, backend := range []string{BackendClaude, BackendWerk} {
		t.Run(backend, func(t *testing.T) {
			reg := BuiltinBackendRegistrations()[backend]
			r := &Runner{opts: Options{Log: io.Discard, Backends: map[string]BackendRegistration{backend: reg}}}
			c := &conv{r: r, rec: Record{
				ReplyID: "reply-1", Backend: backend, Lead: true,
				PendingWorkflowMode: &workflowModeIntent{Target: wsflowmode.ModeVanilla, ForceRotate: true, TriggerPath: workflowModeApplyTriggerPath},
				PendingCompaction:   &PendingCompaction{Stage: compactStageQueued, Origin: "manual"},
			}}
			c.restorePendingCompaction(c.rec.PendingCompaction)
			req := c.compactPending
			if req == nil {
				t.Fatal("no request reconstructed")
			}
			if req.workflowModeTarget != wsflowmode.ModeVanilla || !req.forceRotate || !req.rotate || req.resume ||
				req.triggerPath != workflowModeApplyTriggerPath {
				t.Fatalf("reconstructed request = %+v", req)
			}
		})
	}
}

func TestWorkflowModeApplyDurableReusesCompletedNote(t *testing.T) {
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
	defer runner.Close()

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
	waitWSCompact(t, "werk idle", func() bool {
		s, err := runner.Get(id)
		return err == nil && s.Status == StatusIdle
	})

	c := runner.conv(id)
	// Seed a completed, unconsumed checkpoint note.
	c.do(func() {
		_ = c.update(func(rec *Record) {
			rec.PendingCompaction = &PendingCompaction{
				Note: "reused checkpoint prose", Stage: compactStageCompleted, Resume: true, Origin: "manual",
			}
		})
	})
	setWorkflowMode(t, cfgOpts, wsconfig.ScopeGlobal, "vanilla")
	got, err := runner.ApplyWorkflowMode(id, "", false)
	if err != nil || got.Status != "queued" {
		t.Fatalf("durable admission = %+v err=%v", got, err)
	}
	waitWSCompact(t, "durable restart on same session", func() bool {
		fb.mu.Lock()
		defer fb.mu.Unlock()
		return len(fb.starts) == 2
	})
	fb.mu.Lock()
	starts := append([]StartSpec(nil), fb.starts...)
	fb.mu.Unlock()
	if starts[1].SessionID != wantSID {
		t.Fatalf("durable restart session = %q, want %q", starts[1].SessionID, wantSID)
	}
	p1.mu.Lock()
	calls := p1.compactCalls
	p1.mu.Unlock()
	if calls != 0 {
		t.Fatalf("completed-note reuse invoked summarizer %d times", calls)
	}
	rec := c.record()
	if rec.PendingWorkflowMode != nil {
		t.Fatalf("intent survived durable restart: %+v", rec.PendingWorkflowMode)
	}
	if appliedWorkflowMode(rec) != wsflowmode.ModeVanilla {
		t.Fatalf("durable applied = %q binding=%+v", rec.WorkflowModeApplied, rec.WorkflowModeBinding)
	}
}
