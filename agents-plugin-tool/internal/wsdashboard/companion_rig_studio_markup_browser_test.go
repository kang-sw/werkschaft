//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestCompanionRigStudioMarkupBrowser verifies Rig Studio 4-View snapshot
// pencil/eraser markup, smooth ctrlKey wheel zoom and Space pan, coordinate
// mapping, PNG upload and removable composer attachment, collapsed chat
// expansion, pack-change and upload-failure guards, and keyboard isolation.
// Dark/Light 1280x800 screenshots write to WS_STUDIO_CAPTURE_DIR when set or
// /tmp/rig-studio-markup-shots (os.tmpdir()/rig-studio-markup-shots on Windows).
func TestCompanionRigStudioMarkupBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	shots := os.Getenv("WS_STUDIO_CAPTURE_DIR")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_STUDIO_CAPTURE_DIR must be absolute")
	}
	fx := startCompanionVrmBrowserFixture(t, "markup", func(c *CompanionConfig) {
		c.Enabled = true
		c.Pack = "auto"
		c.Preset = ""
	})
	fx.d.SetCompanionStudioSession(func(id, root string) (CompanionStudioSession, error) {
		reply := "alpha05"
		switch id {
		case fx.vrm1ID:
			reply = "alpha02"
		case fx.vrm0ID:
			reply = "alpha04"
		}
		return CompanionStudioSession{ReplyID: reply, SessionKey: "markup-" + id}, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/companion-rig-studio-markup.browser.cjs",
		fx.base, fx.vrm0ID, fx.vrm1ID, shots).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Rig Studio markup browser verification: %v", err)
	}
}
