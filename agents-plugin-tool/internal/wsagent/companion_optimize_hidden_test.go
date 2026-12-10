package wsagent

import (
	"github.com/kang-sw/devenv/internal/wslive"
	"strings"
	"testing"
)

func TestCompanionOptimizeHiddenPrompts(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	_, _ = h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "small", Authority: "read-only"})
	text := instructionsOf(t, h.backend.start(0))
	r := &Runner{opts: Options{Log: &logBuffer{}, Backends: map[string]BackendRegistration{BackendClaude: {PlaybookCommands: true}}, PlaybookCommands: func() ([]wslive.SlashCommand, error) { return []wslive.SlashCommand{{Name: "lead-run"}}, nil }}}
	for _, c := range r.withPlaybookCommands(Record{Backend: BackendClaude, Lead: true}, nil) {
		text += "\n" + c.Name
	}
	if strings.Contains(text, "optimize-avatar-animation") {
		t.Fatal("private command exposed in system prompt/catalog")
	}
}
