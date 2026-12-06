package wslock_test

import (
	"fmt"
	"strings"
	"testing"
)

// Standalone bounded exhaustive BFS model checker for the wslock R1~R7 + G1~G6
// lock protocol. It intentionally depends only on the Go standard library (no
// production wslock APIs) so protocol soundness can be verified independently.
//
// Explicit Semantic Assumptions (aligned with internal/wslock architecture):
//
//  1. Waiting supervisor vs. critical-payload mutual exclusion:
//     Per plan (R1 step 1 / R3 / R4), startDomain spawns a blocked waiting
//     supervisor inside the OS containment domain BEFORE any lock file is
//     published. Therefore, >1 OS containment domain is literally non-empty
//     while contenders are waiting (tracked by multiOSDomainWhileWaiting).
//     This model does NOT claim that blocked waiting supervisors cannot exist
//     or run bookkeeping; mutual exclusion is strictly checked over
//     critical-payload-capable/executing domains (payloadActive == true,
//     covering the moment the controller commits past the Held Gate and
//     releases the payload through any orphaned payload/descendants surviving
//     after supervisor death).
//
//  2. Controller outside domain; supervisor and orphan payload inside domain:
//     Each contender tracks three independent liveness bits:
//       - ctrlAlive:     controller outside the domain running the lock protocol
//       - supAlive:      supervisor inside the domain (probed by peers' Probe())
//       - payloadActive: critical payload / descendants inside the domain
//     On normal release (G2), the controller waits until BOTH supervisor and
//     payload are dead (!supAlive && !payloadActive, i.e., Domain.Empty())
//     before publishing done -> unlinking held -> unlinking done.
//     If the supervisor is killed mid-critical, supAlive becomes false while
//     payloadActive remains true (orphan payload). We model BOTH:
//       - supervisor+controller crash (peers must drain payloadActive via G3),
//       - supervisor crash while controller survives (controller and peer
//         fencers race to drain payloadActive and clean up).
//
//  3. Honest small-directory listing consistency (R2):
//     Every directory scan is split into ScanBegin and ScanEnd. Any file
//     continuously present across [ScanBegin, ScanEnd] remains in mustSee and
//     MUST be observed; any file published after ScanBegin or unlinked before
//     ScanEnd is in maySee \ mustSee and MAY OR MAY NOT be observed. Every
//     subset mustSee <= L <= maySee is explored.
//
//  4. G1~G4 & Concurrent Fencers:
//     - G1: publish generation n+1 before unlinking n (two coexisting files
//       per attempt are transiently visible to concurrent scanners and survive
//       mid-transition crashes).
//     - G2: owner proves domain empty (!supAlive && !payloadActive) -> publish
//       done -> unlink older held -> unlink done last.
//     - G3: peer probes dead supervisor (!supAlive) -> drains descendants
//       (payloadActive -> false) -> unlinks files one-by-one.
//     - G4: anyone may unlink foreign-boot or done files at any time.
//     - Two concurrent fencers can race to probe, drain, and unlink dead
//       attempts and can abort mid-cleanup.

const (
	mcMaxContenders = 3
	mcSlotsPerProc  = 6 // 0:W, 1:H, 2:W, 3:H, 4:W, 5:Done
	mcSlotDone      = 5
	mcForeignBit    = mcMaxContenders * mcSlotsPerProc
)

// Program counter states for a single contender's controller (outside domain).
const (
	pcInit uint8 = iota
	pcWait
	pcWaitScanning
	pcGatePublish
	pcGateUnlinkOld
	pcGateScanBegin
	pcGateScanning
	pcWithdrawPublish
	pcWithdrawUnlinkOld
	pcNoGatePublishHeld  // Used only when useHeldGate == false (Negative B).
	pcNoGateUnlinkOld    // Used only when useHeldGate == false (Negative B).
	pcInCritical         // Controller alive, supervisor alive, payloadActive == true.
	pcDrainAfterSupCrash // Supervisor died mid-critical while controller survived; must drain payloadActive before G2 done.
	pcReleasePublishDone // Domain proven empty (!supAlive && !payloadActive); publish done.
	pcReleaseUnlinkHeld  // Unlink older held file before done.
	pcReleaseUnlinkDone  // Unlink done last.
	pcDone
	pcCrashed
)

const (
	flagCtrlAlive     uint8 = 1 << 0
	flagSupAlive      uint8 = 1 << 1
	flagPayloadActive uint8 = 1 << 2
)

// Fencer state encoded in a uint8: (mode << 2) | target.
const (
	fencerIdle       uint8 = 0
	fencerProbedDead uint8 = 1
	fencerDrained    uint8 = 2
)

func encodeFencer(mode, target uint8) uint8 {
	if mode == fencerIdle {
		return 0
	}
	return (mode << 2) | (target & 0x3)
}

func decodeFencer(v uint8) (mode, target uint8) {
	if v == 0 {
		return fencerIdle, 0
	}
	return v >> 2, v & 0x3
}

type mcPhase uint8

const (
	phaseNone mcPhase = iota
	phaseWaiting
	phaseHeld
	phaseDone
)

func slotPhase(slot uint8) mcPhase {
	switch slot {
	case 0, 2, 4:
		return phaseWaiting
	case 1, 3:
		return phaseHeld
	case mcSlotDone:
		return phaseDone
	default:
		return phaseNone
	}
}

func fileBit(proc int, slot uint8) uint32 {
	return uint32(1) << (uint(proc)*mcSlotsPerProc + uint(slot))
}

func procAllBits(proc int) uint32 {
	return ((uint32(1) << mcSlotsPerProc) - 1) << (uint(proc) * mcSlotsPerProc)
}

type contenderState struct {
	pc      uint8
	ticket  uint8
	curGen  uint8
	flags   uint8
	mustSee uint32
	maySee  uint32
}

func (c contenderState) ctrlAlive() bool {
	return c.flags&flagCtrlAlive != 0
}

func (c contenderState) supAlive() bool {
	return c.flags&flagSupAlive != 0
}

func (c contenderState) payloadActive() bool {
	return c.flags&flagPayloadActive != 0
}

// osDomainNonEmpty is true whenever the OS containment domain has either its
// supervisor (even while blocked waiting before file publication) or any
// active/orphaned payload process.
func (c contenderState) osDomainNonEmpty() bool {
	return c.supAlive() || c.payloadActive()
}

// criticalDomainNonEmpty is the mutual-exclusion predicate: true whenever the
// domain is critical-payload capable or executing (including orphaned payload
// descendants surviving after supervisor death), excluding blocked waiting
// supervisor bookkeeping.
func (c contenderState) criticalDomainNonEmpty() bool {
	return c.payloadActive() || c.pc == pcInCritical
}

type modelState struct {
	dir        uint32
	contenders [mcMaxContenders]contenderState
	fencers    [2]uint8
}

// Compact zero-allocation action tag stored on each BFS node; only formatted
// into human-readable strings when reconstructing a counterexample witness.
type actionKind uint8

const (
	actInit actionKind = iota
	actPublishWaiting
	actWaitScanBegin
	actWaitScanWait
	actWaitScanToGate
	actWaitScanBypassGate
	actAdversarialWaitToGate
	actNoGatePublishHeld
	actNoGateEnterCritical
	actGatePublishHeld
	actGateUnlinkOld
	actGateScanBegin
	actGateCommit
	actGateWithdraw
	actGateWait
	actWithdrawPublishWaiting
	actWithdrawUnlinkHeld
	actDomainExit
	actSupKilledCtrlAlive
	actCtrlDrainOrphan
	actBadG2PublishDone
	actReleasePublishDone
	actReleaseUnlinkHeld
	actReleaseUnlinkDone
	actCrash
	actOrphanPayloadExit
	actG4ForeignUnlink
	actG4DoneUnlink
	actFencerProbeDead
	actFencerAbort
	actFencerAbortAfterDrain
	actFencerDrain
	actFencerBadG3SkipDrain
	actFencerUnlinkDead
)

type mcAction struct {
	kind  actionKind
	actor uint8
	arg1  uint8
	arg2  uint8
}

func (a mcAction) String() string {
	switch a.kind {
	case actInit:
		return "INIT"
	case actPublishWaiting:
		return fmt.Sprintf("P%d:PublishWaiting(t=%d,g=0)", a.actor, a.arg1)
	case actWaitScanBegin:
		return fmt.Sprintf("P%d:WaitScanBegin", a.actor)
	case actWaitScanWait:
		return fmt.Sprintf("P%d:WaitScanEnd(wait)", a.actor)
	case actWaitScanToGate:
		return fmt.Sprintf("P%d:WaitScanEnd(toGate)", a.actor)
	case actWaitScanBypassGate:
		return fmt.Sprintf("P%d:WaitScanEnd(bypassGate)", a.actor)
	case actAdversarialWaitToGate:
		return fmt.Sprintf("P%d:AdversarialWait->Gate", a.actor)
	case actNoGatePublishHeld:
		return fmt.Sprintf("P%d:NoGatePublishHeld(g=%d)", a.actor, a.arg1)
	case actNoGateEnterCritical:
		return fmt.Sprintf("P%d:NoGateEnterCritical", a.actor)
	case actGatePublishHeld:
		return fmt.Sprintf("P%d:GatePublishHeld(g=%d)", a.actor, a.arg1)
	case actGateUnlinkOld:
		return fmt.Sprintf("P%d:GateUnlinkOldWaiting(g=%d)", a.actor, a.arg1)
	case actGateScanBegin:
		return fmt.Sprintf("P%d:GateScanBegin", a.actor)
	case actGateCommit:
		return fmt.Sprintf("P%d:GateCommit->StartPayload", a.actor)
	case actGateWithdraw:
		return fmt.Sprintf("P%d:GateScanEnd(withdraw)", a.actor)
	case actGateWait:
		return fmt.Sprintf("P%d:GateScanEnd(waitAtGate)", a.actor)
	case actWithdrawPublishWaiting:
		return fmt.Sprintf("P%d:WithdrawPublishWaiting(g=%d)", a.actor, a.arg1)
	case actWithdrawUnlinkHeld:
		return fmt.Sprintf("P%d:WithdrawUnlinkHeld(g=%d)", a.actor, a.arg1)
	case actDomainExit:
		return fmt.Sprintf("P%d:DomainExit(sup+payloadDead)", a.actor)
	case actSupKilledCtrlAlive:
		return fmt.Sprintf("P%d:SupKilledCtrlAlive(orphanPayload=true)", a.actor)
	case actCtrlDrainOrphan:
		return fmt.Sprintf("P%d:CtrlDrainOrphan->DomainEmpty", a.actor)
	case actBadG2PublishDone:
		return fmt.Sprintf("P%d:BAD_G2_PublishDoneWhilePayloadActive", a.actor)
	case actReleasePublishDone:
		return fmt.Sprintf("P%d:ReleasePublishDone", a.actor)
	case actReleaseUnlinkHeld:
		return fmt.Sprintf("P%d:ReleaseUnlinkHeld(g=%d)", a.actor, a.arg1)
	case actReleaseUnlinkDone:
		return fmt.Sprintf("P%d:ReleaseUnlinkDone->Done", a.actor)
	case actCrash:
		return fmt.Sprintf("P%d:Crash(orphanPayload=%v)", a.actor, a.arg1 != 0)
	case actOrphanPayloadExit:
		return fmt.Sprintf("P%d:OrphanPayloadExit", a.actor)
	case actG4ForeignUnlink:
		return "G4:UnlinkForeignBoot"
	case actG4DoneUnlink:
		return fmt.Sprintf("G4:PeerUnlinkDone(P%d)", a.actor)
	case actFencerProbeDead:
		return fmt.Sprintf("F%d:ProbeDead(P%d)", a.actor, a.arg1)
	case actFencerAbort:
		return fmt.Sprintf("F%d:Abort(P%d)", a.actor, a.arg1)
	case actFencerAbortAfterDrain:
		return fmt.Sprintf("F%d:AbortAfterDrain(P%d)", a.actor, a.arg1)
	case actFencerDrain:
		return fmt.Sprintf("F%d:DrainDomain(P%d,hadPayload=%v)", a.actor, a.arg1, a.arg2 != 0)
	case actFencerBadG3SkipDrain:
		return fmt.Sprintf("F%d:BAD_G3_SkipDrain(P%d,payloadActive=%v)", a.actor, a.arg1, a.arg2 != 0)
	case actFencerUnlinkDead:
		return fmt.Sprintf("F%d:UnlinkDead(P%d,g=%d)", a.actor, a.arg1, a.arg2)
	default:
		return fmt.Sprintf("act(%d)", a.kind)
	}
}

type modelConfig struct {
	name                       string
	numContenders              int
	numFencers                 int
	includeForeignBoot         bool
	lossyTicketScan            bool
	canonicalTicketOrder       bool // Exact S_N symmetry under lossyTicketScan: fix ticket=1 so P0<P1<P2 represents all N! strict (ticket,uuid) orders across all N! arrival orders.
	useHeldGate                bool
	adversarialWaitBypass      bool // Strict over-approximation: contender in pcWait may jump straight to Held Gate without WaitScan.
	bypassSuspectedWaiter      bool
	bypassSuspectedAliveHolder bool
	violateG3SkipDrain         bool
	violateG2PublishBeforeExit bool
	violateListingConsistency  bool
	allowCrashes               bool
	allowG4DoneUnlink          bool
	maxStates                  int // 0 means default safety cap (5_000_000)
}

type bfsNode struct {
	state  modelState
	parent int32
	action mcAction
	depth  uint16
}

type modelStats struct {
	states                    int
	transitions               int
	maxDepth                  int
	criticalEntries           int
	withdrawals               int
	crashes                   int
	crashesWithSurvivingChild int
	supCrashWhileCtrlAlive    int
	fencerDrains              int
	concurrentFencerStates    int
	g1OverlapStates           int
	g4ForeignUnlinks          int
	g4DoneUnlinks             int
	nonAtomicScanSplits       int
	bypassedWaiterAlreadyHeld int
	multiOSDomainWhileWaiting int
	genCapHits                int
	stateCapHit               bool
	violationKind             string
	violationDetail           string
	witness                   []string
}

func (s modelStats) summary() string {
	return fmt.Sprintf(
		"states=%d transitions=%d maxDepth=%d critEntries=%d withdrawals=%d crashes=%d crashOrphanPayload=%d supCrashCtrlAlive=%d fencerDrains=%d concurrentFencers=%d g1Overlaps=%d g4Foreign=%d g4Done=%d nonAtomicSplits=%d bypassedAlreadyHeld=%d multiOSDomainWaiting=%d genCapHits=%d stateCapHit=%v",
		s.states, s.transitions, s.maxDepth, s.criticalEntries, s.withdrawals,
		s.crashes, s.crashesWithSurvivingChild, s.supCrashWhileCtrlAlive,
		s.fencerDrains, s.concurrentFencerStates, s.g1OverlapStates,
		s.g4ForeignUnlinks, s.g4DoneUnlinks, s.nonAtomicScanSplits,
		s.bypassedWaiterAlreadyHeld, s.multiOSDomainWhileWaiting,
		s.genCapHits, s.stateCapHit,
	)
}

func initialState(cfg modelConfig) modelState {
	var st modelState
	if cfg.includeForeignBoot {
		st.dir |= uint32(1) << mcForeignBit
	}
	for i := 0; i < cfg.numContenders; i++ {
		// Per plan (R1 step 1), startDomain creates the waiting supervisor
		// inside the OS containment domain BEFORE any file is published.
		st.contenders[i] = contenderState{
			pc:    pcInit,
			flags: flagCtrlAlive | flagSupAlive,
		}
	}
	return st
}

// publishBit adds bit b to dir and to every active scanner's maySee (NOT mustSee,
// because b did not exist at ScanBegin).
func publishBit(st *modelState, n int, b uint32) {
	st.dir |= b
	for i := 0; i < n; i++ {
		if st.contenders[i].pc == pcWaitScanning || st.contenders[i].pc == pcGateScanning {
			st.contenders[i].maySee |= b
		}
	}
}

// unlinkBit removes bit b from dir and from every active scanner's mustSee
// (leaving b in maySee if it was already there, since it existed during the scan).
func unlinkBit(st *modelState, n int, b uint32) {
	st.dir &^= b
	for i := 0; i < n; i++ {
		if st.contenders[i].pc == pcWaitScanning || st.contenders[i].pc == pcGateScanning {
			st.contenders[i].mustSee &^= b
		}
	}
}

// canonicalize applies exact bisimulation-preserving normalizations:
//  1. Resets fencers whose target no longer has any files in dir.
//  2. Sorts the two identical fencers canonically.
//  3. Clears scan masks when not scanning and normalizes terminal contenders
//     with no remaining files or domain processes.
//  4. Drops unlinked lower-generation bits from maySee when a same-phase
//     higher-generation bit (g+2) is already in maySee (exact equivalence of
//     observable phase sets under mustSee <= L <= maySee, since unlinked bits
//     are never in mustSee).
//  5. Shifts generations {2->0, 3->1, 4->2} down by 2 whenever slots {0, 1}
//     are absent from dir and all active scanners. Together with (4), this
//     makes unbounded withdrawals strictly finite with genCapHits == 0 even
//     while another contender is frozen mid-scan.
func canonicalize(st *modelState, cfg modelConfig) {
	n := cfg.numContenders

	for f := 0; f < cfg.numFencers; f++ {
		mode, tgt := decodeFencer(st.fencers[f])
		if mode != fencerIdle && (st.dir&procAllBits(int(tgt))) == 0 {
			st.fencers[f] = 0
		}
	}
	if cfg.numFencers == 2 && st.fencers[0] > st.fencers[1] {
		st.fencers[0], st.fencers[1] = st.fencers[1], st.fencers[0]
	}

	for i := 0; i < n; i++ {
		c := &st.contenders[i]
		if c.pc != pcWaitScanning && c.pc != pcGateScanning {
			c.mustSee = 0
			c.maySee = 0
		}
	}

	// Step 4: Drop redundant unlinked lower-gen bits from maySee when g+2
	// (same phase) is already present in that scanner's maySee.
	for i := 0; i < n; i++ {
		for g := uint8(0); g <= 2; g++ {
			loBit := fileBit(i, g)
			if st.dir&loBit != 0 {
				continue
			}
			hiBit := fileBit(i, g+2)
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
		if (c.pc == pcDone || (c.pc == pcCrashed && !c.osDomainNonEmpty())) && (allRef&procAllBits(i)) == 0 {
			c.ticket = 0
			c.curGen = 0
			continue
		}
		// Step 5: Shift {2->0, 3->1, 4->2} whenever slots {0, 1} are completely unreferenced.
		lowPair := fileBit(i, 0) | fileBit(i, 1)
		highSlots := fileBit(i, 2) | fileBit(i, 3) | fileBit(i, 4)
		for (allRef&lowPair) == 0 && ((allRef&highSlots) != 0 || c.curGen >= 2) {
			shiftMask := func(m *uint32) {
				b2 := (*m & fileBit(i, 2)) != 0
				b3 := (*m & fileBit(i, 3)) != 0
				b4 := (*m & fileBit(i, 4)) != 0
				*m &^= highSlots
				if b2 {
					*m |= fileBit(i, 0)
				}
				if b3 {
					*m |= fileBit(i, 1)
				}
				if b4 {
					*m |= fileBit(i, 2)
				}
			}
			shiftMask(&st.dir)
			for j := 0; j < n; j++ {
				shiftMask(&st.contenders[j].mustSee)
				shiftMask(&st.contenders[j].maySee)
			}
			shiftMask(&allRef)
			if c.curGen >= 2 {
				c.curGen -= 2
			}
		}
	}
}

// observedPhase returns the highest-generation phase visible for proc in listing L.
func observedPhase(listing uint32, proc int) mcPhase {
	for g := int(mcSlotDone); g >= 0; g-- {
		if listing&fileBit(proc, uint8(g)) != 0 {
			return slotPhase(uint8(g))
		}
	}
	return phaseNone
}

func hasHeldFile(dir uint32, proc int) bool {
	return dir&(fileBit(proc, 1)|fileBit(proc, 3)) != 0
}

func hasDoneFile(dir uint32, proc int) bool {
	return dir&fileBit(proc, mcSlotDone) != 0
}

func ticketLess(tA uint8, idA int, tB uint8, idB int) bool {
	if tA != tB {
		return tA < tB
	}
	return idA < idB
}

func countBits(v uint32) int {
	n := 0
	for v != 0 {
		v &= v - 1
		n++
	}
	return n
}

// checkStateInvariants checks mutual exclusion over critical-payload domains
// and (for positive configs) G1/G2/G3 structural invariants on every state.
func checkStateInvariants(st modelState, cfg modelConfig) (kind, detail string) {
	critCount := 0
	for i := 0; i < cfg.numContenders; i++ {
		if st.contenders[i].criticalDomainNonEmpty() {
			critCount++
		}
	}
	if critCount > 1 {
		critProcs := make([]int, 0, critCount)
		for i := 0; i < cfg.numContenders; i++ {
			if st.contenders[i].criticalDomainNonEmpty() {
				critProcs = append(critProcs, i)
			}
		}
		return "MUTUAL_EXCLUSION", fmt.Sprintf("multiple critical-payload domains executing simultaneously: contenders %v (%s)", critProcs, formatState(st, cfg))
	}

	// For negative controls targeting G2/G3 violations, let BFS continue past
	// the broken cleanup so it witnesses an actual mutual exclusion overlap.
	enforceStructural := !cfg.violateG3SkipDrain && !cfg.violateG2PublishBeforeExit
	if enforceStructural {
		for i := 0; i < cfg.numContenders; i++ {
			c := st.contenders[i]
			if c.payloadActive() {
				if !hasHeldFile(st.dir, i) {
					return "MISSING_HELD_WHILE_CRITICAL", fmt.Sprintf("contender %d has active payload without held file (%s)", i, formatState(st, cfg))
				}
				if hasDoneFile(st.dir, i) {
					return "DONE_WHILE_CRITICAL", fmt.Sprintf("contender %d has done file while payload active (%s)", i, formatState(st, cfg))
				}
			}
			// G2 invariant: done may only exist once BOTH supervisor and payload are dead.
			if hasDoneFile(st.dir, i) && c.osDomainNonEmpty() {
				return "DONE_WHILE_DOMAIN_NONEMPTY", fmt.Sprintf("contender %d has done file while OS domain is non-empty (%s)", i, formatState(st, cfg))
			}
			// G1 invariant: an active contender between PublishWaiting and ReleaseUnlinkHeld
			// must never observe a zero-file gap while its supervisor is alive.
			if c.ctrlAlive() && c.supAlive() && c.pc >= pcWait && c.pc <= pcInCritical {
				if (st.dir & procAllBits(i)) == 0 {
					return "G1_ZERO_FILE_GAP", fmt.Sprintf("live contender %d has zero files in dir (%s)", i, formatState(st, cfg))
				}
			}
		}
	}
	return "", ""
}

func runModelCheck(cfg modelConfig) modelStats {
	maxStates := cfg.maxStates
	if maxStates <= 0 {
		maxStates = 5_000_000
	}

	start := initialState(cfg)
	canonicalize(&start, cfg)

	visited := make(map[modelState]int32, 4096)
	queue := make([]bfsNode, 0, 4096)
	visited[start] = 0
	queue = append(queue, bfsNode{state: start, parent: -1, action: mcAction{kind: actInit}, depth: 0})

	var stats modelStats
	stats.states = 1

	enqueue := func(parentIdx int32, depth uint16, next modelState, act mcAction) bool {
		canonicalize(&next, cfg)
		stats.transitions++

		if kind, detail := checkStateInvariants(next, cfg); kind != "" {
			stats.violationKind = kind
			stats.violationDetail = detail
			stats.witness = reconstructWitness(queue, parentIdx, act, next, cfg)
			return false
		}

		if _, exists := visited[next]; exists {
			return true
		}
		if len(queue) >= maxStates {
			stats.stateCapHit = true
			return false
		}
		idx := int32(len(queue))
		visited[next] = idx
		queue = append(queue, bfsNode{
			state:  next,
			parent: parentIdx,
			action: act,
			depth:  depth + 1,
		})
		stats.states++
		if int(depth+1) > stats.maxDepth {
			stats.maxDepth = int(depth + 1)
		}
		return true
	}

	for head := 0; head < len(queue); head++ {
		node := queue[head]
		st := node.state
		parentIdx := int32(head)
		depth := node.depth
		n := cfg.numContenders

		// Coverage: >1 OS domain literally non-empty while waiting, and G1 two-file overlap.
		waitingOSDomains := 0
		hasG1Overlap := false
		for i := 0; i < n; i++ {
			c := st.contenders[i]
			if c.osDomainNonEmpty() && !c.criticalDomainNonEmpty() && c.pc != pcInit {
				waitingOSDomains++
			}
			if countBits(st.dir&procAllBits(i)) >= 2 {
				hasG1Overlap = true
			}
		}
		if waitingOSDomains > 1 {
			stats.multiOSDomainWhileWaiting++
		}
		if hasG1Overlap {
			stats.g1OverlapStates++
		}

		// Coverage: concurrent fencers simultaneously active.
		if cfg.numFencers == 2 {
			m0, _ := decodeFencer(st.fencers[0])
			m1, _ := decodeFencer(st.fencers[1])
			if m0 != fencerIdle && m1 != fencerIdle {
				stats.concurrentFencerStates++
			}
		}

		// 1. Contender protocol transitions.
		for i := 0; i < n; i++ {
			c := st.contenders[i]

			// Orphaned payload after supervisor death can also exit voluntarily.
			if c.pc == pcCrashed && c.payloadActive() {
				next := st
				next.contenders[i].flags &^= flagPayloadActive
				if !enqueue(parentIdx, depth, next, mcAction{kind: actOrphanPayloadExit, actor: uint8(i)}) {
					return stats
				}
				continue
			}

			if !c.ctrlAlive() || c.pc == pcDone {
				continue
			}

			// Crash possible at every live step after contender has published a file.
			if cfg.allowCrashes && c.pc != pcInit {
				next := st
				next.contenders[i].flags &^= (flagCtrlAlive | flagSupAlive)
				next.contenders[i].pc = pcCrashed
				next.contenders[i].mustSee = 0
				next.contenders[i].maySee = 0
				// flagPayloadActive is preserved: orphaned payload survives after crash.
				stats.crashes++
				hasOrphan := uint8(0)
				if next.contenders[i].payloadActive() {
					stats.crashesWithSurvivingChild++
					hasOrphan = 1
				}
				if !enqueue(parentIdx, depth, next, mcAction{kind: actCrash, actor: uint8(i), arg1: hasOrphan}) {
					return stats
				}
			}

			switch c.pc {
			case pcInit:
				minT, maxChoice := uint8(1), uint8(1)
				if !cfg.canonicalTicketOrder {
					maxT := uint8(0)
					if st.dir&(uint32(1)<<mcForeignBit) != 0 {
						maxT = 1
					}
					for j := 0; j < n; j++ {
						if (st.dir&procAllBits(j)) != 0 && st.contenders[j].ticket > maxT {
							maxT = st.contenders[j].ticket
						}
					}
					maxChoice = maxT + 1
					if cfg.lossyTicketScan {
						// Lossy ticket scan may miss any subset of existing files,
						// yielding any ticket in [1 .. maxT+1].
						minT = 1
					} else {
						minT = maxChoice
					}
				}
				for t := minT; t <= maxChoice; t++ {
					next := st
					next.contenders[i].ticket = t
					next.contenders[i].curGen = 0
					next.contenders[i].pc = pcWait
					publishBit(&next, n, fileBit(i, 0))
					if !enqueue(parentIdx, depth, next, mcAction{kind: actPublishWaiting, actor: uint8(i), arg1: t}) {
						return stats
					}
				}

			case pcWait:
				if cfg.adversarialWaitBypass && cfg.useHeldGate {
					// Strict over-approximation of any WaitScan / waiter suspicion:
					// contender can attempt the Held Gate from pcWait at any time.
					next := st
					next.contenders[i].pc = pcGatePublish
					for j := 0; j < n; j++ {
						if j != i && ticketLess(st.contenders[j].ticket, j, c.ticket, i) && hasHeldFile(st.dir, j) {
							stats.bypassedWaiterAlreadyHeld++
							break
						}
					}
					if !enqueue(parentIdx, depth, next, mcAction{kind: actAdversarialWaitToGate, actor: uint8(i)}) {
						return stats
					}
				} else {
					next := st
					next.contenders[i].pc = pcWaitScanning
					next.contenders[i].mustSee = st.dir
					next.contenders[i].maySee = st.dir
					if !enqueue(parentIdx, depth, next, mcAction{kind: actWaitScanBegin, actor: uint8(i)}) {
						return stats
					}
				}

			case pcWaitScanning:
				must := c.mustSee
				diff := c.maySee &^ must
				var canProceed, canStay, bypassedHeldObserved bool
				for sub := diff; ; sub = (sub - 1) & diff {
					listing := must | sub
					blockedByHeld := false
					blockedByWaiter := false
					bypassedHeldThisListing := false

					for j := 0; j < n; j++ {
						if j == i {
							continue
						}
						ph := observedPhase(listing, j)
						switch ph {
						case phaseHeld:
							if cfg.bypassSuspectedAliveHolder && st.contenders[j].supAlive() {
								// Negative Control D: suspected alive holder may be bypassed OR respected.
								canStay = true
							} else {
								blockedByHeld = true
							}
						case phaseWaiting:
							if ticketLess(st.contenders[j].ticket, j, c.ticket, i) {
								blockedByWaiter = true
								if cfg.bypassSuspectedWaiter && hasHeldFile(st.dir, j) {
									bypassedHeldThisListing = true
								}
							}
						}
					}

					if blockedByHeld {
						canStay = true
					} else if blockedByWaiter {
						canStay = true
						if cfg.bypassSuspectedWaiter {
							canProceed = true
							if bypassedHeldThisListing {
								bypassedHeldObserved = true
							}
						}
					} else {
						canProceed = true
					}

					if sub == 0 {
						break
					}
				}

				if diff != 0 && canProceed && canStay {
					stats.nonAtomicScanSplits++
				}
				if bypassedHeldObserved {
					stats.bypassedWaiterAlreadyHeld++
				}

				if canStay {
					next := st
					next.contenders[i].pc = pcWait
					next.contenders[i].mustSee = 0
					next.contenders[i].maySee = 0
					if !enqueue(parentIdx, depth, next, mcAction{kind: actWaitScanWait, actor: uint8(i)}) {
						return stats
					}
				}
				if canProceed {
					next := st
					next.contenders[i].mustSee = 0
					next.contenders[i].maySee = 0
					if cfg.useHeldGate {
						next.contenders[i].pc = pcGatePublish
						if !enqueue(parentIdx, depth, next, mcAction{kind: actWaitScanToGate, actor: uint8(i)}) {
							return stats
						}
					} else {
						next.contenders[i].pc = pcNoGatePublishHeld
						if !enqueue(parentIdx, depth, next, mcAction{kind: actWaitScanBypassGate, actor: uint8(i)}) {
							return stats
						}
					}
				}

			case pcNoGatePublishHeld:
				// Negative Control B: publishes held and enters critical without Held Gate scan.
				next := st
				newGen := c.curGen + 1
				next.contenders[i].curGen = newGen
				next.contenders[i].pc = pcNoGateUnlinkOld
				publishBit(&next, n, fileBit(i, newGen))
				if !enqueue(parentIdx, depth, next, mcAction{kind: actNoGatePublishHeld, actor: uint8(i), arg1: newGen}) {
					return stats
				}

			case pcNoGateUnlinkOld:
				next := st
				unlinkBit(&next, n, fileBit(i, c.curGen-1))
				next.contenders[i].pc = pcInCritical
				next.contenders[i].flags |= flagPayloadActive
				stats.criticalEntries++
				if !enqueue(parentIdx, depth, next, mcAction{kind: actNoGateEnterCritical, actor: uint8(i)}) {
					return stats
				}

			case pcGatePublish:
				// G1: publish (curGen+1, held) BEFORE unlinking (curGen, waiting).
				if c.curGen+1 >= mcSlotDone {
					stats.genCapHits++
					continue
				}
				next := st
				newGen := c.curGen + 1
				next.contenders[i].curGen = newGen
				next.contenders[i].pc = pcGateUnlinkOld
				publishBit(&next, n, fileBit(i, newGen))
				if !enqueue(parentIdx, depth, next, mcAction{kind: actGatePublishHeld, actor: uint8(i), arg1: newGen}) {
					return stats
				}

			case pcGateUnlinkOld:
				next := st
				unlinkBit(&next, n, fileBit(i, c.curGen-1))
				next.contenders[i].pc = pcGateScanBegin
				if !enqueue(parentIdx, depth, next, mcAction{kind: actGateUnlinkOld, actor: uint8(i), arg1: c.curGen - 1}) {
					return stats
				}

			case pcGateScanBegin:
				next := st
				next.contenders[i].pc = pcGateScanning
				next.contenders[i].mustSee = st.dir
				next.contenders[i].maySee = st.dir
				if !enqueue(parentIdx, depth, next, mcAction{kind: actGateScanBegin, actor: uint8(i)}) {
					return stats
				}

			case pcGateScanning:
				must := c.mustSee
				if cfg.violateListingConsistency {
					// Negative Control G: dishonest gate listing may omit stable entries.
					must = 0
				}
				diff := c.maySee &^ must
				var canCommit, canWithdraw, canWait bool

				for sub := diff; ; sub = (sub - 1) & diff {
					listing := must | sub
					sawSmallerHeld := false
					sawLargerHeld := false
					sawBypassableAliveHeld := false

					for j := 0; j < n; j++ {
						if j == i {
							continue
						}
						if observedPhase(listing, j) == phaseHeld {
							if cfg.bypassSuspectedAliveHolder && st.contenders[j].supAlive() {
								sawBypassableAliveHeld = true
								continue
							}
							if ticketLess(st.contenders[j].ticket, j, c.ticket, i) {
								sawSmallerHeld = true
							} else {
								sawLargerHeld = true
							}
						}
					}

					if sawSmallerHeld {
						canWithdraw = true
					} else if sawLargerHeld {
						canWait = true
					} else {
						canCommit = true
						if sawBypassableAliveHeld {
							canWait = true
						}
					}

					if sub == 0 {
						break
					}
				}

				outcomes := 0
				if canCommit {
					outcomes++
				}
				if canWithdraw {
					outcomes++
				}
				if canWait {
					outcomes++
				}
				if diff != 0 && outcomes > 1 {
					stats.nonAtomicScanSplits++
				}

				if canCommit {
					next := st
					next.contenders[i].mustSee = 0
					next.contenders[i].maySee = 0
					next.contenders[i].pc = pcInCritical
					next.contenders[i].flags |= flagPayloadActive
					stats.criticalEntries++
					if !enqueue(parentIdx, depth, next, mcAction{kind: actGateCommit, actor: uint8(i)}) {
						return stats
					}
				}
				if canWithdraw {
					next := st
					next.contenders[i].mustSee = 0
					next.contenders[i].maySee = 0
					next.contenders[i].pc = pcWithdrawPublish
					stats.withdrawals++
					if !enqueue(parentIdx, depth, next, mcAction{kind: actGateWithdraw, actor: uint8(i)}) {
						return stats
					}
				}
				if canWait {
					next := st
					next.contenders[i].mustSee = 0
					next.contenders[i].maySee = 0
					next.contenders[i].pc = pcGateScanBegin
					if !enqueue(parentIdx, depth, next, mcAction{kind: actGateWait, actor: uint8(i)}) {
						return stats
					}
				}

			case pcWithdrawPublish:
				// G1: publish (curGen+1, waiting) BEFORE unlinking (curGen, held).
				if c.curGen+1 >= mcSlotDone {
					stats.genCapHits++
					continue
				}
				next := st
				newGen := c.curGen + 1
				next.contenders[i].curGen = newGen
				next.contenders[i].pc = pcWithdrawUnlinkOld
				publishBit(&next, n, fileBit(i, newGen))
				if !enqueue(parentIdx, depth, next, mcAction{kind: actWithdrawPublishWaiting, actor: uint8(i), arg1: newGen}) {
					return stats
				}

			case pcWithdrawUnlinkOld:
				next := st
				unlinkBit(&next, n, fileBit(i, c.curGen-1))
				next.contenders[i].pc = pcWait
				if !enqueue(parentIdx, depth, next, mcAction{kind: actWithdrawUnlinkHeld, actor: uint8(i), arg1: c.curGen - 1}) {
					return stats
				}

			case pcInCritical:
				// Normal G2 path: BOTH supervisor and payload exit cleanly so
				// Domain.Empty() holds before controller (outside domain) publishes done.
				next := st
				next.contenders[i].flags &^= (flagSupAlive | flagPayloadActive)
				next.contenders[i].pc = pcReleasePublishDone
				if !enqueue(parentIdx, depth, next, mcAction{kind: actDomainExit, actor: uint8(i)}) {
					return stats
				}

				// Supervisor SIGKILLed mid-critical while controller stays alive
				// and orphan payload survives: controller must drain before done,
				// racing directly with peer fencers that now see Probe() == Dead.
				if cfg.allowCrashes {
					supDead := st
					supDead.contenders[i].flags &^= flagSupAlive
					supDead.contenders[i].pc = pcDrainAfterSupCrash
					stats.supCrashWhileCtrlAlive++
					if !enqueue(parentIdx, depth, supDead, mcAction{kind: actSupKilledCtrlAlive, actor: uint8(i)}) {
						return stats
					}
				}

				// Negative Control F: violate G2 by publishing done while domain still active.
				if cfg.violateG2PublishBeforeExit {
					bad := st
					bad.contenders[i].pc = pcReleaseUnlinkHeld
					publishBit(&bad, n, fileBit(i, mcSlotDone))
					if !enqueue(parentIdx, depth, bad, mcAction{kind: actBadG2PublishDone, actor: uint8(i)}) {
						return stats
					}
				}

			case pcDrainAfterSupCrash:
				// Live controller drains surviving orphan payload (or observes
				// a peer fencer already drained it) before proceeding to G2 done.
				next := st
				next.contenders[i].flags &^= flagPayloadActive
				next.contenders[i].pc = pcReleasePublishDone
				if !enqueue(parentIdx, depth, next, mcAction{kind: actCtrlDrainOrphan, actor: uint8(i)}) {
					return stats
				}

			case pcReleasePublishDone:
				// G2 step 2: controller outside domain publishes done AFTER
				// supervisor+payload are all dead.
				next := st
				next.contenders[i].pc = pcReleaseUnlinkHeld
				publishBit(&next, n, fileBit(i, mcSlotDone))
				if !enqueue(parentIdx, depth, next, mcAction{kind: actReleasePublishDone, actor: uint8(i)}) {
					return stats
				}

			case pcReleaseUnlinkHeld:
				// G2 step 3: unlink older held file before unlinking done.
				next := st
				unlinkBit(&next, n, fileBit(i, c.curGen))
				next.contenders[i].pc = pcReleaseUnlinkDone
				if !enqueue(parentIdx, depth, next, mcAction{kind: actReleaseUnlinkHeld, actor: uint8(i), arg1: c.curGen}) {
					return stats
				}

			case pcReleaseUnlinkDone:
				// G2 step 4: unlink done last.
				next := st
				unlinkBit(&next, n, fileBit(i, mcSlotDone))
				next.contenders[i].pc = pcDone
				if !enqueue(parentIdx, depth, next, mcAction{kind: actReleaseUnlinkDone, actor: uint8(i)}) {
					return stats
				}
			}
		}

		// 2. G4 cleanup transitions (anyone may unlink foreign-boot or done files).
		if st.dir&(uint32(1)<<mcForeignBit) != 0 {
			next := st
			unlinkBit(&next, n, uint32(1)<<mcForeignBit)
			stats.g4ForeignUnlinks++
			if !enqueue(parentIdx, depth, next, mcAction{kind: actG4ForeignUnlink}) {
				return stats
			}
		}
		if cfg.allowG4DoneUnlink {
			for i := 0; i < n; i++ {
				if st.dir&fileBit(i, mcSlotDone) != 0 {
					next := st
					unlinkBit(&next, n, fileBit(i, mcSlotDone))
					stats.g4DoneUnlinks++
					if !enqueue(parentIdx, depth, next, mcAction{kind: actG4DoneUnlink, actor: uint8(i)}) {
						return stats
					}
				}
			}
		}

		// 3. Concurrent fencer transitions (G3: probe dead supervisor -> drain descendants -> unlink).
		for f := 0; f < cfg.numFencers; f++ {
			if f == 1 && st.fencers[1] == st.fencers[0] {
				continue
			}
			mode, tgt := decodeFencer(st.fencers[f])
			switch mode {
			case fencerIdle:
				// Probe any attempt whose supervisor is dead (!supAlive) and still has files.
				for target := 0; target < n; target++ {
					if st.contenders[target].supAlive() {
						continue
					}
					if (st.dir & procAllBits(target)) == 0 {
						continue
					}
					next := st
					next.fencers[f] = encodeFencer(fencerProbedDead, uint8(target))
					if !enqueue(parentIdx, depth, next, mcAction{kind: actFencerProbeDead, actor: uint8(f), arg1: uint8(target)}) {
						return stats
					}
				}

			case fencerProbedDead:
				tIdx := int(tgt)
				if cfg.allowCrashes {
					abort := st
					abort.fencers[f] = 0
					if !enqueue(parentIdx, depth, abort, mcAction{kind: actFencerAbort, actor: uint8(f), arg1: tgt}) {
						return stats
					}
				}

				if cfg.violateG3SkipDrain {
					// Negative Control E: skip draining orphan payload and authorize unlink immediately.
					bad := st
					bad.fencers[f] = encodeFencer(fencerDrained, tgt)
					hadPayload := uint8(0)
					if st.contenders[tIdx].payloadActive() {
						hadPayload = 1
					}
					if !enqueue(parentIdx, depth, bad, mcAction{kind: actFencerBadG3SkipDrain, actor: uint8(f), arg1: tgt, arg2: hadPayload}) {
						return stats
					}
				} else {
					// Honest G3: terminate & drain containment domain until payloadActive == false.
					next := st
					hadPayload := uint8(0)
					if next.contenders[tIdx].payloadActive() {
						stats.fencerDrains++
						hadPayload = 1
					}
					next.contenders[tIdx].flags &^= flagPayloadActive
					next.fencers[f] = encodeFencer(fencerDrained, tgt)
					if !enqueue(parentIdx, depth, next, mcAction{kind: actFencerDrain, actor: uint8(f), arg1: tgt, arg2: hadPayload}) {
						return stats
					}
				}

			case fencerDrained:
				tIdx := int(tgt)
				if cfg.allowCrashes {
					abort := st
					abort.fencers[f] = 0
					if !enqueue(parentIdx, depth, abort, mcAction{kind: actFencerAbortAfterDrain, actor: uint8(f), arg1: tgt}) {
						return stats
					}
				}
				// Unlink one file of target per step so concurrent fencers / scanners interleave.
				for g := uint8(0); g <= mcSlotDone; g++ {
					b := fileBit(tIdx, g)
					if st.dir&b == 0 {
						continue
					}
					next := st
					unlinkBit(&next, n, b)
					if (next.dir & procAllBits(tIdx)) == 0 {
						next.fencers[f] = 0
					}
					if !enqueue(parentIdx, depth, next, mcAction{kind: actFencerUnlinkDead, actor: uint8(f), arg1: tgt, arg2: g}) {
						return stats
					}
				}
			}
		}
	}

	return stats
}

func reconstructWitness(queue []bfsNode, parentIdx int32, lastAction mcAction, lastState modelState, cfg modelConfig) []string {
	var steps []string
	steps = append(steps, fmt.Sprintf("  -> %s | %s", lastAction.String(), formatState(lastState, cfg)))
	cur := parentIdx
	for cur >= 0 {
		n := queue[cur]
		steps = append(steps, fmt.Sprintf("  [%d] %s | %s", n.depth, n.action.String(), formatState(n.state, cfg)))
		cur = n.parent
	}
	for l, r := 0, len(steps)-1; l < r; l, r = l+1, r-1 {
		steps[l], steps[r] = steps[r], steps[l]
	}
	return steps
}

func formatState(st modelState, cfg modelConfig) string {
	var sb strings.Builder
	for i := 0; i < cfg.numContenders; i++ {
		if i > 0 {
			sb.WriteString(" ")
		}
		c := st.contenders[i]
		fmt.Fprintf(&sb, "P%d[pc=%s t=%d g=%d ctrl=%v sup=%v payload=%v]", i, pcName(c.pc), c.ticket, c.curGen, c.ctrlAlive(), c.supAlive(), c.payloadActive())
	}
	sb.WriteString(" dir={")
	first := true
	if st.dir&(uint32(1)<<mcForeignBit) != 0 {
		sb.WriteString("foreign:H")
		first = false
	}
	for i := 0; i < cfg.numContenders; i++ {
		for g := uint8(0); g <= mcSlotDone; g++ {
			if st.dir&fileBit(i, g) != 0 {
				if !first {
					sb.WriteByte(',')
				}
				first = false
				fmt.Fprintf(&sb, "P%d:g%d:%s", i, g, phaseShort(slotPhase(g)))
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
			m, t := decodeFencer(st.fencers[f])
			switch m {
			case fencerIdle:
				sb.WriteString("idle")
			case fencerProbedDead:
				fmt.Fprintf(&sb, "probed(P%d)", t)
			case fencerDrained:
				fmt.Fprintf(&sb, "drained(P%d)", t)
			}
		}
		sb.WriteByte(']')
	}
	return sb.String()
}

func pcName(pc uint8) string {
	switch pc {
	case pcInit:
		return "Init"
	case pcWait:
		return "Wait"
	case pcWaitScanning:
		return "WaitScan"
	case pcGatePublish:
		return "GatePub"
	case pcGateUnlinkOld:
		return "GateUnlink"
	case pcGateScanBegin:
		return "GateScanBegin"
	case pcGateScanning:
		return "GateScan"
	case pcWithdrawPublish:
		return "WithdrawPub"
	case pcWithdrawUnlinkOld:
		return "WithdrawUnlink"
	case pcNoGatePublishHeld:
		return "NoGatePub"
	case pcNoGateUnlinkOld:
		return "NoGateUnlink"
	case pcInCritical:
		return "Critical"
	case pcDrainAfterSupCrash:
		return "DrainAfterSupCrash"
	case pcReleasePublishDone:
		return "RelPubDone"
	case pcReleaseUnlinkHeld:
		return "RelUnlinkHeld"
	case pcReleaseUnlinkDone:
		return "RelUnlinkDone"
	case pcDone:
		return "Done"
	case pcCrashed:
		return "Crashed"
	default:
		return fmt.Sprintf("?%d", pc)
	}
}

func phaseShort(p mcPhase) string {
	switch p {
	case phaseWaiting:
		return "W"
	case phaseHeld:
		return "H"
	case phaseDone:
		return "D"
	default:
		return "-"
	}
}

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
