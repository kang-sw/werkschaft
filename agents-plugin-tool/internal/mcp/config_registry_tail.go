package mcp

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

var configRegistryEntriesTail = []configKeyEntry{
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
		// Live discovery: registered for resolution, direct config.tune
		// writes, config.list discovery, and the settings panel.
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
		Key:                   wslockremote.DiskGuardsConfigKey,
		WriterTool:            "config.tune",
		ResetTool:             "config.tune",
		ValueFields:           []tuningField{{Name: "value", Description: fmt.Sprintf("JSON object mapping profile names to disk guard policy: optional positive-integer min_free_bytes for remote_root, backing_mounts [{path, min_free_bytes}] with absolute target paths and explicit positive-integer floors, require_guard (default false), post_fetch_cleanup (default false; incremental cleanup requires acknowledged successful retrieval, joined transfers, and no active hold/reuse), and shared_cache_budgets [{path, max_bytes}] (opt-in positive-integer caps on at most %d dedicated absolute clean non-filesystem-root paths per profile; no overlapping roots or workspace/control/lock namespaces). Every profile using the same root must declare it with its own per-profile budget so native workers, transfers and payloads hold use leases. Undeclared, detached/breakaway or external consumers make a root unsafe and ineligible. Shared caches require a regular link-free/no-reparse .ws-managed-cache marker and ownership checks; only new or empty roots are enrolled automatically, and busy/unmanaged/unsafe roots are skipped with diagnostics. Omitted floors disable those checks. Configured but unqueryable targets refuse admission. Legacy workers warn and continue unless require_guard is true. Global-only; machine-local and excluded from transfers.", wslockremote.MaxSharedCacheRoots)}},
		NoAgentVisible:        true,
		RequiresLeadAuthority: true,
		ResolverBacked:        true,
		Normalize:             func(value string) (string, error) { return value, wslockremote.ValidateDiskGuardsJSON(value) },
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
		Key:        wsconfig.ItemFSReadConfinement,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{{
			Name:        "scope",
			Description: "Storage scope. When omitted the write lands in the item's declared default scope (project).",
			Enum:        allowedScopeEnum(wsconfig.ItemFSReadConfinement),
		}},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "off, warn, or enforce. Omit when reset is true.",
			Enum:        fsReadConfinementKey.valueEnum(),
		}},
		NoAgentVisible: true,
		ResolverBacked: true,
		Declared:       &fsReadConfinementKey,
	},
	{
		Key:        wsconfig.ItemFSPipeEnabled,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{{
			Name:        "scope",
			Description: "Storage scope. When omitted the write lands in the item's declared default scope (project).",
			Enum:        allowedScopeEnum(wsconfig.ItemFSPipeEnabled),
		}},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "true or false. Omit when reset is true.",
			Enum:        fsPipeEnabledKey.valueEnum(),
		}},
		NoAgentVisible: true,
		ResolverBacked: true,
		Declared:       &fsPipeEnabledKey,
	},
	{
		Key:        wsconfig.ItemPrepareMode,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{{
			Name:        "scope",
			Description: "Storage scope. When omitted the write lands in the item's declared default scope (project).",
			Enum:        allowedScopeEnum(wsconfig.ItemPrepareMode),
		}},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "off, shadow, warn, or enforce. Omit when reset is true.",
			Enum:        []string{PrepareModeOff, PrepareModeShadow, PrepareModeWarn, PrepareModeEnforce},
		}},
		NoAgentVisible: true,
		ResolverBacked: true,
		Declared:       &prepareModeKey,
	},
	{
		Key:        wsconfig.ItemPrepareTimeoutSec,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{{
			Name:        "scope",
			Description: "Storage scope. When omitted the write lands in the item's declared default scope (global).",
			Enum:        allowedScopeEnum(wsconfig.ItemPrepareTimeoutSec),
		}},
		ValueFields: []tuningField{{
			Name:        "value",
			Description: "Whole number of seconds from 30 to 600. Omit when reset is true.",
			Enum:        prepareTimeoutSecKey.valueEnum(),
		}},
		NoAgentVisible: true,
		ResolverBacked: true,
		Declared:       &prepareTimeoutSecKey,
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
}

// allowedScopeEnum is the scope selector domain of a scope-restricted key.
func allowedScopeEnum(key string) []string {
	scopes := wsconfig.AllowedScopes(key)
	names := make([]string, len(scopes))
	for i, scope := range scopes {
		names[i] = string(scope)
	}
	return names
}
