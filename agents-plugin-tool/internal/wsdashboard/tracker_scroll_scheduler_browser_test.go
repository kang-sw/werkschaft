//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestTrackerScrollSchedulerVM(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "--test", "testdata/tracker-scroll.test.cjs").CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("tracker scroll VM: %v", err)
	}
}

func TestTrackerScrollSchedulerBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for tracker scroll Chromium acceptance")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/tracker-scroll.browser.cjs").CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("tracker scroll browser: %v", err)
	}
}
