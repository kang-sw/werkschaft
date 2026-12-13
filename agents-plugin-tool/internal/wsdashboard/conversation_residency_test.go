//go:build browser

package wsdashboard

import "testing"

func TestConversationResidency(t *testing.T) {
	runNodeTestSuite(t, "testdata/conversation-residency.test.cjs")
}
