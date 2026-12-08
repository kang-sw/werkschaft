package wsconfig

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestConfigLeaseAndParsedSnapshots(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	raw := []byte(`{"schema_version":1,"agents":{"tiers":{"small":{"model":"one"}},"model_aliases":{"codex":{"large":{"model":"two"}}}},"overrides":{"x":"before"},"structured_overrides":{"x":{"a":1}},"legacy_copy":{"source":"old"}}`)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfigFile(path, "test")
	if err != nil {
		t.Fatal(err)
	}
	before := wsstate.FileIOCounters()["file_io_total"]
	for range 10 {
		if _, err := loadConfigFile(path, "test"); err != nil {
			t.Fatal(err)
		}
	}
	if n := wsstate.FileIOCounters()["file_io_total"] - before; n != 0 {
		t.Fatalf("warm parsed configs: %d file operations", n)
	}
	cfg.Overrides["x"] = "mutated"
	cfg.Agents.Tiers["small"] = AgentTier{Model: "mutated"}
	cfg.Agents.ModelAliases["codex"]["large"] = AgentTier{Model: "mutated"}
	cfg.StructuredOverrides["x"][0] = '!'
	cfg.LegacyCopy.Source = "mutated"
	got, err := loadConfigFile(path, "test")
	if err != nil {
		t.Fatal(err)
	}
	if got.Overrides["x"] != "before" || got.Agents.Tiers["small"].Model != "one" || got.Agents.ModelAliases["codex"]["large"].Model != "two" || got.StructuredOverrides["x"][0] != '{' || got.LegacyCopy.Source != "old" {
		t.Fatalf("aliased snapshot: %+v", got)
	}
	if err := rewriteLocked(path, path+".lock", func([]byte, bool) ([]byte, error) { return []byte(`{"overrides":{"x":"after"}}`), nil }, nil); err != nil {
		t.Fatal(err)
	}
	got, err = loadConfigFile(path, "test")
	if err != nil || got.Overrides["x"] != "after" {
		t.Fatalf("local write=%+v %v", got, err)
	}
}
