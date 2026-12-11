//go:build browser

package wsdashboard

import "testing"

func TestCompanionRigStudioStreamSync(t *testing.T) {
	runNodeTestSuite(t, "../../frontend/src/lib/companion-rig-studio-author/workspace-sync.test.ts")
}
