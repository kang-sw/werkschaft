package wsdashboard

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// Dedicated OpenRouter weekly-quota history namespace: the "openrouter"
// usage_history_docs/usage_samples document (existing tables, no DDL),
// with plan-usage-openrouter-history.json only as the non-SQLite cache
// fallback. Legacy default/Codex/AgY specs, validators, and documents are
// untouched; OpenRouter rows never enter them.
const (
	openRouterQuotaHistoryCache    = "plan-usage-openrouter-history.json"
	openRouterQuotaHistoryStoreKey = "openrouter"
)

var openRouterQuotaHistorySpec = planUsageHistorySpec{
	cacheName:    openRouterQuotaHistoryCache,
	storeKey:     openRouterQuotaHistoryStoreKey,
	valid:        validOpenRouterQuotaSample,
	requiredKeys: []string{"harness", "group", "kind", "source", "slotId", "resetsAt", "asOf", "percent"},
}

// validOpenRouterQuotaSample is the dedicated-spec validator (never wired
// into the legacy validators). Writer-produced samples stamp slotId equal
// to group (the opaque key-slot id, 32 lowercase hex); both are required.
func validOpenRouterQuotaSample(v planUsageSample) bool {
	if !validOpenRouterQuotaSlotID(v.Group) || v.SlotID != v.Group {
		return false
	}
	return v.Harness == openRouterQuotaHarness &&
		v.Kind == openRouterQuotaKind &&
		v.Source == openRouterUsageSource &&
		v.AsOf > 0 && v.ResetsAt > v.AsOf && v.ResetsAt-v.AsOf <= openRouterQuotaWindowMs &&
		validUsage(v.Percent)
}

// validOpenRouterQuotaSlotID reports the opaque id shape (16 bytes, hex).
func validOpenRouterQuotaSlotID(slotID string) bool {
	if len(slotID) != 32 {
		return false
	}
	for i := 0; i < len(slotID); i++ {
		c := slotID[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// loadOpenRouterQuotaFromMetaLocked loads the dedicated memo from the
// startup snapshot, builds the per-slot index, then folds in any
// ineligible markers. Caller holds s.mu (loadFromMetaLocked).
func (s *planUsageStore) loadOpenRouterQuotaFromMetaLocked(snap *wsmeta.Snapshot) {
	s.loadHistoryFromMetaLocked(&s.openRouterQuotaHist, openRouterQuotaHistorySpec, snap)
	s.buildOpenRouterQuotaIndexLocked()
	s.loadOpenRouterQuotaMarkersLocked(snap)
	s.openRouterQuotaLoaded = true
}

// ensureOpenRouterQuotaLoadedLocked builds the per-slot index exactly once:
// from the startup snapshot memo in meta mode, or lazily from the fallback
// file in file mode (plus its markers). A failed file load leaves the store
// unloaded so the next caller retries the stat; a content verdict stays in
// the memo (unavailable) and is never overwritten.
func (s *planUsageStore) ensureOpenRouterQuotaLoadedLocked() {
	if s == nil || s.openRouterQuotaLoaded {
		return
	}
	if s.meta != nil {
		if !s.openRouterQuotaHist.ok {
			s.openRouterQuotaHist.file = planUsageHistoryFile{Fields: map[string]json.RawMessage{}}
		}
		s.buildOpenRouterQuotaIndexLocked()
		s.openRouterQuotaLoaded = true
		return
	}
	if _, err := s.readHistoryFileLocked(&s.openRouterQuotaHist, openRouterQuotaHistorySpec); err != nil {
		return
	}
	s.buildOpenRouterQuotaIndexLocked()
	s.loadOpenRouterQuotaFileMarkersLocked()
	s.openRouterQuotaLoaded = true
}

// buildOpenRouterQuotaIndexLocked groups the loaded memo records by slot,
// sorts each series once, caps each to the newest planUsageHistoryCap
// (over-cap seqs queue for deletion on the first append), seeds the expiry
// heap and latest-AsOf guard, then drops the duplicate memo index: the
// series are canonical, dropped records lose their raw fields, and only
// non-sample top-level fields survive for file rewrites. Load-time work;
// appends after load never re-sort other slots.
func (s *planUsageStore) buildOpenRouterQuotaIndexLocked() {
	series := map[string][]planUsageHistoryRecord{}
	for _, record := range s.openRouterQuotaHist.file.Records {
		if record.Sample.Group == "" {
			continue
		}
		series[record.Sample.Group] = append(series[record.Sample.Group], record)
	}
	latest := map[string]planUsageWindow{}
	for slotID, records := range series {
		sort.SliceStable(records, func(i, j int) bool {
			return usageTrendBefore(records[i].Sample, records[j].Sample)
		})
		if len(records) > planUsageHistoryCap {
			dropped := records[:len(records)-planUsageHistoryCap]
			for i := range dropped {
				if dropped[i].hasSeq {
					s.openRouterQuotaPendingSeqs = append(s.openRouterQuotaPendingSeqs, dropped[i].seq)
				}
				dropped[i] = planUsageHistoryRecord{}
			}
			records = records[len(records)-planUsageHistoryCap:]
		}
		series[slotID] = records
		for _, record := range records {
			s.pushOpenRouterQuotaExpiryLocked(slotID, record)
		}
		last := records[len(records)-1].Sample
		latest[slotID] = planUsageWindow{
			Kind:     last.Kind,
			Percent:  last.Percent,
			ResetsAt: last.ResetsAt,
			AsOf:     last.AsOf,
		}
	}
	s.openRouterQuotaSeries = series
	s.openRouterQuotaLatest = latest
	s.openRouterQuotaHist.file.Records = nil
	if s.openRouterQuotaHist.file.Fields != nil {
		delete(s.openRouterQuotaHist.file.Fields, "samples")
	}
}

// appendOpenRouterQuotaSampleLocked persists one eligible sample.
// First it expires aged-out prefixes of every slot via the expiry heap
// (plus aged markers), queuing their seqs for this write; then the usual
// per-slot age/cap prefix drop for this slot. SQLite is one
// MutateUsageHistory with the add plus all queued deletes -- no sweep or
// re-sort of untouched slots. The file fallback rewrites the whole JSON
// file from the in-memory series (inherent to that format). Returns false
// when the dedicated history is unavailable or the write fails; the caller
// still advances its in-memory window, and queued deletes stay pending
// for the next successful write.
func (s *planUsageStore) appendOpenRouterQuotaSampleLocked(sample planUsageSample, nowMs int64) bool {
	if s == nil || !s.openRouterQuotaLoaded || s.openRouterQuotaHist.err != nil {
		return false
	}
	slotID := sample.Group
	expiredSeqs, expiredChanged := s.expireOpenRouterQuotaLocked(nowMs)
	s.openRouterQuotaPendingSeqs = append(s.openRouterQuotaPendingSeqs, expiredSeqs...)
	series := s.openRouterQuotaSeries[slotID]
	if len(series) > 0 && series[len(series)-1].Sample == sample {
		// Identical observation already retained; flush any queued
		// expiry deletes, otherwise write nothing.
		if s.meta != nil {
			if len(s.openRouterQuotaPendingSeqs) == 0 {
				return true
			}
			if _, err := s.meta.MutateUsageHistory(context.Background(), openRouterQuotaHistoryStoreKey, nil, nil, s.openRouterQuotaPendingSeqs); err != nil {
				return false
			}
			s.openRouterQuotaPendingSeqs = nil
			s.openRouterQuotaHist.rev++
			return true
		}
		return !expiredChanged || s.writeOpenRouterQuotaFileLocked("", nil)
	}
	cutoff := nowMs - planUsageHistoryAge.Milliseconds()
	drop := 0
	for drop < len(series) && series[drop].Sample.AsOf < cutoff {
		drop++
	}
	if excess := len(series) - drop + 1 - planUsageHistoryCap; excess > 0 {
		drop += excess
	}
	for _, dropped := range series[:drop] {
		if dropped.hasSeq {
			s.openRouterQuotaPendingSeqs = append(s.openRouterQuotaPendingSeqs, dropped.seq)
		}
	}
	record := planUsageHistoryRecord{Sample: sample, Fields: withSampleFields(nil, sample)}
	candidate := append(series[drop:], record)

	if s.meta != nil {
		body, err := json.Marshal(record.Fields)
		if err != nil {
			return false
		}
		adds := []wsmeta.UsageSample{{
			Harness: sample.Harness, Group: sample.Group, Kind: sample.Kind,
			Source: sample.Source, ResetsAt: sample.ResetsAt, AsOf: sample.AsOf,
			Percent: sample.Percent, Body: body,
		}}
		seqs, err := s.meta.MutateUsageHistory(context.Background(), openRouterQuotaHistoryStoreKey, adds, nil, s.openRouterQuotaPendingSeqs)
		if err != nil {
			return false
		}
		s.openRouterQuotaPendingSeqs = nil
		if len(seqs) > 0 {
			candidate[len(candidate)-1].seq = seqs[0]
			candidate[len(candidate)-1].hasSeq = true
		}
		for i := 0; i < drop; i++ {
			series[i] = planUsageHistoryRecord{}
		}
		s.commitOpenRouterQuotaSeriesLocked(slotID, candidate)
		s.pushOpenRouterQuotaExpiryLocked(slotID, candidate[len(candidate)-1])
		s.openRouterQuotaHist.rev++
		return true
	}

	if !s.writeOpenRouterQuotaFileLocked(slotID, candidate) {
		return false
	}
	for i := 0; i < drop; i++ {
		series[i] = planUsageHistoryRecord{}
	}
	s.commitOpenRouterQuotaSeriesLocked(slotID, candidate)
	s.pushOpenRouterQuotaExpiryLocked(slotID, record)
	return true
}

func (s *planUsageStore) commitOpenRouterQuotaSeriesLocked(slotID string, records []planUsageHistoryRecord) {
	if s.openRouterQuotaSeries == nil {
		s.openRouterQuotaSeries = map[string][]planUsageHistoryRecord{}
	}
	if len(records) == 0 {
		delete(s.openRouterQuotaSeries, slotID)
		return
	}
	s.openRouterQuotaSeries[slotID] = records
}

// openRouterQuotaHistoryLocked is the memory-only viewer projection for
// one eligible entry window: it never appends or writes (a first file-mode
// call performs the one memoized fallback load). Following
// projectPlanUsageHistoryForSlots for this slot/window, it returns only
// age-retained samples whose reset equals the window reset, each kept
// sample's trend predecessor, and the window's own predecessor -- the
// rest of the 35d series is not drawable and is not sent. The series is
// already sorted, and the last projection is cached by (rev, slot, reset,
// asOf) until its oldest retained sample ages out, so warm identical
// reads do not rebuild. An unavailable history reports "unavailable".
func (s *planUsageStore) openRouterQuotaHistoryLocked(entry planUsageEntry, nowMs int64) *planUsageHistoryProjection {
	if s == nil || entry.Group == "" {
		return nil
	}
	var window *planUsageWindow
	for i := range entry.Windows {
		if entry.Windows[i].Kind == openRouterQuotaKind {
			window = &entry.Windows[i]
			break
		}
	}
	if window == nil || window.AsOf <= 0 || window.ResetsAt <= 0 || !validUsage(window.Percent) {
		return nil
	}
	if nowMs > 0 && window.ResetsAt <= nowMs {
		return nil
	}
	s.ensureOpenRouterQuotaLoadedLocked()
	projection := &planUsageHistoryProjection{
		SchemaVersion: 1,
		Status:        "empty",
		Samples:       []planUsageSample{},
	}
	if !s.openRouterQuotaLoaded || s.openRouterQuotaHist.err != nil {
		projection.Status = "unavailable"
		return projection
	}
	if nowMs > 0 && s.openRouterQuotaView != nil &&
		s.openRouterQuotaViewRev == s.openRouterQuotaHist.rev &&
		s.openRouterQuotaViewSlot == entry.Group &&
		s.openRouterQuotaViewReset == window.ResetsAt &&
		s.openRouterQuotaViewAsOf == window.AsOf &&
		nowMs <= s.openRouterQuotaViewUntil {
		return s.openRouterQuotaView
	}
	series := s.openRouterQuotaSeries[entry.Group]
	start := 0
	if nowMs > 0 {
		cutoff := nowMs - planUsageHistoryAge.Milliseconds()
		start = sort.Search(len(series), func(i int) bool { return series[i].Sample.AsOf >= cutoff })
	}
	keep := make([]bool, len(series))
	for n := start; n < len(series); n++ {
		if series[n].Sample.ResetsAt == window.ResetsAt {
			keep[n] = true
			if n > start {
				keep[n-1] = true
			}
		}
	}
	cur := planUsageSample{
		Harness: openRouterQuotaHarness, Group: entry.Group, Kind: openRouterQuotaKind,
		Source: openRouterUsageSource, SlotID: entry.Group,
		ResetsAt: window.ResetsAt, AsOf: window.AsOf, Percent: window.Percent,
	}
	if n := sort.Search(len(series), func(i int) bool { return !usageTrendBefore(series[i].Sample, cur) }); n > start {
		keep[n-1] = true
	}
	for n := start; n < len(series); n++ {
		if keep[n] {
			projection.Samples = append(projection.Samples, series[n].Sample)
		}
	}
	if len(projection.Samples) > 0 {
		projection.Status = "ok"
	}
	if nowMs > 0 {
		until := window.ResetsAt
		if start < len(series) {
			until = min(until, series[start].Sample.AsOf+planUsageHistoryAge.Milliseconds())
		}
		s.openRouterQuotaViewRev = s.openRouterQuotaHist.rev
		s.openRouterQuotaViewSlot = entry.Group
		s.openRouterQuotaViewReset = window.ResetsAt
		s.openRouterQuotaViewAsOf = window.AsOf
		s.openRouterQuotaViewUntil = until
		s.openRouterQuotaView = projection
	}
	return projection
}
