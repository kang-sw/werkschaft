//go:build browser

package wsdashboard

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Exercise the hire picker even when the separate visual capture is disabled.
func TestHireModelPickerBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	shots := os.Getenv("WS_HIRE_CAPTURE_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_HIRE_CAPTURE_SHOTS must be absolute")
	}
	creator := &hireFake{}
	f := startPageFixture(t, func(o *DaemonOptions) {
		creator.dir = o.Dir
		o.Agents = creator
	})
	f.src.setPage("hiredsession", PageContent{HasBoard: true})
	enableHiring(t, f.d, "livesession")
	p := requestHiring(t, f.d, "livesession")
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/model-picker.browser.cjs", f.base, p.ID, shots).CombinedOutput()
	if err != nil {
		t.Fatalf("hire model picker in Chromium: %v\n%s", err, out)
	}
	creator.mu.Lock()
	defer creator.mu.Unlock()
	if len(creator.launches) != 1 {
		t.Fatalf("expected one approval, got %+v", creator.launches)
	}
	got := creator.launches[0]
	if got.Harness != p.Harness || got.Model != "sonnet" || got.Effort != "high" || got.PermissionMode != "plan" {
		t.Fatalf("unexpected hire selection: %+v", got)
	}
}
