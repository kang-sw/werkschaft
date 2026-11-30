//go:build heavy

package wsdashboard

import (
	"os/exec"
	"testing"
)

func TestInlineCapsulesBehavior(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; run testdata/capsules.test.cjs locally")
	}
	out, err := exec.Command(node, "testdata/capsules.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("inline capsule cases: %v\n%s", err, out)
	}
	t.Log(string(out))
}

func TestComposerInlineWireAndHelpers(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	out, err := exec.Command(node, "testdata/composer-inline.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("inline composer wire and helpers: %v\n%s", err, out)
	}
	t.Log(string(out))
}
