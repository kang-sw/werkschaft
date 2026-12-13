package wswhiteboard

import (
	"os"
	"testing"
)

// schedulerHarness installs the production document scheduler before consumers.
// The legacy path lets the same harness verify pre-relocation source trees.
func schedulerHarness(t *testing.T) string {
	t.Helper()
	phase, err := os.ReadFile("assets/layout-phase.js")
	if os.IsNotExist(err) {
		phase, err = os.ReadFile("../wsdashboard/assets/dashboard-layout-phase.js")
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(phase)
}
