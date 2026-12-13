//go:build browser

package wswhiteboard

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestRailScrollDeferralBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: Chromium subprocess")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium rail scroll deferral regression")
	}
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
