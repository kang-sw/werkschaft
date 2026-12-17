package wslock_test

import (
	"fmt"
	"math/bits"
	"strings"
)

// Standalone bounded exhaustive BFS model checker for the owner-aware
// multi-slot folder-queue lock protocol (N-slots, --exclusive, user ticket-band
// priority, DRR, elastic guards, Wave 1 interoperability, stale-ENOENT
// metadata gate blocking, capacity-shrink slot draining, and G1-G4 recovery).
//
// It intentionally depends only on the Go standard library (zero production
// wslock imports and zero time imports) so protocol soundness can be verified
// independently and deterministically.
//
// K/N Parameter Interpretation:
//   - The Wave 2a ticket states "K=2, N=4 and K=3, N=3" while Wave 1's
//     model_check_scenarios_test.go uses N for the contender count.
//   - To avoid ambiguity, this suite explicitly runs and labels BOTH pair
//     interpretations:
//       * Interpretation A (capacity K, contenders N): (cap=2, contenders=4)
//         and (cap=3, contenders=3).
//       * Interpretation B (contenders K, capacity N): (cap=4, contenders=2)
//         and (cap=3, contenders=3).
//
// Explicit Semantic Assumptions (aligned with Wave 1 & Wave 2a architecture):
//
//  1. Critical-domain mutual exclusion and slot safety:
//     Blocked waiting supervisors exist inside OS containment domains before
//     file publication. Safety invariants are checked over critical-payload-
//     capable/executing domains (payloadActive == true || pc == smcPCInCritical,
//     including orphaned payload descendants surviving supervisor death):
//       - LEGACY_EXCLUSION:    if any critical contender is legacy Wave 1, it
//         must be the sole critical contender.
//       - EXCLUSIVE_EXCLUSION: if any critical contender is --exclusive, it
//         must be the sole critical contender.
//       - SLOT_OVERLAP:        no two critical contenders may hold the same
//         slot index bit.
//       - CAPACITY_EXCEEDED:   total active critical slots (including any
//         out-of-range shrunk-capacity slot s >= cap) must be <= capacity.
//       - GUARD_COOLDOWN: two critical guard claims cannot both be fresh.
//
//  2. Ticket-band partitioning (T0 filename compatibility):
//     user priority allocates in [1 .. smcNormalBase-1] (maxUser + 1),
//     falling back to maxAll + 1 on exhaustion.
//     Normal priority allocates in [smcNormalBase ..] (max(maxAll, base-1) + 1).
//     Legacy Wave 1 allocates maxAll + 1 (entering the low band if no normal
//     ticket exists yet, or the normal band once any normal ticket exists).
//     Canonicalization applies an exact order-preserving band compression so
//     recurring-normal starvation checks stay strictly finite. The finite
//     exhaustion scenario retains literal ticket numbers instead.
//
//  3. Publish -> Gate conflict/rollback & stale-ENOENT refresh race:
//     Every admission splits WaitScan -> GatePublish (G1: publish gen+1 held
//     before unlinking gen waiting) -> GateUnlinkOld -> GateScan -> Commit or
//     Withdraw (WithdrawPublish -> WithdrawUnlinkOld -> Wait).
//     Elastic scenarios assume stable headroom and atomic individual scans.
//     A successful guard evaluation fixes the candidate while the record
//     remains waiting. Held publication starts cooldown. Time can expire
//     the oldest fresh record between any two steps, including gate scans.
//     When a peer's observed held generation file is mid-rename/unlinked
//     (not in mustSee during a non-atomic GateScan, or in a transient G1/G2
//     unlink state during an atomic scan), loadPeer may observe ENOENT and
//     retain cached waiting metadata (slots == 0). Wave 2a counts that peer
//     conservatively as 1 occupied slot and blocks gate progression until its
//     concrete slots load on a subsequent scan.
//
//  4. G1-G4 & crash/orphan fencing:
//     - G1: live contenders never observe a zero-file gap (publish n+1 before
//       unlinking n).
//     - G2: domain must be empty (!supAlive && !payloadActive) before publish
//       done -> unlink held -> unlink done; live controllers drain surviving
//       orphans if the supervisor is killed mid-critical.
//     - G3: peers/fencers probe dead supervisor (!supAlive) -> drain orphan
//       payload -> unlink files one-by-one; fencers may abort mid-cleanup.
//     - G4: anyone may unlink foreign-boot or done files at any time.
//
//  5. Liveness / starvation freedom under weak fairness (not existence alone):
//     - Reverse reachability from clean terminal states T along non-fault edges
//       proves ZERO deadlocks and ZERO inescapable trap SCCs (every reachable
//       state can reach T without requiring further faults).
//     - Exact Tarjan SCC analysis on the bad subgraph G[U] (non-fault edges)
//       checks whether any non-trivial SCC C satisfies weak fairness:
//       every actor continuously enabled across all of C fires inside C.
//       Zero weakly-fair non-terminal SCCs proves every finite contender
//       eventually enters critical and finishes under weak fairness.
//     - With stabilizeGuards, unbounded delays before tentative guard
//       validation may occur in any finite prefix. All such states remain
//       in both safety and liveness checks. In the stable suffix a guard
//       commits or withdraws within cooldown. Admitted expiry stays fair.
//     - Dedicated recurring-normal tests allow normal contenders to re-acquire
//       until a target enters critical. User exclusives and legacy barriers
//       must drain. A capable normal exclusive can yield indefinitely while
//       every recurring normal enters repeatedly. Once arrivals stop, the
//       same reachable states must all drain under the stable guard assumption.

const (
	smcMaxContenders     = 4
	smcMaxCap            = 4
	smcGensPerProc       = 8 // 0:W, 1:H, 2:W, 3:H, 4:W, 5:H, 6:W, 7:Done
	smcSlotDone          = 7
	smcForeignBit        = smcMaxContenders * smcGensPerProc // bit 32
	smcMaxFencers        = 2
	smcNormalBase        = 16
	smcOutOfRangeSlotBit = uint8(1 << 4) // represents a slot s >= cap from a prior larger capacity
)

type smcRole uint8

const (
	smcRoleNormal smcRole = iota
	smcRoleUser
	smcRoleExclusive
	smcRoleUserExclusive
	smcRoleLegacy
)

func (r smcRole) isExclusive() bool {
	return r == smcRoleExclusive || r == smcRoleUserExclusive
}

func (r smcRole) isUser() bool {
	return r == smcRoleUser || r == smcRoleUserExclusive
}

func (r smcRole) isLegacy() bool {
	return r == smcRoleLegacy
}

func (r smcRole) String() string {
	switch r {
	case smcRoleNormal:
		return "normal"
	case smcRoleUser:
		return "user"
	case smcRoleExclusive:
		return "exclusive"
	case smcRoleUserExclusive:
		return "user+exclusive"
	case smcRoleLegacy:
		return "legacy"
	default:
		return fmt.Sprintf("role(%d)", r)
	}
}

// Program counter states for a contender's controller (outside OS domain).
const (
	smcPCInit uint8 = iota
	smcPCWait
	smcPCGuardEvaluated
	smcPCGatePublish
	smcPCGateUnlinkOld
	smcPCGateScanBegin
	smcPCExtraGate
	smcPCGateScanning // Used only when cfg.nonAtomicGateScan == true.
	smcPCWithdrawPublish
	smcPCWithdrawUnlinkOld
	smcPCRetry
	smcPCNoGatePublishHeld // Used only when cfg.omitHeldGate == true (Negative 1).
	smcPCNoGateUnlinkOld   // Used only when cfg.omitHeldGate == true (Negative 1).
	smcPCInCritical
	smcPCDrainAfterSupCrash
	smcPCReleasePublishDone
	smcPCReleaseUnlinkHeld
	smcPCReleaseUnlinkDone
	smcPCDone
	smcPCCrashed
)

const (
	smcFlagCtrlAlive     uint8 = 1 << 0
	smcFlagSupAlive      uint8 = 1 << 1
	smcFlagPayloadActive uint8 = 1 << 2
	smcFlagEverCritical  uint8 = 1 << 3 // Set only when cfg.trackEverCritical == true.
	smcFlagGuard         uint8 = 1 << 4 // Guard provenance survives even for a free base-index slot.
)

const (
	smcFencerIdle       uint8 = 0
	smcFencerProbedDead uint8 = 1
	smcFencerDrained    uint8 = 2
)

func smcEncodeFencer(mode, target uint8) uint8 {
	if mode == smcFencerIdle {
		return 0
	}
	return (mode << 3) | (target & 0x7)
}

func smcDecodeFencer(v uint8) (mode, target uint8) {
	if v == 0 {
		return smcFencerIdle, 0
	}
	return v >> 3, v & 0x7
}

type smcPhase uint8

const (
	smcPhaseNone smcPhase = iota
	smcPhaseWaiting
	smcPhaseHeld
	smcPhaseDone
)

func smcSlotPhase(gen uint8) smcPhase {
	switch gen {
	case 0, 2, 4, 6:
		return smcPhaseWaiting
	case 1, 3, 5:
		return smcPhaseHeld
	case smcSlotDone:
		return smcPhaseDone
	default:
		return smcPhaseNone
	}
}

func smcHeldSlotIdx(gen uint8) int {
	switch gen {
	case 1:
		return 0
	case 3:
		return 1
	case 5:
		return 2
	default:
		return -1
	}
}

func smcFileBit(proc int, gen uint8) uint64 {
	return uint64(1) << (uint(proc)*smcGensPerProc + uint(gen))
}

func smcProcAllBits(proc int) uint64 {
	return ((uint64(1) << smcGensPerProc) - 1) << (uint(proc) * smcGensPerProc)
}

func smcFullCapMask(capacity int) uint8 {
	return uint8((1 << uint(capacity)) - 1)
}

type smcContender struct {
	pc         uint8
	ticket     uint8
	curGen     uint8
	flags      uint8
	pending    uint8    // Candidate slot mask chosen during WaitScan before GatePublish.
	activeMask uint8    // Slot mask active in critical payload (preserved until payload drains).
	heldMask   [3]uint8 // Slot mask serialized in g1 (idx 0), g3 (idx 1), g5 (idx 2).
	mustSee    uint64
	maySee     uint64
}

func (c smcContender) ctrlAlive() bool {
	return c.flags&smcFlagCtrlAlive != 0
}

func (c smcContender) supAlive() bool {
	return c.flags&smcFlagSupAlive != 0
}

func (c smcContender) payloadActive() bool {
	return c.flags&smcFlagPayloadActive != 0
}

func (c smcContender) osDomainNonEmpty() bool {
	return c.supAlive() || c.payloadActive()
}

func (c smcContender) criticalDomainNonEmpty() bool {
	return c.payloadActive() || c.pc == smcPCInCritical
}

type smcState struct {
	dir        uint64
	contenders [smcMaxContenders]smcContender
	fencers    [smcMaxFencers]uint8
	fresh      [smcMaxContenders]uint8 // publication order, 1 oldest, 0 aged or absent
}

type smcActionKind uint8

const (
	smcActInit smcActionKind = iota
	smcActPublishWaiting
	smcActGuardEvaluated
	smcActExtraGate
	smcActRetry
	smcActExpire
	smcActWaitToGate
	smcActWaitBypassGate
	smcActNoGatePublishHeld
	smcActNoGateEnterCritical
	smcActGatePublishHeld
	smcActGateUnlinkOld
	smcActGateScanBegin
	smcActGateCommit
	smcActGateWithdraw
	smcActGateWait
	smcActWithdrawPublishWaiting
	smcActWithdrawUnlinkHeld
	smcActDomainExit
	smcActSupKilledCtrlAlive
	smcActCtrlDrainOrphan
	smcActBadG2PublishDone
	smcActReleasePublishDone
	smcActReleaseUnlinkHeld
	smcActReleaseUnlinkDone
	smcActReacquireNormal
	smcActCrash
	smcActOrphanPayloadExit
	smcActG4ForeignUnlink
	smcActG4DoneUnlink
	smcActFencerProbeDead
	smcActFencerAbort
	smcActFencerAbortAfterDrain
	smcActFencerDrain
	smcActFencerBadG3SkipDrain
	smcActFencerUnlinkDead
)

type smcAction struct {
	kind  smcActionKind
	actor uint8
	arg1  uint8
	arg2  uint8
}

func (a smcAction) String() string {
	switch a.kind {
	case smcActInit:
		return "INIT"
	case smcActPublishWaiting:
		return fmt.Sprintf("P%d:PublishWaiting(t=%d,g=0)", a.actor, a.arg1)
	case smcActGuardEvaluated:
		return fmt.Sprintf("P%d:GuardEvaluated(mask=0x%x)", a.actor, a.arg1)
	case smcActExtraGate:
		return fmt.Sprintf("P%d:PrimaryPassed->ExtraGate", a.actor)
	case smcActRetry:
		return fmt.Sprintf("P%d:Retry->Wait", a.actor)
	case smcActExpire:
		return fmt.Sprintf("Clock:Expire(P%d)", a.actor)
	case smcActWaitToGate:
		return fmt.Sprintf("P%d:Wait->Gate(mask=0x%x)", a.actor, a.arg1)
	case smcActWaitBypassGate:
		return fmt.Sprintf("P%d:Wait->NoGate(mask=0x%x)", a.actor, a.arg1)
	case smcActNoGatePublishHeld:
		return fmt.Sprintf("P%d:NoGatePublishHeld(g=%d,mask=0x%x)", a.actor, a.arg1, a.arg2)
	case smcActNoGateEnterCritical:
		return fmt.Sprintf("P%d:NoGateEnterCritical(mask=0x%x)", a.actor, a.arg1)
	case smcActGatePublishHeld:
		return fmt.Sprintf("P%d:GatePublishHeld(g=%d,mask=0x%x)", a.actor, a.arg1, a.arg2)
	case smcActGateUnlinkOld:
		return fmt.Sprintf("P%d:GateUnlinkOldWaiting(g=%d)", a.actor, a.arg1)
	case smcActGateScanBegin:
		return fmt.Sprintf("P%d:GateScanBegin", a.actor)
	case smcActGateCommit:
		return fmt.Sprintf("P%d:GateCommit->Critical(mask=0x%x)", a.actor, a.arg1)
	case smcActGateWithdraw:
		return fmt.Sprintf("P%d:GateWithdraw", a.actor)
	case smcActGateWait:
		return fmt.Sprintf("P%d:GateWait", a.actor)
	case smcActWithdrawPublishWaiting:
		return fmt.Sprintf("P%d:WithdrawPublishWaiting(g=%d)", a.actor, a.arg1)
	case smcActWithdrawUnlinkHeld:
		return fmt.Sprintf("P%d:WithdrawUnlinkHeld(g=%d)", a.actor, a.arg1)
	case smcActDomainExit:
		return fmt.Sprintf("P%d:DomainExit", a.actor)
	case smcActSupKilledCtrlAlive:
		return fmt.Sprintf("P%d:SupKilledCtrlAlive(orphanPayload=true)", a.actor)
	case smcActCtrlDrainOrphan:
		return fmt.Sprintf("P%d:CtrlDrainOrphan", a.actor)
	case smcActBadG2PublishDone:
		return fmt.Sprintf("P%d:BAD_G2_PublishDoneWhilePayloadActive", a.actor)
	case smcActReleasePublishDone:
		return fmt.Sprintf("P%d:ReleasePublishDone", a.actor)
	case smcActReleaseUnlinkHeld:
		return fmt.Sprintf("P%d:ReleaseUnlinkHeld(g=%d)", a.actor, a.arg1)
	case smcActReleaseUnlinkDone:
		return fmt.Sprintf("P%d:ReleaseUnlinkDone->Done", a.actor)
	case smcActReacquireNormal:
		return fmt.Sprintf("P%d:ReacquireNormal->Init", a.actor)
	case smcActCrash:
		return fmt.Sprintf("P%d:Crash(orphanPayload=%v)", a.actor, a.arg1 != 0)
	case smcActOrphanPayloadExit:
		return fmt.Sprintf("P%d:OrphanPayloadExit", a.actor)
	case smcActG4ForeignUnlink:
		return "G4:UnlinkForeignBoot"
	case smcActG4DoneUnlink:
		return fmt.Sprintf("G4:PeerUnlinkDone(P%d)", a.actor)
	case smcActFencerProbeDead:
		return fmt.Sprintf("F%d:ProbeDead(P%d)", a.actor, a.arg1)
	case smcActFencerAbort:
		return fmt.Sprintf("F%d:Abort(P%d)", a.actor, a.arg1)
	case smcActFencerAbortAfterDrain:
		return fmt.Sprintf("F%d:AbortAfterDrain(P%d)", a.actor, a.arg1)
	case smcActFencerDrain:
		return fmt.Sprintf("F%d:DrainDomain(P%d,hadPayload=%v)", a.actor, a.arg1, a.arg2 != 0)
	case smcActFencerBadG3SkipDrain:
		return fmt.Sprintf("F%d:BAD_G3_SkipDrain(P%d,payloadActive=%v)", a.actor, a.arg1, a.arg2 != 0)
	case smcActFencerUnlinkDead:
		return fmt.Sprintf("F%d:UnlinkDead(P%d,g=%d)", a.actor, a.arg1, a.arg2)
	default:
		return fmt.Sprintf("smcAct(%d)", a.kind)
	}
}

type smcInitialContender struct {
	mode     uint8 // 0: pcInit (default), 1: pcWait with fixed ticket, 2: pcInCritical (already held)
	ticket   uint8
	slotMask uint8
	fresh    bool // initial holders default to zero/aged timestamps
}

const (
	smcInitDefault  uint8 = 0
	smcInitWaiting  uint8 = 1
	smcInitCritical uint8 = 2
)

// A FIFO controller and a DRR controller with no owner both publish
// anonymous records, but only the latter runs the new admission algorithm.
type smcScheduler struct {
	owner        byte // zero means a private per-record bucket
	drr          bool
	yieldCapable bool // independent of DRR, which predates yield support
}

type smcConfig struct {
	name            string
	capacity        int
	numContenders   int
	roles           [smcMaxContenders]smcRole
	initial         [smcMaxContenders]smcInitialContender
	schedulers      [smcMaxContenders]smcScheduler
	baseSlots       int // zero selects static capacity
	extraGate       bool
	stabilizeGuards bool                                // eventually tentative guard claims finish gating within cooldown
	literalTickets  bool                                // finite fixtures only, preserve band exhaustion
	observe         func(smcState, smcAction, smcState) // coverage on every BFS edge
	numFencers      int

	includeForeignBoot   bool
	allowG4DoneUnlink    bool
	nonAtomicGateScan    bool
	allowStaleENOENT     bool
	allowCrashes         bool
	maxCrashes           int // 0 means unbounded crashes up to numContenders
	arrivalSymmetry      bool
	reacquireNormal      bool // Allow roleNormal contenders to re-enter pcInit until starvationTarget reaches critical.
	stopArrivals         bool // Treat future arrivals as prefix-only for suffix liveness.
	checkRecurringNormal bool // Check every normal enters infinitely often on any infinite run.
	trackEverCritical    bool
	checkLiveness        bool // Verify 100% reverse-reachability to clean terminal states + 0 fair non-terminal SCCs.
	checkTargetStarve    bool // Verify 0 weakly-fair SCCs where starvationTarget never enters critical.
	starvationTarget     int

	// Negative-control fault injections (each must remain false in positive runs):
	restoreNormalDrain         bool
	yieldToTrapped             bool
	priorityFromRole           bool
	ignoreOwnerlessBoundary    bool
	smallerOnlyCooldown        bool
	omitHeldGate               bool
	omitGateSlotOverlapCheck   bool
	omitLegacyWaiterDemand     bool
	omitExclusiveWaiterDemand  bool
	omitLegacyHeldFullMask     bool
	simulateUnrefreshedCache   bool
	omitStaleEmptyBlock        bool
	withdrawOnAnySmallerHeld   bool // Models conservative withdraw on ANY smaller held peer (even non-conflicting).
	pinInitialCritical         bool // Keeps contenders started with smcInitCritical pinned in pcInCritical (models a long-running holder).
	violateG3SkipDrain         bool
	violateG2PublishBeforeExit bool

	maxStates int // 0 means default safety cap (2_000_000)
}

type smcEdge struct {
	to      int32
	actor   uint8
	isFault bool
}

type smcBFSNode struct {
	state  smcState
	parent int32
	action smcAction
	depth  uint16
}

type smcStats struct {
	states                    int
	transitions               int
	maxDepth                  int
	criticalEntries           int
	maxConcurrentCritical     int
	exclusiveCriticalEntries  int
	legacyCriticalEntries     int
	userAheadOfNormalEvents   int
	withdrawals               int
	staleENOENTBlocks         int
	crashes                   int
	crashesWithSurvivingChild int
	supCrashWhileCtrlAlive    int
	fencerDrains              int
	concurrentFencerStates    int
	g1OverlapStates           int
	g4ForeignUnlinks          int
	g4DoneUnlinks             int
	nonAtomicScanSplits       int
	terminalStates            int
	revReachableStates        int
	fairBadSCCs               int
	genCapHits                int
	stateCapHit               bool
	violationState            smcState
	violationKind             string
	violationDetail           string
	witness                   []string
}

func (s smcStats) summary() string {
	return fmt.Sprintf(
		"states=%d transitions=%d maxDepth=%d critEntries=%d maxConcCrit=%d exclCrit=%d legacyCrit=%d userAhead=%d withdrawals=%d staleBlocks=%d crashes=%d crashOrphan=%d supCrashCtrlAlive=%d fencerDrains=%d concFencers=%d g1Overlaps=%d g4Foreign=%d g4Done=%d nonAtomicSplits=%d termStates=%d revReach=%d/%d fairBadSCCs=%d genCapHits=%d stateCapHit=%v",
		s.states, s.transitions, s.maxDepth, s.criticalEntries, s.maxConcurrentCritical,
		s.exclusiveCriticalEntries, s.legacyCriticalEntries, s.userAheadOfNormalEvents,
		s.withdrawals, s.staleENOENTBlocks, s.crashes, s.crashesWithSurvivingChild,
		s.supCrashWhileCtrlAlive, s.fencerDrains, s.concurrentFencerStates,
		s.g1OverlapStates, s.g4ForeignUnlinks, s.g4DoneUnlinks, s.nonAtomicScanSplits,
		s.terminalStates, s.revReachableStates, s.states, s.fairBadSCCs,
		s.genCapHits, s.stateCapHit,
	)
}

func smcInitialState(cfg smcConfig) smcState {
	var st smcState
	if cfg.includeForeignBoot {
		st.dir |= uint64(1) << smcForeignBit
	}
	fullMask := smcFullCapMask(cfg.capacity)
	var freshCount uint8
	for i := 0; i < cfg.numContenders; i++ {
		initSpec := cfg.initial[i]
		switch initSpec.mode {
		case smcInitWaiting:
			st.contenders[i] = smcContender{
				pc:     smcPCWait,
				ticket: initSpec.ticket,
				curGen: 0,
				flags:  smcFlagCtrlAlive | smcFlagSupAlive,
			}
			st.dir |= smcFileBit(i, 0)
		case smcInitCritical:
			mask := initSpec.slotMask
			active := mask
			if cfg.roles[i].isLegacy() {
				mask = 0
				active = fullMask
			} else if cfg.roles[i].isExclusive() {
				mask = fullMask
				active = fullMask
			}
			flags := smcFlagCtrlAlive | smcFlagSupAlive | smcFlagPayloadActive
			if cfg.trackEverCritical {
				flags |= smcFlagEverCritical
			}
			st.contenders[i] = smcContender{
				pc:         smcPCInCritical,
				ticket:     initSpec.ticket,
				curGen:     1,
				flags:      flags,
				activeMask: active,
			}
			if initSpec.fresh && cfg.baseSlots > 0 && !cfg.roles[i].isLegacy() {
				freshCount++
				st.fresh[i] = freshCount
			}
			st.contenders[i].heldMask[0] = mask
			st.dir |= smcFileBit(i, 1)
		default:
			st.contenders[i] = smcContender{
				pc:    smcPCInit,
				flags: smcFlagCtrlAlive | smcFlagSupAlive,
			}
		}
	}
	return st
}

func smcPublishBit(st *smcState, n int, b uint64) {
	st.dir |= b
	for i := 0; i < n; i++ {
		if st.contenders[i].pc == smcPCGateScanning {
			st.contenders[i].maySee |= b
		}
	}
}

func smcUnlinkBit(st *smcState, n int, b uint64) {
	st.dir &^= b
	for i := 0; i < n; i++ {
		if st.contenders[i].pc == smcPCGateScanning {
			st.contenders[i].mustSee &^= b
		}
	}
}

// smcCanonicalize applies exact bisimulation-preserving normalizations:
//  1. Resets fencers whose target has no remaining files in dir, and sorts
//     identical fencers canonically.
//  2. Clears scan masks when not in smcPCGateScanning, pending when not in
//     a pre-publication claim state, and activeMask when payload is no longer active.
//  3. Drops redundant unlinked lower-gen bits from maySee when g+2 is already
//     in maySee (and for held generations, has identical heldMask).
//  4. Shifts generations {2->0, 3->1, 4->2, 5->3, 6->4} down by 2 whenever
//     slots {0, 1} are completely unreferenced, keeping withdrawals unbounded.
//  5. Clears unreferenced heldMask entries and normalizes finished/cleaned
//     contenders.
//  6. Applies exact order-preserving ticket compression within each band
//     (user/early-legacy [1..smcNormalBase-1] and normal/late-legacy [smcNormalBase..]).
func smcCanonicalize(st *smcState, cfg smcConfig) {
	n := cfg.numContenders

	for f := 0; f < cfg.numFencers; f++ {
		mode, tgt := smcDecodeFencer(st.fencers[f])
		if mode != smcFencerIdle && (st.dir&smcProcAllBits(int(tgt))) == 0 {
			st.fencers[f] = 0
		}
	}
	if cfg.numFencers == 2 && st.fencers[0] > st.fencers[1] {
		st.fencers[0], st.fencers[1] = st.fencers[1], st.fencers[0]
	}

	for i := 0; i < n; i++ {
		c := &st.contenders[i]
		if c.pc != smcPCGateScanning {
			c.mustSee = 0
			c.maySee = 0
		}
		if c.pc != smcPCGuardEvaluated && c.pc != smcPCGatePublish && c.pc != smcPCNoGatePublishHeld {
			c.pending = 0
		}
		if c.pc == smcPCDone {
			c.flags &^= smcFlagGuard
		}
		if !c.criticalDomainNonEmpty() {
			c.activeMask = 0
		}
	}

	// Step 3: Drop redundant unlinked lower-gen bits from maySee when g+2
	// is already present in that scanner's maySee with identical observable metadata.
	for i := 0; i < n; i++ {
		c := &st.contenders[i]
		for g := uint8(0); g <= 4; g++ {
			loBit := smcFileBit(i, g)
			if st.dir&loBit != 0 {
				continue
			}
			if smcSlotPhase(g) == smcPhaseHeld {
				if c.heldMask[smcHeldSlotIdx(g)] != c.heldMask[smcHeldSlotIdx(g+2)] {
					continue
				}
			}
			hiBit := smcFileBit(i, g+2)
			for j := 0; j < n; j++ {
				if st.contenders[j].maySee&loBit != 0 && st.contenders[j].maySee&hiBit != 0 {
					st.contenders[j].maySee &^= loBit
				}
			}
		}
	}

	allRef := st.dir
	for i := 0; i < n; i++ {
		allRef |= st.contenders[i].mustSee | st.contenders[i].maySee
	}

	for i := 0; i < n; i++ {
		c := &st.contenders[i]
		if (c.pc == smcPCDone || (c.pc == smcPCCrashed && !c.osDomainNonEmpty())) && (allRef&smcProcAllBits(i)) == 0 {
			c.ticket = 0
			c.curGen = 0
			c.pending = 0
			c.heldMask = [3]uint8{}
			continue
		}

		// Step 4: Shift {2->0, 3->1, 4->2, 5->3, 6->4} whenever {0, 1} are unreferenced.
		lowPair := smcFileBit(i, 0) | smcFileBit(i, 1)
		highSlots := smcFileBit(i, 2) | smcFileBit(i, 3) | smcFileBit(i, 4) | smcFileBit(i, 5) | smcFileBit(i, 6)
		for (allRef&lowPair) == 0 && ((allRef&highSlots) != 0 || c.curGen >= 2) {
			shiftMask := func(m *uint64) {
				b2 := (*m & smcFileBit(i, 2)) != 0
				b3 := (*m & smcFileBit(i, 3)) != 0
				b4 := (*m & smcFileBit(i, 4)) != 0
				b5 := (*m & smcFileBit(i, 5)) != 0
				b6 := (*m & smcFileBit(i, 6)) != 0
				*m &^= highSlots
				if b2 {
					*m |= smcFileBit(i, 0)
				}
				if b3 {
					*m |= smcFileBit(i, 1)
				}
				if b4 {
					*m |= smcFileBit(i, 2)
				}
				if b5 {
					*m |= smcFileBit(i, 3)
				}
				if b6 {
					*m |= smcFileBit(i, 4)
				}
			}
			shiftMask(&st.dir)
			for j := 0; j < n; j++ {
				shiftMask(&st.contenders[j].mustSee)
				shiftMask(&st.contenders[j].maySee)
			}
			shiftMask(&allRef)
			c.heldMask[0] = c.heldMask[1]
			c.heldMask[1] = c.heldMask[2]
			c.heldMask[2] = 0
			if c.curGen >= 2 {
				c.curGen -= 2
			}
		}

		// Step 5: Clear heldMask for unreferenced held generations.
		for idx := 0; idx < 3; idx++ {
			gen := uint8(idx*2 + 1)
			if allRef&smcFileBit(i, gen) == 0 {
				c.heldMask[idx] = 0
			}
		}
	}

	if cfg.literalTickets {
		return
	}
	// Step 6: Order-preserving ticket compression within each band.
	// Preserves all <, ==, > comparisons and band membership (< smcNormalBase vs >= smcNormalBase).
	var lowVals [smcMaxContenders]uint8
	lowCount := 0
	var highVals [smcMaxContenders]uint8
	highCount := 0

	insertUniqueSorted := func(arr *[smcMaxContenders]uint8, count *int, v uint8) {
		for k := 0; k < *count; k++ {
			if arr[k] == v {
				return
			}
			if v < arr[k] {
				for m := *count; m > k; m-- {
					arr[m] = arr[m-1]
				}
				arr[k] = v
				*count++
				return
			}
		}
		arr[*count] = v
		*count++
	}

	for i := 0; i < n; i++ {
		t := st.contenders[i].ticket
		if t == 0 {
			continue
		}
		if t < smcNormalBase {
			insertUniqueSorted(&lowVals, &lowCount, t)
		} else {
			insertUniqueSorted(&highVals, &highCount, t)
		}
	}
	for i := 0; i < n; i++ {
		t := st.contenders[i].ticket
		if t == 0 {
			continue
		}
		if t < smcNormalBase {
			for k := 0; k < lowCount; k++ {
				if lowVals[k] == t {
					st.contenders[i].ticket = uint8(1 + k)
					break
				}
			}
		} else {
			for k := 0; k < highCount; k++ {
				if highVals[k] == t {
					st.contenders[i].ticket = uint8(smcNormalBase + k)
					break
				}
			}
		}
	}
}

func smcObservedGen(listing uint64, proc int) (uint8, smcPhase) {
	for g := int(smcSlotDone); g >= 0; g-- {
		if listing&smcFileBit(proc, uint8(g)) != 0 {
			return uint8(g), smcSlotPhase(uint8(g))
		}
	}
	return 0, smcPhaseNone
}

func smcHasHeldFile(dir uint64, proc int) bool {
	return dir&(smcFileBit(proc, 1)|smcFileBit(proc, 3)|smcFileBit(proc, 5)) != 0
}

func smcHasDoneFile(dir uint64, proc int) bool {
	return dir&smcFileBit(proc, smcSlotDone) != 0
}

func smcTicketLess(tA uint8, idA int, tB uint8, idB int) bool {
	if tA != tB {
		return tA < tB
	}
	return idA < idB
}

func smcCountBits64(v uint64) int {
	return bits.OnesCount64(v)
}

// smcCheckStateInvariants verifies multi-slot safety invariants on every
// reachable state: legacy exclusion, exclusive exclusion, zero slot-index
// overlap, <= capacity total active slots, and (on positive configs) G1/G2/G3
// structural invariants.
func smcCheckStateInvariants(st smcState, cfg smcConfig) (kind, detail string) {
	critCount := 0
	totalCritSlots := 0
	var usedSlots uint8
	hasLegacy := false
	hasExclusive := false
	overlapDetected := false
	freshGuards := 0

	for i := 0; i < cfg.numContenders; i++ {
		c := st.contenders[i]
		if cfg.roles[i].isExclusive() {
			g, phase := smcObservedGen(st.dir, i)
			if c.flags&smcFlagGuard != 0 || phase == smcPhaseHeld && c.heldMask[smcHeldSlotIdx(g)] != smcFullCapMask(cfg.capacity) {
				return "EXCLUSIVE_CLAIM", fmt.Sprintf("invalid exclusive claim (%s)", smcFormatState(st, cfg))
			}
		}
		if !c.criticalDomainNonEmpty() {
			continue
		}
		critCount++
		if st.fresh[i] != 0 && c.flags&smcFlagGuard != 0 {
			freshGuards++
		}
		r := cfg.roles[i]
		if r.isLegacy() {
			hasLegacy = true
			totalCritSlots += cfg.capacity
			continue
		}
		if r.isExclusive() {
			hasExclusive = true
			totalCritSlots += cfg.capacity
			continue
		}
		m := c.activeMask
		totalCritSlots += bits.OnesCount8(m)
		if (usedSlots & m) != 0 {
			overlapDetected = true
		}
		usedSlots |= m
	}

	if hasLegacy && critCount > 1 {
		return "LEGACY_EXCLUSION", fmt.Sprintf("legacy holder overlaps with another critical contender (%s)", smcFormatState(st, cfg))
	}
	if hasExclusive && critCount > 1 {
		return "EXCLUSIVE_EXCLUSION", fmt.Sprintf("exclusive holder overlaps with another critical contender (%s)", smcFormatState(st, cfg))
	}
	if overlapDetected {
		return "SLOT_OVERLAP", fmt.Sprintf("multiple critical contenders hold overlapping slot indices (%s)", smcFormatState(st, cfg))
	}
	if totalCritSlots > cfg.capacity {
		return "CAPACITY_EXCEEDED", fmt.Sprintf("active critical slots %d exceeds capacity %d (%s)", totalCritSlots, cfg.capacity, smcFormatState(st, cfg))
	}

	if freshGuards > 1 {
		return "GUARD_COOLDOWN", fmt.Sprintf("concurrent fresh guard admissions (%s)", smcFormatState(st, cfg))
	}

	// For negative controls targeting G2/G3 violations, let BFS continue past
	// the broken cleanup so it witnesses an actual slot overlap violation.
	enforceStructural := !cfg.violateG3SkipDrain && !cfg.violateG2PublishBeforeExit
	if enforceStructural {
		for i := 0; i < cfg.numContenders; i++ {
			c := st.contenders[i]
			if c.payloadActive() {
				if !smcHasHeldFile(st.dir, i) {
					return "MISSING_HELD_WHILE_CRITICAL", fmt.Sprintf("contender %d has active payload without held file (%s)", i, smcFormatState(st, cfg))
				}
				if smcHasDoneFile(st.dir, i) {
					return "DONE_WHILE_CRITICAL", fmt.Sprintf("contender %d has done file while payload active (%s)", i, smcFormatState(st, cfg))
				}
			}
			// G2 invariant: done may only exist once BOTH supervisor and payload are dead.
			if smcHasDoneFile(st.dir, i) && c.osDomainNonEmpty() {
				return "DONE_WHILE_DOMAIN_NONEMPTY", fmt.Sprintf("contender %d has done file while OS domain is non-empty (%s)", i, smcFormatState(st, cfg))
			}
			// G1 invariant: a live contender between PublishWaiting and ReleaseUnlinkHeld
			// must never observe a zero-file gap while its supervisor is alive.
			if c.ctrlAlive() && c.supAlive() && c.pc >= smcPCWait && c.pc <= smcPCInCritical {
				if (st.dir & smcProcAllBits(i)) == 0 {
					return "G1_ZERO_FILE_GAP", fmt.Sprintf("live contender %d has zero files in dir (%s)", i, smcFormatState(st, cfg))
				}
			}
		}
	}
	return "", ""
}

func smcReconstructWitness(queue []smcBFSNode, parentIdx int32, lastAction smcAction, lastState smcState, cfg smcConfig) []string {
	var steps []string
	steps = append(steps, fmt.Sprintf("  -> %s | %s", lastAction.String(), smcFormatState(lastState, cfg)))
	cur := parentIdx
	for cur >= 0 {
		n := queue[cur]
		steps = append(steps, fmt.Sprintf("  [%d] %s | %s", n.depth, n.action.String(), smcFormatState(n.state, cfg)))
		cur = n.parent
	}
	for l, r := 0, len(steps)-1; l < r; l, r = l+1, r-1 {
		steps[l], steps[r] = steps[r], steps[l]
	}
	return steps
}

func smcReconstructPathToNode(queue []smcBFSNode, idx int32, cfg smcConfig) []string {
	var steps []string
	cur := idx
	for cur >= 0 {
		n := queue[cur]
		steps = append(steps, fmt.Sprintf("  [%d] %s | %s", n.depth, n.action.String(), smcFormatState(n.state, cfg)))
		cur = n.parent
	}
	for l, r := 0, len(steps)-1; l < r; l, r = l+1, r-1 {
		steps[l], steps[r] = steps[r], steps[l]
	}
	return steps
}

func smcFormatState(st smcState, cfg smcConfig) string {
	var sb strings.Builder
	for i := 0; i < cfg.numContenders; i++ {
		if i > 0 {
			sb.WriteString(" ")
		}
		c := st.contenders[i]
		fmt.Fprintf(&sb, "P%d(%s)[pc=%s t=%d g=%d ctrl=%v sup=%v pay=%v act=0x%x]",
			i, cfg.roles[i].String(), smcPCName(c.pc), c.ticket, c.curGen,
			c.ctrlAlive(), c.supAlive(), c.payloadActive(), c.activeMask)
		if cfg.schedulers[i].drr || cfg.baseSlots > 0 {
			fmt.Fprintf(&sb, "{owner=%q drr=%v guard=%v fresh=%d pending=0x%x}", cfg.schedulers[i].owner,
				cfg.schedulers[i].drr, c.flags&smcFlagGuard != 0, st.fresh[i], c.pending)
		}
	}
	sb.WriteString(" dir={")
	first := true
	if st.dir&(uint64(1)<<smcForeignBit) != 0 {
		sb.WriteString("foreign:H")
		first = false
	}
	for i := 0; i < cfg.numContenders; i++ {
		for g := uint8(0); g <= smcSlotDone; g++ {
			if st.dir&smcFileBit(i, g) != 0 {
				if !first {
					sb.WriteByte(',')
				}
				first = false
				ph := smcSlotPhase(g)
				if ph == smcPhaseHeld {
					fmt.Fprintf(&sb, "P%d:g%d:H(0x%x)", i, g, st.contenders[i].heldMask[smcHeldSlotIdx(g)])
				} else {
					fmt.Fprintf(&sb, "P%d:g%d:%s", i, g, smcPhaseShort(ph))
				}
			}
		}
	}
	sb.WriteByte('}')
	if cfg.numFencers > 0 {
		sb.WriteString(" fencers=[")
		for f := 0; f < cfg.numFencers; f++ {
			if f > 0 {
				sb.WriteByte(',')
			}
			m, t := smcDecodeFencer(st.fencers[f])
			switch m {
			case smcFencerIdle:
				sb.WriteString("idle")
			case smcFencerProbedDead:
				fmt.Fprintf(&sb, "probed(P%d)", t)
			case smcFencerDrained:
				fmt.Fprintf(&sb, "drained(P%d)", t)
			}
		}
		sb.WriteByte(']')
	}
	return sb.String()
}

func smcPCName(pc uint8) string {
	switch pc {
	case smcPCInit:
		return "Init"
	case smcPCWait:
		return "Wait"
	case smcPCGuardEvaluated:
		return "GuardEvaluated"
	case smcPCExtraGate:
		return "ExtraGate"
	case smcPCRetry:
		return "Retry"
	case smcPCGatePublish:
		return "GatePub"
	case smcPCGateUnlinkOld:
		return "GateUnlink"
	case smcPCGateScanBegin:
		return "GateScanBegin"
	case smcPCGateScanning:
		return "GateScan"
	case smcPCWithdrawPublish:
		return "WithdrawPub"
	case smcPCWithdrawUnlinkOld:
		return "WithdrawUnlink"
	case smcPCNoGatePublishHeld:
		return "NoGatePub"
	case smcPCNoGateUnlinkOld:
		return "NoGateUnlink"
	case smcPCInCritical:
		return "Critical"
	case smcPCDrainAfterSupCrash:
		return "DrainAfterSupCrash"
	case smcPCReleasePublishDone:
		return "RelPubDone"
	case smcPCReleaseUnlinkHeld:
		return "RelUnlinkHeld"
	case smcPCReleaseUnlinkDone:
		return "RelUnlinkDone"
	case smcPCDone:
		return "Done"
	case smcPCCrashed:
		return "Crashed"
	default:
		return fmt.Sprintf("?%d", pc)
	}
}

func smcPhaseShort(p smcPhase) string {
	switch p {
	case smcPhaseWaiting:
		return "W"
	case smcPhaseHeld:
		return "H"
	case smcPhaseDone:
		return "D"
	default:
		return "-"
	}
}
