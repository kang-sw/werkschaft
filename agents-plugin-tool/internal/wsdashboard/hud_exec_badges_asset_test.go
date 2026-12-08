package wsdashboard

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// TestReadWithWordNavServesHUDExecBadges verifies that the optional classic
// HUD exec badge module reads from the generated assets: an unbuilt checkout
// serves it empty without reaching static asset reads, and a dev root serves
// the compiled script.
func TestReadWithWordNavServesHUDExecBadges(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	_, missingErr := generatedAssetFrom(root, hudExecBadgesModule)
	assertMissingGeneratedModule(t, hudExecBadgesModule, missingErr)
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })

	var seen []string
	read := func(name string) ([]byte, error) {
		return readWithWordNav(func(name string) ([]byte, error) {
			seen = append(seen, name)
			return nil, fs.ErrNotExist
		})(name)
	}
	got, readErr := read(hudExecBadgesModule)
	assertMissingOptionalModuleRead(t, hudExecBadgesModule, got, readErr)

	const body = "window.WsHudExecBadges = (() => ({}))();\n"
	if err := writeLiveAsset(t, filepath.Join(gen, hudExecBadgesModule), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := read(hudExecBadgesModule); err != nil || string(got) != body {
		t.Fatalf("readWithWordNav(%s) = %q, %v; want %q", hudExecBadgesModule, got, err, body)
	}
	if len(seen) != 0 {
		t.Fatalf("%s reached the wrapped reader: %v", hudExecBadgesModule, seen)
	}
}

// TestHUDExecBadgesShipsInOverviewBundle verifies that the built module sits in
// OverviewScript after the overview agents module and before overview.js, so
// it is defined before the dashboard script's HUD fragment runs.
func TestHUDExecBadgesShipsInOverviewBundle(t *testing.T) {
	wsdevassets.Revert()
	raw, err := generatedAssetFrom(nil, hudExecBadgesModule)
	if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("frontend build has not run; node frontend/build.mjs emits " + hudExecBadgesModule)
	}
	if err != nil {
		t.Fatalf("build the frontend before building the daemon: %v", err)
	}
	if !bytes.Contains(raw, []byte("WsHudExecBadges =")) {
		t.Fatalf("%s missing classic global export WsHudExecBadges", hudExecBadgesModule)
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	bundle := string(assets.data.OverviewScript)
	agents := strings.Index(bundle, "WsOverviewAgents =")
	badges := strings.Index(bundle, "WsHudExecBadges =")
	overview := strings.Index(bundle, "window.WsOverviewAgents ? window.WsOverviewAgents.createController")
	if agents < 0 || badges < 0 || overview < 0 || !(agents < badges && badges < overview) {
		t.Fatalf("OverviewScript order invalid: agents=%d badges=%d overview=%d", agents, badges, overview)
	}
	main := string(assets.data.InlineScript)
	if !strings.Contains(main, "window.WsHudExecBadges") || strings.Contains(main, "WsHudExecBadges =") {
		t.Fatal("the dashboard script must consume, not define, WsHudExecBadges")
	}
}
