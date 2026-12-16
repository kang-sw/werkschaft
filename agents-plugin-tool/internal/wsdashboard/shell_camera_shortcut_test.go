//go:build browser

package wsdashboard

import "testing"

// The shell's always-on window-camera shortcut handler and shared lazy mount
// in dashboard-shell-controls.js.
func TestShellCameraShortcutContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/shell-camera-shortcut.test.cjs")
}

func TestShellCameraShortcutMessageContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/shell-camera.test.cjs")
}
