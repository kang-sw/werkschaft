//go:build browser

package wsdashboard

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestFrontendRecoveryBrowser serves this checkout's live assets only in the
// fixture process. WS_LOOK_SHOTS optionally retains the two banner crops.
func TestFrontendRecoveryBrowser(t *testing.T) {
	node := prepareBrowserEnv(t)
	for _, key := range []string{"XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "USERPROFILE", "TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, t.TempDir())
	}
	if _, err := EnableDevAssets(filepath.Join("..", "..")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { wsdevassets.Revert() })
	for _, module := range []string{frontendRecoveryModule, recoveryBannerModule} {
		if _, err := generatedAsset(module); err != nil {
			if errors.Is(err, fs.ErrNotExist) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
				t.Skipf("build the frontend first: missing %s", module)
			}
			t.Fatal(err)
		}
	}

	// Register restoration before the fixture so its listener closes first.
	downloads := useDownloads(t)
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port, o.LAN, o.bindHost = 0, false, "127.0.0.1"
	})
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/frontend-recovery.browser.cjs", f.base, downloads).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium recovery acceptance: %v (context %v)", err, ctx.Err())
	}

	log := frontendErrorBytes(t, filepath.Join(f.dir, "frontend-errors.log"))
	if bytes.Contains(log, []byte("recovery-canary")) || bytes.Contains(log, []byte("unclean-exit")) {
		t.Fatal("diagnostic log leaked the canary or misclassified a clean reload")
	}
	var boot, redacted bool
	for _, line := range bytes.Split(bytes.TrimSpace(log), []byte("\n")) {
		var report frontendErrorRecord
		if err := json.Unmarshal(line, &report); err != nil {
			t.Fatal(err)
		}
		boot = boot || report.Kind == "boot"
		redacted = redacted || report.Kind == "error" && report.Message == "[redacted]"
	}
	if !boot || !redacted {
		t.Fatalf("missing persisted browser reports: boot=%t redacted=%t", boot, redacted)
	}

	files, err := os.ReadDir(downloads)
	if err != nil || len(files) != 1 {
		t.Fatalf("want exactly one dump in fixture Downloads, got %d files, err=%v", len(files), err)
	}
	z, err := zip.OpenReader(filepath.Join(downloads, files[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	for name, marker := range map[string]string{
		"summary.json":   "werkschaft.frontend-dump.v1",
		"console.json":   "interrupted fixture",
		"dom/shell.html": "ws-recovery-banner",
	} {
		body, err := fs.ReadFile(&z.Reader, name)
		if err != nil || !bytes.Contains(body, []byte(marker)) || bytes.Contains(body, []byte("recovery-canary")) {
			t.Errorf("dump %s: missing %q, leaked canary or unreadable entry (%v)", name, marker, err)
		}
	}
}
