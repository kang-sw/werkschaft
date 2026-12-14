package mcp

import (
	"github.com/kang-sw/devenv/internal/wsconfig"
	"strings"
	"testing"
)

func TestHarnessInstructionsRegistryAndTuneRefusal(t *testing.T) {
	t.Parallel()
	server, _, key := newParallelManifestServer(t)
	name := wsconfig.HarnessInstructionsKey("codex")
	entry, ok := resolveConfigEntryForKey(name)
	if !ok || !entry.Structured || !entry.GlobalOnly() || entry.HarnessApplicable || entry.HarnessBucketed() || entry.DefaultScope() != wsconfig.ScopeGlobal {
		t.Fatal(entry, ok)
	}
	for _, reset := range []bool{false, true} {
		args := map[string]any{"key": name, "reset": reset}
		if !reset {
			args["value"] = map[string]any{"text": "bad"}
		}
		resp := keyedCall(t, server, 951000, key, "config.tune", args)
		if !toolIsError(t, resp) || !strings.Contains(toolText(t, resp), "Settings") {
			t.Fatal(toolText(t, resp))
		}
	}
	got, err := server.resolveConfigGet(key, name)
	if err != nil {
		t.Fatal(err)
	}
	if h, ok := got.Value.(wsconfig.HarnessInstructions); !ok || h.Harness != "codex" || h.Level.Effective == "" {
		t.Fatal(got)
	}
}
