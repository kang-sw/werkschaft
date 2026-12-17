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
}

type openRouterKeyState struct {
	snap         *wscred.OpenRouterUsageSnapshot
	status       string
	verification string
	checkedAt    int64
	rejected     bool
	lastProbe    time.Time
	probing      bool
	inflight     chan struct{}
	lastErr      error
	prevCredits  float64
	hasPrevCred  bool
}

type piOpenRouterSlotInfo struct {
	slotID      string
	dir         string
	fingerprint string
	apiKey      bool
	epoch       uint64
}

type piOpenRouterSlotTarget struct {
	slotID string
	dir    string
}

type piOpenRouterDiscovery struct {
	slots        []piOpenRouterSlotTarget
	activePiSlot string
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
	if fp := k.sharedFP; fp != "" {
		if st := k.keys[fp]; st != nil && !st.probing {
			clearOpenRouterKeyStateLocked(st)
		}
	}
	k.sharedGen = gen
}

func (s *planUsageStore) syncOpenRouterSharedLocked(c openRouterSlotCredentials) {
	k := s.ensureOpenRouterKeyedLocked()
	if c.keyed && k.sharedGen != c.gen {
		if fp := k.sharedFP; fp != "" {
			if st := k.keys[fp]; st != nil && !st.probing {
				clearOpenRouterKeyStateLocked(st)
			}
		}
		k.sharedGen = c.gen
	}
	k.sharedFP = c.fp
	k.sharedGen = c.gen
	k.sharedConfig = c.configured
	k.sharedRejected = c.rejected
	k.sharedMasked = c.masked
	if c.keyed && c.configured && c.rejected && c.fp != "" {
		st := s.ensureOpenRouterKeyStateLocked(k, c.fp)
		if !st.probing {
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

func piSnapshotHasOpenRouterAPIKey(snap wscred.PiSlotSnapshot) bool {
	for _, p := range snap.Providers {
		if p.ID == string(wscred.ProviderOpenRouter) && p.Type == "api_key" {
			return true
		}
	}
	return false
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
		if k := st.snap.Key; k != nil && k.LimitRemaining != nil {
			v := *k.LimitRemaining
			if !math.IsNaN(v) && !math.IsInf(v, 0) {
				out.LimitRemaining = &v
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
	return clonePiOpenRouterSummary(openRouterKeySummaryLocked(k.keys[fp]))
}

func (d *Daemon) piOpenRouterSummaryForFingerprint(fp string, apiKey bool) *wscred.PiOpenRouterSummary {
	if !apiKey {
		return nil
	}
	if d == nil || d.planUsage == nil {
		return &wscred.PiOpenRouterSummary{Verification: openRouterVerificationUnverified}
	}
	return d.planUsage.openRouterSummaryForFingerprint(fp)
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
}

func (s *planUsageStore) forgetPiOpenRouterSlot(slotID, dir string) {
	if s == nil || slotID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forgetPiOpenRouterSlotLocked(slotID, dir)
}

func (s *planUsageStore) notePiOpenRouterSlot(slotID, dir, fp string, apiKey bool, epoch uint64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := s.ensureOpenRouterKeyedLocked()
	if prev, ok := k.slots[slotID]; ok && prev.fingerprint != "" && prev.fingerprint != fp {
		inUse := prev.fingerprint == k.sharedFP
		for id, info := range k.slots {
			if id != slotID && info.apiKey && info.fingerprint == prev.fingerprint {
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
	k.slots[slotID] = piOpenRouterSlotInfo{slotID: slotID, dir: dir, fingerprint: fp, apiKey: apiKey, epoch: epoch}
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
		if !piSnapshotHasOpenRouterAPIKey(raw) || raw.Fingerprint == "" {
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
		summary := openRouterSummaryFromProbe(usage, perr)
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
	s.notePiOpenRouterSlot(slotID, dir, snap.Fingerprint, true, epoch)
	return s.recheckPiOpenRouterProbe(ctx, snap.Fingerprint, openRouterProbeTarget{dir: dir, slotID: slotID})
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
	for _, id := range ids {
		info := k.slots[id]
		if !info.apiKey || info.fingerprint == "" || seen[info.fingerprint] {
			continue
		}
		if info.fingerprint == k.sharedFP && k.sharedConfig {
			continue
		}
		seen[info.fingerprint] = true
		if launch := s.scheduleOpenRouterProbeLocked(info.fingerprint, openRouterProbeTarget{dir: info.dir, slotID: id}, force); launch != nil {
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

func revalidatePiOpenRouterTarget(fp string, target openRouterProbeTarget) error {
	if target.dir == "" {
		return wscred.ErrNotConfigured
	}
	got, err := wscred.ReadPiOpenRouterFingerprint(target.dir)
	if err != nil {
		return err
	}
	if got == "" {
		return wscred.ErrNotConfigured
	}
	if got != fp {
		return wscred.ErrOpenRouterFingerprintMismatch
	}
	return nil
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
	if st.probing {
		ch := st.inflight
		var lifeDone <-chan struct{}
		if s.lifetimeCtx != nil {
			lifeDone = s.lifetimeCtx.Done()
		}
		s.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-lifeDone:
			return nil, context.Canceled
		}
		if !target.shared {
			if verr := revalidatePiOpenRouterTarget(fp, target); verr != nil {
				piSlotProviders.invalidate(target.dir)
				s.forgetPiOpenRouterSlot(target.slotID, target.dir)
				return nil, verr
			}
		}
		s.mu.Lock()
		summary := clonePiOpenRouterSummary(openRouterKeySummaryLocked(st))
		err := st.lastErr
		s.mu.Unlock()
		return summary, err
	}
	st, started := s.startOpenRouterProbeLocked(fp, target, true)
	if !started {
		s.mu.Unlock()
		return nil, errors.New("OpenRouter probe unavailable")
	}
	sharedGen := k.sharedGen
	s.mu.Unlock()

	s.executeOpenRouterProbeWithContext(ctx, fp, target, st, sharedGen)
	s.probes.Done()

	s.mu.Lock()
	summary := clonePiOpenRouterSummary(openRouterKeySummaryLocked(st))
	err := st.lastErr
	s.mu.Unlock()
	return summary, err
}

func (s *planUsageStore) executeOpenRouterProbeWithContext(ctx context.Context, fp string, target openRouterProbeTarget, st *openRouterKeyState, launchSharedGen uint64) {
	probeCtx, cancel := s.newOpenRouterProbeContext(ctx)
	defer cancel()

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
				clearOpenRouterKeyStateLocked(st)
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
				s.forgetPiOpenRouterSlotLocked(target.slotID, target.dir)
			}
			clearOpenRouterKeyStateLocked(st)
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
		if !target.shared {
			piSlotProviders.invalidate(target.dir)
		}
		s.mu.Lock()
		if !s.closed {
			if !target.shared {
				s.forgetPiOpenRouterSlotLocked(target.slotID, target.dir)
			}
			st.snap = nil
			st.status = ""
			st.verification = openRouterVerificationUnverified
			st.checkedAt = 0
			st.rejected = false
			st.lastProbe = time.Time{}
			st.lastErr = err
			st.prevCredits = 0
			st.hasPrevCred = false
			if k := s.openRouterKeyed; k != nil && k.sharedFP == fp && k.sharedConfig && !k.sharedRejected {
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
	if !s.closedOrLifetimeCanceled() && !errors.Is(err, context.Canceled) {
		storeAny := s.credentialStoreAny()
		if target.shared {
			if _, ok := storeAny.(openRouterMetaStore); ok {
				cur := readOpenRouterSharedCredentials(storeAny)
				if !cur.resolved || !cur.configured || cur.fp != fp || cur.gen != launchSharedGen {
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
			got, ferr := wscred.ReadPiOpenRouterFingerprint(target.dir)
			if ferr != nil {
				piSlotProviders.invalidate(target.dir)
				s.forgetPiOpenRouterSlot(target.slotID, target.dir)
				abort(ferr, true)
				return
			}
			if got == "" {
				piSlotProviders.invalidate(target.dir)
				s.forgetPiOpenRouterSlot(target.slotID, target.dir)
				abort(wscred.ErrNotConfigured, true)
				return
			}
			if got != fp {
				piSlotProviders.invalidate(target.dir)
				s.forgetPiOpenRouterSlot(target.slotID, target.dir)
				abort(wscred.ErrOpenRouterFingerprintMismatch, true)
				return
			}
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
	st.lastProbe = now
	st.lastErr = nil
	mirrorShared := k.sharedFP == fp && k.sharedConfig && !k.sharedRejected
	if mirrorShared && !target.shared {
		mirrorShared = sharedMirrorOK
	}
	pruneBefore := werkRetentionCutoffMs(now.UnixMilli())

	switch {
	case err == nil:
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
	slots, unattributed, _ := s.openRouterRailProjectionForActive(nowMs, includeHistory, s.activePiOpenRouterSlot())
	return slots, unattributed
}

func (s *planUsageStore) activePiOpenRouterSlot() string {
	if s != nil && s.accountSlots != nil {
		if active, _ := s.accountSlots.ActiveSlotState(piRPCHarnessName); active != "" {
			return wscred.NormalizeAccountSlotID(active)
		}
	}
	return wscred.DefaultAccountSlotID
}

func (s *planUsageStore) openRouterRailProjectionForActive(nowMs int64, includeHistory bool, activePiSlot string) ([]openRouterKeySlot, *openRouterUnattributed, bool) {
	if s == nil {
		return []openRouterKeySlot{}, nil, false
	}
	creds := s.readOpenRouterSlotCredentials()
	activePiSlot = wscred.NormalizeAccountSlotID(activePiSlot)
	if activePiSlot == "" {
		activePiSlot = wscred.DefaultAccountSlotID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return []openRouterKeySlot{}, nil, creds.keyed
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
		cacheEpoch := piSlotProviders.currentEpoch()
		if k := s.openRouterKeyed; k != nil && len(k.slots) > 0 {
			ids := make([]string, 0, len(k.slots))
			for id := range k.slots {
				ids = append(ids, id)
			}
			sort.Strings(ids)
			for _, id := range ids {
				info := k.slots[id]
				if !info.apiKey || info.fingerprint == "" || info.epoch != cacheEpoch {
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
		for _, g := range groups {
			cost, ok := costs[g.fp]
			if !ok {
				cost = openRouterUnattributed{}
			}
			slots = append(slots, s.openRouterKeySlotLocked(g.fp, g.shared, g.piSlots, g.activePiSlot, cost, creds, nowMs, includeHistory))
		}
	}
	if slots == nil {
		slots = []openRouterKeySlot{}
	}
	var unattributed *openRouterUnattributed
	if u, ok := costs[openRouterUnattributedKey]; ok && (len(u.Usage.Models) > 0 || u.History != nil) {
		cp := u
		unattributed = &cp
	}
	return slots, unattributed, creds.keyed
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
	rejected := shared && creds.rejected
	status := ""
	probing := false
	if st != nil {
		probing = st.probing
		rejected = rejected || st.rejected
		status = st.status
		if st.snap != nil && !rejected {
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
	if shared {
		entry.AccountLabel = creds.masked
	}
	if probing && (st == nil || st.snap == nil) && len(view.Models) == 0 {
		entry.Pending = true
	}
	return openRouterKeySlot{
		ID:           openRouterSlotID(fp),
		Shared:       shared,
		PiSlots:      piSlots,
		ActivePiSlot: activePiSlot,
		Entry:        entry,
		History:      s.openRouterKeyHistoryLocked(fp, cost, nowMs, includeHistory),
	}
}

func (d *Daemon) piOpenRouterDiscovery() piOpenRouterDiscovery {
	out := piOpenRouterDiscovery{activePiSlot: wscred.DefaultAccountSlotID}
	if d == nil {
		return out
	}
	ids := []string{wscred.DefaultAccountSlotID}
	if d.accountSlots != nil {
		views := d.accountSlots.Slots(piRPCHarnessName)
		if len(views) > 0 {
			ids = ids[:0]
			for _, v := range views {
				ids = append(ids, v.ID)
			}
		}
		if active, _ := d.accountSlots.ActiveSlotState(piRPCHarnessName); active != "" {
			out.activePiSlot = active
		}
	}
	sort.Strings(ids)
	seen := map[string]bool{}
	for _, id := range ids {
		id = wscred.NormalizeAccountSlotID(id)
		if seen[id] {
			continue
		}
		seen[id] = true
		if dir, ok := d.piSlotDir(id); ok && dir != "" {
			out.slots = append(out.slots, piOpenRouterSlotTarget{slotID: id, dir: dir})
		}
	}
	return out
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
	if hasFP {
		s.refreshOpenRouter()
	}
	discover := func() piOpenRouterDiscovery { return d.piOpenRouterDiscovery() }
	s.signalPiOpenRouterRefresh(discover, storeAny, force)
	s.installPiOpenRouterListener()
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
	epoch := piSlotProviders.currentEpoch()
	need := force || k.lastDiscovery.IsZero() || k.discoveryEpoch != epoch
	if !need {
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
	ticker := time.NewTicker(piOpenRouterRefreshInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-stop:
			return
		case <-k.workerWake:
		case <-ticker.C:
			piSlotProviders.invalidateAll()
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
	epoch := piSlotProviders.currentEpoch()
	need := forced || k.lastDiscovery.IsZero() || k.discoveryEpoch != epoch
	if !need {
		s.mu.Unlock()
		for i := 0; i < pending; i++ {
			s.probes.Done()
		}
		return
	}
	discover := k.discover
	s.mu.Unlock()
	defer func() {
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
		snap, ok := piSlotProviders.snapshot(target.dir)
		if !ok {
			continue
		}
		apiKey := piSnapshotHasOpenRouterAPIKey(snap)
		if !apiKey {
			continue
		}
		infos[target.slotID] = piOpenRouterSlotInfo{
			slotID:      target.slotID,
			dir:         target.dir,
			fingerprint: snap.Fingerprint,
			apiKey:      true,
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
		if !info.apiKey || info.fingerprint == "" {
			continue
		}
		activeFP[info.fingerprint] = true
		if seen[info.fingerprint] {
			continue
		}
		seen[info.fingerprint] = true
		if info.fingerprint == k.sharedFP && k.sharedConfig {
			if k.sharedRejected {
				continue
			}
			if launch := s.scheduleOpenRouterProbeLocked(info.fingerprint, openRouterProbeTarget{shared: true}, false); launch != nil {
				launches = append(launches, launch)
			}
			continue
		}
		if launch := s.scheduleOpenRouterProbeLocked(info.fingerprint, openRouterProbeTarget{dir: info.dir, slotID: id}, false); launch != nil {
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
