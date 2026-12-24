package wsdashboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

const (
	openRouterProbeTimeout           = 15 * time.Second
	openRouterMaxConcurrentProbes    = 4
	openRouterKeyStateCap            = 128
	piOpenRouterRefreshInterval      = time.Minute
	openRouterSlotIDDomain           = "wsdashboard-openrouter-key-slot-v1\x00"
	openRouterUnattributedKey        = ""
	openRouterVerificationVerified   = "verified"
	openRouterVerificationRejected   = "rejected"
	openRouterVerificationUnverified = "unverified"
)

type openRouterMetaStore interface {
	OpenRouterUsageMeta() (configured bool, masked string, rejected bool, generation uint64)
}

type openRouterFingerprintStore interface {
	OpenRouterUsageFingerprint() (string, uint64)
	ProbeSharedOpenRouterUsage(ctx context.Context, expectedFingerprint string) (wscred.OpenRouterUsageSnapshot, error)
}

type openRouterPiProbeStore interface {
	ProbePiOpenRouterUsage(ctx context.Context, dir, expectedFingerprint string) (wscred.OpenRouterUsageSnapshot, error)
}

type openRouterSlotCredentials struct {
	keyed      bool
	resolved   bool
	configured bool
	masked     string
	rejected   bool
	gen        uint64
	fp         string
}

type openRouterProbeTarget struct {
	shared bool
	dir    string
	slotID string
	// expiry is the Pi credential's probe window captured at scheduling time.
	// The zero value (api_key, missing OAuth expiry) allows probing; callers
	// still require a nonempty fingerprint. Shared targets ignore it.
	expiry wscred.PiOpenRouterExpiry
}

type openRouterKeyState struct {
	// A successful probe can advance quota.AsOf without a weekly window.
	// Keep this source clock independent of summary and local cost timestamps.
	quota        planUsageWindow
	snap         *wscred.OpenRouterUsageSnapshot
	status       string
	verification string
	checkedAt    int64
	rejected     bool
	lastProbe    time.Time
	probing      bool
	probeGen     uint64
	inflight     chan struct{}
	lastErr      error
	prevCredits  float64
	hasPrevCred  bool
}

type piOpenRouterSlotInfo struct {
	slotID      string
	dir         string
	fingerprint string
	// Slots are remembered only when a literal OpenRouter credential
	// provider is present (api_key or OAuth); eligibility is decided
	// separately by fingerprint+expiry so an elapsed or malformed OAuth
	// credential keeps its slot identity while yielding no live summary.
	expiry wscred.PiOpenRouterExpiry
	epoch  uint64
}

// eligibleAt reports whether this slot may be probed at now. A nonempty
// fingerprint is always required, even when no expiry is recorded.
func (info piOpenRouterSlotInfo) eligibleAt(now time.Time) bool {
	return info.fingerprint != "" && info.expiry.Allows(now)
}

type piOpenRouterSlotTarget struct {
	slotID string
	dir    string
}

type piOpenRouterDiscovery struct {
	slots []piOpenRouterSlotTarget
}

type openRouterKeyedState struct {
	keys           map[string]*openRouterKeyState
	balances       map[string]map[int64]wsmeta.OpenRouterBalanceBucket
	slots          map[string]piOpenRouterSlotInfo
	sharedFP       string
	sharedGen      uint64
	sharedConfig   bool
	sharedRejected bool
	sharedMasked   string
	discoveryEpoch uint64
	lastDiscovery  time.Time
	discoveryForce bool
	discovering    bool // Guarded by s.mu while discovery runs outside the lock.
	discover       func() piOpenRouterDiscovery
	store          any
	workerStarted  bool
	workerWake     chan struct{}
	workerStop     chan struct{}
	workerDone     chan struct{}
	refreshPending int
	listenerDone   bool
	listenerCancel func()
	sem            chan struct{}
}

type openRouterBalancePersistTask struct {
	legacy bool
	fp     string
	bucket wsmeta.OpenRouterBalanceBucket
	prune  int64
}

func (s *planUsageStore) ensureOpenRouterKeyedLocked() *openRouterKeyedState {
	if s.openRouterKeyed == nil {
		s.openRouterKeyed = &openRouterKeyedState{
			keys:     map[string]*openRouterKeyState{},
			balances: map[string]map[int64]wsmeta.OpenRouterBalanceBucket{},
			slots:    map[string]piOpenRouterSlotInfo{},
			sem:      make(chan struct{}, openRouterMaxConcurrentProbes),
		}
	}
	if s.openRouterKeyed.keys == nil {
		s.openRouterKeyed.keys = map[string]*openRouterKeyState{}
	}
	if s.openRouterKeyed.balances == nil {
		s.openRouterKeyed.balances = map[string]map[int64]wsmeta.OpenRouterBalanceBucket{}
	}
	if s.openRouterKeyed.slots == nil {
		s.openRouterKeyed.slots = map[string]piOpenRouterSlotInfo{}
	}
	if s.openRouterKeyed.sem == nil {
		s.openRouterKeyed.sem = make(chan struct{}, openRouterMaxConcurrentProbes)
	}
	return s.openRouterKeyed
}

func (s *planUsageStore) ensureOpenRouterKeyStateLocked(k *openRouterKeyedState, fp string) *openRouterKeyState {
	st := k.keys[fp]
	if st == nil {
		st = &openRouterKeyState{}
		k.keys[fp] = st
	}
	return st
}

func (s *planUsageStore) loadOpenRouterKeyedBalancesLocked(snap *wsmeta.Snapshot) {
	if snap == nil || len(snap.OpenRouterKeyBalances) == 0 {
		return
	}
	k := s.ensureOpenRouterKeyedLocked()
	for fp, buckets := range snap.OpenRouterKeyBalances {
		if !wsmeta.ValidOpenRouterFingerprint(fp) || len(buckets) == 0 {
			continue
		}
		dst := k.balances[fp]
		if dst == nil {
			dst = make(map[int64]wsmeta.OpenRouterBalanceBucket, len(buckets))
			k.balances[fp] = dst
		}
		for at, b := range buckets {
			dst[at] = b
		}
	}
}

func (s *planUsageStore) credentialStoreAny() any {
	if s == nil {
		return nil
	}
	if s.credentials != nil {
		return s.credentials
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.openRouterKeyed != nil {
		return s.openRouterKeyed.store
	}
	return nil
}

func (s *planUsageStore) openRouterFingerprintStore() (openRouterFingerprintStore, bool) {
	store, ok := s.credentialStoreAny().(openRouterFingerprintStore)
	return store, ok
}

func (s *planUsageStore) openRouterPiProbeStore() (openRouterPiProbeStore, bool) {
	store, ok := s.credentialStoreAny().(openRouterPiProbeStore)
	return store, ok
}

func (d *Daemon) openRouterProbeStoreAny() any {
	if d == nil {
		return nil
	}
	if d.planUsage != nil && d.planUsage.credentials != nil {
		return d.planUsage.credentials
	}
	if d.credentials != nil {
		return d.credentials
	}
	return nil
}

func clearOpenRouterKeyStateLocked(st *openRouterKeyState) {
	if st == nil {
		return
	}
	st.quota = planUsageWindow{}
	st.snap = nil
	st.status = ""
	st.verification = ""
	st.checkedAt = 0
	st.rejected = false
	st.lastProbe = time.Time{}
	st.lastErr = nil
	st.prevCredits = 0
	st.hasPrevCred = false
}

// openRouterFingerprintSourceLocked reports in one slot scan whether fp
// is backed by any remembered source (shared singleton or a Pi slot with a
// present literal credential) and whether any such source may currently be
// probed at now. It assumes s.mu is held.
func (s *planUsageStore) openRouterFingerprintSourceLocked(fp string, now time.Time) (backed, eligible bool) {
	if s == nil || fp == "" || s.openRouterKeyed == nil {
		return false, false
	}
	k := s.openRouterKeyed
	if k.sharedFP == fp && k.sharedConfig {
		backed = true
		if !k.sharedRejected {
			eligible = true
		}
	}
	for _, info := range k.slots {
		if info.fingerprint == fp {
			backed = true
			if info.eligibleAt(now) {
				eligible = true
			}
		}
	}
	return backed, eligible
}

// openRouterKeyHasEligibleSourceLocked reports whether any live credential
// source still backs fp at now: the shared singleton, or a Pi slot whose
// literal credential is present and whose expiry allows probing. It assumes
// s.mu is held. An expired Pi slot must never clear state that a shared or
// sibling source still legitimately owns.
func (s *planUsageStore) openRouterKeyHasEligibleSourceLocked(fp string, now time.Time) bool {
	_, eligible := s.openRouterFingerprintSourceLocked(fp, now)
	return eligible
}

// clearOpenRouterKeyStateIfNoEligibleSourceLocked clears the live summary for
// fp only when no eligible source backs it. Balances and slot identity are
// untouched, preserving historical attribution.
func (s *planUsageStore) clearOpenRouterKeyStateIfNoEligibleSourceLocked(fp string, st *openRouterKeyState) {
	if st == nil || fp == "" {
		return
	}
	if !s.openRouterKeyHasEligibleSourceLocked(fp, s.nowTime()) {
		clearOpenRouterKeyStateLocked(st)
	}
}

// concludePiProbeIneligibleLocked finishes a Pi probe that must not publish:
// it records ErrPiOpenRouterIneligible, clears the stale live summary only
// when no eligible source backs the fingerprint, and releases waiters.
// It assumes s.mu is held.
func (s *planUsageStore) concludePiProbeIneligibleLocked(st *openRouterKeyState, fp string) {
	if st == nil {
		return
	}
	if !s.closed {
		s.clearOpenRouterKeyStateIfNoEligibleSourceLocked(fp, st)
		st.lastErr = wscred.ErrPiOpenRouterIneligible
	}
	st.probing = false
	if st.inflight != nil {
		close(st.inflight)
		st.inflight = nil
	}
}

func (s *planUsageStore) clearOpenRouterKeyIfNoEligibleSource(fp string) {
	if s == nil || fp == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if k := s.openRouterKeyed; k != nil {
		if st := k.keys[fp]; st != nil && !st.probing {
			s.clearOpenRouterKeyStateIfNoEligibleSourceLocked(fp, st)
		}
	}
}

// piTargetEligibleLocked rechecks a remembered target's directory, fingerprint
// and current expiry under s.mu. Removed or replaced slots cannot fall back
// to a scheduling-time identity. Targets without a slot use their captured expiry.
func (s *planUsageStore) piTargetEligibleLocked(fp string, target openRouterProbeTarget, now time.Time) bool {
	if fp == "" {
		return false
	}
	if target.slotID != "" && s.openRouterKeyed != nil {
		info, ok := s.openRouterKeyed.slots[target.slotID]
		return ok && info.dir == target.dir && info.fingerprint == fp && info.eligibleAt(now)
	}
	return target.slotID == "" && target.expiry.Allows(now)
}

// updatePiOpenRouterSlotInfoLocked refreshes a remembered slot's fingerprint
// and expiry after a fresh credential read, but only while the remembered
// identity is still expectFP (the fingerprint the calling probe ran
// against). A slot already re-noted under a newer identity wins; a stale
// post-flight read must not overwrite it. It assumes s.mu is held.
func (s *planUsageStore) updatePiOpenRouterSlotInfoLocked(slotID, dir, expectFP, fp string, expiry wscred.PiOpenRouterExpiry) {
	if s == nil || slotID == "" || s.openRouterKeyed == nil {
		return
	}
	info, ok := s.openRouterKeyed.slots[slotID]
	if !ok || (dir != "" && info.dir != dir) || info.fingerprint != expectFP {
		return
	}
	info.fingerprint = fp
	info.expiry = expiry
	s.openRouterKeyed.slots[slotID] = info
}

// pruneOpenRouterKeyedBalancesLocked removes expired balance buckets across
// every retained key fingerprint, drops empty maps, and bounds the number of
// retained fingerprint maps while preserving the active shared/slot keys.
func pruneOpenRouterKeyedBalancesLocked(k *openRouterKeyedState, pruneBefore int64) {
	if k == nil || len(k.balances) == 0 {
		return
	}
	if pruneBefore > 0 {
		for fp, buckets := range k.balances {
			for bs := range buckets {
				if bs < pruneBefore {
					delete(buckets, bs)
				}
			}
			if len(buckets) == 0 {
				delete(k.balances, fp)
			}
		}
	}
	if len(k.balances) <= openRouterKeyStateCap {
		return
	}
	protected := map[string]bool{}
	if k.sharedFP != "" {
		protected[k.sharedFP] = true
	}
	for _, info := range k.slots {
		if info.fingerprint != "" {
			protected[info.fingerprint] = true
		}
	}
	type balanceCandidate struct {
		fp     string
		latest int64
	}
	candidates := make([]balanceCandidate, 0, len(k.balances))
	for fp, buckets := range k.balances {
		if protected[fp] {
			continue
		}
		var latest int64
		for bs := range buckets {
			if bs > latest {
				latest = bs
			}
		}
		candidates = append(candidates, balanceCandidate{fp: fp, latest: latest})
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].latest != candidates[j].latest {
			return candidates[i].latest < candidates[j].latest
		}
		return candidates[i].fp < candidates[j].fp
	})
	remove := len(k.balances) - openRouterKeyStateCap
	for i := 0; i < len(candidates) && remove > 0; i++ {
		delete(k.balances, candidates[i].fp)
		remove--
	}
}

func (s *planUsageStore) resetOpenRouterKeyedSharedForEntryLocked(gen uint64) {
	k := s.openRouterKeyed
	if k == nil || k.sharedGen == gen {
		return
	}
	fp := k.sharedFP
	// Retire the old shared source before checking surviving Pi holders.
	k.sharedFP = ""
	k.sharedConfig = false
	k.sharedRejected = false
	k.sharedMasked = ""
	k.sharedGen = gen
	if st := k.keys[fp]; st != nil && !st.probing {
		s.clearOpenRouterKeyStateIfNoEligibleSourceLocked(fp, st)
	}
}

func (s *planUsageStore) syncOpenRouterSharedLocked(c openRouterSlotCredentials) {
	k := s.ensureOpenRouterKeyedLocked()
	if c.keyed {
		s.resetOpenRouterKeyedSharedForEntryLocked(c.gen)
	}
	prevFP := k.sharedFP
	k.sharedFP = c.fp
	k.sharedGen = c.gen
	k.sharedConfig = c.configured
	k.sharedRejected = c.rejected
	k.sharedMasked = c.masked
	if prevFP != c.fp || !c.configured {
		if st := k.keys[prevFP]; st != nil && !st.probing {
			s.clearOpenRouterKeyStateIfNoEligibleSourceLocked(prevFP, st)
		}
	}
	if c.keyed && c.configured && c.rejected && c.fp != "" {
		st := s.ensureOpenRouterKeyStateLocked(k, c.fp)
		if !st.probing && !s.openRouterKeyHasEligibleSourceLocked(c.fp, s.nowTime()) {
			st.quota = planUsageWindow{}
			st.snap = nil
			st.status = "key rejected"
			st.verification = openRouterVerificationRejected
			st.rejected = true
			if st.checkedAt == 0 {
				st.checkedAt = s.nowTime().UnixMilli()
			}
		}
	}
}

func readOpenRouterSharedCredentials(store any) openRouterSlotCredentials {
	var c openRouterSlotCredentials
	if store == nil {
		return c
	}
	meta, ok := store.(openRouterMetaStore)
	if !ok {
		return c
	}
	fpStore, ok := store.(openRouterFingerprintStore)
	if !ok {
		return c
	}
	c.keyed = true
	for i := 0; i < 4; i++ {
		configured, masked, rejected, gen := meta.OpenRouterUsageMeta()
		fp, fpGen := fpStore.OpenRouterUsageFingerprint()
		if gen != fpGen {
			continue
		}
		c.resolved = true
		c.configured, c.masked, c.rejected = configured, masked, rejected
		c.fp, c.gen = fp, gen
		return c
	}
	// A continuously changing generation cannot be paired safely; leave the
	// tuple unresolved so callers never combine meta from one generation with
	// another generation's fingerprint.
	return c
}

func (s *planUsageStore) readOpenRouterSlotCredentials() openRouterSlotCredentials {
	if s == nil {
		return openRouterSlotCredentials{}
	}
	return readOpenRouterSharedCredentials(s.credentialStoreAny())
}

func openRouterSlotID(fp string) string {
	sum := sha256.Sum256([]byte(openRouterSlotIDDomain + fp))
	return hex.EncodeToString(sum[:16])
}

func cloneFloatPtr(v *float64) *float64 {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}

func clonePiOpenRouterSummary(in *wscred.PiOpenRouterSummary) *wscred.PiOpenRouterSummary {
	if in == nil {
		return nil
	}
	out := *in
	out.Balance = cloneFloatPtr(in.Balance)
	out.LimitRemaining = cloneFloatPtr(in.LimitRemaining)
	return &out
}

// piSnapshotHasOpenRouterProvider reports whether the snapshot stores any
// OpenRouter credential (api_key or OAuth), even when its literal is empty
// or its OAuth expiry no longer allows probing.
func piSnapshotHasOpenRouterProvider(snap wscred.PiSlotSnapshot) bool {
	for _, p := range snap.Providers {
		if p.ID == string(wscred.ProviderOpenRouter) {
			return true
		}
	}
	return false
}

// piSnapshotOpenRouterType returns the stored credential type ("api_key"
// or "oauth") of the snapshot's OpenRouter provider, or "" when absent.
// It distinguishes a missing/invalid literal api_key (reported as
// credential_missing on recheck) from an empty OAuth access token
// (reported as unverified).
func piSnapshotOpenRouterType(snap wscred.PiSlotSnapshot) string {
	for _, p := range snap.Providers {
		if p.ID == string(wscred.ProviderOpenRouter) {
			return p.Type
		}
	}
	return ""
}

// piSnapshotOpenRouterEligible reports whether the snapshot's literal
// credential may be probed at now. A nonempty fingerprint is always required.
func piSnapshotOpenRouterEligible(snap wscred.PiSlotSnapshot, now time.Time) bool {
	return snap.Fingerprint != "" && snap.OpenRouterExpiry.Allows(now)
}

func openRouterKeySummaryLocked(st *openRouterKeyState) *wscred.PiOpenRouterSummary {
	out := &wscred.PiOpenRouterSummary{Verification: openRouterVerificationUnverified}
	if st == nil {
		return out
	}
	ver := st.verification
	if ver == "" {
		ver = openRouterVerificationUnverified
	}
	out.Verification = ver
	out.CheckedAt = st.checkedAt
	if st.rejected || ver == openRouterVerificationRejected {
		out.Verification = openRouterVerificationRejected
		return out
	}
	if st.snap != nil {
		out.CreditsRestricted = st.snap.CreditsRestricted
		if c := st.snap.Credits; c != nil {
			tc, tu := c.TotalCredits, c.TotalUsage
			bal := tc - tu
			if !math.IsNaN(tc) && !math.IsInf(tc, 0) &&
				!math.IsNaN(tu) && !math.IsInf(tu, 0) &&
				!math.IsNaN(bal) && !math.IsInf(bal, 0) {
				out.Balance = &bal
			}
		}
		if k := st.snap.Key; k != nil {
			out.LimitReset = k.LimitReset
			out.ResetsAt = k.ResetsAt
			if k.LimitRemaining != nil {
				v := *k.LimitRemaining
				if !math.IsNaN(v) && !math.IsInf(v, 0) {
					out.LimitRemaining = &v
				}
			}
		}
	}
	return out
}

func openRouterSummaryFromProbe(snap wscred.OpenRouterUsageSnapshot, err error) *wscred.PiOpenRouterSummary {
	if err != nil {
		if errors.Is(err, wscred.ErrOpenRouterKeyRejected) {
			at := snap.AsOf
			if at <= 0 {
				at = time.Now().UnixMilli()
			}
			return &wscred.PiOpenRouterSummary{Verification: openRouterVerificationRejected, CheckedAt: at}
		}
		return &wscred.PiOpenRouterSummary{Verification: openRouterVerificationUnverified}
	}
	st := &openRouterKeyState{
		snap:         &snap,
		verification: openRouterVerificationVerified,
		checkedAt:    snap.AsOf,
	}
	if st.checkedAt <= 0 {
		st.checkedAt = time.Now().UnixMilli()
	}
	return openRouterKeySummaryLocked(st)
}

func (s *planUsageStore) openRouterSummaryForFingerprint(fp string) *wscred.PiOpenRouterSummary {
	if s == nil {
		return &wscred.PiOpenRouterSummary{Verification: openRouterVerificationUnverified}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := s.openRouterKeyed
	if k == nil || fp == "" {
		return &wscred.PiOpenRouterSummary{Verification: openRouterVerificationUnverified}
	}
	// A fingerprint backed only by ineligible Pi slots (elapsed/malformed
	// OAuth expiry) yields no stale live summary. Orphan key state with no
	// remembered source keeps the baseline projection.
	backed, eligible := s.openRouterFingerprintSourceLocked(fp, s.nowTime())
	if backed && k.sharedFP == fp && k.sharedConfig && k.sharedRejected {
		return clonePiOpenRouterSummary(openRouterKeySummaryLocked(k.keys[fp]))
	}
	if backed && !eligible {
		if st := k.keys[fp]; st != nil && !st.probing {
			clearOpenRouterKeyStateLocked(st)
		}
		return &wscred.PiOpenRouterSummary{Verification: openRouterVerificationUnverified}
	}
	return clonePiOpenRouterSummary(openRouterKeySummaryLocked(k.keys[fp]))
}

// cachedOpenRouterSummaryForFingerprint returns the cached summary for fp
// without rescanning remembered slots. Callers must already have
// established from a snapshot that a present credential for fp is eligible
// at the current clock, so no backed/eligible recheck (or stale-state
// clearing) is needed here.
func (s *planUsageStore) cachedOpenRouterSummaryForFingerprint(fp string) *wscred.PiOpenRouterSummary {
	if s == nil || fp == "" {
		return &wscred.PiOpenRouterSummary{Verification: openRouterVerificationUnverified}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := s.openRouterKeyed
	if k == nil {
		return &wscred.PiOpenRouterSummary{Verification: openRouterVerificationUnverified}
	}
	return clonePiOpenRouterSummary(openRouterKeySummaryLocked(k.keys[fp]))
}

// piOpenRouterSummaryForFingerprint returns the cached summary for a
// fingerprint the caller snapshot has already proved present and eligible.
func (d *Daemon) piOpenRouterSummaryForFingerprint(fp string) *wscred.PiOpenRouterSummary {
	if d == nil || d.planUsage == nil {
		return &wscred.PiOpenRouterSummary{Verification: openRouterVerificationUnverified}
	}
	return d.planUsage.cachedOpenRouterSummaryForFingerprint(fp)
}

func (s *planUsageStore) forgetPiOpenRouterSlotLocked(slotID, dir string) {
	if s == nil || slotID == "" {
		return
	}
	k := s.openRouterKeyed
	if k == nil {
		return
	}
	info, ok := k.slots[slotID]
	if !ok || (dir != "" && info.dir != dir) {
		return
	}
	delete(k.slots, slotID)
	if st := k.keys[info.fingerprint]; st != nil {
		s.clearOpenRouterKeyStateIfNoEligibleSourceLocked(info.fingerprint, st)
	}
}

func (s *planUsageStore) forgetPiOpenRouterSlot(slotID, dir string) {
	if s == nil || slotID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forgetPiOpenRouterSlotLocked(slotID, dir)
}

// A stale probe/waiter may retire only the identity it actually observed,
// never a newer credential noted under the same account slot.
func (s *planUsageStore) forgetPiOpenRouterTargetLocked(fp string, target openRouterProbeTarget) {
	if k := s.openRouterKeyed; k != nil {
		if info, ok := k.slots[target.slotID]; ok && info.fingerprint == fp && info.dir == target.dir {
			s.forgetPiOpenRouterSlotLocked(target.slotID, target.dir)
		}
	}
}

func (s *planUsageStore) forgetPiOpenRouterTarget(fp string, target openRouterProbeTarget) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forgetPiOpenRouterTargetLocked(fp, target)
}

func (s *planUsageStore) notePiOpenRouterSlotWithExpiry(slotID, dir, fp string, expiry wscred.PiOpenRouterExpiry, epoch uint64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := s.ensureOpenRouterKeyedLocked()
	if prev, ok := k.slots[slotID]; ok && prev.fingerprint != "" && prev.fingerprint != fp {
		inUse := prev.fingerprint == k.sharedFP
		for id, info := range k.slots {
			if id != slotID && info.fingerprint == prev.fingerprint {
				inUse = true
				break
			}
		}
		if !inUse {
			if st := k.keys[prev.fingerprint]; st != nil && !st.probing {
				delete(k.keys, prev.fingerprint)
			}
		}
	}
	k.slots[slotID] = piOpenRouterSlotInfo{slotID: slotID, dir: dir, fingerprint: fp, expiry: expiry, epoch: epoch}
}
