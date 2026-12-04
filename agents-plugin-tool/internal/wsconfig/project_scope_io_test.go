package wsconfig

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func migrationFileOps() int64 {
	var n int64
	for site, count := range wsstate.FileIOCounters() {
		if strings.HasPrefix(site, "file_io_site:wsconfig/project_scope.go:") {
			n += count
		}
	}
	return n
}

func TestProjectWarmResolutionDoesNoMigrationIO(t *testing.T) {
	for _, state := range []string{"copied", "absent", "existing"} {
		t.Run(state, func(t *testing.T) {
			opts := projectOptions(t)
			switch state {
			case "copied":
				seedLegacy(t, opts, `{"overrides":{"clone.test":"legacy"}}`)
			case "existing":
				path, err := Path(opts)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := updateConfigFile(path, func(*Config) error { return nil }); err != nil {
					t.Fatal(err)
				}
				seedLegacy(t, opts, `invalid JSON ignored beside existing clone`)
			}
			if _, err := loadProjectConfig(opts); err != nil {
				t.Fatal(err)
			}
			before := migrationFileOps()
			for i := 0; i < 3; i++ {
				if _, err := loadProjectConfig(opts); err != nil {
					t.Fatal(err)
				}
			}
			if n := migrationFileOps() - before; n != 0 {
				t.Fatalf("warm migration attempted %d file operations", n)
			}
			if state == "absent" {
				seedLegacy(t, opts, `{"overrides":{"clone.test":"too late"}}`)
				cfg, err := loadProjectConfig(opts)
				if err != nil || len(cfg.Overrides) != 0 {
					t.Fatalf("absent legacy was rechecked: %+v, %v", cfg, err)
				}
			}
		})
	}
}

func TestProjectClearAndKeep(t *testing.T) {
	opts := projectOptions(t)
	legacy := seedLegacy(t, opts, `{"overrides":{"clone.test":"legacy"},"future":{"x":1}}`)
	if _, err := loadProjectConfig(opts); err != nil {
		t.Fatal(err)
	}
	if err := KeepProjectLegacyCopy(opts); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := ReadStoredConfig(opts, ScopeProject)
	if err != nil || cfg.LegacyCopy != nil || cfg.Overrides["clone.test"] != "legacy" {
		t.Fatalf("keep = %+v, %v", cfg, err)
	}
	path, _ := Path(opts)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		t.Fatal(err)
	}
	var future map[string]int
	if err := json.Unmarshal(members["future"], &future); err != nil || future["x"] != 1 {
		t.Fatalf("keep lost unknown member: %s", raw)
	}
	before := wsstate.FileIOCounters()["file_io_atomic_replace"]
	if err := KeepProjectLegacyCopy(opts); err != nil {
		t.Fatal(err)
	}
	if wsstate.FileIOCounters()["file_io_atomic_replace"] != before {
		t.Fatal("marker-free keep wrote file")
	}
	if err := ClearProjectOverrides(opts); err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	members = nil
	if err := json.Unmarshal(raw, &members); err != nil || len(members) != 1 || string(members["schema_version"]) != "1" {
		t.Fatalf("clear = %s, %v", raw, err)
	}
	projectMigrations.Delete(path)
	cfg, err = loadProjectConfig(opts)
	if err != nil || len(cfg.Overrides) != 0 || cfg.LegacyCopy != nil {
		t.Fatalf("clear re-migrated: %+v, %v", cfg, err)
	}
	if raw, err := os.ReadFile(legacy); err != nil || !strings.Contains(string(raw), "legacy") {
		t.Fatalf("clear modified legacy: %s, %v", raw, err)
	}
}

func TestProjectWritersMigrateAndPreserveMarker(t *testing.T) {
	for _, writer := range []struct {
		name  string
		write func(Options) error
	}{
		{"scalar", func(opts Options) error {
			r := NewResolver(opts, nil, nil, nil)
			return r.Set("writer.test", "new", SetOptions{ExplicitScope: ScopeProject})
		}},
		{"scalar-reset", func(opts Options) error {
			r := NewResolver(opts, nil, nil, nil)
			return r.Unset("writer.test", SetOptions{ExplicitScope: ScopeProject})
		}},
		{"agents", func(opts Options) error { _, err := SetAgentsTier(opts, "small", "claude", "claude-test"); return err }},
		{"agents-reset", func(opts Options) error { _, _, err := UnsetAgentsTierForHarness(opts, "small", ""); return err }},
		{"structured", func(opts Options) error {
			r := NewResolver(opts, nil, nil, nil)
			return r.SetStructured("worktree.profile.test", json.RawMessage(`{"x":1}`), ScopeProject)
		}},
		{"structured-reset", func(opts Options) error {
			r := NewResolver(opts, nil, nil, nil)
			return r.UnsetStructured("worktree.profile.test", ScopeProject)
		}},
		{"batch", func(opts Options) error {
			_, revision, err := ReadStoredConfig(opts, ScopeProject)
			if err != nil {
				return err
			}
			_, err = UpdateStoredConfigIf(opts, ScopeProject, revision, func(cfg *Config) error { SetStoredOverride(cfg, "writer.test", "new"); return nil })
			return err
		}},
	} {
		t.Run(writer.name, func(t *testing.T) {
			opts := projectOptions(t)
			seedLegacy(t, opts, `{"overrides":{"inherited.test":"old","writer.test":"old"},"future":1}`)
			if err := writer.write(opts); err != nil {
				t.Fatal(err)
			}
			cfg, err := loadProjectConfig(opts)
			if err != nil || cfg.LegacyCopy == nil || cfg.Overrides["inherited.test"] != "old" {
				t.Fatalf("writer lost inherited data: %+v, %v", cfg, err)
			}
			path, _ := Path(opts)
			raw, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(raw), `"future": 1`) {
				t.Fatalf("writer lost unknown member: %s, %v", raw, err)
			}
		})
	}
}
