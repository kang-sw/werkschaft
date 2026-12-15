package mcp

import (
	"encoding/json"
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wspackage"
)

func TestConfigTuneTierRoutingBadges(t *testing.T) {
	f := roleRenderFixture(t)
	initializePi(t, f.s)
	routing := map[string]any{"bundles": map[string]any{"budget": map[string]any{"harness": "codex", "model": "m"}}}
	if text, bad := tuneRouting(t, f, 1, routing, nil); bad {
		t.Fatal(text)
	}
	badge := map[string]any{"budget": map[string]any{"text": "B2", "color": "#123456"}}
	tune := func(id int, value any, extra map[string]any, wantErr bool) {
		t.Helper()
		args := map[string]any{"key": wsconfig.ItemAgentTierRoutingBadges}
		if value != nil {
			args["value"] = value
		}
		for k, v := range extra {
			args[k] = v
		}
		resp := callRaw(t, f, id, "config.tune", args)
		if toolIsError(t, resp) != wantErr {
			t.Fatalf("tune %v: %s", args, toolText(t, resp))
		}
	}
	tune(2, badge, nil, false)
	resp := callRaw(t, f, 3, "config.list", map[string]any{"format": "json"})
	if toolIsError(t, resp) {
		t.Fatal(toolText(t, resp))
	}
	knob := requireTuningKnob(t, parseTuningCatalogResponse(t, resp), wsconfig.ItemAgentTierRoutingBadges)
	if knob.Error != "" || knob.ValueSchema == nil || knob.Writer.Tool != "config.tune" || knob.Reset == nil || knob.RepoScope {
		t.Fatalf("published knob=%+v", knob)
	}
	cfg, _, err := wsconfig.ReadStoredConfig(f.s.configOptions(), wsconfig.ScopeGlobal)
	if err != nil || wsconfig.ReadTierRoutingBadges(cfg.StructuredOverrides[wsconfig.ItemAgentTierRoutingBadges])["budget"].Text != "B2" {
		t.Fatalf("stored=%+v err=%v", cfg, err)
	}
	before := globalFile(t, f)
	for i, scope := range []string{"project", "repo", "session"} {
		tune(10+i, badge, map[string]any{"scope": scope}, true)
		tune(20+i, nil, map[string]any{"scope": scope, "reset": true}, true)
	}
	tune(30, map[string]any{"missing": map[string]any{"text": "NO", "color": "#000000"}}, nil, true)
	tune(31, map[string]any{"budget": map[string]any{"text": "NO", "color": "#000000", "unknown": true}}, nil, true)
	if after := globalFile(t, f); after != before {
		t.Fatal("refused tune wrote Global file")
	}
	// Deleting a bundle through config.tune prunes its badge in that write.
	if text, bad := tuneRouting(t, f, 40, map[string]any{}, nil); bad {
		t.Fatal(text)
	}
	cfg, _, err = wsconfig.ReadStoredConfig(f.s.configOptions(), wsconfig.ScopeGlobal)
	if err != nil || cfg.StructuredOverrides[wsconfig.ItemAgentTierRoutingBadges] != nil {
		t.Fatalf("orphan retained: %+v %v", cfg, err)
	}
	if text, bad := tuneRouting(t, f, 41, routing, nil); bad {
		t.Fatal(text)
	}
	tune(42, badge, nil, false)
	tune(43, nil, map[string]any{"reset": true}, false)
	cfg, _, err = wsconfig.ReadStoredConfig(f.s.configOptions(), wsconfig.ScopeGlobal)
	if err != nil || cfg.StructuredOverrides[wsconfig.ItemAgentTierRoutingBadges] != nil {
		t.Fatalf("reset retained: %+v %v", cfg, err)
	}
	tune(44, badge, nil, false)
	tune(45, map[string]any{}, nil, false)
	cfg, _, err = wsconfig.ReadStoredConfig(f.s.configOptions(), wsconfig.ScopeGlobal)
	if err != nil || cfg.StructuredOverrides[wsconfig.ItemAgentTierRoutingBadges] != nil {
		t.Fatalf("empty retained: %+v %v", cfg, err)
	}
}

func TestDashboardCatalogTierRoutingBadges(t *testing.T) {
	t.Setenv(wspackage.EnvDevCheckout, "")
	catalog, err := DashboardConfigCatalog("wsflow")
	if err != nil {
		t.Fatal(err)
	}
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}
	op := wsconfigservice.Operation{Key: wsconfig.ItemAgentTierRoutingBadges, Action: "set", Value: map[string]any{"budget": map[string]any{"text": "B2", "color": "#ABCDEF"}}}
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeProject, wsconfig.ScopeRepo, wsconfig.ScopeSession} {
		if _, err := catalog.Validate(scope, op); !errors.Is(err, wsconfigservice.ErrScope) {
			t.Fatalf("%s set=%v", scope, err)
		}
		if _, err := catalog.Validate(scope, wsconfigservice.Operation{Key: op.Key, Action: "reset"}); !errors.Is(err, wsconfigservice.ErrScope) {
			t.Fatalf("%s reset=%v", scope, err)
		}
	}
	m, err := catalog.Validate(wsconfig.ScopeGlobal, op)
	if err != nil {
		t.Fatal(err)
	}
	// Validation must read the stored Global graph under the write lock, rather
	// than using the graph present when the mutation was prepared.
	if err := m.Apply(wsconfig.ScopeGlobal, opts, "", nil); !errors.Is(err, wsconfigservice.ErrInvalid) {
		t.Fatalf("missing bundle=%v", err)
	}
	r := wsconfig.NewResolver(opts, nil, nil, nil)
	raw := json.RawMessage(`{"bundles":{"budget":{"harness":"codex","model":"m"}}}`)
	if err := r.SetStructured(wsconfig.ItemAgentTierRouting, raw, wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(wsconfig.ScopeGlobal, opts, "", nil); err != nil {
		t.Fatal(err)
	}
	if err := r.UnsetStructured(wsconfig.ItemAgentTierRouting, wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(wsconfig.ScopeGlobal, opts, "", nil); !errors.Is(err, wsconfigservice.ErrInvalid) {
		t.Fatalf("removed bundle=%v", err)
	}
	if err := r.SetStructured(wsconfig.ItemAgentTierRouting, raw, wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(wsconfig.ScopeGlobal, opts, "", nil); err != nil {
		t.Fatal(err)
	}
	entries := catalog.KeyEntries(op.Key, wsconfig.ScopeGlobal, wsconfigservice.Layers{})
	if len(entries) != 1 || entries[0].Type != "object" || !entries[0].Editable {
		t.Fatalf("catalog=%+v", entries)
	}
	entry, knob := tierRoutingBadgesTuningKnob(opts)
	schema, ok := knob.ValueSchema.(map[string]any)
	if !ok {
		t.Fatalf("value schema=%T", knob.ValueSchema)
	}
	if !entry.Structured || !entry.RequiresLeadAuthority || !entry.GlobalOnly() || entry.WriterTool != "config.tune" || schema["additionalProperties"] != false || !reflect.DeepEqual(fieldEnum(entry.SelectorFields, "scope"), []string{"global"}) {
		t.Fatalf("entry=%+v knob=%+v", entry, knob)
	}
	if current, ok := knob.Current.(wsconfig.TierRoutingBadges); !ok || current["budget"].Text != "B2" {
		t.Fatalf("knob current=%+v", knob.Current)
	}
}

func TestDashboardTierRoutingBadgesView(t *testing.T) {
	t.Setenv(wspackage.EnvDevCheckout, "")
	pkg, err := wspackage.Open("wsflow")
	if err != nil {
		t.Fatal(err)
	}
	rsrc, err := fs.Sub(pkg, "rsrc")
	if err != nil {
		t.Fatal(err)
	}
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}
	_, rev, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	_, err = wsconfig.UpdateStoredConfigIf(opts, wsconfig.ScopeGlobal, rev, func(cfg *wsconfig.Config) error {
		cfg.StructuredOverrides = map[string]json.RawMessage{
			wsconfig.ItemAgentTierRouting:       json.RawMessage(`{"bundles":{"budget":{"harness":"codex","model":"m"}}}`),
			wsconfig.ItemAgentTierRoutingBadges: json.RawMessage(`{"budget":{"text":"B2","color":"#ABCDEF","future":42},"bad":{"text":"!","color":"#000000"}}`),
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeProject} {
		for _, draft := range []json.RawMessage{nil, json.RawMessage(`{}`), json.RawMessage(`null`)} {
			view, err := dashboardTierRoutingScopedView(rsrc, opts, scope, draft, "codex", nil)
			if err != nil || len(view.Badges) != 1 || view.Badges["budget"].Text != "B2" {
				t.Fatalf("%s draft=%s badges=%v err=%v", scope, draft, view.Badges, err)
			}
			raw, err := json.Marshal(view)
			if err != nil || !strings.Contains(string(raw), `"badges":{"budget":{"text":"B2","color":"#ABCDEF"}}`) {
				t.Fatalf("badges wire=%s %v", raw, err)
			}
		}
	}
	r := wsconfig.NewResolver(opts, nil, nil, nil)
	if err := r.UnsetStructured(wsconfig.ItemAgentTierRoutingBadges, wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	view, err := dashboardTierRoutingScopedView(rsrc, opts, wsconfig.ScopeGlobal, nil, "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(view)
	if err != nil || strings.Contains(string(raw), `"badges"`) {
		t.Fatalf("empty badges not omitted: %s %v", raw, err)
	}
}

func TestConfigTuneTierRoutingTierBadges(t *testing.T) {
	f := roleRenderFixture(t)
	initializePi(t, f.s)
	routing := map[string]any{
		"bundles": map[string]any{
			"multi": map[string]any{
				"slots": map[string]any{
					"small":  map[string]any{"harness": "codex", "model": "m"},
					"medium": map[string]any{"harness": "claude", "model": "m"},
					"large":  map[string]any{"harness": "agy", "model": "m"},
				},
			},
			"legacy": map[string]any{"harness": "codex", "model": "m"},
		},
	}
	if text, bad := tuneRouting(t, f, 1, routing, nil); bad {
		t.Fatal(text)
	}
	tierBadges := map[string]any{
		"multi": map[string]any{
			"small":  map[string]any{"mode": "harness"},
			"medium": map[string]any{"mode": "custom", "color": "#123456"},
			"large":  map[string]any{"mode": "inherit"},
		},
	}
	tune := func(id int, value any, extra map[string]any, wantErr bool) {
		t.Helper()
		args := map[string]any{"key": wsconfig.ItemAgentTierRoutingTierBadges}
		if value != nil {
			args["value"] = value
		}
		for k, v := range extra {
			args[k] = v
		}
		resp := callRaw(t, f, id, "config.tune", args)
		if toolIsError(t, resp) != wantErr {
			t.Fatalf("tune %v: %s", args, toolText(t, resp))
		}
	}
	tune(2, tierBadges, nil, false)
	resp := callRaw(t, f, 3, "config.list", map[string]any{"format": "json"})
	if toolIsError(t, resp) {
		t.Fatal(toolText(t, resp))
	}
	knob := requireTuningKnob(t, parseTuningCatalogResponse(t, resp), wsconfig.ItemAgentTierRoutingTierBadges)
	if knob.Error != "" || knob.ValueSchema == nil || knob.Writer.Tool != "config.tune" || knob.Reset == nil || knob.RepoScope {
		t.Fatalf("published knob=%+v", knob)
	}
	assertTierRoutingTierBadgesSchema(t, knob.ValueSchema)
	if !strings.Contains(knob.Description, "background color") || strings.Contains(knob.Description, "text characters") {
		t.Fatalf("published knob description=%q", knob.Description)
	}
	cfg, _, err := wsconfig.ReadStoredConfig(f.s.configOptions(), wsconfig.ScopeGlobal)
	want := wsconfig.TierRoutingTierBadges{
		"multi": {
			"small":  {Mode: "harness"},
			"medium": {Mode: "custom", Color: "#123456"},
		},
	}
	if err != nil || !reflect.DeepEqual(wsconfig.ReadTierRoutingTierBadges(cfg.StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges]), want) {
		t.Fatalf("stored=%+v err=%v", cfg, err)
	}
	before := globalFile(t, f)
	for i, scope := range []string{"project", "repo", "session"} {
		tune(10+i, tierBadges, map[string]any{"scope": scope}, true)
		tune(20+i, nil, map[string]any{"scope": scope, "reset": true}, true)
	}
	for i, invalid := range []map[string]any{
		{"missing": map[string]any{"small": map[string]any{"mode": "harness"}}},
		{"legacy": map[string]any{"small": map[string]any{"mode": "harness"}}},
		{"multi": map[string]any{"xlarge": map[string]any{"mode": "harness"}}},
		{"multi": map[string]any{"small": map[string]any{"mode": "harness", "color": "#000000"}}},
		{"multi": map[string]any{"small": map[string]any{"mode": "harness", "text": "NO", "color": "#000000"}}},
		{"multi": map[string]any{"small": map[string]any{"mode": "inherit", "color": "#000000"}}},
		{"multi": map[string]any{"small": map[string]any{"mode": "inherit", "text": "NO", "color": "#000000"}}},
		{"multi": map[string]any{"small": map[string]any{"mode": "custom"}}},
		{"multi": map[string]any{"small": map[string]any{"mode": "custom", "text": "M2", "color": "#123456"}}},
		{"multi": map[string]any{"small": map[string]any{"mode": "custom", "text": "M2"}}},
		{"multi": map[string]any{"small": map[string]any{"mode": "harness", "unknown": true}}},
	} {
		tune(30+i, invalid, nil, true)
	}
	if after := globalFile(t, f); after != before {
		t.Fatal("refused tune wrote Global file")
	}
	// Deleting routing through config.tune prunes per-tier badges in that write.
	if text, bad := tuneRouting(t, f, 40, map[string]any{}, nil); bad {
		t.Fatal(text)
	}
	cfg, _, err = wsconfig.ReadStoredConfig(f.s.configOptions(), wsconfig.ScopeGlobal)
	if err != nil || cfg.StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges] != nil {
		t.Fatalf("orphan retained: %+v %v", cfg, err)
	}
	if text, bad := tuneRouting(t, f, 41, routing, nil); bad {
		t.Fatal(text)
	}
	tune(42, tierBadges, nil, false)
	tune(43, nil, map[string]any{"reset": true}, false)
	cfg, _, err = wsconfig.ReadStoredConfig(f.s.configOptions(), wsconfig.ScopeGlobal)
	if err != nil || cfg.StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges] != nil {
		t.Fatalf("reset retained: %+v %v", cfg, err)
	}
	tune(44, tierBadges, nil, false)
	tune(45, map[string]any{"multi": map[string]any{"small": map[string]any{"mode": "inherit"}}}, nil, false)
	cfg, _, err = wsconfig.ReadStoredConfig(f.s.configOptions(), wsconfig.ScopeGlobal)
	if err != nil || cfg.StructuredOverrides[wsconfig.ItemAgentTierRoutingTierBadges] != nil {
		t.Fatalf("inherit-only retained: %+v %v", cfg, err)
	}
}

func TestDashboardCatalogTierRoutingTierBadges(t *testing.T) {
	t.Setenv(wspackage.EnvDevCheckout, "")
	catalog, err := DashboardConfigCatalog("wsflow")
	if err != nil {
		t.Fatal(err)
	}
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}
	op := wsconfigservice.Operation{
		Key:    wsconfig.ItemAgentTierRoutingTierBadges,
		Action: "set",
		Value: map[string]any{
			"multi": map[string]any{
				"small":  map[string]any{"mode": "harness"},
				"medium": map[string]any{"mode": "custom", "color": "#ABCDEF"},
				"large":  map[string]any{"mode": "inherit"},
			},
		},
	}
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeProject, wsconfig.ScopeRepo, wsconfig.ScopeSession} {
		if _, err := catalog.Validate(scope, op); !errors.Is(err, wsconfigservice.ErrScope) {
			t.Fatalf("%s set=%v", scope, err)
		}
		if _, err := catalog.Validate(scope, wsconfigservice.Operation{Key: op.Key, Action: "reset"}); !errors.Is(err, wsconfigservice.ErrScope) {
			t.Fatalf("%s reset=%v", scope, err)
		}
	}
	for _, bad := range []map[string]any{
		{"multi": map[string]any{"medium": map[string]any{"mode": "custom", "text": "B2", "color": "#ABCDEF"}}},
		{"multi": map[string]any{"medium": map[string]any{"mode": "custom"}}},
	} {
		if _, err := catalog.Validate(wsconfig.ScopeGlobal, wsconfigservice.Operation{Key: op.Key, Action: "set", Value: bad}); err == nil {
			t.Fatalf("expected invalid custom payload to fail: %v", bad)
		}
	}
	m, err := catalog.Validate(wsconfig.ScopeGlobal, op)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(m.Structured), `"inherit"`) {
		t.Fatalf("normalized structured retained inherit: %s", m.Structured)
	}
	if err := m.Apply(wsconfig.ScopeGlobal, opts, "", nil); !errors.Is(err, wsconfigservice.ErrInvalid) {
		t.Fatalf("missing bundle=%v", err)
	}
	r := wsconfig.NewResolver(opts, nil, nil, nil)
	legacyRaw := json.RawMessage(`{"bundles":{"multi":{"harness":"codex","model":"m"}}}`)
	if err := r.SetStructured(wsconfig.ItemAgentTierRouting, legacyRaw, wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(wsconfig.ScopeGlobal, opts, "", nil); !errors.Is(err, wsconfigservice.ErrInvalid) {
		t.Fatalf("legacy bundle=%v", err)
	}
	multiRaw := json.RawMessage(`{"bundles":{"multi":{"slots":{"small":{"harness":"codex","model":"m"},"medium":{"harness":"claude","model":"m"}}}}}`)
	if err := r.SetStructured(wsconfig.ItemAgentTierRouting, multiRaw, wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(wsconfig.ScopeGlobal, opts, "", nil); err != nil {
		t.Fatal(err)
	}
	if err := r.UnsetStructured(wsconfig.ItemAgentTierRouting, wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(wsconfig.ScopeGlobal, opts, "", nil); !errors.Is(err, wsconfigservice.ErrInvalid) {
		t.Fatalf("removed bundle=%v", err)
	}
	if err := r.SetStructured(wsconfig.ItemAgentTierRouting, multiRaw, wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(wsconfig.ScopeGlobal, opts, "", nil); err != nil {
		t.Fatal(err)
	}
	entries := catalog.KeyEntries(op.Key, wsconfig.ScopeGlobal, wsconfigservice.Layers{})
	if len(entries) != 1 || entries[0].Type != "object" || !entries[0].Editable {
		t.Fatalf("catalog=%+v", entries)
	}
	entry, knob := tierRoutingTierBadgesTuningKnob(opts)
	schema, ok := knob.ValueSchema.(map[string]any)
	if !ok {
		t.Fatalf("value schema=%T", knob.ValueSchema)
	}
	if !entry.Structured || !entry.RequiresLeadAuthority || !entry.GlobalOnly() || entry.WriterTool != "config.tune" || schema["additionalProperties"] != false || !reflect.DeepEqual(fieldEnum(entry.SelectorFields, "scope"), []string{"global"}) {
		t.Fatalf("entry=%+v knob=%+v", entry, knob)
	}
	if len(entry.ValueFields) != 1 || !strings.Contains(entry.ValueFields[0].Description, "color") || strings.Contains(entry.ValueFields[0].Description, "text") {
		t.Fatalf("entry valueFields=%+v", entry.ValueFields)
	}
	if !strings.Contains(knob.Description, "background color") || strings.Contains(knob.Description, "text characters") {
		t.Fatalf("knob description=%q", knob.Description)
	}
	assertTierRoutingTierBadgesSchema(t, schema)
	wantCurrent := wsconfig.TierRoutingTierBadges{
		"multi": {
			"small":  {Mode: "harness"},
			"medium": {Mode: "custom", Color: "#ABCDEF"},
		},
	}
	if current, ok := knob.Current.(wsconfig.TierRoutingTierBadges); !ok || !reflect.DeepEqual(current, wantCurrent) {
		t.Fatalf("knob current=%+v want=%+v", knob.Current, wantCurrent)
	}
}

func assertTierRoutingTierBadgesSchema(t *testing.T, rawSchema any) {
	t.Helper()
	schema, ok := rawSchema.(map[string]any)
	if !ok {
		t.Fatalf("value schema=%T", rawSchema)
	}
	if schema["additionalProperties"] != false {
		t.Fatalf("root schema=%+v", schema)
	}
	patternProps, _ := schema["patternProperties"].(map[string]any)
	bundleSchema, _ := patternProps["^[a-z0-9]+(?:-[a-z0-9]+)*$"].(map[string]any)
	slotMap, _ := bundleSchema["properties"].(map[string]any)
	if bundleSchema["additionalProperties"] != false || len(slotMap) != len(wsconfig.TierSizes) {
		t.Fatalf("bundle schema=%+v", bundleSchema)
	}
	for _, size := range wsconfig.TierSizes {
		slotSchema, _ := slotMap[size].(map[string]any)
		branches, _ := slotSchema["oneOf"].([]any)
		if len(branches) != 2 {
			t.Fatalf("slot %s schema=%+v", size, slotSchema)
		}
		customBranch, _ := branches[1].(map[string]any)
		if customBranch["additionalProperties"] != false {
			t.Fatalf("slot %s custom additionalProperties=%+v", size, customBranch)
		}
		req, ok := toStringSlice(customBranch["required"])
		if !ok || !reflect.DeepEqual(req, []string{"mode", "color"}) {
			t.Fatalf("slot %s custom required=%v", size, customBranch["required"])
		}
		props, _ := customBranch["properties"].(map[string]any)
		if _, hasText := props["text"]; hasText {
			t.Fatalf("slot %s custom schema must exclude text: %+v", size, props)
		}
		if _, hasColor := props["color"]; !hasColor || len(props) != 2 {
			t.Fatalf("slot %s custom schema properties=%+v", size, props)
		}
	}
}

func toStringSlice(v any) ([]string, bool) {
	switch s := v.(type) {
	case []string:
		return s, true
	case []any:
		out := make([]string, len(s))
		for i, elem := range s {
			str, ok := elem.(string)
			if !ok {
				return nil, false
			}
			out[i] = str
		}
		return out, true
	default:
		return nil, false
	}
}

func TestDashboardTierRoutingTierBadgesView(t *testing.T) {
	t.Setenv(wspackage.EnvDevCheckout, "")
	pkg, err := wspackage.Open("wsflow")
	if err != nil {
		t.Fatal(err)
	}
	rsrc, err := fs.Sub(pkg, "rsrc")
	if err != nil {
		t.Fatal(err)
	}
	opts := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}
	_, rev, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	_, err = wsconfig.UpdateStoredConfigIf(opts, wsconfig.ScopeGlobal, rev, func(cfg *wsconfig.Config) error {
		cfg.StructuredOverrides = map[string]json.RawMessage{
			wsconfig.ItemAgentTierRouting: json.RawMessage(`{"bundles":{"multi":{"slots":{"small":{"harness":"codex","model":"m"},"medium":{"harness":"claude","model":"m"},"xlarge":{"harness":"agy","model":"m"}}},"legacy":{"harness":"codex","model":"m"}}}`),
			wsconfig.ItemAgentTierRoutingTierBadges: json.RawMessage(`{
				"multi":{"small":{"mode":"harness","text":"XX","future":1},"medium":{"mode":"custom","text":"B2","color":"#ABCDEF","future":42},"large":{"mode":"harness"},"xlarge":{"mode":"custom","text":"X2"}},
				"legacy":{"small":{"mode":"harness"}},
				"missing":{"small":{"mode":"harness"}},
				"Bad":{"small":{"mode":"harness"}}
			}`),
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	wantTierBadges := wsconfig.TierRoutingTierBadges{
		"multi": {
			"small":  {Mode: "harness"},
			"medium": {Mode: "custom", Color: "#ABCDEF"},
		},
	}
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeGlobal, wsconfig.ScopeProject} {
		for _, draft := range []json.RawMessage{nil, json.RawMessage(`{}`), json.RawMessage(`null`)} {
			view, err := dashboardTierRoutingScopedView(rsrc, opts, scope, draft, "codex", nil)
			if err != nil || !reflect.DeepEqual(view.TierBadges, wantTierBadges) {
				t.Fatalf("%s draft=%s tier_badges=%+v err=%v", scope, draft, view.TierBadges, err)
			}
			raw, err := json.Marshal(view)
			if err != nil || !strings.Contains(string(raw), `"tier_badges":{"multi":{"medium":{"mode":"custom","color":"#ABCDEF"},"small":{"mode":"harness"}}}`) {
				t.Fatalf("tier_badges wire=%s %v", raw, err)
			}
		}
	}
	r := wsconfig.NewResolver(opts, nil, nil, nil)
	if err := r.UnsetStructured(wsconfig.ItemAgentTierRoutingTierBadges, wsconfig.ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	view, err := dashboardTierRoutingScopedView(rsrc, opts, wsconfig.ScopeGlobal, nil, "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(view)
	if err != nil || strings.Contains(string(raw), `"tier_badges"`) {
		t.Fatalf("empty tier_badges not omitted: %s %v", raw, err)
	}
}
