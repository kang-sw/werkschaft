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

// TestReadWithWordNavServesTierPins verifies that the optional classic pin
// module reads from generated assets and does not reach the wrapped static
// reader when the generated file is absent.
func TestReadWithWordNavServesTierPins(t *testing.T) {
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
	_, missingErr := generatedAssetFrom(root, tierPinsModule)
	assertMissingGeneratedModule(t, tierPinsModule, missingErr)
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })

	var seen []string
	read := func(name string) ([]byte, error) {
		return readWithWordNav(func(name string) ([]byte, error) {
			seen = append(seen, name)
			return nil, fs.ErrNotExist
		})(name)
	}
	got, readErr := read(tierPinsModule)
	assertMissingOptionalModuleRead(t, tierPinsModule, got, readErr)

	const body = "window.WsTierPins = (() => ({}))();\n"
	if err := writeLiveAsset(t, filepath.Join(gen, tierPinsModule), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := read(tierPinsModule); err != nil || string(got) != body {
		t.Fatalf("readWithWordNav(%s) = %q, %v; want %q", tierPinsModule, got, err, body)
	}
	if len(seen) != 0 {
		t.Fatalf("%s reached the wrapped reader: %v", tierPinsModule, seen)
	}
}

// TestTierPinsShipsAheadOfConsumers verifies the module is present in every
// dashboard bundle that consumes the pin helpers, and precedes the model
// adapter that invokes them.
func TestTierPinsShipsAheadOfConsumers(t *testing.T) {
	wsdevassets.Revert()
	raw, err := generatedAssetFrom(nil, tierPinsModule)
	if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("frontend build has not run; node frontend/build.mjs emits " + tierPinsModule)
	}
	if err != nil {
		t.Fatalf("build the frontend before building the daemon: %v", err)
	}
	if !bytes.Contains(raw, []byte("WsTierPins =")) {
		t.Fatalf("%s missing classic global export WsTierPins", tierPinsModule)
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	for name, bundle := range map[string]string{
		"SettingsScript":    string(assets.data.SettingsScript),
		"tierRoutingScript": assets.tierRoutingScript,
	} {
		module := strings.Index(bundle, "WsTierPins =")
		consumer := strings.Index(bundle, "window.WsTierModel =")
		matrix := strings.Index(bundle, "window.WsTierBundleMatrix =")
		if module < 0 || consumer < 0 || module >= consumer || matrix < 0 || module >= matrix {
			t.Fatalf("%s order invalid: module=%d consumer=%d", name, module, consumer)
		}
	}
	if !strings.Contains(string(assets.data.MentionScript), "WsTierPins =") {
		t.Fatal("MentionScript must define WsTierPins for the dashboard tier picker")
	}
}
