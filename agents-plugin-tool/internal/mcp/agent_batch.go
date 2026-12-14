package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsagent"
)

const (
	spawnBatchTool        = wsagent.AgentSpawnBatchTool
	collectionReleaseTool = wsagent.AgentCollectionReleaseTool
)

// deprecatedHiddenToolNames are hidden from discovery and catalogs while
// remaining callable through 0.55.x; removed in 0.56.0.
var deprecatedHiddenToolNames = []string{spawnBatchTool, collectionReleaseTool}

func isDeprecatedHiddenTool(name string) bool {
	return slices.Contains(deprecatedHiddenToolNames, name) || isCompanionDeprecatedAlias(name)
}

func batchItemEnvelopeArg(args map[string]any) error {
	for _, name := range []string{"session_key", "format"} {
		if _, ok := args[name]; ok {
			return fmt.Errorf("%s: %s belongs on the batch call", spawnBatchTool, name)
		}
	}
	return nil
}

func parseAgentBatch(args map[string]any, resolveTier func(wsagent.AgentSpawnRequest) string) (wsagent.AgentBatchRequest, error) {
	var req wsagent.AgentBatchRequest
	items, ok := args["agents"].([]any)
	if !ok || len(items) == 0 {
		return req, fmt.Errorf("%s: agents must be a non-empty array", spawnBatchTool)
	}
	if v, present := args["collect"]; present {
		collect, ok := v.(bool)
		if !ok {
			return req, fmt.Errorf("%s: collect must be a boolean", spawnBatchTool)
		}
		req.Collect = collect
	}
	if req.Collect {
		if v, present := args["mode"]; present {
			switch v {
			case string(wsagent.CollectionTurnDone):
				req.Mode = wsagent.CollectionTurnDone
			case string(wsagent.CollectionAnyMail):
				req.Mode = wsagent.CollectionAnyMail
			default:
				return req, fmt.Errorf("%s: mode must be turn_done or any_mail", spawnBatchTool)
			}
		}
	}
	if v, present := args["timeout_sec"]; present {
		n, ok := v.(float64)
		if !ok || n < 1 || n != math.Trunc(n) || n > float64(wsagent.MaxCollectionTimeoutSec) || n > float64(math.MaxInt) {
			return req, fmt.Errorf("%s: timeout_sec must be a positive integer within the timer range", spawnBatchTool)
		}
		req.TimeoutSec = int(n)
	}
	req.Agents = make([]wsagent.AgentBatchItem, 0, len(items))
	for _, raw := range items {
		req.Agents = append(req.Agents, parseAgentBatchItem(raw, resolveTier))
	}
	return req, nil
}

func parseAgentBatchItem(raw any, resolveTier func(wsagent.AgentSpawnRequest) string) wsagent.AgentBatchItem {
	args, ok := raw.(map[string]any)
	if !ok {
		return wsagent.AgentBatchItem{Error: spawnBatchTool + ": item must be an object"}
	}
	if _, playbook := args["playbook"]; playbook {
		req, err := parseAgentPlaybookSpawn(args, true)
		if err != nil {
			return wsagent.AgentBatchItem{Error: err.Error()}
		}
		return wsagent.AgentBatchItem{Playbook: &req}
	}
	req, err := agentSpawnRequest(args, true)
	if err != nil {
		return wsagent.AgentBatchItem{Error: err.Error()}
	}
	req.Tier = resolveTier(req)
	return wsagent.AgentBatchItem{Spawn: &req}
}

func (s *Server) handleAgentBatch(ctx context.Context, id json.RawMessage, key string, caller wsagent.AgentCaller, args map[string]any) response {
	tiers := sync.OnceValues(func() (wsagent.AgentTiers, error) { return s.agents.AgentTiers(caller) })
	replyID := s.mailboxReplyID(key)
	req, err := parseAgentBatch(args, func(req wsagent.AgentSpawnRequest) string {
		return s.maybeRouteDynamicTier(ctx, key, replyID, caller.Harness, caller.Config, req, tiers)
	})
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	res, err := s.agents.AgentSpawnBatch(caller, req, s.renderAgentPlaybook)
	return agentBatchResponse(id, res, err)
}

func (s *Server) forwardAgentBatch(ctx context.Context, id json.RawMessage, key string, args map[string]any) response {
	trimmedKey := strings.TrimSpace(key)
	harness, cfg := s.playbookHarness(), s.sessionConfigOptions(trimmedKey)
	replyID := s.mailboxReplyID(trimmedKey)
	tiers := sync.OnceValues(func() (wsagent.AgentTiers, error) {
		var got wsagent.AgentTiers
		err := s.workerCall(ctx, "agent.tiers", struct{}{}, workerForwardTimeout, &got)
		return got, err
	})
	req, err := parseAgentBatch(args, func(req wsagent.AgentSpawnRequest) string {
		return s.maybeRouteDynamicTier(ctx, trimmedKey, replyID, harness, cfg, req, tiers)
	})
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	var res wsagent.AgentBatchResult
	err = agentRouteCapability(s.workerCall(ctx, spawnBatchTool, req, workerForwardTimeout, &res),
		"use individual agent.spawn or agent.spawn_playbook calls without collection")
	return agentBatchResponse(id, res, err)
}

func agentBatchResponse(id json.RawMessage, res wsagent.AgentBatchResult, err error) response {
	if err != nil {
		return agentFailure(id, spawnBatchTool, err)
	}
	return toolJSONResponse(id, res, nil)
}

func agentReleaseResponse(id json.RawMessage, collection string, err error) response {
	if err != nil {
		return agentFailure(id, collectionReleaseTool, err)
	}
	return toolJSONResponse(id, map[string]string{"id": collection}, nil)
}
