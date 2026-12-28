//go:build browser

package wsdashboard

import (
	"os/exec"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestTrackerProjectionBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	out, err := exec.Command(node, "testdata/tracker-projection.browser.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("projection browser: %v\n%s", err, out)
	}
	t.Logf("%s", out)
}
