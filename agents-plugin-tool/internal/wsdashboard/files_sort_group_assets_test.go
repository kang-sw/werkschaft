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

// TestReadWithWordNavServesFilesSortGroup verifies the build-independent
// generatedAssetFrom / readWithWordNav wiring for files-sort-group-classic.mjs:
// an unbuilt checkout returns nil, nil (no error), while a temp dev root serves
// the compiled classic script without falling back to static asset reads.
func TestReadWithWordNavServesFilesSortGroup(t *testing.T) {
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
	_, missingErr := generatedAssetFrom(root, filesSortGroupModule)
	assertMissingGeneratedModule(t, filesSortGroupModule, missingErr)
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
	got, readErr := read(filesSortGroupModule)
	assertMissingOptionalModuleRead(t, filesSortGroupModule, got, readErr)
	if len(seen) != 0 {
		t.Fatalf("%s reached the wrapped reader: %v", filesSortGroupModule, seen)
	}

	const body = "window.WsFilesSortGroup = (() => ({}))();\n"
	if err := writeLiveAsset(t, filepath.Join(gen, filesSortGroupModule), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, filesSortGroupModule); err != nil || string(got) != body {
		t.Fatalf("generatedAssetFrom(%s) = %q, %v; want %q", filesSortGroupModule, got, err, body)
	}
	if got, err := read(filesSortGroupModule); err != nil || string(got) != body {
		t.Fatalf("readWithWordNav(%s) = %q, %v; want %q", filesSortGroupModule, got, err, body)
	}
	if len(seen) != 0 {
		t.Fatalf("%s reached the wrapped reader after build: %v", filesSortGroupModule, seen)
	}
}

// TestFilesSortGroupShipsInFilesBundle verifies that once built,
// files-sort-group-classic.mjs is embedded and concatenated into
// FilesScript before files-dnd.js.
func TestFilesSortGroupShipsInFilesBundle(t *testing.T) {
	wsdevassets.Revert()
	raw, err := generatedAssetFrom(nil, filesSortGroupModule)
	if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("frontend build has not run; node frontend/build.mjs emits " + filesSortGroupModule)
	}
	if err != nil {
		t.Fatalf("build the frontend before building the daemon: %v", err)
	}
	if !bytes.Contains(raw, []byte("WsFilesSortGroup =")) {
		t.Fatalf("%s missing classic global export WsFilesSortGroup", filesSortGroupModule)
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	bundle := string(assets.data.FilesScript)
	gen := strings.Index(bundle, "WsFilesSortGroup =")
	dnd := strings.Index(bundle, "window.WsFilesDnd =")
	if gen < 0 || dnd < 0 || gen >= dnd {
		t.Fatalf("FilesScript order invalid: gen=%d dnd=%d", gen, dnd)
	}
}
