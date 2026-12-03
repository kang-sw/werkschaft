package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

const spawnPlaybookTool = wsagent.AgentSpawnPlaybookTool

// parseAgentPlaybookSpawn also serves batch items, whose envelope owns the key
// and response format.
func parseAgentPlaybookSpawn(args map[string]any, item bool) (wsagent.AgentPlaybookSpawnRequest, error) {
	var req wsagent.AgentPlaybookSpawnRequest
	if item {
		if err := batchItemEnvelopeArg(args); err != nil {
			return req, err
		}
	}
	for name, value := range args {
		str, ok := value.(string)
		if !ok {
			return req, fmt.Errorf("%s: %s must be a string", spawnPlaybookTool, name)
		}
		switch name {
		case "playbook":
			req.Playbook = str
		case "prompt":
			req.Prompt = str
		case "authority":
			if strings.TrimSpace(str) == "" {
				return req, fmt.Errorf("%s: authority must be read-only, workdir-write, or full", spawnPlaybookTool)
			}
			req.Authority = str
		case "cwd":
			req.Cwd = str
		case "worktree":
			req.Worktree = str
		case "label":
			req.Label = str
		case "session_key", "format":
		default:
			return req, fmt.Errorf("%s: unknown argument %q", spawnPlaybookTool, name)
		}
	}
	if _, cwd := args["cwd"]; cwd {
		if _, worktree := args["worktree"]; worktree {
			return req, fmt.Errorf("%s: give cwd or worktree, not both", spawnPlaybookTool)
		}
	}
	_, err := req.Validate()
	return req, err
}

func (s *Server) forwardAgentPlaybook(ctx context.Context, id json.RawMessage, args map[string]any) response {
	req, err := parseAgentPlaybookSpawn(args, false)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	var res wsagent.AgentSpawnResult
	err = agentRouteCapability(s.workerCall(ctx, spawnPlaybookTool, req, workerForwardTimeout, &res), "use playbook.render then agent.spawn")
	return agentPlaybookSpawnResponse(id, res, args, true, err)
}

func agentPlaybookSpawnResponse(id json.RawMessage, res wsagent.AgentSpawnResult, args map[string]any, worker bool, err error) response {
	if err != nil {
		return agentFailure(id, spawnPlaybookTool, err)
	}
	if wantsJSON(args) {
		return toolJSONResponse(id, res, nil)
	}
	return toolTextResponse(id, formatAgentSpawn(res, worker), nil)
}

func agentPlaybookToolDefinition(key, format map[string]string) map[string]any {
	return map[string]any{
		"name":        spawnPlaybookTool,
		"description": "Spawn a child with an in-memory playbook and one session key. Use playbook.render for plan-reserving or sublead playbooks.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"session_key": key,
				"playbook":    stringProperty("<stem>[:<group>][:<size>]; group explore|implement|orchestrate|review|critique|design, size small|medium|large|xlarge. Tier-less playbooks need a size."),
				"prompt":      stringProperty("Child's first message."),
				"authority":   stringProperty("read-only (default), workdir-write or full; capped at your own level."),
				"cwd":         stringProperty("Working directory, absolute or relative to the session's root. Excludes worktree."),
				"worktree":    stringProperty("Acquired worktree as cwd+root, absolute or relative to the session's root. Excludes cwd."),
				"label":       stringProperty("User-facing label; workflow.lang or prompt line."),
				"format":      format,
			},
			"required": []string{"session_key", "playbook", "prompt"},
		},
	}
}

// RenderAgentPlaybook prepares a token holder's render inside the daemon. The
// holder's record and key supply the caller identity to the shared renderer.
func RenderAgentPlaybook(env []string, render HostedRender, caller wsagent.AgentCaller, ref wsagent.AgentPlaybookRef, resolve func(string) (string, error)) (wsagent.AgentPlaybook, error) {
	s, release, err := hostedRenderServer(env, caller.Root, render, caller.PolicyKey)
	if err != nil {
		return wsagent.AgentPlaybook{}, err
	}
	defer release()
	return s.renderAgentPlaybook(caller, ref, resolve)
}

type inlinePlaybookRender struct {
	resolve func(string) (string, error)
	role    string
	group   string // explicit tier group from the spec; "" keeps the playbook's role
}

// groupRecommendedTier is roleRecommendedTier with an explicit tier group: a
// group replaces the playbook's role node, so the tier is <group>:<size>.
// Without a group, or for a caller that does not delegate through the daemon,
// it is exactly roleRecommendedTier.
func groupRecommendedTier(daemonAgents bool, group, role, size string) string {
	group, size = strings.TrimSpace(group), strings.TrimSpace(size)
	if group == "" || !daemonAgents || size == "" {
		return roleRecommendedTier(daemonAgents, role, size)
	}
	return group + ":" + size
}

// requirePlaybookSize refuses an explicit group on a playbook that declares no
// default size and was given none.
func requirePlaybookSize(name, group, size string) error {
	if size == "" {
		if group != "" {
			return fmt.Errorf("playbook %q declares no tier; a size is required: pass %s:%s:<size>", name, name, group)
		}
		return fmt.Errorf("playbook %q declares no tier; pass %s:<size>", name, name)
	}
	return nil
}

func (s *Server) renderAgentPlaybook(caller wsagent.AgentCaller, ref wsagent.AgentPlaybookRef, resolve func(string) (string, error)) (wsagent.AgentPlaybook, error) {
	key := caller.PolicyKey
	resources, err := s.resolveRsrcRoot("")
	if err != nil {
		return wsagent.AgentPlaybook{}, err
	}
	profile, err := s.callerPlaybookProfile(key)
	if err != nil {
		return wsagent.AgentPlaybook{}, err
	}
	overrides, err := buildOverrideLookup(s, key)
	if err != nil {
		return wsagent.AgentPlaybook{}, err
	}
	resolver := s.sessionResolver(key, nil)
	lang, err := resolver.Get(key, wsconfig.ItemWorkflowLang)
	if err != nil {
		return wsagent.AgentPlaybook{}, err
	}
	var context map[string]string
	switch ref.Stem {
	case "fresh-read-doc-auditor":
		context = map[string]string{"TargetFiles": "the target paths or excerpts in the task prompt"}
	case mailboxWaitPlaybookName:
		// This command is executed by the child, so it must use the child key.
		context = map[string]string{"MailboxWaitCommand": mailboxWaitCommandGeneric}
	}
	inline := inlinePlaybookRender{resolve: resolve, group: ref.Group}
	body, _, err := renderPlaybookBodyForCaller(s, key, profile, resources, ref.Stem, context,
		caller.Config, "", "", lang.Value, overrides, ref.Size, false, &inline)
	if err != nil {
		return wsagent.AgentPlaybook{}, err
	}
	return wsagent.AgentPlaybook{Role: inline.role, Bind: func(key string) string {
		return playbookCredential(key, "Use this key in all ws tool calls.") + body
	}}, nil
}

// loadPlaybook follows the role route to the harness that renders the body.
// Harness overlays may also declare tier metadata. A stable tier on an
// overlay can reuse the binding already resolved for it.
func (r *inlinePlaybookRender) loadPlaybook(name, harness, override string, load func(string) (wsrsrc.LoadedPlaybook, error)) (pb wsrsrc.LoadedPlaybook, destination, size string, err error) {
	seen := map[string]bool{}
	var lastTier string
	for {
		seen[harness] = true
		pb, err = load(harness)
		if err != nil {
			return pb, "", "", err
		}
		_, plan := renderPlanStem(name, nil, true)
		if plan != "" || strings.EqualFold(strings.TrimSpace(pb.Meta.Role), subleadPlaybookRole) {
			return pb, "", "", fmt.Errorf("playbook %q reserves a plan or sublead marker; use playbook.render then agent.spawn", name)
		}
		size = override
		if size == "" {
			size = strings.TrimSpace(pb.Meta.Tier)
		}
		if err := requirePlaybookSize(name, r.group, size); err != nil {
			return pb, "", "", err
		}
		tier := groupRecommendedTier(true, r.group, pb.Meta.TierRole, size)
		if tier == lastTier {
			break
		}
		destination, err = r.resolve(tier)
		if err != nil {
			return pb, "", "", err
		}
		if destination == harness {
			break
		}
		if seen[destination] {
			return pb, "", "", fmt.Errorf("playbook %q tier routing cycles across harness overlays", name)
		}
		lastTier, harness = tier, destination
	}
	r.role = pb.Meta.Role
	return pb, harness, size, nil
}
