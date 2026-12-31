package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPrepareLaunchCatalogCallbackRenderers(t *testing.T) {
	for _, mode := range []string{"enforce", "off", "shadow", "warn"} {
		for _, bound := range []bool{true, false} {
			name := mode + "/scratch"
			if !bound {
				name = mode + "/no-scratch"
			}
			t.Run(name, func(t *testing.T) {
				t.Setenv("WS_CACHE_HOME", wstestutil.CanonicalTempDir(t))
				t.Setenv("WS_CONFIG_HOME", t.TempDir())
				root := t.TempDir()
				runGit(t, root, "init")
				keys := mcp.NewAgentKeyStore()
				lead, err := keys.MintLead(root)
				if err != nil {
					t.Fatal(err)
				}
				child, err := keys.MintChild(root, lead)
				if err != nil {
					t.Fatal(err)
				}
				resolver := wsconfig.NewResolver(wsconfig.Options{}, nil, nil, nil)
				for _, setting := range []struct{ key, value string }{
					{wsconfig.ItemMCPCodeMode + ".all", "on"}, {wsconfig.ItemPrepareMode, mode},
				} {
					if err := resolver.Set(setting.key, setting.value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
						t.Fatal(err)
					}
				}
				cacheRoot, err := wsstate.CacheRoot(wsstate.Options{})
				if err != nil {
					t.Fatal(err)
				}
				reg := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
				for _, key := range []string{lead, child} {
					base := withConversation(hostedRender(reg, nil, nil), key)
					exposure := wsagent.WorkerToolExposure{
						Conversation: wsmailbox.ReplyID(key), WorkflowMode: wsflowmode.ModeWSFlow,
						FileWrites:  &wsfs.FileWriteSession{Root: root, Cwd: root, Authority: wsfs.AuthorityWorkdirWrite},
						ExecCutover: wsagent.BackendClaude, NativeReadsRemoved: true,
						ApprovalStrategy: wsagent.ApprovalStrategyNativeAuto,
					}
					if bound {
						exposure.FileWrites.Scratch = wsfs.ScratchBinding{
							CacheRoot: cacheRoot, RootReplyID: wsmailbox.ReplyID(lead), ReplyID: wsmailbox.ReplyID(key),
						}
					}
					// The render itself has no scratch: exposure must be installed before
					// effective mode is evaluated. This also covers the restore wrappers.
					render := withPrepareExposure(base, exposure)
					if base.FileWrites != nil {
						t.Fatal("fixture already exposed a file binding")
					}
					// Non-enforce renders retain the old authority/cutover facts while
					// prepare availability now requires scratch in every active mode.
					base.FileWrites = &wsfs.FileWriteSession{Scratch: exposure.FileWrites.Scratch}
					allowed := wsagent.AgentWSTools
					if key == lead {
						allowed = nil
					}
					projection, err := renderWorkerToolProjection(render, root, key, allowed, wsagent.PermissionWorkdirWrite, false)
					if err != nil {
						t.Fatal(err)
					}
					wantMode := mode
					if !bound {
						wantMode = mcp.PrepareModeOff
					}
					if projection.PrepareMode != wantMode || projection.Narrowed != (wantMode == mcp.PrepareModeEnforce) {
						t.Fatalf("projection mode=%s narrowed=%v, want %s", projection.PrepareMode, projection.Narrowed, wantMode)
					}
					if containsLaunchTool(projection.DirectTools, "prepare") != (wantMode != mcp.PrepareModeOff) {
						t.Fatal("prepare discovery disagrees with scratch admission")
					}
					if key == lead {
						env, err := hostedRenderEnv(root)
						if err != nil {
							t.Fatal(err)
						}
						env = append(env, wsagent.EnvHostedSession+"=1", wsagent.EnvHostedSessionKey+"="+key)
						native, err := mcp.ClaudeNativeAutoAllowedTools(mcp.ServerOptions{
							Root: root, Env: env, Harness: wsagent.BackendClaude, Conversation: exposure.Conversation,
							WorkflowMode: exposure.WorkflowMode, NativeReadsRemoved: exposure.NativeReadsRemoved,
							ExecCutover: exposure.ExecCutover, FileWrites: exposure.FileWrites,
						}, reg, key)
						if err != nil {
							t.Fatal(err)
						}
						if containsLaunchTool(native, "mcp__ws__prepare") != (wantMode != mcp.PrepareModeOff) {
							t.Fatalf("native-auto prepare discovery disagrees with admission: %v", native)
						}
					}
					for i := 0; i < 2; i++ {
						var text, legacy string
						if key == lead {
							text, err = renderLeadManualWithMode(render, root, key, wsflowmode.ModeWSFlow)
							if err != nil {
								t.Fatal(err)
							}
							legacy, err = renderLeadManualWithMode(base, root, key, wsflowmode.ModeWSFlow)
						} else {
							text, err = renderWorkerToolCatalog(render, root, key, allowed, wsagent.PermissionWorkdirWrite, false)
							if err != nil {
								t.Fatal(err)
							}
							legacy, err = renderWorkerToolCatalog(base, root, key, allowed, wsagent.PermissionWorkdirWrite, false)
						}
						if err != nil {
							t.Fatal(err)
						}
						if wantMode != mcp.PrepareModeEnforce && text != legacy {
							t.Fatal("legacy callback bytes changed")
						}
						for _, tool := range []string{"exec.shell", "exec.run", "exec.locked"} {
							if wantMode == mcp.PrepareModeEnforce && (!strings.Contains(text, tool+" [direct]") || !containsLaunchTool(projection.DirectTools, tool)) {
								t.Fatalf("%s missing from direct projection or callback render", tool)
							}
						}
						hash := wscompact.ExtractToolCatalogHash(text)
						if hash == "" {
							t.Fatal("render has no catalog")
						}
						for _, cause := range []wsagent.RestoreCause{wsagent.RestoreCompaction, wsagent.RestoreRestart} {
							var restored string
							if key == lead {
								restored, err = renderHostedRestoreBundle(render, root, key, cause, nil)
							} else {
								restored, err = renderWorkerRestoreBundle(render, root, key, cause, nil, allowed, wsagent.PermissionWorkdirWrite, false)
							}
							if err != nil || wscompact.ExtractToolCatalogHash(restored) != hash {
								t.Fatalf("%s callback catalog differs: %v\n%s", cause, err, restored)
							}
						}
					}
				}
			})
		}
	}
}

func containsLaunchTool(names []string, want string) bool {
	for _, name := range names {
		if name == want {
			return true
		}
	}
	return false
}

// Keep the callback boundary visible to this package without launching a CLI.
func TestPrepareLaunchCatalogNativeAutoScratchWiring(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "dashboard_runner.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	bound := false
	ast.Inspect(file, func(node ast.Node) bool {
		field, ok := node.(*ast.KeyValueExpr)
		if !ok {
			return true
		}
		name, ok := field.Key.(*ast.Ident)
		if !ok || name.Name != "LeadNativeAutoAllowedToolsWithMode" {
			return true
		}
		ast.Inspect(field.Value, func(node ast.Node) bool {
			literal, ok := node.(*ast.CompositeLit)
			if !ok {
				return true
			}
			typ, ok := literal.Type.(*ast.SelectorExpr)
			if !ok || typ.Sel.Name != "FileWriteSession" {
				return true
			}
			for _, element := range literal.Elts {
				field, ok := element.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				name, nameOK := field.Key.(*ast.Ident)
				value, valueOK := field.Value.(*ast.Ident)
				bound = bound || nameOK && valueOK && name.Name == "Scratch" && value.Name == "scratch"
			}
			return true
		})
		return false
	})
	if !bound {
		t.Fatal("native-auto callback dropped its daemon scratch binding")
	}
}
