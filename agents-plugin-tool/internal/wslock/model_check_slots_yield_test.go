package wslock_test

import (
	"strings"
	"testing"
)

func smcCapable(owner byte) smcScheduler {
	return smcScheduler{owner: owner, drr: true, yieldCapable: true}
}

// The same graph must admit infinite yield under continued arrivals and
// drain from every state when new work stops. Gate delays remain unrestricted
// in the BFS. Only the progress analyses assume stable validation (4403).
func TestModelCheckSlots_YieldRecurringNormal(t *testing.T) {
	a, b := smcCapable('A'), smcCapable('B')
	cfg := smcConfig{
		capacity: 2, baseSlots: 1, numContenders: 3, extraGate: true, stabilizeGuards: true,
		roles:           [smcMaxContenders]smcRole{smcRoleExclusive, smcRoleNormal, smcRoleNormal},
		schedulers:      [smcMaxContenders]smcScheduler{a, a, b},
		reacquireNormal: true, trackEverCritical: true, starvationTarget: 0,
		checkRecurringNormal: true, checkTargetStarve: true, maxStates: 100000,
	}
	var first, repeated, guarded uint8
	start := smcInitialState(cfg)
	var delayed, withdrawn bool
	cfg.observe = func(from smcState, act smcAction, to smcState) {
		if from == start && act.kind == smcActPublishWaiting {
			first |= 1 << act.actor
		}
		if act.kind == smcActGateWithdraw && from.contenders[0].pc == smcPCGateScanBegin {
			withdrawn = true
		}
		if from.contenders[0].pc != smcPCWait {
			return
		}
		switch act.kind {
		case smcActReacquireNormal:
			repeated |= 1 << act.actor
		case smcActGuardEvaluated:
			guarded |= 1 << act.actor
		case smcActExpire:
			c := from.contenders[act.actor]
			if c.flags&smcFlagGuard != 0 && c.pc < smcPCInCritical {
				delayed = true
			}
		}
	}
	traffic := smcRunModelCheck(cfg)
	// The checker first rules out a fair suffix excluding either normal.
	// Only then may it report the fair cycle excluding the exclusive.
	if traffic.violationKind != "STARVATION_FAIR_CYCLE" || traffic.fairBadSCCs == 0 ||
		traffic.genCapHits != 0 || traffic.stateCapHit || len(traffic.witness) == 0 {
		t.Fatalf("expected legal infinite yield, got %s (%s)\n%s", traffic.violationKind, traffic.summary(), strings.Join(traffic.witness, "\n"))
	}
	if first != 0b111 || repeated != 0b110 || guarded != 0b110 || !delayed || !withdrawn || traffic.maxConcurrentCritical != 2 {
		t.Fatalf("first=%b repeated=%b guards=%b delayed=%v withdrawal=%v %s", first, repeated, guarded, delayed, withdrawn, traffic.summary())
	}
	t.Logf("Legal yield witness\n%s", strings.Join(traffic.witness, "\n"))

	cfg.observe = nil
	cfg.checkRecurringNormal, cfg.checkTargetStarve = false, false
	cfg.checkLiveness, cfg.stopArrivals = true, true
	stopped := smcRunModelCheck(cfg)
	smcAssertPositive(t, "arrivals stopped", stopped)
	if stopped.states != traffic.states || stopped.transitions != traffic.transitions || stopped.exclusiveCriticalEntries == 0 {
		t.Fatalf("different exploration under stopped arrivals: %s vs %s", stopped.summary(), traffic.summary())
	}
}

// A draining mutant strands a free slot while P0 holds the other slot.
// Releasing P0 would let the mutant eventually finish and hide the regression.
func TestModelCheckSlotsNegative_YieldRestoredDrain(t *testing.T) {
	a := smcCapable('A')
	cfg := smcConfig{
		capacity: 2, numContenders: 3, checkLiveness: true,
		roles:      [smcMaxContenders]smcRole{smcRoleNormal, smcRoleExclusive, smcRoleNormal},
		schedulers: [smcMaxContenders]smcScheduler{a, a, smcCapable('B')},
		initial: [smcMaxContenders]smcInitialContender{
			{mode: smcInitCritical, ticket: smcNormalBase, slotMask: 1},
			{mode: smcInitWaiting, ticket: smcNormalBase + 1},
			{mode: smcInitWaiting, ticket: smcNormalBase + 2},
		},
	}
	for _, mutant := range []bool{false, true} {
		cfg.restoreNormalDrain = mutant
		cfg.observe = func(from smcState, act smcAction, to smcState) {
			if act.kind == smcActWaitToGate && from.contenders[0].pc == smcPCInCritical && (act.actor != 2 || act.arg1 != 2) {
				t.Fatalf("unexpected claim beside P0: %s", act)
			}
		}
		stats := smcRunModelCheck(cfg)
		smcAssertPositive(t, "idle slot", stats)
		if (stats.maxConcurrentCritical == 2) == mutant {
			t.Fatalf("restored drain=%v, unexpected utilization: %s", mutant, stats.summary())
		}
	}
}

func TestModelCheckSlots_YieldOverflowBarrier(t *testing.T) {
	// P0 exhausts the low band. When P2 publishes between P1 and P3,
	// P1 must precede P2, P2 must precede P3, and P3 cannot delay P1.
	a, b := smcCapable('A'), smcCapable('B')
	cfg := smcConfig{
		capacity: 2, numContenders: 4, literalTickets: true, checkLiveness: true,
		roles:      [smcMaxContenders]smcRole{smcRoleUser, smcRoleExclusive, smcRoleUserExclusive, smcRoleNormal},
		schedulers: [smcMaxContenders]smcScheduler{a, b, a, b},
		initial: [smcMaxContenders]smcInitialContender{
			{mode: smcInitCritical, ticket: smcNormalBase - 1, slotMask: 1},
			{mode: smcInitWaiting, ticket: smcNormalBase},
		},
	}
	bad := cfg
	bad.yieldToTrapped = true
	st := smcOwnerNegative(t, bad, "DEADLOCK_OR_TRAP")
	p := st.contenders
	if p[0].pc != smcPCDone || p[1].pc != smcPCWait || p[2].pc != smcPCWait || p[3].pc != smcPCWait ||
		p[2].ticket != smcNormalBase+1 || p[3].ticket != smcNormalBase+2 {
		t.Fatalf("missing trapped-work deadlock: %s", smcFormatState(st, bad))
	}

	var rescued, eligible bool
	cfg.observe = func(from smcState, act smcAction, to smcState) {
		if from == st {
			if act.kind != smcActWaitToGate || act.actor != 1 || act.arg1 != 3 {
				t.Fatalf("overflow barrier overtook P1: %s", act)
			}
			rescued = true
		}
		p := from.contenders
		if p[0].pc == smcPCDone && p[1].pc == smcPCWait && p[2].pc == smcPCWait && p[3].pc == smcPCWait &&
			p[3].ticket == smcNormalBase+1 && p[2].ticket == smcNormalBase+2 {
			if act.kind != smcActWaitToGate || act.actor != 3 {
				t.Fatalf("eligible work before overflow barrier skipped: %s", act)
			}
			eligible = true
		}
	}
	smcAssertPositive(t, "overflow", smcRunModelCheck(cfg))
	if !rescued || !eligible {
		t.Fatalf("overflow coverage: rescued=%v eligible=%v", rescued, eligible)
	}
}

// Exercise a live capability change while two capable contenders remain
// queued. The old record can arrive after them, leave by fencing, or (with
// a low ticket) become a holder without forcing fallback.
func TestModelCheckSlots_YieldFallback(t *testing.T) {
	a, b := smcCapable('A'), smcCapable('B')
	for _, tc := range []struct {
		name string
		role smcRole
		old  smcScheduler
	}{
		{"FIFO", smcRoleNormal, smcScheduler{}},
		{"legacy", smcRoleLegacy, smcScheduler{}},
		{"priorDRR", smcRoleNormal, smcScheduler{owner: 'B', drr: true}},
		{"oldUser", smcRoleUser, smcScheduler{drr: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := smcConfig{
				capacity: 2, numContenders: 3, checkLiveness: true, allowCrashes: true, maxCrashes: 1, numFencers: 1,
				roles:      [smcMaxContenders]smcRole{smcRoleExclusive, smcRoleNormal, tc.role},
				schedulers: [smcMaxContenders]smcScheduler{a, b, tc.old},
				initial: [smcMaxContenders]smcInitialContender{
					{mode: smcInitWaiting, ticket: smcNormalBase},
					{mode: smcInitWaiting, ticket: smcNormalBase + 1},
				},
			}
			var fallback, resumed, held bool
			cfg.observe = func(from smcState, act smcAction, to smcState) {
				p := from.contenders
				if p[0].pc != smcPCWait || p[1].pc != smcPCWait || act.kind != smcActWaitToGate {
					return
				}
				_, phase := smcObservedGen(from.dir, 2)
				want := uint8(1)
				if phase == smcPhaseWaiting {
					want = 0
					if tc.role == smcRoleUser {
						want = 2
					}
					fallback = true
				} else if phase == smcPhaseHeld {
					held = true
				} else if p[2].pc == smcPCCrashed {
					resumed = true
				}
				if act.actor != want {
					t.Fatalf("want P%d, got %s: %s", want, act, smcFormatState(from, cfg))
				}
			}
			stats := smcRunModelCheck(cfg)
			smcAssertPositive(t, "fallback", stats)
			if !fallback || !resumed || held != (tc.role == smcRoleUser) {
				t.Fatalf("fallback=%v resumed=%v held=%v", fallback, resumed, held)
			}
		})
	}
}

// An unmarked claimant can become a waiter again when a late user
// wins the same slot. Fallback must resume at publication of the higher
// waiting generation, even while the old held file remains visible.
func TestModelCheckSlots_YieldWithdrawal(t *testing.T) {
	a, b := smcCapable('A'), smcCapable('B')
	cfg := smcConfig{
		capacity: 2, numContenders: 4, checkLiveness: true,
		roles:      [smcMaxContenders]smcRole{smcRoleExclusive, smcRoleNormal, smcRoleNormal, smcRoleUser},
		schedulers: [smcMaxContenders]smcScheduler{a, b, {}, a},
		initial: [smcMaxContenders]smcInitialContender{
			{mode: smcInitWaiting, ticket: smcNormalBase + 1},
			{mode: smcInitWaiting, ticket: smcNormalBase + 2},
			{mode: smcInitWaiting, ticket: smcNormalBase},
		},
	}
	republished := false
	cfg.observe = func(from smcState, act smcAction, to smcState) {
		if act.kind != smcActWithdrawPublishWaiting || act.actor != 2 ||
			from.contenders[0].pc != smcPCWait || from.contenders[1].pc != smcPCWait {
			return
		}
		republished = true
		before := smcAheadMask(from, cfg, 1, from.dir, 0)
		after := smcAheadMask(to, cfg, 1, to.dir, 0)
		if before&1 != 0 || after&1 == 0 || !smcHasHeldFile(to.dir, 2) {
			t.Fatalf("missing fallback on withdrawal: before=%04b after=%04b %s", before, after, smcFormatState(to, cfg))
		}
	}
	smcAssertPositive(t, "old waiter returns", smcRunModelCheck(cfg))
	if !republished {
		t.Fatal("old claimant never withdrew with both capable peers waiting")
	}
}

func TestModelCheckSlots_YieldFIFO(t *testing.T) {
	a, b := smcCapable('A'), smcCapable('B')
	w := smcInitialContender{mode: smcInitWaiting, ticket: smcNormalBase}
	cfg := smcConfig{
		capacity: 2, numContenders: 4, checkLiveness: true, trackEverCritical: true,
		roles:      [smcMaxContenders]smcRole{smcRoleExclusive, smcRoleExclusive, smcRoleNormal, smcRoleUser},
		schedulers: [smcMaxContenders]smcScheduler{a, b, a, b},
		initial:    [smcMaxContenders]smcInitialContender{w, w, w, {mode: smcInitWaiting, ticket: 1}},
	}
	var entered uint8
	cfg.observe = func(from smcState, act smcAction, to smcState) {
		if act.kind != smcActGateCommit {
			return
		}
		entered |= 1 << act.actor
		p := from.contenders
		if act.actor < 2 && (p[2].flags&smcFlagEverCritical == 0 || p[3].flags&smcFlagEverCritical == 0 ||
			act.actor == 1 && p[0].flags&smcFlagEverCritical == 0) {
			t.Fatalf("exclusive overtook eligible work or earlier UUID: %s", smcFormatState(from, cfg))
		}
	}
	smcAssertPositive(t, "UUID ties across bands", smcRunModelCheck(cfg))
	if entered != 0b1111 {
		t.Fatalf("committed=%04b", entered)
	}
}
