//go:build browser

package wsdashboard

import "testing"

func TestComposerPendingNavigationContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/composer-pending-nav.test.cjs")
}
