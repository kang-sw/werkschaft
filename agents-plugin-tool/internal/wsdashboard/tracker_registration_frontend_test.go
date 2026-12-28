//go:build browser

package wsdashboard

import (
	"os/exec"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestTrackerRegistrationBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium frontend fixture")
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	out, err := exec.Command(node, "testdata/tracker-registration.browser.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("registration browser: %v\n%s", err, out)
	}
	t.Logf("%s", out)
}
