package wsdashboard

import "testing"

func TestFrontendSettingsBundle(t *testing.T) {
	runNodeTestSuite(t, "frontend-settings-bundle.test.js")
}

func TestTierRoutingModel(t *testing.T) {
	runNodeTestSuite(t, "testdata/tier-routing-model.test.cjs")
}
