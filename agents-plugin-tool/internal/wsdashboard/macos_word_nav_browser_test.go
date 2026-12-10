//go:build browser

package wsdashboard

import (
	"testing"
)

// The word-navigation unit suite is TypeScript that node runs directly, so it
// needs no frontend build; CI also runs it through the frontend verify script.
func TestMacWordNavNodeSuite(t *testing.T) {
	runNodeTestSuite(t, "../../frontend/src/lib/macos-word-nav.test.ts")
}

// Baseline suite that covers the Tier Routing graph-first Settings check.
func TestFrontendSettingsSectionNodeSuite(t *testing.T) {
	runNodeTestSuite(t, "frontend-settings-section.test.js")
}
