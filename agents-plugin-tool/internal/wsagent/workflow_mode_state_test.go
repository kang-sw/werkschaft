package wsagent

import (
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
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
	legacy := Record{ReplyID: "reply-2", Backend: BackendClaude, HolderID: "holder-2", SessionID: "sess-2", Root: gitRoot, WSKey: "other-key"}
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
	// The snapshot mirror follows the RAM cache through the production
	// refresh flush alone: no test-triggered writeSnapshot, and no
	// conv.do barrier behind the async enqueue (which could run ahead
	// of the queued refresh). Polling the snapshot file with the unified
	// wait proves the idle config-only transition reached disk by itself.
	eventually(t, "snapshot stale mirror", func() bool {
		snap, err := wslive.ReadSnapshot(wslive.SnapshotPath(wsdashboard.SessionDir(h.dir, id)))
		return err == nil && snap.WorkflowModeApplied == "wsflow" &&
			snap.WorkflowModeEffective == "vanilla" && snap.WorkflowModeStale && !snap.WorkflowModeFallback
	})

	// Re-resolving the same effective mode is silent: no wake. The settle
	// runs synchronously on the loop inside do, so do's return is the
	// causal barrier (an empty do queued behind the async enqueue could
	// run first and prove nothing).
	conv := h.runner.conv(id)
	if conv == nil {
		t.Fatal("conv gone after launch")
	}
	before = h.notes.Load()
	conv.do(func() { conv.refreshWorkflowModeState() })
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
	eventually(t, "snapshot cleared mirror", func() bool {
		snap, err := wslive.ReadSnapshot(wslive.SnapshotPath(wsdashboard.SessionDir(h.dir, id)))
		return err == nil && snap.WorkflowModeApplied == "wsflow" &&
			snap.WorkflowModeEffective == "wsflow" && !snap.WorkflowModeStale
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
	wstestutil.WaitSignal(t, "launch entered manual render", entered)
	setWorkflowMode(t, h.opts.Config, wsconfig.ScopeGlobal, "wsflow")
	h.runner.RefreshWorkflowModes()
	unblock()
	wstestutil.WaitSignal(t, "send returned after launch release", sent)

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

// gatedWorkflowModeKeys is a KeyStore whose session-scope workflow.mode
// read can be armed to capture its value, signal entry, and block until
// released. It makes a config mutation DURING a refresh resolution
// deterministic: the blocked first read returns the pre-mutation value,
// while a follow-up refresh reads the post-mutation value.
type gatedWorkflowModeKeys struct {
	*fakeKeys
	mu       sync.Mutex
	value    string
	ok       bool
	armed    bool
	counting bool
	calls    atomic.Int32
	entered  chan struct{}
	release  chan struct{}
}

func (k *gatedWorkflowModeKeys) GetOverride(_, item string) (string, bool) {
	if item != wsconfig.ItemWorkflowMode {
		return "", false
	}
	k.mu.Lock()
	value, ok, armed, counting := k.value, k.ok, k.armed, k.counting
	if armed {
		k.armed = false
	}
	k.mu.Unlock()
	if counting {
		k.calls.Add(1)
	}
	if armed {
		select {
		case k.entered <- struct{}{}:
		default:
		}
		<-k.release
	}
	return value, ok
}

func (k *gatedWorkflowModeKeys) set(value string, ok bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.value, k.ok = value, ok
}

func (k *gatedWorkflowModeKeys) arm(value string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.value, k.ok, k.armed, k.counting = value, true, true, true
}

// TestWorkflowModeRefreshDuringNotificationNotLost pins the lost-wakeup
// rule: pending clears at the queued callback's entry, before resolving,
// so a second mutation arriving while the first refresh is still inside
// its resolution (after its read captured vanilla) queues a follow-up
// run that settles wsflow. With pending held until c.do returned, the
// second RefreshWorkflowModes was coalesced into the blocked run and
// the wsflow mutation was lost until some later unrelated mutation.
func TestWorkflowModeRefreshDuringNotificationNotLost(t *testing.T) {
	t.Parallel()
	keys := &gatedWorkflowModeKeys{
		fakeKeys: &fakeKeys{},
		entered:  make(chan struct{}, 1),
		release:  make(chan struct{}),
	}
	var releaseOnce atomic.Bool
	release := func() {
		if releaseOnce.CompareAndSwap(false, true) {
			close(keys.release)
		}
	}
	t.Cleanup(release)

	h := newLeadHarness(t)
	h.opts.Keys = keys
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

	// First mutation: the armed read captures vanilla and blocks inside
	// the first refresh's resolution.
	keys.arm("vanilla")
	h.runner.RefreshWorkflowModes()
	wstestutil.WaitSignal(t, "first refresh entered resolution", keys.entered)

	// Second mutation DURING that notification: it must not be dropped.
	keys.set("wsflow", true)
	h.runner.RefreshWorkflowModes()
	release()

	// The follow-up run re-resolves (second gated read) and settles the
	// second mutation; the snapshot follows through the production flush.
	wstestutil.Wait(t, "follow-up refresh re-resolved", func() (bool, string) {
		return keys.calls.Load() >= 2, fmt.Sprintf("workflow-mode reads = %d, want >= 2", keys.calls.Load())
	})
	eventually(t, "second mutation settled", func() bool {
		st := h.state(id)
		return st.WorkflowModeApplied == "wsflow" && st.WorkflowModeEffective == "wsflow" && !st.WorkflowModeStale
	})
	eventually(t, "snapshot settled mirror", func() bool {
		snap, err := wslive.ReadSnapshot(wslive.SnapshotPath(wsdashboard.SessionDir(h.dir, id)))
		return err == nil && snap.WorkflowModeEffective == "wsflow" && !snap.WorkflowModeStale
	})
}

// TestWorkflowModeGenerationGateAndEnqueueEligibility pins the two sides
// of the registration window and the enqueue gates: workers and
// clone-staged destinations never spawn a refresh goroutine, a rejected
// do clears pending, no generation bump means no post-insert refresh,
// and a bump whose RefreshWorkflowModes snapshot missed the registering
// conversation re-drives its settlement after insertion (the exact call
// startConvInternal makes), publishing the snapshot with no manual flush.
func TestWorkflowModeGenerationGateAndEnqueueEligibility(t *testing.T) {
	t.Parallel()

	// Non-eligible worker: CAS never happens, synchronously observable.
	worker := &conv{
		rec:  Record{Backend: BackendClaude},
		reqs: make(chan func()),
		done: make(chan struct{}),
	}
	worker.enqueueWorkflowModeRefresh()
	if worker.workflowModeRefreshPending.Load() {
		t.Fatal("worker spawned a workflow-mode refresh goroutine")
	}

	// Clone-staged destination: publishes nothing until publication.
	staged := &conv{
		rec:  Record{Lead: true, Backend: BackendClaude, cloneStaged: true},
		reqs: make(chan func()),
		done: make(chan struct{}),
	}
	staged.enqueueWorkflowModeRefresh()
	if staged.workflowModeRefreshPending.Load() {
		t.Fatal("clone-staged conv spawned a workflow-mode refresh goroutine")
	}

	// Rejected do (loop ended): the callback never runs, so the goroutine
	// itself must clear pending or every later enqueue would stick. A
	// closed done channel is the loop-ended signal doLoop selects on.
	closedDone := make(chan struct{})
	close(closedDone)
	rejected := &conv{
		rec:  Record{Lead: true, Backend: BackendClaude},
		reqs: make(chan func()),
		done: closedDone,
	}
	rejected.enqueueWorkflowModeRefresh()
	wstestutil.Wait(t, "rejected refresh cleared pending", func() (bool, string) {
		return !rejected.workflowModeRefreshPending.Load(), "pending still set after rejected do"
	})

	// Generation gate on a live lead.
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
	conv := h.runner.conv(id)
	if conv == nil {
		t.Fatal("conv gone after launch")
	}

	// A config change with NO generation bump is not this gate's business:
	// synchronously no goroutine spawns and the projection is untouched.
	setWorkflowMode(t, h.opts.Config, wsconfig.ScopeGlobal, "vanilla")
	conv.enqueueWorkflowModeRefreshIfGenerationChanged()
	if conv.workflowModeRefreshPending.Load() {
		t.Fatal("generation gate spawned a refresh without a generation bump")
	}
	if st := h.state(id); st.WorkflowModeEffective != "wsflow" || st.WorkflowModeStale {
		t.Fatalf("projection moved without generation bump: %+v", st)
	}

	// Simulate the registration window: RefreshWorkflowModes bumped the
	// generation (its first step) but its convs snapshot missed this
	// conversation because it was not inserted yet. The post-insert call
	// must now re-drive the settlement and publish the snapshot.
	h.runner.workflowModeGen.Add(1)
	conv.enqueueWorkflowModeRefreshIfGenerationChanged()
	eventually(t, "generation-gated stale projection", func() bool {
		st := h.state(id)
		return st.WorkflowModeApplied == "wsflow" && st.WorkflowModeEffective == "vanilla" && st.WorkflowModeStale
	})
	eventually(t, "generation-gated snapshot mirror", func() bool {
		snap, err := wslive.ReadSnapshot(wslive.SnapshotPath(wsdashboard.SessionDir(h.dir, id)))
		return err == nil && snap.WorkflowModeEffective == "vanilla" && snap.WorkflowModeStale
	})
}

// TestWorkflowModeNeverStartedLeadNotStale pins the registration-time
// publication policy: a lead that was created but never launched has no
// pinned prompt, so registration settlement reports the effective mode
// without a false stale mismatch. Its first launch still captures the
// then-effective mode fresh and stamps it.
func TestWorkflowModeNeverStartedLeadNotStale(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	initGitRepo(t, h.root)
	setWorkflowMode(t, h.opts.Config, wsconfig.ScopeGlobal, "vanilla")
	h.start()

	id := h.lead(BackendClaude, LeadOptions{}).ID
	// Registration settlement is the only refresh before first launch.
	// State is one locked snapshot, so observing the settled pair also
	// pins the stale bit computed with it.
	eventually(t, "never-started projection", func() bool {
		st := h.state(id)
		return st.WorkflowModeApplied == "wsflow" && st.WorkflowModeEffective == "vanilla"
	})
	if st := h.state(id); st.WorkflowModeStale {
		t.Fatalf("never-started lead reported stale: %+v", st)
	}

	// First launch captures vanilla fresh (no false wsflow pin survives).
	h.send(id, "one")
	holder := h.holder(id)
	eventually(t, "first input", func() bool { return len(h.userInputs(holder)) == 1 })
	eventually(t, "first-launch stamp", func() bool {
		return h.record(id).WorkflowModeApplied == "vanilla"
	})
	eventually(t, "first-launch projection", func() bool {
		st := h.state(id)
		return st.WorkflowModeApplied == "vanilla" && st.WorkflowModeEffective == "vanilla" && !st.WorkflowModeStale
	})
}

// TestWorkflowModeFallbackOnlyFlipUpdatesSnapshot pins that a
// fallback-only flip is a real projection change: toggling the
// configured mode in a plain folder keeps effective vanilla, flips the
// fallback flag, updates State and the snapshot (and wakes readers),
// yet never reads stale.
func TestWorkflowModeFallbackOnlyFlipUpdatesSnapshot(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	// No git repo: h.root is a plain folder.
	setWorkflowMode(t, h.opts.Config, wsconfig.ScopeGlobal, "wsflow")
	h.start()

	id := h.lead(BackendClaude, LeadOptions{}).ID
	h.send(id, "one")
	holder := h.holder(id)
	eventually(t, "first input", func() bool { return len(h.userInputs(holder)) == 1 })
	eventually(t, "plain-folder fallback projection", func() bool {
		st := h.state(id)
		return st.WorkflowModeApplied == "vanilla" && st.WorkflowModeEffective == "vanilla" &&
			!st.WorkflowModeStale && st.WorkflowModeFallback
	})
	eventually(t, "plain-folder fallback snapshot", func() bool {
		snap, err := wslive.ReadSnapshot(wslive.SnapshotPath(wsdashboard.SessionDir(h.dir, id)))
		return err == nil && snap.WorkflowModeFallback && !snap.WorkflowModeStale
	})

	before := h.notes.Load()
	setWorkflowMode(t, h.opts.Config, wsconfig.ScopeGlobal, "vanilla")
	h.runner.RefreshWorkflowModes()
	eventually(t, "fallback cleared projection", func() bool {
		st := h.state(id)
		return st.WorkflowModeApplied == "vanilla" && st.WorkflowModeEffective == "vanilla" &&
			!st.WorkflowModeStale && !st.WorkflowModeFallback
	})
	eventually(t, "fallback-only wake", func() bool { return h.notes.Load() > before })
	eventually(t, "fallback cleared snapshot", func() bool {
		snap, err := wslive.ReadSnapshot(wslive.SnapshotPath(wsdashboard.SessionDir(h.dir, id)))
		return err == nil && snap.WorkflowModeEffective == "vanilla" &&
			!snap.WorkflowModeStale && !snap.WorkflowModeFallback
	})
}

func TestWorkflowModeActiveAndOverrideProjection(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t)
	keys := &workflowModeKeys{fakeKeys: &fakeKeys{}, values: map[string]string{}}
	runner := &Runner{opts: Options{Config: cfg, Keys: keys, Log: io.Discard}}

	gitRoot := t.TempDir()
	initGitRepo(t, gitRoot)

	// 1. wsflow default + vanilla session override (never-started and launched).
	setWorkflowMode(t, cfg, wsconfig.ScopeGlobal, "wsflow")
	keys.setSession("van-key", "vanilla")
	neverVanilla := Record{ReplyID: "nv", Lead: true, Backend: BackendClaude, Root: gitRoot, WSKey: "van-key"}
	proj := runner.resolveWorkflowModeProjection(neverVanilla)
	if proj.active != "vanilla" || !proj.override || proj.effective != "vanilla" {
		t.Fatalf("wsflow default + never-started vanilla session = %+v, want active=vanilla override=true", proj)
	}
	launchedVanilla := neverVanilla
	launchedVanilla.HolderID, launchedVanilla.SessionID = "h1", "s1"
	stampWorkflowMode(&launchedVanilla, wsflowmode.ModeVanilla, "h1", "s1", "")
	proj = runner.resolveWorkflowModeProjection(launchedVanilla)
	if proj.active != "vanilla" || !proj.override || proj.stale {
		t.Fatalf("wsflow default + launched vanilla session = %+v, want active=vanilla override=true stale=false", proj)
	}

	// 2. Matching modes never set override.
	noOverride := Record{ReplyID: "ws", Lead: true, Backend: BackendClaude, Root: gitRoot, WSKey: "plain-key"}
	if proj := runner.resolveWorkflowModeProjection(noOverride); proj.active != "wsflow" || proj.override || proj.stale {
		t.Fatalf("matching wsflow = %+v, want active=wsflow override=false", proj)
	}
	keys.setSession("ws-key", "wsflow")
	sameSession := Record{ReplyID: "ws2", Lead: true, Backend: BackendClaude, Root: gitRoot, WSKey: "ws-key"}
	if proj := runner.resolveWorkflowModeProjection(sameSession); proj.active != "wsflow" || proj.override {
		t.Fatalf("session wsflow matching global wsflow = %+v, want active=wsflow override=false", proj)
	}

	// 3. vanilla default + wsflow session override.
	setWorkflowMode(t, cfg, wsconfig.ScopeGlobal, "vanilla")
	proj = runner.resolveWorkflowModeProjection(sameSession)
	if proj.active != "wsflow" || !proj.override || proj.effective != "wsflow" {
		t.Fatalf("vanilla default + wsflow session = %+v, want active=wsflow override=true", proj)
	}

	// 4. Launched wsflow session with unapplied workspace edit to vanilla (decision 6995).
	launchedWSFlow := Record{ReplyID: "lws", Lead: true, Backend: BackendClaude, Root: gitRoot, WSKey: "no-ov", HolderID: "h2", SessionID: "s2"}
	stampWorkflowMode(&launchedWSFlow, wsflowmode.ModeWSFlow, "h2", "s2", "")
	proj = runner.resolveWorkflowModeProjection(launchedWSFlow)
	if proj.active != "wsflow" || !proj.override || !proj.stale || proj.effective != "vanilla" {
		t.Fatalf("launched wsflow with workspace flipped to vanilla = %+v, want active=wsflow override=true stale=true", proj)
	}

	// 5. Launched wsflow session whose session override flipped to vanilla while workspace default is wsflow.
	setWorkflowMode(t, cfg, wsconfig.ScopeGlobal, "wsflow")
	keys.setSession("flipped-key", "vanilla")
	launchedFlipped := Record{ReplyID: "lf", Lead: true, Backend: BackendClaude, Root: gitRoot, WSKey: "flipped-key", HolderID: "h3", SessionID: "s3"}
	stampWorkflowMode(&launchedFlipped, wsflowmode.ModeWSFlow, "h3", "s3", "")
	proj = runner.resolveWorkflowModeProjection(launchedFlipped)
	if proj.active != "wsflow" || proj.override || !proj.stale || proj.effective != "vanilla" {
		t.Fatalf("launched wsflow with session flipped to vanilla = %+v, want active=wsflow override=false stale=true", proj)
	}

	// 6. Plain-folder fallback: never reports override (even with explicit session wsflow or vanilla).
	plainCfg := testConfig(t)
	setWorkflowMode(t, plainCfg, wsconfig.ScopeGlobal, "wsflow")
	plainKeys := &workflowModeKeys{fakeKeys: &fakeKeys{}, values: map[string]string{"p-van": "vanilla", "p-ws": "wsflow"}}
	plainRunner := &Runner{opts: Options{Config: plainCfg, Keys: plainKeys, Log: io.Discard}}
	plainRoot := t.TempDir()
	for _, key := range []string{"", "p-van", "p-ws"} {
		rec := Record{ReplyID: "plain-" + key, Lead: true, Backend: BackendClaude, Root: plainRoot, WSKey: key}
		proj := plainRunner.resolveWorkflowModeProjection(rec)
		if proj.active != "vanilla" || proj.effective != "vanilla" || proj.override {
			t.Fatalf("plain folder key=%q = %+v, want active=vanilla effective=vanilla override=false", key, proj)
		}
	}

	// 7. Agreed fallback projection sets active without reading config.
	agreed := workflowModeProjectionOfAgreed(launchedWSFlow)
	if agreed.active != "wsflow" || agreed.applied != "wsflow" || agreed.effective != "wsflow" || agreed.override {
		t.Fatalf("workflowModeProjectionOfAgreed = %+v, want active=wsflow override=false", agreed)
	}
}
