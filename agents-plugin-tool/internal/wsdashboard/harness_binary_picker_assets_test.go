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

// TestReadWithWordNavServesHarnessBinaryPicker verifies the build-independent
// generatedAssetFrom / readWithWordNav wiring for harness-binary-picker-classic.mjs:
// an unbuilt checkout returns nil, nil (no error), while a temp dev root serves
// the compiled classic script without falling back to static asset reads.
func TestReadWithWordNavServesHarnessBinaryPicker(t *testing.T) {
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
	_, missingErr := generatedAssetFrom(root, harnessBinaryPickerModule)
	assertMissingGeneratedModule(t, harnessBinaryPickerModule, missingErr)
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })

	var seen []string
	read := func(name string) ([]byte, error) {
		// A new call captures the source revision published by the save.
		return readWithWordNav(func(name string) ([]byte, error) {
			seen = append(seen, name)
			return nil, fs.ErrNotExist
		})(name)
	}
	got, readErr := read(harnessBinaryPickerModule)
	assertMissingOptionalModuleRead(t, harnessBinaryPickerModule, got, readErr)
	if len(seen) != 0 {
		t.Fatalf("%s reached the wrapped reader: %v", harnessBinaryPickerModule, seen)
	}

	const body = "window.WsHarnessBinaryPicker = (() => ({}))();\n"
	if err := writeLiveAsset(t, filepath.Join(gen, harnessBinaryPickerModule), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, harnessBinaryPickerModule); err != nil || string(got) != body {
		t.Fatalf("generatedAssetFrom(%s) = %q, %v; want %q", harnessBinaryPickerModule, got, err, body)
	}
	if got, err := read(harnessBinaryPickerModule); err != nil || string(got) != body {
		t.Fatalf("readWithWordNav(%s) = %q, %v; want %q", harnessBinaryPickerModule, got, err, body)
	}
	if len(seen) != 0 {
		t.Fatalf("%s reached the wrapped reader after build: %v", harnessBinaryPickerModule, seen)
	}
}

// TestHarnessBinaryPickerShipsInSettingsBundle verifies that once built,
// harness-binary-picker-classic.mjs is embedded and concatenated into
// SettingsScript after account-shared and before dashboard-settings-account-binary.js.
func TestHarnessBinaryPickerShipsInSettingsBundle(t *testing.T) {
	wsdevassets.Revert()
	raw, err := generatedAssetFrom(nil, harnessBinaryPickerModule)
	if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("frontend build has not run; node frontend/build.mjs emits " + harnessBinaryPickerModule)
	}
	if err != nil {
		t.Fatalf("build the frontend before building the daemon: %v", err)
	}
	if !bytes.Contains(raw, []byte("WsHarnessBinaryPicker =")) {
		t.Fatalf("%s missing classic global export WsHarnessBinaryPicker", harnessBinaryPickerModule)
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	bundle := string(assets.data.SettingsScript)
	shared := strings.Index(bundle, "window.WsSettingsAccountShared")
	gen := strings.Index(bundle, "WsHarnessBinaryPicker =")
	bin := strings.Index(bundle, "window.WsSettingsAccountBinary")
	harness := strings.Index(bundle, "window.WsSettingsAccountHarness")
	if shared < 0 || gen < 0 || bin < 0 || harness < 0 || !(shared < gen && gen < bin && bin < harness) {
		t.Fatalf("SettingsScript order invalid: shared=%d gen=%d bin=%d harness=%d", shared, gen, bin, harness)
	}
}
