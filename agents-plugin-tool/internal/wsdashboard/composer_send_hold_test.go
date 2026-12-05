package wsdashboard

import "testing"

func TestComposerSendHoldContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/composer-send-hold.test.cjs")
}
