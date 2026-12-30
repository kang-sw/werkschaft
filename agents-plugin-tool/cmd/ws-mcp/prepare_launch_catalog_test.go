package main

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

func TestPrepareLaunchCatalogCallbackRenderers(t *testing.T) {
	for _, mode := range []string{"enforce", "off", "shadow", "warn"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("WS_CACHE_HOME", t.TempDir())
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
			reg := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
			for _, key := range []string{lead, child} {
				base := withConversation(hostedRender(reg, nil, nil), key)
				exposure := wsagent.WorkerToolExposure{
					Conversation: wsmailbox.ReplyID(key), WorkflowMode: wsflowmode.ModeWSFlow,
					FileWrites:  &wsfs.FileWriteSession{Root: root, Cwd: root, Authority: wsfs.AuthorityWorkdirWrite},
					ExecCutover: wsagent.BackendClaude, NativeReadsRemoved: true,
					ApprovalStrategy: wsagent.ApprovalStrategyNativeAuto,
				}
				render := withPrepareExposure(base, exposure)
				allowed := wsagent.AgentWSTools
				if key == lead {
					allowed = nil
				}
				projection, err := renderWorkerToolProjection(render, root, key, allowed, wsagent.PermissionWorkdirWrite, false)
				if err != nil {
					t.Fatal(err)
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
					if mode != "enforce" && text != legacy {
						t.Fatal("legacy callback bytes changed")
					}
					for _, tool := range []string{"exec.shell", "exec.run", "exec.locked"} {
						if mode == "enforce" && (!strings.Contains(text, tool+" [direct]") || !containsLaunchTool(projection.DirectTools, tool)) {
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

func containsLaunchTool(names []string, want string) bool {
	for _, name := range names {
		if name == want {
			return true
		}
	}
	return false
}
