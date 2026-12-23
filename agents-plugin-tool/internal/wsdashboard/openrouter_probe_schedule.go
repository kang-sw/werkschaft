package wsdashboard

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

// recheckPiOpenRouter explicitly re-reads the slot credential, revalidates its
// identity, and forces one coalesced probe of its OpenRouter API key.
func (d *Daemon) recheckPiOpenRouter(ctx context.Context, slotID, dir string) (*wscred.PiOpenRouterSummary, error) {
	if d == nil {
		return nil, wscred.ErrNotConfigured
	}
	slotID = wscred.NormalizeAccountSlotID(slotID)
	if strings.TrimSpace(dir) == "" {
		resolved, ok := d.piSlotDir(slotID)
		if !ok {
			return nil, wscred.ErrNotConfigured
		}
		dir = resolved
	}
	storeAny := d.openRouterProbeStoreAny()
	invalidate := func() {
		piSlotProviders.invalidate(dir)
		if d.planUsage != nil {
			d.planUsage.forgetPiOpenRouterSlot(slotID, dir)
		}
	}
	var snap wscred.PiSlotSnapshot
	var epoch uint64
	primed := false
	for attempt := 0; attempt < 4; attempt++ {
		epoch = piSlotProviders.currentEpoch()
		raw, err := wscred.ReadPiSlotSnapshot(dir)
		if err != nil {
			invalidate()
			return nil, err
		}
		if !piSnapshotHasOpenRouterProvider(raw) {
			invalidate()
			return nil, wscred.ErrNotConfigured
		}
		if piSlotProviders.primeAtEpoch(dir, raw, epoch) {
			snap = raw
			primed = true
			break
		}
	}
	if !primed {
		return nil, wscred.ErrOpenRouterKeyChanged
	}
	// A present credential whose OAuth expiry has elapsed/is malformed, or
	// whose OAuth access literal is empty, is unverified without any
	// network call. A missing/invalid literal api_key keeps the prior
	// credential_missing semantics instead. Identity stays primed/noted
	// (except for the missing api_key case) so rails and history keep the
	// slot, while only its stale live summary is cleared (when no eligible
	// source backs it).
	recheckNow := time.Now()
	if d.planUsage != nil {
		recheckNow = d.planUsage.nowTime()
	}
	if !piSnapshotOpenRouterEligible(snap, recheckNow) {
		if snap.Fingerprint == "" && piSnapshotOpenRouterType(snap) == "api_key" {
			invalidate()
			return nil, wscred.ErrNotConfigured
		}
		if d.planUsage != nil {
			d.planUsage.notePiOpenRouterSlotWithExpiry(slotID, dir, snap.Fingerprint, snap.OpenRouterExpiry, epoch)
			d.planUsage.clearOpenRouterKeyIfNoEligibleSource(snap.Fingerprint)
		}
		return &wscred.PiOpenRouterSummary{Verification: openRouterVerificationUnverified}, nil
	}
	probeStore, ok := storeAny.(openRouterPiProbeStore)
	if !ok {
		return nil, wscred.ErrNotConfigured
	}
	if d.planUsage == nil {
		base := ctx
		if base == nil {
			base = context.Background()
		}
		probeCtx, cancel := context.WithTimeout(base, openRouterProbeTimeout)
		defer cancel()
		usage, perr := probeStore.ProbePiOpenRouterUsage(probeCtx, dir, snap.Fingerprint)
		// Post-flight identity revalidation, mirroring the executor: never
		// return a summary for a credential that rotated or lapsed during
		// the probe, and never overwrite a newer cached identity with this
		// read. primeAtEpoch already rejects snapshots from an invalidated
		// epoch; the peek guard additionally keeps a newer cached
		// fingerprint primed since this read.
		if !errors.Is(perr, context.Canceled) {
			fresh, ferr := wscred.ReadPiSlotSnapshot(dir)
			if ferr != nil {
				invalidate()
				return nil, ferr
			}
			if !piSnapshotHasOpenRouterProvider(fresh) {
				invalidate()
				return nil, wscred.ErrNotConfigured
			}
			switch {
			case fresh.Fingerprint == "" && piSnapshotOpenRouterType(fresh) == "oauth":
				return &wscred.PiOpenRouterSummary{Verification: openRouterVerificationUnverified}, nil
			case fresh.Fingerprint == "":
				invalidate()
				return nil, wscred.ErrNotConfigured
			case fresh.Fingerprint != snap.Fingerprint:
				invalidate()
				return nil, wscred.ErrOpenRouterFingerprintMismatch
			case !fresh.OpenRouterExpiry.Allows(time.Now()):
				return &wscred.PiOpenRouterSummary{Verification: openRouterVerificationUnverified}, nil
			}
			if cached, ok, _ := piSlotProviders.peekWithEpoch(dir); !ok || cached.Fingerprint == fresh.Fingerprint {
				piSlotProviders.primeAtEpoch(dir, fresh, epoch)
			}
		}
		summary := openRouterSummaryFromProbe(usage, perr)
		if errors.Is(perr, wscred.ErrPiOpenRouterIneligible) {
			return &wscred.PiOpenRouterSummary{Verification: openRouterVerificationUnverified}, nil
		}
		if perr != nil && !errors.Is(perr, context.Canceled) && !errors.Is(perr, context.DeadlineExceeded) {
			invalidate()
		}
		if errors.Is(perr, wscred.ErrOpenRouterFingerprintMismatch) || errors.Is(perr, wscred.ErrNotConfigured) {
			return nil, perr
		}
		return summary, nil
	}
	s := d.planUsage
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, context.Canceled
	}
	k := s.ensureOpenRouterKeyedLocked()
	if k.store == nil && storeAny != nil {
		k.store = storeAny
	}
	s.mu.Unlock()
	s.notePiOpenRouterSlotWithExpiry(slotID, dir, snap.Fingerprint, snap.OpenRouterExpiry, epoch)
	return s.recheckPiOpenRouterProbe(ctx, snap.Fingerprint, openRouterProbeTarget{dir: dir, slotID: slotID, expiry: snap.OpenRouterExpiry})
}

func (s *planUsageStore) newOpenRouterProbeContext(ctx context.Context) (context.Context, func()) {
	parent := s.lifetimeCtx
	if parent == nil {
		parent = context.Background()
	}
	base, cancelBase := context.WithCancel(parent)
	var stop func() bool
	if ctx != nil {
		stop = context.AfterFunc(ctx, cancelBase)
	}
	probeCtx, cancelTimeout := context.WithTimeout(base, openRouterProbeTimeout)
	return probeCtx, func() {
		cancelTimeout()
		if stop != nil {
			stop()
		}
		cancelBase()
	}
}

func (s *planUsageStore) closedOrLifetimeCanceled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed || (s.lifetimeCtx != nil && s.lifetimeCtx.Err() != nil)
}

func (s *planUsageStore) startOpenRouterProbeLocked(fp string, target openRouterProbeTarget, force bool) (*openRouterKeyState, bool) {
	if s.closed || fp == "" {
		return nil, false
	}
	k := s.ensureOpenRouterKeyedLocked()
	if !target.shared && !s.piTargetEligibleLocked(fp, target, s.nowTime()) {
		return k.keys[fp], false
	}
	st := s.ensureOpenRouterKeyStateLocked(k, fp)
	if st.probing {
		return st, false
	}
	if !force && !st.lastProbe.IsZero() {
		now := s.nowTime()
		if now.Sub(st.lastProbe) < s.openRouterDebounceInterval() {
			return st, false
		}
	}
	st.probing = true
	st.probeGen++
	st.inflight = make(chan struct{})
	st.lastErr = nil
	s.probes.Add(1)
	return st, true
}

func (s *planUsageStore) scheduleOpenRouterProbeLocked(fp string, target openRouterProbeTarget, force bool) func() {
	st, started := s.startOpenRouterProbeLocked(fp, target, force)
	if !started {
		return nil
	}
	sharedGen := uint64(0)
	if k := s.openRouterKeyed; k != nil {
		sharedGen = k.sharedGen
	}
	return func() {
		go func() {
			s.executeOpenRouterProbeWithContext(context.Background(), fp, target, st, sharedGen)
			s.probes.Done()
		}()
	}
}

func (s *planUsageStore) scheduleCachedPiOpenRouterLocked(creds openRouterSlotCredentials, force bool) []func() {
	k := s.openRouterKeyed
	if k == nil || len(k.slots) == 0 {
		return nil
	}
	ids := make([]string, 0, len(k.slots))
	for id := range k.slots {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	seen := map[string]bool{}
	if creds.configured && !creds.rejected {
		seen[creds.fp] = true
	}
	var launches []func()
	// Remembered slot identities are only valid for the provider-cache
	// epoch they were read under; an invalidation since then must skip
	// cached scheduling until the next viewer-driven discovery pass.
	cacheEpoch := piSlotProviders.currentEpoch()
	for _, id := range ids {
		info := k.slots[id]
		if info.fingerprint == "" || info.epoch != cacheEpoch || seen[info.fingerprint] {
			continue
		}
		if !info.eligibleAt(s.nowTime()) {
			continue
		}
		if info.fingerprint == k.sharedFP && k.sharedConfig {
			continue
		}
		seen[info.fingerprint] = true
		if launch := s.scheduleOpenRouterProbeLocked(info.fingerprint, openRouterProbeTarget{dir: info.dir, slotID: id, expiry: info.expiry}, force); launch != nil {
			launches = append(launches, launch)
		}
	}
	return launches
}

// refreshOpenRouterKeyed handles stores that expose credential fingerprints.
func (s *planUsageStore) refreshOpenRouterKeyed(store openRouterMetaStore) bool {
	if _, ok := store.(openRouterFingerprintStore); !ok {
		return false
	}
	creds := readOpenRouterSharedCredentials(store)
	if !creds.resolved {
		// Skip publication while meta/fingerprint generations are racing.
		return true
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return true
	}
	if creds.gen != s.openRouterGen || !creds.configured {
		if !creds.configured || creds.gen != s.openRouterGen {
			s.resetOpenRouterLocked()
			s.openRouterGen = creds.gen
		}
	}
	s.syncOpenRouterSharedLocked(creds)
	var launches []func()
	if creds.configured && !creds.rejected && creds.fp != "" {
		if launch := s.scheduleOpenRouterProbeLocked(creds.fp, openRouterProbeTarget{shared: true}, false); launch != nil {
			launches = append(launches, launch)
		}
	}
	launches = append(launches, s.scheduleCachedPiOpenRouterLocked(creds, false)...)
	if !creds.configured {
		s.mu.Unlock()
		for _, launch := range launches {
			launch()
		}
		return true
	}
	if creds.rejected {
		s.openRouterStatus = "key rejected"
		s.mu.Unlock()
		for _, launch := range launches {
			launch()
		}
		return true
	}
	s.mu.Unlock()
	for _, launch := range launches {
		launch()
	}
	return true
}

// freshPiOpenRouterTarget re-reads the slot credential after a coalesced
// probe and validates it against fp at the store clock. A present but
// unprobeable credential (empty OAuth access, or OAuth expiry
// elapsed/malformed) returns ErrPiOpenRouterIneligible; a missing provider
// or a missing/invalid literal api_key returns ErrNotConfigured (the prior
// credential_missing semantics); a changed fingerprint returns
// ErrOpenRouterFingerprintMismatch. The returned snapshot is the fresh
// read, for callers that need post-flight bookkeeping.
func (s *planUsageStore) freshPiOpenRouterTarget(fp string, target openRouterProbeTarget) (wscred.PiSlotSnapshot, error) {
	if target.dir == "" {
		return wscred.PiSlotSnapshot{}, wscred.ErrNotConfigured
	}
	snap, err := wscred.ReadPiSlotSnapshot(target.dir)
	if err != nil {
		return wscred.PiSlotSnapshot{}, err
	}
	if !piSnapshotHasOpenRouterProvider(snap) {
		return snap, wscred.ErrNotConfigured
	}
	if snap.Fingerprint == "" {
		if piSnapshotOpenRouterType(snap) == "oauth" {
			return snap, wscred.ErrPiOpenRouterIneligible
		}
		return snap, wscred.ErrNotConfigured
	}
	if snap.Fingerprint != fp {
		return snap, wscred.ErrOpenRouterFingerprintMismatch
	}
	if !snap.OpenRouterExpiry.Allows(s.nowTime()) {
		return snap, wscred.ErrPiOpenRouterIneligible
	}
	return snap, nil
}

func (s *planUsageStore) recheckPiOpenRouterProbe(ctx context.Context, fp string, target openRouterProbeTarget) (*wscred.PiOpenRouterSummary, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, context.Canceled
	}
	k := s.ensureOpenRouterKeyedLocked()
	st := s.ensureOpenRouterKeyStateLocked(k, fp)
	// When a probe is already in flight, fall through to the coalesced wait:
	// the executor owns st.probing and will conclude ineligible itself. The
	// post-wait revalidation below then reports unverified for this slot.
	// When no probe is running and this target may not be probed, report
	// unverified for this slot without touching key state: only an executor
	// may conclude a probe generation.
	if !target.shared && !st.probing && !s.piTargetEligibleLocked(fp, target, s.nowTime()) {
		s.mu.Unlock()
		return &wscred.PiOpenRouterSummary{Verification: openRouterVerificationUnverified}, nil
	}
	if st.probing {
		gen, ch := st.probeGen, st.inflight
		s.mu.Unlock()
		return s.coalescedPiProbeResult(ctx, fp, target, st, gen, ch)
	}
	st, started := s.startOpenRouterProbeLocked(fp, target, true)
	if !started {
		s.mu.Unlock()
		return nil, errors.New("OpenRouter probe unavailable")
	}
	gen := st.probeGen
	sharedGen := k.sharedGen
	s.mu.Unlock()

	s.executeOpenRouterProbeWithContext(ctx, fp, target, st, sharedGen)
	s.probes.Done()

	s.mu.Lock()
	if st.probeGen != gen {
		// A newer probe generation for the same fingerprint superseded this
		// executor's result before it could be read back. Never return the
		// newer generation's state as this probe's own: revalidate this
		// target against the fresher result like a coalesced waiter.
		probing, curGen, ch := st.probing, st.probeGen, st.inflight
		s.mu.Unlock()
		if probing {
			return s.coalescedPiProbeResult(ctx, fp, target, st, curGen, ch)
		}
		if !target.shared {
			if _, verr := s.freshPiOpenRouterTarget(fp, target); verr != nil {
				if errors.Is(verr, wscred.ErrPiOpenRouterIneligible) {
					return &wscred.PiOpenRouterSummary{Verification: openRouterVerificationUnverified}, nil
				}
				piSlotProviders.invalidate(target.dir)
				s.forgetPiOpenRouterTarget(fp, target)
				return nil, verr
			}
		}
		s.mu.Lock()
		summary := clonePiOpenRouterSummary(openRouterKeySummaryLocked(st))
		err := st.lastErr
		s.mu.Unlock()
		return coalescedPiProbeSummary(summary, err)
	}
	summary := clonePiOpenRouterSummary(openRouterKeySummaryLocked(st))
	err := st.lastErr
	s.mu.Unlock()
	if errors.Is(err, wscred.ErrPiOpenRouterIneligible) {
		return &wscred.PiOpenRouterSummary{Verification: openRouterVerificationUnverified}, nil
	}
	return summary, err
}

// coalescedPiProbeSummary maps a finished probe generation's recorded
// result for a waiter: an ineligible conclusion by the executor (for the
// executor's own slot/source) must not poison an eligible waiter when a
// valid sibling summary was preserved, so a verified summary passes
// through and any other result of an ineligible conclusion is unverified
// for the waiter with no error.
func coalescedPiProbeSummary(summary *wscred.PiOpenRouterSummary, err error) (*wscred.PiOpenRouterSummary, error) {
	if errors.Is(err, wscred.ErrPiOpenRouterIneligible) {
		if summary != nil && summary.Verification == openRouterVerificationVerified {
			return summary, nil
		}
		return &wscred.PiOpenRouterSummary{Verification: openRouterVerificationUnverified}, nil
	}
	return summary, err
}

// coalescedPiProbeResult waits for the probe generation (gen, ch) captured
// by a recheck caller, then revalidates the caller's own Pi target before
// reading key state. The executor alone owns completion of a generation:
// a waiter never concludes, clears, or rewrites another probe's state
// (its lastErr, inflight channel, or summary). An ineligible waiter simply
// returns unverified for its own slot, preserving any valid sibling
// summary the executor kept. If a newer generation superseded the waited
// one while this caller revalidated, the wait repeats on that generation
// instead of returning stale post-flight state.
func (s *planUsageStore) coalescedPiProbeResult(ctx context.Context, fp string, target openRouterProbeTarget, st *openRouterKeyState, gen uint64, ch chan struct{}) (*wscred.PiOpenRouterSummary, error) {
	var lifeDone <-chan struct{}
	if s.lifetimeCtx != nil {
		lifeDone = s.lifetimeCtx.Done()
	}
	for {
		select {
		case <-ch:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-lifeDone:
			return nil, context.Canceled
		}
		if !target.shared {
			if _, verr := s.freshPiOpenRouterTarget(fp, target); verr != nil {
				if errors.Is(verr, wscred.ErrPiOpenRouterIneligible) {
					return &wscred.PiOpenRouterSummary{Verification: openRouterVerificationUnverified}, nil
				}
				piSlotProviders.invalidate(target.dir)
				s.forgetPiOpenRouterTarget(fp, target)
				return nil, verr
			}
		}
		s.mu.Lock()
		if st.probing && st.probeGen != gen {
			gen, ch = st.probeGen, st.inflight
			s.mu.Unlock()
			continue
		}
		summary := clonePiOpenRouterSummary(openRouterKeySummaryLocked(st))
		err := st.lastErr
		s.mu.Unlock()
		return coalescedPiProbeSummary(summary, err)
	}
}
