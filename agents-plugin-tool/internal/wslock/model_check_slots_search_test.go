package wslock_test

import (
	"fmt"
	"math/bits"
)

type smcGateOutcome uint8

const (
	smcGateCommit smcGateOutcome = iota
	smcGateWithdraw
	smcGateWait
)

// smcStaleEligible returns the bitmask of Wave 2a 1-slot peers currently
// observed in phaseHeld whose record open may legitimately hit ENOENT (leaving
// cached waiting metadata with empty slots) during this scan.
// Legacy and exclusive peers always serialize legacy/exclusive on waiting
// records, so their cached metadata remains full-mask even across ENOENT.
func smcStaleEligible(st smcState, cfg smcConfig, self int, listing, mustSee uint64, isNonAtomic bool) uint8 {
	if !cfg.allowStaleENOENT {
		return 0
	}
	var mask uint8
	for j := 0; j < cfg.numContenders; j++ {
		if j == self {
			continue
		}
		r := cfg.roles[j]
		if r.isLegacy() || r.isExclusive() {
			continue
		}
		g, ph := smcObservedGen(listing, j)
		if ph != smcPhaseHeld {
			continue
		}
		if cfg.simulateUnrefreshedCache {
			mask |= uint8(1) << uint(j)
			continue
		}
		if isNonAtomic {
			// File was not continuously present across [ScanBegin, ScanEnd] -> rename/unlink raced open.
			if mustSee&smcFileBit(j, g) == 0 {
				mask |= uint8(1) << uint(j)
			}
		} else {
			// In atomic-scan configs, model transient ENOENT during G1/G2 rename windows.
			jp := st.contenders[j].pc
			if jp == smcPCGateUnlinkOld || jp == smcPCWithdrawUnlinkOld || jp == smcPCReleaseUnlinkHeld {
				mask |= uint8(1) << uint(j)
			}
		}
	}
	return mask
}

type smcClaim struct {
	mask  uint8
	guard bool
}

// smcEvalWait takes a single waiting snapshot. Only the head may use the
// guard above base demand, regardless of which slot index happens to be free.
func smcEvalWait(st smcState, cfg smcConfig, self int, listing uint64, staleMask uint8) (canProceed bool, claim smcClaim, sawUserAhead bool) {
	c := st.contenders[self]
	role := cfg.roles[self]
	capacity := cfg.capacity
	fullMask := smcFullCapMask(capacity)

	if role.isLegacy() {
		// Wave 1 Acquire: blocked by ANY held peer or any earlier waiting peer.
		for j := 0; j < cfg.numContenders; j++ {
			if j == self {
				continue
			}
			_, ph := smcObservedGen(listing, j)
			switch ph {
			case smcPhaseHeld:
				return false, smcClaim{}, false
			case smcPhaseWaiting:
				if smcTicketLess(st.contenders[j].ticket, j, c.ticket, self) {
					return false, smcClaim{}, false
				}
			}
		}
		return true, smcClaim{}, false
	}

	var heldMask uint8
	heldCount := 0
	aheadDemand := 0
	fresh := false
	var ahead uint8
	if cfg.schedulers[self].drr {
		ahead = smcAheadMask(st, cfg, self, listing, staleMask)
	}

	for j := 0; j < cfg.numContenders; j++ {
		if j == self {
			continue
		}
		g, ph := smcObservedGen(listing, j)
		jRole := cfg.roles[j]
		switch ph {
		case smcPhaseHeld:
			fresh = fresh || st.fresh[j] != 0
			isStale := (staleMask & (uint8(1) << uint(j))) != 0
			if jRole.isLegacy() {
				if cfg.omitLegacyHeldFullMask {
					heldCount++
					heldMask |= 1
				} else {
					heldMask |= fullMask
					heldCount += capacity
				}
			} else if jRole.isExclusive() {
				heldMask |= fullMask
				heldCount += capacity
			} else if isStale {
				if !cfg.omitStaleEmptyBlock {
					// Stale cached waiting metadata: count conservatively as 1 occupied slot
					// without assuming which slot index it claimed.
					heldCount++
				}
			} else {
				m := st.contenders[j].heldMask[smcHeldSlotIdx(g)]
				heldCount += bits.OnesCount8(m)
				// Single capacity-shrink contract: never fold out-of-range bits via s % N.
				heldMask |= m & fullMask
			}
		case smcPhaseWaiting:
			before := smcTicketLess(st.contenders[j].ticket, j, c.ticket, self)
			if cfg.schedulers[self].drr {
				before = ahead&(1<<j) != 0
			}
			if before {
				// Exclusive eligibility depends on the blocker set, not
				// on how many slots those waiters would consume.
				if role.isExclusive() {
					return false, smcClaim{}, false
				}
				if role == smcRoleNormal && jRole.isUser() {
					sawUserAhead = true
				}
				if jRole.isLegacy() {
					if cfg.omitLegacyWaiterDemand {
						aheadDemand++
					} else {
						aheadDemand += capacity
					}
				} else if jRole.isExclusive() {
					if cfg.omitExclusiveWaiterDemand {
						aheadDemand++
					} else {
						aheadDemand += capacity
					}
				} else {
					aheadDemand++
				}
			}
		}
	}

	if role.isExclusive() {
		if heldCount == 0 {
			return true, smcClaim{mask: fullMask}, sawUserAhead
		}
		return false, smcClaim{}, sawUserAhead
	}

	guard := cfg.baseSlots > 0 && heldCount+aheadDemand >= cfg.baseSlots
	if guard && (aheadDemand != 0 || fresh) {
		return false, smcClaim{}, sawUserAhead
	}
	if heldCount+aheadDemand < capacity {
		for s := 0; s < capacity; s++ {
			bit := uint8(1) << uint(s)
			if heldMask&bit == 0 {
				return true, smcClaim{mask: bit, guard: guard}, sawUserAhead
			}
		}
	}
	return false, smcClaim{}, sawUserAhead
}

// smcEvalGate keeps slot arbitration in filename order. A tentative guard
// must additionally revalidate against every other fresh held record.
func smcEvalGate(st smcState, cfg smcConfig, self int, listing uint64, staleMask uint8) (outcome smcGateOutcome, sawStaleBlock bool, sawUserAhead bool) {
	c := st.contenders[self]
	role := cfg.roles[self]
	capacity := cfg.capacity

	if role.isLegacy() {
		// Wave 1 Held Gate: any held peer blocks; any smaller held peer forces withdraw.
		sawSmallerHeld := false
		sawLargerHeld := false
		for j := 0; j < cfg.numContenders; j++ {
			if j == self {
				continue
			}
			_, ph := smcObservedGen(listing, j)
			if ph == smcPhaseHeld {
				if smcTicketLess(st.contenders[j].ticket, j, c.ticket, self) {
					sawSmallerHeld = true
				} else {
					sawLargerHeld = true
				}
			}
		}
		if sawSmallerHeld {
			return smcGateWithdraw, false, false
		}
		if sawLargerHeld {
			return smcGateWait, false, false
		}
		return smcGateCommit, false, false
	}

	myMask := c.heldMask[smcHeldSlotIdx(c.curGen)]
	myCount := bits.OnesCount8(myMask)
	heldCount := 0
	overlap := false
	smallerOverlap := false
	smallerStale := false
	sawAnySmallerHeld := false
	staleBlocked := false

	for j := 0; j < cfg.numContenders; j++ {
		if j == self {
			continue
		}
		g, ph := smcObservedGen(listing, j)
		if ph != smcPhaseHeld {
			continue
		}
		jLess := smcTicketLess(st.contenders[j].ticket, j, c.ticket, self)
		if c.flags&smcFlagGuard != 0 && st.fresh[j] != 0 && (jLess || !cfg.smallerOnlyCooldown) {
			return smcGateWithdraw, false, sawUserAhead
		}
		jRole := cfg.roles[j]
		isStale := (staleMask & (uint8(1) << uint(j))) != 0

		if jLess {
			sawAnySmallerHeld = true
			if role == smcRoleNormal && jRole.isUser() {
				sawUserAhead = true
			}
		}

		if jRole.isLegacy() {
			if cfg.omitLegacyHeldFullMask {
				heldCount++
				if !cfg.omitGateSlotOverlapCheck && (myMask&1) != 0 {
					overlap = true
					if jLess {
						smallerOverlap = true
					}
				}
			} else {
				heldCount += capacity
				overlap = true
				if jLess {
					smallerOverlap = true
				}
			}
		} else if jRole.isExclusive() {
			heldCount += capacity
			overlap = true
			if jLess {
				smallerOverlap = true
			}
		} else if isStale {
			if !cfg.omitStaleEmptyBlock {
				heldCount++
				staleBlocked = true
				if jLess {
					smallerStale = true
				}
			}
		} else {
			m := st.contenders[j].heldMask[smcHeldSlotIdx(g)]
			heldCount += bits.OnesCount8(m)
			if !cfg.omitGateSlotOverlapCheck && (myMask&m) != 0 {
				overlap = true
				if jLess {
					smallerOverlap = true
				}
			}
		}
	}

	capOverflow := myCount+heldCount > capacity
	exclConflict := role.isExclusive() && heldCount > 0
	blocked := overlap || capOverflow || staleBlocked || exclConflict
	if !blocked {
		return smcGateCommit, false, sawUserAhead
	}

	// An ordinary extra-scan conflict sends the controller back to the
	// primary gate. A cooldown conflict above withdraws on either scan.
	if c.pc == smcPCExtraGate {
		return smcGateWait, staleBlocked, sawUserAhead
	}
	if cfg.withdrawOnAnySmallerHeld {
		if sawAnySmallerHeld {
			return smcGateWithdraw, staleBlocked, sawUserAhead
		}
		return smcGateWait, staleBlocked, sawUserAhead
	}

	// Ticket Phase 1 §3 / slots.go conflictsWithSmaller rule: withdraw if any
	// conflicting (or unknown-slot) held peer has a smaller ticket.
	if smallerStale || smallerOverlap || (capOverflow && sawAnySmallerHeld) || (exclConflict && sawAnySmallerHeld) {
		return smcGateWithdraw, staleBlocked, sawUserAhead
	}
	return smcGateWait, staleBlocked, sawUserAhead
}

func smcIsTerminalState(st smcState, cfg smcConfig) bool {
	if st.dir&(uint64(1)<<smcForeignBit) != 0 {
		return false
	}
	for f := 0; f < cfg.numFencers; f++ {
		if st.fencers[f] != 0 {
			return false
		}
	}
	for i := 0; i < cfg.numContenders; i++ {
		if cfg.pinInitialCritical && cfg.initial[i].mode == smcInitCritical {
			continue
		}
		c := st.contenders[i]
		if c.pc != smcPCDone && !(cfg.stopArrivals && c.pc == smcPCInit) && !(c.pc == smcPCCrashed && !c.osDomainNonEmpty()) {
			return false
		}
		if st.dir&smcProcAllBits(i) != 0 {
			return false
		}
	}
	return true
}

func smcRunModelCheck(cfg smcConfig) smcStats {
	if cfg.baseSlots > 0 && (cfg.nonAtomicGateScan || cfg.allowStaleENOENT || cfg.baseSlots >= cfg.capacity) {
		panic("elastic scenarios require current atomic snapshots and base < capacity")
	}
	if cfg.literalTickets && cfg.reacquireNormal {
		panic("literal tickets require finite arrivals")
	}
	maxStates := cfg.maxStates
	if maxStates <= 0 {
		maxStates = 2_000_000
	}
	recordEdges := cfg.checkLiveness || cfg.checkTargetStarve || cfg.checkRecurringNormal

	start := smcInitialState(cfg)
	smcCanonicalize(&start, cfg)

	visited := make(map[smcState]int32, 4096)
	queue := make([]smcBFSNode, 0, 4096)
	var edges [][]smcEdge
	if recordEdges {
		edges = make([][]smcEdge, 1, 4096)
	}
	visited[start] = 0
	queue = append(queue, smcBFSNode{state: start, parent: -1, action: smcAction{kind: smcActInit}, depth: 0})

	var stats smcStats
	stats.states = 1

	if kind, detail := smcCheckStateInvariants(start, cfg); kind != "" {
		stats.violationKind = kind
		stats.violationDetail = detail
		stats.witness = smcReconstructPathToNode(queue, 0, cfg)
		return stats
	}

	enqueue := func(parentIdx int32, depth uint16, next smcState, act smcAction, edgeActor uint8, isFault bool) bool {
		smcCanonicalize(&next, cfg)
		if cfg.baseSlots > 0 {
			smcNormalizeFresh(&next, cfg)
		}
		if cfg.observe != nil {
			cfg.observe(queue[parentIdx].state, act, next)
		}
		stats.transitions++

		if kind, detail := smcCheckStateInvariants(next, cfg); kind != "" {
			stats.violationKind = kind
			stats.violationDetail = detail
			stats.violationState = next
			stats.witness = smcReconstructWitness(queue, parentIdx, act, next, cfg)
			return false
		}

		toIdx, exists := visited[next]
		if !exists {
			if len(queue) >= maxStates {
				stats.stateCapHit = true
				return false
			}
			toIdx = int32(len(queue))
			visited[next] = toIdx
			queue = append(queue, smcBFSNode{
				state:  next,
				parent: parentIdx,
				action: act,
				depth:  depth + 1,
			})
			if recordEdges {
				edges = append(edges, nil)
			}
			stats.states++
			if int(depth+1) > stats.maxDepth {
				stats.maxDepth = int(depth + 1)
			}
		}
		if recordEdges {
			// Keep the entire BFS for safety and every possible prefix.
			// Once arrivals cease, unpublished actors are idle. Exclude both
			// entry steps from reverse reachability and weak fairness.
			if cfg.stopArrivals && (act.kind == smcActPublishWaiting || act.kind == smcActReacquireNormal) {
				isFault = true
			}
			edges[parentIdx] = append(edges[parentIdx], smcEdge{
				to:      toIdx,
				actor:   edgeActor,
				isFault: isFault,
			})
		}
		return true
	}

	fullMask := smcFullCapMask(cfg.capacity)
	g4Actor := uint8(cfg.numContenders + cfg.numFencers)

	for head := 0; head < len(queue); head++ {
		node := queue[head]
		st := node.state
		parentIdx := int32(head)
		depth := node.depth
		n := cfg.numContenders

		// Coverage & crash-budget tracking.
		critNow := 0
		hasG1Overlap := false
		crashedCount := 0
		for i := 0; i < n; i++ {
			c := st.contenders[i]
			if c.criticalDomainNonEmpty() {
				critNow++
			}
			if smcCountBits64(st.dir&smcProcAllBits(i)) >= 2 {
				hasG1Overlap = true
			}
			if c.pc == smcPCCrashed {
				crashedCount++
			}
		}
		if critNow > stats.maxConcurrentCritical {
			stats.maxConcurrentCritical = critNow
		}
		if hasG1Overlap {
			stats.g1OverlapStates++
		}
		if cfg.numFencers == 2 {
			m0, _ := smcDecodeFencer(st.fencers[0])
			m1, _ := smcDecodeFencer(st.fencers[1])
			if m0 != smcFencerIdle && m1 != smcFencerIdle {
				stats.concurrentFencerStates++
			}
		}

		// Time is its own weakly fair actor. A fresh held record cannot
		// indefinitely prevent admission, even if its holder stays pinned.
		if cfg.baseSlots > 0 {
			for i, age := range st.fresh {
				if age == 1 {
					next := st
					next.fresh[i] = 0
					// Per (4403)=a, explore unrestricted gate delays for safety.
					// Progress assumes an eventually stable suffix where each
					// tentative guard validates within its positive cooldown.
					// This transition ages the cooldown. The independent
					// production gate timeout ends the attempt and is outside
					// the model. Only suffix progress treats tentative
					// cooldown expiry as a transient fault.
					// Every reachable state, including this result, seeds
					// those checks; admitted holders still age out fairly.
					c := st.contenders[i]
					delayed := cfg.stabilizeGuards && c.flags&smcFlagGuard != 0 && c.pc < smcPCInCritical
					if !enqueue(parentIdx, depth, next, smcAction{kind: smcActExpire, actor: uint8(i)}, g4Actor+1, delayed) {
						return stats
					}
				}
			}
		}

		// 1. Contender protocol transitions.
		for i := 0; i < n; i++ {
			c := st.contenders[i]
			role := cfg.roles[i]
			actor := uint8(i)

			// Orphaned payload after supervisor death can also exit voluntarily.
			if c.pc == smcPCCrashed && c.payloadActive() {
				next := st
				next.contenders[i].flags &^= smcFlagPayloadActive
				next.contenders[i].activeMask = 0
				if !enqueue(parentIdx, depth, next, smcAction{kind: smcActOrphanPayloadExit, actor: actor}, actor, false) {
					return stats
				}
				continue
			}

			if c.pc == smcPCDone {
				if cfg.reacquireNormal && role == smcRoleNormal &&
					(st.contenders[cfg.starvationTarget].flags&smcFlagEverCritical) == 0 &&
					(st.dir&smcProcAllBits(i)) == 0 {
					next := st
					next.contenders[i] = smcContender{
						pc:    smcPCInit,
						flags: smcFlagCtrlAlive | smcFlagSupAlive,
					}
					if !enqueue(parentIdx, depth, next, smcAction{kind: smcActReacquireNormal, actor: actor}, actor, false) {
						return stats
					}
				}
				continue
			}

			if !c.ctrlAlive() {
				continue
			}

			// Pinned initial critical holder models a long-running active job.
			if cfg.pinInitialCritical && cfg.initial[i].mode == smcInitCritical {
				continue
			}

			// Crash possible at every live step after contender has published a file.
			if cfg.allowCrashes && c.pc != smcPCInit && (cfg.maxCrashes == 0 || crashedCount < cfg.maxCrashes) {
				next := st
				next.contenders[i].flags &^= (smcFlagCtrlAlive | smcFlagSupAlive)
				next.contenders[i].pc = smcPCCrashed
				next.contenders[i].mustSee = 0
				next.contenders[i].maySee = 0
				// smcFlagPayloadActive & activeMask are preserved: orphan survives crash.
				stats.crashes++
				hasOrphan := uint8(0)
				if next.contenders[i].payloadActive() {
					stats.crashesWithSurvivingChild++
					hasOrphan = 1
				}
				if !enqueue(parentIdx, depth, next, smcAction{kind: smcActCrash, actor: actor, arg1: hasOrphan}, actor, true) {
					return stats
				}
			}

			switch c.pc {
			case smcPCInit:
				if cfg.arrivalSymmetry {
					skip := false
					for j := 0; j < i; j++ {
						if cfg.roles[j] == role && cfg.schedulers[j] == cfg.schedulers[i] &&
							st.contenders[j] == c && (!cfg.checkTargetStarve || i != cfg.starvationTarget && j != cfg.starvationTarget) {
							skip = true
							break
						}
					}
					if skip {
						continue
					}
				}
				var maxAll, maxUser uint8
				for j := 0; j < n; j++ {
					_, ph := smcObservedGen(st.dir, j)
					if ph != smcPhaseWaiting && ph != smcPhaseHeld {
						continue
					}
					jt := st.contenders[j].ticket
					if jt > maxAll {
						maxAll = jt
					}
					if jt < smcNormalBase && jt > maxUser {
						maxUser = jt
					}
				}
				var t uint8
				if role.isLegacy() {
					t = maxAll + 1
				} else if role.isUser() {
					if maxUser+1 < smcNormalBase {
						t = maxUser + 1
					} else {
						t = maxAll + 1
					}
				} else {
					if maxAll < smcNormalBase-1 {
						t = smcNormalBase
					} else {
						t = maxAll + 1
					}
				}
				next := st
				next.contenders[i].ticket = t
				next.contenders[i].curGen = 0
				next.contenders[i].pc = smcPCWait
				smcPublishBit(&next, n, smcFileBit(i, 0))
				if !enqueue(parentIdx, depth, next, smcAction{kind: smcActPublishWaiting, actor: actor, arg1: t}, actor, false) {
					return stats
				}

			case smcPCWait:
				staleElig := smcStaleEligible(st, cfg, i, st.dir, st.dir, false)
				var claims [smcMaxCap + 2]smcClaim
				chosenCount := 0
				userAheadSeen := false

				for sm := staleElig; ; sm = (sm - 1) & staleElig {
					canProceed, chosen, userAhead := smcEvalWait(st, cfg, i, st.dir, sm)
					if userAhead {
						userAheadSeen = true
					}
					if canProceed {
						dup := false
						for k := 0; k < chosenCount; k++ {
							if claims[k] == chosen {
								dup = true
								break
							}
						}
						if !dup {
							claims[chosenCount] = chosen
							chosenCount++
						}
					}
					if sm == 0 {
						break
					}
				}
				if userAheadSeen {
					stats.userAheadOfNormalEvents++
				}
				for k := 0; k < chosenCount; k++ {
					claim := claims[k]
					cm := claim.mask
					next := st
					next.contenders[i].pending = cm
					if claim.guard {
						next.contenders[i].flags |= smcFlagGuard
						next.contenders[i].pc = smcPCGuardEvaluated
						if !enqueue(parentIdx, depth, next, smcAction{kind: smcActGuardEvaluated, actor: actor, arg1: cm}, actor, false) {
							return stats
						}
					} else if cfg.omitHeldGate {
						next.contenders[i].pc = smcPCNoGatePublishHeld
						if !enqueue(parentIdx, depth, next, smcAction{kind: smcActWaitBypassGate, actor: actor, arg1: cm}, actor, false) {
							return stats
						}
					} else {
						next.contenders[i].pc = smcPCGatePublish
						if !enqueue(parentIdx, depth, next, smcAction{kind: smcActWaitToGate, actor: actor, arg1: cm}, actor, false) {
							return stats
						}
					}
				}

			case smcPCGuardEvaluated:
				next := st
				next.contenders[i].pc = smcPCGatePublish
				if !enqueue(parentIdx, depth, next, smcAction{kind: smcActWaitToGate, actor: actor, arg1: c.pending}, actor, false) {
					return stats
				}

			case smcPCNoGatePublishHeld:
				// Negative Control 1: publishes held and enters critical without Held Gate scan.
				if c.curGen+1 >= smcSlotDone {
					stats.genCapHits++
					continue
				}
				next := st
				newGen := c.curGen + 1
				next.contenders[i].curGen = newGen
				next.contenders[i].heldMask[smcHeldSlotIdx(newGen)] = c.pending
				next.contenders[i].pending = 0
				next.contenders[i].pc = smcPCNoGateUnlinkOld
				smcPublishBit(&next, n, smcFileBit(i, newGen))
				if !enqueue(parentIdx, depth, next, smcAction{kind: smcActNoGatePublishHeld, actor: actor, arg1: newGen, arg2: c.pending}, actor, false) {
					return stats
				}

			case smcPCNoGateUnlinkOld:
				next := st
				smcUnlinkBit(&next, n, smcFileBit(i, c.curGen-1))
				active := c.heldMask[smcHeldSlotIdx(c.curGen)]
				if role.isLegacy() || role.isExclusive() {
					active = fullMask
				}
				next.contenders[i].pc = smcPCInCritical
				next.contenders[i].flags |= smcFlagPayloadActive
				if cfg.trackEverCritical {
					next.contenders[i].flags |= smcFlagEverCritical
				}
				next.contenders[i].activeMask = active
				stats.criticalEntries++
				if role.isExclusive() {
					stats.exclusiveCriticalEntries++
				}
				if role.isLegacy() {
					stats.legacyCriticalEntries++
				}
				if !enqueue(parentIdx, depth, next, smcAction{kind: smcActNoGateEnterCritical, actor: actor, arg1: active}, actor, false) {
					return stats
				}

			case smcPCGatePublish:
				// G1: publish (curGen+1, held) BEFORE unlinking (curGen, waiting).
				if c.curGen+1 >= smcSlotDone {
					stats.genCapHits++
					continue
				}
				next := st
				newGen := c.curGen + 1
				next.contenders[i].curGen = newGen
				next.contenders[i].heldMask[smcHeldSlotIdx(newGen)] = c.pending
				next.contenders[i].pending = 0
				next.contenders[i].pc = smcPCGateUnlinkOld
				if cfg.baseSlots > 0 && !role.isLegacy() {
					next.fresh[i] = smcMaxContenders + 1
				}
				smcPublishBit(&next, n, smcFileBit(i, newGen))
				if !enqueue(parentIdx, depth, next, smcAction{kind: smcActGatePublishHeld, actor: actor, arg1: newGen, arg2: c.pending}, actor, false) {
					return stats
				}

			case smcPCGateUnlinkOld:
				next := st
				smcUnlinkBit(&next, n, smcFileBit(i, c.curGen-1))
				next.contenders[i].pc = smcPCGateScanBegin
				if !enqueue(parentIdx, depth, next, smcAction{kind: smcActGateUnlinkOld, actor: actor, arg1: c.curGen - 1}, actor, false) {
					return stats
				}

			case smcPCGateScanBegin, smcPCExtraGate:
				if cfg.nonAtomicGateScan {
					next := st
					next.contenders[i].pc = smcPCGateScanning
					next.contenders[i].mustSee = st.dir
					next.contenders[i].maySee = st.dir
					if !enqueue(parentIdx, depth, next, smcAction{kind: smcActGateScanBegin, actor: actor}, actor, false) {
						return stats
					}
					continue
				}
				staleElig := smcStaleEligible(st, cfg, i, st.dir, st.dir, false)
				var canCommit, canWithdraw, canWait, staleBlockedSeen, userAheadSeen bool
				for sm := staleElig; ; sm = (sm - 1) & staleElig {
					outcome, staleBlk, userAhead := smcEvalGate(st, cfg, i, st.dir, sm)
					if staleBlk {
						staleBlockedSeen = true
					}
					if userAhead {
						userAheadSeen = true
					}
					switch outcome {
					case smcGateCommit:
						canCommit = true
					case smcGateWithdraw:
						canWithdraw = true
					case smcGateWait:
						canWait = true
					}
					if sm == 0 {
						break
					}
				}
				if staleBlockedSeen {
					stats.staleENOENTBlocks++
				}
				if userAheadSeen {
					stats.userAheadOfNormalEvents++
				}
				if canWait && c.pc == smcPCExtraGate {
					next := st
					next.contenders[i].pc = smcPCGateScanBegin
					if !enqueue(parentIdx, depth, next, smcAction{kind: smcActGateWait, actor: actor}, actor, false) {
						return stats
					}
				}
				if canCommit && cfg.extraGate && c.pc == smcPCGateScanBegin {
					next := st
					next.contenders[i].pc = smcPCExtraGate
					if !enqueue(parentIdx, depth, next, smcAction{kind: smcActExtraGate, actor: actor}, actor, false) {
						return stats
					}
				} else if canCommit {
					next := st
					active := c.heldMask[smcHeldSlotIdx(c.curGen)]
					if role.isLegacy() || role.isExclusive() {
						active = fullMask
					}
					next.contenders[i].pc = smcPCInCritical
					next.contenders[i].flags |= smcFlagPayloadActive
					if cfg.trackEverCritical {
						next.contenders[i].flags |= smcFlagEverCritical
					}
					next.contenders[i].activeMask = active
					stats.criticalEntries++
					if role.isExclusive() {
						stats.exclusiveCriticalEntries++
					}
					if role.isLegacy() {
						stats.legacyCriticalEntries++
					}
					if !enqueue(parentIdx, depth, next, smcAction{kind: smcActGateCommit, actor: actor, arg1: active}, actor, false) {
						return stats
					}
				}
				if canWithdraw {
					next := st
					next.contenders[i].pc = smcPCWithdrawPublish
					stats.withdrawals++
					if !enqueue(parentIdx, depth, next, smcAction{kind: smcActGateWithdraw, actor: actor}, actor, false) {
						return stats
					}
				}

			case smcPCGateScanning:
				must := c.mustSee
				diff := c.maySee &^ must
				var canCommit, canWithdraw, canWait, staleBlockedSeen, userAheadSeen bool

				for sub := diff; ; sub = (sub - 1) & diff {
					listing := must | sub
					staleElig := smcStaleEligible(st, cfg, i, listing, must, true)
					for sm := staleElig; ; sm = (sm - 1) & staleElig {
						outcome, staleBlk, userAhead := smcEvalGate(st, cfg, i, listing, sm)
						if staleBlk {
							staleBlockedSeen = true
						}
						if userAhead {
							userAheadSeen = true
						}
						switch outcome {
						case smcGateCommit:
							canCommit = true
						case smcGateWithdraw:
							canWithdraw = true
						case smcGateWait:
							canWait = true
						}
						if sm == 0 {
							break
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
				if staleBlockedSeen {
					stats.staleENOENTBlocks++
				}
				if userAheadSeen {
					stats.userAheadOfNormalEvents++
				}

				if canCommit {
					next := st
					next.contenders[i].mustSee = 0
					next.contenders[i].maySee = 0
					active := c.heldMask[smcHeldSlotIdx(c.curGen)]
					if role.isLegacy() || role.isExclusive() {
						active = fullMask
					}
					next.contenders[i].pc = smcPCInCritical
					next.contenders[i].flags |= smcFlagPayloadActive
					if cfg.trackEverCritical {
						next.contenders[i].flags |= smcFlagEverCritical
					}
					next.contenders[i].activeMask = active
					stats.criticalEntries++
					if role.isExclusive() {
						stats.exclusiveCriticalEntries++
					}
					if role.isLegacy() {
						stats.legacyCriticalEntries++
					}
					if !enqueue(parentIdx, depth, next, smcAction{kind: smcActGateCommit, actor: actor, arg1: active}, actor, false) {
						return stats
					}
				}
				if canWithdraw {
					next := st
					next.contenders[i].mustSee = 0
					next.contenders[i].maySee = 0
					next.contenders[i].pc = smcPCWithdrawPublish
					stats.withdrawals++
					if !enqueue(parentIdx, depth, next, smcAction{kind: smcActGateWithdraw, actor: actor}, actor, false) {
						return stats
					}
				}
				if canWait {
					next := st
					next.contenders[i].mustSee = 0
					next.contenders[i].maySee = 0
					next.contenders[i].pc = smcPCGateScanBegin
					if !enqueue(parentIdx, depth, next, smcAction{kind: smcActGateWait, actor: actor}, actor, false) {
						return stats
					}
				}

			case smcPCWithdrawPublish:
				// G1: publish (curGen+1, waiting) BEFORE unlinking (curGen, held).
				if c.curGen+1 >= smcSlotDone {
					stats.genCapHits++
					continue
				}
				next := st
				newGen := c.curGen + 1
				next.contenders[i].curGen = newGen
				next.contenders[i].pc = smcPCWithdrawUnlinkOld
				next.contenders[i].flags &^= smcFlagGuard
				smcPublishBit(&next, n, smcFileBit(i, newGen))
				if !enqueue(parentIdx, depth, next, smcAction{kind: smcActWithdrawPublishWaiting, actor: actor, arg1: newGen}, actor, false) {
					return stats
				}

			case smcPCWithdrawUnlinkOld:
				next := st
				smcUnlinkBit(&next, n, smcFileBit(i, c.curGen-1))
				next.contenders[i].pc = smcPCWait
				if cfg.baseSlots > 0 {
					next.contenders[i].pc = smcPCRetry
				}
				if !enqueue(parentIdx, depth, next, smcAction{kind: smcActWithdrawUnlinkHeld, actor: actor, arg1: c.curGen - 1}, actor, false) {
					return stats
				}

			case smcPCRetry:
				next := st
				next.contenders[i].pc = smcPCWait
				if !enqueue(parentIdx, depth, next, smcAction{kind: smcActRetry, actor: actor}, actor, false) {
					return stats
				}

			case smcPCInCritical:
				// Normal G2 release: supervisor & payload exit before publishing done.
				next := st
				next.contenders[i].flags &^= (smcFlagSupAlive | smcFlagPayloadActive)
				next.contenders[i].activeMask = 0
				next.contenders[i].pc = smcPCReleasePublishDone
				if !enqueue(parentIdx, depth, next, smcAction{kind: smcActDomainExit, actor: actor}, actor, false) {
					return stats
				}

				// Supervisor SIGKILLed mid-critical while controller stays alive
				// and orphan payload survives: controller must drain before G2 done.
				if cfg.allowCrashes && (cfg.maxCrashes == 0 || crashedCount < cfg.maxCrashes) {
					supDead := st
					supDead.contenders[i].flags &^= smcFlagSupAlive
					supDead.contenders[i].pc = smcPCDrainAfterSupCrash
					stats.supCrashWhileCtrlAlive++
					if !enqueue(parentIdx, depth, supDead, smcAction{kind: smcActSupKilledCtrlAlive, actor: actor}, actor, true) {
						return stats
					}
				}

				// Negative Control: violate G2 by publishing done while domain is active.
				if cfg.violateG2PublishBeforeExit {
					bad := st
					bad.contenders[i].pc = smcPCReleaseUnlinkHeld
					smcPublishBit(&bad, n, smcFileBit(i, smcSlotDone))
					if !enqueue(parentIdx, depth, bad, smcAction{kind: smcActBadG2PublishDone, actor: actor}, actor, false) {
						return stats
					}
				}

			case smcPCDrainAfterSupCrash:
				next := st
				next.contenders[i].flags &^= smcFlagPayloadActive
				next.contenders[i].activeMask = 0
				next.contenders[i].pc = smcPCReleasePublishDone
				if !enqueue(parentIdx, depth, next, smcAction{kind: smcActCtrlDrainOrphan, actor: actor}, actor, false) {
					return stats
				}

			case smcPCReleasePublishDone:
				next := st
				next.contenders[i].pc = smcPCReleaseUnlinkHeld
				smcPublishBit(&next, n, smcFileBit(i, smcSlotDone))
				if !enqueue(parentIdx, depth, next, smcAction{kind: smcActReleasePublishDone, actor: actor}, actor, false) {
					return stats
				}

			case smcPCReleaseUnlinkHeld:
				next := st
				smcUnlinkBit(&next, n, smcFileBit(i, c.curGen))
				next.contenders[i].pc = smcPCReleaseUnlinkDone
				if !enqueue(parentIdx, depth, next, smcAction{kind: smcActReleaseUnlinkHeld, actor: actor, arg1: c.curGen}, actor, false) {
					return stats
				}

			case smcPCReleaseUnlinkDone:
				next := st
				smcUnlinkBit(&next, n, smcFileBit(i, smcSlotDone))
				next.contenders[i].pc = smcPCDone
				if !enqueue(parentIdx, depth, next, smcAction{kind: smcActReleaseUnlinkDone, actor: actor}, actor, false) {
					return stats
				}
			}
		}

		// 2. G4 garbage cleanup transitions (foreign-boot and done files).
		if st.dir&(uint64(1)<<smcForeignBit) != 0 {
			next := st
			smcUnlinkBit(&next, n, uint64(1)<<smcForeignBit)
			stats.g4ForeignUnlinks++
			if !enqueue(parentIdx, depth, next, smcAction{kind: smcActG4ForeignUnlink}, g4Actor, false) {
				return stats
			}
		}
		if cfg.allowG4DoneUnlink {
			for i := 0; i < n; i++ {
				if st.dir&smcFileBit(i, smcSlotDone) != 0 {
					next := st
					smcUnlinkBit(&next, n, smcFileBit(i, smcSlotDone))
					stats.g4DoneUnlinks++
					if !enqueue(parentIdx, depth, next, smcAction{kind: smcActG4DoneUnlink, actor: uint8(i)}, g4Actor, false) {
						return stats
					}
				}
			}
		}

		// 3. Concurrent fencer transitions (G3: probe dead supervisor -> drain -> unlink).
		for f := 0; f < cfg.numFencers; f++ {
			if f == 1 && st.fencers[1] == st.fencers[0] {
				continue
			}
			fActor := uint8(n + f)
			mode, tgt := smcDecodeFencer(st.fencers[f])
			switch mode {
			case smcFencerIdle:
				for target := 0; target < n; target++ {
					if st.contenders[target].supAlive() {
						continue
					}
					if st.dir&smcProcAllBits(target) == 0 {
						continue
					}
					next := st
					next.fencers[f] = smcEncodeFencer(smcFencerProbedDead, uint8(target))
					if !enqueue(parentIdx, depth, next, smcAction{kind: smcActFencerProbeDead, actor: uint8(f), arg1: uint8(target)}, fActor, false) {
						return stats
					}
				}

			case smcFencerProbedDead:
				tIdx := int(tgt)
				if cfg.allowCrashes {
					abort := st
					abort.fencers[f] = 0
					if !enqueue(parentIdx, depth, abort, smcAction{kind: smcActFencerAbort, actor: uint8(f), arg1: tgt}, fActor, true) {
						return stats
					}
				}

				if cfg.violateG3SkipDrain {
					bad := st
					bad.fencers[f] = smcEncodeFencer(smcFencerDrained, tgt)
					hadPayload := uint8(0)
					if st.contenders[tIdx].payloadActive() {
						hadPayload = 1
					}
					if !enqueue(parentIdx, depth, bad, smcAction{kind: smcActFencerBadG3SkipDrain, actor: uint8(f), arg1: tgt, arg2: hadPayload}, fActor, false) {
						return stats
					}
				} else {
					next := st
					hadPayload := uint8(0)
					if next.contenders[tIdx].payloadActive() {
						stats.fencerDrains++
						hadPayload = 1
					}
					next.contenders[tIdx].flags &^= smcFlagPayloadActive
					next.contenders[tIdx].activeMask = 0
					next.fencers[f] = smcEncodeFencer(smcFencerDrained, tgt)
					if !enqueue(parentIdx, depth, next, smcAction{kind: smcActFencerDrain, actor: uint8(f), arg1: tgt, arg2: hadPayload}, fActor, false) {
						return stats
					}
				}

			case smcFencerDrained:
				tIdx := int(tgt)
				if cfg.allowCrashes {
					abort := st
					abort.fencers[f] = 0
					if !enqueue(parentIdx, depth, abort, smcAction{kind: smcActFencerAbortAfterDrain, actor: uint8(f), arg1: tgt}, fActor, true) {
						return stats
					}
				}
				for g := uint8(0); g <= smcSlotDone; g++ {
					b := smcFileBit(tIdx, g)
					if st.dir&b == 0 {
						continue
					}
					next := st
					smcUnlinkBit(&next, n, b)
					if next.dir&smcProcAllBits(tIdx) == 0 {
						next.fencers[f] = 0
					}
					if !enqueue(parentIdx, depth, next, smcAction{kind: smcActFencerUnlinkDead, actor: uint8(f), arg1: tgt, arg2: g}, fActor, false) {
						return stats
					}
				}
			}
		}
	}

	// Post-BFS liveness & starvation-freedom verification on the complete graph.
	if stats.violationKind == "" && !stats.stateCapHit {
		if cfg.checkLiveness {
			termCount, revCount, trappedIdx := smcCheckReverseReachable(queue, edges, cfg)
			stats.terminalStates = termCount
			stats.revReachableStates = revCount
			if termCount == 0 || trappedIdx >= 0 {
				stats.violationKind = "DEADLOCK_OR_TRAP"
				stats.violationState = queue[trappedIdx].state
				stats.violationDetail = fmt.Sprintf("reachable state %d cannot reach any clean terminal state via non-fault edges (%s)",
					trappedIdx, smcFormatState(queue[trappedIdx].state, cfg))
				stats.witness = smcReconstructPathToNode(queue, trappedIdx, cfg)
				return stats
			}

			inBad := make([]bool, len(queue))
			for u := range queue {
				inBad[u] = !smcIsTerminalState(queue[u].state, cfg)
			}
			if fairSCC := smcFindFairBadSCC(edges, inBad); len(fairSCC) > 0 {
				stats.fairBadSCCs = 1
				stats.violationKind = "LIVELOCK_FAIR_CYCLE"
				stats.violationDetail = fmt.Sprintf("weakly-fair non-terminal SCC of %d state(s) prevents termination; entry state: %s",
					len(fairSCC), smcFormatState(queue[fairSCC[0]].state, cfg))
				stats.witness = smcFormatSCCWitness(queue, fairSCC, cfg)
				return stats
			}
		}

		if cfg.checkRecurringNormal {
			// A fair infinite run with only finitely many entries by P has
			// a suffix avoiding P's critical section, even after reacquisition.
			for i := 0; i < cfg.numContenders; i++ {
				if cfg.roles[i] != smcRoleNormal {
					continue
				}
				inBad := make([]bool, len(queue))
				for u := range queue {
					inBad[u] = !queue[u].state.contenders[i].criticalDomainNonEmpty()
				}
				if fairSCC := smcFindFairBadSCC(edges, inBad); len(fairSCC) > 0 {
					stats.fairBadSCCs = 1
					stats.violationKind = "RECURRING_NORMAL_STARVATION"
					stats.violationDetail = fmt.Sprintf("fair cycle excludes P%d", i)
					stats.witness = smcFormatSCCWitness(queue, fairSCC, cfg)
					return stats
				}
			}
		}

		if cfg.checkTargetStarve {
			inBad := make([]bool, len(queue))
			tgt := cfg.starvationTarget
			for u := range queue {
				inBad[u] = queue[u].state.contenders[tgt].flags&smcFlagEverCritical == 0
			}
			if fairSCC := smcFindFairBadSCC(edges, inBad); len(fairSCC) > 0 {
				stats.fairBadSCCs = 1
				stats.violationKind = "STARVATION_FAIR_CYCLE"
				stats.violationDetail = fmt.Sprintf("weakly-fair SCC of %d state(s) starves P%d (%s); entry state: %s",
					len(fairSCC), tgt, cfg.roles[tgt].String(), smcFormatState(queue[fairSCC[0]].state, cfg))
				stats.witness = smcFormatSCCWitness(queue, fairSCC, cfg)
				return stats
			}
		}
	}

	return stats
}

// smcCheckReverseReachable runs reverse BFS from all clean terminal states
// along non-fault edges. Reaching all states proves zero deadlocks and zero
// inescapable trap SCCs.
func smcCheckReverseReachable(queue []smcBFSNode, edges [][]smcEdge, cfg smcConfig) (termCount, revCount int, firstTrapped int32) {
	nStates := len(queue)
	revAdj := make([][]int32, nStates)
	for u := 0; u < nStates; u++ {
		for _, e := range edges[u] {
			if !e.isFault {
				revAdj[e.to] = append(revAdj[e.to], int32(u))
			}
		}
	}

	revReach := make([]bool, nStates)
	revQueue := make([]int32, 0, nStates)
	for u := 0; u < nStates; u++ {
		if smcIsTerminalState(queue[u].state, cfg) {
			termCount++
			revReach[u] = true
			revQueue = append(revQueue, int32(u))
		}
	}

	for head := 0; head < len(revQueue); head++ {
		v := revQueue[head]
		for _, pred := range revAdj[v] {
			if !revReach[pred] {
				revReach[pred] = true
				revQueue = append(revQueue, pred)
			}
		}
	}

	revCount = len(revQueue)
	firstTrapped = -1
	if revCount < nStates {
		for u := 0; u < nStates; u++ {
			if !revReach[u] {
				// Prefer an actual deadlock over a prefix leading to it.
				if len(edges[u]) == 0 {
					return termCount, revCount, int32(u)
				}
				if firstTrapped < 0 {
					firstTrapped = int32(u)
				}
			}
		}
	}
	return termCount, revCount, firstTrapped
}

// smcFindFairBadSCC runs Tarjan's SCC algorithm on the non-fault subgraph
// induced by inBad and returns the first non-trivial SCC (at least one internal
// edge) satisfying weak fairness: every actor continuously enabled across all
// states of the SCC fires at least one internal edge inside the SCC.
//
// Because any sub-SCC of an unfair maximal SCC inherits every continuously
// enabled non-firing actor, one Tarjan pass is exact (if and only if) for the
// existence of a weakly-fair infinite run staying forever inside inBad.
func smcFindFairBadSCC(edges [][]smcEdge, inBad []bool) []int32 {
	nStates := len(edges)
	enabledMask := make([]uint16, nStates)
	for u := 0; u < nStates; u++ {
		var m uint16
		for _, e := range edges[u] {
			if !e.isFault {
				m |= uint16(1) << e.actor
			}
		}
		enabledMask[u] = m
	}

	index := make([]int32, nStates)
	lowlink := make([]int32, nStates)
	onStack := make([]bool, nStates)
	sccMark := make([]int32, nStates)
	stack := make([]int32, 0, 256)
	var nextIdx int32 = 1
	var sccID int32
	var found []int32

	var strongConnect func(v int32)
	strongConnect = func(v int32) {
		index[v] = nextIdx
		lowlink[v] = nextIdx
		nextIdx++
		stack = append(stack, v)
		onStack[v] = true

		for _, e := range edges[v] {
			if e.isFault || !inBad[e.to] {
				continue
			}
			w := e.to
			if index[w] == 0 {
				strongConnect(w)
				if found != nil {
					return
				}
				if lowlink[w] < lowlink[v] {
					lowlink[v] = lowlink[w]
				}
			} else if onStack[w] {
				if index[w] < lowlink[v] {
					lowlink[v] = index[w]
				}
			}
		}

		if lowlink[v] == index[v] {
			var scc []int32
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				onStack[w] = false
				scc = append(scc, w)
				if w == v {
					break
				}
			}

			sccID++
			for _, u := range scc {
				sccMark[u] = sccID
			}
			allEnabled := ^uint16(0)
			var firedActors uint16
			hasInternalEdge := false
			for _, u := range scc {
				allEnabled &= enabledMask[u]
				for _, e := range edges[u] {
					if !e.isFault && sccMark[e.to] == sccID {
						hasInternalEdge = true
						firedActors |= uint16(1) << e.actor
					}
				}
			}
			if hasInternalEdge && (allEnabled&^firedActors) == 0 {
				found = scc
			}
		}
	}

	for u := 0; u < nStates && found == nil; u++ {
		if inBad[u] && index[u] == 0 {
			strongConnect(int32(u))
		}
	}
	return found
}

func smcFormatSCCWitness(queue []smcBFSNode, scc []int32, cfg smcConfig) []string {
	// Pick the shallowest state in the SCC as the prefix target.
	entry := scc[0]
	for _, u := range scc[1:] {
		if queue[u].depth < queue[entry].depth {
			entry = u
		}
	}
	steps := smcReconstructPathToNode(queue, entry, cfg)
	steps = append(steps, fmt.Sprintf("  --- Fair SCC (%d states, showing up to 8) ---", len(scc)))
	limit := len(scc)
	if limit > 8 {
		limit = 8
	}
	for k := 0; k < limit; k++ {
		u := scc[k]
		steps = append(steps, fmt.Sprintf("  [SCC %d] state=%d | %s", k, u, smcFormatState(queue[u].state, cfg)))
	}
	return steps
}
