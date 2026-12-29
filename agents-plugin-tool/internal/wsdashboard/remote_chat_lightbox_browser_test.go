//go:build browser

package wsdashboard

import (
	"os/exec"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestRemoteChatLightboxBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/remote-chat-lightbox.browser.cjs").CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium remote chat lightbox: %v", err)
	}
}
