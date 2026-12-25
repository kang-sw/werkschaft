//go:build browser

package wsdashboard

import (
	"testing"
)

func TestFrontendSettingsBundle(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "frontend-settings-bundle.test.js")
}

func TestTierRoutingModel(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/tier-routing-model.test.cjs")
}

func TestTierRoutingUI(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/tier-routing-ui.test.cjs")
}

func TestTierRoutingScopeUI(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/tier-routing-scope-ui.test.cjs")
}

func TestSettingsTransferHooks(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/settings-transfer-hooks.test.cjs")
}

func TestFrontendSettingsNav(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "frontend-settings-nav.test.js")
}

func TestFrontendSettingsSearch(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "frontend-settings-search.test.js")
}

func TestFrontendSettingsAbout(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "frontend-settings-about.test.js")
}

func TestTierRoutingBundleOps(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/tier-routing-bundle-ops.test.cjs")
}
