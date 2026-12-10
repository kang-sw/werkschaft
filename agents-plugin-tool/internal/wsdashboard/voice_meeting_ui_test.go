//go:build browser

package wsdashboard

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFrontendVoiceMeetingContracts(t *testing.T) {
	runNodeTestSuite(t, "frontend-voice-meeting.test.js")
}

func TestFrontendVoiceMeetingPTTContracts(t *testing.T) {
	runNodeTestSuite(t, "frontend-voice-phase3.test.js")
}

func TestFrontendVoiceMeetingBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for isolated Chromium meeting acceptance")
	}
	if _, err := os.Stat("assets/generated/voice-chunker-classic.mjs"); err != nil {
		t.Skip("build the frontend for the real meeting capture bundle")
	}
	t.Setenv("WS_MEETING_CAPTURE", filepath.Join(t.TempDir(), "meeting-dark.png"))
	runNodeTestSuite(t, "testdata/voice-meeting.browser.cjs")
}
