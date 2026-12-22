package mcp

import (
	"fmt"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"slices"
	"strings"
)

func init() {
	for i := range configRegistry {
		if configRegistry[i].Unimplemented {
			configRegistry[i].HideFromDiscovery = true
		}
	}
}

// promptKnobEntry returns the configKeyEntry template applied per discovered
// prompt override-point (see buildPromptOverrideListing/scanOverridePoints in
// server.go). This is a factory, not a configRegistry row, because prompt.*
// keys are discovered at catalog-build time from the shipped playbook tree
// rather than statically known ahead of time. Passing an empty pointID (used
// by configKeyEntryForTool) is valid: only Key varies with pointID, and
// callers that need Key look it up per discovered point directly.
func promptKnobEntry(pointID string) configKeyEntry {
	return configKeyEntry{
		Key:        "prompt." + pointID,
		WriterTool: "config.tune",
		ResetTool:  "config.tune",
		SelectorFields: []tuningField{
			{
				Name:        "harness",
				Description: "Harness bucket the override applies to. When omitted, defaults to the current session's detected harness. Use * explicitly for cross-harness (all).",
				Enum:        promptHarnessEnum,
			},
			{
				Name:        "scope",
				Description: "Storage scope. When omitted the write lands in the item's declared default scope (project for unregistered prompt.* keys).",
				Enum:        wsconfig.ScopeSchemaEnum(),
			},
		},
		ValueFields: []tuningField{{
			Name:        "prompt",
			Description: "Override text that replaces the seed block at render time. Must be non-empty.",
			Required:    true,
		}},
		HarnessApplicable:     true,
		NoAgentVisible:        true,
		RequiresLeadAuthority: false,
		ResolverBacked:        true,
	}
}

// registryEntryByKey looks up a static configRegistry entry by its Key.
// Returns the zero configKeyEntry when not found (all callers pass a known
// wsconfig.Item*/"agents.tier" constant, so this should never miss).
func registryEntryByKey(key string) configKeyEntry {
	for _, entry := range configRegistry {
		if entry.Key == key {
			return entry
		}
	}
	return configKeyEntry{}
}

// configKeyEntryForTool resolves the registry entry for a config.* writer or
// reset tool name. Shared by the lead-only, session-key-required, and
// no-agent-hidden gating tables (workflowPreferenceWriterTool,
// toolSchemaRequiresSessionKey, noAgentHiddenTool) so those tables no longer
// hardcode independent copies of the same config.* tool-name list. The
// prompt.* family resolves via the shared template (pointID is irrelevant to
// the gating attributes these tables read, so an empty pointID is fine).
func configKeyEntryForTool(toolName string) (configKeyEntry, bool) {
	// config.list/config.tune are the post-collapse generic tools (260814
	// Phase 2), not per-key writers: every registry entry's WriterTool is now
	// "config.tune", so a naive match would resolve the first entry and wrongly
	// mark config.tune lead-only / no-agent-hidden. The tool-name-keyed gating
	// tables must not resolve an entry for them — authority, no-agent, and
	// session-key requirements are enforced per resolved key inside config.tune's
	// dispatch instead. config.resolve_agent (260905 Phase 3) is the same kind
	// of generic, non-per-key-writer tool, so it gets the same early return.
	// Every other config.* tool name was removed with the ten, so this
	// function now returns false for every live config.* tool; it is kept
	// because the gating tables still call it for arbitrary tool names.
	if toolName == "config.list" || toolName == "config.tune" || toolName == "config.resolve_agent" || toolName == "config.get" {
		return configKeyEntry{}, false
	}
	for _, entry := range configRegistry {
		if entry.WriterTool == toolName || (entry.ResetTool != "" && entry.ResetTool == toolName) {
			return entry, true
		}
	}
	return configKeyEntry{}, false
}

var codexAppServerMultiplexerKey = declaredConfigKey{
	Key:          wsconfig.ItemCodexAppServerMultiplexer,
	Type:         declaredTypeBoolean,
	Description:  "Share one Codex app-server process across eligible hosted sessions on the same account slot. Read at launch; enabled by default. Set explicit false to opt out. Requires Codex CLI >= 0.177.1.",
	DefaultScope: wsconfig.ScopeGlobal,
	Default:      "true",
	DefaultValue: true,
}

func extraDeclaredConfigKeys() []declaredConfigKey {
	return slices.Concat(
		[]declaredConfigKey{worktreeNudgeStaleDaysKey, worktreeNudgePreservedGBKey},
		[]declaredConfigKey{commitProvenanceKey, codexAppServerMultiplexerKey},
		gitMergeSizeKeys,
		reviewWatermarkKeys,
		werkWebSearchKeys,
		werkWebResearchKeys,
		workerSupervisorKeys,
	)
}

// resolveConfigEntryForKey resolves the registry entry for a config.tune runtime
// key argument (e.g. "workflow.prefer_subagent", "agents.tier",
// "prompt.UserPreferenceSection"). Unlike configKeyEntryForTool (keyed by tool
// name), this is keyed by the config key itself, which is what config.tune's
// generic dispatch receives. The dynamic prompt.* and worktree.profile.*
// families resolve through their shared templates keyed by the trimmed suffix.
func resolveConfigEntryForKey(key string) (configKeyEntry, bool) {
	for _, entry := range configRegistry {
		if entry.Key == key {
			return entry, true
		}
	}
	if strings.HasPrefix(key, wsconfig.HarnessInstructionsPrefix) {
		return harnessInstructionsEntry(key), true
	}
	if wsconfig.ValidPreferenceKey(key) {
		return preferenceKnobEntry(key), true
	}
	if strings.HasPrefix(key, "prompt.") {
		return promptKnobEntry(strings.TrimPrefix(key, "prompt.")), true
	}
	if strings.HasPrefix(key, worktreeProfilePrefix) {
		return worktreeProfileKnobEntry(strings.TrimPrefix(key, worktreeProfilePrefix)), true
	}
	if strings.HasPrefix(key, wsagent.ProfilePrefix) {
		return agentProfileKnobEntry(strings.TrimPrefix(key, wsagent.ProfilePrefix)), true
	}
	for _, k := range extraDeclaredConfigKeys() {
		if k.Key == key {
			return k.entry(), true
		}
	}
	return configKeyEntry{}, false
}

// fieldEnum returns the declared Enum for the named field within fields, or
// nil when the field is absent or declares no enum.
func fieldEnum(fields []tuningField, name string) []string {
	for _, f := range fields {
		if f.Name == name {
			return f.Enum
		}
	}
	return nil
}

// enumContains reports whether value is a member of enum. A nil/empty enum
// accepts any value (no declared constraint).
func enumContains(enum []string, value string) bool {
	if len(enum) == 0 {
		return true
	}
	for _, allowed := range enum {
		if allowed == value {
			return true
		}
	}
	return false
}

// validateEnumValue checks value against the named field's declared Enum
// (when the field declares one) and, on mismatch, returns an error using the
// exact wording the inline switch-case validators it replaces used — so
// error text stays verbatim across the 260814 Phase 1 refactor (tests assert
// on it).
func validateEnumValue(toolName string, fields []tuningField, fieldName, value string) error {
	enum := fieldEnum(fields, fieldName)
	if enumContains(enum, value) {
		return nil
	}
	return fmt.Errorf("%s: value must be one of %s; got %q", toolName, strings.Join(enum, ", "), value)
}

// normalizeTuneScalar is shared by MCP config.tune and the dashboard's local
// control plane. Both persist the same canonical scalar representation.
func normalizeTuneScalar(entry configKeyEntry, value string, hasValue bool) (string, error) {
	key := entry.Key
	if entry.Declared != nil {
		if !hasValue {
			return "", fmt.Errorf("config.tune: %s value is required unless reset is true", key)
		}
		if canonical, legacy := deprecatedTuneValue(key, value); legacy {
			value = canonical
		}
		normalized, err := entry.Declared.normalize(value)
		if err != nil {
			return "", fmt.Errorf("config.tune: %s value %w", key, err)
		}
		value = normalized
	} else if wsconfig.ValidPreferenceKey(entry.Key) {
		if !hasValue {
			return "", fmt.Errorf("config.tune: %s value is required unless reset is true", key)
		}
		// Preserve text verbatim; an explicit empty string clears the slot.
	} else if entry.Key == wsconfig.ItemWorkflowMode && entry.Normalize != nil {
		// workflow.mode's sole validation is its registry Normalize (one
		// wsflowmode.IsValid on the canonical value); its Enum stays
		// schema/catalog metadata, so the generic enum check below must not
		// also run. Scoped to this key: unrelated enum entries keep
		// dispatching through Enum only, as before workflow.mode existed.
		normalized, err := entry.Normalize(value)
		if err != nil {
			return "", fmt.Errorf("config.tune: %w", err)
		}
		value = normalized
	} else if len(fieldEnum(entry.ValueFields, "value")) == 0 {
		// Free-form knob (workflow.lang): keep the caller's case. An empty
		// value would store a blank override; reset is the unset path.
		value = strings.TrimSpace(value)
		if value == "" {
			return "", fmt.Errorf("config.tune: %s value is required unless reset is true", key)
		}
		if entry.Normalize != nil {
			normalized, err := entry.Normalize(value)
			if err != nil {
				return "", fmt.Errorf("config.tune: %w", err)
			}
			value = normalized
		}
	} else {
		value = strings.ToLower(strings.TrimSpace(value))
		if err := validateEnumValue("config.tune", entry.ValueFields, "value", value); err != nil {
			return "", err
		}
	}
	return value, nil
}
