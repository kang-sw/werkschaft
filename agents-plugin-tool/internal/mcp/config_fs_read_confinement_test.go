package mcp

import (
	"errors"
	"slices"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
)

func TestFSReadConfinementConfigLiveScopes(t *testing.T) {
	const item = wsconfig.ItemFSReadConfinement
	for _, tc := range []struct{ name, noAgent string }{{"normal", "0"}, {"NoAgent", "1"}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(envNoAgent, tc.noAgent)
			s, _, key := profileServer(t)
			if s.noAgentMode() != (tc.noAgent == "1") {
				t.Fatalf("wrong catalog for %s", tc.name)
			}
			check := func(value, scope string) tuningKnob {
				t.Helper()
				got := configGetJSON(t, s, 1, map[string]any{"key": item, "session_key": key})
				if got.Value != value || got.Scope != scope || len(got.Warnings) != 0 {
					t.Fatalf("config.get = %+v, want %s/%s", got, value, scope)
				}
				resp := keyedCall(t, s, 2, key, "config.list", map[string]any{"format": "json"})
				knob := requireTuningKnob(t, parseTuningCatalogResponse(t, resp), item)
				current, ok := knob.Current.(map[string]any)
				if !ok || current["value"] != value || current["scope"] != scope {
					t.Fatalf("config.list current = %+v, want %s/%s", knob.Current, value, scope)
				}
				return knob
			}

			knob := check("off", "builtin")
			assertFieldEnum(t, knob.ValueFields, "value", []string{"off", "warn", "enforce"})
			assertFieldEnum(t, knob.SelectorFields, "scope", []string{"session", "project", "repo", "global"})
			mustTune(t, s, 3, key, map[string]any{"key": item, "scope": "global", "value": "warn"})
			check("warn", "global")
			mustTune(t, s, 4, key, map[string]any{"key": item, "scope": "repo", "value": "enforce"})
			check("enforce", "repo")
			mustTune(t, s, 5, key, map[string]any{"key": item, "value": "off"})
			check("off", "project")
			mustTune(t, s, 6, key, map[string]any{"key": item, "scope": "session", "value": "warn"})
			if reply, failed := tuneKnob(t, s, 7, key, map[string]any{"key": item, "scope": "session", "value": "shadow"}); !failed {
				t.Fatalf("accepted invalid mode shadow: %s", reply)
			}
			check("warn", "session")
			mustTune(t, s, 8, key, map[string]any{"key": item, "scope": "session", "reset": true})
			check("off", "project")
			mustTune(t, s, 9, key, map[string]any{"key": item, "scope": "project", "value": "warn"})
			check("warn", "project")
		})
	}
}

func TestFSReadConfinementConfigDashboardTransfer(t *testing.T) {
	const item = wsconfig.ItemFSReadConfinement
	const scope = wsconfig.ScopeProject
	catalog, opts := transferCatalogFixture(t)
	entry := catalog.Entry(item, nil, scope, wsconfigservice.Layers{})
	if !entry.Editable || entry.Default != "off" || !slices.Equal(entry.Enum, []string{"off", "warn", "enforce"}) {
		t.Fatalf("dashboard entry = %+v", entry)
	}
	set := wsconfigservice.Operation{Key: item, Action: "set", Value: "shadow"}
	if _, err := catalog.Validate(scope, set); !errors.Is(err, wsconfigservice.ErrInvalid) {
		t.Fatalf("invalid dashboard mode: got %v, want ErrInvalid", err)
	}
	set.Value = "enforce"
	mutation, err := catalog.Validate(scope, set)
	if err != nil {
		t.Fatal(err)
	}
	if err := mutation.Apply(scope, opts, "", nil); err != nil {
		t.Fatal(err)
	}

	want := transferCatalogRecord(scope, item, `"enforce"`, nil)
	data, err := catalog.ExportTransfer(opts, []string{want.ID})
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := wsconfigservice.DecodeTransferBundle(data)
	if err != nil || len(bundle.Records) != 1 || string(bundle.Records[0].Value) != string(want.Value) {
		t.Fatalf("exported records = %+v, err = %v", bundle.Records, err)
	}
	dest, destOpts := transferCatalogFixture(t)
	transferCatalogApply(t, dest, destOpts, scope, bundle)
	cfg, _, err := wsconfig.ReadStoredConfig(destOpts, scope)
	if err != nil {
		t.Fatal(err)
	}
	layers := wsconfigservice.Layers{Files: map[wsconfig.Scope]wsconfig.Config{scope: cfg}}
	if got := dest.Entry(item, nil, scope, layers); got.Value != "enforce" || got.SourceScope != scope {
		t.Fatalf("dashboard entry after transfer = %+v", got)
	}
}
