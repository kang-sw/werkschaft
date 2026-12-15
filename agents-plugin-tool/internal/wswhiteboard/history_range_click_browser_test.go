//go:build browser

package wswhiteboard

import (
	"os/exec"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestHistoryRangeStickyFocusBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium subprocess fixture")
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	out, err := exec.Command(node, "testdata/history-range-click.browser.cjs").CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatal(err)
	}
}
