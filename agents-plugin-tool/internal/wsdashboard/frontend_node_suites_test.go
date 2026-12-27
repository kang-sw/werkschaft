//go:build browser

package wsdashboard

import "testing"

func TestRailForgetHoldContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/rail-forget-hold.test.cjs")
}

func TestFrontendBootstrapPromptContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "frontend-bootstrap-prompt.test.js")
}

func TestFrontendViewportFirstSwitchContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "frontend-viewport-first-switch.test.js")
}

func TestFrontendLoafPhase1Contracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	runNodeTestSuite(t, "frontend-loaf-phase1.test.js")
}

func TestFrontendLoafPhase2Contracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "frontend-loaf-phase2.test.js")
}

func TestFrontendHistoryBoundedContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "frontend-history-bounded.test.js")
	runNodeTestSuite(t, "frontend-history-gap-click.test.js")
}

func TestFrontendComposerSleepContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/composer-sleep.test.cjs")
}

func TestFrontendComposerAlarmContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/composer-alarm.test.cjs")
}

func TestFrontendDiagramSheetContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/diagram-sheet.test.cjs")
}

func TestFrontendLoafHotfixContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/loaf-hotfix.test.cjs")
	runNodeTestSuite(t, "../wswhiteboard/testdata/loaf-hotfix.test.cjs")
}

func TestFrontendRailLayoutContracts(t *testing.T) {
	runNodeTestSuite(t, "frontend-rail-layout.test.js")
}

func TestFrontendCompanionFrameCostContracts(t *testing.T) {
	runNodeTestSuite(t, "frontend-companion-frame-cost.test.js")
	runNodeTestSuite(t, "frontend-companion-pass-through.test.js")
}

func TestFrontendCompanionAuthorityContracts(t *testing.T) {
	runNodeTestSuite(t, "frontend-companion-default-pack-authority.test.js")
	runNodeTestSuite(t, "frontend-companion-host-authority.test.js")
	runNodeTestSuite(t, "frontend-companion-default-conductor.test.js")
	runNodeTestSuite(t, "frontend-companion-rig-studio-breakout.test.js")
}

func TestFrontendCompanionDirectorContracts(t *testing.T) {
	runNodeTestSuite(t, "frontend-companion-director.test.js")
	runNodeTestSuite(t, "frontend-companion-cues.test.js")
}

func TestFrontendLinkFolderPreviewContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	runNodeTestSuite(t, "testdata/link-folder-preview.test.cjs")
}

func TestCompanionBreakoutActuatorContracts(t *testing.T) {
	runNodeTestSuite(t, "frontend-companion-breakout-actuator.test.js")
}

func TestFrontendCompanionSceneryLifecycleContracts(t *testing.T) {
	runNodeTestSuite(t, "frontend-companion-scenery-lifecycle.test.js")
}

func TestFrontendCompanionVrmSpringContracts(t *testing.T) {
	runNodeTestSuite(t, "frontend-companion-vrm-spring.test.js")
}

func TestFrontendLoafPhase4Contracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/conv-closed-batch.test.cjs")
	runNodeTestSuite(t, "../wswhiteboard/testdata/stream-hydrate.test.cjs")
	runNodeTestSuite(t, "testdata/loaf-phase4-attribution.test.cjs")
	runNodeTestSuite(t, "testdata/loaf-phase4-assets.test.cjs")
}

func TestFrontendComposerMDIMEUndoContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/composer-md-ime-undo.test.cjs")
}

func TestFrontendConvTurnSummaryContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/conv-turn-summary.test.cjs")
}

func TestSwitchHotfixClient(t *testing.T) {
	runNodeTestSuite(t, "testdata/switch-hotfix.test.cjs")
}

func TestFrontendWsdoPreviewContracts(t *testing.T) {
	runNodeTestSuite(t, "frontend-wsdo-preview.test.js")
}

func TestFrontendStreamReconnectBackoffContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/stream-reconnect-backoff.test.cjs")
}

func TestFrontendClockChipContainmentContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/clock-chip-containment.test.cjs")
}

func TestFrontendUpdateFailedDetailContracts(t *testing.T) {
	runNodeTestSuite(t, "testdata/update-failed-detail.test.cjs")
}

func TestHTTPAuthModalContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("standalone Node suite runs in frontend verify")
	}
	runNodeTestSuite(t, "testdata/http-auth-modal.test.cjs")
}

func TestHTTPAuthRequestCardContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("standalone Node suite runs in frontend verify")
	}
	runNodeTestSuite(t, "testdata/http-auth-requests.test.cjs")
}

func TestHTTPAuthSettingsStoreContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("standalone Node suite runs in frontend verify")
	}
	runNodeTestSuite(t, "testdata/http-auth-settings.test.cjs")
}

func TestHTTPRedactionContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("standalone Node suite runs in frontend verify")
	}
	runNodeTestSuite(t, "testdata/http-redaction.test.cjs")
}
