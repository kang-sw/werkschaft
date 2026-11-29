package wsdashboard

import "testing"

// The web card's isolated browser: the top page's relay, the card frame's
// bounds and covers, the card routing in webcard.js, and the shell's cleanup.
func TestWebCardNativeBrowserContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/webcard-native.test.cjs")
}
