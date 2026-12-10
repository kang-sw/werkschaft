//go:build browser

package wsdashboard

import "testing"

func TestSessionSwapVoiceTicketMapOverlays(t *testing.T) {
	runNodeTestSuite(t, "testdata/session-swap-voice-ticketmap-overlays.test.cjs")
}
