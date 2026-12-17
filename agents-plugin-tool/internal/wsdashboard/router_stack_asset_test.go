package wsdashboard

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func TestRouterStackModule(t *testing.T) {
	const name = "router-stack-classic.mjs"
	if routerStackModule != name || !slices.Contains(dashboardMentionScriptFiles, name) {
		t.Fatalf("missing %s in mention bundle %v", name, dashboardMentionScriptFiles)
	}
	dir := t.TempDir()
	for _, sub := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gen := filepath.Join(dir, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := wsdevassets.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = generatedAssetFrom(root, name)
	assertMissingGeneratedModule(t, name, err)
	const body = "window.WsRouterStack = {};\n"
	if err := os.WriteFile(filepath.Join(gen, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	read := readWithWordNavFor(&wsdevassets.Snapshot{Root: root}, embeddedDashboardAsset)
	if raw, err := read(name); err != nil || string(raw) != body {
		t.Fatalf("generated %s = %q, %v", name, raw, err)
	}
}

func TestRouterStackMentionScript(t *testing.T) {
	raw, err := generatedAssetFrom(nil, routerStackModule)
	if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("run node frontend/build.mjs to embed " + routerStackModule)
	}
	if err != nil {
		t.Fatal(err)
	}
	assets, err := buildDashboardAssets(wsdevassets.Embedded(), embeddedDashboardAsset)
	if err != nil {
		t.Fatal(err)
	}
	// esbuild may initialize the global with (window ||= {}).WsRouterStack.
	if !bytes.Contains(raw, []byte(".WsRouterStack =")) || strings.Count(string(assets.data.MentionScript), string(raw)) != 1 {
		t.Fatal("MentionScript must define window.WsRouterStack once before the dashboard mounts it")
	}
	if !strings.Contains(string(assets.data.InlineScript), "window.WsRouterStack.mount(") {
		t.Fatal("dashboard stream must mount the router stack")
	}
}
