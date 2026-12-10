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

// Isolated packs and clips: no mutations of shared studio fixtures.
func TestCompanionRigStudioQuadBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium acceptance")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is absent")
	}
	ensurePlaywrightBrowsersPath(t)
	fx := startCompanionVrmBrowserFixture(t, "quad", func(c *CompanionConfig) {
		c.Enabled = true
		c.Pack = "auto"
	})
	// One reply per pack: the daemon refuses to rebind a reply to another pack,
	// and the harness switches packs while quad mode is active.
	fx.d.SetCompanionStudioSession(func(id, root string) (CompanionStudioSession, error) {
		reply := "alpha05"
		switch id {
		case fx.vrm1ID:
			reply = "alpha02"
		case fx.vrm0ID:
			reply = "alpha04"
		}
		return CompanionStudioSession{ReplyID: reply, SessionKey: "quad-" + id}, nil
	})
	const clipJSON = `{"schema":"ws-companion-clip/v2","key":"quad","dur":2,"steps":[["at",0],["ik","hand_l",["rel","hips",0.35,0.4,0.2],{"pole":["rel","hips",0.6,0.1,0.4],"rot":[0,0,0]}],["prop","phone",["world",["rel","hips",-0.3,0.4,0.2]],{"rot":[0,0,0]}]]}`
	for _, entry := range []struct {
		id   string
		name string
	}{
		{id: fx.vrm1ID, name: "Quad QA VRM1"},
		{id: fx.vrm0ID, name: "Quad QA VRM0"},
	} {
		dir := filepath.Join(fx.packs, entry.id)
		companionTestWriteFile(t, dir, "pack.json", []byte(fmt.Sprintf(
			`{"schema":"ws-companion-vrm/v1","id":%q,"name":%q,"model":"model.vrm","clips_v2":{"actions":[{"key":"quad","description":"Quad QA","duration_s":2}]}}`,
			entry.id, entry.name,
		)))
		companionTestWriteFile(t, dir, "clips-v2/quad.clip2.json", []byte(clipJSON))
	}
	fx.d.companionPacks.reload(fx.d.companionOptions())
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 4*time.Minute))
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/companion-rig-studio-quad.browser.cjs", fx.base, fx.vrm1ID, fx.vrm0ID).CombinedOutput()
	t.Log(string(out))
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 77 {
		t.Skip("Playwright or cached Chromium is absent")
	}
	if err != nil {
		t.Fatalf("quad browser: %v", err)
	}
}
