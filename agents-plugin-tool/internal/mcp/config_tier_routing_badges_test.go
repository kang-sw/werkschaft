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
