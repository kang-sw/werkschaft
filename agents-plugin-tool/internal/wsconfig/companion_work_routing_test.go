package wsconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"testing"
)

func companionRoutingFixture(t *testing.T, scalar, aliases string) (Options, Resolver) {
	t.Helper()
	opts := companionWorkTestOptions(t)
	cfg := Config{
		Overrides: map[string]string{ItemCompanionWorkTier: scalar, ItemAgentTierAliases: aliases, "unrelated": "keep"},
		StructuredOverrides: map[string]json.RawMessage{
			ItemAgentTierRouting:       json.RawMessage(`{"bundles":{"old":{"harness":"codex","model":"model"}}}`),
			ItemAgentTierRoutingBadges: json.RawMessage(`{"old":{"text":"OL","color":"#123456"}}`),
		},
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	path, _ := GlobalPath(opts)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return opts, NewResolver(opts, nil, nil, nil)
}

func TestCompanionWorkRoutingRefusalAtomic(t *testing.T) {
	for _, mode := range []string{"set", "checked set", "reset", "checked reset", "badges", "transfer"} {
		t.Run(mode, func(t *testing.T) {
			opts, r := companionRoutingFixture(t, "old", "")
			original := companionWorkReadBytes(t, opts)
			var err error
			switch mode {
			case "set":
				err = r.SetStructured(ItemAgentTierRouting, json.RawMessage("{}"), ScopeGlobal)
			case "checked set":
				err = r.SetStructuredIf(ItemAgentTierRouting, json.RawMessage("{}"), ScopeGlobal, func(cfg Config) error {
					if cfg.Overrides[ItemCompanionWorkTier] != "old" {
						t.Fatal("precondition did not see original selection")
					}
					return nil
				})
			case "reset":
				err = r.UnsetStructured(ItemAgentTierRouting, ScopeGlobal)
			case "checked reset":
				err = r.UnsetStructuredIf(ItemAgentTierRouting, ScopeGlobal, func(Config) error { return nil })
			case "badges":
				err = r.SetGlobalTierRoutingIf(json.RawMessage("{}"), json.RawMessage("{}"), nil, nil)
			case "transfer":
				_, revision, readErr := ReadStoredConfig(opts, ScopeGlobal)
				if readErr != nil {
					t.Fatal(readErr)
				}
				_, err = UpdateStoredConfigIf(opts, ScopeGlobal, revision, func(cfg *Config) error {
					cfg.StructuredOverrides[ItemAgentTierRouting] = json.RawMessage("{}")
					cfg.Overrides["unrelated"] = "changed"
					return nil
				})
			}
			if !errors.Is(err, ErrTierRoutingWrite) {
				t.Fatalf("removal did not refuse: %v", err)
			}
			if !bytes.Equal(original, companionWorkReadBytes(t, opts)) {
				t.Fatal("routing refusal published partial changes")
			}
		})
	}
}

func TestCompanionWorkRoutingRename(t *testing.T) {
	for _, tc := range []struct {
		name, scalar, aliases, want string
		refuse                      bool
	}{
		{"effective bundle", "old", "", "new", false},
		{"normalized scalar", " OLD ", "", "new", false},
		{"new alias shadows", "old", "new=claude.small", "old", true},
		{"old alias wins", "old", "old=claude.small", "old", false},
		{"marker", "companion.d-abcdefghijklmn", "", "companion.d-abcdefghijklmn", false},
		{"dotted preset", "codex.medium", "", "codex.medium", false},
		{"auto preset", "auto", "", "auto", false},
		{"unresolvable scalar", "absent", "", "absent", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts, r := companionRoutingFixture(t, tc.scalar, tc.aliases)
			original := companionWorkReadBytes(t, opts)
			next := json.RawMessage(`{"bundles":{"new":{"harness":"codex","model":"model"}}}`)
			if err := r.SetGlobalTierRoutingIf(next, nil, &TierBundleRename{From: "old", To: "new"}, nil); (err != nil) != tc.refuse {
				t.Fatalf("rename error=%v refuse=%v", err, tc.refuse)
			}
			if tc.refuse {
				if !bytes.Equal(original, companionWorkReadBytes(t, opts)) {
					t.Fatal("refused rename changed config")
				}
				return
			}
			cfg, _, err := ReadStoredConfig(opts, ScopeGlobal)
			if err != nil || cfg.Overrides[ItemCompanionWorkTier] != tc.want || cfg.Overrides["unrelated"] != "keep" {
				t.Fatalf("renamed config=%+v err=%v", cfg, err)
			}
			badges, err := ParseTierRoutingBadges(cfg.StructuredOverrides[ItemAgentTierRoutingBadges])
			if err != nil || len(badges) != 1 || badges["new"].Text != "OL" {
				t.Fatalf("badges not synchronized: %+v %v", badges, err)
			}
		})
	}
}

func TestCompanionWorkRoutingUnprotectedAndNoOp(t *testing.T) {
	for _, tc := range []struct{ name, scalar, aliases string }{
		{"alias", "old", "old=claude.small"},
		{"malformed aliases", "old", "malformed"},
		{"marker", "companion.d-abcdefghijklmn", ""},
		{"missing bundle", "missing", ""},
		{"bare size", "medium", ""},
		{"node token", "review:large", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts, r := companionRoutingFixture(t, tc.scalar, tc.aliases)
			if err := r.UnsetStructured(ItemAgentTierRouting, ScopeGlobal); err != nil {
				t.Fatal(err)
			}
			cfg, _, err := ReadStoredConfig(opts, ScopeGlobal)
			if err != nil || cfg.Overrides[ItemCompanionWorkTier] != tc.scalar {
				t.Fatalf("unprotected scalar changed: %+v %v", cfg, err)
			}
		})
	}
	t.Run("same routing retains preset", func(t *testing.T) {
		opts, r := companionRoutingFixture(t, "old", "")
		cfg, revision, err := ReadStoredConfig(opts, ScopeGlobal)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.SetStructured(ItemAgentTierRouting, cfg.StructuredOverrides[ItemAgentTierRouting], ScopeGlobal); err != nil {
			t.Fatal(err)
		}
		_, revision, err = ReadStoredConfig(opts, ScopeGlobal)
		if err != nil {
			t.Fatal(err)
		}
		next, err := UpdateStoredConfigIf(opts, ScopeGlobal, revision, func(*Config) error { return nil })
		if err != nil || next != revision {
			t.Fatalf("no-op revision=%s want=%s err=%v", next, revision, err)
		}
	})
	t.Run("precondition failure is atomic", func(t *testing.T) {
		opts, r := companionRoutingFixture(t, "old", "")
		original := companionWorkReadBytes(t, opts)
		sentinel := errors.New("stale")
		err := r.SetGlobalTierRoutingIf(json.RawMessage("{}"), nil, &TierBundleRename{From: "old", To: "new"}, func(Config) error { return sentinel })
		if !errors.Is(err, sentinel) || !bytes.Equal(original, companionWorkReadBytes(t, opts)) {
			t.Fatalf("precondition failure=%v", err)
		}
	})
}

func TestCompanionWorkRoutingImportUsesFinalMerge(t *testing.T) {
	for _, tc := range []struct {
		name, initial, initialAliases, scalar, aliases string
		refuse                                         bool
	}{
		{"unchanged selected bundle", "old", "", "old", "", true},
		{"scalar switches to auto", "old", "", "auto", "", false},
		{"scalar switches to retained new bundle", "old", "", "new", "", false},
		{"final alias wins", "old", "", "old", "old=codex.small", false},
		{"removed alias reveals reference", "old", "old=codex.small", "old", "", true},
		{"prior scalar differs", "auto", "", "old", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts, _ := companionRoutingFixture(t, tc.initial, tc.initialAliases)
			original := companionWorkReadBytes(t, opts)
			_, revision, err := ReadStoredConfig(opts, ScopeGlobal)
			if err != nil {
				t.Fatal(err)
			}
			_, err = UpdateStoredConfigIf(opts, ScopeGlobal, revision, func(cfg *Config) error {
				cfg.StructuredOverrides[ItemAgentTierRouting] = json.RawMessage(`{"bundles":{"new":{"harness":"codex","model":"new-model"}}}`)
				cfg.Overrides[ItemCompanionWorkTier] = tc.scalar
				cfg.Overrides[ItemAgentTierAliases] = tc.aliases
				return nil
			})
			if (err != nil) != tc.refuse {
				t.Fatalf("import error=%v refuse=%v", err, tc.refuse)
			}
			if tc.refuse {
				if !errors.Is(err, ErrTierRoutingWrite) || !bytes.Equal(original, companionWorkReadBytes(t, opts)) {
					t.Fatalf("refusal not atomic: %v", err)
				}
			} else {
				cfg, _, readErr := ReadStoredConfig(opts, ScopeGlobal)
				if readErr != nil || cfg.Overrides["unrelated"] != "keep" || cfg.Overrides[ItemCompanionWorkTier] != tc.scalar {
					t.Fatalf("final state=%+v err=%v", cfg, readErr)
				}
			}
		})
	}
}
