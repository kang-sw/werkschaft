package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitMergePlanParallelManualRender(t *testing.T) {
	for _, tc := range []struct{ namespace, pkg string }{
		{"ws", "agents-plugin-wsflow"},
		{"wsflow", "agents-plugin-wsflow"},
	} {
		t.Run(tc.namespace, func(t *testing.T) {
			t.Setenv("WS_MCP_NAMESPACE", tc.namespace)
			server := newTestServerWithHarness(t, "codex")
			root := filepath.Join("..", "..", "..", tc.pkg, "rsrc")
			body, _, err := printPlaybook(server, os.DirFS(root), "lead-workflow-manual", nil, isolatedPlaybookConfigOptions(t), "", nil)
			if err != nil {
				t.Fatal(err)
			}
			_, parallel, found := strings.Cut(body, "#### Parallel mode")
			if !found {
				t.Fatal("parallel procedure missing from manual")
			}
			for _, line := range []string{
				tc.namespace + "/git.merge_plan",
				tc.namespace + "/git.merge",
				tc.namespace + ":lead-delegate",
				"Land the clean wave in order",
				"every pair is mutually listed",
				"runtime without the planner",
				"finish that batch, then plan the next against the advanced target",
				"report the observed OID and branch tips",
			} {
				if !strings.Contains(parallel, line) {
					t.Errorf("missing parallel procedure wording %q", line)
				}
			}
		})
	}
}
