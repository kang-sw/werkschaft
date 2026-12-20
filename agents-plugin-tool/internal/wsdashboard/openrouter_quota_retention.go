package wsdashboard

import (
	"container/heap"
	"context"
	"encoding/json"
	"path/filepath"
	"sort"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// Dedicated OpenRouter weekly-quota history state. Series are canonical in
// memory; markers are ineligible high-water entries (SQLite latest-usage
// under source "openrouter", or quota_watermarks in the fallback file).
// Guarded by planUsageStore.mu.
type openRouterQuotaState struct {
	openRouterQuotaHist planUsageHistoryMemo
	// openRouterQuotaSeries is the file-mode (non-SQLite) resident series.
	// SQLite mode never retains it; per-slot metadata plus the bounded
	// view cache (openrouter_quota_cache.go) replace it there.
	openRouterQuotaSeries      map[string][]planUsageHistoryRecord
	openRouterQuotaLatest      map[string]planUsageWindow
	openRouterQuotaLoaded      bool
	openRouterQuotaMarkers     map[string]int64
	openRouterQuotaPendingSeqs []int64
	openRouterQuotaExpiry      openRouterQuotaExpiryHeap
	openRouterQuotaExpiryIdx   map[string]*openRouterQuotaExpiryEntry
	openRouterQuotaViews       map[string]openRouterQuotaView
	// SQLite-mode startup metadata and lazy-load failure isolation.
	openRouterQuotaMeta    map[string]openRouterQuotaSlotMeta
	openRouterQuotaFailed  map[string]bool
	openRouterQuotaSeeded  bool
	openRouterQuotaViewSeq uint64
}

type openRouterQuotaView struct {
	rev        uint64
	reset      int64
	asOf       int64
	until      int64
	proj       *planUsageHistoryProjection
	lastUsedMs int64
	order      uint64
}

const openRouterQuotaWatermarkField = "quota_watermarks"

// One indexed heap node per slot, keyed on the earlier of its oldest
// sample's 35d expiry and its active marker's 30m expiry. Updating a
// slot's key fixes its node in place, so repeated markers and dropped
// over-cap samples never accumulate tombstones.
type openRouterQuotaExpiryEntry struct {
	slot string
	at   int64
	idx  int
}

type openRouterQuotaExpiryHeap []*openRouterQuotaExpiryEntry

func (h openRouterQuotaExpiryHeap) Len() int { return len(h) }
func (h openRouterQuotaExpiryHeap) Less(i, j int) bool {
	if h[i].at != h[j].at {
		return h[i].at < h[j].at
	}
	return h[i].slot < h[j].slot
}
func (h openRouterQuotaExpiryHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].idx, h[j].idx = i, j
}
func (h *openRouterQuotaExpiryHeap) Push(v any) {
	e := v.(*openRouterQuotaExpiryEntry)
	e.idx = len(*h)
	*h = append(*h, e)
}
func (h *openRouterQuotaExpiryHeap) Pop() any {
	old := *h
	n := len(old)
	e := old[n-1]
	old[n-1] = nil
	e.idx = -1
	*h = old[:n-1]
	return e
}

func (s *planUsageStore) openRouterQuotaExpiryAtLocked(slot string) (int64, bool) {
	var at int64
	ok := false
	if s.meta != nil {
		if m, held := s.openRouterQuotaMeta[slot]; held && m.hasOldest {
			at, ok = m.oldestAsOf+planUsageHistoryAge.Milliseconds(), true
		}
	} else if series := s.openRouterQuotaSeries[slot]; len(series) > 0 {
		at, ok = series[0].Sample.AsOf+planUsageHistoryAge.Milliseconds(), true
	}
	if marker, marked := s.openRouterQuotaMarkers[slot]; marked {
		if cand := marker + openRouterQuotaMaxAgeMs; !ok || cand < at {
			at, ok = cand, true
		}
	}
	return at, ok
}

func (s *planUsageStore) refreshOpenRouterQuotaExpiryLocked(slot string) {
	at, ok := s.openRouterQuotaExpiryAtLocked(slot)
	entry, held := s.openRouterQuotaExpiryIdx[slot]
	if !ok {
		if held {
			heap.Remove(&s.openRouterQuotaExpiry, entry.idx)
			delete(s.openRouterQuotaExpiryIdx, slot)
		}
		return
	}
	if held {
		entry.at = at
		heap.Fix(&s.openRouterQuotaExpiry, entry.idx)
		return
	}
	if s.openRouterQuotaExpiryIdx == nil {
		s.openRouterQuotaExpiryIdx = map[string]*openRouterQuotaExpiryEntry{}
	}
	entry = &openRouterQuotaExpiryEntry{slot: slot, at: at}
	s.openRouterQuotaExpiryIdx[slot] = entry
	heap.Push(&s.openRouterQuotaExpiry, entry)
}

// expireOpenRouterQuotaLocked drops every due sample prefix and marker,
// oldest slot first. It returns seqs whose SQLite rows still need deleting.
// A slot whose expiry query fails makes no progress and stops the sweep
// (its heap node is restored), so a later completion retries it.
func (s *planUsageStore) expireOpenRouterQuotaLocked(nowMs int64) []int64 {
	var seqs []int64
	for len(s.openRouterQuotaExpiry) > 0 && s.openRouterQuotaExpiry[0].at < nowMs {
		entry := heap.Pop(&s.openRouterQuotaExpiry).(*openRouterQuotaExpiryEntry)
		delete(s.openRouterQuotaExpiryIdx, entry.slot)
		slotSeqs, progressed := s.expireOpenRouterQuotaSlotLocked(entry.slot, nowMs)
		seqs = append(seqs, slotSeqs...)
		s.refreshOpenRouterQuotaExpiryLocked(entry.slot)
		if !progressed {
			break
		}
	}
	return seqs
}

func (s *planUsageStore) expireOpenRouterQuotaSlotLocked(slot string, nowMs int64) ([]int64, bool) {
	if s.meta != nil && s.openRouterQuotaSeeded {
		return s.expireOpenRouterQuotaSlotMetaLocked(slot, nowMs)
	}
	return s.expireOpenRouterQuotaSlotFileLocked(slot, nowMs)
}

// expireOpenRouterQuotaSlotMetaLocked is the SQLite-mode expiry: only this
// slot's due rows are queried (indexed), their seqs queue for the targeted
// MutateUsageHistory delete, and the slot metadata advances. Nothing is
// written here beyond the pre-existing marker-row delete on marker expiry.
func (s *planUsageStore) expireOpenRouterQuotaSlotMetaLocked(slot string, nowMs int64) ([]int64, bool) {
	m, held := s.openRouterQuotaMeta[slot]
	progressed := false
	var seqs []int64
	var refs []wsmeta.OpenRouterQuotaSeqRef
	if held {
		cutoff := nowMs - planUsageHistoryAge.Milliseconds()
		var err error
		refs, err = s.meta.OpenRouterQuotaExpiredSeqs(context.Background(), slot, cutoff)
		if err != nil {
			return nil, false
		}
		// Rows already queued by an earlier sweep are logically dropped;
		// never count or queue them twice (their physical delete is pending).
		if len(s.openRouterQuotaPendingSeqs) > 0 {
			pending := make(map[int64]bool, len(s.openRouterQuotaPendingSeqs))
			for _, seq := range s.openRouterQuotaPendingSeqs {
				pending[seq] = true
			}
			filtered := refs[:0]
			for _, ref := range refs {
				if !pending[ref.Seq] {
					filtered = append(filtered, ref)
				}
			}
			refs = filtered
		}
		if len(refs) > 0 {
			remaining := m.count - int64(len(refs))
			var next []wsmeta.OpenRouterQuotaSeqRef
			if remaining > 0 {
				var err error
				next, err = s.meta.OpenRouterQuotaOldestSeqs(context.Background(), slot, cutoff, true, 1)
				if err != nil || len(next) == 0 {
					// Do not publish a partial logical drop. The heap node is
					// restored by the caller, so a later completion can retry
					// after the metadata/SQLite view is consistent again.
					return nil, false
				}
			}
			progressed = true
			for _, ref := range refs {
				seqs = append(seqs, ref.Seq)
			}
			m.count -= int64(len(refs))
			if m.count < 0 {
				m.count = 0
			}
			if m.count == 0 {
				m.hasOldest, m.hasNewest = false, false
				m.newest = planUsageWindow{}
			} else if remaining > 0 {
				m.oldestAsOf, m.hasOldest = next[0].AsOf, true
			}
			s.openRouterQuotaMeta[slot] = m
			s.invalidateOpenRouterQuotaViewLocked(slot)
		}
	}

	marker, marked := s.openRouterQuotaMarkers[slot]
	markerExpired := marked && marker+openRouterQuotaMaxAgeMs < nowMs
	if markerExpired {
		progressed = true
		delete(s.openRouterQuotaMarkers, slot)
		_ = s.meta.DeleteUsageLatestEntry(context.Background(), openRouterQuotaMarkerSource, slot)
		s.invalidateOpenRouterQuotaViewLocked(slot)
		if w, ok := s.openRouterQuotaLatest[slot]; ok && w.Kind == "" && w.AsOf == marker {
			if m.hasNewest && m.count > 0 {
				s.openRouterQuotaLatest[slot] = m.newest
			} else {
				delete(s.openRouterQuotaLatest, slot)
			}
		}
	} else if len(refs) > 0 {
		if m.count == 0 {
			if w, ok := s.openRouterQuotaLatest[slot]; ok && w.Kind != "" {
				delete(s.openRouterQuotaLatest, slot)
			}
			delete(s.openRouterQuotaMeta, slot)
		}
	}
	if len(refs) > 0 && m.count == 0 && !marked {
		delete(s.openRouterQuotaMeta, slot)
	}
	if len(refs) > 0 && m.count == 0 && markerExpired {
		delete(s.openRouterQuotaMeta, slot)
	}
	return seqs, progressed
}

func (s *planUsageStore) expireOpenRouterQuotaSlotFileLocked(slot string, nowMs int64) ([]int64, bool) {
	var seqs []int64
	changed := false
	series := s.openRouterQuotaSeries[slot]
	drop := 0
	for drop < len(series) && series[drop].Sample.AsOf+planUsageHistoryAge.Milliseconds() < nowMs {
		drop++
	}
	for _, dropped := range series[:drop] {
		if dropped.hasSeq {
			seqs = append(seqs, dropped.seq)
		}
	}
	for i := 0; i < drop; i++ {
		series[i] = planUsageHistoryRecord{}
	}
	if drop > 0 {
		changed = true
		series = series[drop:]
		if len(series) == 0 {
			delete(s.openRouterQuotaSeries, slot)
		} else {
			s.openRouterQuotaSeries[slot] = series
		}
	}

	marker, marked := s.openRouterQuotaMarkers[slot]
	markerExpired := marked && marker+openRouterQuotaMaxAgeMs < nowMs
	if markerExpired {
		delete(s.openRouterQuotaMarkers, slot)
		changed = true
		if s.meta != nil {
			_ = s.meta.DeleteUsageLatestEntry(context.Background(), openRouterQuotaMarkerSource, slot)
		}
		if w, ok := s.openRouterQuotaLatest[slot]; ok && w.Kind == "" && w.AsOf == marker {
			if len(series) > 0 {
				s.openRouterQuotaLatest[slot] = openRouterQuotaWindowFromSample(series[len(series)-1].Sample)
			} else {
				delete(s.openRouterQuotaLatest, slot)
			}
		}
	} else if changed && len(series) == 0 {
		if w, ok := s.openRouterQuotaLatest[slot]; ok && w.Kind != "" {
			delete(s.openRouterQuotaLatest, slot)
		}
	}
	return seqs, true
}

func openRouterQuotaWindowFromSample(sample planUsageSample) planUsageWindow {
	return planUsageWindow{Kind: sample.Kind, Percent: sample.Percent, ResetsAt: sample.ResetsAt, AsOf: sample.AsOf}
}

// applyOpenRouterQuotaMarkersLocked folds persisted high-water markers in.
// A marker at or below the newest sample is obsolete (the sample already
// superseded it) and is cleaned up, never stored.
func (s *planUsageStore) applyOpenRouterQuotaMarkersLocked(markers map[string]int64) {
	for slotID, asOf := range markers {
		if !validOpenRouterQuotaSlotID(slotID) || asOf <= 0 {
			continue
		}
		if s.meta != nil && s.openRouterQuotaSeeded {
			if m, held := s.openRouterQuotaMeta[slotID]; held && m.hasNewest && asOf <= m.newest.AsOf {
				_ = s.meta.DeleteUsageLatestEntry(context.Background(), openRouterQuotaMarkerSource, slotID)
				continue
			}
		} else if series := s.openRouterQuotaSeries[slotID]; len(series) > 0 && asOf <= series[len(series)-1].Sample.AsOf {
			if s.meta != nil {
				_ = s.meta.DeleteUsageLatestEntry(context.Background(), openRouterQuotaMarkerSource, slotID)
			}
			continue
		}
		if current, ok := s.openRouterQuotaMarkers[slotID]; ok && current >= asOf {
			continue
		}
		if s.openRouterQuotaMarkers == nil {
			s.openRouterQuotaMarkers = map[string]int64{}
		}
		s.openRouterQuotaMarkers[slotID] = asOf
		s.setOpenRouterQuotaLatestLocked(slotID, planUsageWindow{AsOf: asOf})
		s.refreshOpenRouterQuotaExpiryLocked(slotID)
	}
}

func (s *planUsageStore) loadOpenRouterQuotaMarkersLocked(snap *wsmeta.Snapshot) {
	if snap == nil {
		return
	}
	latest, ok := snap.LatestUsage[openRouterQuotaMarkerSource]
	if !ok {
		return
	}
	markers := make(map[string]int64, len(latest.Entries))
	for _, e := range latest.Entries {
		var body struct {
			AsOf int64 `json:"asOf"`
		}
		if json.Unmarshal(e.Body, &body) == nil && body.AsOf > 0 {
			markers[e.Key] = body.AsOf
		}
	}
	s.applyOpenRouterQuotaMarkersLocked(markers)
}

func (s *planUsageStore) loadOpenRouterQuotaFileMarkersLocked() {
	raw, ok := s.openRouterQuotaHist.file.Fields[openRouterQuotaWatermarkField]
	if !ok {
		return
	}
	var markers map[string]int64
	if json.Unmarshal(raw, &markers) == nil {
		s.applyOpenRouterQuotaMarkersLocked(markers)
	}
}

// flushOpenRouterQuotaPendingLocked persists queued expiry deletes (SQLite
// only). A failure keeps them queued for the next accepted completion.
func (s *planUsageStore) flushOpenRouterQuotaPendingLocked() bool {
	if s.meta == nil || len(s.openRouterQuotaPendingSeqs) == 0 {
		return true
	}
	if _, err := s.meta.MutateUsageHistory(context.Background(), openRouterQuotaHistoryStoreKey, nil, nil, s.openRouterQuotaPendingSeqs); err != nil {
		return false
	}
	s.openRouterQuotaPendingSeqs = nil
	// No global rev bump: expiry already invalidated each affected slot's
	// view when its seqs were queued, so unrelated slots stay hot.
	return true
}

// noteOpenRouterQuotaMarkerLocked records an active ineligible marker in
// memory and best-effort persists it. In file mode an unreadable fallback
// (not loaded / content error) is never overwritten.
func (s *planUsageStore) noteOpenRouterQuotaMarkerLocked(slotID string, asOf int64) {
	if s.openRouterQuotaMarkers == nil {
		s.openRouterQuotaMarkers = map[string]int64{}
	}
	s.openRouterQuotaMarkers[slotID] = asOf
	s.refreshOpenRouterQuotaExpiryLocked(slotID)
	if s.meta != nil {
		if body, err := json.Marshal(map[string]int64{"asOf": asOf}); err == nil {
			_ = s.meta.PutUsageLatestEntry(context.Background(), openRouterQuotaMarkerSource, slotID, body)
		}
		return
	}
	if s.openRouterQuotaLoaded && s.openRouterQuotaHist.err == nil {
		s.writeOpenRouterQuotaFileLocked("", nil, "")
	}
}

// forgetOpenRouterQuotaMarkerLocked drops a superseded marker in memory and
// (SQLite) its persisted row. Callers invoke it only after the superseding
// sample is durable, so a failed append never loses the marker.
func (s *planUsageStore) forgetOpenRouterQuotaMarkerLocked(slotID string) {
	delete(s.openRouterQuotaMarkers, slotID)
	s.refreshOpenRouterQuotaExpiryLocked(slotID)
	if s.meta != nil {
		_ = s.meta.DeleteUsageLatestEntry(context.Background(), openRouterQuotaMarkerSource, slotID)
	}
}

// writeOpenRouterQuotaFileLocked rewrites the fallback file from the
// in-memory series (candidate replaces candidateSlot's, "" keeps all;
// dropMarker omits one watermark). It refuses when the fallback was never
// loaded or its content verdict is an error: unreadable bytes stay bytes.
func (s *planUsageStore) writeOpenRouterQuotaFileLocked(candidateSlot string, candidate []planUsageHistoryRecord, dropMarker string) bool {
	if s == nil || !s.openRouterQuotaLoaded || s.openRouterQuotaHist.err != nil {
		return false
	}
	slots := make([]string, 0, len(s.openRouterQuotaSeries)+1)
	seen := map[string]bool{}
	for slot := range s.openRouterQuotaSeries {
		seen[slot] = true
		slots = append(slots, slot)
	}
	if candidateSlot != "" && !seen[candidateSlot] {
		slots = append(slots, candidateSlot)
	}
	sort.Strings(slots)
	records := make([]map[string]json.RawMessage, 0)
	for _, slot := range slots {
		slotRecords := s.openRouterQuotaSeries[slot]
		if slot == candidateSlot {
			slotRecords = candidate
		}
		for _, r := range slotRecords {
			records = append(records, r.Fields)
		}
	}
	rawSamples, err := json.Marshal(records)
	if err != nil {
		return false
	}
	fields := make(map[string]json.RawMessage, len(s.openRouterQuotaHist.file.Fields)+2)
	for k, v := range s.openRouterQuotaHist.file.Fields {
		if k != "samples" && k != openRouterQuotaWatermarkField {
			fields[k] = v
		}
	}
	markers := make(map[string]int64, len(s.openRouterQuotaMarkers))
	for slot, asOf := range s.openRouterQuotaMarkers {
		if slot != dropMarker {
			markers[slot] = asOf
		}
	}
	if len(markers) > 0 {
		rawMarkers, err := json.Marshal(markers)
		if err != nil {
			return false
		}
		fields[openRouterQuotaWatermarkField] = rawMarkers
	}
	fields["schema_version"] = json.RawMessage(`1`)
	fields["samples"] = rawSamples
	raw, err := json.Marshal(fields)
	if err != nil || s.write(openRouterQuotaHistoryCache, raw) != nil {
		return false
	}
	delete(fields, "samples")
	s.openRouterQuotaHist.file = planUsageHistoryFile{Fields: fields}
	s.openRouterQuotaHist.ok, s.openRouterQuotaHist.err = true, nil
	if stat, err := s.statHistory(filepath.Join(s.dir, openRouterQuotaHistoryCache)); err == nil && !stat.missing {
		s.openRouterQuotaHist.stat = stat
	}
	s.openRouterQuotaHist.rev++
	return true
}
