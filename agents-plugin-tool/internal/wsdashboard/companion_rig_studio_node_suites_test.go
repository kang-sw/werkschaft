//go:build browser

package wsdashboard

import "testing"

// CI runs go test, so each classic Rig Studio node suite needs a Go entry.
// The composer pre-send gate and the save-scope/late-ACK fences live here.
func TestRigStudioClassicNodeSuites(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	for _, script := range []string{
		"frontend-companion-rig-studio.test.js",
		"frontend-companion-rig-studio-quad.test.js",
		"frontend-companion-rig-studio-composer.test.js",
		"frontend-companion-rig-studio-history.test.js",
		"frontend-companion-rig-studio-pip.test.js",
		"frontend-companion-rig-studio-save.test.js",
		"frontend-companion-rig-studio-v2.test.js",
		"frontend-companion-rig-studio-sentinel.test.js",
		"frontend-companion-rig-studio-joint-dots.test.js",
		"frontend-companion-rig-studio-stage.test.js",
		"frontend-companion-rig-studio-replay.test.js",
		// Phase 3 direct manipulation: default-hidden translate axes and limb-handle routing.
		"frontend-companion-rig-studio-limb-handles.test.js",
		"frontend-companion-phone-grip.test.js",
		"frontend-companion-vrm-lifecycle.test.js",
		"frontend-companion-vrm-spawn.test.js",
		// The Studio capture hand-off into the compact chat composer (4-View card).
		"testdata/composer-attach-ref.test.cjs",
	} {
		t.Run(script, func(t *testing.T) { runNodeTestSuite(t, script) })
	}
}
