package wsagent

import (
	"slices"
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

// AgentPlaybookRef is a bare resource stem with an optional tier group and size.
type AgentPlaybookRef struct {
	Stem  string
	Group string
	Size  string
}

func (req *AgentPlaybookSpawnRequest) Validate() (AgentPlaybookRef, error) {
	const tool = AgentSpawnPlaybookTool
	spec, err := ParsePlaybookSpec(req.Playbook)
	if err != nil {
		return AgentPlaybookRef{}, badRequest("%s: %v", tool, err)
	}
	stem := spec.Stem
	if stem == "." || strings.Contains(stem, "..") || strings.ContainsAny(stem, "/\\ \t\r\n\x00") {
		return AgentPlaybookRef{}, badRequest("%s: playbook must be a bare stem, <stem>[:<group>][:<size>]", tool)
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return AgentPlaybookRef{}, badRequest("%s: prompt is required", tool)
	}
	if req.Authority == "" {
		req.Authority = string(PermissionReadOnly)
	} else if PermissionLevel(strings.TrimSpace(req.Authority)).rank() == 0 {
		return AgentPlaybookRef{}, badRequest("%s: authority must be read-only, workdir-write, or full", tool)
	}
	if stem != WebResearchPlaybookStem && strings.TrimSpace(req.Cwd) != "" && strings.TrimSpace(req.Worktree) != "" {
		return AgentPlaybookRef{}, badRequest("%s: give cwd or worktree, not both", tool)
	}
	return AgentPlaybookRef{Stem: stem, Group: spec.Group, Size: spec.Size}, nil
}

// PlaybookCredential records the scope and policy lineage chosen at mint.
// The runner keeps it beside the key so a cold start can recover pruned keys.
type PlaybookCredential struct {
	Scope      string `json:"scope"`
	SpawnerKey string `json:"spawner_key"`
	Parented   bool   `json:"parented,omitempty"`
}

// AgentPlaybook is the prepared system prompt. Bind supplies the launch prompt once the child key is known.
type AgentPlaybook struct {
	WebResearchOnly bool
	Role            string
	Bind            func(key string) string
}

// PlaybookNoMailboxMarker carries the playbook's opt-out through inline and
// file renders. The existing persisted system prompt retains it across restarts;
// older runners ignore this Markdown comment (T0).
const PlaybookNoMailboxMarker = "<!-- ws:playbook mailbox=false -->"

// PlaybookNoDelegatesMarker preserves the leaf-role boundary across restarts.
// Older runners ignore the comment (T0), just as for the mailbox marker.
const PlaybookNoDelegatesMarker = "<!-- ws:playbook delegates=false -->"

// PlaybookNoRepoContextMarker suppresses ambient repository context (worker
// notes and the checkout manuals index) for fresh-reader auditors across
// inline and file renders. Older runners ignore this Markdown comment (T0).
const PlaybookNoRepoContextMarker = "<!-- ws:playbook no-repo-context=true -->"

func noRepoContextPrompt(system string) bool {
	return slices.Contains(strings.Split(system, "\n"), PlaybookNoRepoContextMarker)
}

func playbookProfile(p Profile, system string) Profile {
	if slices.Contains(strings.Split(system, "\n"), PlaybookNoDelegatesMarker) {
		p.WSTools = slices.DeleteFunc(slices.Clone(p.WSTools), func(name string) bool {
			return name == "agent.spawn" || name == AgentSpawnPlaybookTool || name == "agent.spawn_batch"
		})
	}
	if slices.Contains(strings.Split(system, "\n"), PlaybookNoMailboxMarker) {
		p.WSTools = slices.DeleteFunc(slices.Clone(p.WSTools), func(name string) bool {
			return strings.HasPrefix(name, "mailbox.")
		})
	}
	return p
}

// AgentPlaybookRenderer resolves the route from playbook metadata, then renders
// for the selected harness. The runner owns process and tier admission.
type AgentPlaybookRenderer func(AgentCaller, AgentPlaybookRef, func(tier string) (harness string, err error)) (AgentPlaybook, error)

func (r *Runner) ensureWorkerKey(rec Record) error {
	if rec.PlaybookCredential == nil {
		return r.opts.Keys.Ensure(rec.Root, rec.WSKey)
	}
	keys, ok := r.opts.Keys.(PlaybookChildKeyStore)
	if !ok {
		return badRequest("%s: playbook key store unavailable", AgentSpawnPlaybookTool)
	}
	return keys.EnsurePlaybookChild(rec.Root, rec.WSKey, *rec.PlaybookCredential)
}

type agentPlaybookLaunch struct {
	ref    AgentPlaybookRef
	render AgentPlaybookRenderer
}

// AgentSpawnPlaybook starts a child using the same admission and launch as plain spawn.
func (r *Runner) AgentSpawnPlaybook(caller AgentCaller, req AgentPlaybookSpawnRequest, render AgentPlaybookRenderer) (AgentSpawnResult, error) {
	return r.agentSpawnPlaybook(caller, req, render, nil)
}

func (r *Runner) agentSpawnPlaybook(caller AgentCaller, req AgentPlaybookSpawnRequest, render AgentPlaybookRenderer, member *collectionMember) (AgentSpawnResult, error) {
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
	}, &agentPlaybookLaunch{ref: ref, render: render}, member)
}
