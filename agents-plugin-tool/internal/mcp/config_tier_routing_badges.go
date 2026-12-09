package mcp

import (
	"encoding/json"
	"fmt"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func tierRoutingBadgesEntry() configKeyEntry {
	return configKeyEntry{
		Key: wsconfig.ItemAgentTierRoutingBadges, WriterTool: "config.tune", ResetTool: "config.tune",
		SelectorFields: []tuningField{{Name: "scope", Description: "Storage scope: global only.", Enum: []string{string(wsconfig.ScopeGlobal)}}},
		ValueFields:    []tuningField{{Name: "value", Description: "Complete badge object keyed by stored Global bundle slug, with two alphanumeric text characters and a #RRGGBB color. An empty object clears badges; omit when reset is true.", Required: true}},
		NoAgentVisible: true, RequiresLeadAuthority: wsconfig.GlobalOnly(wsconfig.ItemAgentTierRoutingBadges), ResolverBacked: true, Structured: true,
	}
}

func tierRoutingBadgesValueSchema() map[string]any {
	return map[string]any{
		"$schema": "https://json-schema.org/draft/2020-12/schema", "type": "object", "additionalProperties": false,
		"patternProperties": map[string]any{"^[a-z0-9]+(?:-[a-z0-9]+)*$": map[string]any{
			"type": "object", "additionalProperties": false, "required": []string{"text", "color"},
			"properties": map[string]any{
				"text":  map[string]any{"type": "string", "pattern": "^[A-Za-z0-9]{2}$"},
				"color": map[string]any{"type": "string", "pattern": "^#[0-9a-fA-F]{6}$"},
			},
		}},
	}
}

func tierRoutingBadgesFamily() structuredFamily {
	return structuredFamily{
		prefix: wsconfig.ItemAgentTierRoutingBadges, label: "tier routing badges", noun: "badge object", defaultScope: wsconfig.ScopeGlobal,
		validateName: func(string) error { return nil },
		parse: func(raw json.RawMessage, scope wsconfig.Scope) (any, error) {
			if scope != wsconfig.ScopeGlobal {
				return nil, fmt.Errorf("is stored in global scope only")
			}
			return wsconfig.ParseTierRoutingBadges(raw)
		},
		checkWrite: func(parsed any, _ wsconfig.Scope) (wsconfig.StructuredPrecondition, error) {
			raw, err := json.Marshal(parsed)
			if err != nil {
				return nil, err
			}
			return func(current wsconfig.Config) error {
				_, err := wsconfig.ValidateTierRoutingBadgesForRouting(raw, current.StructuredOverrides[wsconfig.ItemAgentTierRouting])
				return err
			}, nil
		},
	}
}

func tierRoutingBadgesTuningKnob(opts wsconfig.Options) (configKeyEntry, tuningKnob) {
	entry := registryEntryByKey(wsconfig.ItemAgentTierRoutingBadges)
	knob := tuningKnob{
		ID: entry.Key, Kind: "tier_routing_badges", Description: "Global bundle badges keyed by bundle slug. Each badge has exactly two alphanumeric text characters and a #RRGGBB background color. Only bundles stored in Global agent.tier_routing may have badges. An empty object or reset clears the badges.",
		Writer:         tuningWriter{Tool: entry.WriterTool, FixedArguments: map[string]string{"key": entry.Key}},
		Reset:          &tuningWriter{Tool: entry.ResetTool, FixedArguments: map[string]string{"key": entry.Key, "reset": "true"}},
		SelectorFields: entry.SelectorFields, ValueFields: entry.ValueFields, ValueSchema: tierRoutingBadgesValueSchema(),
	}
	stored, err := wsconfig.LoadTierRoutingStored(opts, wsconfig.ScopeGlobal)
	knob.Current = stored.Badges
	if err != nil {
		knob.Error = err.Error()
	}
	return entry, knob
}
