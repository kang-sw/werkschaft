package wsagent

import (
	"strings"
)

// AgentSpawnPlaybookTool is the MCP name and worker-token operation.
const AgentSpawnPlaybookTool = "agent.spawn_playbook"

// AgentPlaybookSpawnRequest carries only launch arguments across the token route.
type AgentPlaybookSpawnRequest struct {
	Playbook  string `json:"playbook"`
	Prompt    string `json:"prompt"`
	Authority string `json:"authority"`
	Cwd       string `json:"cwd,omitempty"`
	Worktree  string `json:"worktree,omitempty"`
	Label     string `json:"label,omitempty"`
}

// AgentPlaybookRef is a bare resource stem and an optional fixed size.
type AgentPlaybookRef struct {
	Stem string
	Size string
}

func (req *AgentPlaybookSpawnRequest) Validate() (AgentPlaybookRef, error) {
	const tool = AgentSpawnPlaybookTool
	stem, size, explicit := strings.Cut(req.Playbook, ":")
	if stem == "" || stem == "." || strings.Contains(stem, "..") || strings.ContainsAny(stem, "/\\ \t\r\n\x00") {
		return AgentPlaybookRef{}, badRequest("%s: playbook must be a bare stem or <stem>:<size>", tool)
	}
	if explicit {
		switch size {
		case "small", "medium", "large", "xlarge":
		default:
			return AgentPlaybookRef{}, badRequest("%s: playbook size must be small, medium, large, or xlarge", tool)
		}
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return AgentPlaybookRef{}, badRequest("%s: prompt is required", tool)
	}
	if req.Authority == "" {
		req.Authority = string(PermissionReadOnly)
	} else if PermissionLevel(strings.TrimSpace(req.Authority)).rank() == 0 {
		return AgentPlaybookRef{}, badRequest("%s: authority must be read-only, workdir-write, or full", tool)
	}
	if strings.TrimSpace(req.Cwd) != "" && strings.TrimSpace(req.Worktree) != "" {
		return AgentPlaybookRef{}, badRequest("%s: give cwd or worktree, not both", tool)
	}
	return AgentPlaybookRef{Stem: stem, Size: size}, nil
}

// AgentPlaybook is the prepared system prompt. Bind adds the credential in memory.
type AgentPlaybook struct {
	Role string
	Bind func(key string) string
}

// AgentPlaybookRenderer resolves the route from playbook metadata, then renders
// for the selected harness. The runner owns process and tier admission.
type AgentPlaybookRenderer func(AgentCaller, AgentPlaybookRef, func(tier string) (harness string, err error)) (AgentPlaybook, error)

type agentPlaybookLaunch struct {
	ref    AgentPlaybookRef
	render AgentPlaybookRenderer
}

// AgentSpawnPlaybook starts a child using the same admission and launch as plain spawn.
func (r *Runner) AgentSpawnPlaybook(caller AgentCaller, req AgentPlaybookSpawnRequest, render AgentPlaybookRenderer) (AgentSpawnResult, error) {
	ref, err := req.Validate()
	if err != nil {
		return AgentSpawnResult{}, err
	}
	if render == nil {
		render = r.opts.RenderAgentPlaybook
	}
	if render == nil {
		return AgentSpawnResult{}, badRequest("%s: playbook renderer unavailable", AgentSpawnPlaybookTool)
	}
	return r.agentSpawn(caller, AgentSpawnRequest{
		Prompt: req.Prompt, Authority: req.Authority, Cwd: req.Cwd, Worktree: req.Worktree, Label: req.Label,
	}, &agentPlaybookLaunch{ref: ref, render: render})
}
