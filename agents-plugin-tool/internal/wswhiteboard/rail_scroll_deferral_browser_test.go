//go:build browser

package wswhiteboard

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestRailScrollDeferralBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: Chromium subprocess")
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/rail-scroll-deferral.browser.cjs").CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("rail scroll deferral: %v", err)
	}
}
