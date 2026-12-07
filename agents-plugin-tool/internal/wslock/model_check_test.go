package wslock_test

import (
	"fmt"
	"strings"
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
