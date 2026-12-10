//go:build browser

package wsdashboard

import (
	"os"
	"os/exec"
	"testing"
)

func TestTrackerRegistrationFrontend(t *testing.T) {
	if testing.Short() {
		t.Skip("Node frontend fixture")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	out, err := exec.Command(node, "--test", "tracker_registration_frontend.test.js").CombinedOutput()
	if err != nil {
		t.Fatalf("registration frontend: %v\n%s", err, out)
	}
	t.Logf("%s", out)
}

func TestTrackerRegistrationBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium frontend fixture")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("WS_PLAYWRIGHT_MODULE not set")
	}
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
