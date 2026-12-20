//go:build browser

package wsdashboard

import "testing"

func TestConversationDateSeparator(t *testing.T) {
	runNodeTestSuite(t, "testdata/conversation-date-separator.test.cjs")
}
