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

// TestReadWithWordNavServesBundleBadge verifies that the optional classic
// bundle badge module reads from the generated assets: an unbuilt checkout
// serves it empty without reaching static asset reads, and a dev root serves
// the compiled script.
func TestReadWithWordNavServesBundleBadge(t *testing.T) {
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
	_, missingErr := generatedAssetFrom(root, bundleBadgeModule)
	assertMissingGeneratedModule(t, bundleBadgeModule, missingErr)
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })

	var seen []string
	read := func(name string) ([]byte, error) {
		return readWithWordNav(func(name string) ([]byte, error) {
			seen = append(seen, name)
			return nil, fs.ErrNotExist
		})(name)
	}
	got, readErr := read(bundleBadgeModule)
	assertMissingOptionalModuleRead(t, bundleBadgeModule, got, readErr)

	const body = "window.WsBundleBadge = (() => ({}))();\n"
	if err := writeLiveAsset(t, filepath.Join(gen, bundleBadgeModule), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := read(bundleBadgeModule); err != nil || string(got) != body {
		t.Fatalf("readWithWordNav(%s) = %q, %v; want %q", bundleBadgeModule, got, err, body)
	}
	if len(seen) != 0 {
		t.Fatalf("%s reached the wrapped reader: %v", bundleBadgeModule, seen)
	}
}

// TestBundleBadgeShipsAheadOfConsumers verifies that the built module is
// defined before every consumer: ahead of the Settings badge fragment and the
// tier-routing scripts in both Settings and the onboarding tier router, and in
// the mention bundle that loads before the dashboard's new-session tier picker.
func TestBundleBadgeShipsAheadOfConsumers(t *testing.T) {
	wsdevassets.Revert()
	raw, err := generatedAssetFrom(nil, bundleBadgeModule)
	if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("frontend build has not run; node frontend/build.mjs emits " + bundleBadgeModule)
	}
	if err != nil {
		t.Fatalf("build the frontend before building the daemon: %v", err)
	}
	if !bytes.Contains(raw, []byte("WsBundleBadge =")) {
		t.Fatalf("%s missing classic global export WsBundleBadge", bundleBadgeModule)
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	for name, bundle := range map[string]string{
		"SettingsScript":    string(assets.data.SettingsScript),
		"tierRoutingScript": assets.tierRoutingScript,
	} {
		module := strings.Index(bundle, "WsBundleBadge =")
		fragment := strings.Index(bundle, "window.WsTierBadges =")
		matrix := strings.Index(bundle, "window.WsTierBundleMatrix =")
		if module < 0 || fragment < 0 || matrix < 0 || !(module < fragment && fragment < matrix) {
			t.Fatalf("%s order invalid: module=%d fragment=%d matrix=%d", name, module, fragment, matrix)
		}
	}
	if !strings.Contains(string(assets.data.MentionScript), "WsBundleBadge =") {
		t.Fatal("MentionScript must define WsBundleBadge for the dashboard tier picker")
	}
	main := string(assets.data.InlineScript)
	if !strings.Contains(main, "window.WsBundleBadge") || strings.Contains(main, "WsBundleBadge =") {
		t.Fatal("the dashboard script must consume, not define, WsBundleBadge")
	}
}
