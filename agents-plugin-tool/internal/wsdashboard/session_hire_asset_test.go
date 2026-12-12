package wsdashboard

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// TestReadWithWordNavServesSessionHireModel verifies that the optional
// classic session-hire model reads from the generated assets: an unbuilt
// checkout serves it empty without reaching static asset reads, and a dev
// root serves the compiled script.
func TestReadWithWordNavServesSessionHireModel(t *testing.T) {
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
	_, missingErr := generatedAssetFrom(root, sessionHireModelModule)
	assertMissingGeneratedModule(t, sessionHireModelModule, missingErr)
	wsdevassets.Swap(root)
	t.Cleanup(func() { wsdevassets.Revert() })

	var seen []string
	read := func(name string) ([]byte, error) {
		return readWithWordNav(func(name string) ([]byte, error) {
			seen = append(seen, name)
			return nil, fs.ErrNotExist
		})(name)
	}
	got, readErr := read(sessionHireModelModule)
	assertMissingOptionalModuleRead(t, sessionHireModelModule, got, readErr)

	const body = "window.WsSessionHireModel = (() => ({}))();\n"
	if err := writeLiveAsset(t, filepath.Join(gen, sessionHireModelModule), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := read(sessionHireModelModule); err != nil || string(got) != body {
		t.Fatalf("readWithWordNav(%s) = %q, %v; want %q", sessionHireModelModule, got, err, body)
	}
	if len(seen) != 0 {
		t.Fatalf("%s reached the wrapped reader: %v", sessionHireModelModule, seen)
	}
}

// TestSessionHireModelShipsAheadOfFragment verifies that the mention bundle,
// which loads before the main dashboard script, defines the model, and that
// the main script (holding dashboard-session-hire.js) consumes it without
// defining it.
func TestSessionHireModelShipsAheadOfFragment(t *testing.T) {
	wsdevassets.Revert()
	raw, err := generatedAssetFrom(nil, sessionHireModelModule)
	if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("frontend build has not run; node frontend/build.mjs emits " + sessionHireModelModule)
	}
	if err != nil {
		t.Fatalf("build the frontend before building the daemon: %v", err)
	}
	if !strings.Contains(string(raw), "WsSessionHireModel =") {
		t.Fatalf("%s missing classic global export WsSessionHireModel", sessionHireModelModule)
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(assets.data.MentionScript), "WsSessionHireModel =") {
		t.Fatal("MentionScript must define WsSessionHireModel for the session-hire fragment")
	}
	main := string(assets.data.InlineScript)
	if !strings.Contains(main, "window.WsSessionHireModel") || strings.Contains(main, "WsSessionHireModel =") {
		t.Fatal("the dashboard script must consume, not define, WsSessionHireModel")
	}
	if !strings.Contains(string(assets.data.CSS), ".d-hire-modal") {
		t.Fatal("the dashboard style must carry dashboard-session-hire.css")
	}
}
