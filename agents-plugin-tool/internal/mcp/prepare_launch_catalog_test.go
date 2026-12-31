package mcp

import (
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

func TestPrepareLaunchCatalogStrategyForwarding(t *testing.T) {
	for _, mode := range []string{PrepareModeOff, PrepareModeShadow, PrepareModeWarn, PrepareModeEnforce} {
		for _, degraded := range []bool{false, true} {
			name := mode
			if degraded {
				name += "/degraded"
			}
			t.Run(name, func(t *testing.T) {
				s, key, records := matrixRole(t, "WriteWorker", wsflowmode.ModeWSFlow, mode, false)
				if degraded {
					resolver := s.sessionResolver(key, builtinConfigDefaults())
					if err := resolver.Set(wsconfig.ItemMCPCodeMode+".all", "off", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
						t.Fatal(err)
					}
				}
				reg := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
				render := HostedRender{
					Harness: reg.ManualHarness, PlaybookCommands: reg.PlaybookCommands,
					ToolNameScheme: reg.ToolNameScheme, CallFallback: reg.CallFallback, DirectTools: reg.DirectTools,
					Conversation: s.conversation, Records: records, WorkerForwards: true,
					FileWrites: s.fileWrites, ExecCutover: s.execCutover, NativeReadsRemoved: true,
				}
				legacy, err := RenderWorkerToolCatalog(s.environ(), s.root, render, key)
				if err != nil {
					t.Fatal(err)
				}
				for _, strategy := range []wsagent.ApprovalStrategy{wsagent.ApprovalStrategyManual, wsagent.ApprovalStrategyNativeAuto} {
					render.ApprovalStrategy = strategy
					server, release, err := hostedRenderServer(s.environ(), s.root, render, key)
					if err != nil {
						t.Fatal(err)
					}
					server.initCodeModeConnection()
					forwards := server.codeModeWorkerForwards
					release()
					if !forwards {
						t.Fatalf("%s strategy primed the forwarding latch before launch facts", strategy)
					}
					catalog, err := RenderWorkerToolCatalog(s.environ(), s.root, render, key)
					if err != nil {
						t.Fatal(err)
					}
					if (mode != PrepareModeEnforce || degraded) && catalog != legacy {
						t.Fatalf("%s changed legacy catalog bytes", strategy)
					}
				}
			})
		}
	}
}

func TestPrepareLaunchCatalogRenderAndRestore(t *testing.T) {
	for _, role := range []string{"Lead", "WriteWorker", "ReadOnlyWorker"} {
		for _, mode := range []string{PrepareModeEnforce, PrepareModeOff, PrepareModeShadow, PrepareModeWarn} {
			for _, native := range []bool{false, true} {
				if role == "ReadOnlyWorker" && native {
					continue // Read-only launches cannot select native-auto.
				}
				name := role + "/" + mode + "/manual"
				if native {
					name = role + "/" + mode + "/native"
				}
				t.Run(name, func(t *testing.T) {
					s, key, records := matrixRole(t, role, wsflowmode.ModeWSFlow, mode, native)
					regs := wsagent.BuiltinBackendRegistrations()
					runner := wsagent.NewRunner(wsagent.Options{Backends: regs})
					t.Cleanup(runner.Close)
					s.agents, s.curlAccessReader = runner, runner
					s.callerBinding = boundCallers{Runner: runner, backends: map[string]string{s.conversation: wsagent.BackendClaude}}
					entry, found := s.lookupSession(key)
					rec, _ := records.RecordByReplyID(s.conversation)
					if role != "Lead" {
						rec.Parent = &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: wsmailbox.ReplyID(entry.parent)}
						rec.ResolvedDefinition = &wsagent.Profile{WSTools: wsagent.AgentWSTools}
						records.Set(rec)
						s.renderWorkerForwards = true
					}
					reg := regs[wsagent.BackendClaude]
					render := HostedRender{
						Harness: reg.ManualHarness, PlaybookCommands: reg.PlaybookCommands,
						ToolNameScheme: reg.ToolNameScheme, CallFallback: reg.CallFallback, DirectTools: reg.DirectTools,
						Conversation: s.conversation, Records: records, Worker: role != "Lead", WorkerForwards: role != "Lead",
						FileWrites: &wsfs.FileWriteSession{Scratch: s.fileWrites.Scratch},
					}
					strategy := wsagent.ApprovalStrategyManual
					if native {
						strategy = wsagent.ApprovalStrategyNativeAuto
					}
					exposure := wsagent.WorkerToolExposure{
						Conversation: s.conversation, WorkflowMode: wsflowmode.ModeWSFlow,
						FileWrites: s.fileWrites, NativeReadsRemoved: true, ExecCutover: s.execCutover,
						ApprovalStrategy: strategy,
					}
					env := s.environ()
					bare, err := RenderWorkerToolCatalog(env, s.root, render, key)
					if err != nil {
						t.Fatal(err)
					}
					render.PrepareExposure = &exposure
					catalog, err := RenderWorkerToolCatalog(env, s.root, render, key)
					if err != nil {
						t.Fatal(err)
					}
					if mode == PrepareModeEnforce {
						want, _, _ := s.codeModeCatalog(key, entry, found)
						if catalog != want {
							t.Fatalf("synthetic/live catalogs differ\nsynthetic:\n%s\nlive:\n%s", catalog, want)
						}
						for _, tool := range []string{"exec.shell", "exec.run", "exec.locked"} {
							wantDirect := native && role != "ReadOnlyWorker"
							if strings.Contains(catalog, tool+" [direct]") != wantDirect {
								t.Errorf("%s direct route disagrees with launch authority", tool)
							}
						}
						if strings.Contains(catalog, "git.status") {
							t.Fatal("locked tool leaked into static catalog")
						}
						if strings.Contains(catalog, "function send(") != (role != "Lead") {
							t.Fatal("parent reporting projection changed")
						}
					} else if catalog != bare {
						t.Fatal("trusted exposure changed legacy catalog bytes")
					}
					for i := 0; i < 2; i++ {
						again, err := RenderWorkerToolCatalog(env, s.root, render, key)
						if err != nil || again != catalog {
							t.Fatalf("repeated catalog changed: %v", err)
						}
						if role == "Lead" {
							manual, err := RenderLeadManual(env, s.root, render, key)
							if err != nil || !strings.Contains(manual, catalog) {
								t.Fatalf("manual catalog differs: %v\n%s", err, manual)
							}
						}
						for _, cause := range []wsagent.RestoreCause{wsagent.RestoreCompaction, wsagent.RestoreRestart} {
							text, err := RenderHostedRestoreBundle(env, s.root, render, key, string(cause), nil)
							if err != nil || !strings.Contains(text, catalog) {
								t.Fatalf("%s restore catalog differs: %v\n%s", cause, err, text)
							}
							render.InstalledCatalogHash = wscompact.ExtractToolCatalogHash(catalog)
							current, err := RenderHostedRestoreBundle(env, s.root, render, key, string(cause), nil)
							if err != nil {
								t.Fatal(err)
							}
							if cause == wsagent.RestoreCompaction && !strings.Contains(current, "status=\"current\"") {
								t.Fatalf("matching installed catalog was not deduplicated: %s", current)
							}
							render.InstalledCatalogHash = ""
						}
					}
					if mode != PrepareModeEnforce {
						baseRender := render
						baseRender.PrepareExposure = nil
						for _, cause := range []wsagent.RestoreCause{wsagent.RestoreCompaction, wsagent.RestoreRestart} {
							before, err := RenderHostedRestoreBundle(env, s.root, baseRender, key, string(cause), nil)
							if err != nil {
								t.Fatal(err)
							}
							after, err := RenderHostedRestoreBundle(env, s.root, render, key, string(cause), nil)
							if err != nil || !reflect.DeepEqual(before, after) {
								t.Fatalf("legacy restore bytes changed: %v", err)
							}
						}
					}
				})
			}
		}
	}
}
