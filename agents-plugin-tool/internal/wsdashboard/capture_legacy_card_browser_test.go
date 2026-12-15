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

func TestCaptureRecoveryLegacyHTMLCard(t *testing.T) { runCaptureLegacyCard(t, "html") }
func TestCaptureRecoveryLegacySVGCard(t *testing.T)  { runCaptureLegacyCard(t, "svg") }

// These independently selectable cases run an unchanged historical renderer on
// the current isolated Go fixture. They do not certify a historical Go binary.
func runCaptureLegacyCard(t *testing.T, kind string) {
	t.Helper()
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
	}
	ensurePlaywrightBrowsersPath(t)
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	f := startPageFixture(t)
	writeSnapshot(t, f.dir, "livesession", liveSnap(time.Now(), wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}))
	f.d.snapshots.Invalidate(f.dir, "livesession")
	config, err := json.Marshal(map[string]string{
		"base": f.base, "inbox": sessionInbox(f.dir, "livesession"), "bundle": bundle, "kind": kind,
		"main": a.data.ScriptFile, "frame": a.data.FrameScriptFile,
		"oldMain": captureLegacyMain, "oldFrame": captureLegacyFrame,
		"oldMainSHA": captureLegacyMainSHA, "oldFrameSHA": captureLegacyFrameSHA,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/capture-legacy-card.browser.cjs", string(config))
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	t.Log(stdout.String())
	if stderr.Len() != 0 {
		t.Log(stderr.String())
	}
	if err != nil {
		t.Fatalf("legacy %s card: %v", kind, err)
	}
	completed := false
	for _, line := range strings.Split(stdout.String(), "\n") {
		var event struct {
			Case   string `json:"case"`
			Event  string `json:"event"`
			Passed bool   `json:"passed"`
		}
		if json.Unmarshal([]byte(line), &event) == nil && event.Case == "legacy "+kind+" card" && event.Event == "completed" && event.Passed {
			completed = true
		}
	}
	if !completed {
		t.Fatal("legacy card case exited without its positive completion marker")
	}
}
