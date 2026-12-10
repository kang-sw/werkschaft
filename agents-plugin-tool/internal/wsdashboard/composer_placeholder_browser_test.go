//go:build browser

package wsdashboard

import (
	"os/exec"
	"testing"
)

// The node-vm fixture instruments the real autosize setup and input listener.
// It forbids visible-field geometry reads, checks the CSS-sized paths never
// schedule measurements, and exercises the older-textarea frame fallback.
func TestComposerAutosizeClient(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; run testdata/composer-autosize.test.cjs locally")
	}
	out, err := exec.Command(node, "testdata/composer-autosize.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("composer autosize cases: %v\n%s", err, out)
	}
	t.Log(string(out))
}

func TestComposerEnterScrollFollowClient(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; run testdata/composer-scroll-follow.test.cjs locally")
	}
	out, err := exec.Command(node, "--test", "testdata/composer-scroll-follow.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("composer scroll-follow cases: %v\n%s", err, out)
	}
	t.Log(string(out))
}
