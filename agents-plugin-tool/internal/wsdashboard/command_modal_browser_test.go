//go:build browser

package wsdashboard_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The model transport is controlled, but lifecycle, persistence, board history,
// search routes, transcript streaming and browser components are production code.
func TestCommandModalBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	// Freeze only auth revalidation; retain the ordinary login and cookie guard.
	f := newCommandModalFixture(t, wsdashboard.FreezeCommandModalSecretClock)
	seedCommandModalSearch(t, f)
	repo, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := json.Marshal(map[string]any{
		"base": f.base, "ctrl": f.ctrl, "cookie": f.cookie,
		"leadA": f.leadA, "leadB": f.leadB,
		"miniA": f.miniA, "miniB": f.miniB,
		"mockup":    filepath.Join(repo, "ai-docs/assets/mockups/261206/ctrl-k-command-chat"),
		"visualDir": os.Getenv("WS_COMMAND_MODAL_VISUAL_DIR"),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/command-modal.browser.cjs", string(cfg)).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("real daemon command modal Chromium acceptance: %v", err)
	}
}
