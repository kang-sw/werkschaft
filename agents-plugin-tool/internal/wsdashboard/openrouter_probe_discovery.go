package wsdashboard

import (
	"context"
	"math"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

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
