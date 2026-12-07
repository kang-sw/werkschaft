package wswhiteboard

import (
	"os"
	"os/exec"
	"testing"
)

func TestHistoryRangeClickRegressions(t *testing.T) {
	if testing.Short() {
		t.Skip("Node subprocess fixture")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	out, err := exec.Command(node, "--test", "history_range_click.test.cjs").CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatal(err)
	}
}

func TestHistoryRangeStickyFocusBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium subprocess fixture")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium acceptance")
	}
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
