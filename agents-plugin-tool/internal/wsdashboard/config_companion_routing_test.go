package wsdashboard

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
)

func TestSettingsCompanionRoutingProtection(t *testing.T) {
	for _, tc := range []struct {
		name, action, aliases, wantPreset string
		refuse                            bool
	}{
		{"replacement", "set", "", "old", true},
		{"reset", "reset", "", "old", true},
		{"explicit_rename", "rename", "", "new", false},
		{"rename_destination_shadowed", "rename", "new=claude.small", "old", true},
		{"rename_source_shadowed", "rename", "old=claude.small", "old", false},
		{"replacement_source_shadowed", "set", "old=claude.small", "old", false},
		{"reset_source_shadowed", "reset", "old=claude.small", "old", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := wsconfig.Options{CacheHome: filepath.Join(t.TempDir(), "cache"), ConfigHome: filepath.Join(t.TempDir(), "global")}
			r := wsconfig.NewResolver(opts, nil, nil, nil)
			old := json.RawMessage(`{"bundles":{"old":{"harness":"codex","model":"model"}}}`)
			if err := r.SetStructured(wsconfig.ItemAgentTierRouting, old, wsconfig.ScopeGlobal); err != nil {
				t.Fatal(err)
			}
			if err := wsconfig.SaveCompanionWorkChoice(opts, "old", nil); err != nil {
				t.Fatal(err)
			}
			for key, value := range map[string]string{wsconfig.ItemAgentTierAliases: tc.aliases, CompanionBodyTierKey: "codex.small"} {
				if value != "" {
					if err := r.Set(key, value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := r.SetStructured(wsconfig.ItemAgentTierRoutingBadges, json.RawMessage(`{"old":{"text":"OL","color":"#123456"}}`), wsconfig.ScopeGlobal); err != nil {
				t.Fatal(err)
			}
			catalog, err := wsconfigservice.NewCatalog([]wsconfigservice.Rule{{
				Key: wsconfig.ItemAgentTierRouting, Type: "object", Structured: true, GlobalOnly: true, Editable: true,
				NormalizeObject: func(value any, _ wsconfig.Scope) (json.RawMessage, error) { return json.Marshal(value) },
			}})
			if err != nil {
				t.Fatal(err)
			}
			d := authFixture(t)
			d.config = &ConfigBackend{Catalog: catalog, Options: opts}
			_, revision, err := wsconfig.LoadTierRoutingRevision(opts)
			if err != nil {
				t.Fatal(err)
			}
			path, err := wsconfig.GlobalPath(opts)
			if err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			request := map[string]any{"scope": "global", "key": wsconfig.ItemAgentTierRouting, "revision": revision}
			action := tc.action
			switch action {
			case "set":
				request["value"] = json.RawMessage(`{"bundles":{"new":{"harness":"codex","model":"model"}}}`)
			case "rename":
				action = "set"
				request["value"] = old
				request["bundle_rename"] = map[string]string{"from": "old", "to": "new"}
			}
			raw, err := json.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}
			got := settingsRequest(t, d, http.MethodPost, "/api/config/"+action, string(raw), "http://127.0.0.1:43210")
			if tc.refuse {
				after, err := os.ReadFile(path)
				if got.Code != 400 || !strings.Contains(got.Body.String(), "invalid_request") || err != nil || !bytes.Equal(before, after) {
					t.Fatalf("refusal was not atomic: status=%d body=%s err=%v", got.Code, got.Body, err)
				}
			} else if got.Code != 200 {
				t.Fatalf("accepted edit: status=%d %s", got.Code, got.Body)
			}
			cfg, _, err := wsconfig.ReadStoredConfig(opts, wsconfig.ScopeGlobal)
			if err != nil || cfg.Overrides[wsconfig.ItemCompanionWorkTier] != tc.wantPreset || cfg.Overrides[CompanionBodyTierKey] != "codex.small" {
				t.Fatalf("preset or Body changed incorrectly: err=%v", err)
			}
			if !tc.refuse && tc.action == "rename" {
				graph, err := wsconfig.ParseTierRouting(cfg.StructuredOverrides[wsconfig.ItemAgentTierRouting])
				if err != nil || len(graph.Bundles) != 1 || graph.Bundles["new"].Model != "model" {
					t.Fatalf("renamed graph not saved: %+v err=%v", graph, err)
				}
				badges, err := wsconfig.ParseTierRoutingBadges(cfg.StructuredOverrides[wsconfig.ItemAgentTierRoutingBadges])
				if err != nil || len(badges) != 1 || badges["new"].Text != "OL" {
					t.Fatalf("rename omitted associated badges: %+v err=%v", badges, err)
				}
			}
		})
	}
}
