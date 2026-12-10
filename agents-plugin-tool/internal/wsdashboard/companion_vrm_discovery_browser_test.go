//go:build browser

package wsdashboard

import (
	"testing"
)

// TestVrmDiscoveryNodeSuite runs the shared VRoid discovery helper contract and
// the onboarding/settings link parity checks in CI via runNodeTestSuite.
func TestVrmDiscoveryNodeSuite(t *testing.T) {
	runNodeTestSuite(t, "frontend-vrm-discovery.test.js")
}
