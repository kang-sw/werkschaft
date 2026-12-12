package wsagent

import (
	"encoding/json"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The synthetic app-server cannot report an aggregate background count.
// Bind the same live job source the Runner consults when deciding to stop.
func TestHarnessInstructionLiveSwitch(t *testing.T) {
	h, f := newCodexLeadHarness(t)
	jobs := newFakeExecJobs()
	h.execJobs = jobs
	h.endpoint = codexSyntheticEndpoint
	h.opts.LeadManual = func(_, _, _ string) (string, error) { return "ordinary lead manual", nil }
	probe := &restoreProbe{state: "after compact"}
	h.opts.RestoreBundle = probe.render
	editInstructions(t, h.opts.Config, BackendCodex, `{"text":"level-original","models":{"synthetic-model":{"text":"level-old-model"},"synthetic-next":{"text":"level-new-model"}}}`)

	compact, restored := make(chan struct{}, 1), make(chan struct{}, 1)
	var missing atomic.Bool
	h.holders.acp = func(holder, method string, params json.RawMessage) (string, string, bool) {
		switch method {
		case "thread/compact/start":
			compact <- struct{}{}
		case "turn/start":
			if strings.Contains(string(params), "restore[after compact]") {
				select {
				case restored <- struct{}{}:
				default:
				}
			}
		case "thread/resume":
			if missing.Load() {
				return "", "", false // onInput supplies the recorded missing-thread code.
			}
		}
		result, msg, ok := f.answer(holder, method, params)
		if missing.Load() && method == "thread/start" {
			result = strings.ReplaceAll(result, "codex-s1", "fresh-native")
		}
		return result, msg, ok
	}
	h.holders.onInput = func(holder string, data []byte, _ bool) {
		var msg struct{ Method, ID string }
		if missing.Load() && json.Unmarshal(data, &msg) == nil && msg.Method == "thread/resume" {
			h.holders.out(holder, jsonLine(map[string]any{"id": msg.ID, "error": map[string]any{"code": -32600, "message": "no rollout found for thread id codex-s1"}}))
		}
	}
	settled := make(chan struct{}, 8)
	h.opts.OnLeadTurnSettled = func(_ string, snap LeadTurnSnapshot) {
		if snap.TurnReply != "" {
			settled <- struct{}{}
		}
	}
	h.start()
	id := h.lead(BackendCodex, LeadOptions{Model: "synthetic-model"}).ID
	f.replyID = id
	h.send(id, "one")
	initial := h.record(id)
	holder := initial.HolderID
	checkInstructionLaunch(t, h, id, BackendCodex, "synthetic-model", heldInstructionBody(t, h, id), "level-original", "level-old-model")
	finish := func(turn string) {
		t.Helper()
		h.holders.out(holder, codexSyntheticEnd(turn, "finished "+turn, "completed"))
		wstestutil.WaitSignal(t, "lead settled "+turn, settled)
		h.quiesce(id)
	}
	pending := func(status wsdashboard.InstructionStatus) {
		t.Helper()
		rec := h.record(id)
		want := *initial.AppliedInstructions
		want.HolderID = holder
		if rec.HolderID != holder || rec.AppliedInstructions == nil || *rec.AppliedInstructions != want {
			t.Fatalf("retained evidence = %+v under %q, want %+v", rec.AppliedInstructions, rec.HolderID, want)
		}
		checkInstructionStatus(t, h.runner, id, status)
	}

	jobs.set(id, 1)
	h.runner.ExecJobsChanged()
	next := "synthetic-next"
	if _, err := h.runner.SetSettings(id, &next, nil); err != nil {
		t.Fatal(err)
	}
	pending(wsdashboard.InstructionsPendingModel)
	finish("t1")
	h.send(id, "two")
	turns := h.holders.acpInputs(holder, "turn/start")
	if len(turns) != 2 || jsonAt(turns[1], "model") != next || strings.Contains(string(turns[1]), "level-") ||
		h.holders.opCount("spawn") != 1 || !h.runner.conv(id).ownsLiveExec() || jobs.RunningOwners()[id] != 1 {
		t.Fatalf("in-place model switch: turns %s, holders %v, jobs %v", turns, h.holders.opList(), jobs.log())
	}
	pending(wsdashboard.InstructionsPendingModel)
	jobs.set(id, 0)
	h.runner.ExecJobsChanged()
	editInstructions(t, h.opts.Config, BackendCodex, `{"text":"level-edited","models":{"synthetic-next":{"text":"level-revised-model"}}}`)
	h.runner.ReloadGlobalConfig()
	pending(wsdashboard.InstructionsPendingBoth)
	if got := h.runner.Compact(initial.WSKey, "", nil); got.Status != "queued" {
		t.Fatal(got)
	}
	finish("t2")
	wstestutil.WaitSignal(t, "native compact request", compact)
	if jsonAt(instructionRPC(t, h, holder, "thread/compact/start"), "threadId") != "codex-s1" {
		t.Fatal("compacted another thread")
	}
	h.holders.out(holder,
		`{"method":"turn/started","params":{"threadId":"codex-s1","turn":{"id":"compact"}}}`,
		`{"method":"thread/compacted","params":{"threadId":"codex-s1"}}`,
		codexSyntheticEnd("compact", "", "completed"))
	wstestutil.WaitSignal(t, "restored continuation", restored)
	finish("t3")
	pending(wsdashboard.InstructionsPendingBoth)
	h.restart()
	wstestutil.WaitSignal(t, "rejoin held lead", h.runner.rejoined)
	h.quiesce(id)
	pending(wsdashboard.InstructionsPendingBoth)
	if h.holders.opCount("spawn") != 1 || len(h.holders.acpInputs(holder, "thread/start")) != 1 || len(h.holders.acpInputs(holder, "thread/resume")) != 0 {
		t.Fatalf("compact or attach opened a thread: %v", h.holders.opList())
	}

	if _, err := h.runner.Stop(id); err != nil {
		t.Fatal(err)
	}
	h.send(id, "resume")
	holder = h.record(id).HolderID
	resume := instructionRPC(t, h, holder, "thread/resume")
	body, _ := jsonAt(resume, "developerInstructions").(string)
	if holder == initial.HolderID || jsonAt(resume, "threadId") != "codex-s1" || !strings.Contains(body, "ordinary lead manual") || strings.Contains(body, "level-") {
		t.Fatalf("retaining resume = %s", resume)
	}
	finish("t4")
	pending(wsdashboard.InstructionsPendingBoth)

	// On the next wake the native ID has expired. Only the recovery
	// thread/start may claim the edited settings.
	if _, err := h.runner.Stop(id); err != nil {
		t.Fatal(err)
	}
	missing.Store(true)
	h.send(id, "recover")
	fresh := h.record(id)
	got := heldInstructionBody(t, h, id)
	if fresh.HolderID == holder || strings.Contains(got, "level-original") || strings.Contains(got, "level-old-model") ||
		!strings.Contains(got, "ordinary lead manual") || h.holders.opCount("spawn") != 4 {
		t.Fatalf("fresh setup after recovery: %q, operations %v", got, h.holders.opList())
	}
	checkInstructionLaunch(t, h, id, BackendCodex, next, got, "level-edited", "level-revised-model")
	if turn := instructionRPC(t, h, fresh.HolderID, "turn/start"); jsonAt(turn, "threadId") != "fresh-native" || strings.Contains(string(turn), "level-") {
		t.Fatalf("recovery turn = %s", turn)
	}
}

func TestHarnessInstructionClaudeResume(t *testing.T) {
	h := newLeadHarness(t)
	h.opts.WSMCP = func(string) (MCPCommand, error) { return MCPCommand{Command: "/unused/ws-mcp"}, nil }
	editInstructions(t, h.opts.Config, BackendClaude, `{"text":"claude-level","models":{"opus":{"text":"opus-level"}}}`)
	settled := make(chan struct{}, 2)
	h.opts.OnLeadTurnSettled = func(string, LeadTurnSnapshot) { settled <- struct{}{} }
	h.start()
	id := h.lead(BackendClaude, LeadOptions{}).ID
	h.send(id, "one")
	holder := h.record(id).HolderID
	before := heldInstructionBody(t, h, id)
	checkInstructionLaunch(t, h, id, BackendClaude, "", before, "claude-level", "")
	if strings.Contains(before, "opus-level") {
		t.Fatal("unknown model received a model-specific level")
	}
	h.holders.out(holder, stateLine(HarnessRunning), initLine("native", "auto"), tasksLine(1), replyLine("u1", "started"), resultLine(), stateLine(HarnessIdle))
	wstestutil.WaitSignal(t, "first turn with running native task", settled)
	if h.state(id).BackgroundTasks != 1 {
		t.Fatal("native task did not start")
	}
	if _, err := h.runner.SetSettings(id, ptr("opus"), nil); err != nil {
		t.Fatal(err)
	}
	h.send(id, "two")
	if got := h.controls(holder); !reflect.DeepEqual(got, []any{map[string]any{"subtype": "set_model", "model": "opus"}}) ||
		h.state(id).BackgroundTasks != 1 || h.holders.opCount("spawn") != 1 || len(h.userInputs(holder)) != 2 || heldInstructionBody(t, h, id) != before {
		t.Fatalf("model switch interrupted native work or replaced the launch prompt: controls=%v, ops=%v", got, h.holders.opList())
	}
	checkInstructionStatus(t, h.runner, id, wsdashboard.InstructionsPendingModel)
	h.holders.out(holder, stateLine(HarnessRunning), tasksLine(0), replyLine("u2", "finished"), resultLine(), stateLine(HarnessIdle))
	wstestutil.WaitSignal(t, "second turn completed", settled)
	if _, err := h.runner.Stop(id); err != nil {
		t.Fatal(err)
	}
	h.send(id, "three")
	resumed := h.record(id).HolderID
	if native, _ := flagValue(h.holders.spawned(resumed).Argv, "--resume"); resumed == holder || native != "native" {
		t.Fatalf("expected Claude --resume native on a new holder, got %q on %q", native, resumed)
	}
	checkInstructionLaunch(t, h, id, BackendClaude, "opus", heldInstructionBody(t, h, id), "claude-level", "opus-level")
}

func TestHarnessInstructionResumeEvidence(t *testing.T) {
	for _, scenario := range []string{"dropped", "stale holder", "remapped thread", "failed handshake"} {
		t.Run(scenario, func(t *testing.T) {
			h, f := newCodexLeadHarness(t)
			h.endpoint = codexSyntheticEndpoint
			editInstructions(t, h.opts.Config, BackendCodex, `{"disabled":true}`)
			settled := make(chan struct{}, 1)
			h.opts.OnLeadTurnSettled = func(string, LeadTurnSnapshot) { settled <- struct{}{} }
			h.start()
			id := h.lead(BackendCodex, LeadOptions{Model: "synthetic-model"}).ID
			f.replyID = id
			h.send(id, "original")
			old := h.record(id)
			checkInstructionLaunch(t, h, id, BackendCodex, "synthetic-model", heldInstructionBody(t, h, id), "", "")
			h.holders.out(old.HolderID, codexSyntheticEnd("t1", "done", "completed"))
			wstestutil.WaitSignal(t, "initial thread settled", settled)
			if scenario == "dropped" || scenario == "stale holder" {
				h.runner.Close()
				h.holders.restart()
				h.editRecord(id, func(fields map[string]any) {
					if scenario == "dropped" {
						delete(fields, "applied_instructions")
					} else {
						fields["applied_instructions"].(map[string]any)["holder_id"] = "older-process"
					}
				})
				h.start()
				wstestutil.WaitSignal(t, "reattached with older writer's record", h.runner.rejoined)
				h.quiesce(id)
				checkInstructionStatus(t, h.runner, id, wsdashboard.InstructionsUnknown)
			}
			if _, err := h.runner.Stop(id); err != nil {
				t.Fatal(err)
			}
			// Inspect the actual pre-handshake record written by Spawned.
			// Even a trusted predecessor may only be rebound after confirmation.
			h.holders.set(func() {
				h.holders.acp = func(holder, method string, params json.RawMessage) (string, string, bool) {
					if method != "thread/resume" {
						return f.answer(holder, method, params)
					}
					if rec, err := h.readRecord(id); err != nil || rec.HolderID != holder || rec.AppliedInstructions != nil {
						t.Errorf("before resume confirmation: holder=%q evidence=%+v error=%v", rec.HolderID, rec.AppliedInstructions, err)
					}
					if scenario == "failed handshake" {
						return "", "synthetic open refused", true
					}
					result, msg, ok := f.answer(holder, method, params)
					if scenario == "remapped thread" {
						result = strings.ReplaceAll(result, "codex-s1", "unrelated-native")
					}
					return result, msg, ok
				}
			})
			h.send(id, "resume")
			rec := h.record(id)
			if rec.AppliedInstructions != nil {
				t.Fatalf("untrusted stamp carried into replacement: %+v", rec.AppliedInstructions)
			}
			if scenario == "failed handshake" {
				if rec.HolderID != "" || h.state(id).Process || !strings.Contains(h.state(id).Error, "synthetic open refused") {
					t.Fatalf("failed start retained holder %q: %+v", rec.HolderID, h.state(id))
				}
				return
			}
			if rec.HolderID == old.HolderID || jsonAt(instructionRPC(t, h, rec.HolderID, "thread/resume"), "threadId") != "codex-s1" {
				t.Fatal("expected a new holder resuming the original thread")
			}
			checkInstructionStatus(t, h.runner, id, wsdashboard.InstructionsUnknown)
		})
	}
}
