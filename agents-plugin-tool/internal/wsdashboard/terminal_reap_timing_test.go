//go:build timing

package wsdashboard

import (
	"testing"
	"time"
)

func TestTerminalReapStalledViewerDrainBudget(t *testing.T) {
	if elapsed := terminalReapStalledViewer(t); elapsed < terminalDrainWait || elapsed > terminalDrainWait+time.Second {
		t.Fatalf("stalled viewer drain took %s", elapsed)
	}
}

func TestTerminalRealHolderLastViewerLeaveDrainBudget(t *testing.T) {
	if elapsed := terminalRealHolderLastViewerLeavesAfterExit(t); elapsed >= terminalDrainWait {
		t.Fatalf("last viewer leave did not wake drain: %s", elapsed)
	}
}
