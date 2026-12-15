//go:build browser

package wsdashboard

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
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
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/tracker-scroll.browser.cjs").CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("tracker scroll browser: %v", err)
	}
}
