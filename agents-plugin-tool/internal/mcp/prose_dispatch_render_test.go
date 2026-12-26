package mcp

import (
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
)

// Both hosted and native renders preserve each bounded prose handoff.
func TestPlaybookProseDispatchRendersHostedAndNative(t *testing.T) {
	useResourceFixture(t, "../../../agents-plugin-wsflow/rsrc")
	contracts := map[string][]string{
		"lead-workflow-manual":   {"`prose-writer[:<size>]` for reader prose, passing `authority: \"workdir-write\"` explicitly", "keep code on implementation playbooks."},
		"lead-delegate":          {"**Bundled launch** `prose-writer[:<size>]`, authority: \"workdir-write\"", "split mixed tasks so code lands first and prose follows."},
		"ticket-worker":          {"and spawn `prose-writer:<size>` via ", " with `authority: \"workdir-write\"`; keep", "code, tests, verification, commit, and `### Result` with you.", "Never send mixed code-and-prose work to `prose-writer`."},
		"ticket-worker-elevated": {"`prose-writer:<size>` (split mixed code-and-prose into separate leaves; never send code to `prose-writer`)."},
		"lead-ship":              {"Config: <path>. Pinned gate SHA: <sha> | none. Cut point: <sha> | none.", "Follow-ups: <start>..<end> | <end> | none. Lead steps: <step names> | none.", "Lead results: <step>: <result> | none."},
		"ship-handler":           {"release checkout with `authority: \"workdir-write\"`", "release prose → `prose-writer:<size>`", "Children never push, tag, promote, or publish; you run those."},
	}
	for mode, init := range map[string]string{"hosted": codexInitDaemon, "native": codexInitNative} {
		t.Run(mode, func(t *testing.T) {
			f := daemonRenderFixture(t)
			if mode == "native" {
				f.s.env = newProcEnv(append(f.s.environ(), wsagent.EnvPiToken+"=", wsagent.EnvPiEndpoint+"="))
			}
			renderResponse(t, f.s, f.leadKey, "prose-writer", init, nil)
			for name, phrases := range contracts {
				body, _, err := printPlaybookForCaller(f.s, f.leadKey, "", os.DirFS("../../../agents-plugin-wsflow/rsrc"), name, nil, f.s.configOptions(), "", nil)
				if err != nil {
					t.Fatal(err)
				}
				for _, phrase := range phrases {
					if !strings.Contains(strings.Join(strings.Fields(body), " "), phrase) {
						t.Errorf("%s: missing %q", name, phrase)
					}
				}
				for _, leak := range []string{"{{.", "agents-plugin-tool/", "agents-plugin-wsflow/", "ai-docs/manuals/", "261206-feat-"} {
					if strings.Contains(body, leak) {
						t.Errorf("%s leaked %q", name, leak)
					}
				}
			}
		})
	}
}
