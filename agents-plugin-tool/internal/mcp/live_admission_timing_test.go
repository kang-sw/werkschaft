//go:build timing

package mcp

import (
	"testing"
	"time"
)

func TestLiveAdmissionFullyHangingDaemonLatency(t *testing.T) {
	runFullyHangingAdmission(t, func(attach func()) {
		start := time.Now()
		attach()
		// One production 2s admission deadline, plus 1s scheduler tolerance.
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Fatalf("registration + attachment took %v, want one 2s admission budget", elapsed)
		}
	})
}
