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
		{"session mismatch holder matches", func(r *Record) { r.SessionID = "sess-2" }, wsflowmode.ModeWSFlow},
		{"holder retired and session cleared", func(r *Record) { r.HolderID, r.SessionID = "", "" }, wsflowmode.ModeWSFlow},
		{"session match without binding holder", func(r *Record) {
			b := *r.WorkflowModeBinding
			b.HolderID = ""
			r.WorkflowModeBinding = &b
			r.HolderID = "holder-9"
		}, wsflowmode.ModeVanilla},
		{"no positive evidence without binding holder", func(r *Record) {
			b := *r.WorkflowModeBinding
			b.HolderID = ""
			r.WorkflowModeBinding = &b
			r.SessionID = ""
		}, wsflowmode.ModeWSFlow},
		{"session file mismatch holder matches", func(r *Record) {
			b := *r.WorkflowModeBinding
			b.SessionFile = "file-1"
			r.WorkflowModeBinding = &b
			r.SessionFile = "file-2"
		}, wsflowmode.ModeWSFlow},
		{"session file match after holder retired", func(r *Record) {
			b := *r.WorkflowModeBinding
			b.SessionFile = "file-1"
			r.WorkflowModeBinding = &b
			r.HolderID, r.SessionID, r.SessionFile = "", "", "file-1"
		}, wsflowmode.ModeVanilla},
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

	// A valid late session event folds when the holder matches even
	// though the stamp captured no session id at launch.
	late := base
	lateBinding := *late.WorkflowModeBinding
	lateBinding.SessionID = ""
	late.WorkflowModeBinding = &lateBinding
	late.SessionID = ""
	late.noteWorkflowSessionID("sess-9")
	late.SessionID = "sess-9"
	if late.WorkflowModeBinding.SessionID != "sess-9" || appliedWorkflowMode(late) != wsflowmode.ModeVanilla {
		t.Fatalf("late session fold = %q applied %q, want sess-9/vanilla", late.WorkflowModeBinding.SessionID, appliedWorkflowMode(late))
	}

	// An untrusted binding cannot be laundered by a session event: with
	// no positive evidence (holder retired, session cleared), folding
	// the reported id in must not create the match that trusts it.
	untrusted := base
	untrusted.HolderID = ""
	untrusted.SessionID = ""
	untrusted.noteWorkflowSessionID("sess-2")
	untrusted.SessionID = "sess-2"
	if untrusted.WorkflowModeBinding.SessionID != "sess-1" {
		t.Fatalf("untrusted binding folded: %q", untrusted.WorkflowModeBinding.SessionID)
	}
	if got := appliedWorkflowMode(untrusted); got != wsflowmode.ModeWSFlow {
		t.Fatalf("laundered stamp applied = %q, want wsflow", got)
	}

	// A contradictory session rejects the fold even when the holder
	// matches.
	contra := base
	contra.SessionID = "sess-2"
	contra.noteWorkflowSessionID("sess-2")
	if contra.WorkflowModeBinding.SessionID != "sess-1" || appliedWorkflowMode(contra) != wsflowmode.ModeWSFlow {
		t.Fatalf("contradictory fold = %q applied %q, want sess-1/wsflow", contra.WorkflowModeBinding.SessionID, appliedWorkflowMode(contra))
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

	capture := func(rec Record, attach bool, target wsflowmode.ModeID, durableFresh bool) (wsflowmode.ModeID, bool) {
		c := &conv{r: runner, workflowModeTarget: target, workflowModeDurableFresh: durableFresh}
		got := c.captureWorkflowMode(rec, attach)
		if c.workflowModeTarget != "" || c.workflowModeDurableFresh {
			t.Fatalf("actor state not consumed: target=%q fresh=%v", c.workflowModeTarget, c.workflowModeDurableFresh)
		}
		return got, c.workflowModeStampEligible
	}

	fresh := Record{ReplyID: "reply-2", Backend: BackendClaude, Root: t.TempDir()}
	if got, stamp := capture(fresh, false, "", false); got != wsflowmode.ModeVanilla || !stamp {
		t.Fatalf("fresh capture = %q stamp=%v, want vanilla/true (global)", got, stamp)
	}
	// Genuine resume preserves the validated stamp over fresh config.
	if got, stamp := capture(stamped, false, "", false); got != wsflowmode.ModeWSFlow || !stamp {
		t.Fatalf("resume capture = %q stamp=%v, want stamped wsflow/true", got, stamp)
	}
	// Explicit target overrides resume on a non-attach start only.
	if got, stamp := capture(stamped, false, wsflowmode.ModeVanilla, false); got != wsflowmode.ModeVanilla || !stamp {
		t.Fatalf("target capture = %q stamp=%v, want vanilla/true", got, stamp)
	}
	if got, stamp := capture(stamped, true, wsflowmode.ModeVanilla, false); got != wsflowmode.ModeWSFlow || stamp {
		t.Fatalf("attach capture = %q stamp=%v, want stamped wsflow/false (target must not leak)", got, stamp)
	}
	// Legacy unstamped resume reads the logical wsflow baseline and
	// earns no stamp: the record stays unstamped until a fresh launch
	// or an explicit rotation.
	legacy := stamped
	legacy.WorkflowModeApplied = ""
	legacy.WorkflowModeBinding = nil
	if got, stamp := capture(legacy, false, "", false); got != wsflowmode.ModeWSFlow || stamp {
		t.Fatalf("legacy resume = %q stamp=%v, want wsflow baseline/false", got, stamp)
	}
	// An untrusted stamped resume (contradictory session) likewise
	// captures the baseline without synthesizing a persisted stamp.
	untrusted := Record{ReplyID: "reply-1", Backend: BackendClaude, HolderID: "holder-1", SessionID: "sess-1", Root: t.TempDir()}
	stampWorkflowMode(&untrusted, wsflowmode.ModeVanilla, "holder-1", "sess-1", "")
	untrustedBinding := *untrusted.WorkflowModeBinding
	untrustedBinding.SessionID = "sess-other"
	untrusted.WorkflowModeBinding = &untrustedBinding
	if got, stamp := capture(untrusted, false, "", false); got != wsflowmode.ModeWSFlow || stamp {
		t.Fatalf("untrusted resume = %q stamp=%v, want wsflow baseline/false", got, stamp)
	}
	// A durable id minted by this attempt is a first launch, not a
	// legacy resume: fresh config wins over the baseline.
	minted := legacy
	if got, stamp := capture(minted, false, "", true); got != wsflowmode.ModeVanilla || !stamp {
		t.Fatalf("durable first launch = %q stamp=%v, want fresh vanilla/true", got, stamp)
	}
	// The persisted marker distinguishes a failed-first-start retry
	// after a restart (no in-process flag survives) from a true legacy
	// resume: it must name the recorded session id exactly.
	retry := legacy
	retry.WorkflowModeDurableFreshSessionID = retry.SessionID
	if got, stamp := capture(retry, false, "", false); got != wsflowmode.ModeVanilla || !stamp {
		t.Fatalf("durable retry after restart = %q stamp=%v, want fresh vanilla/true", got, stamp)
	}
	staleMarker := legacy
	staleMarker.WorkflowModeDurableFreshSessionID = "sess-other"
	if got, stamp := capture(staleMarker, false, "", false); got != wsflowmode.ModeWSFlow || stamp {
		t.Fatalf("stale durable marker = %q stamp=%v, want wsflow baseline/false", got, stamp)
	}
	// Ineligible sessions capture nothing (legacy default everywhere).
	body := fresh
	body.CompanionRole = "body"
	if got, stamp := capture(body, false, "", false); got != "" || stamp {
		t.Fatalf("companion body capture = %q stamp=%v, want empty/false", got, stamp)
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

	// An untrusted resume captures the wsflow baseline and must not
	// synthesize a persisted stamp: tamper the binding session so the
	// stamp no longer validates, resume under a vanilla live config,
	// and require the manual to render wsflow while the old untrusted
	// stamp stays byte-for-byte untouched.
	h.holders.out(second, turnLines("sess-1", "u3", "third")...)
	h.idle(id)
	if _, err := h.runner.Stop(id); err != nil {
		t.Fatal(err)
	}
	conv := h.runner.conv(id)
	if conv == nil {
		t.Fatal("conv gone after stop")
	}
	conv.do(func() {
		conv.update(func(rec *Record) {
			if rec.WorkflowModeBinding != nil {
				b := *rec.WorkflowModeBinding
				b.SessionID = "sess-other"
				rec.WorkflowModeBinding = &b
			}
		})
	})
	setWorkflowMode(t, h.opts.Config, wsconfig.ScopeGlobal, "vanilla")
	h.send(id, "four")
	var third string
	eventually(t, "untrusted resume holder", func() bool {
		third = h.record(id).HolderID
		return third != "" && third != second
	})
	eventually(t, "untrusted resume input", func() bool { return len(h.userInputs(third)) == 1 })
	if got := readModes(); len(got) != 3 || got[2] != wsflowmode.ModeWSFlow {
		t.Fatalf("untrusted resume manual modes = %v, want [vanilla vanilla wsflow]", got)
	}
	eventually(t, "untrusted stamp untouched", func() bool {
		rec := h.record(id)
		return rec.WorkflowModeApplied == "vanilla" && rec.WorkflowModeBinding != nil &&
			rec.WorkflowModeBinding.HolderID == second && rec.WorkflowModeBinding.SessionID == "sess-other" &&
			appliedWorkflowMode(rec) == wsflowmode.ModeWSFlow
	})
}
