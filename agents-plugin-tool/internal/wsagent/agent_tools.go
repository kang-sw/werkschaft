package wsagent

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// AgentWorkerProfile is the internal builtin profile an agent.spawn child
// of backend runs.
func AgentWorkerProfile(backend string) string { return "agent-worker-" + backend }

func isAgentWorkerProfile(name string) bool {
	// Reserve the internal namespace even for an unregistered backend:
	// compatibility spawn paths must never bypass agent.spawn admission.
	return strings.HasPrefix(name, "agent-worker-")
}

// RemovesSubagents reports whether rec's launches remove the harness's
// native subagent tool (StartSpec.RemoveSubagents), so that it delegates
// through agent.spawn alone: a hosted lead and an agent.spawn child do.
// The internal and dashboard profiles that rely on the native tool (the
// Claude tracker support profile, whose only tool it is) keep it.
func RemovesSubagents(rec Record) bool {
	return rec.Lead || isAgentWorkerProfile(rec.Profile)
}

// MaxSpawnWidth caps an agent's awake direct children; a sleeping child
// does not count, and a wake through Deliver ignores the cap.
const MaxSpawnWidth = 99

// DefaultChildWaitingDays is wsconfig.ItemAgentChildWaitingDays's builtin
// default.
const DefaultChildWaitingDays = 15

// EnvPermissionLevel carries a spawned child's authority to its attached
// ws-mcp, which refuses the mutating ws tools for read-only. Blank is none.
const EnvPermissionLevel = "WS_MCP_PERMISSION_LEVEL"

// systemPromptFile is the session directory's copy of an agent.spawn
// system prompt (Record.SystemPrompt).
const systemPromptFile = wsdashboard.SessionSystemPromptFileName

// maxSystemPrompt bounds a system_prompt_path read.
const maxSystemPrompt = 1 << 20

// AgentCaller is the agent.* caller: the parent a spawn records, and the
// root, directory, harness and config its tier and cwd resolve in.
type AgentCaller struct {
	Parent ParentRef
	// Root anchors the child's mail and config; WorkDir (empty: Root) is
	// what a relative cwd, worktree or system_prompt_path is joined to.
	Root    string
	WorkDir string
	// Harness is the caller's own harness: a bare tier resolves there. A
	// lead's comes from its connection's detection, so it selects tiers
	// only and never admits a worker.
	Harness string
	// RootLeadHarness is the tree root harness; empty uses in-memory ancestry.
	RootLeadHarness string
	// TierBundle is the tier bundle slug the caller itself was launched
	// from (its Record.TierBundle), paired with Harness for bundle-first
	// @caller routing. Empty makes the runner read the caller's own
	// in-memory record (Runner.LaunchTierBundle); a caller with no bundle
	// resolves harness-only.
	TierBundle string
	// RootLeadTierBundle is the stamped copy of the root lead's TierBundle
	// (Record.RootLeadTierBundle). It is read only when the root lead's
	// record is unreachable through in-memory ancestry; a reachable root's
	// current TierBundle always wins (Runner.RootLeadTierBundle).
	RootLeadTierBundle string
	// VerifiedBackend is the backend the caller is verified to run on: a
	// daemon-hosted lead's own record backend, or a token holder's record
	// backend. Empty is no verified binding, which a backend registered
	// with a cross-harness refusal treats as another harness (admitWorker).
	// A spawn stamps it on the child (Record.SpawnerBackend).
	VerifiedBackend string
	// Config is where agents.tier and agent.tier_aliases are read.
	Config wsconfig.Options
	// PolicyKey is the caller's own ws session key. A child's key inherits
	// the caller's session-scope config through it (ChildKeyStore); empty
	// mints an independent key.
	PolicyKey string
	// AllowedTools is the launched worker's MCP allowlist on the token path.
	AllowedTools string
	// ParentWorkflowMode is the trusted deny-only workflow restriction the
	// caller's MCP connection captured (its workflowMode().ID in
	// internal/mcp), propagated to every child this caller spawns. It is
	// server-side state only, never a tool argument. Only a mode that hides
	// software-workflow tools restricts; wsflow or empty is legacy.
	ParentWorkflowMode wsflowmode.ModeID
	// holder is a token holder's own record (a nested spawn): its depth
	// and tier cap the child's. Nil for a lead.
	holder *Record
}

// LeadCaller is a lead session's agent.* caller: replyID is the lead's
// mailbox reply-id, the parent its children record. It carries no
// VerifiedBackend; a daemon-hosted lead's server sets it from the lead's
// own record.
func LeadCaller(replyID, root, harness string, cfg wsconfig.Options) AgentCaller {
	return AgentCaller{Parent: ParentRef{Kind: ParentLead, ReplyID: replyID}, Root: root, Harness: harness, Config: cfg}
}

// holderCaller is a token holder's agent.* caller.
func (r *Runner) holderCaller(rec Record) AgentCaller {
	cfg := r.opts.Config
	cfg.RepoRoot = rec.Root
	return AgentCaller{
		Parent:          ParentRef{Kind: ParentConversation, ReplyID: rec.ReplyID},
		Root:            rec.Root,
		WorkDir:         rec.workDir(),
		Harness:         rec.Backend,
		RootLeadHarness: r.RootLeadHarness(AgentCaller{holder: &rec, Harness: rec.Backend}),
		// The holder's own bundle and its root-lead stamp. RootLeadTierBundle
		// stays live-first: the stamp is a detached-ancestry fallback only.
		TierBundle:         rec.TierBundle,
		RootLeadTierBundle: rec.RootLeadTierBundle,
		VerifiedBackend:    rec.Backend,
		Config:             cfg,
		PolicyKey:          rec.WSKey,
		// A token descendant inherits its holder's restriction from the
		// holder record, so nested spawns stay gated across restarts even
		// when the forwarding worker's own connection reports no mode.
		ParentWorkflowMode: recordParentWorkflowMode(rec),
		holder:             &rec,
	}
}

func (c AgentCaller) base() string {
	if c.WorkDir != "" {
		return c.WorkDir
	}
	return c.Root
}

// AgentSpawnRequest is agent.spawn's arguments.
type AgentSpawnRequest struct {
	Prompt           string `json:"prompt"`
	Tier             string `json:"tier"`
	SystemPrompt     string `json:"system_prompt,omitempty"`
	SystemPromptPath string `json:"system_prompt_path,omitempty"`
	Authority        string `json:"authority"`
	Cwd              string `json:"cwd,omitempty"`
	Worktree         string `json:"worktree,omitempty"`
	Label            string `json:"label,omitempty"`
}

// AgentSpawnResult reports the child's mailbox address, status and optional launch warnings.
type AgentSpawnResult struct {
	Address  string   `json:"address"`
	Status   string   `json:"status"`
	Warnings []string `json:"warnings,omitempty"`
}

// AgentInterruptResult is agent.interrupt's answer: the child's status
// and the messages it had not taken yet, handed back.
type AgentInterruptResult struct {
	Address  string   `json:"address"`
	Status   string   `json:"status"`
	Returned []string `json:"returned"`
}

// AgentChild is one agent.list entry.
type AgentChild struct {
	ActiveExecJobs int    `json:"active_exec_jobs,omitempty"`
	Address        string `json:"address"`
	Label          string `json:"label,omitempty"`
	// Tier is <harness>.<tier>.
	Tier      string          `json:"tier"`
	Authority PermissionLevel `json:"authority,omitempty"`
	// State is AgentStatus's value.
	State     string `json:"state"`
	Model     string `json:"model,omitempty"`
	Effort    string `json:"effort,omitempty"`
	Cwd       string `json:"cwd,omitempty"`
	Held      int    `json:"held,omitempty"`
	Error     string `json:"error,omitempty"`
	CreatedAt string `json:"created_at"`
	// Activity carries the runner's compact-list inputs across the token route.
	Activity *AgentChildActivity `json:"activity,omitempty"`
	// Grants are the child's active capability grants.
	Grants []AgentGrantView `json:"grants,omitempty"`
	// SubtreeGrants are the active grants on the child's descendants, at
	// most maxSubtreeGrantRows; SubtreeGrantsMore counts the rest.
	SubtreeGrants     []AgentSubtreeGrant `json:"subtree_grants,omitempty"`
	SubtreeGrantsMore int                 `json:"subtree_grants_more,omitempty"`
}

type AgentChildActivity struct {
	LastActiveAt          string `json:"last_active_at,omitempty"`
	AwaitingReport        bool   `json:"awaiting_report,omitempty"`
	SettledInterruptError bool   `json:"settled_interrupt_error,omitempty"`
	// HasActiveDescendant reports a non-closed active descendant at any
	// depth (running, starting, background, live exec, pending work, an
	// awaited report, or an unsettled error). Additive on the token route;
	// cleared with Activity before agent-facing output.
	HasActiveDescendant bool `json:"has_active_descendant,omitempty"`
}

// AgentTierEntry is one spawnable tier and what it resolves to.
type AgentTierEntry struct {
	Tier     string `json:"tier"`
	Model    string `json:"model"`
	Effort   string `json:"effort,omitempty"`
	Provider string `json:"provider,omitempty"`
}

// AgentAliasEntry is one agent.tier_aliases entry: its target and, when
// the target is spawnable now, the model it resolves to; Error says why
// not.
type AgentAliasEntry struct {
	Alias  string `json:"alias"`
	Target string `json:"target"`
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
	Error  string `json:"error,omitempty"`
}

// AgentTiers is agent.tiers' answer: bare tiers on the caller's harness
// (Native), other harnesses' <harness>.<tier> (Ext), and the user's
// aliases.
type AgentTiers struct {
	Harness string            `json:"harness"`
	Native  []AgentTierEntry  `json:"native"`
	Ext     []AgentTierEntry  `json:"ext"`
	Aliases []AgentAliasEntry `json:"aliases"`
	// Unavailable names each registered worker harness no tier of which is
	// spawnable now, and why.
	Unavailable []string `json:"unavailable,omitempty"`
	// Routing is the agent.tier_routing graph this daemon resolves role
	// tiers and bundles through. A daemon without the graph omits it, so
	// its absence is how a caller detects that role tiers are unsupported.
	Routing *AgentRouting `json:"routing,omitempty"`
}

// AgentRouting is agent.tiers' routing section: whether role tiers resolve
// here, why the graph is unusable when it is not (Error), each bundle and
// node route with its trace, and the legacy aliases that shadow graph names.
type AgentRouting struct {
	Supported bool              `json:"supported"`
	Error     string            `json:"error,omitempty"`
	Bundles   []AgentRouteEntry `json:"bundles"`
	Routes    []AgentRouteEntry `json:"routes"`
	// Bare lists each bare size a project routing's "bare" map re-points, with
	// the trace and binding agent.spawn launches for it (Native follows it).
	Bare       []AgentRouteEntry `json:"bare,omitempty"`
	Collisions []string          `json:"collisions,omitempty"`
	// hiddenBare marks bare sizes whose route ends on a disabled harness so
	// Native follows the hidden route instead of exposing the caller slot.
	hiddenBare map[string]bool
}

// AgentRouteEntry is one routed tier: the token, its resolution trace, and
// the binding it spawns with now; Error says why it is not spawnable.
type AgentRouteEntry struct {
	Tier     string `json:"tier"`
	Trace    string `json:"trace,omitempty"`
	Harness  string `json:"harness,omitempty"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
	Error    string `json:"error,omitempty"`
	// Modes is the packaged role's effective workflow-mode visibility
	// (additive JSON, mirroring dashboardTierNode.Modes). It is set only
	// on packaged-role route entries; groups, user nodes, bundles and
	// bare sizes are unrestricted and carry none.
	Modes []string `json:"modes,omitempty"`
}

// TierHarnesses are the harness names a tier route or bundle may name: the
// built-in harnesses and every registered backend. A known harness that is
// unavailable stays valid in config and reports at resolution.
// Retained name check: stored tiers can still name Pi (TestRetiredPiTierRedirectsToWerk).
func TierHarnesses(registries ...map[string]BackendRegistration) []string {
	out := TierSelectableHarnesses(registries...)
	// The retired harness is still valid in stored routing graphs.
	retired := BackendPi
	if !slices.Contains(out, retired) {
		out = append(out, retired)
	}
	return out
}

// TierSelectableHarnesses are the harnesses an editor may offer for a new tier
// route or bundle: TierHarnesses without the retired legacy Pi harness that
// only stored routing graphs may still name.
func TierSelectableHarnesses(registries ...map[string]BackendRegistration) []string {
	seen := map[string]bool{}
	var out []string
	add := func(name string) {
		if name != "" && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	for _, name := range BuiltinHarnessNames() {
		add(name)
	}
	for _, reg := range registries {
		for _, name := range sortedRegistrationNames(reg) {
			add(name)
		}
	}
	return out
}

func sortedRegistrationNames(reg map[string]BackendRegistration) []string {
	names := make([]string, 0, len(reg))
	for name := range reg {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// tierGraph is the effective agent.tier_routing graph for caller: the
// packaged playbook roles (Options.TierRoles) with the user's overrides.
func (r *Runner) tierGraph(caller AgentCaller) (*wsconfig.TierGraph, error) {
	var roles []wsconfig.TierRole
	if r.opts.TierRoles != nil {
		var err error
		if roles, err = r.opts.TierRoles(); err != nil {
			return nil, fmt.Errorf("read packaged tier roles: %w", err)
		}
	}
	return wsconfig.LoadTierGraph(caller.Config, roles, TierHarnesses(r.opts.Backends))
}

// Worker discovery also checks provider readiness. Only an actual spawn
// refused for a provider can ask for background consent.
func (r *Runner) workerStartProviderGap(harness, provider string) string {
	why := r.workerProviderGap(harness, provider)
	if why != "" && provider == string(wscred.ProviderOpenAI) {
		requestPlanBackgroundConsent(r.opts.Backends[harness].Backend)
	}
	return why
}

func (r *Runner) workerProviderGap(harness, provider string) string {
	return workerProviderGap(r.opts.Backends, harness, provider)
}

func workerProviderGap(backends map[string]BackendRegistration, harness, provider string) string {
	if setup, ok := backends[harness].Backend.(workerSetup); ok {
		return setup.workerProviderGap(provider)
	}
	return ""
}

// noTierSlotError is a harness with no agents.tier model at a size.
type noTierSlotError struct{ harness, size string }

// Retained name check: stored tiers can still name Pi (TestRetiredPiTierRedirectsToWerk).
func (e noTierSlotError) Error() string {
	if e.harness == BackendWerk {
		return fmt.Sprintf("werk.%s has no usable model; set one with config.tune key \"agents.tier\" (harness \"werk\", tier \"%s\", and an exact model ID for its provider from the dashboard model picker)", e.size, e.size)
	}
	return fmt.Sprintf("%s.%s has no model in agents.tier (config.tune key \"agents.tier\" sets one)", e.harness, e.size)
}

// harnessSlot is the agents.tier model agent.spawn launches for harness at
// bare: the harness's own slot, with no cross-harness fallback. The slot runs
// on harness whatever backend the stored mapping carries (agent.spawn passes
// only its model), so the binding names harness as its backend: a stored
// backend naming another harness, or werk's omitted one (which a model such as
// anthropic/claude-haiku-4.5 must not turn into claude), cannot make
// config.resolve_agent or agent.tiers report what the spawn does not launch.
func (r *TierBindingResolver) harnessSlot(harness, bare string) (wsconfig.AgentTier, error) {
	if err := r.CheckHarness(harness); err != nil {
		return wsconfig.AgentTier{}, err
	}
	tiers, err := r.tierBindings(harness, bare)
	if err != nil {
		return wsconfig.AgentTier{}, fmt.Errorf("read agents.tier: %w", err)
	}
	mapping, ok := tiers[bare]
	if !ok {
		return mapping, noTierSlotError{harness, bare}
	}
	mapping.Backend = harness
	return mapping, nil
}

// Routed returns the binding agent.spawn launches for a routing-graph
// resolution, before harness availability: a bundle's own fields, a concrete
// decision-default model (ResolveDecision's unset default sets Model with no
// Bundle), else the resolved harness's agents.tier slot at the resolved
// size. It never falls back to another harness's slot, so a surface that
// reports it (render, config.resolve_agent) names what the spawn uses or
// fails as it does.
// Retained name check: stored tiers can still name Pi (TestRetiredPiTierRedirectsToWerk).
func (r *TierBindingResolver) Routed(res wsconfig.TierResolution) (wsconfig.AgentTier, error) {
	harness := TierRuntimeHarness(res.Harness)
	if err := r.CheckHarness(harness); err != nil {
		return wsconfig.AgentTier{}, err
	}
	if res.Bundle != "" {
		if res.Harness == BackendPi && !r.hasExactModel(res.Model) {
			return wsconfig.AgentTier{}, fmt.Errorf("bundle %q needs an exact OpenRouter model ID for werk; update its model in agent.tier_routing", res.Bundle)
		}
		return wsconfig.AgentTier{Backend: harness, Provider: res.Provider, Model: res.Model, Effort: res.Effort}, nil
	}
	if res.Model != "" {
		return wsconfig.AgentTier{Backend: harness, Provider: res.Provider, Model: res.Model, Effort: res.Effort}, nil
	}
	return r.harnessSlot(harness, res.Size)
}

// SpawnableHarness reports why agent.spawn cannot launch harness now for a
// caller verified on callerBackend ("" when it can): the availability check
// a routed tier's terminal harness passes. callerBackend "" is a caller with
// no verified binding.
func (r *Runner) SpawnableHarness(callerBackend, harness string) string {
	return r.spawnableHarness(callerBackend, harness)
}

// CallerRefusal is admitWorker's text for a worker on harness and a caller
// verified on callerBackend ("" is none): why the harness refuses that
// caller across harnesses, "" when it admits it. SpawnableHarness includes
// it; a surface that must not fall back past a refusal asks it alone.
func (r *Runner) CallerRefusal(callerBackend, harness string) string {
	if err := r.admitWorker(harness, callerBackend); err != nil {
		return err.Error()
	}
	return ""
}

// CallerBackend is the backend of the open conversation a ws-mcp connection
// is authenticated as, read from the runner's memory alone (no record file):
// conversation is the binding a hosted session token resolved to
// (wsdashboard.ProxyHello.Conversation), capability the worker capability
// token a launcher connection's environment carries (issueToken). A bound
// conversation decides alone; "" is an unbound connection, or one whose
// conversation is closed or unknown here. It is the verified caller backend
// (AgentCaller.VerifiedBackend) of an MCP server's admission decisions.
func (r *Runner) CallerBackend(conversation, capability string) string {
	rec, _ := r.callerRecord(conversation, capability)
	return rec.Backend
}

// CallerRootLeadHarness reads an authenticated caller's root harness from
// memory, including legacy records whose ancestry has not been stamped.
func (r *Runner) CallerRootLeadHarness(conversation, capability string) string {
	rec, ok := r.callerRecord(conversation, capability)
	if !ok {
		return ""
	}
	return r.RootLeadHarness(AgentCaller{holder: &rec, Harness: rec.Backend})
}

// CallerTierBundles reads an authenticated caller's own tier bundle and its
// root lead's bundle from memory, mirroring CallerRootLeadHarness: both are
// empty when the connection is unbound or closed. No session file is read.
func (r *Runner) CallerTierBundles(conversation, capability string) (callerBundle, leadBundle string) {
	rec, ok := r.callerRecord(conversation, capability)
	if !ok {
		return "", ""
	}
	return r.TierBundles(AgentCaller{holder: &rec, Harness: rec.Backend})
}

func (r *Runner) callerRecord(conversation, capability string) (Record, bool) {
	var c *conv
	if conversation != "" {
		r.mu.Lock()
		c = r.convs[conversation]
		r.mu.Unlock()
	} else if holder, _, err := r.tokenHolder(capability); err == nil {
		c = holder
	}
	if c == nil {
		return Record{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return Record{}, false
	}
	return c.rec, true
}

// HarnessAvailability serves interactive views without probing a subprocess.
func (r *Runner) HarnessAvailability(caller, harness string) (why string, known bool) {
	return r.registeredWorker(caller, harness), true
}

// rejectBareSpawnTier reads the caller policy, including inherited session overrides.
func (r *Runner) rejectBareSpawnTier(caller AgentCaller) bool {
	sessionReader, _ := r.opts.Keys.(wsconfig.SessionReader)
	resolver := wsconfig.NewResolver(caller.Config, map[string]string{wsconfig.ItemAgentRejectBareSpawnTier: "false"}, sessionReader, nil)
	value, err := resolver.Get(caller.PolicyKey, wsconfig.ItemAgentRejectBareSpawnTier)
	if err != nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(value.Value)) {
	case "true", "on", "1", "yes":
		return true
	default:
		return false
	}
}

// tierRefusal is a 400 naming why and every tier caller may spawn now.
func (r *Runner) tierRefusal(caller AgentCaller, resolver *TierBindingResolver, why string) error {
	valid := []string{}
	strict := r.rejectBareSpawnTier(caller)
	if list, err := r.agentTiers(caller, resolver); err == nil {
		for _, e := range list.Native {
			if !strict || wsconfig.NormalizedTier(e.Tier) == "" {
				valid = append(valid, e.Tier)
			}
		}
		for _, e := range list.Ext {
			valid = append(valid, e.Tier)
		}
		for _, a := range list.Aliases {
			if a.Error == "" {
				valid = append(valid, a.Alias)
			}
		}
		if list.Routing != nil {
			for _, b := range list.Routing.Bundles {
				if b.Error == "" {
					valid = append(valid, b.Tier)
				}
			}
		}
	}
	if len(valid) == 0 {
		return badRequest("agent.spawn: %s; no tier is spawnable now (agent.tiers says why)", why)
	}
	return badRequest("agent.spawn: %s; valid tiers: %s", why, strings.Join(valid, ", "))
}

// admissionRefusal is a process start refused because the conversation's
// authority is above its parent's current level: its input stays, and it
// stays asleep.
