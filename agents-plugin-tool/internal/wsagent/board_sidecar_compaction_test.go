package wsagent

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
)

// Fixtures for the public persistent board sidecar's lead-parity compaction
// policy (261220-bug-wb-sidecar-compact-tool-and-lead-parity-compaction):
// leadLikeCompaction() selects lead thresholds, modes, the native lead
// command, milestone exclusion, hard-steer text and summary admission, while
// rec.Lead stays false so worker restore, natural-end resume and the
// read-only state instruction keep their worker branches. These tests are
// deliberately not Parallel: mode/threshold cases bump the global
// compaction config generation, and sequential execution keeps each case's
// generation stable while it asserts.

func bsCompactionConfig(t *testing.T) (wsconfig.Options, wsconfig.Resolver) {
	t.Helper()
	cfg := wsconfig.Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir(), RepoRoot: t.TempDir()}
	return cfg, wsconfig.NewResolver(cfg, nil, nil, nil)
}

func bsCompactionSet(t *testing.T, r wsconfig.Resolver, kv ...[2]string) {
	t.Helper()
	for _, pair := range kv {
		if err := r.Set(pair[0], pair[1], wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatalf("set %s=%s: %v", pair[0], pair[1], err)
		}
	}
	NotifyCompactionConfigChanged()
}

func bsCompactionSidecarRecord(t *testing.T, root string) Record {
	t.Helper()
	rec := boardSidecarQuotaRecord(t)
	rec.Root = root
	return rec
}

func bsCompactionWorkerRecord(t *testing.T, root string) Record {
	t.Helper()
	rec := bsCompactionSidecarRecord(t, root)
	rec.Playbook, rec.PlaybookCredential, rec.BoardSidecarRequest = "", nil, ""
	return rec
}

func bsCompactionLeadRecord(root string) Record {
	return Record{Lead: true, Backend: BackendClaude, Root: root, WSKey: "bs-lead", Model: "m", Provider: "p"}
}

func bsCompactionRunner(cfg wsconfig.Options, proto *CompactionProtocol, lifecycle LifecyclePolicy) *Runner {
	return NewRunner(Options{Config: cfg, Backends: map[string]BackendRegistration{
		BackendClaude: {NativeCompaction: proto, Lifecycle: lifecycle},
	}})
}

func bsCompactionConv(r *Runner, rec Record) *conv { return &conv{r: r, rec: rec} }

func bsCompactionPrivate(c *conv) *conv {
	c.boardRoute.Store(&boardRoute{})
	return c
}

func bsCompactionModes(backend, leadMode, workerMode string) [][2]string {
	return [][2]string{
		{wsconfig.ItemCompactionLeadMode + "." + backend, leadMode},
		{wsconfig.ItemCompactionWorkerMode + "." + backend, workerMode},
	}
}

func TestBoardSidecarCompactionLeadLikeAndToolSurface(t *testing.T) {
	cfg, _ := bsCompactionConfig(t)
	r := NewRunner(Options{Config: cfg, Backends: BuiltinBackendRegistrations()})
	lead := bsCompactionConv(r, bsCompactionLeadRecord(cfg.RepoRoot))
	sidecar := bsCompactionConv(r, bsCompactionSidecarRecord(t, cfg.RepoRoot))
	private := bsCompactionPrivate(bsCompactionConv(r, bsCompactionSidecarRecord(t, cfg.RepoRoot)))
	worker := bsCompactionConv(r, bsCompactionWorkerRecord(t, cfg.RepoRoot))
	for _, tc := range []struct {
		name string
		c    *conv
		want bool
	}{{"lead", lead, true}, {"public sidecar", sidecar, true}, {"private board worker", private, false}, {"ordinary worker", worker, false}} {
		if got := tc.c.leadLikeCompaction(); got != tc.want {
			t.Errorf("%s: leadLikeCompaction=%v, want %v", tc.name, got, tc.want)
		}
	}
	if sidecar.rec.Lead {
		t.Fatal("leadLikeCompaction must never flip rec.Lead for the sidecar")
	}
	if !slices.Contains(BoardSidecarWSTools, "compact") || slices.Contains(boardSidecarPrivateWSTools, "compact") ||
		len(BoardSidecarWSTools) != len(boardSidecarPrivateWSTools)+1 || BoardSidecarWSTools[len(BoardSidecarWSTools)-1] != "compact" {
		t.Fatalf("public=%v private=%v, want private six plus trailing compact", BoardSidecarWSTools, boardSidecarPrivateWSTools)
	}
	if got := childSafeWSToolsFor(Profile{WSTools: boardSidecarPrivateWSTools}); slices.Contains(got, "compact") {
		t.Fatalf("private profile approvals gained compact: %v", got)
	}
	if got := childSafeWSToolsFor(Profile{WSTools: BoardSidecarWSTools}); !slices.Equal(got, BoardSidecarWSTools) {
		t.Fatalf("public profile approvals=%v", got)
	}
}

func TestBoardSidecarCompactionThresholdsAndAdvisory(t *testing.T) {
	cfg, resolver := bsCompactionConfig(t)
	bsCompactionSet(t, resolver,
		[2]string{"compaction.lead_advisory." + BackendClaude, "111k"},
		[2]string{"compaction.lead_hard." + BackendClaude, "222k"},
		[2]string{"compaction.worker_advisory." + BackendClaude, "333k"},
		[2]string{"compaction.worker_hard." + BackendClaude, "444k"},
		[2]string{"claude.compaction_advisory_enabled", "false"},
	)
	proto := &CompactionProtocol{LeadCommand: true, WorkerCommand: true, Lifecycle: true, AdvisoryEnabled: "claude.compaction_advisory_enabled"}
	r := bsCompactionRunner(cfg, proto, LifecyclePolicy{})
	for _, tc := range []struct {
		name            string
		make            func() *conv
		advisory, hard  float64
		advisoryEnabled bool
	}{
		{"public sidecar uses lead thresholds and honors advisory opt-out", func() *conv {
			return bsCompactionConv(r, bsCompactionSidecarRecord(t, cfg.RepoRoot))
		}, 111_000, 222_000, false},
		{"lead", func() *conv { return bsCompactionConv(r, bsCompactionLeadRecord(cfg.RepoRoot)) }, 111_000, 222_000, false},
		{"ordinary worker keeps worker thresholds and ignores opt-out", func() *conv {
			return bsCompactionConv(r, bsCompactionWorkerRecord(t, cfg.RepoRoot))
		}, 333_000, 444_000, true},
		{"private board worker keeps worker thresholds", func() *conv {
			return bsCompactionPrivate(bsCompactionConv(r, bsCompactionSidecarRecord(t, cfg.RepoRoot)))
		}, 333_000, 444_000, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.make()
			c.loadCompaction()
			if got := c.compactAdvisory.Point(0); got != tc.advisory {
				t.Fatalf("advisory point=%v, want %v (%+v)", got, tc.advisory, c.compactAdvisory)
			}
			if got := c.compactHard.Point(0); got != tc.hard {
				t.Fatalf("hard point=%v, want %v (%+v)", got, tc.hard, c.compactHard)
			}
			if c.compactAdvisoryEnabled != tc.advisoryEnabled {
				t.Fatalf("advisoryEnabled=%v, want %v", c.compactAdvisoryEnabled, tc.advisoryEnabled)
			}
		})
	}
}

func TestBoardSidecarCompactionModeSelectionDivergent(t *testing.T) {
	cfg, resolver := bsCompactionConfig(t)
	r := bsCompactionRunner(cfg, &CompactionProtocol{LeadCommand: true, WorkerCommand: true, Lifecycle: true}, LifecyclePolicy{})
	roles := func() map[string]*conv {
		return map[string]*conv{
			"sidecar": bsCompactionConv(r, bsCompactionSidecarRecord(t, cfg.RepoRoot)),
			"private": bsCompactionPrivate(bsCompactionConv(r, bsCompactionSidecarRecord(t, cfg.RepoRoot))),
			"worker":  bsCompactionConv(r, bsCompactionWorkerRecord(t, cfg.RepoRoot)),
			"lead":    bsCompactionConv(r, bsCompactionLeadRecord(cfg.RepoRoot)),
		}
	}
	for _, tc := range []struct {
		name                     string
		leadMode, workerMode     string
		sidecarLead, sidecarWork bool
		sidecarAccepts           bool
		workerWork, workerAccept bool
	}{
		{"lead native, worker ws", wsconfig.CompactionModeNative, wsconfig.CompactionModeWS, false, false, false, true, true},
		{"lead ws, worker native", wsconfig.CompactionModeWS, wsconfig.CompactionModeNative, true, false, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bsCompactionSet(t, resolver, bsCompactionModes(BackendClaude, tc.leadMode, tc.workerMode)...)
			cs := roles()
			sidecar := cs["sidecar"]
			if got := sidecar.wsManagedLeadCompaction(); got != tc.sidecarLead {
				t.Errorf("sidecar wsManagedLead=%v, want %v", got, tc.sidecarLead)
			}
			if got := sidecar.wsManagedWorkerCompaction(); got != tc.sidecarWork {
				t.Errorf("sidecar wsManagedWorker=%v, want %v", got, tc.sidecarWork)
			}
			if got := sidecar.workerAcceptsCompactionSummary(); got != tc.sidecarAccepts {
				t.Errorf("sidecar acceptsSummary=%v, want %v", got, tc.sidecarAccepts)
			}
			if sidecar.wsManagedCompaction() != (tc.sidecarLead || tc.sidecarWork) {
				t.Errorf("sidecar wsManagedCompaction=%v", sidecar.wsManagedCompaction())
			}
			worker := cs["worker"]
			if got := worker.wsManagedWorkerCompaction(); got != tc.workerWork {
				t.Errorf("ordinary worker wsManagedWorker=%v, want %v (unaffected by lead mode)", got, tc.workerWork)
			}
			if got := worker.workerAcceptsCompactionSummary(); got != tc.workerAccept {
				t.Errorf("ordinary worker acceptsSummary=%v, want %v", got, tc.workerAccept)
			}
			private := cs["private"]
			if private.wsManagedLeadCompaction() || private.wsManagedWorkerCompaction() != tc.workerWork ||
				private.workerAcceptsCompactionSummary() != tc.workerAccept {
				t.Errorf("private board worker must follow worker mode: leadManaged=%v workerManaged=%v accepts=%v",
					private.wsManagedLeadCompaction(), private.wsManagedWorkerCompaction(), private.workerAcceptsCompactionSummary())
			}
			lead := cs["lead"]
			if lead.wsManagedLeadCompaction() != tc.sidecarLead || lead.wsManagedWorkerCompaction() {
				t.Errorf("lead wsManagedLead=%v worker=%v, want %v/false", lead.wsManagedLeadCompaction(), lead.wsManagedWorkerCompaction(), tc.sidecarLead)
			}
		})
	}
}

func TestBoardSidecarCompactionPiConfiguredAndEffectiveModes(t *testing.T) {
	cfg, resolver := bsCompactionConfig(t)
	r := NewRunner(Options{Config: cfg, Backends: BuiltinBackendRegistrations()})
	sidecarRec := func() Record {
		rec := bsCompactionSidecarRecord(t, cfg.RepoRoot)
		rec.Backend = BackendPiRPC
		return rec
	}
	workerRec := func() Record {
		rec := bsCompactionWorkerRecord(t, cfg.RepoRoot)
		rec.Backend = BackendPiRPC
		return rec
	}
	for _, tc := range []struct {
		name           string
		leadMode       string
		workerMode     string
		sidecarManaged bool
		workerManaged  bool
	}{
		{"lead ws, worker native", wsconfig.CompactionModeWS, wsconfig.CompactionModeNative, true, false},
		{"lead native, worker ws", wsconfig.CompactionModeNative, wsconfig.CompactionModeWS, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bsCompactionSet(t, resolver, bsCompactionModes(BackendPiRPC, tc.leadMode, tc.workerMode)...)
			sidecar := bsCompactionConv(r, sidecarRec())
			if got := sidecar.configuredPiCompaction(); got != tc.sidecarManaged {
				t.Errorf("sidecar configuredPiCompaction=%v, want lead-mode parity %v", got, tc.sidecarManaged)
			}
			private := bsCompactionPrivate(bsCompactionConv(r, sidecarRec()))
			if got := private.configuredPiCompaction(); got != tc.workerManaged {
				t.Errorf("private configuredPiCompaction=%v, want worker-mode %v", got, tc.workerManaged)
			}
			worker := bsCompactionConv(r, workerRec())
			if got := worker.configuredPiCompaction(); got != tc.workerManaged {
				t.Errorf("ordinary worker configuredPiCompaction=%v, want %v", got, tc.workerManaged)
			}
		})
	}
	// Effective mode contract: Pi's live acknowledged policy overrides the
	// configured mode, and summary admission follows the effective lead mode.
	bsCompactionSet(t, resolver, bsCompactionModes(BackendPiRPC, wsconfig.CompactionModeNative, wsconfig.CompactionModeNative)...)
	live := bsCompactionConv(r, sidecarRec())
	proc := &pirpcProcess{}
	proc.policy.managed.Store(true)
	live.proc = proc
	if got := live.leadCompactionMode(live.record()); got != wsconfig.CompactionModeWS {
		t.Fatalf("live managed Pi lead mode=%q, want ws", got)
	}
	if !live.wsManagedLeadCompaction() || !live.workerAcceptsCompactionSummary() {
		t.Fatal("live managed Pi sidecar must rotate and accept summaries even with native config")
	}
	if live.configuredPiCompaction() {
		t.Fatal("configuredPiCompaction must still target the configured lead mode (native)")
	}
	bsCompactionSet(t, resolver, bsCompactionModes(BackendPiRPC, wsconfig.CompactionModeWS, wsconfig.CompactionModeWS)...)
	live2 := bsCompactionConv(r, sidecarRec())
	live2.proc = &pirpcProcess{} // live policy: native
	if got := live2.leadCompactionMode(live2.record()); got != wsconfig.CompactionModeNative {
		t.Fatalf("live native Pi lead mode=%q, want native", got)
	}
	if live2.wsManagedLeadCompaction() || live2.workerAcceptsCompactionSummary() {
		t.Fatal("live native Pi sidecar must not rotate or accept summaries even with ws config")
	}
	if !live2.configuredPiCompaction() {
		t.Fatal("configuredPiCompaction must target configured lead mode (ws) for launch sync")
	}
}

func TestBoardSidecarCompactionNativeLeadCommandGate(t *testing.T) {
	cfg, resolver := bsCompactionConfig(t)
	bsCompactionSet(t, resolver, bsCompactionModes(BackendClaude, wsconfig.CompactionModeNative, wsconfig.CompactionModeNative)...)
	for _, tc := range []struct {
		name                         string
		leadCommand, workerCommand   bool
		sidecarWhy, workerWhyIsEmpty bool
	}{
		{"lead command only", true, false, true, false},
		{"worker command only", false, true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proto := &CompactionProtocol{LeadCommand: tc.leadCommand, WorkerCommand: tc.workerCommand, Lifecycle: true}
			r := bsCompactionRunner(cfg, proto, LifecyclePolicy{})
			sidecar := bsCompactionConv(r, bsCompactionSidecarRecord(t, cfg.RepoRoot))
			if why := sidecar.compactUnsupported(); (why == "") != tc.sidecarWhy {
				t.Fatalf("sidecar compactUnsupported=%q, want supported=%v", why, tc.sidecarWhy)
			}
			worker := bsCompactionConv(r, bsCompactionWorkerRecord(t, cfg.RepoRoot))
			if why := worker.compactUnsupported(); (why == "") != tc.workerWhyIsEmpty {
				t.Fatalf("ordinary worker compactUnsupported=%q, want supported=%v", why, tc.workerWhyIsEmpty)
			}
			private := bsCompactionPrivate(bsCompactionConv(r, bsCompactionSidecarRecord(t, cfg.RepoRoot)))
			if why := private.compactUnsupported(); (why == "") != tc.workerWhyIsEmpty {
				t.Fatalf("private compactUnsupported=%q, want supported=%v", why, tc.workerWhyIsEmpty)
			}
		})
	}
}

func bsCompactionSteerConv(r *Runner, rec Record, proc Process) *conv {
	c := &conv{r: r, rec: rec, proc: proc, turn: true}
	c.loadCompaction()
	c.compactAdvisory = wsconfig.Threshold{Tokens: 200_000}
	c.compactHard = wsconfig.Threshold{Tokens: 300_000}
	c.compactAdvisoryEnabled = true
	return c
}

func bsCompactionObserve(c *conv, tokens int64) {
	c.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens, Window: 1_000_000}})
}

func TestBoardSidecarCompactionNoMidturnWorkerCheckpoint(t *testing.T) {
	cfg, _ := bsCompactionConfig(t)
	r := NewRunner(Options{Config: cfg, Backends: BuiltinBackendRegistrations()})

	t.Run("ordinary worker still gets checkpoint steers", func(t *testing.T) {
		p := &fakeProc{}
		c := bsCompactionSteerConv(r, bsCompactionWorkerRecord(t, cfg.RepoRoot), fakeSteerProc{p})
		bsCompactionObserve(c, 210_000)
		c.steerCompaction(true)
		if len(p.steers) != 1 || !strings.Contains(p.steers[0], "checkpoint 1/") || c.compactWorkerBand != 1 {
			t.Fatalf("worker steers=%q band=%d, want one checkpoint steer", p.steers, c.compactWorkerBand)
		}
	})
	t.Run("public sidecar gets none, including held notices", func(t *testing.T) {
		p := &fakeProc{}
		c := bsCompactionSteerConv(r, bsCompactionSidecarRecord(t, cfg.RepoRoot), replacingSteerProc{fakeSteerProc: fakeSteerProc{p}})
		bsCompactionObserve(c, 210_000)
		c.steerCompaction(true)
		c.steerCompaction(false)
		c.mcpCalls.Store(1)
		c.steerCompaction(true)
		if len(p.steers) != 0 || c.compactWorkerBand != 0 || c.compactMilestoneDeferred {
			t.Fatalf("sidecar steers=%q band=%d deferred=%v, want none/0/false", p.steers, c.compactWorkerBand, c.compactMilestoneDeferred)
		}
		c.mcpCalls.Store(0)
		c.steerDeferredMilestone()
		if len(p.steers) != 0 || c.compactWorkerBand != 0 {
			t.Fatalf("held sidecar milestone steered after release: %q band=%d", p.steers, c.compactWorkerBand)
		}
	})
	t.Run("held ordinary worker milestone still delivers after release", func(t *testing.T) {
		p := &fakeProc{}
		c := bsCompactionSteerConv(r, bsCompactionWorkerRecord(t, cfg.RepoRoot), replacingSteerProc{fakeSteerProc: fakeSteerProc{p}})
		bsCompactionObserve(c, 210_000)
		c.mcpCalls.Store(1)
		c.steerCompaction(true)
		if len(p.steers) != 0 || !c.compactMilestoneDeferred {
			t.Fatalf("held worker steers=%q deferred=%v, want deferred", p.steers, c.compactMilestoneDeferred)
		}
		c.mcpCalls.Store(0)
		c.steerDeferredMilestone()
		if len(p.steers) != 1 || !strings.Contains(p.steers[0], "checkpoint 1/") || c.compactWorkerBand != 1 || c.compactMilestoneDeferred {
			t.Fatalf("released worker steers=%q band=%d deferred=%v", p.steers, c.compactWorkerBand, c.compactMilestoneDeferred)
		}
	})
}

func TestBoardSidecarCompactionStandaloneNudgeAndStateInstruction(t *testing.T) {
	cfg, resolver := bsCompactionConfig(t)
	bsCompactionSet(t, resolver, bsCompactionModes(BackendClaude, wsconfig.CompactionModeWS, wsconfig.CompactionModeNative)...)
	r := bsCompactionRunner(cfg, &CompactionProtocol{LeadCommand: true, WorkerCommand: true, Lifecycle: true}, LifecyclePolicy{})
	makeConv := func(rec Record, perm PermissionLevel) *conv {
		c := bsCompactionConv(r, rec)
		c.loadCompaction()
		c.compactAdvisory = wsconfig.Threshold{Tokens: 200_000}
		c.compactHard = wsconfig.Threshold{Tokens: 300_000}
		c.compactAdvisoryEnabled = true
		c.compactTokens, c.compactWindow = 210_000, 1_000_000
		c.workerPermissionLevel = perm
		return c
	}

	// Band stays 0 for the sidecar (previous test), so the settle-time nudge
	// stages cleanly as a standalone turn with the exact lead action clause.
	sidecar := makeConv(bsCompactionSidecarRecord(t, cfg.RepoRoot), PermissionReadOnly)
	if got := sidecar.compactionStateInstruction(); got != "Put the state needed to resume in your report." {
		t.Fatalf("read-only sidecar state instruction=%q, want worker report branch", got)
	}
	sidecar.stageCompactionNudge(300_000)
	if !strings.Contains(sidecar.compactNudge.text, "advisory point 200000 tokens") ||
		!strings.HasSuffix(sidecar.compactNudge.text, "Call ws/compact at a safe boundary.") ||
		strings.Contains(sidecar.compactNudge.text, "agenda") || strings.Contains(sidecar.compactNudge.text, "No summary prose") {
		t.Fatalf("sidecar nudge=%q, want lead action clause only", sidecar.compactNudge.text)
	}
	if !sidecar.compactNudge.standalone || sidecar.compactWorkerBand != 0 {
		t.Fatalf("sidecar nudge must be standalone with band 0: %+v", sidecar.compactNudge)
	}

	writable := makeConv(bsCompactionSidecarRecord(t, cfg.RepoRoot), PermissionWorkdirWrite)
	if got := writable.compactionStateInstruction(); got != "Call ws/compact now." {
		t.Fatalf("writable sidecar state instruction=%q, want supported branch", got)
	}

	for _, tc := range []struct {
		name string
		c    *conv
	}{
		{"ordinary worker", makeConv(bsCompactionWorkerRecord(t, cfg.RepoRoot), PermissionReadOnly)},
		{"private board worker", bsCompactionPrivate(makeConv(bsCompactionSidecarRecord(t, cfg.RepoRoot), PermissionReadOnly))},
	} {
		tc.c.stageCompactionNudge(300_000)
		if !strings.HasSuffix(tc.c.compactNudge.text, "Call ws/compact at a safe boundary. No summary prose is requested.") {
			t.Errorf("%s nudge=%q, want worker action clause", tc.name, tc.c.compactNudge.text)
		}
	}
}

func TestBoardSidecarCompactionHardSteerTextEvenWithoutWorkerSteer(t *testing.T) {
	cfg, _ := bsCompactionConfig(t)
	reg := BuiltinBackendRegistrations()[BackendClaude]
	reg.Lifecycle.NoWorkerCompactionSteer = true
	r := NewRunner(Options{Config: cfg, Backends: map[string]BackendRegistration{BackendClaude: reg}})
	makeConv := func(rec Record, proc Process) (*conv, *fakeProc) {
		p := proc.(*fakeProc)
		c := bsCompactionSteerConv(r, rec, fakeSteerProc{p})
		c.workerPermissionLevel = PermissionReadOnly
		bsCompactionObserve(c, 315_000)
		return c, p
	}

	sidecar, sp := makeConv(bsCompactionSidecarRecord(t, cfg.RepoRoot), &fakeProc{})
	sidecar.steerCompaction(false)
	if len(sp.steers) != 1 {
		t.Fatalf("sidecar hard steers=%d, want lead hard steer despite NoWorkerCompactionSteer", len(sp.steers))
	}
	text := sp.steers[0]
	for _, want := range []string{
		"has reached the hard point of 300k",
		"STOP starting any new reads, edits, or other tool calls.",
		"Put the state needed to resume in your report.",
		"End your turn immediately",
		"120%",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("sidecar hard steer missing %q: %q", want, text)
		}
	}
	if strings.Contains(text, "Hard compaction threshold reached") {
		t.Fatalf("sidecar got worker hard-steer text: %q", text)
	}

	worker, wp := makeConv(bsCompactionWorkerRecord(t, cfg.RepoRoot), &fakeProc{})
	worker.steerCompaction(false)
	if len(wp.steers) != 0 || worker.compactHardSteered {
		t.Fatalf("ordinary worker steered on a NoWorkerCompactionSteer backend: %q", wp.steers)
	}
	private, pp := makeConv(bsCompactionSidecarRecord(t, cfg.RepoRoot), &fakeProc{})
	bsCompactionPrivate(private)
	private.steerCompaction(false)
	if len(pp.steers) != 0 {
		t.Fatalf("private board worker steered on a NoWorkerCompactionSteer backend: %q", pp.steers)
	}
}

func TestBoardSidecarCompactionHardEscalationDeliveredAndUndelivered(t *testing.T) {
	cfg, _ := bsCompactionConfig(t)
	reg := BuiltinBackendRegistrations()[BackendClaude]
	reg.Lifecycle.NoWorkerCompactionSteer = true
	r := NewRunner(Options{Config: cfg, Backends: map[string]BackendRegistration{BackendClaude: reg}})
	makeConv := func(tokens float64, steered bool) (*conv, *fakeProc) {
		p := &fakeProc{}
		c := &conv{r: r, rec: bsCompactionSidecarRecord(t, cfg.RepoRoot), proc: fakeSteerProc{p}, turn: true}
		c.loadCompaction()
		c.compactHard = wsconfig.Threshold{Tokens: 100_000}
		c.compactTokens, c.compactWindow, c.compactUsageFresh = tokens, 1_000_000, true
		c.compactHardSteered = steered
		return c, p
	}

	t.Run("delivered steer escalates after two model steps below 120%", func(t *testing.T) {
		c, p := makeConv(110_000, true)
		c.compactHardStepPending = true
		c.escalateHardOverflow()
		if p.interrupts != 0 || c.compactHardBoundaries != 1 {
			t.Fatalf("after step 1: interrupts=%d boundaries=%d, want 0/1", p.interrupts, c.compactHardBoundaries)
		}
		c.compactHardStepPending = true
		c.escalateHardOverflow()
		if p.interrupts != 1 || !c.compactHardInterrupt {
			t.Fatalf("after step 2: interrupts=%d hardInterrupt=%v, want forced escalation", p.interrupts, c.compactHardInterrupt)
		}
	})
	t.Run("delivered steer escalates at 120%", func(t *testing.T) {
		c, p := makeConv(120_000, true)
		c.escalateHardOverflow()
		if p.interrupts != 1 || !c.compactHardInterrupt {
			t.Fatalf("interrupts=%d hardInterrupt=%v, want escalation at 120%%", p.interrupts, c.compactHardInterrupt)
		}
	})
	t.Run("undelivered steer keeps the 120%-only fallback (6278)", func(t *testing.T) {
		c, p := makeConv(110_000, false)
		c.compactHardStepPending = true
		c.escalateHardOverflow()
		if p.interrupts != 0 || c.compactHardInterrupt {
			t.Fatalf("undelivered below 120%%: interrupts=%d hardInterrupt=%v, want no escalation", p.interrupts, c.compactHardInterrupt)
		}
		c2, p2 := makeConv(120_000, false)
		c2.escalateHardOverflow()
		if p2.interrupts != 1 || !c2.compactHardInterrupt {
			t.Fatalf("undelivered at 120%%: interrupts=%d hardInterrupt=%v, want fallback escalation", p2.interrupts, c2.compactHardInterrupt)
		}
	})
}

// bsCompactionRotationSidecar builds a live rotation-worker conversation and,
// when sidecar is set, rewrites its record into the public persistent board
// sidecar shape (lead parent, executor playbook, lead-scoped credential).
func bsCompactionRotationSidecar(t *testing.T, leadMode, workerMode string, sidecar bool) (*Runner, *conv) {
	t.Helper()
	r, _, c := rotationWorker(t, BackendCodex, wsconfig.CompactionModeWS)
	resolver := wsconfig.NewResolver(r.opts.Config, nil, nil, nil)
	bsCompactionSet(t, resolver, bsCompactionModes(BackendCodex, leadMode, workerMode)...)
	if sidecar {
		// isBoardSidecar compares ReplyID(SpawnerKey) with Parent.ReplyID, so
		// the credential carries the lead's raw WSKey, not its encoded reply ID.
		spawnerKey := r.conv(c.rec.Parent.ReplyID).record().WSKey
		c.do(func() {
			c.rec.Playbook = "whiteboard-executor"
			c.rec.PlaybookCredential = &PlaybookCredential{Scope: "lead", Parented: true, SpawnerKey: spawnerKey}
			c.rec.BoardSidecarRequest = "req-1"
			c.rec.CloseAfterReport = false
		})
	}
	c.do(func() { c.loadCompaction() })
	if sidecar {
		var leadLike bool
		c.do(func() { leadLike = c.leadLikeCompaction() })
		if !leadLike {
			t.Fatalf("transformed record is not a public board sidecar (playbook=%q)", c.record().Playbook)
		}
	}
	return r, c
}

func TestBoardSidecarCompactionExplicitSummaryAdmission(t *testing.T) {
	for _, tc := range []struct {
		name       string
		leadMode   string
		workerMode string
		sidecar    bool
		wantQueued bool
	}{
		{"sidecar refused when lead native and worker ws", wsconfig.CompactionModeNative, wsconfig.CompactionModeWS, true, false},
		{"sidecar admitted when lead ws and worker native", wsconfig.CompactionModeWS, wsconfig.CompactionModeNative, true, true},
		{"ordinary worker still admitted on worker ws", wsconfig.CompactionModeNative, wsconfig.CompactionModeWS, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, c := bsCompactionRotationSidecar(t, tc.leadMode, tc.workerMode, tc.sidecar)
			var accepts, leadLike bool
			c.do(func() {
				accepts = c.workerAcceptsCompactionSummary()
				leadLike = c.leadLikeCompaction()
			})
			res := r.CompactWithSummary(c.record().WSKey, "", nil, testLeadSummary())
			if !tc.wantQueued {
				if res.Status != "error" || !strings.HasPrefix(res.Reason, LeadSummaryRefusalPrefix) {
					t.Fatalf("CompactWithSummary=%+v, want summary refusal (accepts=%v leadLike=%v)", res, accepts, leadLike)
				}
				c.do(func() {
					if c.compactPending != nil {
						t.Errorf("refused summary left a pending compaction: %+v", c.compactPending)
					}
				})
				return
			}
			if res.Status != "queued" {
				t.Fatalf("CompactWithSummary=%+v, want queued (accepts=%v leadLike=%v)", res, accepts, leadLike)
			}
			// The turn is still open, so the admitted request stays pending
			// at the idle boundary with its draft attached.
			c.do(func() {
				if c.compactPending == nil || c.compactPending.lead == nil {
					t.Errorf("admitted summary is not pending with draft: %+v", c.compactPending)
				}
			})
		})
	}
}

func TestBoardSidecarCompactionNaturalEndHardResume(t *testing.T) {
	stage := func(t *testing.T, force bool) (resume, rotate, crossing bool, trigger string) {
		t.Helper()
		_, c := bsCompactionRotationSidecar(t, wsconfig.CompactionModeWS, wsconfig.CompactionModeNative, true)
		c.do(func() {
			c.compactHard = wsconfig.Threshold{Tokens: 200_000}
			c.compactTokens, c.compactWindow, c.compactUsageFresh = 300_000, 320_000, true
			c.compactHardForce = force
			c.stageHardCompaction(true, false)
			if c.compactPending != nil {
				resume, rotate, crossing, trigger = c.compactPending.resume, c.compactPending.rotate, c.compactPending.crossing, c.compactPending.triggerPath
			}
		})
		if c.record().Lead {
			t.Fatal("sidecar record must stay non-lead")
		}
		return resume, rotate, crossing, trigger
	}

	resume, rotate, crossing, trigger := stage(t, false)
	if resume || !rotate || !crossing || trigger != "auto_hard_cap" {
		t.Fatalf("natural-end hard: resume=%v rotate=%v crossing=%v trigger=%q, want worker no-resume pending", resume, rotate, crossing, trigger)
	}
	resume, rotate, crossing, trigger = stage(t, true)
	if !resume || !rotate || !crossing || trigger != "stage2_hard_cap" {
		t.Fatalf("forced hard: resume=%v rotate=%v crossing=%v trigger=%q, want resumed pending", resume, rotate, crossing, trigger)
	}
}

func TestBoardSidecarCompactionRestoreWorkerPrompt(t *testing.T) {
	cfg, _ := bsCompactionConfig(t)
	r := bsCompactionRunner(cfg, &CompactionProtocol{LeadCommand: true, WorkerCommand: true, Lifecycle: true}, LifecyclePolicy{})
	makeConv := func(systemPrompt bool) *conv {
		rec := bsCompactionSidecarRecord(t, cfg.RepoRoot)
		rec.SystemPrompt = systemPrompt
		return &conv{r: r, rec: rec}
	}

	t.Run("cached system prompt file is restored verbatim", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, systemPromptFile), []byte("executor-cached-prompt"), 0o600); err != nil {
			t.Fatal(err)
		}
		c := makeConv(true)
		c.dir = dir
		got := c.restoreInstructionsText()
		if got != "executor-cached-prompt\n" || c.systemPrompt != "executor-cached-prompt" {
			t.Fatalf("restore=%q cached=%q, want cached file restored exactly (no leadManual)", got, c.systemPrompt)
		}
	})
	t.Run("in-memory cached prompt wins without a file", func(t *testing.T) {
		c := makeConv(true)
		c.dir = t.TempDir()
		c.systemPrompt = "already-cached"
		if got := c.restoreInstructionsText(); got != "already-cached\n" {
			t.Fatalf("restore=%q, want in-memory cached prompt", got)
		}
	})
	t.Run("rotated launch reinstalls worker instructions itself", func(t *testing.T) {
		c := makeConv(true)
		c.systemPrompt = "already-cached"
		c.compactRotated = true
		if got := c.restoreInstructionsText(); got != "" {
			t.Fatalf("rotated restore=%q, want empty", got)
		}
	})
	t.Run("missing cache falls back to the worker note, never workflow_state", func(t *testing.T) {
		c := makeConv(true)
		c.dir = t.TempDir()
		if got := c.restoreInstructionsText(); got != "" {
			t.Fatalf("missing-cache restore=%q, want empty", got)
		}
		note := c.compactionFallbackRestoreNote()
		for _, banned := range []string{"workflow_state", "agenda.clear"} {
			if strings.Contains(note, banned) {
				t.Fatalf("worker fallback note mentions %q:\n%s", banned, note)
			}
		}
		for _, want := range []string{"cannot re-read its carried state", "report to your lead", "Keep using this same key."} {
			if !strings.Contains(note, want) {
				t.Fatalf("worker fallback note missing %q:\n%s", want, note)
			}
		}
	})
	t.Run("private board worker shares the worker restore branch", func(t *testing.T) {
		c := bsCompactionPrivate(makeConv(true))
		c.systemPrompt = "already-cached"
		if got := c.restoreInstructionsText(); got != "already-cached\n" {
			t.Fatalf("private restore=%q, want worker cached prompt", got)
		}
		if strings.Contains(c.compactionFallbackRestoreNote(), "workflow_state") {
			t.Fatal("private fallback note must not reference workflow_state")
		}
	})
}

// Serialized-guard regression (261220-bug-wb-sidecar-compact-tool-and-
// lead-parity-compaction × prompt-digest replacement): a held replacement
// reservation refuses self-compaction instead of queueing it, and the
// reverse admissions (reserve/continue) refuse while a standalone
// compaction nudge turn or a rotation owns the predecessor. The busy
// states below are the exact loop fields those paths publish
// (sendCompactionNudge: compactInternalTurn + beginTurn's turn; rotation:
// compacting + a queued rotate request), set and restored on the loop;
// running a real nudge/rotation needs a live harness process.
func bsReplacementAssertBusyAdmission(t *testing.T, f *boardReplacementFixture, label string) {
	t.Helper()
	if release, err := f.reserve(t, "req-"+label, nil); release != nil || err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("%s: reserve release=%v err=%v, want busy conflict", label, release != nil, err)
	}
	if err := f.r.ContinueBoardSidecar(f.caller(), f.childKey, "dispatch", replacementTurn("req-cont-"+label, nil)); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("%s: continue err=%v, want busy conflict", label, err)
	}
	var guarded bool
	f.child.do(func() { guarded = f.child.boardReplace.Load() != nil })
	if guarded {
		t.Fatalf("%s: refused admission published a replacement guard", label)
	}
}

func TestBoardSidecarCompactionReplacementRefusesSelfCompact(t *testing.T) {
	f := newBoardReplacementFixture(t, nil)
	release, err := f.reserve(t, "req-held", nil)
	if err != nil || release == nil {
		t.Fatalf("reserve idle predecessor: release=%v err=%v", release != nil, err)
	}
	defer release()
	var guarded bool
	f.child.do(func() { guarded = f.child.boardReplace.Load() != nil })
	if !guarded {
		t.Fatal("reserve did not publish the replacement guard")
	}
	// Self-compact must refuse (not queue) while the guard is held: the
	// boardReplace check in compactSession precedes the queued branch.
	if res := f.r.Compact(f.childKey, "", nil); res.Status != "error" || res.Reason != ErrConversationBusy.Error() {
		t.Fatalf("self-compact while guarded: %+v, want error/%q", res, ErrConversationBusy.Error())
	}
	var queued bool
	f.child.do(func() {
		queued = f.child.compactPending != nil || f.child.compacting || f.child.compactCommand
		guarded = f.child.boardReplace.Load() != nil
	})
	if queued {
		t.Fatal("refused self-compact queued a compaction")
	}
	if !guarded {
		t.Fatal("refused self-compact cleared the replacement guard")
	}
	release()
	f.settleChild()
	f.child.do(func() { guarded = f.child.boardReplace.Load() != nil })
	if guarded {
		t.Fatal("release left the guard published")
	}
}

func TestBoardSidecarCompactionReplacementBlockedByNudgeAndRotation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		busy    func(c *conv)
		restore func(c *conv)
	}{
		{"standalone compaction nudge turn", func(c *conv) {
			c.turn, c.compactInternalTurn = true, true
		}, func(c *conv) {
			c.turn, c.compactInternalTurn = false, false
		}},
		{"rotation", func(c *conv) {
			c.compacting = true
			c.compactPending = &compactRequest{rotate: true, triggerPath: "auto_hard_cap"}
		}, func(c *conv) {
			c.compacting, c.compactPending = false, nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBoardReplacementFixture(t, nil)
			f.child.do(func() { tc.busy(f.child) })
			defer f.child.do(func() { tc.restore(f.child) })
			var busy bool
			f.child.do(func() { busy = boardSidecarBusy(f.child, f.child.record()) })
			if !busy {
				t.Fatalf("%s: precondition boardSidecarBusy=false", tc.name)
			}
			bsReplacementAssertBusyAdmission(t, f, tc.name)
			f.child.do(func() { tc.restore(f.child) })
			f.settleChild()
			// Idle again: the same reservation now guards the predecessor.
			release, err := f.reserve(t, "req-idle", nil)
			if err != nil || release == nil {
				t.Fatalf("%s: reserve at idle: release=%v err=%v", tc.name, release != nil, err)
			}
			release()
			f.settleChild()
		})
	}
}
