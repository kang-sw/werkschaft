//go:build browser

package wsdashboard

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Each subtest owns its server, inbox and Chromium context. The supplied scripts
// are the unchanged 3de23e63b4 renderer; this does not certify an old Go binary.
func TestCaptureRecoveryLegacyInterrupt(t *testing.T) {
	bundle := os.Getenv("WS_CAMERA_LEGACY_BUNDLE")
	if bundle == "" {
		t.Skip("opt in with WS_CAMERA_LEGACY_BUNDLE containing the pinned 3de23e63b4 scripts")
	}
	if testing.Short() {
		t.Fatal("explicit legacy acceptance requires browser mode")
	}
	wstestutil.RequirePlaywright(t)
	for name, hash := range map[string]string{captureLegacyMain: captureLegacyMainSHA, captureLegacyFrame: captureLegacyFrameSHA} {
		body, err := os.ReadFile(filepath.Join(bundle, name))
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprintf("%x", sha256.Sum256(body)) != hash {
			t.Fatalf("legacy script pin mismatch: %s", name)
		}
		if bytes.Contains(body, []byte("ws.dashboard.recovery.capture")) {
			t.Fatalf("legacy script knows protected recovery: %s", name)
		}
	}
	ensurePlaywrightBrowsersPath(t)
	for _, name := range []string{"protected", "entry_b", "entry_show", "entry_edit", "entry_discard", "entry_send", "failed_first", "failed_update", "lost_ack", "exit_before", "exit_after", "exit_newer", "exit_rewrite", "exit_send", "held_durable", "mixed_cancel"} {
		t.Run(name, func(t *testing.T) {
			a, err := loadDashboardAssets()
			if err != nil {
				t.Fatal(err)
			}
			f := startPageFixture(t)
			writeSnapshot(t, f.dir, "livesession", liveSnap(time.Now(), wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}))
			f.d.snapshots.Invalidate(f.dir, "livesession")
			config, err := json.Marshal(map[string]string{
				"base": f.base, "inbox": sessionInbox(f.dir, "livesession"), "bundle": bundle, "case": name,
				"main": a.data.ScriptFile, "frame": a.data.FrameScriptFile,
				"oldMain": captureLegacyMain, "oldFrame": captureLegacyFrame,
				"oldMainSHA": captureLegacyMainSHA, "oldFrameSHA": captureLegacyFrameSHA,
			})
			if err != nil {
				t.Fatal(err)
			}
			budget := 3 * time.Minute
			if ci := os.Getenv("CI"); ci != "" && ci != "0" && !strings.EqualFold(ci, "false") {
				budget *= 3
			}
			ctx, cancel := context.WithTimeout(context.Background(), budget)
			defer cancel()
			cmd := exec.CommandContext(ctx, "node", "testdata/capture-legacy-interrupt.browser.cjs", string(config))
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err = cmd.Run()
			t.Log(stdout.String())
			if stderr.Len() != 0 {
				t.Log(stderr.String())
			}
			if err != nil {
				t.Fatalf("legacy interruption %s: %v", name, err)
			}
			completed := false
			for _, line := range strings.Split(stdout.String(), "\n") {
				var event struct {
					Case   string `json:"case"`
					Event  string `json:"event"`
					Passed bool   `json:"passed"`
				}
				if json.Unmarshal([]byte(line), &event) == nil && event.Case == name && event.Event == "completed" && event.Passed {
					completed = true
				}
			}
			if !completed {
				t.Fatal("historical case exited without its positive completion marker")
			}
		})
	}
}
