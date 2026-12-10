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

func TestCompanionRigStudioLimbHandlesBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium acceptance")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is absent")
	}
	ensurePlaywrightBrowsersPath(t)
	fx := startCompanionVrmBrowserFixture(t, "limb-handles", func(c *CompanionConfig) { c.Enabled = true; c.Pack = "auto" })
	dir := filepath.Join(fx.packs, fx.vrm1ID)
	// Always use the synthetic fingers, independently of optional local sample avatars.
	companionTestWriteFile(t, dir, "model.vrm", buildRenderableSyntheticVRM(true))
	companionTestWriteFile(t, dir, "pack.json", []byte(fmt.Sprintf(`{"schema":"ws-companion-vrm/v1","id":%q,"name":"Limb Handles QA","model":"model.vrm","clips_v2":{"actions":[{"key":"limb_fk","description":"FK handles","duration_s":2},{"key":"limb_ik","description":"Owned IK handles","duration_s":2}]}}`, fx.vrm1ID)))
	companionTestWriteFile(t, dir, "clips-v2/limb_fk.clip2.json", []byte(`{"schema":"ws-companion-clip/v2","key":"limb_fk","dur":2,"steps":[["at",0],["bone","leftLowerArm",0,0,-25],["bone","rightLowerArm",0,0,25]]}`))
	companionTestWriteFile(t, dir, "clips-v2/limb_ik.clip2.json", []byte(`{"schema":"ws-companion-clip/v2","key":"limb_ik","dur":2,"steps":[["at",0],["ik","hand_l",["rel","hips",0.35,0.4,0.2],{"pole":["rel","hips",0.6,0.1,0.4],"rot":[0,0,0]}]]}`))
	fx.d.companionPacks.reload(fx.d.companionOptions())
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 4*time.Minute))
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/companion-rig-studio-limb-handles.browser.cjs", fx.base, fx.vrm1ID).CombinedOutput()
	t.Log(string(out))
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 77 {
		t.Skip("Playwright or cached Chromium is absent")
	}
	if err != nil {
		t.Fatalf("limb handles browser: %v", err)
	}
}
