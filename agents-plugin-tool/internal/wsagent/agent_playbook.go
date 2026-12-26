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
	// Owned gives an in-process caller the first turn's result. Only
	// ephemeral owners close the child. Never forwarded or persisted.
	Owned *OwnedTurn `json:"-"`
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
	// Admit can reject the minted key before Bind or any launch.
	Admit func(key string) error
	Bind  func(key string) string
}

// PlaybookNoMailboxMarker carries the playbook's opt-out through inline and
// file renders. The existing persisted system prompt retains it across restarts;
// older runners ignore this Markdown comment (T0).
const PlaybookNoMailboxMarker = "<!-- ws:playbook mailbox=false -->"

// PlaybookNoDelegatesMarker preserves the leaf-role boundary across restarts.
// Older runners ignore the comment (T0), just as for the mailbox marker.
const PlaybookNoDelegatesMarker = "<!-- ws:playbook delegates=false -->"

// playbookMetaPrefix opens PlaybookMetaMarker. It differs from the
// "<!-- ws:playbook " prefix of the opt-out markers, whose exact whole-line
// matching stays unchanged.
const playbookMetaPrefix = "<!-- ws:playbook-meta "

// PlaybookMetaMarker is the standalone display-only comment line a rendered
// playbook prompt carries so agent.spawn can record the playbook's bare stem
// and frontmatter role on Record (Record.Playbook, Record.Role). It never
// grants a credential or authority. Older runners ignore it (T0). It returns
// "" when stem is empty or either value is not a single token.
func PlaybookMetaMarker(stem, role string) string {
	stem, role = strings.TrimSpace(stem), strings.TrimSpace(role)
	if !playbookMetaToken(stem) || role != "" && !playbookMetaToken(role) {
		return ""
	}
	line := playbookMetaPrefix + "stem=" + stem
	if role != "" {
		line += " role=" + role
	}
	return line + " -->"
}

// ParsePlaybookMeta reads the first PlaybookMetaMarker line of system, as a
// whole trimmed line. ok is false when no well-formed marker is present.
func ParsePlaybookMeta(system string) (stem, role string, ok bool) {
	for _, line := range strings.Split(system, "\n") {
		line = strings.TrimSpace(line)
		body, found := strings.CutPrefix(line, playbookMetaPrefix)
		if !found {
			continue
		}
		body, found = strings.CutSuffix(body, " -->")
		if !found {
			continue
		}
		fields := strings.Fields(body)
		if len(fields) < 1 || len(fields) > 2 {
			continue
		}
		stem, found = strings.CutPrefix(fields[0], "stem=")
		if !found || !playbookMetaToken(stem) {
			continue
		}
		role = ""
		if len(fields) == 2 {
			role, found = strings.CutPrefix(fields[1], "role=")
			if !found || !playbookMetaToken(role) {
				continue
			}
		}
		return stem, role, true
	}
	return "", "", false
}

// playbookMetaToken accepts a bare stem or role: non-empty, at most 128
// bytes, letters, digits, '-', '_' and '.' only.
func playbookMetaToken(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

// PlaybookNoRepoContextMarker suppresses ambient repository context (worker
// notes and the checkout manuals index) for fresh-reader auditors across
// inline and file renders. Older runners ignore this Markdown comment (T0).
const PlaybookNoRepoContextMarker = "<!-- ws:playbook no-repo-context=true -->"

func noRepoContextPrompt(system string) bool {
	return slices.Contains(strings.Split(system, "\n"), PlaybookNoRepoContextMarker)
}

func playbookProfile(p Profile, system string) Profile {
	lines := strings.Split(system, "\n")
	if slices.Contains(lines, PlaybookNoDelegatesMarker) {
		// A delegating explore render keeps only agent.spawn_playbook; the
		// runner's admission (checkExploreDelegation) bounds its targets.
		scoped := exploreDelegateScopePrompt(system, lines)
		p.WSTools = slices.DeleteFunc(slices.Clone(p.WSTools), func(name string) bool {
			return name == "agent.spawn" || name == AgentSpawnBatchTool || (name == AgentSpawnPlaybookTool && !scoped)
		})
	}
	if slices.Contains(lines, PlaybookNoMailboxMarker) {
		p.WSTools = slices.DeleteFunc(slices.Clone(p.WSTools), func(name string) bool {
			return strings.HasPrefix(name, "mailbox.")
		})
	}
	switch {
	case slices.Contains(lines, PlaybookBoardExplorerMarker):
		p.WSTools = slices.Clone(BoardExplorerWSTools)
	case slices.Contains(lines, PlaybookBoardSidecarMarker):
		p.WSTools = slices.Clone(BoardSidecarWSTools)
	}
	return p
}

// Worker instructions live in a composed file, including on reattach. The
// narrowed profile preserves isolation without rereading that file. Both
// board roles use the explorer's native shell, file and plugin restrictions.
func boardExplorerSpec(spec StartSpec) bool {
	return spec.silentReport || boardExplorerPrompt(spec.SystemPrompt) || slices.Equal(spec.Profile.WSTools, BoardExplorerWSTools) ||
		slices.Equal(spec.Profile.WSTools, BoardSidecarWSTools)
}

func boardExplorerPrompt(system string) bool {
	lines := strings.Split(system, "\n")
	return slices.Contains(lines, PlaybookBoardExplorerMarker) || slices.Contains(lines, PlaybookBoardSidecarMarker)
}

// AgentPlaybookRenderer resolves the route from playbook metadata, then renders
// for the selected harness. The runner owns process and tier admission.
type AgentPlaybookRenderer func(AgentCaller, AgentPlaybookRef, func(tier string) (harness string, err error)) (AgentPlaybook, error)

func (r *Runner) ensureWorkerKey(rec Record) error {
	cwd := distinctLaunchCwd(rec.Root, rec.Cwd)
	if rec.PlaybookCredential == nil {
		return ensureKeyWithLaunchCwd(r.opts.Keys, rec.Root, rec.WSKey, cwd)
	}
	keys, ok := r.opts.Keys.(PlaybookChildKeyStore)
	if !ok {
		return badRequest("%s: playbook key store unavailable", AgentSpawnPlaybookTool)
	}
	return ensurePlaybookChildWithLaunchCwd(keys, rec.Root, rec.WSKey, *rec.PlaybookCredential, cwd)
}

type agentPlaybookLaunch struct {
	ref    AgentPlaybookRef
	render AgentPlaybookRenderer
	owned  *OwnedTurn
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
	}, &agentPlaybookLaunch{ref: ref, render: render, owned: req.Owned}, member)
}
