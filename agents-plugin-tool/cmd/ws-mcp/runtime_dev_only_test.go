package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// Compile an ordinary tool as dev-only, keeping shipped declarations and the
// running test process's catalog immutable. Each child has its own binary version.
func TestRuntimeCapabilitiesDevOnly(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles isolated schema fixtures")
	}
	original, err := filepath.Abs(filepath.Join("..", "..", "internal", "mcp", "tools_generated.go"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	needle := `{Name: "git.status", TSPath:`
	if bytes.Count(raw, []byte(needle)) != 1 {
		t.Fatal("git.status metadata fixture not found uniquely")
	}
	dir := t.TempDir()
	replacement := filepath.Join(dir, "tools_generated.go")
	if err := os.WriteFile(replacement, bytes.Replace(raw, []byte(needle), []byte(`{DevOnly: true, Name: "git.status", TSPath:`), 1), 0600); err != nil {
		t.Fatal(err)
	}
	overlay, err := json.Marshal(map[string]any{"Replace": map[string]string{original: replacement}})
	if err != nil {
		t.Fatal(err)
	}
	overlayPath := filepath.Join(dir, "overlay.json")
	if err := os.WriteFile(overlayPath, overlay, 0600); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"", "0.55.4-dev", "0.55.4"} {
		t.Run("version="+v, func(t *testing.T) {
			bin := filepath.Join(t.TempDir(), "capabilities.test")
			if os.PathSeparator == '\\' {
				bin += ".exe"
			}
			build := exec.Command("go", "test", "-c", "-overlay", overlayPath, "-ldflags=-X main.version="+v, "-o", bin, ".")
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("compile: %v\n%s", err, out)
			}
			child := exec.Command(bin, "-test.run=^TestRuntimeCapabilitiesDevOnlyFixture$")
			child.Env = append(os.Environ(), "MCP_DEV_ONLY_FIXTURE=1")
			if out, err := child.CombinedOutput(); err != nil {
				t.Fatalf("fixture: %v\n%s", err, out)
			}
		})
	}
}

func TestRuntimeCapabilitiesDevOnlyFixture(t *testing.T) {
	if os.Getenv("MCP_DEV_ONLY_FIXTURE") != "1" {
		t.Skip("isolated overlay fixture only")
	}
	meta, ok := mcp.ToolCatalogMetadata("git.status")
	if !ok || !meta.DevOnly {
		t.Fatal("ordinary tool must be annotated in the fixture")
	}
	for _, v := range []string{"", "dev", "0.55.4-dev", "0.55.4"} {
		want := v != "0.55.4"
		for label, names := range map[string][]string{"process": mcp.LeadToolNames(v), "explicit": mcp.LeadToolNamesFromEnv([]string{}, v)} {
			if slices.Contains(names, "git.status") != want {
				t.Fatalf("%s version=%q tools=%v", label, v, names)
			}
		}
	}
	var out, stderr bytes.Buffer
	c := hostedCLI{ctx: context.Background(), env: []string{}, stdout: &out, stderr: &stderr, hello: wsdashboard.ProxyHello{Argv: []string{"runtime", "capabilities"}}}
	if code := c.run(); code != 0 {
		t.Fatalf("capabilities exit=%d: %s", code, &stderr)
	}
	var payload runtimeCapabilitiesPayload
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("%v: %s", err, &out)
	}
	want := version == "" || version == "dev" || strings.Contains(version, "-dev")
	if payload.Version != version || slices.Contains(payload.Tools, "git.status") != want {
		t.Fatalf("version=%q: %+v", version, payload)
	}
}
