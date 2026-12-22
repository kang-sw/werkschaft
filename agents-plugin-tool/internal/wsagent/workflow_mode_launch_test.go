package wsagent

import (
	"io"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// TestWorkflowModeAppliedValidation pins the provenance rules: a stamp
// reads back only with its matching launch identity; every mismatch,
// absence, or unknown mode falls back to the logical wsflow baseline
// without synthesizing a stamp.
func TestWorkflowModeAppliedValidation(t *testing.T) {
	t.Parallel()
	base := Record{ReplyID: "reply-1", Backend: BackendClaude, HolderID: "holder-1", SessionID: "sess-1"}
	stampWorkflowMode(&base, wsflowmode.ModeVanilla, "holder-1", "sess-1", "")

	cases := []struct {
		name   string
		mutate func(*Record)
		want   wsflowmode.ModeID
	}{
		{"valid", func(*Record) {}, wsflowmode.ModeVanilla},
		{"empty stamp", func(r *Record) { r.WorkflowModeApplied = "" }, wsflowmode.ModeWSFlow},
		{"unknown mode", func(r *Record) { r.WorkflowModeApplied = "bogus" }, wsflowmode.ModeWSFlow},
		{"no binding", func(r *Record) { r.WorkflowModeBinding = nil }, wsflowmode.ModeWSFlow},
		{"reply mismatch", func(r *Record) { r.ReplyID = "other" }, wsflowmode.ModeWSFlow},
		{"backend mismatch", func(r *Record) { r.Backend = BackendCodex }, wsflowmode.ModeWSFlow},
		{"holder mismatch", func(r *Record) { r.HolderID = "holder-2" }, wsflowmode.ModeWSFlow},
		{"holder retired", func(r *Record) { r.HolderID = "" }, wsflowmode.ModeVanilla},
		{"session cleared", func(r *Record) { r.SessionID = "" }, wsflowmode.ModeVanilla},
		{"session mismatch after retire", func(r *Record) { r.HolderID, r.SessionID = "", "sess-2" }, wsflowmode.ModeWSFlow},
		{"session mismatch holder matches", func(r *Record) { r.SessionID = "sess-2" }, wsflowmode.ModeVanilla},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := base
			// The binding pointer is shared with base by design; the
			// mutations above never write through it.
			tc.mutate(&rec)
			if got := appliedWorkflowMode(rec); got != tc.want {
				t.Fatalf("appliedWorkflowMode = %q, want %q (rec=%+v binding=%+v)", got, tc.want, rec, rec.WorkflowModeBinding)
			}
		})
	}

	// A late/reassigned session id folds into the binding instead of
	// invalidating the stamp, and the previously published binding
	// snapshot is not mutated through the shared pointer.
	rec := base
	rec.HolderID = ""
	rec.noteWorkflowSessionID("sess-2")
	rec.SessionID = "sess-2"
	if got := appliedWorkflowMode(rec); got != wsflowmode.ModeVanilla {
		t.Fatalf("after session note = %q, want vanilla", got)
	}
	if base.WorkflowModeBinding.SessionID != "sess-1" {
		t.Fatalf("shared binding mutated: %q", base.WorkflowModeBinding.SessionID)
	}

	// Stamping an unknown mode refuses and retains the prior stamp.
	before := base.WorkflowModeApplied
	stampWorkflowMode(&base, "bogus", "holder-9", "sess-9", "")
	if base.WorkflowModeApplied != before {
		t.Fatalf("unknown stamp overwrote prior: %q", base.WorkflowModeApplied)
	}
}

func TestWorkflowModeCaptureLaunchTarget(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t)
	setWorkflowMode(t, cfg, wsconfig.ScopeGlobal, "vanilla")
	runner := &Runner{opts: Options{Config: cfg, Log: io.Discard}}

	stamped := Record{ReplyID: "reply-1", Backend: BackendClaude, HolderID: "holder-1", SessionID: "sess-1", Root: t.TempDir()}
	stampWorkflowMode(&stamped, wsflowmode.ModeWSFlow, "holder-1", "sess-1", "")

	capture := func(rec Record, attach bool, target wsflowmode.ModeID, durableFresh bool) wsflowmode.ModeID {
		c := &conv{r: runner, workflowModeTarget: target, workflowModeDurableFresh: durableFresh}
		got := c.captureWorkflowMode(rec, attach)
		if c.workflowModeTarget != "" || c.workflowModeDurableFresh {
			t.Fatalf("actor state not consumed: target=%q fresh=%v", c.workflowModeTarget, c.workflowModeDurableFresh)
		}
		return got
	}

	fresh := Record{ReplyID: "reply-2", Backend: BackendClaude, Root: t.TempDir()}
	if got := capture(fresh, false, "", false); got != wsflowmode.ModeVanilla {
		t.Fatalf("fresh capture = %q, want vanilla (global)", got)
	}
	// Genuine resume preserves the validated stamp over fresh config.
	if got := capture(stamped, false, "", false); got != wsflowmode.ModeWSFlow {
		t.Fatalf("resume capture = %q, want stamped wsflow", got)
	}
	// Explicit target overrides resume on a non-attach start only.
	if got := capture(stamped, false, wsflowmode.ModeVanilla, false); got != wsflowmode.ModeVanilla {
		t.Fatalf("target capture = %q, want vanilla", got)
	}
	if got := capture(stamped, true, wsflowmode.ModeVanilla, false); got != wsflowmode.ModeWSFlow {
		t.Fatalf("attach capture = %q, want stamped wsflow (target must not leak)", got)
	}
	// Legacy unstamped resume reads the logical wsflow baseline.
	legacy := stamped
	legacy.WorkflowModeApplied = ""
	legacy.WorkflowModeBinding = nil
	if got := capture(legacy, false, "", false); got != wsflowmode.ModeWSFlow {
		t.Fatalf("legacy resume = %q, want wsflow baseline", got)
	}
	// A durable id minted by this attempt is a first launch, not a
	// legacy resume: fresh config wins over the baseline.
	minted := legacy
	if got := capture(minted, false, "", true); got != wsflowmode.ModeVanilla {
		t.Fatalf("durable first launch = %q, want fresh vanilla", got)
	}
	// Ineligible sessions capture nothing (legacy default everywhere).
	body := fresh
	body.CompanionRole = "body"
	if got := capture(body, false, "", false); got != "" {
		t.Fatalf("companion body capture = %q, want empty", got)
	}
}

func TestResolveWorkflowModeScoped(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t)
	setWorkflowMode(t, cfg, wsconfig.ScopeGlobal, "vanilla")
	keys := &workflowModeKeys{fakeKeys: &fakeKeys{}, values: map[string]string{"lead-key": "wsflow"}}
	runner := &Runner{opts: Options{Config: cfg, Keys: keys, Log: io.Discard}}

	gitRoot := t.TempDir()
	initGitRepo(t, gitRoot)
	rec := Record{ReplyID: "reply-1", Backend: BackendClaude, Root: gitRoot, WSKey: "lead-key"}
	resolved := runner.resolveWorkflowMode(rec)
	if resolved.EffectiveID != wsflowmode.ModeWSFlow || resolved.SourceScope != string(wsconfig.ScopeSession) {
		t.Fatalf("session-scoped resolve = %+v, want wsflow/session", resolved)
	}

	// Without the session override the global vanilla wins in a Git root.
	rec.WSKey = "other-key"
	if resolved := runner.resolveWorkflowMode(rec); resolved.EffectiveID != wsflowmode.ModeVanilla || resolved.Fallback {
		t.Fatalf("global resolve = %+v, want vanilla/no-fallback", resolved)
	}

	// Plain folder: builtin wsflow falls back to vanilla with the flag.
	plainCfg := testConfig(t)
	plainRunner := &Runner{opts: Options{Config: plainCfg, Log: io.Discard}}
	plain := Record{ReplyID: "reply-2", Backend: BackendClaude, Root: t.TempDir()}
	if resolved := plainRunner.resolveWorkflowMode(plain); resolved.EffectiveID != wsflowmode.ModeVanilla || !resolved.Fallback {
		t.Fatalf("plain resolve = %+v, want vanilla fallback", resolved)
	}
}

// TestWorkflowModeTokenResolutionCarriesPin: the captured target rides
// the per-token trusted state into the resolved ProxyHello; no wire or
// env claim participates.
func TestWorkflowModeTokenResolutionCarriesPin(t *testing.T) {
	t.Parallel()
	r := &Runner{opts: Options{Log: io.Discard, DaemonVersion: "test-version"}}
	r.SetEndpoint("http://127.0.0.1:1")
	session := r.attachMCP("reply-1", "", map[string]string{}, t.TempDir(), 0, BackendClaude)
	if session == nil {
		t.Fatal("attachMCP returned nil")
	}
	r.markMCPWorkflowMode("reply-1", wsflowmode.ModeVanilla)
	session.Started([]string{"PATH=/bin"}, 4321)
	hello, _, ok := r.ResolveMCPToken(session.Token)
	if !ok {
		t.Fatal("token did not resolve")
	}
	if hello.WorkflowMode != wsflowmode.ModeVanilla {
		t.Fatalf("hello.WorkflowMode = %q, want vanilla", hello.WorkflowMode)
	}
}

// TestWorkflowModeLaunchStampResumeAndReattach drives a real fake-holder
// lead launch: fresh vanilla capture stamps only after success, a
// daemon-restart reattach renders nothing and keeps the stamp, and a
// genuine resume after a config flip still launches the stamped mode.
func TestWorkflowModeLaunchStampResumeAndReattach(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	initGitRepo(t, h.root)
	setWorkflowMode(t, h.opts.Config, wsconfig.ScopeGlobal, "vanilla")

	var mu sync.Mutex
	var modes []wsflowmode.ModeID
	h.opts.LeadManualWithMode = func(_, _, _ string, mode wsflowmode.ModeID) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		modes = append(modes, mode)
		return "MANUAL[" + string(mode) + "]", nil
	}
	h.opts.LeadManual = func(_, _, _ string) (string, error) { return "LEGACY-MANUAL", nil }
	h.start()

	id := h.lead(BackendClaude, LeadOptions{}).ID
	h.send(id, "one")
	holder := h.holder(id)
	eventually(t, "first input", func() bool { return len(h.userInputs(holder)) == 1 })

	readModes := func() []wsflowmode.ModeID {
		mu.Lock()
		defer mu.Unlock()
		return append([]wsflowmode.ModeID(nil), modes...)
	}
	if got := readModes(); len(got) != 1 || got[0] != wsflowmode.ModeVanilla {
		t.Fatalf("manual modes = %v, want [vanilla]", got)
	}
	eventually(t, "vanilla stamp", func() bool {
		rec := h.record(id)
		return rec.WorkflowModeApplied == "vanilla" && appliedWorkflowMode(rec) == wsflowmode.ModeVanilla &&
			rec.WorkflowModeBinding != nil && rec.WorkflowModeBinding.HolderID == holder
	})

	// The backend reports its session id after start; the binding must
	// fold it in rather than invalidate the stamp.
	h.holders.out(holder, turnLines("sess-1", "u1", "first")...)
	h.idle(id)
	eventually(t, "session-bound stamp", func() bool {
		rec := h.record(id)
		return rec.SessionID == "sess-1" && rec.WorkflowModeBinding != nil &&
			rec.WorkflowModeBinding.SessionID == "sess-1" && appliedWorkflowMode(rec) == wsflowmode.ModeVanilla
	})

	// Config flips live; a reattach must neither recapture nor render.
	setWorkflowMode(t, h.opts.Config, wsconfig.ScopeGlobal, "wsflow")
	h.restart()
	if got := appliedWorkflowMode(h.record(id)); got != wsflowmode.ModeVanilla {
		t.Fatalf("after reattach applied = %q, want vanilla", got)
	}
	h.send(id, "two")
	eventually(t, "second input on rejoin", func() bool { return len(h.userInputs(holder)) >= 2 })
	if got := readModes(); len(got) != 1 {
		t.Fatalf("reattach rendered manual again: modes=%v", got)
	}

	// A genuine resume (holder retired first) still launches vanilla:
	// the capture validates before retireHolder clears the holder.
	h.holders.out(holder, turnLines("sess-1", "u2", "second")...)
	h.idle(id)
	if _, err := h.runner.Stop(id); err != nil {
		t.Fatal(err)
	}
	h.send(id, "three")
	var second string
	eventually(t, "resume holder", func() bool {
		second = h.record(id).HolderID
		return second != "" && second != holder
	})
	eventually(t, "resume input", func() bool { return len(h.userInputs(second)) == 1 })
	if got := readModes(); len(got) != 2 || got[1] != wsflowmode.ModeVanilla {
		t.Fatalf("resume manual modes = %v, want [vanilla vanilla]", got)
	}
	eventually(t, "resumed stamp", func() bool {
		rec := h.record(id)
		return rec.WorkflowModeApplied == "vanilla" && rec.WorkflowModeBinding != nil &&
			rec.WorkflowModeBinding.HolderID == second && appliedWorkflowMode(rec) == wsflowmode.ModeVanilla
	})
}
