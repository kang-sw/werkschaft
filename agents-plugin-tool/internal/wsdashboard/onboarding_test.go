//go:build browser

package wsdashboard

import "testing"

// TestHomeOnboardingContracts runs the unit suite of Home's permanent setup
// and guide card: the chapter math, the local-only boot, the table of
// contents and its marks, revalidation (the shell showing the frame, a storage
// change, Settings closing), Harnesses readiness and the sign-in poll, the
// Companion tiers, the Guide chapters, completion persistence, and teardown.
func TestHomeOnboardingContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/onboarding.test.cjs")
	runNodeTestSuite(t, "testdata/onboarding-companion.test.cjs")
	runNodeTestSuite(t, "frontend-compaction-widget.test.js")
}

// TestHomeOnboardingTourContracts runs the live tour suite: the visible-target
// filter, the shell runner's WsDaemonGuide script, title card, and state
// relay, and the card's Live tour chapter.
func TestHomeOnboardingTourContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/onboarding-tour.test.cjs")
}

// TestOnboardingReleaseNotesClient runs the Home Tutorial Hub Release Notes
// unit suite: always-collapsed initial load, badge popover open/close/Escape/Pin,
// wide docked card, version switching, read-version persistence, narrow
// viewport adaptation, reactive data-lang reload, and empty/error fallback.
func TestOnboardingReleaseNotesClient(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/onboarding-release-notes.test.cjs")
}
