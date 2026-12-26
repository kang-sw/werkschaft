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
	if _, cwd := args["cwd"]; cwd && strings.Split(req.Playbook, ":")[0] != wsagent.WebResearchPlaybookStem {
		if _, worktree := args["worktree"]; worktree {
			return req, fmt.Errorf("%s: give cwd or worktree, not both", spawnPlaybookTool)
		}
	}
	ref, err := req.Validate()
	if err == nil && ref.Stem == whiteboardExecutorPlaybook {
		err = fmt.Errorf("use whiteboard.execute to launch a board executor")
	}
	if err == nil && ref.Stem == whiteboardExplorePlaybook {
		err = fmt.Errorf("use whiteboard.explore to launch a board explorer")
	}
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
	resolve         func(string) (string, error)
	role            string
	webResearchOnly bool
	topLevelLead    bool
	boardPlaybook   string // only the two dedicated board handlers set this
	group           string // explicit tier group from the spec; "" keeps the playbook's role
	// callerPlaybook is the spawning holder's own playbook stem ("" for a
	// lead); a holder of the same scoped playbook only renders leaves.
	callerPlaybook string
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
	return s.renderInlinePlaybook(caller, ref, resolve, "")
}

func (s *Server) renderAgentPlaybookForExecutor(caller wsagent.AgentCaller, ref wsagent.AgentPlaybookRef, resolve func(string) (string, error)) (wsagent.AgentPlaybook, error) {
	if ref.Stem != whiteboardExecutorPlaybook || ref.Group != "" || ref.Size != "" {
		return wsagent.AgentPlaybook{}, fmt.Errorf("invalid whiteboard executor playbook")
	}
	inner, err := s.renderInlinePlaybook(caller, ref, resolve, whiteboardExecutorPlaybook)
	if err != nil {
		return wsagent.AgentPlaybook{}, err
	}
	if inner.Role != "worker" || inner.WebResearchOnly {
		return wsagent.AgentPlaybook{}, fmt.Errorf("whiteboard executor requires the worker role")
	}
	bind := inner.Bind
	inner.Bind = func(key string) string {
		return wsagent.PlaybookBoardSidecarMarker + "\n" + bind(key)
	}
	return inner, nil
}

func (s *Server) renderInlinePlaybook(caller wsagent.AgentCaller, ref wsagent.AgentPlaybookRef, resolve func(string) (string, error), boardPlaybook string) (wsagent.AgentPlaybook, error) {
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
	case "fresh-reader-audit":
		context = map[string]string{
			"TargetFiles": "the target paths or excerpts in the task prompt",
			"AuditScope":  "any scope hint in the task prompt, otherwise none specified",
		}
	}
	entry, found := s.lookupSession(key)
	inline := inlinePlaybookRender{resolve: resolve, group: ref.Group, topLevelLead: found && entry.isTopLevelLead(), boardPlaybook: boardPlaybook, callerPlaybook: caller.HolderPlaybook()}
	body, _, err := renderPlaybookBodyForCaller(s, key, profile, resources, ref.Stem, context,
		caller.Config, "", "", lang.Value, overrides, ref.Size, false, &inline)
	if err != nil {
		return wsagent.AgentPlaybook{}, err
	}
	return wsagent.AgentPlaybook{Role: inline.role, WebResearchOnly: inline.webResearchOnly, Bind: func(key string) string {
		if inline.webResearchOnly {
			return wsagent.PlaybookWebResearchOnlyMarker + "\n" + body
		}
		return body
	}}, nil
}

// loadPlaybook follows the role route to the harness that renders the body.
// Harness overlays may also declare tier metadata. A stable tier on an
// overlay can reuse the binding already resolved for it.
func (r *inlinePlaybookRender) loadPlaybook(name, harness, override string, load func(string) (wsrsrc.LoadedPlaybook, error)) (pb wsrsrc.LoadedPlaybook, destination, size string, err error) {
	if name == whiteboardExecutorPlaybook && r.boardPlaybook != name {
		return pb, "", "", fmt.Errorf("use whiteboard.execute to launch a board executor")
	}
	if name == whiteboardExplorePlaybook && r.boardPlaybook != name {
		return pb, "", "", fmt.Errorf("use whiteboard.explore to launch a board explorer")
	}
	seen := map[string]bool{}
	var lastTier string
	for {
		seen[harness] = true
		pb, err = load(harness)
		if err != nil {
			return pb, "", "", err
		}
		r.webResearchOnly = r.webResearchOnly || name == wsagent.WebResearchPlaybookStem || strings.EqualFold(pb.Meta.TierRole, wsagent.WebResearchTierRole)
		if strings.EqualFold(strings.TrimSpace(pb.Meta.Role), subleadPlaybookRole) {
			return pb, "", "", fmt.Errorf("playbook %q is a sublead; use playbook.render then agent.spawn", name)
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
