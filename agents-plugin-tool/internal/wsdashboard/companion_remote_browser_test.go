package wsdashboard

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestCompanionRemoteToggleBrowser exercises the shared shell scripts and
// Companion controls in Chromium with deterministic network and broker fixtures.
func TestCompanionRemoteToggleBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium Companion Remote acceptance")
	}
	if _, err := generatedAsset("companion-remote-toggle.mjs"); err != nil {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal(err)
		}
		t.Skipf("frontend build has not run: %v", err)
	}
	ensurePlaywrightBrowsersPath(t)
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 3*time.Minute))
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", filepath.Join("..", "..", "scripts", "test-companion-remote-browser.mjs")).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium Companion Remote: %v", err)
	}
}

// A dev source must serve the new module from its own generated directory,
// including after a rebuild, without relying on any embedded build output.
func TestCompanionRemoteGeneratedAssetDevRoot(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0755); err != nil {
		t.Fatal(err)
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	const name = "companion-remote-toggle.mjs"
	if _, err := generatedAssetFrom(root, name); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("unbuilt dev module: %v; want fs.ErrNotExist", err)
	}
	for _, body := range []string{"window.wsCompanionRemote = {};\n", "window.wsCompanionRemote = { rebuilt: true };\n"} {
		if err := os.WriteFile(filepath.Join(gen, name), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
		got, err := generatedAssetFrom(root, name)
		if err != nil || string(got) != body {
			t.Fatalf("dev module = %q, %v; want %q", got, err, body)
		}
	}
}
