//go:build browser

package wsdashboard

import "testing"

// TestFrameInlineClient runs the inline-asset injection tests (ticket 261123
// Phase 3 Part 2): escaping, fallback, dedup and exact-tag matching.
func TestFrameInlineClient(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/frame-inline.test.cjs")
}
