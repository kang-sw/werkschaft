package wsdashboard

import "time"

// Bounded RAM residency for OpenRouter quota history in SQLite mode.
// Startup keeps only per-slot metadata (openRouterQuotaSlotMeta: count,
// oldest/newest columns, one window) plus markers; sample bodies are read
// lazily for the single requested slot and only the projected samples are
// cached, in openRouterQuotaViews. File (non-SQLite) mode keeps its whole
// fallback series as before — it is already lazy and explicit.
//
// Bounds are by fixed sanitized sample shapes: a cached projection holds
// planUsageSample values only (no raw bodies/fields), capped by key count,
// by total sample count, and by an explicit estimated byte budget. Eviction
// is per-slot LRU (plus idle expiry from the existing daemon prune tick),
// so one key's append or eviction never invalidates another key's hot view.
const (
	// openRouterQuotaMaxViews bounds distinct cached slot projections.
	openRouterQuotaMaxViews = 8
	// openRouterQuotaMaxCachedSamples bounds total projected samples held
	// across all views.
	openRouterQuotaMaxCachedSamples = 16384
	// openRouterQuotaCachedSampleBytes is the per-sample planning estimate
	// (fixed shape: short fixed strings plus three numbers) used for the
	// byte budget below.
	openRouterQuotaCachedSampleBytes = 160
	// openRouterQuotaMaxCachedBytes is the explicit aggregate byte budget
	// for cached projections (2.5 MiB at the planning estimate).
	openRouterQuotaMaxCachedBytes = openRouterQuotaMaxCachedSamples * openRouterQuotaCachedSampleBytes
	// openRouterQuotaViewIdleTTL is how long a cached projection may sit
	// unused before the daemon prune tick drops it (RAM only, no writes).
	openRouterQuotaViewIdleTTL = time.Hour
)

// openRouterQuotaSlotMeta is the minimal retained metadata for one slot in
// SQLite mode: enough for the ordering guard, the expiry heap, and the
// per-slot cap, without any sample bodies.
type openRouterQuotaSlotMeta struct {
	count      int64
	oldestAsOf int64
	hasOldest  bool
	// newest is the newest stored sample's window (sample-derived, never
	// overwritten by an ineligible marker); hasNewest mirrors count > 0.
	newest    planUsageWindow
	hasNewest bool
}

func openRouterQuotaViewBytes(samples []planUsageSample) int64 {
	return int64(len(samples)) * openRouterQuotaCachedSampleBytes
}

// cacheOpenRouterQuotaViewLocked stores one slot projection under the key
// and total bounds, evicting least-recently-used other slots first. A
// projection that alone exceeds the total bound is returned to its caller
// but not retained. Caller holds s.mu; nowMs is the caller's source/viewer
// clock already in hand (no new clock read).
func (s *planUsageStore) cacheOpenRouterQuotaViewLocked(slot string, view openRouterQuotaView, nowMs int64) {
	if s == nil || slot == "" {
		return
	}
	samples := view.proj
	n := 0
	if samples != nil {
		n = len(samples.Samples)
	}
	if samples == nil || n > openRouterQuotaMaxCachedSamples || openRouterQuotaViewBytes(samples.Samples) > openRouterQuotaMaxCachedBytes {
		return
	}
	if s.openRouterQuotaViews == nil {
		s.openRouterQuotaViews = map[string]openRouterQuotaView{}
	}
	delete(s.openRouterQuotaViews, slot)
	for len(s.openRouterQuotaViews) > 0 {
		if len(s.openRouterQuotaViews) < openRouterQuotaMaxViews && s.openRouterQuotaCachedSamplesLocked()+n <= openRouterQuotaMaxCachedSamples {
			break
		}
		s.evictOldestOpenRouterQuotaViewLocked()
	}
	s.openRouterQuotaViewSeq++
	view.order = s.openRouterQuotaViewSeq
	view.lastUsedMs = nowMs
	s.openRouterQuotaViews[slot] = view
}

func (s *planUsageStore) openRouterQuotaCachedSamplesLocked() int {
	total := 0
	for _, v := range s.openRouterQuotaViews {
		if v.proj != nil {
			total += len(v.proj.Samples)
		}
	}
	return total
}

func (s *planUsageStore) evictOldestOpenRouterQuotaViewLocked() {
	oldestSlot := ""
	var oldestOrder uint64
	for slot, v := range s.openRouterQuotaViews {
		if oldestSlot == "" || v.order < oldestOrder {
			oldestSlot, oldestOrder = slot, v.order
		}
	}
	if oldestSlot != "" {
		delete(s.openRouterQuotaViews, oldestSlot)
	}
}

// touchOpenRouterQuotaViewLocked marks a cache hit recently used.
func (s *planUsageStore) touchOpenRouterQuotaViewLocked(slot string, nowMs int64) {
	if v, ok := s.openRouterQuotaViews[slot]; ok {
		s.openRouterQuotaViewSeq++
		v.order = s.openRouterQuotaViewSeq
		v.lastUsedMs = nowMs
		s.openRouterQuotaViews[slot] = v
	}
}

// invalidateOpenRouterQuotaViewLocked drops one slot's cached projection;
// other slots stay hot.
func (s *planUsageStore) invalidateOpenRouterQuotaViewLocked(slot string) {
	delete(s.openRouterQuotaViews, slot)
}

// evictIdleOpenRouterQuotaViewsLocked drops projections unused for longer
// than openRouterQuotaViewIdleTTL. It is called from the existing daemon
// prune tick: RAM only, no disk writes, no new timer or polling. A
// non-positive nowMs (tests without a clock) evicts nothing.
func (s *planUsageStore) evictIdleOpenRouterQuotaViewsLocked(nowMs int64) {
	if s == nil || nowMs <= 0 {
		return
	}
	ttl := int64(openRouterQuotaViewIdleTTL / time.Millisecond)
	for slot, v := range s.openRouterQuotaViews {
		if v.lastUsedMs > 0 && nowMs-v.lastUsedMs > ttl {
			delete(s.openRouterQuotaViews, slot)
		}
	}
}
