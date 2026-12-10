//go:build browser

package wsdashboard

import "testing"

func TestTopicCloseAdmission(t *testing.T) {
	runNodeTestSuite(t, "testdata/topic-close-admission.test.cjs")
}
