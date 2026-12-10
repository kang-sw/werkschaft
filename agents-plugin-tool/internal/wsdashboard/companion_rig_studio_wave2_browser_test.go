//go:build browser

package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Complements selection, layout and onion suites with integrated view/navigation
// acceptance. Optional WS_RIG_STUDIO_QA_SHOTS saves matching mockup/production PNGs.
func TestCompanionRigStudioWave2Browser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium acceptance")
	}
	if shots := os.Getenv("WS_RIG_STUDIO_QA_SHOTS"); shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_RIG_STUDIO_QA_SHOTS must be absolute")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is absent")
	}
	ensurePlaywrightBrowsersPath(t)
	fx := startCompanionVrmBrowserFixture(t, "wave2", func(c *CompanionConfig) { c.Enabled = true; c.Pack = "auto" })
	dir := filepath.Join(fx.packs, fx.vrm1ID)
	companionTestWriteFile(t, dir, "pack.json", []byte(fmt.Sprintf(`{"schema":"ws-companion-vrm/v1","id":%q,"name":"Wave 2 QA","model":"model.vrm","actions":[%s]}`,
		fx.vrm1ID, companionTestEntryJSON("legacy_wave", "clip", "Legacy wave", true, ""))))
	companionTestWriteFile(t, dir, "clips/legacy_wave.clip.json", []byte(companionTestClipJSON("legacy_wave", false, "")))
	seedStudioMixerPack(t, dir)
	fx.d.companionPacks.reload(fx.d.companionOptions())
	fx.d.SetCompanionStudioSession(func(id, root string) (CompanionStudioSession, error) {
		return CompanionStudioSession{ReplyID: "alpha02", SessionKey: "wave2-" + id}, nil
	})
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 6*time.Minute))
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/companion-rig-studio-wave2.browser.cjs", fx.base, fx.vrm1ID).CombinedOutput()
	t.Log(string(out))
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 77 {
		t.Skip("Playwright or cached Chromium is absent")
	}
	if err != nil {
		t.Fatalf("Wave 2 browser: %v", err)
	}
}
