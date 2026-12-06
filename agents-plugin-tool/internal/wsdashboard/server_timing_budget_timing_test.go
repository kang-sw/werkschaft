//go:build timing

package wsdashboard

import (
	"testing"
	"time"
)

// TestServerTimingRepresentativeFragmentLeafGapBudget asserts the real elapsed
// unaccounted gap between total and the sum of exclusive leaf spans stays
// within 5ms on a representative live fragment response (Category C timing lane;
// deterministic non-overlap and active-leaf coverage stay in
// TestServerTimingExclusiveLeafAccountingRepresentativeFragment).
func TestServerTimingRepresentativeFragmentLeafGapBudget(t *testing.T) {
	for _, s := range runRepresentativeFragmentTiming(t) {
		if s.unaccounted > 5*time.Millisecond {
			t.Fatalf("encoding=%q unaccounted leaf gap %s > 5ms (total=%s leaves=%s): %s",
				s.encoding, s.unaccounted, s.totalDur, s.leafSumDur, s.header)
		}
		if s.headerTotalMs-s.headerLeafMs > 5.0 {
			t.Fatalf("encoding=%q header unaccounted %.2fms > 5ms: %s",
				s.encoding, s.headerTotalMs-s.headerLeafMs, s.header)
		}
	}
}
