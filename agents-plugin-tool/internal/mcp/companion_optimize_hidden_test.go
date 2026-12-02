package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
)

func TestCompanionOptimizeHiddenSurfaces(t *testing.T) {
	var f *dynamicRouterSpawnFixture
	f = newDynamicRouterSpawnFixture(t, func(opts *wsagent.Options) {
		opts.RenderAgentPlaybook = func(c wsagent.AgentCaller, ref wsagent.AgentPlaybookRef, resolve func(string) (string, error)) (wsagent.AgentPlaybook, error) {
			return RenderAgentPlaybook(os.Environ(), HostedRender{Harness: c.Harness, Records: f.runner}, c, ref, resolve)
		}
	})
	aliases := []string{"optimize-avatar-animation", "/optimize-avatar-animation", "ws-optimize-avatar-animation"}
	list := callToolsList(t, f.server)
	for _, alias := range aliases {
		if strings.Contains(list, alias) {
			t.Fatalf("tools/list exposes %s", alias)
		}
	}
	manual := toolText(t, callToolOnce(t, f.server, 3, "workflow_manual", map[string]any{"session_key": f.key}))
	if strings.Contains(manual, "optimize-avatar-animation") {
		t.Fatal("manual exposes private command")
	}
	unknown := "unknown-animation-probe-82af61"
	for _, surface := range []string{"playbook.read", "playbook.render", spawnPlaybookTool, "workflow_manual"} {
		t.Run(surface, func(t *testing.T) {
			run := func(name string) string {
				args := map[string]any{"session_key": f.key}
				switch surface {
				case spawnPlaybookTool:
					args["playbook"] = name
					args["prompt"] = "work"
				case "workflow_manual": // Undeclared name receives the same generic argument rejection.
					args["name"] = name
				default:
					args["name"] = name
				}
				raw := callToolOnce(t, f.server, 2, surface, args)
				if surface != "workflow_manual" && !toolIsError(t, raw) {
					t.Fatalf("unexpected success: %s", raw)
				}
				return toolText(t, raw)
			}
			for _, alias := range aliases {
				probe := unknown
				if strings.HasPrefix(alias, "/") {
					probe = "/" + unknown
				}
				want := strings.ReplaceAll(run(probe), probe, "<name>")
				got := strings.ReplaceAll(run(alias), alias, "<name>")
				if got != want {
					t.Errorf("%s differs from unknown:\n%s\nwant:\n%s", alias, got, want)
				}
				if strings.Contains(got, "optimize-avatar-animation") {
					t.Errorf("manual exposes command")
				}
			}
		})
	}
	root := filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc")
	if err := filepath.WalkDir(root, func(path string, e os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.Contains(e.Name(), "optimize-avatar-animation") {
			t.Errorf("resource exists: %s", path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
