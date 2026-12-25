package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
)

func (s *Server) handleAgentGrant(ctx context.Context, id json.RawMessage, tool string, args map[string]any, caller *wsagent.AgentCaller) response {
	raw, err := json.Marshal(args)
	if err != nil {
		return agentFailure(id, tool, err)
	}
	var result any
	var text string
	if tool == "agent.grant" {
		var req wsagent.AgentGrantRequest
		if err = json.Unmarshal(raw, &req); err != nil {
			return agentFailure(id, tool, err)
		}
		var res wsagent.AgentGrantResult
		if caller != nil {
			res, err = s.agents.AgentGrant(ctx, *caller, req)
		} else {
			err = s.workerCall(ctx, tool, req, workerForwardTimeout, &res)
		}
		result = res
		text = fmt.Sprintf("granted %s to %s: %s\nnative: %s\n", res.Grant.ID, res.Address, grantViewsText([]wsagent.AgentGrantView{res.Grant}), res.Native)
		if len(res.NoOps) > 0 {
			text += "no-ops: " + strings.Join(res.NoOps, "; ") + "\n"
		}
	} else {
		var req wsagent.AgentRevokeRequest
		if err = json.Unmarshal(raw, &req); err != nil {
			return agentFailure(id, tool, err)
		}
		var res wsagent.AgentRevokeResult
		if caller != nil {
			res, err = s.agents.AgentRevoke(*caller, req)
		} else {
			err = s.workerCall(ctx, tool, req, workerForwardTimeout, &res)
		}
		result = res
		text = fmt.Sprintf("revoked %s from %s\nnative: %s\n", strings.Join(res.Revoked, ", "), res.Address, res.Native)
	}
	if err != nil {
		if caller == nil {
			err = agentRouteCapability(err, "the daemon does not support "+tool)
		}
		return agentFailure(id, tool, err)
	}
	if wantsJSON(args) {
		return toolJSONResponse(id, result, nil)
	}
	return toolTextResponse(id, text, nil)
}

func grantViewsText(grants []wsagent.AgentGrantView) string {
	var rows []string
	for _, g := range grants {
		parts := []string{g.ID, "by " + g.By}
		for _, p := range g.Paths {
			parts = append(parts, p.Access+" "+p.Path)
		}
		parts = append(parts, g.Commands...)
		if g.Authority != "" {
			parts = append(parts, "authority "+g.Authority)
		}
		if g.Native != "" {
			parts = append(parts, "native "+g.Native)
		}
		rows = append(rows, strings.Join(parts, " "))
	}
	return strings.Join(rows, "; ")
}
