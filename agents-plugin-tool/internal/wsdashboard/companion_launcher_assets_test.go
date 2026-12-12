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

// TestReadWithWordNavServesCompanionLauncher verifies the build-independent
// generatedAssetFrom / readWithWordNav wiring for companion-launcher-classic.mjs.
func TestReadWithWordNavServesCompanionLauncher(t *testing.T) {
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
	_, missingErr := generatedAssetFrom(root, companionLauncherModule)
	assertMissingGeneratedModule(t, companionLauncherModule, missingErr)
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })

	var seen []string
	read := func(name string) ([]byte, error) {
		return readWithWordNav(func(name string) ([]byte, error) {
			seen = append(seen, name)
			return nil, fs.ErrNotExist
		})(name)
	}
	got, readErr := read(companionLauncherModule)
	assertMissingOptionalModuleRead(t, companionLauncherModule, got, readErr)
	if len(seen) != 0 {
		t.Fatalf("%s reached the wrapped reader: %v", companionLauncherModule, seen)
	}

	const body = "window.WsCompanionLauncher = (() => ({}))();\n"
	if err := writeLiveAsset(t, filepath.Join(gen, companionLauncherModule), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, companionLauncherModule); err != nil || string(got) != body {
		t.Fatalf("generatedAssetFrom(%s) = %q, %v; want %q", companionLauncherModule, got, err, body)
	}
	if got, err := read(companionLauncherModule); err != nil || string(got) != body {
		t.Fatalf("readWithWordNav(%s) = %q, %v; want %q", companionLauncherModule, got, err, body)
	}
	if len(seen) != 0 {
		t.Fatalf("%s reached the wrapped reader after build: %v", companionLauncherModule, seen)
	}
}

// TestCompanionLauncherShipsInCompanionBundle verifies that once built,
// companion-launcher-classic.mjs is embedded and concatenated into
// CompanionScript before dashboard-companion-messenger-host.js.
func TestCompanionLauncherShipsInCompanionBundle(t *testing.T) {
	wsdevassets.Revert()
	raw, err := generatedAssetFrom(nil, companionLauncherModule)
	if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("frontend build has not run; node frontend/build.mjs emits " + companionLauncherModule)
	}
	if err != nil {
		t.Fatalf("build the frontend before building the daemon: %v", err)
	}
	if !bytes.Contains(raw, []byte("WsCompanionLauncher =")) {
		t.Fatalf("%s missing classic global export WsCompanionLauncher", companionLauncherModule)
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	bundle := string(assets.data.CompanionScript)
	gen := strings.Index(bundle, "WsCompanionLauncher =")
	host := strings.Index(bundle, "C.messengerEntry = messengerEntry;")
	if gen < 0 || host < 0 || !(gen < host) {
		t.Fatalf("CompanionScript order invalid: gen=%d host=%d", gen, host)
	}
}
