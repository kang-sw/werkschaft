//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestCompanionRigStudioLayoutBrowser asserts the clean-v2 Studio layout
// invariants (single-row bars, unclipped popovers, Inspector beside a stable
// drawer, joint dots off by default, the captioned 4-View composer card) at
// 960x720, 1280x800 and 1440x900 in Dark and Light. Optional
// WS_STUDIO_LAYOUT_SHOTS (absolute dir) saves one PNG per state.
func TestCompanionRigStudioLayoutBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy browser fixture")
	}
	shots := os.Getenv("WS_STUDIO_LAYOUT_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_STUDIO_LAYOUT_SHOTS must be absolute")
	}
	fx := startCompanionVrmBrowserFixture(t, "layout", func(c *CompanionConfig) {
		c.Enabled = true
		c.Pack = "auto"
		c.Preset = ""
	})
	fx.d.SetCompanionStudioSession(func(id, root string) (CompanionStudioSession, error) {
		return CompanionStudioSession{ReplyID: "alpha02", SessionKey: "layout-" + id}, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/companion-rig-studio-layout.browser.cjs", fx.base, fx.vrm1ID, shots).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Rig Studio layout browser verification: %v", err)
	}
}
