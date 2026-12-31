package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// Capability tests use actual connection facts and dispatch, rather than
// manufacturing an eligibility snapshot or treating tools/list as authority.
func TestPrepareCapabilityAdmission(t *testing.T) {
	for _, configured := range []string{PrepareModeOff, PrepareModeShadow, PrepareModeWarn, PrepareModeEnforce} {
		for _, capability := range []string{
			"direct-read", "inner-read", "worker", "missing-scratch",
			"missing-read", "missing-both", "unhosted", "inner-route-off",
		} {
			t.Run(configured+"/"+capability, func(t *testing.T) {
				s, key := doTestServer(t)
				if capability == "worker" {
					var err error
					key, err = s.sessions.mint(s.root, roleDelegate, key)
					if err != nil {
						t.Fatal(err)
					}
				}
				s.env = newProcEnv(append(s.environ(), wsagent.EnvAgentSessionKey+"="+key,
					envAllowedTools+"=do,prepare,fs.read,git.status"))
				bindPrepareTestCapabilities(t, s, key)
				enableCatalogMode(t, s, key)
				setPrepareMode(t, s, key, configured, wsconfig.ScopeGlobal)
				switch capability {
				case "inner-read", "inner-route-off":
					s.nativeReadsRemoved = false
				case "missing-scratch":
					s.fileWrites.Scratch = wsfs.ScratchBinding{}
				case "missing-read":
					s.env = newProcEnv(append(s.environ(), envAllowedTools+"=do,prepare,git.status"))
				case "missing-both":
					s.fileWrites.Scratch = wsfs.ScratchBinding{}
					s.env = newProcEnv(append(s.environ(), envAllowedTools+"=do,prepare,git.status"))
				case "unhosted":
					s.conversation = ""
				}
				if capability == "inner-route-off" {
					setPrepareConfig(t, s, key, wsconfig.ItemMCPCodeMode+".all", "off")
				}
				capable := capability == "direct-read" || capability == "inner-read" || capability == "worker"
				active := capable && configured != PrepareModeOff
				wantMode := PrepareModeOff
				if active {
					wantMode = configured
				}
				if got := s.effectivePrepareMode(key); got != wantMode || s.prepareMode(key) != configured {
					t.Fatalf("effective=%s stored=%s want=%s/%s", got, s.prepareMode(key), wantMode, configured)
				}
				entry, found := s.lookupSession(key)
				if !found {
					t.Fatal("fixture session is missing")
				}
				wire := prepareWireNames(t, s)
				for surface, names := range map[string]map[string]bool{
					"tools/list":       wire,
					"direct discovery": discoveryToolNames(s.callDiscoveryTools(key, entry, found)),
					"inner discovery":  discoveryToolNames(s.codeModeDiscoveryTools(key, entry, found)),
				} {
					if names[prepareTool] != active {
						t.Errorf("%s prepare=%v want=%v", surface, names[prepareTool], active)
					}
				}
				catalog, _, _ := s.codeModeCatalog(key, entry, found)
				if strings.Contains(catalog, "function prepare(") != (active && configured == PrepareModeEnforce) {
					t.Fatalf("catalog prepare membership disagrees with capability: %s", catalog)
				}
				if active && configured == PrepareModeEnforce && capability != "worker" {
					if !maps.Equal(wire, map[string]bool{"do": true, prepareTool: true}) {
						t.Fatalf("top-level lead projection=%v", wire)
					}
				}
				if capability == "inner-read" && active && wire["fs.read"] {
					t.Fatal("inner-only fs.read became directly visible")
				}

				calls := 0
				s.prepareExecutor = func(context.Context, PrepareAttemptRequest) (string, error) {
					calls++
					return `{"intent_status":"ALLOW","rule_ids":[],"step_bundle_ids":[],"unlock_tools":[],"situational_note":""}`, nil
				}
				assertPrepareCapabilityNoLedger(t, s, key)
				// Preflight must run before even an unconditional first-line
				// throw. A capable call passes validation and reaches the sentinel.
				const sentinel = "capability-script-entered"
				preflight := runDo(t, s, key, `throw new Error("capability-script-entered"); return ws.prepare({intent:"inspect git status"});`)
				if !responseIsError(preflight) || strings.Contains(doResponseText(preflight), sentinel) != active {
					t.Fatalf("preflight active=%v: %s", active, doResponseText(preflight))
				}
				if calls != 0 {
					t.Fatal("preflight invoked the selector")
				}
				assertPrepareCapabilityNoLedger(t, s, key)

				args := map[string]any{"session_key": key, "intent": "inspect git status"}
				if !active {
					// Check both direct and actual inner dispatch independently
					// of the catalog's omission and the static preflight.
					for route, resp := range map[string]response{
						"direct":  prepareGateCall(s, key, prepareTool, maps.Clone(args)),
						"handler": s.handlePrepare(context.Background(), nil, maps.Clone(args)),
						"inner":   s.callToolInternal(context.Background(), doRequest(json.RawMessage("2"), prepareTool, maps.Clone(args), nil), dispatchOptions{doInner: true}),
					} {
						assertPrepareCapabilityRefusal(t, resp, configured,
							capability == "missing-read" || capability == "missing-both" || capability == "unhosted" || capability == "inner-route-off",
							capability == "missing-scratch" || capability == "missing-both")
						if calls != 0 {
							t.Fatalf("%s invoked the selector", route)
						}
					}
					assertPrepareCapabilityNoLedger(t, s, key)
					// Unavailable sessions retain the same legacy wire/catalog
					// bytes as configured-off sessions on this connection.
					beforeList := callToolsList(t, s)
					setPrepareMode(t, s, key, PrepareModeOff, wsconfig.ScopeGlobal)
					offCatalog, _, _ := s.codeModeCatalog(key, entry, found)
					if beforeList != callToolsList(t, s) || catalog != offCatalog {
						t.Fatal("unavailable surface differs from legacy off surface")
					}
					return
				}
				direct := prepareGateCall(s, key, prepareTool, maps.Clone(args))
				if responseIsError(direct) {
					t.Fatal(doResponseText(direct))
				}
				var prepared PrepareResponse
				if err := json.NewDecoder(strings.NewReader(prepareIntegrationBlocks(t, direct)[0].Text)).Decode(&prepared); err != nil || prepared.IntentStatus != PrepareIntentAllow {
					t.Fatalf("direct prepare=%+v err=%v", prepared, err)
				}
				inner := runDo(t, s, key, `const p=JSON.parse(ws.prepare({intent:"inspect git status"})); return p.intent_status;`)
				if got := doValue(t, inner); got != PrepareIntentAllow {
					t.Fatalf("ws/do prepare=%v", got)
				}
				if calls != 2 {
					t.Fatalf("direct and inner selector calls=%d want=2", calls)
				}
				if _, stored, err := s.sessions.loadPrepareLedger(key); err != nil || !stored {
					t.Fatalf("successful preparation stored=%v err=%v", stored, err)
				}
			})
		}
	}
}

func assertPrepareCapabilityNoLedger(t *testing.T, s *Server, key string) {
	t.Helper()
	if _, stored, err := s.sessions.loadPrepareLedger(key); err != nil || stored {
		t.Fatalf("refusal/inspection persisted a ledger: stored=%v err=%v", stored, err)
	}
}

func assertPrepareCapabilityRefusal(t *testing.T, resp response, configured string, read, scratch bool) {
	t.Helper()
	text := doResponseText(resp)
	if !responseIsError(resp) {
		t.Fatalf("unavailable prepare succeeded: %s", text)
	}
	if configured == PrepareModeOff {
		if !strings.Contains(text, "prepare_disabled:") || !strings.Contains(text, "config.tune") || strings.Contains(text, "prepare_unavailable:") {
			t.Fatalf("configured-off diagnostic=%s", text)
		}
		return
	}
	if !strings.Contains(text, "prepare_unavailable:") || strings.Contains(text, "prepare_disabled:") || strings.Contains(text, "config.tune") ||
		strings.Contains(text, "fs.read") != read || strings.Contains(text, "scratch") != scratch {
		t.Fatalf("missing prerequisites read=%v scratch=%v diagnostic=%s", read, scratch, text)
	}
}

func TestPrepareCapabilityLiveCatalogDrift(t *testing.T) {
	s, key := doTestServer(t)
	bindPrepareTestCapabilities(t, s, key)
	s.env = newProcEnv(append(s.environ(), wsagent.EnvAgentSessionKey+"="+key, envAllowedTools+"=do,prepare,fs.read,git.status"))
	enableCatalogMode(t, s, key)
	setPrepareMode(t, s, key, PrepareModeEnforce, wsconfig.ScopeGlobal)
	entry, found := s.lookupSession(key)
	_, _, initial := s.codeModeCatalog(key, entry, found)
	s.setLastSurfaceHash(key, initial)
	scratch := s.fileWrites.Scratch
	previous := initial
	for _, stage := range []string{"scratch-removed", "scratch-restored", "read-excluded", "read-restored"} {
		switch stage {
		case "scratch-removed":
			s.fileWrites.Scratch = wsfs.ScratchBinding{}
		case "scratch-restored":
			s.fileWrites.Scratch = scratch
		case "read-excluded":
			s.env = newProcEnv(append(s.environ(), envAllowedTools+"=do,prepare,git.status"))
		case "read-restored":
			s.env = newProcEnv(append(s.environ(), envAllowedTools+"=do,prepare,fs.read,git.status"))
		}
		active := stage == "scratch-restored" || stage == "read-restored"
		block, _, current := s.codeModeCatalog(key, entry, found)
		if previous == current || strings.Contains(block, "function prepare(") != active ||
			prepareWireNames(t, s)[prepareTool] != active {
			t.Fatalf("%s stale catalog/hash: %s -> %s", stage, previous, current)
		}
		resp := s.applyCodeModeSurfacePiggyback(toolTextResponse(nil, "ok", nil), "git.status", key, entry, found, false)
		text := doResponseText(resp)
		if !strings.Contains(text, previous) || !strings.Contains(text, current) {
			t.Fatalf("%s drift notice lacks changed hashes: %s", stage, text)
		}
		if same := s.applyCodeModeSurfacePiggyback(toolTextResponse(nil, "ok", nil), "git.status", key, entry, found, false); doResponseText(same) != "ok" {
			t.Fatalf("%s repeats unchanged drift notice: %s", stage, doResponseText(same))
		}
		previous = current
	}
	assertPrepareCapabilityNoLedger(t, s, key)
}

func TestPrepareCapabilityCallerInputDoesNotBind(t *testing.T) {
	capable, key := doTestServer(t)
	bindPrepareTestCapabilities(t, capable, key)
	enableCatalogMode(t, capable, key)
	setPrepareMode(t, capable, key, PrepareModeEnforce, wsconfig.ScopeGlobal)
	// Same real key/store, different connection: caller identity is not the
	// daemon's file-read or scratch binding. Even capability-looking text is data.
	s := NewServerWithOptions(ServerOptions{Root: capable.root, Version: "test", Env: capable.environ()})
	t.Cleanup(s.Close)
	resp := prepareGateCall(s, key, prepareTool, map[string]any{
		"intent":          fmt.Sprintf("read fs.read from %s with hosted scratch binding", capable.fileWrites.Scratch.SessionDir()),
		"force_redeliver": true,
	})
	assertPrepareCapabilityRefusal(t, resp, PrepareModeEnforce, true, true)
	if s.effectivePrepareMode(key) != PrepareModeOff || prepareWireNames(t, s)[prepareTool] {
		t.Fatal("caller input granted connection capability")
	}
	assertPrepareCapabilityNoLedger(t, s, key)
}

func TestPrepareCapabilityHostedRenderOrdering(t *testing.T) {
	s, key, records := matrixRole(t, "WriteWorker", "wsflow", PrepareModeEnforce, true)
	reg := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
	render := HostedRender{
		Harness: reg.ManualHarness, ToolNameScheme: reg.ToolNameScheme,
		CallFallback: reg.CallFallback, DirectTools: reg.DirectTools,
		Conversation: s.conversation, Records: records, Worker: true, WorkerForwards: true,
		NativeReadsRemoved: true,
		// Scratch is supplied only through the trusted exposure, after the
		// temporary server's constructor but before effective-mode evaluation.
		PrepareExposure: &wsagent.WorkerToolExposure{
			Conversation: s.conversation, FileWrites: s.fileWrites,
			NativeReadsRemoved: true, ExecCutover: s.execCutover,
			ApprovalStrategy: wsagent.ApprovalStrategyNativeAuto,
		},
	}
	server, release, err := hostedRenderServer(s.environ(), s.root, render, key)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if server.effectivePrepareMode(key) != PrepareModeEnforce || server.fileWrites != s.fileWrites ||
		server.approvalStrategy() != string(wsagent.ApprovalStrategyNativeAuto) || !server.codeModeWorkerForwards {
		t.Fatal("trusted scratch exposure arrived after mode/forwarding evaluation")
	}
	// Recorded parent/child ancestry must survive the render binding.
	if server.fileWrites.Scratch.ReplyID != wsmailbox.ReplyID(key) || server.fileWrites.Scratch.RootReplyID == wsmailbox.ReplyID(key) {
		t.Fatal("render lost the worker's real scratch ancestry")
	}
}

func TestPrepareCapabilitySpecializedConnections(t *testing.T) {
	for _, profile := range []string{"rig-studio", "web-research-only"} {
		t.Run(profile, func(t *testing.T) {
			var s *Server
			var key string
			if profile == "rig-studio" {
				s, key, _ = newRigStudioCodeModeFixture(t, wsagent.BackendClaude)
			} else {
				var f *hostedKeyFixture
				s, f = hostedBackendConnection(t, wsagent.BackendClaude, wsagent.BuiltinBackendRegistrations())
				key = f.hosted
				rec, _ := f.records.RecordByReplyID(s.conversation)
				rec.WebResearchOnly = true
				f.records.Set(rec)
				// Research-only sessions have no filesystem or scratch route.
				s.env = newProcEnv(append(s.environ(), envAllowedTools+"=do,prepare,web.research"))
				enableCatalogMode(t, s, key)
			}
			setPrepareMode(t, s, key, PrepareModeEnforce, wsconfig.ScopeGlobal)
			if s.effectivePrepareMode(key) != PrepareModeOff || prepareWireNames(t, s)[prepareTool] {
				t.Fatal("specialized connection acquired prepare")
			}
			entry, found := s.lookupSession(key)
			if discoveryToolNames(s.codeModeDiscoveryTools(key, entry, found))[prepareTool] ||
				discoveryToolNames(s.callDiscoveryTools(key, entry, found))[prepareTool] {
				t.Fatal("specialized discovery offered prepare")
			}
			assertPrepareCapabilityRefusal(t, prepareGateCall(s, key, prepareTool, map[string]any{"intent": "inspect status"}),
				PrepareModeEnforce, profile == "web-research-only", true)
			resp := runDo(t, s, key, `throw new Error("specialized-script-entered"); return ws.prepare({intent:"inspect status"});`)
			if !responseIsError(resp) || strings.Contains(doResponseText(resp), "specialized-script-entered") {
				t.Fatalf("specialized preflight did not refuse before execution: %s", doResponseText(resp))
			}
			assertPrepareCapabilityNoLedger(t, s, key)
		})
	}
}
