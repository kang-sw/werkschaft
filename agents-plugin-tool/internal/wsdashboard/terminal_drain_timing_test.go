//go:build timing

package wsdashboard

import (
	"testing"
	"time"
)

func TestTerminalStalledViewerDrainWindow(t *testing.T) {
	testTerminalStalledViewer(t, func(elapsed time.Duration) {
		if elapsed < terminalDrainWait || elapsed > terminalDrainWait+time.Second {
			t.Fatalf("stalled viewer drain took %s", elapsed)
		}
	})
}

func TestTerminalLastViewerLeaveWakeLatency(t *testing.T) {
	testTerminalLastViewerLeaves(t, func(elapsed time.Duration) {
		if elapsed >= terminalDrainWait {
			t.Fatalf("last viewer leave did not wake drain: %s", elapsed)
		}
	})
}
