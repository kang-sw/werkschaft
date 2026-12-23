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

// TestConvDateSeparatorModuleDevRoot verifies dev-root asset lookup via
// generatedAssetFrom, embeddedDashboardAsset, and readWithWordNavFor for
// conv-date-separator-classic.mjs: unbuilt checkouts degrade without failing
// static adapter reads (dashboard-conversation.js still serves WsDateSep=null),
// and a live module on disk overrides without reaching the static fallback reader.
func TestConvDateSeparatorModuleDevRoot(t *testing.T) {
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

	_, missingErr := generatedAssetFrom(root, convDateSeparatorModule)
	assertMissingGeneratedModule(t, convDateSeparatorModule, missingErr)

	if _, err := readGeneratedAsset(root, convDateSeparatorModule, func(string) ([]byte, error) {
		return nil, fs.ErrNotExist
	}); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("readGeneratedAsset unbuilt %s = %v; want fs.ErrNotExist", convDateSeparatorModule, err)
	}
	unbuiltScript, err := readDashboardSource(func(name string) ([]byte, error) {
		if name == convDateSeparatorModule {
			return nil, nil
		}
		return embeddedDashboardAsset(name)
	}, "dashboard.js")
	if err != nil {
		t.Fatalf("readDashboardSource unbuilt dashboard.js: %v", err)
	}
	if !bytes.Contains(unbuiltScript, []byte("var WsDateSep =")) {
		t.Fatal("unbuilt dashboard.js must still serve dashboard-conversation.js WsDateSep adapter")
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

	got, readErr := read(convDateSeparatorModule)
	assertMissingOptionalModuleRead(t, convDateSeparatorModule, got, readErr)
	if len(seen) != 0 {
		t.Fatalf("%s reached wrapped static reader when missing: %v", convDateSeparatorModule, seen)
	}

	adapterBytes, err := read("dashboard-conversation-dates.js")
	if err != nil || !bytes.Contains(adapterBytes, []byte("var WsDateSep =")) {
		t.Fatalf("read(dashboard-conversation-dates.js) = %d bytes, %v; want adapter body", len(adapterBytes), err)
	}
	if len(seen) != 1 || seen[0] != "dashboard-conversation-dates.js" {
		t.Fatalf("expected dashboard-conversation-dates.js to reach static reader, got %v", seen)
	}
	seen = nil

	const v1 = "window.WsConvDateSeparator = (() => ({ planDateHeaders: () => [] }))();\n"
	if err := writeLiveAsset(t, filepath.Join(gen, convDateSeparatorModule), []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}
	if raw, err := generatedAssetFrom(root, convDateSeparatorModule); err != nil || string(raw) != v1 {
		t.Fatalf("generatedAssetFrom(root, %s) = %q, %v; want %q", convDateSeparatorModule, raw, err, v1)
	}
	if raw, err := read(convDateSeparatorModule); err != nil || string(raw) != v1 {
		t.Fatalf("readWithWordNavFor(%s) = %q, %v; want %q", convDateSeparatorModule, raw, err, v1)
	}
	if len(seen) != 0 {
		t.Fatalf("%s reached wrapped static reader when present: %v", convDateSeparatorModule, seen)
	}
}

// TestConvDateSeparatorDashboardScriptOrderAndAssets pins the fixture contract
// for conv-date-separator-classic.mjs: dashboardScriptFiles lists it ahead of
// dashboard-conversation.js, embeddedDashboardAsset handles it optionally
// without failing unbuilt checkouts, and any built bundle defines
// WsConvDateSeparator ahead of the WsDateSep adapter.
func TestConvDateSeparatorDashboardScriptOrderAndAssets(t *testing.T) {
	if convDateSeparatorModule != "conv-date-separator-classic.mjs" {
		t.Fatalf("convDateSeparatorModule = %q, want conv-date-separator-classic.mjs", convDateSeparatorModule)
	}
	coreIdx := slices.Index(dashboardScriptFiles, convDateSeparatorModule)
	adapterIdx := slices.Index(dashboardScriptFiles, "dashboard-conversation-dates.js")
	if coreIdx < 0 || adapterIdx < 0 || coreIdx >= adapterIdx {
		t.Fatalf("dashboardScriptFiles order invalid: core=%d adapter=%d", coreIdx, adapterIdx)
	}

	if _, err := embeddedDashboardAsset(convDateSeparatorModule); err != nil {
		t.Fatalf("embeddedDashboardAsset(%s) = %v", convDateSeparatorModule, err)
	}
	adapterRaw, err := embeddedDashboardAsset("dashboard-conversation-dates.js")
	if err != nil || !bytes.Contains(adapterRaw, []byte("var WsDateSep =")) {
		t.Fatalf("embeddedDashboardAsset(dashboard-conversation-dates.js) = %d bytes, %v", len(adapterRaw), err)
	}

	wsdevassets.Revert()
	raw, err := generatedAssetFrom(nil, convDateSeparatorModule)
	if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("frontend build has not run; node frontend/build.mjs emits conv-date-separator-classic.mjs")
	}
	if err != nil {
		t.Fatalf("build the frontend before building the daemon: %v", err)
	}
	if !bytes.Contains(raw, []byte("WsConvDateSeparator =")) {
		t.Fatalf("%s missing classic global export WsConvDateSeparator", convDateSeparatorModule)
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	bundle := string(assets.data.InlineScript)
	defIdx := strings.Index(bundle, "WsConvDateSeparator =")
	useIdx := strings.Index(bundle, "var WsDateSep =")
	if defIdx < 0 || useIdx < 0 || defIdx >= useIdx {
		t.Fatalf("InlineScript order invalid: define=%d use=%d", defIdx, useIdx)
	}
}
