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

// TestReadWithWordNavServesLockPool verifies the build-independent
// generatedAssetFrom / readWithWordNav wiring for lock-pool-classic.mjs:
// an unbuilt checkout returns nil, nil (no error), while a temp dev root serves
// the compiled classic script without falling back to static asset reads.
func TestReadWithWordNavServesLockPool(t *testing.T) {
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
	_, missingErr := generatedAssetFrom(root, "lock-pool-classic.mjs")
	assertMissingGeneratedModule(t, "lock-pool-classic.mjs", missingErr)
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
	got, readErr := read("lock-pool-classic.mjs")
	assertMissingOptionalModuleRead(t, "lock-pool-classic.mjs", got, readErr)
	if len(seen) != 0 {
		t.Fatalf("%s reached the wrapped reader: %v", "lock-pool-classic.mjs", seen)
	}

	const body = "window.WsLockPool = (() => ({}))();\n"
	if err := writeLiveAsset(t, filepath.Join(gen, "lock-pool-classic.mjs"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := generatedAssetFrom(root, "lock-pool-classic.mjs"); err != nil || string(got) != body {
		t.Fatalf("generatedAssetFrom(%s) = %q, %v; want %q", "lock-pool-classic.mjs", got, err, body)
	}
	if got, err := read("lock-pool-classic.mjs"); err != nil || string(got) != body {
		t.Fatalf("readWithWordNav(%s) = %q, %v; want %q", "lock-pool-classic.mjs", got, err, body)
	}
	if len(seen) != 0 {
		t.Fatalf("%s reached the wrapped reader after build: %v", "lock-pool-classic.mjs", seen)
	}
}

// Verify the complete production assembler, not just the optional module reader.
func TestLockPoolShipsInDashboardScript(t *testing.T) {
	wsdevassets.Revert()
	raw, err := generatedAssetFrom(nil, "lock-pool-classic.mjs")
	if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		t.Skip("frontend build has not run")
	}
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte("WsLockPool =")) {
		t.Fatal("missing typed pool export")
	}
	direct, err := readDashboardSource(embeddedDashboardAsset, "dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	built, err := buildDashboardAssets(wsdevassets.Embedded(), embeddedDashboardAsset)
	if err != nil {
		t.Fatal(err)
	}
	for label, source := range map[string]string{"direct": string(direct), "page": string(built.data.Script), "inline": string(built.data.InlineScript)} {
		gen, locks := strings.Index(source, "WsLockPool ="), strings.Index(source, "function lkLoad()")
		if gen < 0 || locks < gen || strings.Count(source, "var WsLockPool =") != 1 || strings.Count(source, "window.WsLockPool =") != 1 {
			t.Fatalf("%s grouping module order/count: generated=%d locks=%d", label, gen, locks)
		}
	}
}
