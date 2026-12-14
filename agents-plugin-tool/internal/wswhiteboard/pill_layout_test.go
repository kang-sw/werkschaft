package wswhiteboard

import (
	"os/exec"
	"testing"
)

func TestPillLayout(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; run testdata/pill-layout.test.cjs locally")
	}
	out, err := exec.Command(node, "testdata/pill-layout.test.cjs").CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("pill layout: %v", err)
	}
}
