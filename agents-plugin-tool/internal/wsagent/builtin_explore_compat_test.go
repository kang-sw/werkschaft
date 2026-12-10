package wsagent

import (
	"strings"
	"testing"
)

func TestBuiltinExploreCompatibility(t *testing.T) {
	t.Parallel()
	p := builtinProfile(t, AgentWorkerProfile(BackendClaude))
	p.Instructions = "builtin:explore"
	if err := p.validate(); err != nil {
		t.Fatalf("saved legacy profile refused: %v", err)
	}
	text, ok := p.BuiltinInstructions()
	if !ok || !strings.Contains(text, "read-only explorer") {
		t.Fatalf("legacy profile no longer resolves builtin:explore: %q, %v", text, ok)
	}
}
