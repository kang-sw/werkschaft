package wslock_test

import (
	"strings"
	"testing"
)

func smcAssertPositive(t *testing.T, label string, stats smcStats) {
	t.Helper()
	t.Logf("%s: %s", label, stats.summary())
	if stats.violationKind != "" {
		t.Fatalf("%s: unexpected %s violation: %s\nwitness:\n%s",
			label, stats.violationKind, stats.violationDetail, strings.Join(stats.witness, "\n"))
	}
	if stats.stateCapHit {
		t.Fatalf("%s: state cap hit before exhaustive exploration completed: %s", label, stats.summary())
	}
	if stats.genCapHits != 0 {
		t.Fatalf("%s: generation cap hit %d times; canonicalization did not keep withdrawals unbounded", label, stats.genCapHits)
	}
	if stats.terminalStates == 0 {
		t.Fatalf("%s: expected at least one reachable clean terminal state: %s", label, stats.summary())
	}
	if stats.revReachableStates != stats.states {
		t.Fatalf("%s: not all states can reach clean terminal state (%d/%d): %s",
			label, stats.revReachableStates, stats.states, stats.summary())
	}
	if stats.fairBadSCCs != 0 {
		t.Fatalf("%s: unexpected weakly-fair livelock/starvation SCC count=%d: %s", label, stats.fairBadSCCs, stats.summary())
	}
}

// TestModelCheckSlots_Cap2_Contenders4 verifies K=2, N=4 under Interpretation A:
// K=2 slot capacity, N=4 contenders (the ticket's multi-slot over-subscribed lane).
func TestModelCheckSlots_Cap2_Contenders4(t *testing.T) {
	t.Run("MixedAllFourRoles_NormalExclusiveUserLegacy", func(t *testing.T) {
		cfg := smcConfig{
			name:               "Cap2-N4-MixedAll4",
			capacity:           2,
			numContenders:      4,
			roles:              [smcMaxContenders]smcRole{smcRoleNormal, smcRoleExclusive, smcRoleUser, smcRoleLegacy},
			includeForeignBoot: true,
			allowG4DoneUnlink:  true,
			allowStaleENOENT:   true,
			checkLiveness:      true,
		}
		stats := smcRunModelCheck(cfg)
		smcAssertPositive(t, "Cap2/N4 MixedAllFourRoles", stats)
		if stats.maxConcurrentCritical != 2 || stats.exclusiveCriticalEntries == 0 ||
			stats.legacyCriticalEntries == 0 || stats.userAheadOfNormalEvents == 0 ||
			stats.withdrawals == 0 || stats.staleENOENTBlocks == 0 ||
			stats.g1OverlapStates == 0 || stats.g4ForeignUnlinks == 0 || stats.g4DoneUnlinks == 0 {
			t.Fatalf("non-vacuity check failed: %s", stats.summary())
		}
	})

	t.Run("FourNormal_FullContention", func(t *testing.T) {
		cfg := smcConfig{
			name:              "Cap2-N4-FourNormal",
			capacity:          2,
			numContenders:     4,
			roles:             [smcMaxContenders]smcRole{smcRoleNormal, smcRoleNormal, smcRoleNormal, smcRoleNormal},
			arrivalSymmetry:   true,
			allowG4DoneUnlink: true,
			allowStaleENOENT:  true,
			checkLiveness:     true,
		}
		stats := smcRunModelCheck(cfg)
		smcAssertPositive(t, "Cap2/N4 FourNormal", stats)
		if stats.maxConcurrentCritical != 2 || stats.withdrawals == 0 || stats.g1OverlapStates == 0 {
			t.Fatalf("non-vacuity check failed: %s", stats.summary())
		}
	})

	t.Run("CrashesAndOrphanFencing_MixedRoles", func(t *testing.T) {
		cfg := smcConfig{
			name:          "Cap2-N4-Crashes-G3",
			capacity:      2,
			numContenders: 4,
			roles:         [smcMaxContenders]smcRole{smcRoleNormal, smcRoleNormal, smcRoleExclusive, smcRoleLegacy},
			initial: [smcMaxContenders]smcInitialContender{
				{mode: smcInitWaiting, ticket: smcNormalBase},
				{mode: smcInitWaiting, ticket: smcNormalBase + 1},
				{mode: smcInitWaiting, ticket: smcNormalBase + 2},
				{mode: smcInitWaiting, ticket: smcNormalBase + 3},
			},
			numFencers:        1,
			allowCrashes:      true,
			maxCrashes:        1,
			allowG4DoneUnlink: true,
			allowStaleENOENT:  true,
			checkLiveness:     true,
		}
		stats := smcRunModelCheck(cfg)
		smcAssertPositive(t, "Cap2/N4 CrashesAndOrphanFencing", stats)
		if stats.maxConcurrentCritical != 2 || stats.withdrawals == 0 ||
			stats.crashesWithSurvivingChild == 0 || stats.supCrashWhileCtrlAlive == 0 ||
			stats.fencerDrains == 0 || stats.g1OverlapStates == 0 {
			t.Fatalf("non-vacuity check failed: %s", stats.summary())
		}
	})

	t.Run("LegacyInitiallyHeld_BlocksAndDrains", func(t *testing.T) {
		cfg := smcConfig{
			name:          "Cap2-N4-LegacyHeldInit",
			capacity:      2,
			numContenders: 4,
			roles:         [smcMaxContenders]smcRole{smcRoleLegacy, smcRoleNormal, smcRoleUser, smcRoleExclusive},
			initial: [smcMaxContenders]smcInitialContender{
				{mode: smcInitCritical, ticket: 1},
			},
			allowG4DoneUnlink: true,
			allowStaleENOENT:  true,
			checkLiveness:     true,
		}
		stats := smcRunModelCheck(cfg)
		smcAssertPositive(t, "Cap2/N4 LegacyInitiallyHeld", stats)
		if stats.maxConcurrentCritical != 2 || stats.exclusiveCriticalEntries == 0 || stats.withdrawals == 0 {
			t.Fatalf("non-vacuity check failed: %s", stats.summary())
		}
	})
}

// TestModelCheckSlots_Cap4_Contenders2 verifies K=2, N=4 under Interpretation B:
// K=2 contenders, N=4 slot capacity (matching Wave 1's N-contenders naming),
// with full non-atomic GateScan, stale-ENOENT, crashes, 2 concurrent fencers,
// foreign-boot G4, and peer-done G4 enabled simultaneously.
func TestModelCheckSlots_Cap4_Contenders2(t *testing.T) {
	cases := []struct {
		name               string
		roles              [smcMaxContenders]smcRole
		wantMaxConc        int
		wantExclusive      bool
		wantLegacy         bool
		wantUserAhead      bool
		wantGateContention bool
	}{
		{
			name:               "Normal_Normal",
			roles:              [smcMaxContenders]smcRole{smcRoleNormal, smcRoleNormal},
			wantMaxConc:        2,
			wantGateContention: true,
		},
		{
			name:          "Normal_Exclusive",
			roles:         [smcMaxContenders]smcRole{smcRoleNormal, smcRoleExclusive},
			wantMaxConc:   1,
			wantExclusive: true,
		},
		{
			name:               "UserExclusive_Normal",
			roles:              [smcMaxContenders]smcRole{smcRoleUserExclusive, smcRoleNormal},
			wantMaxConc:        1,
			wantExclusive:      true,
			wantUserAhead:      true,
			wantGateContention: true,
		},
		{
			name:        "Normal_Legacy",
			roles:       [smcMaxContenders]smcRole{smcRoleNormal, smcRoleLegacy},
			wantMaxConc: 1,
			wantLegacy:  true,
		},
		{
			name:               "User_Normal",
			roles:              [smcMaxContenders]smcRole{smcRoleUser, smcRoleNormal},
			wantMaxConc:        2,
			wantUserAhead:      true,
			wantGateContention: true,
		},
		{
			name:          "Exclusive_Legacy",
			roles:         [smcMaxContenders]smcRole{smcRoleExclusive, smcRoleLegacy},
			wantMaxConc:   1,
			wantExclusive: true,
			wantLegacy:    true,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			cfg := smcConfig{
				name:               "Cap4-N2-" + tc.name,
				capacity:           4,
				numContenders:      2,
				roles:              tc.roles,
				numFencers:         2,
				includeForeignBoot: true,
				allowG4DoneUnlink:  true,
				nonAtomicGateScan:  true,
				allowStaleENOENT:   true,
				allowCrashes:       true,
				checkLiveness:      true,
			}
			stats := smcRunModelCheck(cfg)
			smcAssertPositive(t, "Cap4/N2 "+tc.name, stats)
			if stats.maxConcurrentCritical != tc.wantMaxConc {
				t.Fatalf("expected maxConcurrentCritical=%d, got %d (%s)", tc.wantMaxConc, stats.maxConcurrentCritical, stats.summary())
			}
			if stats.crashesWithSurvivingChild == 0 || stats.supCrashWhileCtrlAlive == 0 ||
				stats.fencerDrains == 0 || stats.concurrentFencerStates == 0 ||
				stats.g1OverlapStates == 0 || stats.g4ForeignUnlinks == 0 || stats.g4DoneUnlinks == 0 {
				t.Fatalf("non-vacuity check failed: %s", stats.summary())
			}
			if tc.wantGateContention && (stats.withdrawals == 0 || stats.nonAtomicScanSplits == 0 || stats.staleENOENTBlocks == 0) {
				t.Fatalf("expected gate contention (withdrawals, nonAtomicScanSplits, staleENOENTBlocks > 0): %s", stats.summary())
			}
			if tc.wantExclusive && stats.exclusiveCriticalEntries == 0 {
				t.Fatalf("expected exclusive critical entries > 0: %s", stats.summary())
			}
			if tc.wantLegacy && stats.legacyCriticalEntries == 0 {
				t.Fatalf("expected legacy critical entries > 0: %s", stats.summary())
			}
			if tc.wantUserAhead && stats.userAheadOfNormalEvents == 0 {
				t.Fatalf("expected user-ahead-of-normal events > 0: %s", stats.summary())
			}
		})
	}
}

// TestModelCheckSlots_Cap3_Contenders3 verifies K=3, N=3 (both parameter
// interpretations agree: 3 slots, 3 contenders).
func TestModelCheckSlots_Cap3_Contenders3(t *testing.T) {
	t.Run("ThreeNormal_AllThreeConcurrent", func(t *testing.T) {
		cfg := smcConfig{
			name:              "Cap3-N3-ThreeNormal",
			capacity:          3,
			numContenders:     3,
			roles:             [smcMaxContenders]smcRole{smcRoleNormal, smcRoleNormal, smcRoleNormal},
			arrivalSymmetry:   true,
			allowG4DoneUnlink: true,
			allowStaleENOENT:  true,
			checkLiveness:     true,
		}
		stats := smcRunModelCheck(cfg)
		smcAssertPositive(t, "Cap3/N3 ThreeNormal", stats)
		if stats.maxConcurrentCritical != 3 || stats.withdrawals == 0 || stats.g1OverlapStates == 0 {
			t.Fatalf("non-vacuity check failed: %s", stats.summary())
		}
	})

	t.Run("Normal_Exclusive_Legacy_FullLifecycle", func(t *testing.T) {
		cfg := smcConfig{
			name:               "Cap3-N3-NormalExclLegacy",
			capacity:           3,
			numContenders:      3,
			roles:              [smcMaxContenders]smcRole{smcRoleNormal, smcRoleExclusive, smcRoleLegacy},
			includeForeignBoot: true,
			allowG4DoneUnlink:  true,
			allowStaleENOENT:   true,
			checkLiveness:      true,
		}
		stats := smcRunModelCheck(cfg)
		smcAssertPositive(t, "Cap3/N3 NormalExclLegacy", stats)
		if stats.maxConcurrentCritical != 1 || stats.exclusiveCriticalEntries == 0 ||
			stats.legacyCriticalEntries == 0 ||
			stats.g4ForeignUnlinks == 0 || stats.g4DoneUnlinks == 0 {
			t.Fatalf("non-vacuity check failed: %s", stats.summary())
		}
	})

	t.Run("User_Normal_Exclusive_TicketBandOrdering", func(t *testing.T) {
		cfg := smcConfig{
			name:              "Cap3-N3-UserNormalExcl",
			capacity:          3,
			numContenders:     3,
			roles:             [smcMaxContenders]smcRole{smcRoleUser, smcRoleNormal, smcRoleExclusive},
			allowG4DoneUnlink: true,
			allowStaleENOENT:  true,
			checkLiveness:     true,
		}
		stats := smcRunModelCheck(cfg)
		smcAssertPositive(t, "Cap3/N3 UserNormalExcl", stats)
		if stats.maxConcurrentCritical != 2 || stats.exclusiveCriticalEntries == 0 ||
			stats.userAheadOfNormalEvents == 0 || stats.withdrawals == 0 {
			t.Fatalf("non-vacuity check failed: %s", stats.summary())
		}
	})

	t.Run("NonAtomicGateScan_StaleENOENT_And_Crashes", func(t *testing.T) {
		cfg := smcConfig{
			name:          "Cap3-N3-NonAtomic-Crashes",
			capacity:      3,
			numContenders: 3,
			roles:         [smcMaxContenders]smcRole{smcRoleNormal, smcRoleNormal, smcRoleLegacy},
			initial: [smcMaxContenders]smcInitialContender{
				{mode: smcInitWaiting, ticket: smcNormalBase},
				{mode: smcInitWaiting, ticket: smcNormalBase + 1},
				{mode: smcInitWaiting, ticket: smcNormalBase + 2},
			},
			numFencers:        1,
			nonAtomicGateScan: true,
			allowStaleENOENT:  true,
			allowCrashes:      true,
			maxCrashes:        1,
			allowG4DoneUnlink: true,
			checkLiveness:     true,
		}
		stats := smcRunModelCheck(cfg)
		smcAssertPositive(t, "Cap3/N3 NonAtomic+Crashes", stats)
		if stats.maxConcurrentCritical != 2 || stats.legacyCriticalEntries == 0 ||
			stats.withdrawals == 0 || stats.nonAtomicScanSplits == 0 ||
			stats.staleENOENTBlocks == 0 || stats.crashesWithSurvivingChild == 0 ||
			stats.fencerDrains == 0 {
			t.Fatalf("non-vacuity check failed: %s", stats.summary())
		}
	})

	t.Run("ConservativeAnySmallerWithdraw_FiniteOneShotSafeAndLive", func(t *testing.T) {
		// Verifies that even the conservative withdraw rule (withdraw when blocked
		// and ANY smaller-ticket held peer exists) preserves all safety invariants
		// and weak-fairness termination when contenders are finite one-shot.
		cfg := smcConfig{
			name:                     "Cap3-N3-AnySmallerWithdraw",
			capacity:                 3,
			numContenders:            3,
			roles:                    [smcMaxContenders]smcRole{smcRoleNormal, smcRoleNormal, smcRoleNormal},
			arrivalSymmetry:          true,
			withdrawOnAnySmallerHeld: true,
			allowStaleENOENT:         true,
			checkLiveness:            true,
		}
		stats := smcRunModelCheck(cfg)
		smcAssertPositive(t, "Cap3/N3 ConservativeAnySmallerWithdraw", stats)
		if stats.maxConcurrentCritical != 3 || stats.withdrawals == 0 {
			t.Fatalf("non-vacuity check failed: %s", stats.summary())
		}
	})
}

// TestModelCheckSlots_CapacityShrinkOutOfRangeSlot verifies the single
// capacity-shrink contract: a pre-existing holder carrying slot s >= cap
// (smcOutOfRangeSlotBit) counts conservatively as 1 occupied slot toward
// heldCount without folding s % cap into 0..cap-1, so total active slots
// never exceed the shrunken capacity.
func TestModelCheckSlots_CapacityShrinkOutOfRangeSlot(t *testing.T) {
	cfg := smcConfig{
		name:          "Cap2-N3-CapacityShrink",
		capacity:      2,
		numContenders: 3,
		roles:         [smcMaxContenders]smcRole{smcRoleNormal, smcRoleNormal, smcRoleNormal},
		initial: [smcMaxContenders]smcInitialContender{
			{mode: smcInitCritical, ticket: smcNormalBase, slotMask: smcOutOfRangeSlotBit},
		},
		arrivalSymmetry:   true,
		allowG4DoneUnlink: true,
		checkLiveness:     true,
	}
	stats := smcRunModelCheck(cfg)
	smcAssertPositive(t, "CapacityShrinkOutOfRangeSlot", stats)
	if stats.maxConcurrentCritical != 2 {
		t.Fatalf("expected maxConcurrentCritical=2 (out-of-range holder + 1 in-range holder), got %d (%s)",
			stats.maxConcurrentCritical, stats.summary())
	}
}

// TestModelCheckSlots_StarvationFreedom_RecurringNormal proves via exact Tarjan
// weak-fairness SCC analysis that recurring normal contenders re-entering the
// queue cannot starve a user-exclusive or legacy Wave 1 contender on cap=3.
func TestModelCheckSlots_StarvationFreedom_RecurringNormal(t *testing.T) {
	t.Run("ExclusiveDrain", func(t *testing.T) {
		cfg := smcConfig{
			name:              "Cap3-RecurringNormal-UserExclusive",
			capacity:          3,
			numContenders:     3,
			roles:             [smcMaxContenders]smcRole{smcRoleNormal, smcRoleUserExclusive, smcRoleNormal},
			arrivalSymmetry:   true,
			reacquireNormal:   true,
			trackEverCritical: true,
			checkTargetStarve: true,
			starvationTarget:  1,
		}
		stats := smcRunModelCheck(cfg)
		t.Logf("StarvationFreedom ExclusiveDrain: %s", stats.summary())
		if stats.violationKind != "" {
			t.Fatalf("unexpected %s violation: %s\nwitness:\n%s",
				stats.violationKind, stats.violationDetail, strings.Join(stats.witness, "\n"))
		}
		if stats.stateCapHit || stats.genCapHits != 0 {
			t.Fatalf("bounded exploration failed: %s", stats.summary())
		}
		if stats.exclusiveCriticalEntries == 0 || stats.fairBadSCCs != 0 {
			t.Fatalf("expected non-vacuous starvation-free exclusive admission: %s", stats.summary())
		}
	})

	t.Run("LegacyDrain", func(t *testing.T) {
		cfg := smcConfig{
			name:              "Cap3-RecurringNormal-Legacy",
			capacity:          3,
			numContenders:     3,
			roles:             [smcMaxContenders]smcRole{smcRoleNormal, smcRoleLegacy, smcRoleNormal},
			arrivalSymmetry:   true,
			reacquireNormal:   true,
			trackEverCritical: true,
			checkTargetStarve: true,
			starvationTarget:  1,
		}
		stats := smcRunModelCheck(cfg)
		t.Logf("StarvationFreedom LegacyDrain: %s", stats.summary())
		if stats.violationKind != "" {
			t.Fatalf("unexpected %s violation: %s\nwitness:\n%s",
				stats.violationKind, stats.violationDetail, strings.Join(stats.witness, "\n"))
		}
		if stats.stateCapHit || stats.genCapHits != 0 {
			t.Fatalf("bounded exploration failed: %s", stats.summary())
		}
		if stats.legacyCriticalEntries == 0 || stats.fairBadSCCs != 0 {
			t.Fatalf("expected non-vacuous starvation-free legacy admission: %s", stats.summary())
		}
	})
}

// Only normal contenders recur. Publishing again behind either type of
// barrier must never let them cross it, even with distinct owner weights.
func TestModelCheckSlots_StarvationFreedom_DRROwners(t *testing.T) {
	for _, barrier := range []smcRole{smcRoleUserExclusive, smcRoleLegacy} {
		t.Run(barrier.String(), func(t *testing.T) {
			cfg := smcConfig{
				capacity: 3, numContenders: 3, arrivalSymmetry: true,
				roles:           [smcMaxContenders]smcRole{smcRoleNormal, barrier, smcRoleNormal},
				schedulers:      [smcMaxContenders]smcScheduler{smcCapable('A'), {}, smcCapable('B')},
				reacquireNormal: true, trackEverCritical: true, checkTargetStarve: true, starvationTarget: 1,
				checkLiveness: true, maxStates: 100000,
			}
			if barrier.isExclusive() {
				cfg.schedulers[1] = smcCapable('A')
			}
			checkBarrier := func(run smcConfig, from smcState, act smcAction) {
				p := from.contenders
				if act.kind == smcActWaitToGate && p[1].pc == smcPCWait && p[act.actor].ticket > p[1].ticket {
					t.Fatalf("%s crossed %s: %s", act, barrier, smcFormatState(from, run))
				}
			}
			start := smcInitialState(cfg)
			var first uint8
			var reacquired, between bool
			cfg.observe = func(from smcState, act smcAction, to smcState) {
				if act.kind == smcActPublishWaiting && from == start {
					first |= 1 << act.actor
				}
				if act.kind == smcActReacquireNormal && from.contenders[1].pc == smcPCWait {
					reacquired = true
				}
				if from.contenders[1].pc != smcPCWait {
					return
				}
				p := from.contenders
				if p[0].pc == smcPCWait && p[2].pc == smcPCWait && p[0].ticket < p[1].ticket && p[1].ticket < p[2].ticket {
					between = true
				}
				checkBarrier(cfg, from, act)
			}
			stats := smcRunModelCheck(cfg)
			smcAssertPositive(t, barrier.String(), stats)
			// A low-band user ticket cannot fall between two normals.
			// The seeded overflow case below checks the normal band.
			if first != 0b111 || !reacquired || between != barrier.isLegacy() || stats.exclusiveCriticalEntries+stats.legacyCriticalEntries == 0 {
				t.Fatalf("first=%b reacquired=%v between=%v %s", first, reacquired, between, stats.summary())
			}
			if barrier == smcRoleUserExclusive {
				// Replay the original between-normals proof with an overflow
				// ticket. P2 can publish before or after P0 finishes.
				overflow := cfg
				overflow.initial[0] = smcInitialContender{mode: smcInitWaiting, ticket: smcNormalBase}
				overflow.initial[1] = smcInitialContender{mode: smcInitWaiting, ticket: smcNormalBase + 1}
				smcAssertPositive(t, "overflow between normals", smcRunModelCheck(overflow))
				if !between {
					t.Fatal("missing overflow barrier between normal waiters")
				}
			}
			// Seed a busy A and two waiters before the barrier. Only B
			// may take the remaining slot initially. All three normals
			// may requeue behind the barrier until it gets through.
			busy := cfg
			busy.numContenders = 4
			busy.capacity = 2
			busy.schedulers[3] = busy.schedulers[0]
			busy.initial = [smcMaxContenders]smcInitialContender{
				{mode: smcInitWaiting, ticket: smcNormalBase + 1},
				{mode: smcInitWaiting, ticket: smcNormalBase + 3},
				{mode: smcInitWaiting, ticket: smcNormalBase + 2},
				{mode: smcInitCritical, ticket: smcNormalBase, slotMask: 1},
			}
			initial := smcInitialState(busy)
			jumped := false
			busy.observe = func(from smcState, act smcAction, to smcState) {
				checkBarrier(busy, from, act)
				if act.kind == smcActWaitToGate && from == initial {
					if act.actor != 2 {
						t.Fatalf("expected fresh B before busy A: %s", act)
					}
					jumped = true
				}
			}
			smcAssertPositive(t, "busy A before "+barrier.String(), smcRunModelCheck(busy))
			if !jumped {
				t.Fatal("fresh owner never used the remaining slot")
			}

			// Undercharge this same barrier and require a fair starvation
			// cycle, independently of the general termination check.
			cfg.observe = nil
			cfg.checkLiveness = false
			cfg.omitLegacyWaiterDemand = barrier.isLegacy()
			cfg.omitExclusiveWaiterDemand = barrier.isExclusive()
			smcOwnerNegative(t, cfg, "STARVATION_FAIR_CYCLE")
		})
	}
}

// TestModelCheckSlots_PinnedHolder_WithdrawRuleComparison contrasts ticket
// Phase 1 §3 conflicting-lower withdrawal against conservative any-smaller-held
// withdrawal when cap=3 and P0 holds slot 0 long-running (pinned).
// Conflicting-lower withdrawal has zero fair livelock SCCs; any-smaller-held
// withdrawal allows P1 and P2 to symmetrically withdraw forever on slot 1 even
// though a terminal path exists (demonstrating why SCC analysis is stronger
// than reverse reachability alone).
func TestModelCheckSlots_PinnedHolder_WithdrawRuleComparison(t *testing.T) {
	baseCfg := smcConfig{
		capacity:      3,
		numContenders: 3,
		roles:         [smcMaxContenders]smcRole{smcRoleNormal, smcRoleNormal, smcRoleNormal},
		initial: [smcMaxContenders]smcInitialContender{
			{mode: smcInitCritical, ticket: smcNormalBase, slotMask: 1 << 0},
			{mode: smcInitWaiting, ticket: smcNormalBase + 1},
			{mode: smcInitWaiting, ticket: smcNormalBase + 2},
		},
		pinInitialCritical: true,
		checkLiveness:      true,
	}

	t.Run("ConflictingLowerWithdraw_ZeroLivelock", func(t *testing.T) {
		cfg := baseCfg
		cfg.name = "Cap3-PinnedP0-ConflictingLower"
		cfg.withdrawOnAnySmallerHeld = false
		stats := smcRunModelCheck(cfg)
		smcAssertPositive(t, "PinnedP0 ConflictingLowerWithdraw", stats)
		if stats.maxConcurrentCritical != 3 || stats.withdrawals == 0 {
			t.Fatalf("non-vacuity check failed: %s", stats.summary())
		}
	})

	t.Run("Negative_AnySmallerHeldWithdraw_FairLivelockCycle", func(t *testing.T) {
		cfg := baseCfg
		cfg.name = "Cap3-PinnedP0-AnySmallerHeld"
		cfg.withdrawOnAnySmallerHeld = true
		stats := smcRunModelCheck(cfg)
		t.Logf("Negative (AnySmallerHeldWithdraw under pinned slot-0 holder): %s", stats.summary())
		if stats.violationKind != "LIVELOCK_FAIR_CYCLE" {
			t.Fatalf("expected LIVELOCK_FAIR_CYCLE when non-conflicting P0 forces mutual withdrawal of P1/P2, got %q (%s)",
				stats.violationKind, stats.summary())
		}
		if stats.revReachableStates != stats.states {
			t.Fatalf("expected reverse reachability to hold despite the fair livelock SCC (%d/%d)",
				stats.revReachableStates, stats.states)
		}
		t.Logf("Fair livelock witness:\n%s", strings.Join(stats.witness, "\n"))
	})
}

func TestModelCheckSlotsNegative_OmittedHeldGate(t *testing.T) {
	cfg := smcConfig{
		name:          "Neg-OmittedHeldGate",
		capacity:      2,
		numContenders: 2,
		roles:         [smcMaxContenders]smcRole{smcRoleNormal, smcRoleNormal},
		omitHeldGate:  true,
	}
	stats := smcRunModelCheck(cfg)
	t.Logf("Negative 1 (Omitted Held Gate): %s", stats.summary())
	if stats.violationKind != "SLOT_OVERLAP" {
		t.Fatalf("expected SLOT_OVERLAP violation without Held Gate, got %q (%s)", stats.violationKind, stats.summary())
	}
	t.Logf("Minimal witness (%d steps):\n%s", len(stats.witness), strings.Join(stats.witness, "\n"))
}

func TestModelCheckSlotsNegative_OmittedGateSlotOverlapCheck(t *testing.T) {
	cfg := smcConfig{
		name:                     "Neg-OmittedGateOverlap",
		capacity:                 2,
		numContenders:            2,
		roles:                    [smcMaxContenders]smcRole{smcRoleNormal, smcRoleNormal},
		omitGateSlotOverlapCheck: true,
	}
	stats := smcRunModelCheck(cfg)
	t.Logf("Negative 2 (Omitted Gate Slot-Overlap Check, total <= cap): %s", stats.summary())
	if stats.violationKind != "SLOT_OVERLAP" {
		t.Fatalf("expected SLOT_OVERLAP violation when gate ignores slot-index overlap, got %q (%s)", stats.violationKind, stats.summary())
	}
	t.Logf("Minimal witness (%d steps):\n%s", len(stats.witness), strings.Join(stats.witness, "\n"))
}

func TestModelCheckSlotsNegative_OmittedLegacyWaiterDemand(t *testing.T) {
	cfg := smcConfig{
		name:                   "Neg-OmittedLegacyDemand",
		capacity:               3,
		numContenders:          3,
		roles:                  [smcMaxContenders]smcRole{smcRoleNormal, smcRoleLegacy, smcRoleNormal},
		arrivalSymmetry:        true,
		reacquireNormal:        true,
		trackEverCritical:      true,
		checkTargetStarve:      true,
		starvationTarget:       1,
		omitLegacyWaiterDemand: true,
	}
	stats := smcRunModelCheck(cfg)
	t.Logf("Negative 3 (Omitted Legacy aheadDemand+=N): %s", stats.summary())
	if stats.violationKind != "STARVATION_FAIR_CYCLE" {
		t.Fatalf("expected STARVATION_FAIR_CYCLE when legacy waiter counts as 1 instead of N, got %q (%s)",
			stats.violationKind, stats.summary())
	}
	t.Logf("Fair starvation witness:\n%s", strings.Join(stats.witness, "\n"))
}

func TestModelCheckSlotsNegative_OmittedExclusiveWaiterDemand(t *testing.T) {
	cfg := smcConfig{
		name:                      "Neg-OmittedExclusiveDemand",
		capacity:                  3,
		numContenders:             3,
		roles:                     [smcMaxContenders]smcRole{smcRoleNormal, smcRoleUserExclusive, smcRoleNormal},
		arrivalSymmetry:           true,
		reacquireNormal:           true,
		trackEverCritical:         true,
		checkTargetStarve:         true,
		starvationTarget:          1,
		omitExclusiveWaiterDemand: true,
	}
	stats := smcRunModelCheck(cfg)
	t.Logf("Negative 4 (Omitted Exclusive aheadDemand+=N): %s", stats.summary())
	if stats.violationKind != "STARVATION_FAIR_CYCLE" {
		t.Fatalf("expected STARVATION_FAIR_CYCLE when exclusive waiter counts as 1 instead of N, got %q (%s)",
			stats.violationKind, stats.summary())
	}
	t.Logf("Fair starvation witness:\n%s", strings.Join(stats.witness, "\n"))
}

func TestModelCheckSlotsNegative_OmittedLegacyHeldFullMask(t *testing.T) {
	cfg := smcConfig{
		name:                   "Neg-OmittedLegacyHeldFullMask",
		capacity:               2,
		numContenders:          2,
		roles:                  [smcMaxContenders]smcRole{smcRoleLegacy, smcRoleNormal},
		omitLegacyHeldFullMask: true,
	}
	stats := smcRunModelCheck(cfg)
	t.Logf("Negative 5 (Omitted Legacy Held Full-Mask): %s", stats.summary())
	if stats.violationKind != "LEGACY_EXCLUSION" {
		t.Fatalf("expected LEGACY_EXCLUSION when legacy held peer is not treated as full-mask, got %q (%s)",
			stats.violationKind, stats.summary())
	}
	t.Logf("Minimal witness (%d steps):\n%s", len(stats.witness), strings.Join(stats.witness, "\n"))
}

func TestModelCheckSlotsNegative_OmittedStaleEmptyGateBlock(t *testing.T) {
	cfg := smcConfig{
		name:                     "Neg-OmittedStaleEmptyBlock",
		capacity:                 2,
		numContenders:            2,
		roles:                    [smcMaxContenders]smcRole{smcRoleNormal, smcRoleNormal},
		allowStaleENOENT:         true,
		simulateUnrefreshedCache: true,
		omitStaleEmptyBlock:      true,
	}
	stats := smcRunModelCheck(cfg)
	t.Logf("Negative 6 (Omitted Stale Empty Metadata Gate Block): %s", stats.summary())
	if stats.violationKind != "SLOT_OVERLAP" {
		t.Fatalf("expected SLOT_OVERLAP when stale empty slot metadata is not conservatively blocked, got %q (%s)",
			stats.violationKind, stats.summary())
	}
	t.Logf("Minimal witness (%d steps):\n%s", len(stats.witness), strings.Join(stats.witness, "\n"))
}

func TestModelCheckSlotsNegative_G3SkipDrainSlotOverlap(t *testing.T) {
	cfg := smcConfig{
		name:               "Neg-G3SkipDrain",
		capacity:           2,
		numContenders:      2,
		roles:              [smcMaxContenders]smcRole{smcRoleNormal, smcRoleNormal},
		numFencers:         1,
		allowCrashes:       true,
		violateG3SkipDrain: true,
	}
	stats := smcRunModelCheck(cfg)
	t.Logf("Negative 7 (G3 Unlink Without Draining Surviving Payload): %s", stats.summary())
	if stats.violationKind != "SLOT_OVERLAP" {
		t.Fatalf("expected SLOT_OVERLAP when fencer unlinks dead holder before draining orphan payload, got %q (%s)",
			stats.violationKind, stats.summary())
	}
	t.Logf("Minimal witness (%d steps):\n%s", len(stats.witness), strings.Join(stats.witness, "\n"))
}

func TestModelCheckSlotsNegative_G2PublishDoneBeforeDrain(t *testing.T) {
	cfg := smcConfig{
		name:                       "Neg-G2PublishDoneEarly",
		capacity:                   2,
		numContenders:              2,
		roles:                      [smcMaxContenders]smcRole{smcRoleNormal, smcRoleNormal},
		violateG2PublishBeforeExit: true,
	}
	stats := smcRunModelCheck(cfg)
	t.Logf("Negative 8 (G2 Publish Done Before Drain): %s", stats.summary())
	if stats.violationKind != "SLOT_OVERLAP" {
		t.Fatalf("expected SLOT_OVERLAP when holder publishes done before draining domain, got %q (%s)",
			stats.violationKind, stats.summary())
	}
	t.Logf("Minimal witness (%d steps):\n%s", len(stats.witness), strings.Join(stats.witness, "\n"))
}
