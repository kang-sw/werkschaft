//go:build browser

package wsdashboard

import "testing"

func TestComposerSendHoldContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/composer-send-hold.test.cjs")
}

func TestComposerCompactSendHoldContracts(t *testing.T) {
	runNodeTestSuite(t, "frontend-compact-composer.test.js")
}
