package wsagent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func TestLaunchInstructionParts(t *testing.T) {
	dir := t.TempDir()
	rec := Record{Root: dir, WSKey: "child-key", Parent: &ParentRef{ReplyID: "parent"}}
	p := Profile{Instructions: "profile.md", WSTools: []string{"git.status"}}
	if err := os.WriteFile(filepath.Join(dir, p.Instructions), []byte("profile"), 0600); err != nil {
		t.Fatal(err)
	}
	setup := instructionSetup{harnessText: "harness-α", modelText: "model-β"}
	const levels = "harness-α\n\nmodel-β"
	read := func(path string, n int, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		text := instructionsOf(t, StartSpec{Instructions: path})
		if len(text) != n || strings.Count(text, setup.harnessText) != 1 || strings.Count(text, setup.modelText) != 1 {
			t.Fatalf("got %d bytes, measured %d, expected both levels once in %q", len(text), n, text)
		}
		return text
	}
	for range 2 {
		got := read(composeInstructionsWithBytes(dir, rec, p, PermissionReadOnly, "caller", "notes", "", "", setup))
		if !strings.HasPrefix(got, "caller\n\nprofile\n\nnotes\n\n"+levels+"\n\nYour ws session key") || strings.Count(got, hostedAsyncWaitGuidance) != 1 {
			t.Fatalf("worker order or waiting guidance changed: %q", got)
		}
	}
	for _, marker := range []bool{false, true} {
		rec.WebResearchOnly = !marker
		system := "caller"
		if marker {
			system = PlaybookWebResearchOnlyMarker + "\n" + system
		}
		got := read(composeInstructionsWithBytes(dir, rec, p, PermissionReadOnly, system, "notes", "steer", "scratch", setup, "catalog"))
		if got != system+"\n\n"+levels+"\n" {
			t.Fatalf("isolated worker (marker=%t) = %q", marker, got)
		}
	}
	rec = Record{Lead: true, WSKey: "lead-key", CompanionRole: companionRoleWork, CompanionSystemPrompt: "persona"}
	got := read(composeLeadInstructionsWithBytes(dir, rec, "manual text", "", false, "scratch", setup))
	if !strings.Contains(got, "persona") || !strings.HasSuffix(got, "manual text\n\nscratch\n\n"+levels+"\n") {
		t.Fatalf("companion work = %q", got)
	}
	rec.CompanionRole = companionRoleBody
	got = read(composeCompanionInstructionsWithBytes(dir, rec, setup))
	if !strings.HasSuffix(got, "\n\npersona\n\n"+levels+"\n") || strings.Contains(got, "workflow_manual") {
		t.Fatalf("companion body = %q", got)
	}
}

func TestLaunchInstructionRoutedWorker(t *testing.T) {
	h, _ := agentHarness(t, func(o *Options) {
		setTierAliases(t, o.Config, "quick=claude.small")
		editInstructions(t, o.Config, BackendClaude, `{"text":"baseline","models":{"quick":{"text":"wrong-alias"},"claude-small":{"text":"resolved-model"}}}`)
	})
	id, p := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "run", Tier: "quick", Authority: "read-only", SystemPrompt: "caller only"})
	rec := h.record(id)
	spec := h.backend.start(0)
	got := instructionsOf(t, spec)
	if !strings.Contains(got, "baseline\n\nresolved-model\n\nYour ws session key") || strings.Contains(got, "wrong-alias") ||
		len(got) != spec.instructionsBytes || rec.AppliedInstructions == nil || rec.AppliedInstructions.Model != "claude-small" || rec.AppliedInstructions.DaemonNonce == "" {
		t.Fatalf("routed worker %q, stamp %+v", got, rec.AppliedInstructions)
	}
	raw, err := os.ReadFile(filepath.Join(spec.Dir, systemPromptFile))
	if err != nil || string(raw) != "caller only" {
		t.Fatalf("saved system prompt = %q, %v", raw, err)
	}
	p.events <- Event{SessionID: "native"}
	p.reply("done")
	eventually(t, "worker idle", func() bool { return h.state(id).Status == StatusIdle && h.record(id).SessionID == "native" })
	editInstructions(t, h.config.Config, BackendClaude, `{"text":"changed"}`)
	h.runner.ReloadGlobalConfig()
	checkInstructionStatus(t, h.runner, id, wsdashboard.InstructionsPendingHarness)
	h.asleep(id)
	if _, err := h.runner.Deliver(id, Delivery{Text: "again"}); err != nil {
		t.Fatal(err)
	}
	h.backend.waitProc(t, 1).nextSent(t)
	spec = h.backend.start(1)
	got = instructionsOf(t, spec)
	if spec.SessionID != "native" || strings.Count(got, "changed\n\nresolved-model") != 1 || strings.Contains(got, "baseline") || len(got) != spec.instructionsBytes {
		t.Fatalf("reapplied worker = %q", got)
	}
	checkInstructionStatus(t, h.runner, id, wsdashboard.InstructionsCurrent)
}

func TestLaunchInstructionExtension(t *testing.T) {
	const name = "fixture"
	b := &switchTestBackend{emitSpawned: true}
	h := newLeadHarness(t)
	h.opts.Backends[name] = BackendRegistration{Backend: b, LeadProfile: "fixture-lead"}
	h.globalProfile("fixture-lead", `{"backend":"fixture","lead":true}`)
	h.opts.LeadManual = func(_, _, _ string) (string, error) { return "extension manual", nil }
	editInstructions(t, h.opts.Config, name, `{"text":"extension","models":{"m":{"text":"model-one"}}}`)
	h.start()
	r := h.runner
	id := h.lead(name, LeadOptions{Model: "m"}).ID
	c := r.resident(id)
	var err error
	c.do(func() { err = c.startProcess() })
	if err != nil {
		t.Fatal(err)
	}
	starts, _, _ := b.snapshot()
	spec := starts[0]
	if got := instructionsOf(t, spec); got != "extension\n\nmodel-one\n" || len(got) != spec.instructionsBytes || spec.SystemPrompt != "" || spec.Lead.Manual() != "extension manual" {
		t.Fatalf("extension instructions = %q", got)
	}
	before := h.record(id)
	if before.InjectedPromptBytes != spec.instructionsBytes || before.AppliedInstructions == nil || before.AppliedInstructions.HolderID != "holder-1" {
		t.Fatalf("initial stamp = %+v", before.AppliedInstructions)
	}
	editInstructions(t, r.opts.Config, name, `{"text":"edited"}`)
	r.ReloadGlobalConfig()
	c.do(func() {
		c.handle(Event{SessionID: "same"})
		c.stopProcess("")
		err = c.startProcess()
	})
	if err != nil {
		t.Fatal(err)
	}
	starts, _, _ = b.snapshot()
	after := h.record(id)
	if after.InjectedPromptBytes != 0 || starts[1].SessionID != "same" || starts[1].Instructions != "" || after.AppliedInstructions == nil ||
		*after.AppliedInstructions != *r.bindInstructions(before.AppliedInstructions, "holder-2") {
		t.Fatalf("retained resume file %q stamp %+v", starts[1].Instructions, after.AppliedInstructions)
	}
	checkInstructionStatus(t, r, id, wsdashboard.InstructionsPendingHarness)
	c.do(func() { c.handle(Event{SessionID: "other"}) })
	checkInstructionStatus(t, r, id, wsdashboard.InstructionsUnknown)
	b.mu.Lock()
	b.failStartAt = 3
	b.mu.Unlock()
	c.do(func() {
		c.stopProcess("")
		c.update(func(rec *Record) { rec.SessionID = "" })
		err = c.startProcess()
	})
	if failed := h.record(id); err == nil || failed.HolderID != "" || failed.AppliedInstructions != nil {
		t.Fatalf("failed fresh start after Spawned: %v, holder %q, stamp %+v", err, failed.HolderID, failed.AppliedInstructions)
	}
}

func TestLaunchInstructionResumePolicy(t *testing.T) {
	cfg := instructionTestConfig(t)
	regs := BuiltinBackendRegistrations()
	regs[instructionTestHarness] = BackendRegistration{}
	r := NewRunner(Options{Config: cfg, Backends: regs})
	t.Cleanup(r.Close)
	for _, name := range []string{BackendClaude, BackendAgy, BackendPiRPC, BackendWerk, BackendCodex, instructionTestHarness} {
		rec := Record{Backend: name, Model: "new", SessionID: "native"}
		c := &conv{r: r, rec: rec}
		setup := c.launchInstructions(rec)
		want := name != BackendCodex && name != BackendAgy && name != instructionTestHarness
		if (setup.stamp != nil) != want {
			t.Errorf("%s ID resume stamp = %+v", name, setup.stamp)
		}
		rec.SessionID, rec.SessionFile = "", "session.jsonl"
		if got := c.launchInstructions(rec); (got.stamp != nil) != (name != instructionTestHarness) {
			t.Errorf("%s file-only stamp = %+v", name, got.stamp)
		}
	}
}

func TestLaunchInstructionRollback(t *testing.T) {
	env := newSwitchTestEnv(t, nil)
	id := env.createLead(BackendCodex, LeadOptions{}).ID
	env.sendAndSettle(id, "first", env.codex, "original")
	old := env.diskRecord(id).AppliedInstructions
	if old == nil {
		t.Fatal("missing initial setup")
	}
	editInstructions(t, env.runner.opts.Config, BackendCodex, `{"text":"pending"}`)
	env.runner.ReloadGlobalConfig()
	env.agy.mu.Lock()
	env.agy.failAuditErr = errors.New("audit failure")
	env.agy.mu.Unlock()
	if err := env.runner.SwitchHarness(context.Background(), id, HarnessSwitchSpec{Backend: BackendAgy}); err == nil {
		t.Fatal("expected failed switch")
	}
	if got := env.diskRecord(id).AppliedInstructions; got == nil || *got != *old {
		t.Fatalf("rollback = %+v, want %+v", got, old)
	}
	env.sendAndSettle(id, "resume", env.codex, "original")
	checkInstructionStatus(t, env.runner, id, wsdashboard.InstructionsPendingHarness)
}

func TestLaunchInstructionContinuity(t *testing.T) {
	r := newInstructionRunner(t, instructionTestConfig(t))
	old := r.bindInstructions(r.instructionSetup(BackendCodex, "old").stamp, "previous")
	for _, tc := range []struct {
		name, holder, requested, opened string
		stamp                           *AppliedInstructions
		drop, known                     bool
	}{
		{"same", "previous", "native", "native", old, false, true},
		{"returned remap", "previous", "native", "changed", old, false, false},
		{"no returned id", "previous", "native", "", old, false, false},
		{"requested remap", "previous", "changed", "changed", old, false, false},
		{"older daemon", "different", "native", "native", old, false, false},
		{"dropped", "previous", "native", "native", old, true, false},
		{"missing", "previous", "native", "native", nil, false, false},
		{"wrong nonce", "", "native", "native", &AppliedInstructions{Harness: BackendCodex, DaemonNonce: "foreign", HarnessHash: old.HarnessHash, ModelHash: old.ModelHash}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &conv{r: r, deferRecordPersist: true, rec: Record{Backend: BackendCodex, HolderID: tc.holder, Model: "new", SessionID: "native", AppliedInstructions: tc.stamp}}
			c.rememberInstructions(c.rec)
			c.rec.HolderID = ""
			c.rec.SessionID = tc.requested
			if tc.drop {
				c.rec.AppliedInstructions = nil
			}
			setup := c.launchInstructions(c.rec)
			if setup.harnessText != "" || setup.modelText != "" {
				t.Fatal("retaining resume included new parts")
			}
			c.publishLaunch(false, &codexProcess{m: newCodexMapper(tc.opened)}, setup, func() {}, func(rec *Record) { rec.HolderID = "next" })
			got := r.trustedInstructions(c.rec)
			if (got != nil) != tc.known || got != nil && *got != *r.bindInstructions(old, "next") {
				t.Fatalf("resume evidence = %+v", got)
			}
		})
	}
}
