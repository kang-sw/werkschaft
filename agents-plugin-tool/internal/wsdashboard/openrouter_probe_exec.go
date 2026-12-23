package wsdashboard

import (
	"context"
	"errors"
	"math"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

func (s *planUsageStore) executeOpenRouterProbeWithContext(ctx context.Context, fp string, target openRouterProbeTarget, st *openRouterKeyState, launchSharedGen uint64) {
	probeCtx, cancel := s.newOpenRouterProbeContext(ctx)
	defer cancel()

	// Re-check eligibility at execution time: a credential can lapse between
	// scheduling and the probe goroutine running. No network call is made for
	// an empty, elapsed, or malformed Pi credential.
	if !target.shared {
		s.mu.Lock()
		eligible := s.piTargetEligibleLocked(fp, target, s.nowTime())
		if !eligible {
			s.concludePiProbeIneligibleLocked(st, fp)
		}
		s.mu.Unlock()
		if !eligible {
			return
		}
	}
	var sharedStart openRouterSlotCredentials
	sharedStartCaptured := false
	if !target.shared {
		if storeAny := s.credentialStoreAny(); storeAny != nil {
			if _, ok := storeAny.(openRouterMetaStore); ok {
				sharedStart = readOpenRouterSharedCredentials(storeAny)
				sharedStartCaptured = true
			}
		}
	}

	var snap wscred.OpenRouterUsageSnapshot
	var err error
	run := func() {
		if target.shared {
			store, ok := s.openRouterFingerprintStore()
			if !ok {
				err = wscred.ErrNotConfigured
				return
			}
			snap, err = store.ProbeSharedOpenRouterUsage(probeCtx, fp)
			return
		}
		store, ok := s.openRouterPiProbeStore()
		if !ok {
			err = wscred.ErrNotConfigured
			return
		}
		snap, err = store.ProbePiOpenRouterUsage(probeCtx, target.dir, fp)
	}

	s.mu.Lock()
	k := s.openRouterKeyed
	var sem chan struct{}
	if k != nil {
		sem = k.sem
	}
	s.mu.Unlock()
	if sem != nil {
		select {
		case sem <- struct{}{}:
			run()
			<-sem
		case <-probeCtx.Done():
			err = probeCtx.Err()
		}
	} else {
		run()
	}

	abort := func(finalErr error, setLastProbe bool) {
		s.mu.Lock()
		if !s.closed {
			// Revalidation failures invalidate the prior identity instead of
			// leaving its cached verification/balance readable.
			if finalErr != nil && !errors.Is(finalErr, context.Canceled) && !errors.Is(finalErr, context.DeadlineExceeded) {
				s.clearOpenRouterKeyStateIfNoEligibleSourceLocked(fp, st)
			}
			if setLastProbe {
				st.lastProbe = s.nowTime()
			}
			st.lastErr = finalErr
		}
		st.probing = false
		if st.inflight != nil {
			close(st.inflight)
			st.inflight = nil
		}
		s.mu.Unlock()
	}

	if err != nil && errors.Is(err, wscred.ErrOpenRouterFingerprintMismatch) {
		if !target.shared {
			piSlotProviders.invalidate(target.dir)
		}
		s.mu.Lock()
		if !s.closed {
			if !target.shared {
				s.forgetPiOpenRouterTargetLocked(fp, target)
			}
			s.clearOpenRouterKeyStateIfNoEligibleSourceLocked(fp, st)
			st.lastProbe = s.nowTime()
			st.lastErr = err
		}
		st.probing = false
		if st.inflight != nil {
			close(st.inflight)
			st.inflight = nil
		}
		s.mu.Unlock()
		return
	}
	if err != nil && errors.Is(err, wscred.ErrNotConfigured) {
		if !target.shared && target.dir != "" {
			if fresh, ferr := wscred.ReadPiSlotSnapshot(target.dir); ferr == nil && piSnapshotHasOpenRouterProvider(fresh) && !piSnapshotOpenRouterEligible(fresh, s.nowTime()) {
				s.mu.Lock()
				s.updatePiOpenRouterSlotInfoLocked(target.slotID, target.dir, fp, fresh.Fingerprint, fresh.OpenRouterExpiry)
				s.concludePiProbeIneligibleLocked(st, fp)
				s.mu.Unlock()
				return
			}
		}
		if !target.shared {
			piSlotProviders.invalidate(target.dir)
		}
		s.mu.Lock()
		if !s.closed {
			if !target.shared {
				s.forgetPiOpenRouterTargetLocked(fp, target)
			}
			s.clearOpenRouterKeyStateIfNoEligibleSourceLocked(fp, st)
			st.lastErr = err
			if target.shared && !s.openRouterKeyHasEligibleSourceLocked(fp, s.nowTime()) {
				s.resetOpenRouterLocked()
			}
		}
		st.probing = false
		if st.inflight != nil {
			close(st.inflight)
			st.inflight = nil
		}
		s.mu.Unlock()
		return
	}
	if err != nil && errors.Is(err, wscred.ErrPiOpenRouterIneligible) && !target.shared {
		var fresh wscred.PiSlotSnapshot
		haveFresh := false
		if target.dir != "" {
			if snapNow, ferr := wscred.ReadPiSlotSnapshot(target.dir); ferr == nil {
				fresh, haveFresh = snapNow, true
			}
		}
		s.mu.Lock()
		if haveFresh {
			s.updatePiOpenRouterSlotInfoLocked(target.slotID, target.dir, fp, fresh.Fingerprint, fresh.OpenRouterExpiry)
		}
		s.concludePiProbeIneligibleLocked(st, fp)
		s.mu.Unlock()
		return
	}
	if probeCtx.Err() == context.Canceled || (s.lifetimeCtx != nil && s.lifetimeCtx.Err() != nil) {
		abort(probeCtx.Err(), false)
		return
	}
	if err != nil && errors.Is(err, context.DeadlineExceeded) {
		if ctx != nil && ctx.Err() != nil {
			abort(ctx.Err(), false)
			return
		}
		// Treat a probe timeout as a normal temporary failure below.
	}

	// Revalidate the credential identity after the network call before any
	// state or balance publication.
	sharedMirrorOK := false
	var publicationExpiry wscred.PiOpenRouterExpiry
	if !s.closedOrLifetimeCanceled() && !errors.Is(err, context.Canceled) {
		storeAny := s.credentialStoreAny()
		if target.shared {
			if _, ok := storeAny.(openRouterMetaStore); ok {
				cur := readOpenRouterSharedCredentials(storeAny)
				if !cur.resolved || !cur.configured || cur.fp != fp || cur.gen != launchSharedGen || (err == nil && cur.rejected) {
					abort(wscred.ErrOpenRouterFingerprintMismatch, true)
					return
				}
			} else if fpStore, ok := storeAny.(openRouterFingerprintStore); ok {
				curFP, curGen := fpStore.OpenRouterUsageFingerprint()
				if curGen != launchSharedGen || curFP != fp {
					abort(wscred.ErrOpenRouterFingerprintMismatch, true)
					return
				}
			}
		} else if target.dir != "" {
			gotSnap, ferr := wscred.ReadPiSlotSnapshot(target.dir)
			if ferr != nil {
				piSlotProviders.invalidate(target.dir)
				s.forgetPiOpenRouterTarget(fp, target)
				abort(ferr, true)
				return
			}
			if !piSnapshotHasOpenRouterProvider(gotSnap) {
				piSlotProviders.invalidate(target.dir)
				s.forgetPiOpenRouterTarget(fp, target)
				abort(wscred.ErrNotConfigured, true)
				return
			}
			if gotSnap.Fingerprint == "" || !gotSnap.OpenRouterExpiry.Allows(s.nowTime()) {
				// Present but ineligible (empty literal or elapsed/malformed
				// expiry, possibly lapsed mid-flight): publish nothing, keep
				// slot identity, and preserve shared/sibling live state.
				s.mu.Lock()
				s.updatePiOpenRouterSlotInfoLocked(target.slotID, target.dir, fp, gotSnap.Fingerprint, gotSnap.OpenRouterExpiry)
				s.concludePiProbeIneligibleLocked(st, fp)
				s.mu.Unlock()
				return
			}
			if gotSnap.Fingerprint != fp {
				piSlotProviders.invalidate(target.dir)
				s.forgetPiOpenRouterTarget(fp, target)
				abort(wscred.ErrOpenRouterFingerprintMismatch, true)
				return
			}
			publicationExpiry = gotSnap.OpenRouterExpiry
			s.mu.Lock()
			s.updatePiOpenRouterSlotInfoLocked(target.slotID, target.dir, fp, gotSnap.Fingerprint, gotSnap.OpenRouterExpiry)
			s.mu.Unlock()
			// A Pi-originated probe may mirror the shared singleton only while
			// the shared key generation it started against is still current.
			if sharedStartCaptured {
				cur := readOpenRouterSharedCredentials(storeAny)
				sharedMirrorOK = cur.resolved && sharedStart.resolved && cur.configured && !cur.rejected &&
					cur.fp == fp && cur.fp == sharedStart.fp && cur.gen == sharedStart.gen
			}
		}
	}

	var tasks []openRouterBalancePersistTask
	s.mu.Lock()
	if s.closed || (s.lifetimeCtx != nil && s.lifetimeCtx.Err() != nil) {
		st.probing = false
		if st.inflight != nil {
			close(st.inflight)
			st.inflight = nil
		}
		st.lastErr = context.Canceled
		s.mu.Unlock()
		return
	}
	k = s.openRouterKeyed
	if k == nil || k.keys[fp] != st {
		st.probing = false
		if st.inflight != nil {
			close(st.inflight)
			st.inflight = nil
		}
		s.mu.Unlock()
		return
	}
	now := s.nowTime()
	// Revalidation outside the lock must still agree with the current
	// publication target. A sibling may retain the unified state, but may
	// never authorize a completion from a removed or expired target.
	if target.shared {
		if k.sharedGen != launchSharedGen || k.sharedFP != fp || !k.sharedConfig || (err == nil && k.sharedRejected) {
			s.mu.Unlock()
			abort(wscred.ErrOpenRouterFingerprintMismatch, true)
			return
		}
	} else if !s.piTargetEligibleLocked(fp, target, now) || !publicationExpiry.Allows(now) {
		s.concludePiProbeIneligibleLocked(st, fp)
		s.mu.Unlock()
		return
	}
	st.lastProbe = now
	st.lastErr = nil
	mirrorShared := k.sharedFP == fp && k.sharedConfig && !k.sharedRejected && k.sharedGen == launchSharedGen
	if mirrorShared && !target.shared {
		mirrorShared = sharedMirrorOK
	}
	pruneBefore := werkRetentionCutoffMs(now.UnixMilli())

	switch {
	case err == nil:
		// Quota owns its source-time admission clock. A prior invalid future
		// summary timestamp must not suppress a later valid observation.
		s.acceptOpenRouterQuotaLocked(fp, st, snap, now.UnixMilli())
		cp := snap
		staleSnap := st.snap != nil && st.snap.AsOf > 0 && cp.AsOf > 0 && cp.AsOf < st.snap.AsOf
		if !staleSnap {
			st.snap = &cp
		}
		st.status = ""
		st.verification = openRouterVerificationVerified
		st.rejected = false
		if !staleSnap {
			st.checkedAt = cp.AsOf
			if st.checkedAt <= 0 {
				st.checkedAt = now.UnixMilli()
			}
		}
		if c := cp.Credits; !staleSnap && c != nil {
			tc, tu := c.TotalCredits, c.TotalUsage
			bal := tc - tu
			if !math.IsNaN(tc) && !math.IsInf(tc, 0) &&
				!math.IsNaN(tu) && !math.IsInf(tu, 0) &&
				!math.IsNaN(bal) && !math.IsInf(bal, 0) {
				asOf := cp.AsOf
				if asOf <= 0 {
					asOf = now.UnixMilli()
				}
				bucketStart := wsmeta.FloorWerkBucketStart(asOf)
				if bucketStart > 0 {
					var topupDelta float64
					if st.hasPrevCred && tc > st.prevCredits+1e-6 {
						topupDelta = tc - st.prevCredits
					}
					st.prevCredits = tc
					st.hasPrevCred = true
					if mirrorShared {
						s.openRouterPrevCredits = st.prevCredits
						s.openRouterHasPrevCred = st.hasPrevCred
					}

					if k.balances == nil {
						k.balances = map[string]map[int64]wsmeta.OpenRouterBalanceBucket{}
					}
					keyedMap := k.balances[fp]
					if keyedMap == nil {
						keyedMap = map[int64]wsmeta.OpenRouterBalanceBucket{}
						k.balances[fp] = keyedMap
					}
					prevKeyed, existedKeyed := keyedMap[bucketStart]
					if !existedKeyed || asOf >= prevKeyed.UpdatedAt {
						nextKeyed := wsmeta.OpenRouterBalanceBucket{
							BucketStart:  bucketStart,
							BalanceUSD:   bal,
							TotalCredits: tc,
							TotalUsage:   tu,
							TopupUSD:     prevKeyed.TopupUSD + topupDelta,
							UpdatedAt:    asOf,
						}
						changedKeyed := !existedKeyed ||
							math.Abs(nextKeyed.BalanceUSD-prevKeyed.BalanceUSD) > 1e-9 ||
							math.Abs(nextKeyed.TotalCredits-prevKeyed.TotalCredits) > 1e-9 ||
							math.Abs(nextKeyed.TotalUsage-prevKeyed.TotalUsage) > 1e-9 ||
							math.Abs(nextKeyed.TopupUSD-prevKeyed.TopupUSD) > 1e-9
						keyedMap[bucketStart] = nextKeyed
						if changedKeyed && s.meta != nil {
							tasks = append(tasks, openRouterBalancePersistTask{legacy: false, fp: fp, bucket: nextKeyed, prune: pruneBefore})
						}
					}

					if mirrorShared {
						if s.openRouterBuckets == nil {
							s.openRouterBuckets = map[int64]wsmeta.OpenRouterBalanceBucket{}
						}
						prev, existed := s.openRouterBuckets[bucketStart]
						if !existed || asOf >= prev.UpdatedAt {
							next := wsmeta.OpenRouterBalanceBucket{
								BucketStart:  bucketStart,
								BalanceUSD:   bal,
								TotalCredits: tc,
								TotalUsage:   tu,
								TopupUSD:     prev.TopupUSD + topupDelta,
								UpdatedAt:    asOf,
							}
							changed := !existed ||
								math.Abs(next.BalanceUSD-prev.BalanceUSD) > 1e-9 ||
								math.Abs(next.TotalCredits-prev.TotalCredits) > 1e-9 ||
								math.Abs(next.TotalUsage-prev.TotalUsage) > 1e-9 ||
								math.Abs(next.TopupUSD-prev.TopupUSD) > 1e-9
							s.openRouterBuckets[bucketStart] = next
							if pruneBefore > 0 {
								for bs := range s.openRouterBuckets {
									if bs < pruneBefore {
										delete(s.openRouterBuckets, bs)
									}
								}
							}
							if changed && s.meta != nil {
								tasks = append(tasks, openRouterBalancePersistTask{legacy: true, bucket: next, prune: pruneBefore})
							}
						}
					}
				}
			}
		}
		if mirrorShared {
			if st.snap != nil {
				cpSnap := *st.snap
				s.openRouterSnap = &cpSnap
			}
			s.openRouterStatus = ""
			s.openRouterLastProbe = now
			s.openRouterPrevCredits = st.prevCredits
			s.openRouterHasPrevCred = st.hasPrevCred
		}
	case errors.Is(err, wscred.ErrOpenRouterKeyRejected):
		st.snap = nil
		st.status = "key rejected"
		st.verification = openRouterVerificationRejected
		st.rejected = true
		st.checkedAt = snap.AsOf
		if st.checkedAt <= 0 {
			st.checkedAt = now.UnixMilli()
		}
		if mirrorShared {
			s.openRouterSnap = nil
			s.openRouterStatus = "key rejected"
			s.openRouterLastProbe = now
		}
	default:
		if st.snap == nil {
			st.status = "usage unavailable"
			if st.verification == "" || st.verification == openRouterVerificationVerified {
				st.verification = openRouterVerificationUnverified
			}
			st.checkedAt = now.UnixMilli()
		}
		if mirrorShared {
			s.openRouterLastProbe = now
			if s.openRouterSnap == nil {
				s.openRouterStatus = "usage unavailable"
			}
		}
	}
	pruneOpenRouterKeyedBalancesLocked(k, pruneBefore)

	if len(tasks) == 0 {
		st.probing = false
		if st.inflight != nil {
			close(st.inflight)
			st.inflight = nil
		}
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	for _, task := range tasks {
		if s.meta == nil {
			continue
		}
		if task.legacy {
			_ = s.meta.UpsertOpenRouterBalanceBucket(probeCtx, task.bucket, task.prune)
		} else {
			_ = s.meta.UpsertOpenRouterKeyBalanceBucket(probeCtx, task.fp, task.bucket, task.prune)
		}
	}

	s.mu.Lock()
	st.probing = false
	if st.inflight != nil {
		close(st.inflight)
		st.inflight = nil
	}
	s.mu.Unlock()
}
