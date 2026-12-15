//go:build browser

package wsdashboard

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestRemoteChatShellBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a dashboard daemon and Chromium")
	}
	wstestutil.RequirePlaywright(t)
	if name, _ := remoteChatAsset(); name == "" {
		t.Skip("frontend build has not run")
	}
	preserveRemoteBrowserCache(t)
	base, _ := railDragFixture(t, "discuss", "mainlead", "cirow", "sosterm", "execfour", "execfive", "execone", "exectwo", "execthree")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/remote-chat.browser.cjs", base).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("remote chat shell acceptance: %v", err)
	}
}
