//go:build browser

package wswhiteboard

import (
	"os"
	"os/exec"
	"testing"
)

func TestDogfoodBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE and run without -short for Chromium acceptance")
	}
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
