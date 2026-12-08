package wsconfig

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestConfigParsedSnapshots(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	raw := []byte(`{"schema_version":1,"agents":{"tiers":{"small":{"model":"one"}},"model_aliases":{"codex":{"large":{"model":"two"}}}},"overrides":{"x":"before"},"structured_overrides":{"x":{"a":1}},"legacy_copy":{"source":"old"}}`)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-5 * time.Second)
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfigFile(path, "test")
	if err != nil {
		t.Fatal(err)
	}
	before := parsedCacheReads()
	for range 10 {
		if _, err := loadConfigFile(path, "test"); err != nil {
			t.Fatal(err)
		}
	}
	if n := parsedCacheReads() - before; n != 0 {
		t.Fatalf("warm parsed configs reread %d times", n)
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
	if err := os.WriteFile(path, []byte(`{"overrides":{"x":"external"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "external config edit", func() (bool, string) {
		got, err = loadConfigFile(path, "test")
		return err == nil && got.Overrides["x"] == "external", fmt.Sprintf("%+v %v", got, err)
	})
}

func parsedCacheReads() int64 {
	var n int64
	for site, count := range wsstate.FileIOCounters() {
		if strings.HasPrefix(site, "file_io_site:wsstate/read_cache.go:") && strings.HasSuffix(site, ":read_file") {
			n += count
		}
	}
	return n
}
