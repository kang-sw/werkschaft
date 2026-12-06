package wslock_test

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
