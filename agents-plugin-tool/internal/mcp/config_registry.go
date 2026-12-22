package mcp

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

// Shared enum value slices used by both the config.* tools() schema literals
// (server.go tools()) and the configRegistry entries below, so schema
// construction and registry-driven validation/catalog projection always read
// the identical list. This is Phase 1 of 260814 (config-registry-extract): a
// pure internal refactor — nothing about tools/list schema shape or order
// changes, only where these enum values live.
var (
	onOffEnum             = []string{"on", "off"}
	sageReviewEnum        = []string{"off", "ask", "auto"}
	reviewPhaseEnum       = []string{"off", "lite", "full"}
	agentsTierEnum        = []string{"small", "medium", "large", "xlarge"}
	promptHarnessEnum     = append(wsagent.BuiltinHarnessNames(), "*")
	agentsTierHarnessEnum = append(wsagent.BuiltinHarnessNames(), "default")
	agentsTierScopeEnum   = []string{"project", "global"}
)

// profileEnum lists the workflow.profile values: the profile file suffixes
// the rsrc loader selects (<name>.<profile>.md). No shipped file carries the
// direct suffix, so direct reads the base playbooks.
var profileEnum = wsrsrc.ProfileNames

// workflowModeEnum lists the workflow.mode values in registry display
// order, derived from wsflowmode.List() so the registry, validation, and
// the production dashboard catalog always read the identical list.
var workflowModeEnum = workflowModeEnumValues()

func workflowModeEnumValues() []string {
	specs := wsflowmode.List()
	values := make([]string, 0, len(specs))
	for _, spec := range specs {
		values = append(values, string(spec.ID))
	}
	return values
}

// normalizeWorkflowMode validates a workflow.mode value against the mode
// registry exactly once, on its canonical trimmed, lower-cased form. The
// enum derived from List() is schema/catalog metadata (and the wording of
// the rejection below), not a second validation pass.
func normalizeWorkflowMode(value string) (string, error) {
	canonical := strings.ToLower(strings.TrimSpace(value))
	if !wsflowmode.IsValid(wsflowmode.ModeID(canonical)) {
		return "", fmt.Errorf("%s must be one of %s; got %q", wsconfig.ItemWorkflowMode, strings.Join(workflowModeEnum, ", "), value)
	}
	return canonical, nil
}

// configKeyEntry is the per-key config registry row: the single source of
// truth for a config.* knob's value schema, harness/no-agent applicability,
// and lead-authority requirement. It replaces what were previously four
// independently-scattered sources of the same information — the inline
// dispatch validators, the tuning-catalog's tools()-schema scrape
// (tuningFieldFromSchema), and the lead-only/session-key-required/
// no-agent-hidden gating tables' hardcoded config.* name lists — with one
// lookup surface.
//
// AllowedScopes/DefaultScope are deliberately NOT struct fields: they
// delegate to the existing wsconfig scope registry (wsconfig.GlobalOnly /
// wsconfig.DefaultScope) via the GlobalOnly/DefaultScope methods below, so
// this registry never duplicates wsconfig's scope declarations.
type configKeyEntry struct {
	// Key is the wsconfig item key this entry describes (or, for agents.tier
	// and prompt.<id>, the catalog knob id — neither is a registered
	// wsconfig item; see ResolverBacked).
	Key string
	// WriterTool is the MCP tool name that writes this key.
	WriterTool string
	// ResetTool is the MCP tool name that resets this key back to its
	// builtin/inherited default, or "" when no dedicated reset exists.
	ResetTool string
	// SelectorFields are non-value arguments (e.g. harness, scope, tier)
	// that narrow which slot a write/reset targets.
	SelectorFields []tuningField
	// ValueFields are the value-carrying arguments, validated against their
	// declared Enum (when non-empty) before a write is accepted.
	ValueFields []tuningField
	// HarnessApplicable marks knobs whose value varies per harness.
	HarnessApplicable bool
	// NoAgentVisible reports whether this knob stays visible in the
	// agentless wsflow (no-agent) tuning catalog and tool surface.
	NoAgentVisible bool
	// HideFromDiscovery omits a setting from config.list and lead-tune.
	// Direct calls and the dashboard catalog still use this registry row.
	HideFromDiscovery bool
	// Unimplemented marks a T0-reserved config key whose runtime feature or UI
	// is not yet shipped. Unimplemented automatically implies HideFromDiscovery
	// (omitted from config.list and lead-tune) while direct config.tune writes
	// remain allowed for dev/dogfood testing.
	Unimplemented bool
	// RequiresLeadAuthority marks knobs that require a lead-scoped session
	// key beyond the config.* prefix gate (today: the global-only
	// workflow-preference writers, whose entries derive it from
	// wsconfig.GlobalOnly, and workflow.whiteboard_enabled and
	// workflow.tracker_enabled, which set it explicitly because they resolve
	// through every scope).
	RequiresLeadAuthority bool
	// ResolverBacked reports whether this key is read/written through
	// wsconfig.Resolver.Get/Set/Unset. False only for agents.tier, which
	// writes structured AgentTier values via
	// wsconfig.SetAgentsTierForHarness directly rather than the resolver's
	// flat map[string]string overlay (260814 Phase 1 plan's
	// resolver-bypass finding: folding it in would be a resolver capability
	// extension, not a pure internal refactor).
	ResolverBacked bool
	// Declared is set for a key an adapter manifest declares (see
	// config_manifest.go); its type validates config.tune writes and its
	// DefaultScope replaces the wsconfig scope registry lookup.
	Declared *declaredConfigKey
	// Structured marks a key whose value is a JSON object stored in a config
	// file's structured_overrides member (the worktree.profile.<name> family)
	// rather than a string in overrides. It never has a session-scope value.
	Structured bool
	// Normalize, when set, checks a knob's trimmed value before config.tune
	// writes it and returns the value to store. Free-form knobs run it in
	// normalizeTuneScalar's free-form branch; workflow.mode (enum-valued)
	// runs it through that function's scoped workflow.mode branch instead
	// of the generic enum check.
	Normalize func(string) (string, error)
}

// HiddenFromDiscovery reports whether this setting is omitted from config.list
// and lead-tune discovery (explicitly hidden or T0-reserved unimplemented).
func (e configKeyEntry) HiddenFromDiscovery() bool {
	return e.HideFromDiscovery || e.Unimplemented
}

// GlobalOnly reports whether this key's writes are constrained to
// global/builtin scope. Delegates to wsconfig.GlobalOnly for resolver-backed
// keys; agents.tier is a compound writer with explicit project/global handling
// in config.tune, so it is not global-only.
func (e configKeyEntry) GlobalOnly() bool {
	if !e.ResolverBacked {
		return false
	}
	return wsconfig.GlobalOnly(e.Key)
}

// DefaultScope reports this key's declared default write scope. Delegates to
// wsconfig.DefaultScope for resolver-backed keys; agents.tier defaults to its
// project-scope compound writer.
func (e configKeyEntry) DefaultScope() wsconfig.Scope {
	if e.Declared != nil {
		return e.Declared.DefaultScope
	}
	if !e.ResolverBacked {
		return wsconfig.ScopeProject
	}
	return wsconfig.DefaultScope(e.Key)
}

// RepoScoped reports whether the committed repo scope can supply this key.
// Delegates to wsconfig.RepoScoped, the single implementation of the rule.
func (e configKeyEntry) RepoScoped() bool {
	return wsconfig.RepoScoped(e.Key, e.ResolverBacked)
}

// RepoKey is the key a committed repo-scope file stores this knob under. A
// harness-bucketed knob stores one entry per harness bucket, so its key names
// the bucket set (claude|codex|pi|agy|all, where all applies to every harness).
func (e configKeyEntry) RepoKey() string {
	if e.HarnessBucketed() {
		return e.Key + ".<" + strings.Join(harnessBuckets, "|") + ">"
	}
	return e.Key
}

// HarnessBucketed reports whether this knob stores one value per harness
// bucket under <Key>.<bucket> (see harnessBucketKey) and resolves through
// resolveHarnessBucketed. agents.tier is harness-applicable but not
// resolver-backed: its structured per-harness values have their own writer,
// so it never takes the bucket path.
func (e configKeyEntry) HarnessBucketed() bool {
	return e.HarnessStored() && !isCompactionKey(e.Key)
}

// HarnessStored is the write axis; compaction reads layer-major instead.
func (e configKeyEntry) HarnessStored() bool { return e.HarnessApplicable && e.ResolverBacked }

// harnessBuckets is the fixed set of harness buckets a harness-bucketed knob
// stores values under, in listing order. "all" is the stored spelling of the
// caller-facing "*" and applies to every harness.
var harnessBuckets = append(wsagent.BuiltinHarnessNames(), "all")

// orchestrateHarnessWhitelist is the set of harness names verified to support
// the nested spawn chain lead -> sub-lead -> worker -> delegate -> explore that
// the orchestrate profile runs. config.tune warns when workflow.profile
// orchestrate is written for a harness outside it (orchestrateWhitelistWarning).
// Seeded empty; a harness joins only after a probe completes the whole chain
// and the deepest result returns to the lead.
//
// Probe record:
//   - Claude Code 2.1.325, probed 2026-11-16: a level-1 and a level-2 subagent
//     below the lead have the Agent tool, a level-3 subagent has none, so a
//     worker's delegate cannot spawn explore. Stays off.
//   - Pi: off by ws's own cap, not a host limit. wsagent.MaxSpawnDepth = 2
//     (internal/wsagent/children.go) allows at most two levels below the lead,
//     and the pi.spawn description states it (internal/mcp/pi_forward.go).
//   - Codex CLI 0.160.0, probed 2026-11-16: at its defaults the chain stops
//     at the third level below the lead ("collab spawn failed: agent thread
//     limit reached"); with -c agents.max_threads=16 -c agents.max_depth=8
//     the full chain completes and the deepest result returns to the lead,
//     and agents.max_depth=8 alone still stops at the third level. Stays off
//     until the chain completes at the host's defaults.
//   - No other host probed.
var orchestrateHarnessWhitelist = map[string]bool{}

// orchestrateWhitelistWarning returns the one-line warning for writing
// workflow.profile orchestrate into harnessBucket ("*" or "all" means every
// harness bucket, a single name means that harness), or "" when every harness
// the write covers is in orchestrateHarnessWhitelist.
func orchestrateWhitelistWarning(harnessBucket string) string {
	var off []string
	for _, h := range harnessBuckets {
		if h == "all" {
			continue
		}
		covered := harnessBucket == "*" || harnessBucket == "all" || harnessBucket == h
		if covered && !orchestrateHarnessWhitelist[h] {
			off = append(off, h)
		}
	}
	if len(off) == 0 {
		return ""
	}
	verb, pron := "is", "it"
	if len(off) > 1 {
		verb, pron = "are", "them"
	}
	return fmt.Sprintf("warning: workflow.profile orchestrate is set for %s, which %s not verified to support nested subagent spawn (lead -> sub-lead -> worker -> delegate -> explore); sessions on %s may fail to run orchestrated flows.\n", strings.Join(off, ", "), verb, pron)
}

// harnessBucketKey is the stored key of key's value for one harness bucket;
// the caller-facing "*" is stored as "all".
func harnessBucketKey(key, harness string) string {
	if harness == "*" {
		harness = "all"
	}
	return key + "." + harness
}

// harnessBucketReadOrder lists the buckets a read for harness tries, in
// order: the harness's own bucket, then all. An unknown (empty) harness, or
// all itself, reads only all.
func harnessBucketReadOrder(harness string) []string {
	if harness == "" || harness == "*" || harness == "all" {
		return []string{"all"}
	}
	return []string{harness, "all"}
}

// resolveHarnessBucketed resolves a harness-bucketed knob bucket-major: each
// bucket in harnessBucketReadOrder through every scope the resolver reads
// (session, project, repo, global, then a builtin seeded on the bucket key),
// then the bare key through every scope and its builtin. The bare key holds
// legacy values stored before the knob was bucketed, read in the all
// position, and the knob's builtin default. An empty value is unset. It
// returns the stored key that answered.
func resolveHarnessBucketed(resolver *wsconfig.Resolver, sessionKey, key, harness string) (wsconfig.ResolvedValue, string, error) {
	for _, bucket := range harnessBucketReadOrder(harness) {
		bucketKey := harnessBucketKey(key, bucket)
		rv, err := resolver.Get(sessionKey, bucketKey)
		if err != nil {
			return wsconfig.ResolvedValue{}, "", err
		}
		if rv.Value != "" {
			return rv, bucketKey, nil
		}
	}
	rv, err := resolver.Get(sessionKey, key)
	if err != nil {
		return wsconfig.ResolvedValue{}, "", err
	}
	return rv, key, nil
}

// keepAwakeDuringTurnsKey types agent.keep_awake_during_turns as a boolean.
var keepAwakeDuringTurnsKey = declaredConfigKey{
	Key:          wsconfig.ItemAgentKeepAwakeDuringTurns,
	Type:         declaredTypeBoolean,
	Description:  keepAwakeDuringTurnsHelp,
	DefaultScope: wsconfig.ScopeGlobal,
	Default:      "false",
	DefaultValue: false,
}

// keepAwakeDuringTurnsHelp is the knob's help text in config.list.
const keepAwakeDuringTurnsHelp = "Keep this computer from idle system sleep while any hosted lead or spawned agent turn runs (builtin false). The dashboard daemon holds one idle-sleep assertion from the first live turn to the last, on macOS (the system caffeinate helper) and Windows; elsewhere it has no effect. Display sleep and sleep you ask for, including closing a laptop lid, stay under the operating system's control. Idle sessions, queued messages and background jobs outside a turn do not count. Applies at once to turns already running. Global-only."

var rejectBareSpawnTierKey = declaredConfigKey{
	Key:          wsconfig.ItemAgentRejectBareSpawnTier,
	Type:         declaredTypeBoolean,
	Description:  "When true, agent.spawn and plain agent.spawn_batch items reject bare small, medium, large, and xlarge tiers. Use role tiers or explicit harness prefixes, including @lead.<size>. Builtin false; defaults to global scope.",
	DefaultScope: wsconfig.ScopeGlobal,
	Default:      "false",
	DefaultValue: false,
}

var userMessagePreRouterKey = declaredConfigKey{
	Key:          wsconfig.ItemAgentUserMessagePreRouter,
	Type:         declaredTypeBoolean,
	Description:  "Deprecated compatibility key. It has no runtime effect; configure per-session user-message pre-router mode in Unified Session Controls instead. Retained as a global-only scalar so existing config files and config.tune/config.get/config.list callers continue to work.",
	DefaultScope: wsconfig.ScopeGlobal,
	Default:      "false",
	DefaultValue: false,
}

// tierRoutingDynamicKey types agent.tier_routing_dynamic as a boolean.
var tierRoutingDynamicKey = declaredConfigKey{
	Key:          wsconfig.ItemAgentTierRoutingDynamic,
	Type:         declaredTypeBoolean,
	Description:  tierRoutingDynamicHelp,
	DefaultScope: wsconfig.ScopeGlobal,
	Default:      "false",
	DefaultValue: false,
}

// tierRoutingDynamicHelp is the knob's help text in config.list.
const tierRoutingDynamicHelp = "Enable opt-in dynamic tier selection on agent.spawn using an ephemeral classifier call (builtin false). When true, agent.spawn asks the configured classifier to choose among the caller's allowed spawnable tiers and falls back deterministically to static tier resolution on timeout, error, or invalid output. Defaults to global scope."

// configRegistry holds the static per-key entries. The dynamic prompt.*
// family is not represented here — it is generated per discovered override
// point by promptKnobEntry at catalog-build time (see buildTuningCatalog).
var leadIdleTimeoutKey = declaredConfigKey{
	Key:          wsconfig.ItemHostedLeadIdleTimeoutSeconds,
	Type:         declaredTypeInteger,
	Minimum:      int64Ptr(0),
	Description:  "Seconds of true idle before a hosted lead automatically parks. Default 900 (15 minutes); 0 disables automatic parking. Active children and hosted exec jobs keep the lead awake. Explicit profile timeouts take precedence. Applied when resolving the lead profile.",
	DefaultScope: wsconfig.ScopeGlobal,
	Default:      "900",
	DefaultValue: int64(900),
}

var configRegistry = append(compactionConfigEntries(), []configKeyEntry{
	tierRoutingBadgesEntry(),
	tierRoutingTierBadgesEntry(),
	leadIdleTimeoutKey.entry(),
	computerUsePathKey.entry(),
	computerUseMirrorKey.entry(),
	{
		Key:        wsconfig.HostedPluginPackageKey,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "Daemon-launched processes use wsflow; ws is a deprecated alias. Omit when reset is true.",
			Enum:        []string{"ws", "wsflow"},
		}},
		NoAgentVisible:        true,
		RequiresLeadAuthority: wsconfig.GlobalOnly(wsconfig.HostedPluginPackageKey),
		ResolverBacked:        true,
	},
	{
		Key:        wsconfig.ItemWorkflowPreferSubagent,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "Desired mode: on or off. Omit when reset is true.",
			Enum:        onOffEnum,
		}},
		NoAgentVisible:        true,
		RequiresLeadAuthority: wsconfig.GlobalOnly(wsconfig.ItemWorkflowPreferSubagent),
		ResolverBacked:        true,
	},
	{
		Key:            wsconfig.ItemWorkflowPreferDiagram,
		WriterTool:     "config.tune",
		ResetTool:      "config.tune",
		SelectorFields: []tuningField{{Name: "scope", Description: "Storage scope; defaults to global.", Enum: wsconfig.ScopeSchemaEnum()}},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "Desired mode: on or off. Omit when reset is true.",
			Enum:        onOffEnum,
		}},
		NoAgentVisible: true,
		ResolverBacked: true,
	},
	{
		Key:            wsconfig.ItemWorkflowWhiteboardLogEmoji,
		WriterTool:     "config.tune",
		ResetTool:      "config.tune",
		SelectorFields: []tuningField{{Name: "scope", Description: "Storage scope; defaults to global.", Enum: wsconfig.ScopeSchemaEnum()}},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "Desired mode: on or off. Omit when reset is true.",
			Enum:        onOffEnum,
		}},
		NoAgentVisible: true,
		ResolverBacked: true,
	},
	{
		Key:        wsconfig.ItemWorkflowWhiteboardEnabled,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{
			{
				Name:        "harness",
				Description: "Harness bucket the value applies to. When omitted, defaults to the current session's detected harness. Use * explicitly for every harness (all).",
				Enum:        promptHarnessEnum,
			},
			{
				Name:        "scope",
				Description: "Storage scope. When omitted the write lands in the item's declared default scope (global).",
				Enum:        wsconfig.ScopeSchemaEnum(),
			},
		},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "Desired mode: on or off. Omit when reset is true.",
			Enum:        onOffEnum,
		}},
		HarnessApplicable: true,
		NoAgentVisible:    true,
		// A lead-only knob at every scope: it shapes the lead's own channel
		// to the user, so a write needs a lead session_key.
		RequiresLeadAuthority: true,
		ResolverBacked:        true,
	},
	{
		Key:        wsconfig.ItemWorkflowTrackerEnabled,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{
			{
				Name:        "harness",
				Description: "Harness bucket the value applies to. When omitted, defaults to the current session's detected harness. Use * explicitly for every harness (all).",
				Enum:        promptHarnessEnum,
			},
			{
				Name:        "scope",
				Description: "Storage scope. When omitted the write lands in the item's declared default scope (global).",
				Enum:        wsconfig.ScopeSchemaEnum(),
			},
		},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "Desired mode: on or off. Omit when reset is true.",
			Enum:        onOffEnum,
		}},
		HarnessApplicable: true,
		NoAgentVisible:    true,
		// A lead-only knob at every scope: it shapes the lead's own
		// recording habit, so a write needs a lead session_key.
		RequiresLeadAuthority: true,
		ResolverBacked:        true,
	},
	{
		Key:        wsconfig.ItemMCPCodeMode,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{
			{
				Name:        "harness",
				Description: "Harness bucket the value applies to. When omitted, defaults to the current session's detected harness. Use * explicitly for every harness (all).",
				Enum:        promptHarnessEnum,
			},
			{
				Name:        "scope",
				Description: "Storage scope. When omitted the write lands in the item's declared default scope (global).",
				Enum:        wsconfig.ScopeSchemaEnum(),
			},
		},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "on lists compact orchestration and active execution tools at the next connection start; off keeps ordinary tool discovery. Omit when reset is true.",
			Enum:        onOffEnum,
		}},
		HarnessApplicable:     true,
		NoAgentVisible:        true,
		RequiresLeadAuthority: true,
		ResolverBacked:        true,
	},
	{
		Key:        wsconfig.ItemExecNativeToolRemoval,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{
			{
				Name:        "harness",
				Description: "Harness bucket the value applies to. When omitted, defaults to the current session's detected harness. Use * explicitly for every harness (all).",
				Enum:        promptHarnessEnum,
			},
			{
				Name:        "scope",
				Description: "Storage scope. When omitted the write lands in the item's declared default scope (global).",
				Enum:        wsconfig.ScopeSchemaEnum(),
			},
		},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "on removes a dashboard-hosted session's native shell and background process tools at its next process start, in favour of the ws exec tools; off keeps them. Omit when reset is true.",
			Enum:        onOffEnum,
		}},
		HarnessApplicable: true,
		// Agentless ws-mcp has no exec tools, so the switch has nothing to
		// act on there.
		NoAgentVisible: false,
		// A lead-only knob: it changes what every hosted session of the
		// harness can run, so a write needs a lead session_key.
		RequiresLeadAuthority: true,
		ResolverBacked:        true,
	},

	{
		Key:        wsconfig.ItemFSNativeToolRemoval,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{
			{
				Name:        "harness",
				Description: "Harness bucket the value applies to. When omitted, defaults to the current session's detected harness. Use * explicitly for every harness (all).",
				Enum:        promptHarnessEnum,
			},
			{
				Name:        "scope",
				Description: "Storage scope. When omitted the write lands in the item's declared default scope (global).",
				Enum:        wsconfig.ScopeSchemaEnum(),
			},
		},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "on (default) removes the native file tools (Claude: Read, Write, Edit, Grep, Glob, MultiEdit; Pi: its built-in file tools) of a dashboard-hosted Claude or Pi session at its next process start, in favour of the ws fs.* tools, only on a harness version verified for the removal; Codex, AGY and Werk are unaffected (Werk already uses daemon-only file tools); off keeps them. Omit when reset is true.",
			Enum:        onOffEnum,
		}},
		HarnessApplicable: true,
		// Like exec removal, this hosted-process switch has no effect on an
		// agentless server; retain the sibling visibility and lead authority.
		NoAgentVisible: false,
		// A lead-only knob: it changes what every hosted session of the
		// harness can run, so a write needs a lead session_key.
		RequiresLeadAuthority: true,
		ResolverBacked:        true,
	},
	{
		Key:        wsconfig.ItemAgentQuotaContinuation,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{
			{
				Name:        "harness",
				Description: "Harness bucket the value applies to. When omitted, defaults to the current session's detected harness. Use * explicitly for every harness (all).",
				Enum:        promptHarnessEnum,
			},
			{
				Name:        "scope",
				Description: "Storage scope. When omitted the write lands in the item's declared default scope (global).",
				Enum:        wsconfig.ScopeSchemaEnum(),
			},
		},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "off keeps post-usage-limit continuation manual per session; auto schedules a continuation turn automatically after a hosted lead hits a usage limit. Omit when reset is true.",
			Enum:        []string{"off", "auto"},
		}},
		HarnessApplicable: true,
		NoAgentVisible:    true,
		// A lead-only knob: it controls whether hosted lead sessions
		// automatically schedule continuation turns after usage limits.
		RequiresLeadAuthority: true,
		ResolverBacked:        true,
	},
	{
		Key:        wsconfig.ItemAgentWorkerSupervisor,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{
			{
				Name:        "harness",
				Description: "Harness bucket of the watched workers. When omitted, defaults to the current session's detected harness. Use * explicitly for every harness (all).",
				Enum:        promptHarnessEnum,
			},
			{
				Name:        "scope",
				Description: "Storage scope. When omitted the write lands in the item's declared default scope (project).",
				Enum:        wsconfig.ScopeSchemaEnum(),
			},
		},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "on lets the daemon check a dashboard-hosted worker of the harness whose turn runs past 10 minutes with a small triage model, escalating to a medium model that may alert the parent lead about over-verification or polling loops; off (the default) runs no check. Omit when reset is true.",
			Enum:        onOffEnum,
		}},
		HarnessApplicable: true,
		// Agentless ws-mcp hosts no workers, so the switch has nothing to
		// act on there.
		NoAgentVisible: false,
		// A lead-only knob: it spends model calls on the lead's workers and
		// sends the lead alerts, so a write needs a lead session_key.
		RequiresLeadAuthority: true,
		ResolverBacked:        true,
	},
	{
		Key:        wsconfig.ItemWorkflowProfile,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{
			{
				Name:        "harness",
				Description: "Harness bucket the value applies to. When omitted, defaults to the current session's detected harness. Use * explicitly for every harness (all).",
				Enum:        promptHarnessEnum,
			},
			{
				Name:        "scope",
				Description: "Storage scope. When omitted the write lands in the item's declared default scope (global).",
				Enum:        wsconfig.ScopeSchemaEnum(),
			},
		},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "Desired profile: direct or orchestrate. Omit when reset is true.",
			Enum:        profileEnum,
		}},
		HarnessApplicable: true,
		NoAgentVisible:    true,
		// A lead-only knob at every scope: it shapes the lead's own
		// playbooks, so a write needs a lead session_key.
		RequiresLeadAuthority: true,
		ResolverBacked:        true,
	},
	{
		// T0 reservation (5556): registered for resolution and direct
		// config.tune writes, but Unimplemented keeps it hidden from
		// discovery and the live UI until launch-mode pinning lands.
		// Non-bucketed: the exact "workflow.mode" string at every scope.
		Key:        wsconfig.ItemWorkflowMode,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{{
			Name:        "scope",
			Description: "Storage scope. When omitted the write lands in the item's declared default scope (global).",
			Enum:        wsconfig.ScopeSchemaEnum(),
		}},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "Desired workflow mode: wsflow or vanilla. Omit when reset is true.",
			Enum:        workflowModeEnum,
		}},
		NoAgentVisible: true,
		Unimplemented:  true,
		// A lead-only knob at every scope, like workflow.profile: it
		// shapes the lead's own workflow, so a write needs a lead
		// session_key.
		RequiresLeadAuthority: true,
		ResolverBacked:        true,
		Normalize:             normalizeWorkflowMode,
	},
	{
		Key:        wsconfig.ItemBootstrapAlarm,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "Desired mode: on or off. Omit when reset is true.",
			Enum:        onOffEnum,
		}},
		NoAgentVisible:        true,
		RequiresLeadAuthority: wsconfig.GlobalOnly(wsconfig.ItemBootstrapAlarm),
		ResolverBacked:        true,
	},
	{
		// A free-form path list (no Enum), so config.tune keeps it as
		// written. Global-only, which is also what makes it lead-only.
		Key:        wsconfig.ItemAgentGitSearchRoots,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "Absolute directory paths joined with the platform path-list separator (: on POSIX, ; on Windows). Omit when reset is true.",
		}},
		NoAgentVisible:        true,
		RequiresLeadAuthority: wsconfig.GlobalOnly(wsconfig.ItemAgentGitSearchRoots),
		ResolverBacked:        true,
	},
	{Key: wslockremote.SyncExcludesConfigKey, WriterTool: "config.tune", ResetTool: "config.tune",
		ValueFields:    []tuningField{{Name: "value", Description: "JSON glob array unioned across global, repo, and project scopes, profile sync_excludes, and per-call sync_excludes; empty arrays retain inherited excludes. See ws/infra.read(name: \"exec-locked-setup\")."}},
		NoAgentVisible: true, ResolverBacked: true,
		Normalize: func(value string) (string, error) { _, err := wsconfig.ParseLockSyncExcludes(value); return value, err },
	},
	{
		Key:                   wslockremote.ProfilesConfigKey,
		WriterTool:            "config.tune",
		ResetTool:             "config.tune",
		ValueFields:           []tuningField{{Name: "value", Description: "JSON object mapping profile names to SSH host, remote_root, optional connection/sync/prune/probe settings, default_timeout_sec (0..604800; 0 means none; invocation timeout overrides), and optional runtime fields (control_transport, remote_links, remote_env, max_cpu_count, guard_processes, guard_process_globs, guard_override_file, fetch_excludes, fetch_includes, compression (auto default | fastest | default | better | off; zstd for tar_push sync_dirs and tar_pull fetch_paths); Windows profiles with explicit remote_bin_path should set os_hint:\"windows\" or control_transport:\"tunnel\"). guard_processes matches trimmed, case-insensitive basenames with trailing .exe stripped by literal equality and never reinterprets metacharacters. guard_process_globs is an opt-in Go path.Match list under the same normalization, checked after literals in configured order, and both lists coexist within 128 entries combined (for example guard_processes \"msbuild\" with guard_process_globs \"inspect*\" and \"tgv-*.exe\"). Both lists are validated at save, read, start, and pre-flight, rejecting null, wrong types, invalid or empty-normalized patterns, and universal catch-alls like *, **, *.exe, ?*, *? while allowing [*]. Nonempty guard_process_globs requires upgraded controller and worker binaries advertising both guard_processes and guard_wildcards tokens. Older readers ignore it, and older versions reject saving the entire map if any profile sets it while unrelated writes preserve the opaque JSON. On Linux an unreadable /proc/<pid>/exe falls back to 15-character comm. Global-only. Host pool: ~/.werkschaft/sys_lock_profile.json lanes.default.max_concurrent and optional elastic. See ws/infra.read(name: \"exec-locked-setup\")."}},
		NoAgentVisible:        true,
		RequiresLeadAuthority: true,
		ResolverBacked:        true,
		Normalize:             func(value string) (string, error) { return value, wslockremote.ValidateProfilesJSON(value) },
	},
	{
		Key:        wsconfig.ItemWerkEndpoints,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "JSON object mapping endpoint names to {base_url, kind}, with kind vllm or ollama. Store optional API keys with credential set local/<name>.",
		}},
		HideFromDiscovery:     true,
		RequiresLeadAuthority: true,
		ResolverBacked:        true,
		Normalize: func(value string) (string, error) {
			_, err := wsconfig.ParseWerkEndpoints(value)
			return value, err
		},
	},
	{
		// Free-form like agent.git_search_roots, checked by the parser
		// agent.spawn reads it with. Deprecated in favor of
		// agent.tier_routing, but still declared and resolved so an older
		// binary's write and an alias token keep working.
		Key:        wsconfig.ItemAgentTierAliases,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "Deprecated; prefer agent.tier_routing nodes and bundles. Whitespace-separated name=<harness>.<tier> pairs, for example \"mockup=werk.large quick=claude.small\"; tier is small, medium, large, or xlarge, and a name has no dot. Omit when reset is true.",
		}},
		NoAgentVisible:        true,
		RequiresLeadAuthority: wsconfig.GlobalOnly(wsconfig.ItemAgentTierAliases),
		ResolverBacked:        true,
		Normalize: func(value string) (string, error) {
			if _, err := wsconfig.ParseTierAliases(value); err != nil {
				return "", err
			}
			return value, nil
		},
	},
	{
		Key:                   wsconfig.ItemCompanionWorkBinding,
		NoAgentVisible:        true,
		HideFromDiscovery:     true,
		RequiresLeadAuthority: true,
		ResolverBacked:        true,
		Structured:            true,
	},
	{
		// One structured (JSON object) value in the project or global file's
		// structured_overrides member (config.tune's structured path); the
		// project value replaces the global one whole.
		Key:        wsconfig.ItemAgentTierRouting,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{{
			Name:        "scope",
			Description: "Storage scope: global (default) or project, whose whole value replaces the global one in this project. Never session or repo.",
			Enum:        []string{string(wsconfig.ScopeGlobal), string(wsconfig.ScopeProject)},
		}},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "The whole routing object (see value_schema): {\"nodes\": {<node>: {\"*\" or small|medium|large|xlarge: <target>}}, \"bundles\": {<name>: {harness, provider, model, effort}}}. A target is <node>:<size|*>, <harness>.<size|*>, @caller.<size|*>, @lead.<size|*>, or a bundle name. It replaces the stored routing as a whole; omit when reset is true.",
			Required:    true,
		}},
		NoAgentVisible:        true,
		RequiresLeadAuthority: wsconfig.GlobalOnly(wsconfig.ItemAgentTierRouting),
		ResolverBacked:        true,
		Structured:            true,
	},
	{
		// Sibling of agent.tier_routing, never a field inside it: the
		// routing value is strictly decoded, so an older binary would refuse
		// a graph carrying an unknown field.
		Key:        wsconfig.ItemAgentTierRoutingExpose,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{{
			Name:        "scope",
			Description: "Storage scope. When omitted the write lands in the item's declared default scope (global).",
			Enum:        wsconfig.ScopeSchemaEnum(),
		}},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "Desired mode: on or off. Omit when reset is true.",
			Enum:        onOffEnum,
		}},
		NoAgentVisible: true,
		ResolverBacked: true,
	},
	{
		// Free-form text like workflow.lang: no Enum, so config.tune keeps
		// the caller's text (trimmed) as written.
		Key:        wsconfig.ItemAgentTierRoutingGuidance,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{{
			Name:        "scope",
			Description: "Storage scope. When omitted the write lands in the item's declared default scope (global).",
			Enum:        wsconfig.ScopeSchemaEnum(),
		}},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "Routing preferences in plain language, for example which tier to use for UI mockups or quick lookups. Omit when reset is true.",
		}},
		NoAgentVisible: true,
		ResolverBacked: true,
	},
	{
		Key:                   wsconfig.ItemAgentRejectBareSpawnTier,
		WriterTool:            "config.tune",
		ResetTool:             "config.tune",
		SelectorFields:        []tuningField{{Name: "scope", Description: "Storage scope; defaults to global.", Enum: wsconfig.ScopeSchemaEnum()}},
		ValueFields:           []tuningField{{Name: "value", Description: "true or false. Omit when reset is true.", Enum: []string{"true", "false"}}},
		NoAgentVisible:        true,
		RequiresLeadAuthority: true,
		ResolverBacked:        true,
		Declared:              &rejectBareSpawnTierKey,
	},
	{
		Key:        wsconfig.ItemAgentTierRoutingDynamic,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{{
			Name:        "scope",
			Description: "Storage scope. When omitted the write lands in the item's declared default scope (global).",
			Enum:        wsconfig.ScopeSchemaEnum(),
		}},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "true or false. Omit when reset is true.",
			Enum:        []string{"true", "false"},
		}},
		NoAgentVisible: true,
		Unimplemented:  true,
		ResolverBacked: true,
		Declared:       &tierRoutingDynamicKey,
	},
	{
		Key:        wsconfig.ItemAgentTierRoutingDynamicClassifier,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{{
			Name:        "scope",
			Description: "Storage scope. When omitted the write lands in the item's declared default scope (global).",
			Enum:        wsconfig.ScopeSchemaEnum(),
		}},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "Deprecated; prefer the decision role in agent.tier_routing. Classifier tier token resolved through the static tier resolver (for example small, claude.small, or werk.small). Omit when reset is true.",
		}},
		NoAgentVisible:    true,
		HideFromDiscovery: true,
		Unimplemented:     true,
		ResolverBacked:    true,
		Normalize: func(value string) (string, error) {
			if strings.ContainsAny(value, " \t\r\n") {
				return "", fmt.Errorf("%s must be a single tier token without whitespace; got %q", wsconfig.ItemAgentTierRoutingDynamicClassifier, value)
			}
			return value, nil
		},
	},
	{
		Key:                   wsconfig.ItemAgentTiny,
		WriterTool:            "config.tune",
		ResetTool:             "config.tune",
		ValueFields:           []tuningField{{Name: "value", Description: "Deprecated; JSON text with harness, model and effort. Omit when reset is true. Direct config.tune and config.get still work for legacy callers; runtime decision routing uses the decision role in agent.tier_routing."}},
		NoAgentVisible:        true,
		HideFromDiscovery:     true,
		RequiresLeadAuthority: wsconfig.GlobalOnly(wsconfig.ItemAgentTiny),
		ResolverBacked:        true,
		Normalize:             wsconfig.NormalizeTiny,
	},
	{
		Key:                   wsconfig.ItemAgentUserMessagePreRouter,
		WriterTool:            "config.tune",
		ResetTool:             "config.tune",
		ValueFields:           []tuningField{{Name: "value", Description: "true or false. Omit when reset is true.", Enum: []string{"true", "false"}}},
		NoAgentVisible:        true,
		RequiresLeadAuthority: wsconfig.GlobalOnly(wsconfig.ItemAgentUserMessagePreRouter),
		ResolverBacked:        true,
		Declared:              &userMessagePreRouterKey,
	},
	{
		Key:        wsconfig.ItemAgentChildWaitingDays,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "Whole number of days, at least 1. Omit when reset is true.",
		}},
		NoAgentVisible:        true,
		RequiresLeadAuthority: wsconfig.GlobalOnly(wsconfig.ItemAgentChildWaitingDays),
		ResolverBacked:        true,
		Normalize: func(value string) (string, error) {
			n, err := strconv.Atoi(value)
			if err != nil || n < 1 {
				return "", fmt.Errorf("%s must be a whole number of days, at least 1; got %q", wsconfig.ItemAgentChildWaitingDays, value)
			}
			return strconv.Itoa(n), nil
		},
	},
	{
		Key:        wsconfig.ItemAgentDisabledHarnesses,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "Comma-separated canonical builtin harness names to disable machine-wide, for example \"claude,codex\"; empty or reset enables all. At least one lead-capable harness must remain enabled.",
		}},
		NoAgentVisible:        true,
		RequiresLeadAuthority: wsconfig.GlobalOnly(wsconfig.ItemAgentDisabledHarnesses),
		ResolverBacked:        true,
		Normalize:             wsagent.NormalizeDisabledHarnesses,
	},
	{
		// A typed boolean stored as "true"/"false" in the global overrides
		// map; Declared gives it the boolean domain config.tune and the
		// settings toggle share. Global-only, which also makes it lead-only.
		Key:        wsconfig.ItemAgentKeepAwakeDuringTurns,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "true or false. Omit when reset is true.",
			Enum:        []string{"true", "false"},
		}},
		NoAgentVisible:        true,
		RequiresLeadAuthority: wsconfig.GlobalOnly(wsconfig.ItemAgentKeepAwakeDuringTurns),
		ResolverBacked:        true,
		Declared:              &keepAwakeDuringTurnsKey,
	},
	{
		Key:        wsconfig.ItemSageReview,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{{
			Name:        "scope",
			Description: "Storage scope. When omitted the write lands in the item's declared default scope (project).",
			Enum:        wsconfig.ScopeSchemaEnum(),
		}},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "Completeness-stage review posture: off skips it, ask recommends it, auto requires it. Omit when reset is true.",
			Enum:        sageReviewEnum,
		}},
		NoAgentVisible: true,
		ResolverBacked: true,
	},
	{
		Key:        wsconfig.ItemSageReviewDesign,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{{
			Name:        "scope",
			Description: "Storage scope. When omitted the write lands in the item's declared default scope (project).",
			Enum:        wsconfig.ScopeSchemaEnum(),
		}},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "Design-stage review posture: off skips it, ask recommends it, auto requires it. Omit when reset is true.",
			Enum:        sageReviewEnum,
		}},
		NoAgentVisible: true,
		ResolverBacked: true,
	},
	{
		Key:        wsconfig.ItemTicketReviewAutoAck,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{{
			Name:        "scope",
			Description: "Storage scope. When omitted the write lands in the item's declared default scope (project).",
			Enum:        wsconfig.ScopeSchemaEnum(),
		}},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "Desired mode: on or off. Omit when reset is true.",
			Enum:        onOffEnum,
		}},
		NoAgentVisible: true,
		ResolverBacked: true,
	},
	{
		Key:        wsconfig.ItemReviewPhase,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{{
			Name:        "scope",
			Description: "Storage scope. When omitted the write lands in the item's declared default scope (project).",
			Enum:        wsconfig.ScopeSchemaEnum(),
		}},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "Per-phase independent code review: lite dispatches medium-tier correctness/test and performance reviewers in parallel for one pass (skip performance for docs, tickets, localization tables, or static notes without runtime code/assets), full dispatches correctness, fit, test, and performance reviewers in parallel at large with two rounds, off skips it. Omit when reset is true.",
			Enum:        reviewPhaseEnum,
		}},
		NoAgentVisible: true,
		ResolverBacked: true,
	},
	{
		// workflow.lang is a free-form scalar knob: its value field
		// declares no Enum, which is what exempts it from config.tune's
		// lowercase-and-enum-check normalization (a language name such as
		// "Korean" is stored as written).
		Key:        wsconfig.ItemWorkflowLang,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{{
			Name:        "scope",
			Description: "Storage scope. When omitted the write lands in the item's declared default scope (global).",
			Enum:        wsconfig.ScopeSchemaEnum(),
		}},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "Language name, free-form (for example Korean). Omit when reset is true.",
		}},
		NoAgentVisible: true,
		ResolverBacked: true,
	},
	{
		// agents.tier has no wsconfig item key — it bypasses the resolver
		// entirely (see ResolverBacked doc above), so Key here is the
		// catalog knob id rather than a wsconfig.Item* constant.
		Key:        "agents.tier",
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{
			{
				Name:        "harness",
				Description: "Optional harness alias key to configure. When omitted, ws uses the detected MCP session harness, or default when none is known.",
				Enum:        agentsTierHarnessEnum,
			},
			{
				Name:        "scope",
				Description: "Storage scope. When omitted the write lands in project scope.",
				Enum:        agentsTierScopeEnum,
			},
		},
		ValueFields: []tuningField{
			{
				Name:        "tier",
				Description: "Capability tier to configure; the only value field allowed when reset is true.",
				Enum:        agentsTierEnum,
				Required:    true,
			},
			{
				Name:        "backend",
				Description: "Optional backend. A harness's own bucket (claude, codex, agy, werk, pi-rpc) binds to that harness and refuses another harness's backend (route cross-harness with agent.tier_routing); only default and pi infer it from the model.",
			},
			{
				Name:        "model",
				Description: "Concrete model for this alias.",
			},
			{
				Name:        "provider",
				Description: "Optional provider for a werk tier: openrouter (default), openai (Sign in with ChatGPT, with background consent), or local/<name> from dashboard Settings → Account.",
			},
			{
				Name:        "effort",
				Description: "Optional reasoning effort label for this alias. Empty, omitted, or none leaves backend effort unset; Werk uses learned provider/model support before requests and retries an unsupported effort once with a compatible fallback.",
			},
		},
		HarnessApplicable:     true,
		NoAgentVisible:        true,
		RequiresLeadAuthority: false,
		ResolverBacked:        false,
	},
}...)
