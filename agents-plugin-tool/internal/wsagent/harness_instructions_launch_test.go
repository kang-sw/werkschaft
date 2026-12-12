package wsagent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Check the actual recipient and delivered text independently of the runner's
// composition and byte-counting helpers.
func checkInstructionLaunch(t *testing.T, h *leadHarness, id, backend, model, body, base, extra string) {
	t.Helper()
	rec, ok := h.runner.readAgentRecordFromStore(id, backend)
	if !ok {
		t.Fatalf("missing persisted %s record for %s", backend, id)
	}
	want := AppliedInstructions{
		Harness: backend, Model: model, HolderID: rec.HolderID,
		HarnessHash: fmt.Sprintf("%x", sha256.Sum256([]byte(base))),
		ModelHash:   fmt.Sprintf("%x", sha256.Sum256([]byte(extra))),
	}
	if backend == BackendWerk {
		want.DaemonNonce = h.runner.daemonNonce
	} else if rec.HolderID == "" {
		t.Fatalf("%s has no holder: %s", id, h.state(id).Error)
	}
	if rec.Backend != backend || rec.Model != model || rec.AppliedInstructions == nil || *rec.AppliedInstructions != want {
		t.Fatalf("%s launched %s/%s with %+v, want %+v", id, rec.Backend, rec.Model, rec.AppliedInstructions, want)
	}
	checkInstructionStatus(t, h.runner, id, wsdashboard.InstructionsCurrent)
	for _, part := range []string{base, extra} {
		if part != "" && strings.Count(body, part) != 1 {
			t.Fatalf("%s expected %q once in %q", id, part, body)
		}
	}
	if base != "" && extra != "" && !strings.Contains(body, base+"\n\n"+extra) {
		t.Fatalf("%s missing ordered instruction levels in %q", id, body)
	}
	if strings.Contains(body, "UNMATCHED") || (base != *wsconfig.DefaultHarnessInstructions(BackendCodex).Text && strings.Contains(body, *wsconfig.DefaultHarnessInstructions(BackendCodex).Text)) {
		t.Fatalf("%s received another destination's instructions: %q", id, body)
	}
}

func instructionRPC(t *testing.T, h *leadHarness, holder, method string) json.RawMessage {
	t.Helper()
	calls := h.holders.acpInputs(holder, method)
	if len(calls) != 1 || jsonAt(calls[0], "baseInstructions") != nil {
		t.Fatalf("%s expected one additive %s request, got %s", holder, method, calls)
	}
	return calls[0]
}

func heldInstructionBody(t *testing.T, h *leadHarness, id string) string {
	t.Helper()
	rec := h.record(id)
	switch rec.Backend {
	case BackendCodex:
		return jsonAt(instructionRPC(t, h, rec.HolderID, "thread/start"), "developerInstructions").(string)
	case BackendAgy:
		return jsonAt(instructionRPC(t, h, rec.HolderID, "session/new"), "_meta", "antigravity", "systemPrompt", "append").(string)
	default:
		flag := "--append-system-prompt-file"
		if rec.Backend == BackendPiRPC {
			flag = "--append-system-prompt"
		}
		path, _ := flagValue(h.holders.spawned(rec.HolderID).Argv, flag)
		return instructionsOf(t, StartSpec{Instructions: path})
	}
}

const instructionExtension = "local-fixture"

// Each adapter gets its own transport. Exercise the same Runner paths and
// assertions for both roles, including a registration outside the builtins.
func TestHarnessInstructionDestinations(t *testing.T) {
	regs := BuiltinBackendRegistrations()
	regs[instructionExtension] = BackendRegistration{}
	for name := range regs {
		t.Run(name, func(t *testing.T) {
			var h *leadHarness
			model := "synthetic-model"
			body := heldInstructionBody
			switch name {
			case BackendClaude, BackendCodex, BackendAgy:
				h, _ = workerRecoveryHarness(t, name)
				if name == BackendClaude {
					model = "claude-small"
				} else if name == BackendAgy {
					model = "gemini-3.8-flash"
				}
			case BackendPiRPC:
				model = "openai/gpt-5"
				h = newInstructionPiHarness(t)
				if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.opts.Config, "small", "", model, name, "low"); err != nil {
					t.Fatal(err)
				}
				h.startAt(codexSyntheticEndpoint)
			case BackendWerk:
				model = "vendor/some-model"
				request := make(chan struct{}, 2)
				step := func(ctx context.Context, req werk.Request) (*werk.Response, error) {
					request <- struct{}{}
					return werkMessage("done")(ctx, req)
				}
				m := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){step, step}}
				h, _, _ = werkHarness(t, m)
				body = func(t *testing.T, h *leadHarness, id string) string {
					wstestutil.WaitSignal(t, "Werk model request for "+id, request)
					m.mu.Lock()
					defer m.mu.Unlock()
					return m.reqs[len(m.reqs)-1].Instructions
				}
			case instructionExtension:
				h = newLeadHarness(t)
				b := &switchTestBackend{emitSpawned: true}
				h.opts.Backends[name] = BackendRegistration{
					Backend: b, LeadProfile: "local-lead", WorkerProfile: "local-worker", WorkerCapable: true,
					Permission: PermissionPolicy{LegacyDefault: PermissionWorkdirWrite}, PermissionLevels: LeadPermissionLevels(),
				}
				h.opts.WSMCP = func(string) (MCPCommand, error) { return MCPCommand{Command: "/unused/ws-mcp"}, nil }
				writeStructured(t, filepath.Join(h.opts.Config.ConfigHome, "config.json"), map[string]string{
					ProfilePrefix + "local-lead":   `{"backend":"local-fixture","lead":true}`,
					ProfilePrefix + "local-worker": `{"backend":"local-fixture","instructions":"profile.md","ws_tools":["git.status"]}`,
				})
				if err := os.WriteFile(filepath.Join(h.root, "profile.md"), []byte("fixture profile"), 0600); err != nil {
					t.Fatal(err)
				}
				h.opts.WorkerNotes = func(string) (string, error) { return "fixture notes", nil }
				h.start()
				body = func(t *testing.T, h *leadHarness, id string) string {
					starts, _, _ := b.snapshot()
					return instructionsOf(t, starts[len(starts)-1])
				}
			default:
				t.Fatal("add a synthetic transport for this registered backend")
			}
			const base, extra = "DESTINATION-HARNESS", "DESTINATION-MODEL"
			editInstructions(t, h.opts.Config, name, fmt.Sprintf(`{"text":%q,"models":{%q:{"text":%q},"other":{"text":"UNMATCHED-model"}}}`, base, model, extra))
			other := BackendCodex
			if name == BackendCodex {
				other = BackendClaude
			}
			editInstructions(t, h.opts.Config, other, fmt.Sprintf(`{"text":"UNMATCHED-harness","models":{%q:{"text":"UNMATCHED-same-id"}}}`, model))
			h.runner.ReloadGlobalConfig()
			lead := h.lead(name, LeadOptions{Model: model})
			h.send(lead.ID, "first")
			checkInstructionLaunch(t, h, lead.ID, name, model, body(t, h, lead.ID), base, extra)

			const caller = "fixture caller"
			var id string
			if name == instructionExtension {
				// Tier settings only support the builtins. Launch this child
				// directly through its registered profile and real parent.
				child, err := h.runner.Spawn(SpawnSpec{
					Profile: "local-worker", Root: h.root, Model: model,
					Parent:          &ParentRef{Kind: ParentLead, ReplyID: lead.ID},
					PermissionLevel: PermissionReadOnly, Prompt: "second", SystemPrompt: caller,
				})
				if err != nil {
					t.Fatal(err)
				}
				id = child.ID
			} else {
				child, err := h.runner.AgentSpawn(h.caller(lead), AgentSpawnRequest{
					Prompt: "second", Tier: name + ".small", Authority: "read-only", SystemPrompt: caller,
				})
				if err != nil {
					t.Fatal(err)
				}
				id = agentID(child.Address)
			}
			h.quiesce(id)
			got := body(t, h, id)
			checkInstructionLaunch(t, h, id, name, model, got, base, extra)
			if strings.Count(got, caller) != 1 || strings.Count(got, hostedAsyncWaitGuidance) != 1 ||
				!strings.Contains(got, extra+"\n\nYour ws session key") {
				t.Fatalf("child additions: %q", got)
			}
			raw, err := os.ReadFile(filepath.Join(wsdashboard.SessionDir(h.dir, id), systemPromptFile))
			if err != nil || string(raw) != caller {
				t.Fatalf("saved caller = %q, %v", raw, err)
			}
			if name == instructionExtension && !strings.HasPrefix(got, caller+"\n\nfixture profile\n\nfixture notes\n\n"+base) {
				t.Fatalf("extension order: %q", got)
			}
		})
	}
}

func TestHarnessInstructionSeedAndDisable(t *testing.T) {
	h, _ := workerRecoveryHarness(t, BackendCodex)
	seed := *wsconfig.DefaultHarnessInstructions(BackendCodex).Text
	if !strings.Contains(seed, "that announce completion") || !strings.Contains(seed, "resume on the completion notification") {
		t.Fatalf("missing completion scope: %q", seed)
	}
	first, _ := spawnHeldRecoveryWorker(t, h, BackendCodex, "read-only")
	checkInstructionLaunch(t, h, first, BackendCodex, "synthetic-model", heldInstructionBody(t, h, first), seed, "")
	editInstructions(t, h.opts.Config, BackendCodex, `{"disabled":true,"models":{"synthetic-model":{"text":"still enabled"}}}`)
	h.runner.ReloadGlobalConfig()
	checkInstructionStatus(t, h.runner, first, wsdashboard.InstructionsPendingBoth)
	second, _ := spawnHeldRecoveryWorker(t, h, BackendCodex, "read-only")
	got := heldInstructionBody(t, h, second)
	checkInstructionLaunch(t, h, second, BackendCodex, "synthetic-model", got, "", "still enabled")
	if strings.Count(got, hostedAsyncWaitGuidance) != 1 {
		t.Fatalf("disabling the default changed worker guidance: %q", got)
	}
	checkInstructionStatus(t, h.runner, first, wsdashboard.InstructionsPendingBoth)
}
