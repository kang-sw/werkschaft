package wsagent

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestWorkerCompactionModeResolution(t *testing.T) {
	cfg := wsconfig.Options{CacheHome: t.TempDir(), ConfigHome: t.TempDir(), RepoRoot: t.TempDir()}
	r := NewRunner(Options{Config: cfg, Backends: BuiltinBackendRegistrations()})
	c := &conv{r: r, rec: Record{Root: cfg.RepoRoot, WSKey: "key", Backend: BackendClaude}}

	NotifyCompactionConfigChanged()
	if got := c.workerCompactionMode(c.record()); got != wsconfig.CompactionModeWS {
		t.Fatalf("default worker mode = %q, want ws", got)
	}
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemCompactionWorkerMode+"."+BackendClaude, wsconfig.CompactionModeNative, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
	if got := c.workerCompactionMode(c.record()); got != wsconfig.CompactionModeNative {
		t.Fatalf("per-harness native override = %q, want native", got)
	}
	// The lead key is independent.
	if got := c.leadCompactionMode(c.record()); got != wsconfig.CompactionModeWS {
		t.Fatalf("lead mode leaked from worker override: %q", got)
	}
	// A different harness keeps the default.
	other := &conv{r: r, rec: Record{Root: cfg.RepoRoot, WSKey: "key2", Backend: BackendCodex}}
	if got := other.workerCompactionMode(other.record()); got != wsconfig.CompactionModeWS {
		t.Fatalf("codex worker mode = %q, want ws", got)
	}
}

func TestWerkWorkerCompactionFixedWS(t *testing.T) {
	t.Parallel()
	if !WorkerCompactionWSOnly(BackendWerk) {
		t.Fatal("werk must force ws worker compaction")
	}
	if WorkerCompactionWSOnly(BackendClaude) {
		t.Fatal("claude must not be ws-only")
	}
	if got := EffectiveWorkerCompactionMode(BackendWerk, wsconfig.CompactionModeNative); got != wsconfig.CompactionModeWS {
		t.Fatalf("werk native = %q, want ws", got)
	}
	if got := EffectiveWorkerCompactionMode(BackendClaude, wsconfig.CompactionModeNative); got != wsconfig.CompactionModeNative {
		t.Fatalf("claude native = %q", got)
	}
	if got := EffectiveWorkerCompactionMode(BackendClaude, "bogus"); got != wsconfig.CompactionModeWS {
		t.Fatalf("invalid raw falls back to default ws, got %q", got)
	}
}

func TestEmptyWorkerSummaryShape(t *testing.T) {
	t.Parallel()
	s := emptyWorkerSummary()
	if s == nil || len(s.Prose) == 0 || len(s.Paths) != 0 {
		t.Fatalf("empty worker summary = %+v", s)
	}
}

// wsWorkerHarness runs a claude worker under compaction.worker_mode=ws.
func wsWorkerHarness(t *testing.T) (*leadHarness, string, string) {
	t.Helper()
	return wsWorkerHarnessWith(t, nil)
}

// wsWorkerHarnessWith is wsWorkerHarness with an optional tweak of the claude
// registration, e.g. to give the worker a steer-capable lifecycle.
func wsWorkerHarnessWith(t *testing.T, tweak func(*BackendRegistration)) (*leadHarness, string, string) {
	t.Helper()
	h := newLeadHarness(t)
	reg := h.opts.Backends[BackendClaude]
	reg.Catalog = ClaudeCatalog()
	if tweak != nil {
		tweak(&reg)
	}
	h.opts.Backends[BackendClaude] = reg
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	for _, kv := range [][2]string{{wsconfig.ItemCompactionWorkerMode, wsconfig.CompactionModeWS}, {"compaction.worker_advisory", "50%|160k"}, {"compaction.worker_hard", "80%|200k"}} {
		if err := resolver.Set(kv[0], kv[1], wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
	}
	NotifyCompactionConfigChanged()
	h.start()
	h.globalProfile("compact-worker", `{"backend":"claude"}`)
	h.holders.setControl("get_context_usage", "", `{"totalTokens":4193,"maxTokens":320000,"rawMaxTokens":320000,"autocompactSource":"env"}`)
	worker, err := h.runner.Spawn(SpawnSpec{Profile: "compact-worker", Root: h.root, Prompt: "initial"})
	if err != nil {
		t.Fatal(err)
	}
	holder := h.holder(worker.ID)
	eventually(t, "initial turn dispatched", func() bool { return len(h.userInputs(holder)) == 1 })
	return h, worker.ID, holder
}

func noNativeWorkerCompaction(reg *BackendRegistration) {
	reg.NativeCompaction = &CompactionProtocol{LeadCommand: true, WorkerCommand: false, Lifecycle: true, PromptPersists: true}
}

func TestWSModeWorkerDirectCompactRotatesWithoutSummary(t *testing.T) {
	h, id, holder := wsWorkerHarnessWith(t, noNativeWorkerCompaction)
	key := h.record(id).WSKey
	// Queued mid-turn like the native worker path: it runs at the idle boundary.
	if res := h.runner.Compact(key, "", nil); res.Status != "queued" {
		t.Fatalf("Compact() = %+v, want queued", res)
	}
	h.holders.out(holder, resultLine())
	eventually(t, "worker holder rotated", func() bool {
		rec, err := h.readRecord(id)
		return err == nil && rec.HolderID != "" && rec.HolderID != holder
	})
	if slices.Contains(h.userInputs(holder), "/compact") {
		t.Fatal("worker without native compaction support must bypass /compact")
	}
	next := h.holder(id)
	eventually(t, "continuation with checkpoint", func() bool {
		in := h.userInputs(next)
		return len(in) >= 1 && strings.Contains(in[0], "<compaction-checkpoint") && strings.Contains(in[0], "Continue the work that was pending.")
	})
	if rec := h.record(id); rec.WSKey != key {
		t.Fatalf("ws key drifted: %q -> %q", key, rec.WSKey)
	}
}

func TestWSModeWorkerHardCompactionRotates(t *testing.T) {
	h, id, holder := wsWorkerHarnessWith(t, noNativeWorkerCompaction)
	h.holders.out(holder, `{"type":"system","subtype":"init","session_id":"worker","model":"claude-opus-5-5","permissionMode":"dontAsk","claude_code_version":"2.1.332","slash_commands":["clear","compact","context"]}`)
	h.holders.out(holder, string(usageLine(342_724, "")))
	h.holders.out(holder, resultLine())
	eventually(t, "hard crossing rotates worker without /compact", func() bool {
		rec, err := h.readRecord(id)
		return err == nil && rec.HolderID != "" && rec.HolderID != holder
	})
	if slices.Contains(h.userInputs(holder), "/compact") {
		t.Fatal("worker without native compaction support must bypass /compact")
	}
	for _, in := range h.userInputs(holder) {
		if strings.Contains(in, "summary containing all seven string fields") {
			t.Fatalf("worker got a Stage 1 prose prompt: %q", in)
		}
	}
}

func TestWSModeWorkerCheckpointPreservesTaskAcrossMultipleRotations(t *testing.T) {
	h := newLeadHarness(t)
	reg := h.opts.Backends[BackendClaude]
	reg.Catalog = ClaudeCatalog()
	noNativeWorkerCompaction(&reg)
	h.opts.Backends[BackendClaude] = reg
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	for _, kv := range [][2]string{{wsconfig.ItemCompactionWorkerMode, wsconfig.CompactionModeWS}, {"compaction.worker_advisory", "50%|160k"}, {"compaction.worker_hard", "80%|200k"}} {
		if err := resolver.Set(kv[0], kv[1], wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
	}
	NotifyCompactionConfigChanged()
	h.start()
	h.globalProfile("compact-worker", `{"backend":"claude"}`)
	h.holders.setControl("get_context_usage", "", `{"totalTokens":4193,"maxTokens":320000,"rawMaxTokens":320000,"autocompactSource":"env"}`)

	const origPrompt = "Implement 261127-bug-worker-task-anchor and verify all tests."
	const followUp = "Narrow scope to internal/wsagent only."
	worker, err := h.runner.Spawn(SpawnSpec{Profile: "compact-worker", Root: h.root, Prompt: origPrompt})
	if err != nil {
		t.Fatal(err)
	}
	id := worker.ID
	key := h.record(id).WSKey
	holder1 := h.holder(id)
	eventually(t, "initial turn dispatched", func() bool { return len(h.userInputs(holder1)) == 1 })
	h.holders.out(holder1, resultLine())

	// Send a follow-up parent instruction so LatestInstruction is also recorded.
	if _, err := h.runner.Send(id, followUp); err != nil {
		t.Fatal(err)
	}
	eventually(t, "follow-up dispatched", func() bool { return len(h.userInputs(holder1)) == 2 })

	// Compaction #1
	if res := h.runner.Compact(key, "", nil); res.Status != "queued" {
		t.Fatalf("Compact #1 = %+v", res)
	}
	h.holders.out(holder1, resultLine())
	eventually(t, "rotation #1", func() bool {
		rec, err := h.readRecord(id)
		return err == nil && rec.HolderID != "" && rec.HolderID != holder1
	})
	holder2 := h.holder(id)
	eventually(t, "continuation #1 sent", func() bool { return len(h.userInputs(holder2)) >= 1 })

	// Compaction #2 (previously dropped the original prompt & follow-up from ring slice!)
	if res := h.runner.Compact(key, "", nil); res.Status != "queued" {
		t.Fatalf("Compact #2 = %+v", res)
	}
	h.holders.out(holder2, resultLine())
	eventually(t, "rotation #2", func() bool {
		rec, err := h.readRecord(id)
		return err == nil && rec.HolderID != "" && rec.HolderID != holder2
	})
	holder3 := h.holder(id)
	eventually(t, "continuation #2 sent", func() bool { return len(h.userInputs(holder3)) >= 1 })

	cp := h.userInputs(holder3)[0]
	for _, want := range []string{
		"<task>\n## Task",
		"### Original prompt\n" + origPrompt,
		"### Latest instruction\n",
		followUp,
		"- Active ticket: 261127-bug-worker-task-anchor",
	} {
		if !strings.Contains(cp, want) {
			t.Fatalf("2nd-rotation worker checkpoint missing %q:\n%s", want, cp)
		}
	}
	if strings.Contains(cp, "<worker-summary>") {
		t.Fatalf("2nd-rotation worker checkpoint should omit empty <worker-summary>:\n%s", cp)
	}
	rec, err := h.readRecord(id)
	if err != nil {
		t.Fatal(err)
	}
	if rec.InitialPrompt != origPrompt || !strings.Contains(rec.LatestInstruction, followUp) {
		t.Fatalf("persisted record task fields = (%q, %q), want (%q, containing %q)", rec.InitialPrompt, rec.LatestInstruction, origPrompt, followUp)
	}
}

func TestWSModeWorkerCompactWithSummaryAndRereads(t *testing.T) {
	h, id, holder := wsWorkerHarness(t)
	key := h.record(id).WSKey
	notePath := filepath.Join(h.root, "notes.txt")
	if err := os.WriteFile(notePath, []byte("worker carry-forward file content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	prose := make([]string, len(wscompact.ProseFields()))
	prose[3] = "Implemented worker reread carry-forward."
	prose[4] = "Run full race suite on remote host."
	summary := &wscompact.LeadSummary{
		Prose: prose,
		Paths: []string{"notes.txt"},
	}
	if res := h.runner.CompactWithSummary(key, "", nil, wscompact.DraftFromSummary(summary)); res.Status != "queued" {
		t.Fatalf("CompactWithSummary() = %+v, want queued", res)
	}
	h.holders.out(holder, resultLine())
	eventually(t, "worker rotated with explicit summary", func() bool {
		rec, err := h.readRecord(id)
		return err == nil && rec.HolderID != "" && rec.HolderID != holder
	})
	next := h.holder(id)
	eventually(t, "continuation carries worker summary and reread index", func() bool {
		in := h.userInputs(next)
		return len(in) >= 1 && strings.Contains(in[0], "<compaction-checkpoint role=\"worker\">")
	})
	cp := h.userInputs(next)[0]
	for _, want := range []string{
		"<worker-summary>",
		"Implemented worker reread carry-forward.",
		"Run full race suite on remote host.",
		"<rereads>",
		"- notes.txt (1 line)",
	} {
		if !strings.Contains(cp, want) {
			t.Fatalf("worker checkpoint missing %q:\n%s", want, cp)
		}
	}
	// Explicit summaries: no file bodies, no replayed dialog.
	for _, banned := range []string{"<file path=", "worker carry-forward file content", "<dialog>", "<failed-tools>"} {
		if strings.Contains(cp, banned) {
			t.Fatalf("worker checkpoint contains %q:\n%s", banned, cp)
		}
	}
}

func TestWSModeWorkerForcedRotationCarriesFallbackRereadsAndSummary(t *testing.T) {
	h, id, holder := wsWorkerHarnessWith(t, noNativeWorkerCompaction)
	editedPath := filepath.Join(h.root, "edited.go")
	readPath := filepath.Join(h.root, "inspected.go")
	if err := os.WriteFile(editedPath, []byte("package demo\n// edited by worker\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(readPath, []byte("package demo\n// read by worker\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := h.runner.conv(id)
	c.do(func() {
		// Record realistic file tool activity in the worker's ring prior to Stage 2 forced rotation.
		if err := wslive.AppendRing(filepath.Join(c.dir, "ring"), []wslive.RingEntry{{
			Kind: wslive.RingTools,
			Tools: &wslive.ToolSummary{
				Calls: 3,
				Batches: []wslive.ToolBatch{{
					Calls: 3,
					CallArgs: []wslive.ToolCallArgs{
						{Name: "read_file", ArgsPreview: readPath},
						{Name: "edit_file", ArgsPreview: editedPath},
						{Name: "run_command", ArgsPreview: "go test ./internal/wsagent"},
					},
				}},
			},
		}}); err != nil {
			t.Errorf("AppendRing: %v", err)
		}
		// Trigger Stage 2 forced overflow (no manual summary submitted).
		c.compactHard = wsconfig.Threshold{Tokens: 200_000}
		c.handle(hardUsage(250_000, 320_000))
	})
	bt := newBatchTracker("t")
	toolBoundary(c, &bt, "b1", 10)
	var interrupted bool
	c.do(func() {
		interrupted = c.compactHardInterrupt
		if interrupted {
			c.summaryReason = wslive.TurnAborted
			c.endTurn("", false)
			c.summaryReason = ""
		}
	})
	if !interrupted {
		t.Fatal("expected Stage 2 forced interrupt at >=120% of hard")
	}
	eventually(t, "forced worker rotation completed", func() bool {
		rec, err := h.readRecord(id)
		return err == nil && rec.HolderID != "" && rec.HolderID != holder
	})
	next := h.holder(id)
	eventually(t, "resumed worker received fallback checkpoint", func() bool {
		in := h.userInputs(next)
		return len(in) >= 1 && strings.Contains(in[0], "Continue the work that was pending.")
	})
	cp := h.userInputs(next)[0]
	for _, want := range []string{
		"<worker-summary>",
		"Edited files: edited.go",
		"Recently inspected files: inspected.go",
		"run_command go test ./internal/wsagent",
		"<rereads>",
		"- edited.go (2 lines)",
		"- inspected.go (2 lines)",
	} {
		if !strings.Contains(cp, want) {
			t.Fatalf("forced-rotation worker checkpoint missing %q:\n%s", want, cp)
		}
	}
	// Auto-extracted fallback paths are indexed, never inlined.
	for _, banned := range []string{"<file path=", "// edited by worker", "// read by worker", "<failed-tools>"} {
		if strings.Contains(cp, banned) {
			t.Fatalf("forced-rotation worker checkpoint contains %q:\n%s", banned, cp)
		}
	}
}

func TestCompactionWindowlessThresholds(t *testing.T) {
	t.Parallel()
	for _, window := range []int64{0, -1} {
		c := &conv{compactLoaded: true, compactAdvisoryEnabled: true,
			compactAdvisory: wsconfig.Threshold{Percent: 70, Tokens: 200000},
			compactHard:     wsconfig.Threshold{Percent: 80, Tokens: 500000}}
		tokens := int64(258680)
		c.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens, Window: window}})
		if !c.compactUsageFresh || c.compactWindow != 0 || c.aboveCompactHard() {
			t.Fatalf("bad observation: fresh=%v window=%v hard=%v", c.compactUsageFresh, c.compactWindow, c.aboveCompactHard())
		}
		if bands := c.workerCompactionBands(float64(window)); !slices.Equal(bands, []float64{200000, 250000, 300000, 350000, 400000, 450000}) {
			t.Fatalf("bands = %v", bands)
		}
		m1, m2, ok := c.compactMilestones(float64(window))
		if !ok || m1 != 300000 || m2 != 400000 {
			t.Fatalf("milestones = %v %v %v", m1, m2, ok)
		}
		usage := c.usageCompaction(window)
		if usage == nil || usage.Soft != 200000 || usage.Hard != 500000 {
			t.Fatalf("usage = %+v", usage)
		}
		tokens = 500000
		c.observeCompaction(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens, Window: window}})
		if !c.aboveCompactHard() {
			t.Fatal("absolute hard cap disabled")
		}
		c.compactHard = wsconfig.Threshold{Percent: 80}
		if c.aboveCompactHard() {
			t.Fatal("percent-only hard cap enabled")
		}
		if bands := c.workerCompactionBands(0); !slices.Equal(bands, []float64{200000}) {
			t.Fatalf("soft-only bands = %v", bands)
		}
		c.compactAdvisory = wsconfig.Threshold{Percent: 70}
		if c.usageCompaction(window) != nil || len(c.workerCompactionBands(0)) != 0 {
			t.Fatal("percent-only thresholds enabled")
		}
	}
}

func TestCompactionWindowlessFormatting(t *testing.T) {
	t.Parallel()
	c := &conv{r: NewRunner(Options{}), rec: Record{Lead: true}}
	c.loadCompaction()
	c.compactTokens = 210000
	c.compactHard = wsconfig.Threshold{Percent: 80}
	c.stageCompactionNudge(math.Inf(1))
	if c.compactNudge.level != 1 || !strings.Contains(c.compactNudge.text, "advisory point 200000 tokens.") || strings.Contains(c.compactNudge.text, "%") {
		t.Fatalf("nudge = %+v", c.compactNudge)
	}
	c.compactHard = wsconfig.Threshold{Tokens: 200000}
	c.compactUsageFresh = true
	c.stageHardCompaction(false, false)
	if !strings.Contains(c.compactNote, "Context usage is 210000 tokens.") || strings.Contains(c.compactNote, "%") {
		t.Fatalf("note = %q", c.compactNote)
	}
}

func TestCompactionWindowlessUsageDrop(t *testing.T) {
	t.Parallel()
	h, _ := newAgyLeadHarness(t)
	h.startAt("http://127.0.0.1:1")
	id := h.lead(BackendAgy, LeadOptions{}).ID
	c := h.runner.conv(id)
	c.doT(t, func(failf func(string, ...any)) {
		tokens := int64(100000)
		ev := wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens}}
		c.checkUsageDropCompaction(ev)
		if c.compactPrevTokens != tokens {
			failf("missing windowless baseline")
			return
		}
		tokens = 50000
		c.checkUsageDropCompaction(ev)
		if c.compactPrevTokens != tokens || !c.compactUsageFresh || c.compactTokens != 50000 || c.compactAwaitTurn {
			failf("windowless drop not detected")
		}
	})
}

func TestWorkerOversizedInlinePromptPreservedAtLaunch(t *testing.T) {
	h := newLeadHarness(t)
	h.start()
	h.globalProfile("large-inline", `{"backend":"claude"}`)
	// Larger than the former 16 KiB recovery cut, ending mid multi-byte runes.
	prompt := strings.Repeat("a", (16<<10)-1) + strings.Repeat("界", 100)
	worker, err := h.runner.Spawn(SpawnSpec{Profile: "large-inline", Root: h.root, Prompt: prompt})
	if err != nil {
		t.Fatal(err)
	}
	holder := h.holder(worker.ID)
	eventually(t, "full initial prompt dispatched", func() bool { return len(h.userInputs(holder)) == 1 })
	if got := h.userInputs(holder)[0]; got != h.envelope(prompt) {
		t.Fatalf("launch prompt changed: got %d bytes, want the enveloped %d-byte prompt", len(got), len(prompt))
	}
	// Recovery retention is lossless: the authored launch prompt is kept whole.
	if retained := h.record(worker.ID).InitialPrompt; retained != prompt {
		t.Fatalf("retained prompt changed: got %d bytes, want %d", len(retained), len(prompt))
	}
}
