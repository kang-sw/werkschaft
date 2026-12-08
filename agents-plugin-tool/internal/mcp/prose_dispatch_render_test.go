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
		"lead-workflow-manual":   {"**Bundled launch** `prose-writer[:<size>]` with write authority.", "Keep code, tests, and mechanical edits on implementation playbooks."},
		"lead-delegate":          {"**Bundled launch** `prose-writer[:<size>]`, authority: \"workdir-write\", prompt: <assignment>. Split mixed code-and-prose tasks:", "code first (`delegate-implementer`), then prose against the landed change."},
		"ticket-worker":          {"and spawn `prose-writer:<size>` by ", " with write access; keep", "code, tests, integration, verification, commit, and `### Result` with you.", "Never send mixed code-and-prose work to `prose-writer`."},
		"ticket-worker-elevated": {"`prose-writer:<size>` (split mixed code-and-prose work into separate code", "and prose leaves; never assign a code phase to `prose-writer`). Spawn by"},
		"lead-ship":              {"Resolves: <follow-up ids> | none. Lead steps: <step names> | none.", "there, run `prose-writer` in the release checkout (`authority: \"workdir-write\"`)", "and return the result to resume the handler."},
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
					if !strings.Contains(body, phrase) {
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
