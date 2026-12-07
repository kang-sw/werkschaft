package wslock_test

import (
	"strings"
	"testing"
)

func TestModelCheckA_LossyTicketScanWithHeldGate(t *testing.T) {
	t.Run("N2_Exhaustive", func(t *testing.T) {
		cfg := modelConfig{
			name:               "A-N2",
			numContenders:      2,
			numFencers:         2,
			includeForeignBoot: true,
			lossyTicketScan:    true,
			useHeldGate:        true,
			allowCrashes:       true,
			allowG4DoneUnlink:  true,
		}
		stats := runModelCheck(cfg)
		t.Logf("Test A (N=2 Exhaustive): %s", stats.summary())
		if stats.violationKind != "" {
			t.Fatalf("unexpected %s violation: %s\nwitness:\n%s", stats.violationKind, stats.violationDetail, strings.Join(stats.witness, "\n"))
		}
		if stats.stateCapHit {
			t.Fatalf("state cap hit before exhaustive exploration completed: %s", stats.summary())
		}
		if stats.genCapHits != 0 {
			t.Fatalf("generation cap hit %d times; canonicalization did not keep model unbounded", stats.genCapHits)
		}
		if stats.criticalEntries == 0 || stats.withdrawals == 0 || stats.crashesWithSurvivingChild == 0 ||
			stats.supCrashWhileCtrlAlive == 0 || stats.fencerDrains == 0 || stats.concurrentFencerStates == 0 ||
			stats.g1OverlapStates == 0 || stats.g4ForeignUnlinks == 0 || stats.g4DoneUnlinks == 0 ||
			stats.nonAtomicScanSplits == 0 || stats.multiOSDomainWhileWaiting == 0 {
			t.Fatalf("non-vacuity check failed (some protocol behaviors were not exercised): %s", stats.summary())
		}
	})

	t.Run("N3_OverApproxWaitBypass_SymmetryReduced", func(t *testing.T) {
		// Scope: N=3 contenders (one acquisition attempt per contender; unbounded
		// withdrawals via exact lower-gen maySee canonicalization), 2 concurrent
		// fencers, crashes at every live step (including supervisor SIGKILL with
		// surviving orphan payload and live-controller vs fencer races), G1/G2/G3/G4
		// done cleanup, and honest non-atomic GateScan listing consistency.
		// Foreign-boot stale files are covered exhaustively in N=2 above.
		//
		// Strict over-approximation of Wait (any contender in pcWait may jump
		// directly into the R1 Held Gate), combined with exact S_3 symmetry
		// reduction over strict (ticket, uuid) total orders (canonicalTicketOrder
		// fixes ticket=1 while BFS explores all 3! arrival orders, which is
		// isomorphic to all 3! lossy ticket-order permutations). Subsumes BOTH
		// Test A (lossy ticket scan) and Test C (arbitrary waiter suspicion)
		// within this one-acquisition-per-contender model.
		cfg := modelConfig{
			name:                  "A+C-N3-AdversarialWait",
			numContenders:         3,
			numFencers:            2,
			includeForeignBoot:    false,
			lossyTicketScan:       true,
			canonicalTicketOrder:  true,
			useHeldGate:           true,
			adversarialWaitBypass: true,
			allowCrashes:          true,
			allowG4DoneUnlink:     true,
			maxStates:             3_000_000,
		}
		stats := runModelCheck(cfg)
		t.Logf("Test A+C (N=3 Adversarial Wait -> Held Gate, S_3 symmetry): %s", stats.summary())
		if stats.violationKind != "" {
			t.Fatalf("unexpected %s violation: %s\nwitness:\n%s", stats.violationKind, stats.violationDetail, strings.Join(stats.witness, "\n"))
		}
		if stats.stateCapHit {
			t.Fatalf("state cap hit before exhaustive exploration completed: %s", stats.summary())
		}
		if stats.genCapHits != 0 {
			t.Fatalf("generation cap hit %d times; canonicalization did not keep N=3 withdrawals unbounded", stats.genCapHits)
		}
		if stats.criticalEntries == 0 || stats.withdrawals == 0 || stats.crashesWithSurvivingChild == 0 ||
			stats.supCrashWhileCtrlAlive == 0 || stats.fencerDrains == 0 || stats.concurrentFencerStates == 0 ||
			stats.g1OverlapStates == 0 || stats.bypassedWaiterAlreadyHeld == 0 || stats.nonAtomicScanSplits == 0 {
			t.Fatalf("non-vacuity check failed: %s", stats.summary())
		}
	})
}

func TestModelCheckB_NegativeLossyTicketScanWithoutHeldGate(t *testing.T) {
	cfg := modelConfig{
		name:               "B-N2",
		numContenders:      2,
		numFencers:         0,
		includeForeignBoot: false,
		lossyTicketScan:    true,
		useHeldGate:        false,
		allowCrashes:       false,
		allowG4DoneUnlink:  false,
	}
	stats := runModelCheck(cfg)
	t.Logf("Test B (Negative Control 1 - No Held Gate): %s", stats.summary())
	if stats.violationKind != "MUTUAL_EXCLUSION" {
		t.Fatalf("expected MUTUAL_EXCLUSION violation without Held Gate, got %q (%s)", stats.violationKind, stats.summary())
	}
	t.Logf("Minimal counterexample witness (%d steps):\n%s", len(stats.witness), strings.Join(stats.witness, "\n"))
}

func TestModelCheckC_BypassSuspectedWaiterAlreadyHeld(t *testing.T) {
	t.Run("N2_Exhaustive", func(t *testing.T) {
		cfg := modelConfig{
			name:                  "C-N2",
			numContenders:         2,
			numFencers:            2,
			includeForeignBoot:    true,
			lossyTicketScan:       true,
			useHeldGate:           true,
			bypassSuspectedWaiter: true,
			allowCrashes:          true,
			allowG4DoneUnlink:     true,
		}
		stats := runModelCheck(cfg)
		t.Logf("Test C (N=2 Exhaustive): %s", stats.summary())
		if stats.violationKind != "" {
			t.Fatalf("unexpected %s violation: %s\nwitness:\n%s", stats.violationKind, stats.violationDetail, strings.Join(stats.witness, "\n"))
		}
		if stats.stateCapHit {
			t.Fatalf("state cap hit before exhaustive exploration completed: %s", stats.summary())
		}
		if stats.genCapHits != 0 {
			t.Fatalf("generation cap hit %d times", stats.genCapHits)
		}
		if stats.bypassedWaiterAlreadyHeld == 0 {
			t.Fatalf("expected non-vacuous exploration of bypassing a suspected waiter that already published held: %s", stats.summary())
		}
		if stats.criticalEntries == 0 || stats.withdrawals == 0 || stats.crashesWithSurvivingChild == 0 ||
			stats.supCrashWhileCtrlAlive == 0 || stats.fencerDrains == 0 || stats.concurrentFencerStates == 0 ||
			stats.g1OverlapStates == 0 {
			t.Fatalf("non-vacuity check failed: %s", stats.summary())
		}
	})
}

func TestModelCheckD_NegativeBypassSuspectedAliveHolder(t *testing.T) {
	cfg := modelConfig{
		name:                       "D-N2",
		numContenders:              2,
		numFencers:                 0,
		includeForeignBoot:         false,
		lossyTicketScan:            false,
		useHeldGate:                true,
		bypassSuspectedAliveHolder: true,
		allowCrashes:               false,
		allowG4DoneUnlink:          false,
	}
	stats := runModelCheck(cfg)
	t.Logf("Test D (Negative Control 2 - Bypass Alive Holder): %s", stats.summary())
	if stats.violationKind != "MUTUAL_EXCLUSION" {
		t.Fatalf("expected MUTUAL_EXCLUSION violation when bypassing alive holder, got %q (%s)", stats.violationKind, stats.summary())
	}
	t.Logf("Minimal counterexample witness (%d steps):\n%s", len(stats.witness), strings.Join(stats.witness, "\n"))
}

func TestModelCheckE_NegativeG3UnlinkWithoutDrain(t *testing.T) {
	cfg := modelConfig{
		name:               "E-N2-G3",
		numContenders:      2,
		numFencers:         1,
		includeForeignBoot: false,
		lossyTicketScan:    false,
		useHeldGate:        true,
		violateG3SkipDrain: true,
		allowCrashes:       true,
		allowG4DoneUnlink:  false,
	}
	stats := runModelCheck(cfg)
	t.Logf("Test E (Negative Control 3 - G3 Unlink Without Draining Surviving Payload): %s", stats.summary())
	if stats.violationKind != "MUTUAL_EXCLUSION" {
		t.Fatalf("expected MUTUAL_EXCLUSION violation when fencer unlinks before draining orphan payload, got %q (%s)", stats.violationKind, stats.summary())
	}
	t.Logf("Minimal counterexample witness (%d steps):\n%s", len(stats.witness), strings.Join(stats.witness, "\n"))
}

func TestModelCheckF_NegativeG2PublishDoneBeforeDrain(t *testing.T) {
	cfg := modelConfig{
		name:                       "F-N2-G2",
		numContenders:              2,
		numFencers:                 0,
		includeForeignBoot:         false,
		lossyTicketScan:            false,
		useHeldGate:                true,
		violateG2PublishBeforeExit: true,
		allowCrashes:               false,
		allowG4DoneUnlink:          false,
	}
	stats := runModelCheck(cfg)
	t.Logf("Test F (Negative Control 4 - G2 Publish Done Before Drain): %s", stats.summary())
	if stats.violationKind != "MUTUAL_EXCLUSION" {
		t.Fatalf("expected MUTUAL_EXCLUSION violation when publishing done before domain is empty, got %q (%s)", stats.violationKind, stats.summary())
	}
	t.Logf("Minimal counterexample witness (%d steps):\n%s", len(stats.witness), strings.Join(stats.witness, "\n"))
}

func TestModelCheckG_NegativeDishonestGateListing(t *testing.T) {
	cfg := modelConfig{
		name:                      "G-N2-Listing",
		numContenders:             2,
		numFencers:                0,
		includeForeignBoot:        false,
		lossyTicketScan:           true,
		useHeldGate:               true,
		violateListingConsistency: true,
		allowCrashes:              false,
		allowG4DoneUnlink:         false,
	}
	stats := runModelCheck(cfg)
	t.Logf("Test G (Negative Control 5 - Dishonest Gate Listing Drops Stable Entry): %s", stats.summary())
	if stats.violationKind != "MUTUAL_EXCLUSION" {
		t.Fatalf("expected MUTUAL_EXCLUSION violation when gate listing violates small-listing consistency, got %q (%s)", stats.violationKind, stats.summary())
	}
	t.Logf("Minimal counterexample witness (%d steps):\n%s", len(stats.witness), strings.Join(stats.witness, "\n"))
}
