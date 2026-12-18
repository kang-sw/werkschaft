//go:build browser

package wswhiteboard

import (
	"os/exec"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDogfoodBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	out, err := exec.Command(node, "--test", "testdata/dogfood-browser.test.cjs").CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("dogfood Chromium: %v", err)
	}
}
