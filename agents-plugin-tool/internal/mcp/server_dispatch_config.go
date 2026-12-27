package mcp

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func (s *Server) handleConfigList(id json.RawMessage, args map[string]any) response {
	// Read-only combined config surface (260814 Phase 2): subsumes config.show
	// (resolved-scope View) AND config.tuning (per-key tuning knob catalog),
	// preserving BOTH contracts. Lead-only via the config.* prefix gate; a
	// keyless caller passes exactly like config.show did.
	sessionKey, _ := args["session_key"].(string)
	sessionKey = strings.TrimSpace(sessionKey)
	rootOverride, _ := args["root_override"].(string)
	rsrcRoot, err := s.resolveRsrcRoot(strings.TrimSpace(rootOverride))
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	// Resolve the committed repo scope's anchor from the session's canonical
	// worktree root. Keyless callers (the former config.show contract) and
	// unknown keys leave it empty, so the repo scope simply drops out — never
	// an error. Shared across every scope-sensitive path below so repo
	// resolution stays consistent between the show view and the tuning catalog.
	configOpts := s.sessionConfigOptions(sessionKey)
	// config.show path: enumerate every known override key across all scopes.
	showResolver := s.sessionResolver(sessionKey, builtinConfigDefaults())
	view, err := wsconfig.ScopedShow(&showResolver, configOpts, sessionKey)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	if err := s.resolveBucketedOverrideRows(&showResolver, sessionKey, &view); err != nil {
		return toolTextResponse(id, "", err)
	}
	// config.tuning path: project the per-key writer schema + current values,
	// with the no-agent full-ws-only cut applied per entry.
	catalogResolver := s.sessionResolver(sessionKey, s.declared.withDefaults(builtinConfigAndPromptDefaults()))
	catalog, err := buildTuningCatalogIn(rsrcRoot, &catalogResolver, sessionKey, s.tierContext(s.playbookHarness(), sessionKey), s.noAgentMode(), configOpts, s.agentBackends()...)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	catalog.Knobs = append(catalog.Knobs, s.declared.knobs(&catalogResolver, sessionKey)...)
	hideConfigDiscovery(&view, &catalog)
	hideRetiredConfigKeys(&view, &catalog)
	if wantsJSON(args) {
		return toolJSONResponse(id, configListView{View: view, Knobs: catalog.Knobs, ManifestErrors: s.declared.rejected}, nil)
	}
	return toolTextResponse(id, formatConfigView(view)+formatTuningCatalog(catalog)+formatManifestErrors(s.declared.rejected), nil)
}

func (s *Server) handleConfigTune(id json.RawMessage, args map[string]any) response {
	defer webResearchConfigGeneration.Add(1)
	// Generic per-key config writer (260814 Phase 2): subsumes the eight
	// per-knob writers. The concrete contract for each key is surfaced by
	// config.list; here we route to the correct write path by the resolved
	// registry entry. Lead-only for lead-authority keys (enforced below),
	// otherwise gated by the config.* prefix in roleAllowsTool.
	key, _ := args["key"].(string)
	key = strings.TrimSpace(key)
	if key == "" {
		return toolTextResponse(id, "", fmt.Errorf("config.tune: key is required"))
	}
	entry, ok := resolveConfigEntryForKey(key)
	if !ok {
		declared, isDeclared := s.declared.lookup(key)
		if !isDeclared {
			return toolTextResponse(id, "", fmt.Errorf("config.tune: unknown config key %q; call config.list for supported keys", key))
		}
		entry = declared.entry()
	}
	if entry.Key == wsconfig.ItemCompanionWorkBinding {
		return toolTextResponse(id, "", fmt.Errorf("config.tune: Companion Brain choices are read-only here; use the Companion model picker"))
	}
	if entry.Key == wsconfig.ItemCompanionWorkTier {
		if value, _ := args["value"].(string); wsconfig.IsCompanionWorkMarker(value) {
			return toolTextResponse(id, "", fmt.Errorf("config.tune: choose a Companion model with the Companion model picker"))
		}
	}
	// prompt.* keys fold the point id into the generic key; a bare "prompt."
	// leaves an empty point id. The removed config.prompt.set/unset guarded
	// this with "pointId must be non-empty"; restore that here so config.tune
	// never writes/clears a "prompt..<harness>" override.
	if strings.HasPrefix(entry.Key, "prompt.") && strings.TrimSpace(strings.TrimPrefix(entry.Key, "prompt.")) == "" {
		return toolTextResponse(id, "", fmt.Errorf("config.tune: pointId must be non-empty"))
	}
	// No-agent gate at the KEY level: config.tune itself is never tool-hidden,
	// so a wsflow caller could otherwise reach a full-ws-only knob through it.
	// Mirrors the outer callTool per-tool gate's message shape.
	if s.noAgentMode() && !entry.NoAgentVisible {
		return toolTextResponse(id, "", fmt.Errorf("%s agentless mode disables agent-backed tool: %s", s.runtimeNamespace(), key))
	}
	// Session-key requirement varies per key (no registry field): lead-authority
	// keys need a lead-scoped key; prompt.* keys need a non-empty (any-scope)
	// key; agents.tier needs none. Matches the pre-collapse per-tool behavior.
	sessionKey, _ := args["session_key"].(string)
	sessionKey = strings.TrimSpace(sessionKey)
	if entry.RequiresLeadAuthority {
		if _, err := s.requireLeadSessionKey("config.tune", args); err != nil {
			return toolTextResponse(id, "", err)
		}
	} else if strings.HasPrefix(entry.Key, "prompt.") {
		if sessionKey == "" {
			return toolTextResponse(id, "", fmt.Errorf("config.tune: session_key is required"))
		}
	}
	// Harness: load-bearing for harness-applicable keys (the harness-bucketed
	// prompt.*, workflow.whiteboard_enabled, workflow.tracker_enabled and workflow.profile, and agents.tier); accepted
	// but ignored (warning-only, Decision 5) for keys that do not vary by
	// harness.
	harness, _ := args["harness"].(string)
	// Case-insensitive, matching the wsconfig/CLI paths: aliasTargetKey
	// lowercases via strings.ToLower before matching codex/claude/pi/default,
	// so a caller spelling "Claude", "CODEX", or "Default" must be accepted
	// here too, not just downstream. Lowercasing "*" is a no-op.
	harness = strings.ToLower(strings.TrimSpace(harness))
	if entry.HarnessApplicable {
		if harness == "" {
			harness = s.playbookHarness()
		}
		if harnessEnum := fieldEnum(entry.SelectorFields, "harness"); len(harnessEnum) > 0 {
			if harness == "" && enumContains(harnessEnum, "default") {
				harness = "default"
			}
			if !enumContains(harnessEnum, harness) {
				return toolTextResponse(id, "", fmt.Errorf("config.tune: harness must be one of %s; got %q", strings.Join(harnessEnum, ", "), harness))
			}
		}
	}
	// Scope: parse when non-empty. agents.tier is not resolver-backed, so its
	// compound writer validates its own project/global axis; resolver-backed
	// keys lean on Resolver.Set/Unset for scope enforcement.
	scopeArg, _ := args["scope"].(string)
	var explicitScope wsconfig.Scope
	if strings.TrimSpace(scopeArg) != "" {
		explicitScope = wsconfig.Scope(strings.TrimSpace(scopeArg))
	}
	// A declared key's default scope lives on its manifest, not in the
	// wsconfig scope registry Resolver.Set/Unset consult, so resolve it here.
	if explicitScope == "" && entry.Declared != nil {
		explicitScope = entry.Declared.DefaultScope
	}
	// A harness-bucketed key stores its value under the harness bucket
	// (harnessBucketKey); every other key stores under its own name.
	storeKey := entry.Key
	if entry.HarnessStored() {
		if !isCompactionKey(entry.Key) || (harness != "*" && harness != "all") {
			storeKey = harnessBucketKey(entry.Key, harness)
		}
	}
	if entry.Key == "agents.tier" && explicitScope != "" && explicitScope != wsconfig.ScopeProject && explicitScope != wsconfig.ScopeGlobal {
		return toolTextResponse(id, "", fmt.Errorf("config.tune: agents.tier only supports project or global scope; got %q", explicitScope))
	}
	reset, _ := args["reset"].(bool)
	if strings.HasPrefix(entry.Key, wsconfig.HarnessInstructionsPrefix) {
		return toolTextResponse(id, "", fmt.Errorf("config.tune: use the Settings page to edit harness and model instructions one level at a time"))
	}
	if entry.Structured {
		text, err := s.tuneStructured(entry, args["value"], sessionKey, explicitScope, reset)
		return toolTextResponse(id, text, err)
	}
	// Writers anchor the committed repo scope at the session's worktree
	// root, so scope "repo" writes that worktree's .ws-workflow/config.json.
	writeOpts := s.sessionConfigOptions(sessionKey)
	if reset {
		if entry.ResetTool == "" {
			return toolTextResponse(id, "", fmt.Errorf("config.tune: %s does not support reset", key))
		}
		if entry.Key == "agents.tier" {
			result, err := tuneAgentsTier(writeOpts, args["value"], harness, explicitScope, true)
			return toolJSONResponse(id, result, err)
		}
		if rawValue, hasValue := args["value"]; hasValue && rawValue != nil {
			v, isString := rawValue.(string)
			if !isString {
				return toolTextResponse(id, "", fmt.Errorf("config.tune: value and reset are mutually exclusive; %s reset takes no value, got %s", key, jsonValueTypeName(rawValue)))
			}
			if strings.TrimSpace(v) != "" {
				return toolTextResponse(id, "", fmt.Errorf("config.tune: value and reset are mutually exclusive"))
			}
		}
		adapter := sessionConfigAdapter{s: s.sessions}
		if strings.HasPrefix(entry.Key, "prompt.") {
			// prompt override unset (subsumes config.prompt.unset).
			pointID := strings.TrimPrefix(entry.Key, "prompt.")
			storedHarness := strings.TrimPrefix(storeKey, entry.Key+".")
			resolver := wsconfig.NewResolver(writeOpts, nil, adapter, adapter)
			if err := resolver.Unset(storeKey, wsconfig.SetOptions{ExplicitScope: explicitScope, SessionKey: sessionKey}); err != nil {
				return toolTextResponse(id, "", fmt.Errorf("config.tune: %w", err))
			}
			resolvedScope := explicitScope
			if resolvedScope == "" {
				resolvedScope = wsconfig.DefaultScope(storeKey)
			}
			return toolTextResponse(id, fmt.Sprintf("prompt override cleared: %s/%s (scope: %s)\n", pointID, storedHarness, resolvedScope)+repoWriteNote(&resolver, resolvedScope), nil)
		}
		// scalar resolver-backed knob reset (subsumes the alarm/preference resets).
		// Reset means "drop the override and fall back to the builtin default" —
		// distinct from explicitly writing the builtin's current value.
		resolver := wsconfig.NewResolver(writeOpts, builtinConfigDefaults(), adapter, adapter)
		if err := s.writeScalarTune(&resolver, writeOpts, storeKey, nil, wsconfig.SetOptions{ExplicitScope: explicitScope, SessionKey: sessionKey}); err != nil {
			return toolTextResponse(id, "", fmt.Errorf("config.tune: %w", err))
		}
		s.notifyScalarTune(entry.Key, writeOpts)
		// The echo reads through the session-anchored resolver so a reset
		// reports the value that now applies (a committed repo value
		// included). The reset already happened, so an echo load failure is
		// reported beside it rather than as a failed tune.
		note := repoWriteNote(&resolver, resetEchoScope(explicitScope, entry))
		resolved, _, err := s.effectiveConfigValue(entry, sessionKey)
		if err != nil {
			return toolTextResponse(id, fmt.Sprintf("%s: reset [scope:%s]\nwarning: effective value unreadable: %v\n", storeKey, resetEchoScope(explicitScope, entry), err)+note, nil)
		}
		if entry.HarnessBucketed() {
			// The cleared bucket and the value that now applies to this
			// session's harness are different keys, so name both.
			return toolTextResponse(id, fmt.Sprintf("%s: reset [scope:%s]\neffective %s: %s [scope:%s]\n", storeKey, resetEchoScope(explicitScope, entry), entry.Key, resolved.Value, resolved.Scope)+note, nil)
		}
		return toolTextResponse(id, fmt.Sprintf("%s: %s [scope:%s]\n", entry.Key, resolved.Value, resolved.Scope)+note, nil)
	}
	// Non-reset write branch, dispatched by key family. Every key except
	// agents.tier reads a string value; reject any other JSON type here so it
	// is not silently coerced to "".
	if entry.Key != "agents.tier" {
		rawValue, hasValue := args["value"]
		if err := tuneStringValueRejection(key, rawValue, hasValue); err != nil {
			return toolTextResponse(id, "", err)
		}
	}
	adapter := sessionConfigAdapter{s: s.sessions}
	switch {
	case entry.Key == "agents.tier":
		result, err := tuneAgentsTier(writeOpts, args["value"], harness, explicitScope, false)
		return toolJSONResponse(id, result, err)
	case strings.HasPrefix(entry.Key, "prompt."):
		// prompt override set (subsumes config.prompt.set). The text lives in the
		// generic value argument; the harness "*" stores as "all".
		pointID := strings.TrimPrefix(entry.Key, "prompt.")
		promptText, _ := args["value"].(string)
		if strings.TrimSpace(promptText) == "" {
			return toolTextResponse(id, "", fmt.Errorf("config.tune: prompt must be non-empty"))
		}
		storedHarness := strings.TrimPrefix(storeKey, entry.Key+".")
		resolver := wsconfig.NewResolver(writeOpts, nil, adapter, adapter)
		if err := resolver.Set(storeKey, promptText, wsconfig.SetOptions{ExplicitScope: explicitScope, SessionKey: sessionKey}); err != nil {
			return toolTextResponse(id, "", fmt.Errorf("config.tune: %w", err))
		}
		resolvedScope := explicitScope
		if resolvedScope == "" {
			resolvedScope = wsconfig.DefaultScope(storeKey)
		}
		return toolTextResponse(id, fmt.Sprintf("prompt override set: %s/%s (scope: %s)\n", pointID, storedHarness, resolvedScope)+repoWriteNote(&resolver, resolvedScope), nil)
	default:
		// scalar resolver-backed knob (subagent / bootstrap_alarm).
		// Resolver.Set enforces global-only + session-key.
		value, hasValue := args["value"].(string)
		sentValue := value
		value, err := normalizeTuneScalar(entry, value, hasValue)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		value = wsconfig.DirectTierSelectorValue(entry.Key, value)
		if err := validateCompactionLeadModeTarget(entry.Key, harness, value, s.agentBackends()...); err != nil {
			return toolTextResponse(id, "", err)
		}
		if err := validateCompactionWorkerModeTarget(entry.Key, harness, value, s.agentBackends()...); err != nil {
			return toolTextResponse(id, "", err)
		}
		resolver := wsconfig.NewResolver(writeOpts, builtinConfigDefaults(), adapter, adapter)
		if err := s.writeScalarTune(&resolver, writeOpts, storeKey, &value, wsconfig.SetOptions{ExplicitScope: explicitScope, SessionKey: sessionKey}); err != nil {
			return toolTextResponse(id, "", fmt.Errorf("config.tune: %w", err))
		}
		s.notifyScalarTune(entry.Key, writeOpts)
		resolvedScope := explicitScope
		if resolvedScope == "" {
			resolvedScope = entry.DefaultScope()
		}
		text := fmt.Sprintf("%s: %s [scope:%s]\n", storeKey, value, resolvedScope) + repoWriteNote(&resolver, resolvedScope)
		// A write below a set scope (for example a global write under a
		// committed repo value), or into another harness's bucket, does not
		// take effect for this session; say which value does.
		effective, answeredKey, err := s.effectiveConfigValue(entry, sessionKey)
		if err != nil {
			text += fmt.Sprintf("warning: effective value unreadable: %v\n", err)
		} else if effective.Scope != resolvedScope || answeredKey != storeKey {
			text += fmt.Sprintf("shadowed: effective %s: %s [scope:%s]\n", answeredKey, effective.Value, effective.Scope)
		}
		text += deprecatedTuneNote(entry.Key, sentValue, value)
		if entry.Key == wsconfig.ItemWorkflowProfile && value == "orchestrate" {
			text += orchestrateWhitelistWarning(harness)
		}
		if entry.Key == wsconfig.ItemPrepareMode && value == PrepareModeEnforce {
			text += "warning: " + PrepareEnforceNotEnforcedWarning + "\n"
		}
		if entry.Key == wsconfig.ItemAgentTierAliases {
			// Informational: an alias that overlaps the routing graph keeps
			// exact-name precedence, so the write stands and says where.
			text += s.tierCollisionLines(sessionKey)
		}
		return toolTextResponse(id, text, nil)
	}
}

func (s *Server) handleConfigGet(id json.RawMessage, args map[string]any) response {
	// Read-only config reads for adapters: resolve each key through the
	// session-anchored resolver (session parent chain, project, repo,
	// global, builtin) without config.list's playbook scan. Callable by
	// delegate and leaf keys (roleAllowsTool) so a spawned child reads the
	// value its lead tuned at session scope.
	keys, bulk, err := configGetKeys(args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	sessionKey, _ := args["session_key"].(string)
	sessionKey = strings.TrimSpace(sessionKey)
	if bulk {
		result, text := s.resolveConfigGetBulk(sessionKey, keys)
		if wantsJSON(args) {
			return toolJSONResponse(id, result, nil)
		}
		return toolTextResponse(id, text, nil)
	}
	result, err := s.resolveConfigGet(sessionKey, keys[0])
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("config.get: %w", err))
	}
	if wantsJSON(args) {
		return toolJSONResponse(id, result, nil)
	}
	return toolTextResponse(id, formatConfigGet(result), nil)
}

func (s *Server) handleConfigResolveAgent(id json.RawMessage, args map[string]any) response {
	// Read-only tier resolution for adapters (260905 Phase 3): resolves a
	// fixed tier's {backend, model, effort} under a harness through the
	// same fallback chain playbook.render/agents.tier use, and reports
	// which aliasResolutionKeys bucket answered (resolved_from) so a
	// caller (the Pi adapter) can distinguish a harness-local hit from a
	// cross-harness fallback. No session_key required — callable early in
	// an adapter's own resolution path, before a lead session exists.
	tier, _ := args["tier"].(string)
	harness, _ := args["harness"].(string)
	harness = strings.ToLower(strings.TrimSpace(harness))
	explicitHarness := harness != ""
	if explicitHarness {
		harness = wsconfig.DirectTierHarness(harness)
	} else {
		harness = s.currentHarness()
	}
	key, _ := args["session_key"].(string)
	key = strings.TrimSpace(key)
	if key != "" {
		if _, found := s.lookupSession(key); !found {
			return toolTextResponse(id, "", fmt.Errorf("config.resolve_agent: unknown_session: session key not found"))
		}
	}
	// Lead precedence (119): explicit lead_harness, then session_key
	// discovery, then the caller. Bundles are bundle-first only where they
	// were discovered beside their harness (7334): an explicit harness or
	// lead_harness argument is simulation context and resolves its side
	// harness-only. Without a session key the lead side is the caller side
	// (blank LeadHarness), so it shares the caller's harness and bundle.
	tierCtx := wsconfig.TierContext{CallerHarness: harness}
	if key != "" {
		tierCtx = s.tierContext(harness, key)
	} else if !explicitHarness {
		tierCtx.CallerBundle, _ = s.connectionTierBundles(harness)
	}
	if explicitHarness {
		tierCtx.CallerBundle = ""
	}
	if explicit, ok := args["lead_harness"].(string); ok {
		tierCtx.LeadHarness, tierCtx.LeadBundle = wsconfig.DirectTierHarness(strings.ToLower(strings.TrimSpace(explicit))), ""
		if tierCtx.LeadHarness == "" {
			// An empty explicit lead still means the caller harness, but
			// never the caller's bundle.
			tierCtx.LeadHarness = harness
		}
	}
	result, err := s.resolveAgentTierIn(tier, tierCtx, key)
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("config.resolve_agent: %w", err))
	}
	if wantsJSON(args) {
		return toolJSONResponse(id, result, nil)
	}
	text := fmt.Sprintf("backend: %s\n", result.Backend)
	if result.Provider != "" {
		text += "provider: " + result.Provider + "\n"
	}
	text += fmt.Sprintf("model: %s\neffort: %s\nresolved_from: %s\n", result.Model, formatEffortForText(result.Effort), result.ResolvedFrom)
	if result.Trace != "" {
		text += "trace: " + result.Trace + "\n"
	}
	return toolTextResponse(id, text, nil)
}
