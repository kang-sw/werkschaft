package wswhiteboard

import (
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
