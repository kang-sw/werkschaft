//go:build browser

package wsdashboard

import (
	"os/exec"
	"testing"
)

// TestNotificationSelectionAndDelivery verifies routine update suppression and
// approval delivery (native first, then browser or toast) in node.
func TestNotificationSelectionAndDelivery(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	out, err := exec.Command(node, "testdata/notifications.test.cjs").CombinedOutput()
	if err != nil {
		t.Fatalf("notifications fixture: %v\n%s", err, out)
	}
	t.Log(string(out))
}
