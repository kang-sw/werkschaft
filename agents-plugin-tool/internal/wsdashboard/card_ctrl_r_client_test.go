//go:build browser

package wsdashboard

import "testing"

func TestCardCtrlRClient(t *testing.T) {
	runNodeTestSuite(t, "frontend-card-ctrl-r.test.js")
}
