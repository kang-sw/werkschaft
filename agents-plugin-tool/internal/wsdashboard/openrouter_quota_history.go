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

func (s *planUsageStore) loadOpenRouterQuotaFromMetaLocked(snap *wsmeta.Snapshot) {
	s.loadHistoryFromMetaLocked(&s.openRouterQuotaHist, openRouterQuotaHistorySpec, snap)
	s.buildOpenRouterQuotaIndexLocked()
	s.loadOpenRouterQuotaMarkersLocked(snap)
	s.openRouterQuotaLoaded = true
}

// ensureOpenRouterQuotaLoadedLocked builds the index exactly once: from the
// startup snapshot memo in meta mode, or lazily from the fallback file in
// file mode. A failed file load leaves the store unloaded so the next
// caller retries the stat; a content verdict stays in the memo (unavailable).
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
// sorts and caps each series once (over-cap seqs queue for deletion on the
// first successful write), seeds latest and the per-slot expiry heap, then
// drops the duplicate memo index. In SQLite mode raw per-sample fields are
// not retained (the body lives in the DB); the fallback file keeps them so
// unknown sample members survive rewrites.
func (s *planUsageStore) buildOpenRouterQuotaIndexLocked() {
	series := map[string][]planUsageHistoryRecord{}
	for _, record := range s.openRouterQuotaHist.file.Records {
		if record.Sample.Group == "" {
			continue
		}
		series[record.Sample.Group] = append(series[record.Sample.Group], record)
	}
	latest := map[string]planUsageWindow{}
	s.openRouterQuotaExpiry = nil
	s.openRouterQuotaExpiryIdx = map[string]*openRouterQuotaExpiryEntry{}
	s.openRouterQuotaPendingSeqs = nil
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
		if s.meta != nil {
			for i := range records {
				records[i].Fields = nil
			}
		}
		series[slotID] = records
		latest[slotID] = openRouterQuotaWindowFromSample(records[len(records)-1].Sample)
	}
	s.openRouterQuotaSeries = series
	s.openRouterQuotaLatest = latest
	s.openRouterQuotaHist.file.Records = nil
	if s.openRouterQuotaHist.file.Fields != nil {
		delete(s.openRouterQuotaHist.file.Fields, "samples")
	}
	for slotID := range series {
		s.refreshOpenRouterQuotaExpiryLocked(slotID)
	}
}

// appendOpenRouterQuotaSampleLocked persists one eligible sample. The
// caller has already run expiry (its seqs are queued in pending) and
// filtered ties/duplicates. Cap drops are computed locally and ride this
// write's delete list: only a successful write commits the candidate
// series, clears pending, and (when supersedeMarker) drops the marker —
// in memory and, in SQLite mode, its persisted row. A failed write leaves
// series, pending (expiry seqs only), and the marker untouched.
func (s *planUsageStore) appendOpenRouterQuotaSampleLocked(sample planUsageSample, supersedeMarker bool) bool {
	if s == nil || !s.openRouterQuotaLoaded || s.openRouterQuotaHist.err != nil {
		return false
	}
	slotID := sample.Group
	series := s.openRouterQuotaSeries[slotID]
	drop := 0
	if excess := len(series) + 1 - planUsageHistoryCap; excess > 0 {
		drop = excess
	}
	var dropSeqs []int64
	for _, dropped := range series[:drop] {
		if dropped.hasSeq {
			dropSeqs = append(dropSeqs, dropped.seq)
		}
	}
	record := planUsageHistoryRecord{Sample: sample, Fields: withSampleFields(nil, sample)}
	candidate := make([]planUsageHistoryRecord, 0, len(series)-drop+1)
	candidate = append(candidate, series[drop:]...)
	candidate = append(candidate, record)

	commit := func() {
		for i := 0; i < drop; i++ {
			series[i] = planUsageHistoryRecord{}
		}
		if s.openRouterQuotaSeries == nil {
			s.openRouterQuotaSeries = map[string][]planUsageHistoryRecord{}
		}
		s.openRouterQuotaSeries[slotID] = candidate
		if supersedeMarker {
			s.forgetOpenRouterQuotaMarkerLocked(slotID)
		}
		s.refreshOpenRouterQuotaExpiryLocked(slotID)
	}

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
		deletes := make([]int64, 0, len(s.openRouterQuotaPendingSeqs)+len(dropSeqs))
		deletes = append(deletes, s.openRouterQuotaPendingSeqs...)
		deletes = append(deletes, dropSeqs...)
		seqs, err := s.meta.MutateUsageHistory(context.Background(), openRouterQuotaHistoryStoreKey, adds, nil, deletes)
		if err != nil {
			return false
		}
		s.openRouterQuotaPendingSeqs = nil
		if len(seqs) > 0 {
			candidate[len(candidate)-1].seq = seqs[0]
			candidate[len(candidate)-1].hasSeq = true
		}
		candidate[len(candidate)-1].Fields = nil
		commit()
		s.openRouterQuotaHist.rev++
		return true
	}

	dropMarker := ""
	if supersedeMarker {
		dropMarker = slotID
	}
	if !s.writeOpenRouterQuotaFileLocked(slotID, candidate, dropMarker) {
		return false
	}
	commit()
	return true
}

// openRouterQuotaHistoryLocked is the memory-only viewer projection for one
// eligible entry window: it never appends or writes (a first file-mode call
// performs the one memoized fallback load). On a per-key cache miss it runs
// the shared trend projection over this slot's age-retained records.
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
	if nowMs > 0 {
		if view, ok := s.openRouterQuotaViews[entry.Group]; ok && view.rev == s.openRouterQuotaHist.rev &&
			view.reset == window.ResetsAt && view.asOf == window.AsOf && nowMs <= view.until {
			return view.proj
		}
	}
	series := s.openRouterQuotaSeries[entry.Group]
	start := 0
	if nowMs > 0 {
		cutoff := nowMs - planUsageHistoryAge.Milliseconds()
		start = sort.Search(len(series), func(i int) bool { return series[i].Sample.AsOf >= cutoff })
	}
	projEntry := entry
	projEntry.Harness = openRouterQuotaHarness
	projEntry.Source = openRouterUsageSource
	projEntry.Windows = []planUsageWindow{*window}
	projection.Samples = projectPlanUsageHistory(series[start:], []planUsageEntry{projEntry})
	if len(projection.Samples) > 0 {
		projection.Status = "ok"
	}
	if nowMs > 0 {
		until := window.ResetsAt
		if start < len(series) {
			until = min(until, series[start].Sample.AsOf+planUsageHistoryAge.Milliseconds())
		}
		if s.openRouterQuotaViews == nil {
			s.openRouterQuotaViews = map[string]openRouterQuotaView{}
		}
		if _, held := s.openRouterQuotaViews[entry.Group]; !held && len(s.openRouterQuotaViews) >= openRouterQuotaMaxViews {
			s.openRouterQuotaViews = map[string]openRouterQuotaView{}
		}
		s.openRouterQuotaViews[entry.Group] = openRouterQuotaView{
			rev: s.openRouterQuotaHist.rev, reset: window.ResetsAt, asOf: window.AsOf,
			until: until, proj: projection,
		}
	}
	return projection
}
