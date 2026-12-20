package wsdashboard

import (
	"container/heap"
	"context"
	"encoding/json"
	"path/filepath"
	"sort"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// Retention for the dedicated OpenRouter quota history: samples expire by
// an oldest-first heap (each record popped once, so an append only pays
// for records that actually expire), and ineligible high-water markers
// expire on the 30-minute admission clock. Markers persist as
// {"asOf":...} latest-usage entries under source "openrouter" (SQLite) or
// the quota_watermarks field of the fallback file; they carry no sample.
const openRouterQuotaWatermarkField = "quota_watermarks"

type openRouterQuotaExpiryEntry struct {
	asOf     int64
	resetsAt int64
	percent  float64
	seq      int64
	hasSeq   bool
	slot     string
}

type openRouterQuotaExpiryHeap []openRouterQuotaExpiryEntry

func (h openRouterQuotaExpiryHeap) Len() int { return len(h) }
func (h openRouterQuotaExpiryHeap) Less(i, j int) bool {
	a, b := h[i], h[j]
	if a.asOf != b.asOf {
		return a.asOf < b.asOf
	}
	if a.slot != b.slot {
		return a.slot < b.slot
	}
	if a.resetsAt != b.resetsAt {
		return a.resetsAt < b.resetsAt
	}
	if a.percent != b.percent {
		return a.percent < b.percent
	}
	return a.seq < b.seq
}
func (h openRouterQuotaExpiryHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *openRouterQuotaExpiryHeap) Push(v any)   { *h = append(*h, v.(openRouterQuotaExpiryEntry)) }
func (h *openRouterQuotaExpiryHeap) Pop() any {
	old := *h
	n := len(old)
	entry := old[n-1]
	old[n-1] = openRouterQuotaExpiryEntry{}
	*h = old[:n-1]
	return entry
}

func (s *planUsageStore) pushOpenRouterQuotaExpiryLocked(slot string, r planUsageHistoryRecord) {
	heap.Push(&s.openRouterQuotaExpiry, openRouterQuotaExpiryEntry{
		asOf: r.Sample.AsOf, resetsAt: r.Sample.ResetsAt, percent: r.Sample.Percent,
		seq: r.seq, hasSeq: r.hasSeq, slot: slot,
	})
}

func openRouterQuotaExpiryMatches(e openRouterQuotaExpiryEntry, r planUsageHistoryRecord) bool {
	return r.Sample.AsOf == e.asOf && r.Sample.ResetsAt == e.resetsAt &&
		r.Sample.Percent == e.percent && r.hasSeq == e.hasSeq && (!e.hasSeq || r.seq == e.seq)
}

// expireOpenRouterQuotaLocked drops 35d-expired sample prefixes from every
// slot (oldest first, via the heap) and 30m-expired markers. It returns
// seqs whose rows still need deleting and whether anything changed.
func (s *planUsageStore) expireOpenRouterQuotaLocked(nowMs int64) ([]int64, bool) {
	var deleteSeqs []int64
	changed := false
	cutoff := nowMs - planUsageHistoryAge.Milliseconds()
	for len(s.openRouterQuotaExpiry) > 0 && s.openRouterQuotaExpiry[0].asOf < cutoff {
		entry := heap.Pop(&s.openRouterQuotaExpiry).(openRouterQuotaExpiryEntry)
		series := s.openRouterQuotaSeries[entry.slot]
		if len(series) == 0 || !openRouterQuotaExpiryMatches(entry, series[0]) {
			continue // already dropped by the per-slot cap
		}
		if entry.hasSeq {
			deleteSeqs = append(deleteSeqs, entry.seq)
		}
		series[0].Fields = nil
		series[0] = planUsageHistoryRecord{}
		series = series[1:]
		changed = true
		if len(series) == 0 {
			delete(s.openRouterQuotaSeries, entry.slot)
			if _, marked := s.openRouterQuotaMarkers[entry.slot]; !marked {
				delete(s.openRouterQuotaLatest, entry.slot)
			}
		} else {
			s.openRouterQuotaSeries[entry.slot] = series
		}
	}
	markerCutoff := nowMs - openRouterQuotaMaxAgeMs
	for len(s.openRouterQuotaMarkerExpiry) > 0 && s.openRouterQuotaMarkerExpiry[0].asOf < markerCutoff {
		entry := heap.Pop(&s.openRouterQuotaMarkerExpiry).(openRouterQuotaExpiryEntry)
		current, marked := s.openRouterQuotaMarkers[entry.slot]
		if marked && current != entry.asOf {
			continue // superseded by a newer marker still in force
		}
		if marked {
			delete(s.openRouterQuotaMarkers, entry.slot)
			changed = true
			if w, ok := s.openRouterQuotaLatest[entry.slot]; ok && w.Kind == "" && w.AsOf == entry.asOf {
				if series := s.openRouterQuotaSeries[entry.slot]; len(series) > 0 {
					last := series[len(series)-1].Sample
					s.openRouterQuotaLatest[entry.slot] = planUsageWindow{
						Kind: last.Kind, Percent: last.Percent, ResetsAt: last.ResetsAt, AsOf: last.AsOf,
					}
				} else {
					delete(s.openRouterQuotaLatest, entry.slot)
				}
			}
		}
		if s.meta != nil {
			// Absent markers were superseded or obsolete at load;
			// deleting a gone row is a no-op.
			_ = s.meta.DeleteUsageLatestEntry(context.Background(), openRouterQuotaMarkerSource, entry.slot)
		}
	}
	return deleteSeqs, changed
}

// applyOpenRouterQuotaMarkersLocked folds persisted high-water markers in:
// a marker newer than the slot's newest sample (or with no sample) becomes
// the latest window (empty Kind, AsOf only) so older samples never restore
// a cleared series. Older markers are obsolete and left to expire above.
func (s *planUsageStore) applyOpenRouterQuotaMarkersLocked(markers map[string]int64) {
	for slotID, asOf := range markers {
		if !validOpenRouterQuotaSlotID(slotID) || asOf <= 0 {
			continue
		}
		heap.Push(&s.openRouterQuotaMarkerExpiry, openRouterQuotaExpiryEntry{asOf: asOf, slot: slotID})
		if series := s.openRouterQuotaSeries[slotID]; len(series) > 0 && asOf <= series[len(series)-1].Sample.AsOf {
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

// noteOpenRouterQuotaMarkerLocked records an ineligible high-water mark
// durably (best effort; the in-memory latest already advanced).
func (s *planUsageStore) noteOpenRouterQuotaMarkerLocked(slotID string, asOf int64) {
	if s.openRouterQuotaMarkers == nil {
		s.openRouterQuotaMarkers = map[string]int64{}
	}
	s.openRouterQuotaMarkers[slotID] = asOf
	heap.Push(&s.openRouterQuotaMarkerExpiry, openRouterQuotaExpiryEntry{asOf: asOf, slot: slotID})
	if s.meta != nil {
		body, err := json.Marshal(map[string]int64{"asOf": asOf})
		if err == nil {
			_ = s.meta.PutUsageLatestEntry(context.Background(), openRouterQuotaMarkerSource, slotID, body)
		}
		return
	}
	s.writeOpenRouterQuotaFileLocked("", nil)
}

// forgetOpenRouterQuotaMarkerLocked deletes a superseded marker's
// persisted entry. The caller drops the in-memory marker before the
// superseding append (so a file rewrite omits it); meta mode deletes here.
func (s *planUsageStore) forgetOpenRouterQuotaMarkerLocked(slotID string) {
	if s.meta != nil {
		_ = s.meta.DeleteUsageLatestEntry(context.Background(), openRouterQuotaMarkerSource, slotID)
	}
}

// writeOpenRouterQuotaFileLocked rewrites the fallback file from the
// in-memory series (candidate replaces candidateSlot's, "" keeps all),
// preserving unknown top-level fields from the last load/write and adding
// the current markers. Memo Records are not retained (series is canonical).
func (s *planUsageStore) writeOpenRouterQuotaFileLocked(candidateSlot string, candidate []planUsageHistoryRecord) bool {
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
	if len(s.openRouterQuotaMarkers) > 0 {
		rawMarkers, err := json.Marshal(s.openRouterQuotaMarkers)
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
