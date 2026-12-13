package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
)

func TestAgentListStandaloneCompactionStaysActive(t *testing.T) {
	agents := newFakePiAgents()
	agents.agent.children = []wsagent.AgentChild{{
		Address: "id:compacting", Tier: "pi.small",
		State: wsagent.AgentStatus(wsagent.State{Status: wsagent.StatusIdle, Process: true, Compacting: true}),
	}}
	f := agentLeadFixture(t, wsManifests(), agents)
	if out := callToolWithKey(t, f.server, 2, f.key, "agent.list", nil); !strings.Contains(out, "id:compacting  running  pi.small") {
		t.Fatalf("compacting child omitted from active text: %s", out)
	}
	out := callToolWithKey(t, f.server, 3, f.key, "agent.list", map[string]any{"format": "json", "full": false})
	var view compactAgentList
	if err := json.Unmarshal([]byte(out), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Active) != 1 || view.Active[0].Address != "id:compacting" || view.Active[0].State != wsagent.AgentRunning || len(view.RecentInactive) != 0 {
		t.Fatalf("compacting child omitted from active JSON: %s", out)
	}
}
