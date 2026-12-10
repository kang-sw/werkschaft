//go:build browser

package wsdashboard

import "testing"

// TestComposerUcmdCardRendererSuite runs the extracted WsUcmdCard renderer,
// .cq CSS scope, and popover Run/Ask/Edit/Instance Mode regression suite.
func TestComposerUcmdCardRendererSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	runNodeTestSuite(t, "testdata/composer-ucmd-card.test.cjs")
}
