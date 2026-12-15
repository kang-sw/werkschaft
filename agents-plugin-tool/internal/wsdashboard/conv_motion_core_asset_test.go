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

// TestConvMotionCoreModuleDevRoot verifies dev-root asset lookup via
// generatedAssetFrom, embeddedDashboardAsset, and readWithWordNavFor for
// conv-motion-classic.mjs: unbuilt checkouts degrade without failing static
// adapter reads (dashboard-conv-motion.js still serves WsConvMotion), and a
// live module on disk overrides without reaching the static fallback reader.
func TestConvMotionCoreModuleDevRoot(t *testing.T) {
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

	_, missingErr := generatedAssetFrom(root, convMotionCoreModule)
	assertMissingGeneratedModule(t, convMotionCoreModule, missingErr)

	// Explicitly exercise an unbuilt checkout (missing from both live dev root
	// and embeddedFS) to verify readGeneratedAsset returns fs.ErrNotExist and
	// dashboard.js assembly still serves dashboard-conv-motion.js without panic.
	if _, err := readGeneratedAsset(root, convMotionCoreModule, func(string) ([]byte, error) {
		return nil, fs.ErrNotExist
	}); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("readGeneratedAsset unbuilt %s = %v; want fs.ErrNotExist", convMotionCoreModule, err)
	}
	unbuiltScript, err := readDashboardSource(func(name string) ([]byte, error) {
		if name == convMotionCoreModule {
			return nil, nil
		}
		return embeddedDashboardAsset(name)
	}, "dashboard.js")
	if err != nil {
		t.Fatalf("readDashboardSource unbuilt dashboard.js: %v", err)
	}
	if !bytes.Contains(unbuiltScript, []byte("var WsConvMotion =")) {
		t.Fatal("unbuilt dashboard.js must still serve dashboard-conv-motion.js adapter")
	}

	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })

	var seen []string
	read := func(name string) ([]byte, error) {
		return readWithWordNavFor(wsdevassets.Current(), func(name string) ([]byte, error) {
			seen = append(seen, name)
			return embeddedDashboardAsset(name)
		})(name)
	}

	got, readErr := read(convMotionCoreModule)
	assertMissingOptionalModuleRead(t, convMotionCoreModule, got, readErr)
	if len(seen) != 0 {
		t.Fatalf("%s reached wrapped static reader when missing: %v", convMotionCoreModule, seen)
	}

	adapterBytes, err := read("dashboard-conv-motion.js")
	if err != nil || !bytes.Contains(adapterBytes, []byte("var WsConvMotion =")) {
		t.Fatalf("read(dashboard-conv-motion.js) = %d bytes, %v; want adapter body", len(adapterBytes), err)
	}
	if len(seen) != 1 || seen[0] != "dashboard-conv-motion.js" {
		t.Fatalf("expected dashboard-conv-motion.js to reach static reader, got %v", seen)
	}
	seen = nil

	const v1 = "window.WsConvMotionCore = (() => ({ version: 1, createLocalPort: () => ({}) }))();\n"
	if err := writeLiveAsset(t, filepath.Join(gen, convMotionCoreModule), []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}
	if raw, err := generatedAssetFrom(root, convMotionCoreModule); err != nil || string(raw) != v1 {
		t.Fatalf("generatedAssetFrom(root, %s) = %q, %v; want %q", convMotionCoreModule, raw, err, v1)
	}
	if raw, err := read(convMotionCoreModule); err != nil || string(raw) != v1 {
		t.Fatalf("readWithWordNavFor(%s) = %q, %v; want %q", convMotionCoreModule, raw, err, v1)
	}
	if len(seen) != 0 {
		t.Fatalf("%s reached wrapped static reader when present: %v", convMotionCoreModule, seen)
	}
}

// TestConvMotionCoreDashboardScriptOrderAndAssets pins the fixture contract for
// conv-motion-classic.mjs: dashboardScriptFiles lists it ahead of
// dashboard-conv-motion.js, embeddedDashboardAsset handles it optionally
// without failing unbuilt checkouts, and any built bundle defines
// WsConvMotionCore ahead of WsConvMotion.
func TestConvMotionCoreDashboardScriptOrderAndAssets(t *testing.T) {
	if convMotionCoreModule != "conv-motion-classic.mjs" {
		t.Fatalf("convMotionCoreModule = %q, want conv-motion-classic.mjs", convMotionCoreModule)
	}
	coreIdx := slices.Index(dashboardScriptFiles, convMotionCoreModule)
	adapterIdx := slices.Index(dashboardScriptFiles, "dashboard-conv-motion.js")
	if coreIdx < 0 || adapterIdx < 0 || coreIdx >= adapterIdx {
		t.Fatalf("dashboardScriptFiles order invalid: core=%d adapter=%d", coreIdx, adapterIdx)
	}

	if _, err := embeddedDashboardAsset(convMotionCoreModule); err != nil {
		t.Fatalf("embeddedDashboardAsset(%s) = %v", convMotionCoreModule, err)
	}
	adapterRaw, err := embeddedDashboardAsset("dashboard-conv-motion.js")
	if err != nil || !bytes.Contains(adapterRaw, []byte("var WsConvMotion =")) {
		t.Fatalf("embeddedDashboardAsset(dashboard-conv-motion.js) = %d bytes, %v", len(adapterRaw), err)
	}

	wsdevassets.Revert()
	raw, err := generatedAssetFrom(nil, convMotionCoreModule)
	if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("frontend build has not run; node frontend/build.mjs emits conv-motion-classic.mjs")
	}
	if err != nil {
		t.Fatalf("build the frontend before building the daemon: %v", err)
	}
	if !bytes.Contains(raw, []byte("WsConvMotionCore =")) {
		t.Fatalf("%s missing classic global export WsConvMotionCore", convMotionCoreModule)
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	bundle := string(assets.data.InlineScript)
	defIdx := strings.Index(bundle, "WsConvMotionCore =")
	useIdx := strings.Index(bundle, "var WsConvMotion =")
	if defIdx < 0 || useIdx < 0 || defIdx >= useIdx {
		t.Fatalf("InlineScript order invalid: define=%d use=%d", defIdx, useIdx)
	}
}
