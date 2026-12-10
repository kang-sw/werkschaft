//go:build browser

package wsdashboard

import "testing"

func TestDogfoodBridges(t *testing.T) {
	runNodeTestSuite(t, "testdata/dogfood-bridges.test.cjs")
}

func TestDogfoodHandoff(t *testing.T) {
	runNodeTestSuite(t, "testdata/dogfood-handoff.test.cjs")
}
