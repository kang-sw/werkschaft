package wsagent

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// BuiltinInstructionsPrefix marks a profile's instructions value that names
// an instruction text embedded in this binary ("builtin:<name>") instead of
// a file under the working root. A builtin profile cannot point at a file:
// its working root (a tracker store's clone, a bare ledger) holds none.
const BuiltinInstructionsPrefix = "builtin:"

// Tracker support profiles: one builtin profile per harness, since a
// profile fixes its backend. Each is an ordinary agent.profile.<name> key,
// so a project or global definition of the same name replaces it whole.
const (
	SupportProfileClaude = "tracker-support-claude"
	SupportProfilePi     = "tracker-support-pi"
	// supportInstructions is the builtin instruction text both share.
	supportInstructions = "tracker-support"
)

// SupportWSTools are the ws tools the support profiles allow: the tracker
// tools (tracker.show and tracker.ui draw in and drive the store's chat),
// the store's wiki tools, the read-only git search, playbook.read for the
// tracker playbook's grammar, and session compaction.
var SupportWSTools = []string{"tracker.query", "tracker.update", "tracker.show", "tracker.ui", "wiki.query", "wiki.update", "git.search", "playbook.read", "compact"}

// SupportClaudeTools are the built-in tools the Claude support profile
// allows: Agent alone, so the agent may spawn subagents. Claude applies the
// launch's --tools and dontAsk allowlist to those subagents too, so they
// reach nothing the parent cannot (a subagent type whose every tool is
// outside the list is refused). Pi has no subagent tool and gets none.
var SupportClaudeTools = []string{"Agent"}

// Search answer profiles use only harness-native read tools. The answer
// service caps overrides and scopes Claude's rules at launch.
const (
	SearchAnswerProfileClaude = "search-answer-claude"
	SearchAnswerProfilePi     = "search-answer-pi"
)

// Lead profiles: one builtin profile per harness for the hosted lead
// sessions the dashboard spawns (Profile.Lead). A project or global
// definition of the same name replaces one whole, as for any profile.
const (
	LeadProfileClaude = "lead-claude"
	LeadProfilePi     = "lead-pi"
	LeadProfileAgy    = "lead-agy"
	LeadProfileCodex  = "lead-codex"
)

// LeadProfileFor is the builtin lead profile of a harness, "" for a harness
// that has none.
func LeadProfileFor(backend string, registries ...map[string]BackendRegistration) string {
	if len(registries) > 0 {
		return registries[0][backend].LeadProfile
	}
	return builtinRegistration(backend).LeadProfile
}

// workerWorkflowTools are shared by hosted workers with workflow access.
var workerWorkflowTools = append(append([]string{
	"git.status", "git.diff", "git.log", "git.merge_base", "git.merge_plan", "git.commit",
	"git.resolve_impl_branch", "tickets.create_empty", "tickets.verify", "compact", "prepare", "agenda.set", "agenda.list",
}, ExecWSTools...),
	"tickets.query", "tickets.acquire", "tickets.release", "tickets.close", "agenda.clear",
	"tickets.move", "tickets.checklist", "note.query", "fs.edit", "fs.write",
	"playbook.read", "playbook.render", "path.generate", "route.resolve_implement",
)

// ChildSafeWSTools is the single harness-neutral allowlist of harmless ws MCP
// tools pre-approved for spawned children: read-only queries, or writes scoped
// to the ws cache, generated paths, or the child's own mailbox and session
// todo list, plus native compaction and transcript reads for owned sessions. Mutating repository,
// ticket, note, worktree, whiteboard, config, and orchestration tools stay
// excluded; workdir-write children keep their existing behavior for those.
var ChildSafeWSTools = []string{
	"doc", "do",
	"fs.read", "fs.grep", "fs.list", "fs.glob", "code.symbols",
	"whiteboard.query", "whiteboard.read_referenced",
	"path.generate",
	"path.write",
	"tickets.query",
	"tickets.template",
	"tickets.checklist",
	"tickets.verify",
	"config.resolve_agent", "config.get", "config.list",
	"infra.read",
	"convention.read",
	"playbook.read",
	"note.query",
	"rationale.query",
	"git.status",
	"git.diff",
	"git.log",
	"git.merge_base",
	"git.merge_plan",
	"git.resolve_impl_branch",
	"api.list",
	"project_tree",
	"runtime.read",
	"compact",
	"prepare",
	// Self-scoped history reads: the caller's own retained transcript or an
	// owned descendant's, never another session's.
	"transcript.search",
	"transcript.read",
	"review.marker",
	"review.receipt",
	// agent.spawn_playbook: the spawn gate caps a child's authority at its own
	// level, so a read-only child can only start read-only explorers.
	AgentSpawnPlaybookTool,
	"mailbox.send",
	"mailbox.recv",
	"mailbox.history",
	"mailbox.read",
	"mailbox.recipients",
	"todo.list",
	"todo.read",
	"todo.add",
	"todo.check",
	"todo.erase",
	"todo.clear",
	"todo.reorder",
}

// childSafeWSToolsFor projects the read-only harness approvals. The executor
// profiles need their exact tools, including board updates. Only MCP can admit
// them against the daemon-issued marker and current binding. The private
// silent.board profile (without "compact") keeps its exact six tools too.
func childSafeWSToolsFor(p Profile) []string {
	if slices.Equal(p.WSTools, BoardSidecarWSTools) || slices.Equal(p.WSTools, boardSidecarPrivateWSTools) {
		return slices.Clone(p.WSTools)
	}
	if len(p.WSTools) == 0 {
		return slices.Clone(ChildSafeWSTools)
	}
	out := make([]string, 0, len(ChildSafeWSTools))
	for _, name := range ChildSafeWSTools {
		if slices.Contains(p.WSTools, name) {
			out = append(out, name)
		}
	}
	return out
}

// AgentWSTools are the common ws tools every agent.spawn child gets, on
// every harness: PiMiniLeadWSTools with agent.* in place of pi.*, the review
// ledger tools, the sage gate and stamp (a spawned ticket-handler runs them),
// plus ChildSafeWSTools. The child's authority does not select among them; a
// read-only child's ws-mcp refuses the mutating ones (EnvPermissionLevel).
// Listing is not authority: tickets.sage_stamp is also lead-only to a key, so a
// child reaches it only with a lead-scoped key (a worker-role playbook.render
// key), never its delegate-scoped agent key. worktree.acquire and
// worktree.release let a child lease its own pooled checkout instead of a raw
// git worktree add; they stay out of ChildSafeWSTools (a read-only Claude
// child's --allowedTools) and the read-only ws-mcp refuses them. curl and its
// job accessors stay out of it for the same reason: they need live writable
// authority, which ws-mcp checks on every listing and call.
var AgentWSTools = agentWSTools()

func agentWSTools() []string {
	out := slices.Clone(workerWorkflowTools)
	extra := append([]string{"agent.spawn", AgentSpawnPlaybookTool, AgentSpawnBatchTool, AgentCollectionReleaseTool, "agent.interrupt", "agent.grant", "agent.revoke", "agent.list", "agent.tiers", "review.stamp", "tickets.sage_gate", "tickets.sage_stamp", "worktree.acquire", "worktree.release", "fs.glob", curlWSTool, "curl.result", "curl.list", "curl.stop"}, slices.DeleteFunc(slices.Clone(CodexReadWSTools), func(name string) bool { return name == "fs.glob" })...)
	for _, name := range append(extra, ChildSafeWSTools...) {
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// AgentClaudeTools are a Claude agent.spawn child's native tools.
var AgentClaudeTools = []string{"Bash", "Read", "Edit", "Write", "Glob", "Grep"}

//go:embed instructions/tracker-support.md
var trackerSupportText string

//go:embed instructions/agent-worker-agy.md
var agyWorkerText string

//go:embed instructions/agent-worker-codex.md
var codexWorkerText string

// builtinInstructionTexts are the embedded instruction texts by name.
var builtinInstructionTexts = map[string]string{
	// Saved profiles still name this legacy builtin; new callers use the explore playbook.
	"explore":            "You are a read-only explorer. Investigate the assigned scope and report concrete findings with source paths. This builtin is deprecated; new callers use the explore playbook.",
	supportInstructions:  trackerSupportText,
	"agent-worker-agy":   agyWorkerText,
	"agent-worker-codex": codexWorkerText,
}

// BuiltinInstructionNames are the names a builtin: instructions value may
// take, sorted.
func BuiltinInstructionNames() []string {
	names := make([]string, 0, len(builtinInstructionTexts))
	for name := range builtinInstructionTexts {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// builtinInstructionName returns the name a builtin: instructions value
// carries, and whether the value is one.
func builtinInstructionName(value string) (string, bool) {
	name, ok := strings.CutPrefix(strings.TrimSpace(value), BuiltinInstructionsPrefix)
	return name, ok
}

// BuiltinProfiles is the builtin floor of the agent.profile.<name> family,
// keyed by full config key. A higher scope's profile of the same name
// replaces one whole.
func BuiltinProfiles() map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	for _, value := range builtinRegistrations() {
		for _, profile := range value.reg.Profiles {
			raw, err := json.Marshal(profile.Definition)
			if err != nil {
				panic(err)
			}
			out[ProfilePrefix+profile.Name] = raw
		}
	}
	return out
}

// builtinSupportProfiles returns support profiles in registration order: the
// first available harness remains the default selection.
func builtinSupportProfiles() []struct{ name, backend string } {
	var out []struct{ name, backend string }
	for _, value := range builtinRegistrations() {
		for _, profile := range value.reg.Profiles {
			if profile.Support {
				out = append(out, struct{ name, backend string }{profile.Name, value.name})
			}
		}
	}
	return out
}

func supportBuiltinProfile(name, backend string, tools []string) BuiltinProfileRegistration {
	return BuiltinProfileRegistration{
		Name: name,
		Definition: Profile{
			Description:  fmt.Sprintf("Tracker store support agent (%s): talks with the user about one tracker store from the store's chat card; reads the user's stores and local git repositories, and writes to its own store only when asked.", backend),
			Backend:      backend,
			Tools:        tools,
			WSTools:      SupportWSTools,
			Instructions: BuiltinInstructionsPrefix + supportInstructions,
		},
		Support: true,
	}
}

func agentWorkerBuiltinProfile(backend string, tools []string) BuiltinProfileRegistration {
	p := Profile{
		Description: fmt.Sprintf("Agent worker (%s): the internal profile of a child agent.spawn starts on this harness; its tier picks the model, its system prompt the instructions, and its authority the permission level.", backend),
		Backend:     backend,
		Tools:       tools,
		WSTools:     AgentWSTools,
	}
	if _, ok := builtinInstructionTexts[AgentWorkerProfile(backend)]; ok {
		p.Instructions = BuiltinInstructionsPrefix + AgentWorkerProfile(backend)
	}
	return BuiltinProfileRegistration{Name: AgentWorkerProfile(backend), Definition: p}
}

func searchAnswerBuiltinProfile(name, backend string, tools []string) BuiltinProfileRegistration {
	return BuiltinProfileRegistration{Name: name, Definition: Profile{
		Description: fmt.Sprintf("Search answer agent (%s): reads the session board snapshot and project files; no shell, write, or network tools. Project-root confinement is best effort, not a sandbox.", backend),
		Backend:     backend,
		Tools:       tools,
		WSTools:     []string{"compact"},
	}}
}

func leadBuiltinProfile(name, backend, permissionMode string) BuiltinProfileRegistration {
	return BuiltinProfileRegistration{Name: name, Definition: Profile{
		Description:    fmt.Sprintf("Hosted lead session (%s): a headless session the dashboard spawns on a worktree, with the user's own harness setup.", backend),
		Backend:        backend,
		Lead:           true,
		PermissionMode: permissionMode,
	}}
}
