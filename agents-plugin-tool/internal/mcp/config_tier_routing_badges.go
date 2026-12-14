package mcp

import (
	"encoding/json"
	"fmt"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func globalTierBadgeKeyEntry(key, valueDescription string) configKeyEntry {
	return configKeyEntry{
		Key: key, WriterTool: "config.tune", ResetTool: "config.tune",
		SelectorFields: []tuningField{{Name: "scope", Description: "Storage scope: global only.", Enum: []string{string(wsconfig.ScopeGlobal)}}},
		ValueFields:    []tuningField{{Name: "value", Description: valueDescription, Required: true}},
		NoAgentVisible: true, RequiresLeadAuthority: wsconfig.GlobalOnly(key), ResolverBacked: true, Structured: true,
	}
}

func tierRoutingBadgesEntry() configKeyEntry {
	return globalTierBadgeKeyEntry(
		wsconfig.ItemAgentTierRoutingBadges,
		"Complete badge object keyed by stored Global bundle slug, with two alphanumeric text characters and a #RRGGBB color. An empty object clears badges; omit when reset is true.",
	)
}

func tierRoutingTierBadgesEntry() configKeyEntry {
	return globalTierBadgeKeyEntry(
		wsconfig.ItemAgentTierRoutingTierBadges,
		"Complete per-tier badge object keyed by stored Global multi-tier bundle slug and tier size (small, medium, large, xlarge), with mode inherit, harness, or custom (custom requires two alphanumeric text characters and a #RRGGBB color; inherit and harness disallow text and color). An empty object clears per-tier badges; omit when reset is true.",
	)
}

func tierBadgeProperties() map[string]any {
	return map[string]any{
		"text":  map[string]any{"type": "string", "pattern": "^[A-Za-z0-9]{2}$"},
		"color": map[string]any{"type": "string", "pattern": "^#[0-9a-fA-F]{6}$"},
	}
}

func tierRoutingBundleMapSchema(entrySchema map[string]any) map[string]any {
	return map[string]any{
		"$schema":              "https://json-schema.org/draft/2020-12/schema",
		"type":                 "object",
		"additionalProperties": false,
		"patternProperties":    map[string]any{"^[a-z0-9]+(?:-[a-z0-9]+)*$": entrySchema},
	}
}

func tierRoutingBadgesValueSchema() map[string]any {
	return tierRoutingBundleMapSchema(map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"text", "color"},
		"properties":           tierBadgeProperties(),
	})
}

func tierRoutingTierBadgesValueSchema() map[string]any {
	customProps := tierBadgeProperties()
	customProps["mode"] = map[string]any{"type": "string", "enum": []string{"custom"}}
	slot := map[string]any{
		"oneOf": []any{
			map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"mode"},
				"properties": map[string]any{
					"mode": map[string]any{"type": "string", "enum": []string{"inherit", "harness"}},
				},
			},
			map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"mode", "text", "color"},
				"properties":           customProps,
			},
		},
	}
	slots := make(map[string]any, len(wsconfig.TierSizes))
	for _, size := range wsconfig.TierSizes {
		slots[size] = slot
	}
	return tierRoutingBundleMapSchema(map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties":           slots,
	})
}

func globalTierBadgeFamily[T any](
	prefix, label, noun string,
	parse func(json.RawMessage) (T, error),
	validate func(raw, routingRaw json.RawMessage) (T, error),
) structuredFamily {
	return structuredFamily{
		prefix: prefix, label: label, noun: noun, defaultScope: wsconfig.ScopeGlobal,
		validateName: func(string) error { return nil },
		parse: func(raw json.RawMessage, scope wsconfig.Scope) (any, error) {
			if scope != wsconfig.ScopeGlobal {
				return nil, fmt.Errorf("is stored in global scope only")
			}
			return parse(raw)
		},
		checkWrite: func(parsed any, _ wsconfig.Scope) (wsconfig.StructuredPrecondition, error) {
			raw, err := json.Marshal(parsed)
			if err != nil {
				return nil, err
			}
			return func(current wsconfig.Config) error {
				_, err := validate(raw, current.StructuredOverrides[wsconfig.ItemAgentTierRouting])
				return err
			}, nil
		},
	}
}

func tierRoutingBadgesFamily() structuredFamily {
	return globalTierBadgeFamily(
		wsconfig.ItemAgentTierRoutingBadges,
		"tier routing badges",
		"badge object",
		wsconfig.ParseTierRoutingBadges,
		wsconfig.ValidateTierRoutingBadgesForRouting,
	)
}

func tierRoutingTierBadgesFamily() structuredFamily {
	return globalTierBadgeFamily(
		wsconfig.ItemAgentTierRoutingTierBadges,
		"tier routing tier badges",
		"per-tier badge object",
		wsconfig.ParseTierRoutingTierBadges,
		wsconfig.ValidateTierRoutingTierBadgesForRouting,
	)
}

func tierRoutingBadgeTuningKnob(
	key string,
	fallbackEntry func() configKeyEntry,
	kind, description string,
	valueSchema map[string]any,
	opts wsconfig.Options,
	current func(wsconfig.TierRoutingStored) any,
) (configKeyEntry, tuningKnob) {
	entry := registryEntryByKey(key)
	if entry.Key == "" {
		entry = fallbackEntry()
	}
	knob := tuningKnob{
		ID: entry.Key, Kind: kind, Description: description,
		Writer:         tuningWriter{Tool: entry.WriterTool, FixedArguments: map[string]string{"key": entry.Key}},
		Reset:          &tuningWriter{Tool: entry.ResetTool, FixedArguments: map[string]string{"key": entry.Key, "reset": "true"}},
		SelectorFields: entry.SelectorFields, ValueFields: entry.ValueFields, ValueSchema: valueSchema,
	}
	stored, err := wsconfig.LoadTierRoutingStored(opts, wsconfig.ScopeGlobal)
	knob.Current = current(stored)
	if err != nil {
		knob.Error = err.Error()
	}
	return entry, knob
}

func tierRoutingBadgesTuningKnob(opts wsconfig.Options) (configKeyEntry, tuningKnob) {
	return tierRoutingBadgeTuningKnob(
		wsconfig.ItemAgentTierRoutingBadges,
		tierRoutingBadgesEntry,
		"tier_routing_badges",
		"Global bundle badges keyed by bundle slug. Each badge has exactly two alphanumeric text characters and a #RRGGBB background color. Only bundles stored in Global agent.tier_routing may have badges. An empty object or reset clears the badges.",
		tierRoutingBadgesValueSchema(),
		opts,
		func(stored wsconfig.TierRoutingStored) any { return stored.Badges },
	)
}

func tierRoutingTierBadgesTuningKnob(opts wsconfig.Options) (configKeyEntry, tuningKnob) {
	return tierRoutingBadgeTuningKnob(
		wsconfig.ItemAgentTierRoutingTierBadges,
		tierRoutingTierBadgesEntry,
		"tier_routing_tier_badges",
		"Global per-tier badge overrides keyed by multi-tier bundle slug and tier size (small, medium, large, xlarge). Each slot mode is inherit (bundle fallback), harness (slot backend badge), or custom (two alphanumeric text characters and a #RRGGBB background color). Only multi-tier bundles stored in Global agent.tier_routing may have per-tier overrides. An empty object or reset clears the overrides.",
		tierRoutingTierBadgesValueSchema(),
		opts,
		func(stored wsconfig.TierRoutingStored) any { return stored.TierBadges },
	)
}
