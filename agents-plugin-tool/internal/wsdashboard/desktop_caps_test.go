//go:build browser

package wsdashboard

import "testing"

// The desktop shell capability helper (window.WsDesktopCaps) with and
// without a shell declaration, and the native speech gate built on it.
func TestDesktopCapsContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/desktop-caps.test.cjs")
}

// The runtime update notice over the shared toast stack.
func TestRuntimeUpdateNoticeContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/runtime-update.test.cjs")
}
