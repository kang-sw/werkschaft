package wsagent

import (
	"io"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// TestWorkflowModeProjectionResolve pins the pure settlement read:
// validated applied (logical wsflow baseline when unstamped) against
// the fresh scoped resolution, with scope respected (session-only
// overrides win) and the plain-folder fallback mirrored without ever
// manufacturing a mismatch.
func TestWorkflowModeProjectionResolve(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t)
	setWorkflowMode(t, cfg, wsconfig.ScopeGlobal, "vanilla")
	keys := &workflowModeKeys{fakeKeys: &fakeKeys{}, values: map[string]string{"lead-key": "wsflow"}}
	runner := &Runner{opts: Options{Config: cfg, Keys: keys, Log: io.Discard}}

	gitRoot := t.TempDir()
	initGitRepo(t, gitRoot)

	stamped := Record{ReplyID: "reply-1", Backend: BackendClaude, HolderID: "holder-1", SessionID: "sess-1", Root: gitRoot, WSKey: "other-key"}
	stampWorkflowMode(&stamped, wsflowmode.ModeWSFlow, "holder-1", "sess-1", "")
	proj := runner.resolveWorkflowModeProjection(stamped)
	if proj.applied != "wsflow" || proj.effective != "vanilla" || !proj.stale || proj.fallback {
		t.Fatalf("stamped wsflow vs global vanilla = %+v, want stale wsflow->vanilla, no fallback", proj)
	}

	// A session-only override resolves for that session alone.
	stamped.WSKey = "lead-key"
	if proj := runner.resolveWorkflowModeProjection(stamped); proj.effective != "wsflow" || proj.stale {
		t.Fatalf("session-scoped projection = %+v, want fresh wsflow/session, not stale", proj)
	}

	// Legacy unstamped: the logical wsflow baseline stands in for the
	// applied side — no false empty->wsflow mismatch, and a real
	// mismatch against vanilla with from-mode wsflow.
	legacy := Record{ReplyID: "reply-2", Backend: BackendClaude, Root: gitRoot, WSKey: "other-key"}
	if proj := runner.resolveWorkflowModeProjection(legacy); proj.applied != "wsflow" || proj.effective != "vanilla" || !proj.stale {
		t.Fatalf("legacy vs vanilla = %+v, want wsflow->vanilla stale", proj)
	}
	setWorkflowMode(t, cfg, wsconfig.ScopeGlobal, "wsflow")
	if proj := runner.resolveWorkflowModeProjection(legacy); proj.applied != "wsflow" || proj.effective != "wsflow" || proj.stale {
		t.Fatalf("legacy vs wsflow = %+v, want agreed, not stale", proj)
	}

	// Plain folder: configured wsflow and vanilla both resolve through
	// the fallback to effective vanilla; toggling the configured mode
	// never reads stale, and the fallback flag mirrors the resolution.
	plainRunner := &Runner{opts: Options{Config: testConfig(t), Log: io.Discard}}
	plainRoot := t.TempDir()
	plainStamped := Record{ReplyID: "reply-3", Backend: BackendClaude, HolderID: "holder-3", SessionID: "sess-3", Root: plainRoot}
	stampWorkflowMode(&plainStamped, wsflowmode.ModeVanilla, "holder-3", "sess-3", "")
	if proj := plainRunner.resolveWorkflowModeProjection(plainStamped); proj.effective != "vanilla" || proj.stale || !proj.fallback {
		t.Fatalf("plain fallback projection = %+v, want vanilla fallback, not stale", proj)
	}
	setWorkflowMode(t, plainRunner.opts.Config, wsconfig.ScopeGlobal, "vanilla")
	if proj := plainRunner.resolveWorkflowModeProjection(plainStamped); proj.effective != "vanilla" || proj.stale || proj.fallback {
		t.Fatalf("plain explicit vanilla = %+v, want vanilla explicit, not stale, no fallback", proj)
	}
}

// TestWorkflowModeStateRefreshAndNotify drives a real lead launch: the
// launch settlement stamps the projection, a live config flip +
// RefreshWorkflowModes wakes the session exactly on the mismatch
// edges, flipping back clears it, and the snapshot mirror follows the
// RAM cache.
func TestWorkflowModeStateRefreshAndNotify(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	initGitRepo(t, h.root)
	setWorkflowMode(t, h.opts.Config, wsconfig.ScopeGlobal, "wsflow")
	h.start()

	id := h.lead(BackendClaude, LeadOptions{}).ID
	h.send(id, "one")
	holder := h.holder(id)
	eventually(t, "first input", func() bool { return len(h.userInputs(holder)) == 1 })
	eventually(t, "launch projection", func() bool {
		st := h.state(id)
		return st.WorkflowModeApplied == "wsflow" && st.WorkflowModeEffective == "wsflow" && !st.WorkflowModeStale
	})
	if rec := h.record(id); rec.WorkflowModeApplied != "wsflow" {
		t.Fatalf("launch stamp = %q, want wsflow", rec.WorkflowModeApplied)
	}

	// A live flip to vanilla mismatches the pinned launch; the refresh
	// is enqueued (never blocking this goroutine) and wakes the stream.
	before := h.notes.Load()
	setWorkflowMode(t, h.opts.Config, wsconfig.ScopeGlobal, "vanilla")
	h.runner.RefreshWorkflowModes()
	eventually(t, "stale projection", func() bool {
		st := h.state(id)
		return st.WorkflowModeApplied == "wsflow" && st.WorkflowModeEffective == "vanilla" && st.WorkflowModeStale
	})
	eventually(t, "stale notification", func() bool { return h.notes.Load() > before })
	meta, ok := h.runner.SessionMeta(id)
	if !ok || meta.WorkflowModeApplied != "wsflow" || meta.WorkflowModeEffective != "vanilla" || !meta.WorkflowModeStale || meta.WorkflowModeFallback {
		t.Fatalf("SessionMeta workflow = %+v ok=%v", meta, ok)
	}
	// The snapshot mirror follows the RAM cache on the next flush.
	conv := h.runner.conv(id)
	if conv == nil {
		t.Fatal("conv gone after launch")
	}
	conv.do(func() { conv.live.writeSnapshot() })
	if snap := h.snapshot(id); snap.WorkflowModeApplied != "wsflow" || snap.WorkflowModeEffective != "vanilla" || !snap.WorkflowModeStale {
		t.Fatalf("snapshot workflow = applied:%q effective:%q stale:%v", snap.WorkflowModeApplied, snap.WorkflowModeEffective, snap.WorkflowModeStale)
	}

	// Re-resolving the same effective mode is silent: no wake.
	before = h.notes.Load()
	h.runner.RefreshWorkflowModes()
	conv.do(func() {}) // drain the enqueued refresh on the loop
	if got := h.notes.Load(); got != before {
		t.Fatalf("unchanged refresh woke the stream: %d -> %d", before, got)
	}

	// Flipping back to the pinned mode clears the mismatch.
	setWorkflowMode(t, h.opts.Config, wsconfig.ScopeGlobal, "wsflow")
	h.runner.RefreshWorkflowModes()
	eventually(t, "cleared projection", func() bool {
		st := h.state(id)
		return st.WorkflowModeEffective == "wsflow" && !st.WorkflowModeStale
	})
}

// TestWorkflowModeRefreshDuringBlockedLaunch pins the settlement
// ordering: a config edit that lands while a launch is blocked (after
// the pre-MCP capture, before the stamp publishes) must not mutate
// the in-flight launch — the captured mode launches and stamps, and
// the edit then surfaces as a fresh mismatch at settlement.
func TestWorkflowModeRefreshDuringBlockedLaunch(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	initGitRepo(t, h.root)
	setWorkflowMode(t, h.opts.Config, wsconfig.ScopeGlobal, "vanilla")

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var releaseOnce atomic.Bool
	unblock := func() {
		if releaseOnce.CompareAndSwap(false, true) {
			close(release)
		}
	}
	t.Cleanup(unblock)
	h.opts.LeadManualWithMode = func(_, _, _ string, mode wsflowmode.ModeID) (string, error) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		return "MANUAL[" + string(mode) + "]", nil
	}
	h.start()

	id := h.lead(BackendClaude, LeadOptions{}).ID
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		h.send(id, "one")
	}()
	// The launch captured vanilla and is blocked rendering its manual.
	// A live edit to wsflow (plus its refresh notification) must queue
	// behind the loop, not block this goroutine or retarget the launch.
	select {
	case <-entered:
	case <-sent:
		t.Fatal("send returned before launch entered manual render")
	}
	setWorkflowMode(t, h.opts.Config, wsconfig.ScopeGlobal, "wsflow")
	h.runner.RefreshWorkflowModes()
	unblock()
	<-sent

	holder := h.holder(id)
	eventually(t, "first input", func() bool { return len(h.userInputs(holder)) == 1 })
	if rec := h.record(id); rec.WorkflowModeApplied != "vanilla" {
		t.Fatalf("blocked-launch stamp = %q, want captured vanilla", rec.WorkflowModeApplied)
	}
	eventually(t, "post-settlement mismatch", func() bool {
		st := h.state(id)
		return st.WorkflowModeApplied == "vanilla" && st.WorkflowModeEffective == "wsflow" && st.WorkflowModeStale
	})
}
