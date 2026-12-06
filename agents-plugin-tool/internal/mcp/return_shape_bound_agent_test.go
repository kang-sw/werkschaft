package mcp

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
)

// Keep the existing runner test double's authentication/caller handling while
// supplying successful populated host results for the two spawn variants.
type returnShapeAgentHost struct{ *fakePiAgents }

func (h *returnShapeAgentHost) AgentSpawn(caller wsagent.AgentCaller, req wsagent.AgentSpawnRequest) (wsagent.AgentSpawnResult, error) {
	h.record(caller)
	return populatedReturnShapeValue(wsagent.AgentSpawnResult{}).(wsagent.AgentSpawnResult), nil
}
func (h *returnShapeAgentHost) AgentSpawnPlaybook(caller wsagent.AgentCaller, req wsagent.AgentPlaybookSpawnRequest, render wsagent.AgentPlaybookRenderer) (wsagent.AgentSpawnResult, error) {
	h.record(caller)
	return populatedReturnShapeValue(wsagent.AgentSpawnResult{}).(wsagent.AgentSpawnResult), nil
}
func (h *returnShapeAgentHost) AgentSpawnBatch(caller wsagent.AgentCaller, req wsagent.AgentBatchRequest, render wsagent.AgentPlaybookRenderer) (wsagent.AgentBatchResult, error) {
	h.record(caller)
	return populatedReturnShapeValue(wsagent.AgentBatchResult{}).(wsagent.AgentBatchResult), nil
}

func returnShapeBoundAgentHandlers(t *testing.T, samples *returnShapeSamples) {
	host := &returnShapeAgentHost{fakePiAgents: newFakePiAgents()}
	host.agent.returned = []string{"queued reply"}
	host.agent.tiers = populatedReturnShapeValue(wsagent.AgentTiers{}).(wsagent.AgentTiers)
	f := agentLeadFixture(t, wsManifests(), host)
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"agent.spawn", map[string]any{"prompt": "contract", "tier": "small", "authority": "read-only"}},
		{"agent.spawn_playbook", map[string]any{"playbook": "probe:small", "prompt": "contract", "authority": "read-only"}},
		{"agent.spawn_batch", map[string]any{"agents": []any{map[string]any{"prompt": "contract", "tier": "small", "authority": "read-only"}}}},
		{"agent.interrupt", map[string]any{"address": "id:kid"}},
		{"agent.tiers", map[string]any{}},
		{"agent.grant", map[string]any{"address": "id:kid", "extra_paths": []any{map[string]any{"path": f.root, "access": "read"}}, "extra_commands": []any{"make"}, "authority": "read-only"}},
		{"agent.revoke", map[string]any{"address": "id:kid", "grant_id": "g1"}},
	} {
		tc.args["session_key"] = f.key
		tc.args["format"] = "json"
		samples.response(tc.name, f.server.handleAgentTool(context.Background(), json.RawMessage("1"), tc.name, tc.args))
	}
}
