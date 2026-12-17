package wslock_test

import (
	"math/bits"
	"strings"
	"testing"
)

// smcAheadMask constructs a rank for every waiter independently of the
// production queue. A boundary occupies its own segment. Within each named
// segment a contender pays for all its owner's held slots across both bands,
// plus one round per earlier same-owner waiter. Actor index models UUID order.
func smcAheadMask(st smcState, cfg smcConfig, self int, listing uint64, stale uint8) uint8 {
	yield := !cfg.restoreNormalDrain
	var waiting, boundary, low [smcMaxContenders]bool
	var held, segment, weight [smcMaxContenders]int
	less := func(i, j int) bool {
		return smcTicketLess(st.contenders[i].ticket, i, st.contenders[j].ticket, j)
	}
	for i := 0; i < cfg.numContenders; i++ {
		g, phase := smcObservedGen(listing, i)
		waiting[i] = i == self || phase == smcPhaseWaiting
		if waiting[i] {
			if cfg.roles[i].isLegacy() || !cfg.schedulers[i].yieldCapable {
				yield = false
			}
			low[i] = st.contenders[i].ticket < smcNormalBase
			if cfg.priorityFromRole {
				low[i] = cfg.roles[i].isUser()
			}
			boundary[i] = cfg.roles[i].isLegacy() || cfg.roles[i].isExclusive() ||
				(cfg.schedulers[i].owner == 0 && !cfg.ignoreOwnerlessBoundary)
		} else if phase == smcPhaseHeld {
			held[i] = 1
			if stale&(1<<i) == 0 {
				held[i] = max(1, bits.OnesCount8(st.contenders[i].heldMask[smcHeldSlotIdx(g)]))
			}
		}
	}
	// Normal exclusives defer to earlier exclusives in filename order.
	// An ordinary waiter can delay self only if no intervening drain
	// barrier requires self to go first. Test this pairwise so the model
	// does not depend on a sorted scan or the production queue.
	if yield && cfg.roles[self] == smcRoleExclusive {
		var blockers uint8
		for i := 0; i < cfg.numContenders; i++ {
			if !waiting[i] || i == self {
				continue
			}
			if cfg.roles[i].isExclusive() {
				if less(i, self) {
					blockers |= 1 << i
				}
				continue
			}
			trapped := false
			for j := 0; j < cfg.numContenders; j++ {
				if waiting[j] && cfg.roles[j] == smcRoleUserExclusive && less(self, j) && less(j, i) {
					trapped = true
				}
			}
			if !trapped || cfg.yieldToTrapped {
				blockers |= 1 << i
			}
		}
		return blockers
	}
	// User exclusives still see all preceding work, even on overflow.
	// Ordinary ranks omit yielding peers from boundaries and owner rounds.
	if yield && !cfg.roles[self].isExclusive() {
		for i := 0; i < cfg.numContenders; i++ {
			if cfg.roles[i] == smcRoleExclusive {
				waiting[i], boundary[i] = false, false
			}
		}
	}
	// Even numbers mark named runs, odd numbers mark FIFO boundaries.
	// Separate the bands by more than the largest possible segment number.
	for i := 0; i < cfg.numContenders; i++ {
		if !waiting[i] {
			continue
		}
		if !low[i] {
			segment[i] = 2 * (smcMaxContenders + 1)
		}
		for j := 0; j < cfg.numContenders; j++ {
			if boundary[j] && low[i] == low[j] && less(j, i) {
				segment[i] += 2
			}
		}
		if boundary[i] {
			segment[i]++
		}
	}
	for i := 0; i < cfg.numContenders; i++ {
		owner := cfg.schedulers[i].owner
		if !waiting[i] || owner == 0 {
			continue // anonymous buckets are unique
		}
		for j := 0; j < cfg.numContenders; j++ {
			if cfg.schedulers[j].owner != owner {
				continue
			}
			weight[i] += held[j]
			if waiting[j] && segment[j] == segment[i] && less(j, i) {
				weight[i]++
			}
		}
	}
	var ahead uint8
	for i := 0; i < cfg.numContenders; i++ {
		if !waiting[i] {
			continue
		}
		if segment[i] < segment[self] || segment[i] == segment[self] &&
			(weight[i] < weight[self] || weight[i] == weight[self] && less(i, self)) {
			ahead |= 1 << i
		}
	}
	return ahead
}

// Equal cooldown durations make expiry follow publication order. Drop records
// hidden by waiting/done generations and close gaps after expiry or withdrawal.
// By default initial holders represent aged or zero timestamps.
func smcNormalizeFresh(st *smcState, cfg smcConfig) {
	for i := 0; i < cfg.numContenders; i++ {
		if _, phase := smcObservedGen(st.dir, i); phase != smcPhaseHeld {
			st.fresh[i] = 0
		}
	}
	order := st.fresh
	for i, v := range order {
		if v == 0 {
			continue
		}
		st.fresh[i] = 1
		for _, other := range order {
			if other != 0 && other < v {
				st.fresh[i]++
			}
		}
	}
}

func smcOwnerNegative(t *testing.T, cfg smcConfig, want string) smcState {
	t.Helper()
	stats := smcRunModelCheck(cfg)
	if stats.violationKind != want || len(stats.witness) < 2 || stats.stateCapHit || stats.genCapHits != 0 {
		t.Fatalf("want concrete %s, got %s (%s)\n%s", want, stats.violationKind, stats.summary(), strings.Join(stats.witness, "\n"))
	}
	t.Logf("%s witness\n%s", want, strings.Join(stats.witness, "\n"))
	return stats.violationState
}

func TestModelCheckSlots_OwnerMixedFIFO(t *testing.T) {
	// P0 stays pinned. P1 has to use the remaining slot before P2.
	// Ignoring the FIFO boundary lets DRR defer to P2 as a fresh owner
	// while P2 sees P1 ahead by ticket and also waits.
	a := smcScheduler{owner: 'A', drr: true}
	cfg := smcConfig{
		capacity: 2, numContenders: 3, pinInitialCritical: true, checkLiveness: true,
		schedulers: [smcMaxContenders]smcScheduler{a, a, {}},
		initial: [smcMaxContenders]smcInitialContender{
			{mode: smcInitCritical, ticket: smcNormalBase, slotMask: 1},
			{mode: smcInitWaiting, ticket: smcNormalBase + 1},
		},
	}
	bad := cfg
	bad.ignoreOwnerlessBoundary = true
	st := smcOwnerNegative(t, bad, "DEADLOCK_OR_TRAP")
	p := st.contenders
	if p[0].pc != smcPCInCritical || p[0].activeMask != 1 || p[1].pc != smcPCWait || p[2].pc != smcPCWait || p[1].ticket >= p[2].ticket {
		t.Fatalf("missing idle second slot with mutual deferral: %s", smcFormatState(st, bad))
	}

	for _, tc := range []struct {
		name          string
		first, second smcScheduler
	}{
		{"namedThenOld", a, smcScheduler{}}, {"oldThenNamed", smcScheduler{}, a},
		{"namedThenCLI", a, smcScheduler{drr: true}}, {"CLIThenNamed", smcScheduler{drr: true}, a},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := cfg
			run.schedulers[1], run.schedulers[2] = tc.first, tc.second
			bothWaiting := false
			run.observe = func(from smcState, act smcAction, to smcState) {
				if act.kind == smcActWaitToGate && from.contenders[1].pc == smcPCWait && from.contenders[2].pc == smcPCWait {
					bothWaiting = true
					if act.actor != 1 || act.arg1 != 2 {
						t.Fatalf("wrong first claim: %s", act)
					}
				}
			}
			stats := smcRunModelCheck(run)
			smcAssertPositive(t, tc.name, stats)
			if !bothWaiting || stats.maxConcurrentCritical != 2 {
				t.Fatal("free slot was never contested and filled")
			}
		})
	}
}

func TestModelCheckSlots_OwnerOverflowMixedOrder(t *testing.T) {
	// P0 forces P2's user ticket to spill into the normal band. After
	// P0 leaves, a role-based P1 waits for P2, but the old FIFO P2 sees
	// P1's earlier filename. Keep the exhaustion sentinel uncompressed.
	cfg := smcConfig{
		capacity: 2, numContenders: 3, literalTickets: true, checkLiveness: true,
		roles:      [smcMaxContenders]smcRole{smcRoleUser, smcRoleNormal, smcRoleUserExclusive},
		schedulers: [smcMaxContenders]smcScheduler{{}, {owner: 'A', drr: true}, {}},
		initial: [smcMaxContenders]smcInitialContender{
			{mode: smcInitCritical, ticket: smcNormalBase - 1, slotMask: 1},
			{mode: smcInitWaiting, ticket: smcNormalBase},
		},
	}
	bad := cfg
	bad.priorityFromRole = true
	st := smcOwnerNegative(t, bad, "DEADLOCK_OR_TRAP")
	p := st.contenders
	if p[0].pc != smcPCDone || p[1].pc != smcPCWait || p[2].pc != smcPCWait || p[1].ticket != smcNormalBase || p[2].ticket != smcNormalBase+1 {
		t.Fatalf("missing overflow wait cycle: %s", smcFormatState(st, bad))
	}
	for _, drr := range []bool{false, true} {
		cfg.schedulers[2].drr = drr
		advanced := false
		cfg.observe = func(from smcState, act smcAction, to smcState) {
			if from.contenders[0].pc == smcPCDone && from.contenders[1].pc == smcPCWait && from.contenders[2].pc == smcPCWait && from.contenders[2].ticket == smcNormalBase+1 {
				if act.kind != smcActWaitToGate || act.actor != 1 {
					t.Fatalf("overflow inversion: %s", act)
				}
				advanced = true
			}
		}
		stats := smcRunModelCheck(cfg)
		smcAssertPositive(t, "overflow", stats)
		if !advanced || stats.exclusiveCriticalEntries == 0 {
			t.Fatal("missing overflow admission after earlier normal")
		}
	}
}

func TestModelCheckSlots_DRRCooldownHeadChange(t *testing.T) {
	// A and X hold 0 and 1. B evaluates slot 2 while earlier A waits.
	// Losing A's holder promotes A to head with slot 0 free. Both guard
	// decisions can now be pending at once, without a slot collision.
	cfg := smcConfig{
		capacity: 3, baseSlots: 1, numContenders: 4, checkLiveness: true, maxStates: 100000,
		schedulers: [smcMaxContenders]smcScheduler{
			{owner: 'A', drr: true}, {owner: 'X', drr: true}, {owner: 'A', drr: true}, {owner: 'B', drr: true},
		},
		initial: [smcMaxContenders]smcInitialContender{
			{mode: smcInitCritical, ticket: smcNormalBase, slotMask: 1},
			{mode: smcInitCritical, ticket: smcNormalBase + 1, slotMask: 2},
			{mode: smcInitWaiting, ticket: smcNormalBase + 2},
			{mode: smcInitWaiting, ticket: smcNormalBase + 3},
		},
	}
	bad := cfg
	bad.smallerOnlyCooldown = true
	st := smcOwnerNegative(t, bad, "GUARD_COOLDOWN")
	for i := 2; i <= 3; i++ {
		mask := uint8(1)
		if i == 3 {
			mask = 4
		}
		c := st.contenders[i]
		if c.pc != smcPCInCritical || c.activeMask != mask || c.flags&smcFlagGuard == 0 || st.fresh[i] == 0 {
			t.Fatalf("missing fresh disjoint guard holders: %s", smcFormatState(st, bad))
		}
	}
	// Per (4403)=a, safety is checked under unrestricted gate delays.
	// Progress assumes an eventually stable suffix where tentative guards
	// complete gate validation within their positive cooldown. The model omits
	// the independent production timeout that fails a stalled gate attempt.
	// The stabilized proof starts at every reachable state, retaining this
	// unrestricted counterexample.
	// Weak fairness alone permits repeated delays longer than cooldown.
	// Let one tentative claim expire, evaluate and publish the other, then
	// withdraw the aged one on seeing its fresh peer. Roles can reverse.
	unrestricted := smcRunModelCheck(cfg)
	if unrestricted.violationKind != "LIVELOCK_FAIR_CYCLE" || unrestricted.revReachableStates != unrestricted.states ||
		len(unrestricted.witness) == 0 || unrestricted.genCapHits != 0 || unrestricted.stateCapHit {
		t.Fatalf("expected escapable fair cycle under unbounded delays: %s %s", unrestricted.violationKind, unrestricted.summary())
	}
	t.Logf("Unrestricted gate delay witness\n%s", strings.Join(unrestricted.witness, "\n"))
	cfg.stabilizeGuards = true
	for _, extra := range []bool{false, true} {
		cfg.extraGate = extra
		var swapped, primary, additional, both, retry, expired, refilled bool
		cfg.observe = func(from smcState, act smcAction, to smcState) {
			a, b := from.contenders[2], from.contenders[3]
			if act.kind == smcActGuardEvaluated && from.fresh != ([smcMaxContenders]uint8{}) {
				t.Fatalf("guard passed during cooldown: %s", smcFormatState(from, cfg))
			}
			if from.contenders[0].pc != smcPCDone || from.contenders[1].pc != smcPCInCritical {
				return
			}
			if act.kind == smcActGuardEvaluated && act.actor == 2 && act.arg1 == 1 &&
				b.pc == smcPCGuardEvaluated && b.pending == 4 {
				swapped = true
			}
			disjoint := a.heldMask[0] == 1 && b.heldMask[0] == 4
			if act.kind == smcActGateWithdraw && act.actor == 2 && from.fresh[3] != 0 && disjoint {
				if a.pc == smcPCGateScanBegin && b.pc == smcPCInCritical {
					primary = true
				}
				if a.pc == smcPCExtraGate {
					additional = true
				}
			}
			if a.pc == smcPCWithdrawPublish && b.pc == smcPCWithdrawPublish &&
				from.fresh[2] != 0 && from.fresh[3] != 0 && disjoint {
				both = true
			}
			if act.kind == smcActRetry && act.actor == 2 && b.pc == smcPCInCritical && from.fresh[3] != 0 {
				retry = true
				if a.flags&smcFlagGuard != 0 || to.contenders[2].pc != smcPCWait {
					t.Fatal("retry kept the old claim")
				}
			}
			if act.kind == smcActExpire && act.actor == 3 && b.pc == smcPCInCritical && a.pc == smcPCWait {
				expired = true
			}
			if act.kind == smcActGateCommit && act.actor == 2 && act.arg1 == 1 &&
				a.flags&smcFlagGuard != 0 && b.pc == smcPCInCritical && b.activeMask == 4 && from.fresh[3] == 0 {
				refilled = true
			}
		}
		stats := smcRunModelCheck(cfg)
		smcAssertPositive(t, "guard head change", stats)
		if !extra && (stats.states != unrestricted.states || stats.transitions != unrestricted.transitions) {
			t.Fatal("stabilization pruned reachable states or transitions")
		}
		if !swapped || !primary || additional != extra || !both || !retry || !expired || !refilled {
			t.Fatalf("extra=%v swap=%v primary=%v additional=%v both=%v retry=%v expiry=%v refill=%v", extra, swapped, primary, additional, both, retry, expired, refilled)
		}
	}
}

// With a pinned fresh holder, the clock is initially the only enabled
// actor. Neither a release nor an unrelated arrival can rescue a stuck guard.
func TestModelCheckSlots_CooldownExpiry(t *testing.T) {
	cfg := smcConfig{
		capacity: 2, baseSlots: 1, numContenders: 2, pinInitialCritical: true, checkLiveness: true, stabilizeGuards: true,
		schedulers: [smcMaxContenders]smcScheduler{{owner: 'A', drr: true}, {owner: 'B', drr: true}},
		initial: [smcMaxContenders]smcInitialContender{
			{mode: smcInitCritical, ticket: smcNormalBase, slotMask: 1, fresh: true},
			{mode: smcInitWaiting, ticket: smcNormalBase + 1},
		},
	}
	start := smcInitialState(cfg)
	var expired, guarded bool
	cfg.observe = func(from smcState, act smcAction, to smcState) {
		if from == start {
			if act.kind != smcActExpire || act.actor != 0 {
				t.Fatalf("unexpected initial step: %s", act)
			}
			expired = true
		}
		if act.kind == smcActGuardEvaluated && act.actor == 1 && act.arg1 == 2 {
			guarded = true
		}
	}
	stats := smcRunModelCheck(cfg)
	smcAssertPositive(t, "pinned cooldown", stats)
	if !expired || !guarded || stats.maxConcurrentCritical != 2 {
		t.Fatal("expected expiry then guarded admission")
	}
}

// Check exact ordering as well as progress. A live but FIFO-only model
// would miss every named-owner inversion in this table.
func TestModelCheckSlots_DRROwnerOrder(t *testing.T) {
	a := smcScheduler{owner: 'A', drr: true}
	b := smcScheduler{owner: 'B', drr: true}
	cli := smcScheduler{drr: true}
	fifo := smcScheduler{}
	w := smcInitialContender{mode: smcInitWaiting, ticket: smcNormalBase}
	u := smcInitialContender{mode: smcInitWaiting, ticket: 1}
	held := smcInitialContender{mode: smcInitCritical, ticket: smcNormalBase, slotMask: 1}
	for _, tc := range []struct {
		name       string
		schedulers [smcMaxContenders]smcScheduler
		roles      [smcMaxContenders]smcRole
		initial    [smcMaxContenders]smcInitialContender
		order      []int
		eligible   uint8 // simultaneous choices from the initial snapshot at capacity two
	}{
		{
			name:       "roundsWithUUIDTies",
			schedulers: [smcMaxContenders]smcScheduler{a, a, b, a},
			initial:    [smcMaxContenders]smcInitialContender{w, w, w, w},
			order:      []int{0, 2, 1, 3}, eligible: 0b0101,
		},
		{
			name:       "heldAcrossBandsAndBusyUserBeforeNormal",
			schedulers: [smcMaxContenders]smcScheduler{a, a, b, b},
			roles:      [smcMaxContenders]smcRole{smcRoleNormal, smcRoleUser, smcRoleNormal, smcRoleUser},
			initial:    [smcMaxContenders]smcInitialContender{held, u, w, u},
			order:      []int{3, 1, 2}, eligible: 0b1000,
		},
		{
			name:       "roundResetAfterBand",
			schedulers: [smcMaxContenders]smcScheduler{a, a, b, a},
			roles:      [smcMaxContenders]smcRole{smcRoleUser},
			initial:    [smcMaxContenders]smcInitialContender{u, w, w, w},
			order:      []int{0, 1, 2, 3}, eligible: 0b0011,
		},
		{
			name:       "earlyLegacy",
			schedulers: [smcMaxContenders]smcScheduler{a, fifo, b, b},
			roles:      [smcMaxContenders]smcRole{smcRoleUser, smcRoleLegacy, smcRoleUser, smcRoleNormal},
			initial:    [smcMaxContenders]smcInitialContender{u, u, u, w},
			order:      []int{0, 1, 2, 3}, eligible: 0b0001,
		},
		{
			name:       "lateLegacy",
			schedulers: [smcMaxContenders]smcScheduler{a, a, fifo, b},
			roles:      [smcMaxContenders]smcRole{smcRoleNormal, smcRoleNormal, smcRoleLegacy, smcRoleNormal},
			initial:    [smcMaxContenders]smcInitialContender{held, w, w, w},
			order:      []int{1, 2, 3}, eligible: 0b0010,
		},
		{
			name:       "namedExclusive",
			schedulers: [smcMaxContenders]smcScheduler{a, a, b, b},
			roles:      [smcMaxContenders]smcRole{smcRoleNormal, smcRoleNormal, smcRoleExclusive, smcRoleNormal},
			initial:    [smcMaxContenders]smcInitialContender{held, w, w, w},
			order:      []int{1, 2, 3}, eligible: 0b0010,
		},
		{
			name:       "yieldNoOwnerRound",
			schedulers: [smcMaxContenders]smcScheduler{smcCapable('A'), smcCapable('A'), smcCapable('B'), smcCapable('A')},
			roles:      [smcMaxContenders]smcRole{smcRoleExclusive, smcRoleNormal, smcRoleNormal, smcRoleNormal},
			initial:    [smcMaxContenders]smcInitialContender{w, w, w, w},
			order:      []int{1, 2, 3, 0}, eligible: 0b0110,
		},
		{
			name:       "anonymousYieldNoBoundary",
			schedulers: [smcMaxContenders]smcScheduler{a, smcCapable('A'), smcCapable(0), smcCapable('B')},
			roles:      [smcMaxContenders]smcRole{smcRoleNormal, smcRoleNormal, smcRoleExclusive, smcRoleNormal},
			initial:    [smcMaxContenders]smcInitialContender{held, w, w, w},
			order:      []int{3, 1, 2}, eligible: 0b1000,
		},
		{
			name:       "oneSlotBoundaryAndRoundReset",
			schedulers: [smcMaxContenders]smcScheduler{a, cli, a, b},
			initial:    [smcMaxContenders]smcInitialContender{w, w, w, w},
			order:      []int{0, 1, 2, 3}, eligible: 0b0011,
		},
		{
			name:       "DRRBeforeAnonymous",
			schedulers: [smcMaxContenders]smcScheduler{a, a, b, cli},
			initial:    [smcMaxContenders]smcInitialContender{held, w, w, w},
			order:      []int{2, 1, 3}, eligible: 0b0100,
		},
		{
			name:       "DRRAfterAnonymous",
			schedulers: [smcMaxContenders]smcScheduler{a, cli, a, b},
			initial:    [smcMaxContenders]smcInitialContender{held, w, w, w},
			order:      []int{1, 3, 2}, eligible: 0b0010,
		},
		{
			name:       "anonymousAllowsConcurrentNamed",
			schedulers: [smcMaxContenders]smcScheduler{cli, a, b, cli},
			initial:    [smcMaxContenders]smcInitialContender{w, w, w, w},
			order:      []int{0, 1, 2, 3}, eligible: 0b0011,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := smcConfig{capacity: 2, numContenders: 4, checkLiveness: true, maxStates: 100000,
				schedulers: tc.schedulers, roles: tc.roles, initial: tc.initial}
			st := smcInitialState(cfg)
			var earlier, eligible uint8
			for _, i := range tc.order {
				if cfg.schedulers[i].drr {
					if mask := smcAheadMask(st, cfg, i, st.dir, 0); mask != earlier {
						t.Fatalf("P%d has %04b ahead, want %04b", i, mask, earlier)
					}
				}
				if ok, _, _ := smcEvalWait(st, cfg, i, st.dir, 0); ok {
					eligible |= 1 << i
				}
				earlier |= 1 << i
			}
			if eligible != tc.eligible {
				t.Fatalf("eligible=%04b want %04b", eligible, tc.eligible)
			}
			smcAssertPositive(t, tc.name, smcRunModelCheck(cfg))
		})
	}
}

func TestModelCheckSlots_OwnerWorkConservation(t *testing.T) {
	a := smcScheduler{owner: 'A', drr: true}
	for _, base := range []int{0, 2} {
		cfg := smcConfig{
			capacity: 3, baseSlots: base, numContenders: 3, checkLiveness: true, stabilizeGuards: true,
			arrivalSymmetry: true, maxStates: 100000,
			schedulers: [smcMaxContenders]smcScheduler{a, a, a},
		}
		stats := smcRunModelCheck(cfg)
		smcAssertPositive(t, "one owner", stats)
		if stats.maxConcurrentCritical != cfg.capacity {
			t.Fatalf("one owner could not fill pool (base=%d)", base)
		}
	}
}

// Owner identity and controller generation are both observable. No pair
// below can be interchanged by the arrival reduction.
func TestModelCheckSlots_OwnerArrivalSymmetry(t *testing.T) {
	cfg := smcConfig{
		capacity: 2, numContenders: 3, arrivalSymmetry: true, checkLiveness: true, maxStates: 100000,
		schedulers: [smcMaxContenders]smcScheduler{{owner: 'A', drr: true}, {drr: true}, {}},
	}
	start := smcInitialState(cfg)
	var first uint8
	cfg.observe = func(from smcState, act smcAction, to smcState) {
		if act.kind == smcActPublishWaiting && from == start {
			first |= 1 << act.actor
		}
	}
	smcAssertPositive(t, "distinct arrivals", smcRunModelCheck(cfg))
	if first != 0b111 {
		t.Fatalf("first arrivals=%03b", first)
	}
}
