package wsdashboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"sort"
	"strings"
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

// openRouterRailProjection projects the additive /rail/usage key-slot collection
// and separate unattributed legacy costs from RAM only.
func (s *planUsageStore) openRouterRailProjection(nowMs int64, includeHistory bool) ([]openRouterKeySlot, *openRouterUnattributed) {
	slots, unattributed, _, _ := s.openRouterRailProjectionForActive(nowMs, includeHistory, activePiOpenRouterSlotFor(s.accountSlots))
	return slots, unattributed
}

func (s *planUsageStore) openRouterDiscoveryPendingLocked(k *openRouterKeyedState, cacheEpoch uint64) bool {
	if k == nil || s.closed || !k.workerStarted || k.workerStop == nil || k.discover == nil {
		return false
	}
	return k.discovering || k.refreshPending > 0 || k.lastDiscovery.IsZero() || k.discoveryEpoch != cacheEpoch
}

func (s *planUsageStore) openRouterRailProjectionForActive(nowMs int64, includeHistory bool, activePiSlot string) ([]openRouterKeySlot, *openRouterUnattributed, bool, bool) {
	if s == nil {
		return []openRouterKeySlot{}, nil, false, false
	}
	creds := s.readOpenRouterSlotCredentials()
	activePiSlot = wscred.NormalizeAccountSlotID(activePiSlot)
	if activePiSlot == "" {
		activePiSlot = wscred.DefaultAccountSlotID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return []openRouterKeySlot{}, nil, creds.keyed, false
	}
	if creds.keyed && creds.resolved && (creds.gen != s.openRouterGen || !creds.configured) {
		s.resetOpenRouterLocked()
		s.openRouterGen = creds.gen
		s.resetOpenRouterKeyedSharedForEntryLocked(creds.gen)
	}
	if creds.keyed && creds.resolved {
		s.syncOpenRouterSharedLocked(creds)
	}
	costs := s.openRouterCostsLocked(nowMs, includeHistory)

	var slots []openRouterKeySlot
	pending := false
	if creds.keyed {
		type group struct {
			fp           string
			shared       bool
			piSlots      []string
			activePiSlot string
		}
		byFP := map[string]*group{}
		get := func(fp string, shared bool) *group {
			g := byFP[fp]
			if g == nil {
				g = &group{fp: fp, shared: shared}
				byFP[fp] = g
			}
			if shared {
				g.shared = true
			}
			return g
		}
		if creds.resolved && creds.configured && creds.fp != "" {
			get(creds.fp, true)
		}
		k := s.openRouterKeyed
		cacheEpoch := piSlotProviders.currentEpoch()
		if k != nil && len(k.slots) > 0 {
			ids := make([]string, 0, len(k.slots))
			for id := range k.slots {
				ids = append(ids, id)
			}
			sort.Strings(ids)
			for _, id := range ids {
				info := k.slots[id]
				if info.fingerprint == "" || info.epoch != cacheEpoch {
					continue
				}
				g := get(info.fingerprint, false)
				g.piSlots = append(g.piSlots, info.slotID)
				if info.slotID == activePiSlot {
					g.activePiSlot = activePiSlot
				}
			}
		}
		groups := make([]*group, 0, len(byFP))
		for _, g := range byFP {
			sort.Strings(g.piSlots)
			groups = append(groups, g)
		}
		sort.Slice(groups, func(i, j int) bool {
			if groups[i].shared != groups[j].shared {
				return groups[i].shared
			}
			return openRouterSlotID(groups[i].fp) < openRouterSlotID(groups[j].fp)
		})
		slots = make([]openRouterKeySlot, 0, len(groups))
		probePending := false
		for _, g := range groups {
			if k != nil {
				if st := k.keys[g.fp]; st != nil && st.probing {
					probePending = true
				}
			}
			cost, ok := costs[g.fp]
			if !ok {
				cost = openRouterUnattributed{}
			}
			slots = append(slots, s.openRouterKeySlotLocked(g.fp, g.shared, g.piSlots, g.activePiSlot, cost, creds, nowMs, includeHistory))
		}
		pending = probePending || s.openRouterDiscoveryPendingLocked(k, cacheEpoch)
	}
	if slots == nil {
		slots = []openRouterKeySlot{}
	}
	var unattributed *openRouterUnattributed
	if u, ok := costs[openRouterUnattributedKey]; ok && (len(u.Usage.Models) > 0 || u.History != nil) {
		cp := u
		unattributed = &cp
	}
	return slots, unattributed, creds.keyed, pending
}

func (s *planUsageStore) openRouterKeyHistoryLocked(fp string, cost openRouterUnattributed, nowMs int64, includeHistory bool) *werkHistoryPayload {
	if !includeHistory {
		return nil
	}
	bucketNow := wsmeta.FloorWerkBucketStart(nowMs)
	if bucketNow <= 0 {
		return nil
	}
	windowEnd := bucketNow + wsmeta.WerkUsageBucketMs
	cutoff := windowEnd - werkHistoryWindowMs
	var balances []openRouterBalanceViewRow
	if k := s.openRouterKeyed; k != nil {
		for _, b := range k.balances[fp] {
			if b.BucketStart < cutoff {
				continue
			}
			balances = append(balances, openRouterBalanceViewRow{
				BucketStart:  b.BucketStart,
				Balance:      b.BalanceUSD,
				TotalCredits: b.TotalCredits,
				TotalUsage:   b.TotalUsage,
				TopupUSD:     b.TopupUSD,
				UpdatedAt:    b.UpdatedAt,
			})
		}
	}
	sort.Slice(balances, func(i, j int) bool { return balances[i].BucketStart < balances[j].BucketStart })
	if cost.History != nil {
		cp := *cost.History
		if balances == nil {
			balances = []openRouterBalanceViewRow{}
		}
		cp.BalanceBuckets = balances
		return &cp
	}
	if len(balances) == 0 {
		return nil
	}
	return &werkHistoryPayload{
		SchemaVersion:  1,
		BucketMs:       wsmeta.WerkUsageBucketMs,
		WindowEnd:      windowEnd,
		RetentionDays:  wsmeta.WerkUsageRetentionDays,
		ModelBuckets:   []werkModelBucketView{},
		BalanceBuckets: balances,
	}
}

func (s *planUsageStore) openRouterKeySlotLocked(fp string, shared bool, piSlots []string, activePiSlot string, cost openRouterUnattributed, creds openRouterSlotCredentials, nowMs int64, includeHistory bool) openRouterKeySlot {
	view := &openRouterUsageView{
		TotalInputTokens:  cost.Usage.TotalInputTokens,
		TotalOutputTokens: cost.Usage.TotalOutputTokens,
		TotalCostUSD:      cost.Usage.TotalCostUSD,
		Models:            cost.Usage.Models,
	}
	var asOf int64
	for _, row := range cost.Usage.Models {
		if row.UpdatedAt > asOf {
			asOf = row.UpdatedAt
		}
	}
	var st *openRouterKeyState
	if k := s.openRouterKeyed; k != nil {
		st = k.keys[fp]
	}
	// Live figures require an eligible source at nowMs: the shared singleton
	// (even when rejected, handled below) or a Pi slot in this group whose
	// expiry allows probing. An expired Pi slot keeps its identity and cost
	// history above, but contributes no stale live summary.
	eligible := shared && creds.configured && creds.fp == fp
	sourced := eligible
	if s.openRouterKeyed != nil {
		now := time.UnixMilli(nowMs)
		for _, id := range piSlots {
			info, ok := s.openRouterKeyed.slots[id]
			if !ok || info.fingerprint != fp {
				continue
			}
			sourced = true
			if info.eligibleAt(now) {
				eligible = true
				break
			}
		}
	}
	if !sourced {
		eligible = true
	}
	if !eligible && st != nil && !st.probing && !(shared && creds.rejected) {
		clearOpenRouterKeyStateLocked(st)
	}
	rejected := shared && creds.rejected
	status := ""
	probing := false
	if st != nil {
		probing = st.probing
		rejected = rejected || (eligible && st.rejected)
		if eligible {
			status = st.status
		}
		if eligible && st.snap != nil && !rejected {
			if st.snap.AsOf > asOf {
				asOf = st.snap.AsOf
			}
			view.CreditsRestricted = st.snap.CreditsRestricted
			if c := st.snap.Credits; c != nil {
				tc, tu := c.TotalCredits, c.TotalUsage
				bal := tc - tu
				if !math.IsNaN(tc) && !math.IsInf(tc, 0) &&
					!math.IsNaN(tu) && !math.IsInf(tu, 0) &&
					!math.IsNaN(bal) && !math.IsInf(bal, 0) {
					view.TotalCredits = &tc
					view.TotalUsage = &tu
					view.Balance = &bal
				}
			}
			if key := st.snap.Key; key != nil {
				view.Limit = cloneFloatPtr(key.Limit)
				view.LimitRemaining = cloneFloatPtr(key.LimitRemaining)
				view.LimitReset = key.LimitReset
				view.ResetsAt = key.ResetsAt
				view.Usage = cloneFloatPtr(key.Usage)
				view.UsageDaily = cloneFloatPtr(key.UsageDaily)
				view.UsageWeekly = cloneFloatPtr(key.UsageWeekly)
				view.UsageMonthly = cloneFloatPtr(key.UsageMonthly)
				view.IsFreeTier = key.IsFreeTier
			}
		}
	}
	if rejected {
		status = "key rejected"
	}
	if status == "" && view.Balance == nil && len(view.Models) == 0 && !probing &&
		(st == nil || st.snap == nil) && !rejected {
		status = "usage unavailable"
	}
	entry := planUsageEntry{
		Harness:    string(wscred.ProviderOpenRouter),
		Source:     openRouterUsageSource,
		Status:     status,
		AsOf:       asOf,
		Windows:    []planUsageWindow{},
		OpenRouter: view,
	}
	entry.Group = openRouterSlotID(fp)
	if eligible && !rejected {
		entry.Windows = s.openRouterQuotaWindowsLocked(fp, nowMs)
	}
	if shared {
		entry.AccountLabel = creds.masked
	}
	if probing && (st == nil || st.snap == nil) && len(view.Models) == 0 {
		entry.Pending = true
	}
	var quotaHistory *planUsageHistoryProjection
	if includeHistory && len(entry.Windows) > 0 {
		quotaHistory = s.openRouterQuotaHistoryLocked(entry, nowMs)
	}
	return openRouterKeySlot{
		QuotaHistory: quotaHistory,
		ID:           openRouterSlotID(fp),
		Shared:       shared,
		PiSlots:      piSlots,
		ActivePiSlot: activePiSlot,
		Entry:        entry,
		History:      s.openRouterKeyHistoryLocked(fp, cost, nowMs, includeHistory),
	}
}

// refreshPiOpenRouter signals the bounded background Pi credential discovery
// and probe refresh. It never reads credentials or blocks on network I/O.
func (d *Daemon) refreshPiOpenRouter() {
	d.refreshPiOpenRouterWithRefresh(false)
}

func (d *Daemon) refreshPiOpenRouterWithRefresh(force bool) {
	if d == nil || d.planUsage == nil {
		return
	}
	s := d.planUsage
	storeAny := d.openRouterProbeStoreAny()
	if storeAny == nil {
		return
	}
	_, hasFP := storeAny.(openRouterFingerprintStore)
	_, hasPi := storeAny.(openRouterPiProbeStore)
	if !hasFP && !hasPi {
		return
	}
	if force {
		// Viewer-forced refresh drops the warm credential cache (file reads
		// only) only when a lazy one-minute discovery is actually due, so an
		// external rotation is picked up by the discovery pass below.
		// Repeated forced polls inside that window keep the warm cache
		// untouched, and ordinary polls never invalidate it (an ordinary
		// pass whose one-minute window has elapsed re-reads credentials
		// directly instead; see runPiOpenRouterDiscoveryPass).
		s.mu.Lock()
		k := s.openRouterKeyed
		due := k == nil || k.lastDiscovery.IsZero() || !s.nowTime().Before(k.lastDiscovery.Add(piOpenRouterRefreshInterval))
		s.mu.Unlock()
		if due {
			piSlotProviders.invalidateAll()
		}
	}
	if hasFP {
		s.refreshOpenRouter()
	}
	discover := func() piOpenRouterDiscovery { return d.piOpenRouterDiscovery() }
	s.signalPiOpenRouterRefresh(discover, storeAny, force)
	s.installPiOpenRouterListener()
}

// piDiscoveryDueLocked reports whether a Pi discovery pass is warranted:
// forced by a viewer, never run, invalidated since the last pass, or the
// lazy one-minute external-rotation window has elapsed since the last
// pass. The interval is honored lazily on viewer request only; there is
// no autonomous timer. It assumes s.mu is held.
func (s *planUsageStore) piDiscoveryDueLocked(k *openRouterKeyedState, force bool) bool {
	if force || k.lastDiscovery.IsZero() {
		return true
	}
	if k.discoveryEpoch != piSlotProviders.currentEpoch() {
		return true
	}
	return !s.nowTime().Before(k.lastDiscovery.Add(piOpenRouterRefreshInterval))
}

func (s *planUsageStore) signalPiOpenRouterRefresh(discover func() piOpenRouterDiscovery, storeAny any, force bool) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	k := s.ensureOpenRouterKeyedLocked()
	if k.store == nil && storeAny != nil {
		k.store = storeAny
	}
	if discover != nil {
		k.discover = discover
	}
	if !s.piDiscoveryDueLocked(k, force) {
		s.mu.Unlock()
		return
	}
	if force {
		k.discoveryForce = true
	}
	if k.workerWake == nil {
		k.workerWake = make(chan struct{}, 1)
	}
	if k.workerStop == nil {
		k.workerStop = make(chan struct{})
	}
	if !k.workerStarted {
		k.workerStarted = true
		k.workerDone = make(chan struct{})
		ctx := s.lifetimeCtx
		stop, done := k.workerStop, k.workerDone
		go s.runPiOpenRouterWorker(k, ctx, stop, done)
	}
	if k.refreshPending == 0 {
		k.refreshPending = 1
		s.probes.Add(1)
	}
	select {
	case k.workerWake <- struct{}{}:
	default:
	}
	s.mu.Unlock()
}

func (s *planUsageStore) installPiOpenRouterListener() {
	if s == nil {
		return
	}
	s.mu.Lock()
	k := s.openRouterKeyed
	if k == nil || k.listenerDone || k.listenerCancel != nil {
		s.mu.Unlock()
		return
	}
	k.listenerDone = true
	s.mu.Unlock()
	cancel := piSlotProviders.addListener(func() {
		s.mu.Lock()
		if !s.closed {
			if k := s.openRouterKeyed; k != nil && k.workerWake != nil {
				select {
				case k.workerWake <- struct{}{}:
				default:
				}
			}
		}
		s.mu.Unlock()
	})
	s.mu.Lock()
	if s.openRouterKeyed != nil {
		if s.openRouterKeyed.listenerCancel == nil && !s.closed {
			s.openRouterKeyed.listenerCancel = cancel
			cancel = nil
		}
	}
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *planUsageStore) runPiOpenRouterWorker(k *openRouterKeyedState, ctx context.Context, stop <-chan struct{}, done chan struct{}) {
	defer func() {
		s.mu.Lock()
		pending := 0
		if kk := s.openRouterKeyed; kk != nil && kk == k {
			pending = kk.refreshPending
			kk.refreshPending = 0
		}
		s.mu.Unlock()
		for i := 0; i < pending; i++ {
			s.probes.Done()
		}
		if done != nil {
			close(done)
		}
	}()
	if ctx == nil {
		ctx = context.Background()
	}
	// No autonomous timer: the one-minute external-rotation window is
	// honored lazily by piDiscoveryDueLocked on viewer-driven signals.
	// Login/logout invalidations still wake discovery through the
	// listener, but a pass schedules network probes only for a
	// viewer-driven refresh (see runPiOpenRouterDiscoveryPass), and no
	// wake is ever drained here, so a viewer wake can never be stolen.
	for {
		select {
		case <-ctx.Done():
			return
		case <-stop:
			return
		case <-k.workerWake:
		}
		if ctx.Err() != nil {
			return
		}
		s.runPiOpenRouterDiscoveryPass(k, ctx)
	}
}

func (s *planUsageStore) runPiOpenRouterDiscoveryPass(k *openRouterKeyedState, ctx context.Context) {
	s.mu.Lock()
	if s.closed {
		pending := k.refreshPending
		k.refreshPending = 0
		k.discoveryForce = false
		s.mu.Unlock()
		for i := 0; i < pending; i++ {
			s.probes.Done()
		}
		return
	}
	pending := k.refreshPending
	k.refreshPending = 0
	forced := k.discoveryForce
	k.discoveryForce = false
	// A pass that runs because the lazy one-minute window elapsed since
	// the previous pass must not trust the warm slot cache: an external
	// credential rotation may not have invalidated it. Such a pass
	// re-reads each auth.json directly and re-primes the cache at the
	// captured epoch (no epoch bump, so remembered slot identities stay
	// valid while the pass runs). Passes due for other reasons (first
	// pass, epoch invalidation) keep the warm-cache snapshot path.
	coldReads := !k.lastDiscovery.IsZero() && !s.nowTime().Before(k.lastDiscovery.Add(piOpenRouterRefreshInterval))
	epoch := piSlotProviders.currentEpoch()
	if !forced && !s.piDiscoveryDueLocked(k, false) {
		s.mu.Unlock()
		for i := 0; i < pending; i++ {
			s.probes.Done()
		}
		return
	}
	discover := k.discover
	k.discovering = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		k.discovering = false
		s.mu.Unlock()
		for i := 0; i < pending; i++ {
			s.probes.Done()
		}
	}()
	if ctx.Err() != nil || discover == nil {
		return
	}
	discovery := discover()
	infos := map[string]piOpenRouterSlotInfo{}
	for _, target := range discovery.slots {
		if ctx.Err() != nil {
			return
		}
		var snap wscred.PiSlotSnapshot
		var ok bool
		if coldReads {
			if raw, err := wscred.ReadPiSlotSnapshot(target.dir); err == nil {
				snap, ok = piSlotSnapshotWithNames(raw), true
				piSlotProviders.primeAtEpoch(target.dir, raw, epoch)
			}
		} else {
			snap, ok = piSlotProviders.snapshot(target.dir)
		}
		if !ok {
			continue
		}
		if !piSnapshotHasOpenRouterProvider(snap) {
			continue
		}
		infos[target.slotID] = piOpenRouterSlotInfo{
			slotID:      target.slotID,
			dir:         target.dir,
			fingerprint: snap.Fingerprint,
			expiry:      snap.OpenRouterExpiry,
			epoch:       epoch,
		}
	}
	if piSlotProviders.currentEpoch() != epoch || ctx.Err() != nil {
		return
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if piSlotProviders.currentEpoch() != epoch {
		s.mu.Unlock()
		return
	}
	k = s.ensureOpenRouterKeyedLocked()
	k.slots = infos
	k.discoveryEpoch = epoch
	k.lastDiscovery = s.nowTime()
	// Network probes are scheduled only for a viewer-driven refresh: a
	// pending count captured at pass start, or one that arrived while
	// discovery ran (a subsequent viewer after an idle invalidation).
	// Idle listener-triggered passes (login/logout with no viewer) only
	// refresh remembered slot identity; the next viewer poll schedules
	// probes through the cached path. Launches keep the probe debounce.
	viewerDriven := pending > 0 || k.refreshPending > 0
	activeFP := map[string]bool{}
	if k.sharedConfig && k.sharedFP != "" {
		activeFP[k.sharedFP] = true
	}
	var launches []func()
	seen := map[string]bool{}
	if k.sharedConfig && !k.sharedRejected && k.sharedFP != "" {
		seen[k.sharedFP] = true
	}
	ids := make([]string, 0, len(infos))
	for id := range infos {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		info := infos[id]
		if info.fingerprint == "" {
			continue
		}
		activeFP[info.fingerprint] = true
		if !viewerDriven {
			continue
		}
		if info.fingerprint == k.sharedFP && k.sharedConfig {
			if k.sharedRejected || seen[info.fingerprint] {
				continue
			}
			seen[info.fingerprint] = true
			if launch := s.scheduleOpenRouterProbeLocked(info.fingerprint, openRouterProbeTarget{shared: true}, false); launch != nil {
				launches = append(launches, launch)
			}
			continue
		}
		if !info.eligibleAt(s.nowTime()) {
			continue
		}
		if seen[info.fingerprint] {
			continue
		}
		seen[info.fingerprint] = true
		if launch := s.scheduleOpenRouterProbeLocked(info.fingerprint, openRouterProbeTarget{dir: info.dir, slotID: id, expiry: info.expiry}, false); launch != nil {
			launches = append(launches, launch)
		}
	}
	if k.sharedConfig && !k.sharedRejected && k.sharedFP != "" {
		activeFP[k.sharedFP] = true
	}
	for fp, st := range k.keys {
		if st.probing || activeFP[fp] {
			continue
		}
		delete(k.keys, fp)
	}
	s.mu.Unlock()
	for _, launch := range launches {
		launch()
	}
}
