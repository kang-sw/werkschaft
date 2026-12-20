package wsdashboard

import (
	"context"
	"encoding/json"
	"path/filepath"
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
	requiredKeys: []string{"harness", "group", "kind", "source", "resetsAt", "asOf", "percent"},
}

// validOpenRouterQuotaSample is the dedicated-spec validator (never wired
// into the legacy validators). Writer-produced samples always stamp
// slotId equal to group (the opaque key-slot id); an absent stamp is
// tolerated on read so a hand-built row still isolates by group.
func validOpenRouterQuotaSample(v planUsageSample) bool {
	if v.Group == "" || (v.SlotID != "" && v.SlotID != v.Group) {
		return false
	}
	return v.Harness == openRouterQuotaHarness &&
		v.Kind == openRouterQuotaKind &&
		v.Source == openRouterUsageSource &&
		v.AsOf > 0 && v.ResetsAt > 0 && validUsage(v.Percent)
}

// loadOpenRouterQuotaFromMetaLocked loads the dedicated memo from the
// startup snapshot and builds the incremental per-slot index once. Caller
// holds s.mu (loadFromMetaLocked).
func (s *planUsageStore) loadOpenRouterQuotaFromMetaLocked(snap *wsmeta.Snapshot) {
	s.loadHistoryFromMetaLocked(&s.openRouterQuotaHist, openRouterQuotaHistorySpec, snap)
	s.buildOpenRouterQuotaIndexLocked()
	s.openRouterQuotaLoaded = true
}

// ensureOpenRouterQuotaLoadedLocked builds the per-slot index exactly once:
// from the startup snapshot memo in meta mode, or lazily from the fallback
// file (existing memoized stat/read) in file mode. A failed file load
// leaves the store unloaded so the next caller retries the stat; a content
// verdict stays in the memo (unavailable) and is never overwritten.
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
	s.openRouterQuotaLoaded = true
}

// buildOpenRouterQuotaIndexLocked groups the loaded memo records by opaque
// slot (group), sorts each series once, and seeds the latest-AsOf guard
// with each series' newest sample. This is load-time work; appends after
// load never re-sort or re-sweep other slots.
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
			records = records[len(records)-planUsageHistoryCap:]
		}
		series[slotID] = records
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
}

// appendOpenRouterQuotaSampleLocked persists one eligible sample
// incrementally (performance Rule 9, storage type 4): only this slot's
// series is consulted, age/cap retention drops only this series' prefix
// (each record is dropped once), and the SQLite path is a single
// MutateUsageHistory add of the new row plus deletes for the dropped
// seqs of this slot. No full-history re-sort, sweep, or re-serialization
// happens on the SQLite path. The file fallback rewrites the whole JSON
// file, which is inherent to that format and matches the existing
// fallback writers. Returns false (series unchanged) when the dedicated
// history is unavailable or the write fails; the caller still advances
// its in-memory window.
func (s *planUsageStore) appendOpenRouterQuotaSampleLocked(sample planUsageSample, nowMs int64) bool {
	if s == nil || !s.openRouterQuotaLoaded || s.openRouterQuotaHist.err != nil {
		return false
	}
	slotID := sample.Group
	series := s.openRouterQuotaSeries[slotID]
	if len(series) > 0 && series[len(series)-1].Sample == sample {
		return true // identical observation already retained; no duplicate write
	}
	cutoff := nowMs - planUsageHistoryAge.Milliseconds()
	drop := 0
	for drop < len(series) && series[drop].Sample.AsOf < cutoff {
		drop++
	}
	if excess := len(series) - drop + 1 - planUsageHistoryCap; excess > 0 {
		drop += excess
	}
	record := planUsageHistoryRecord{Sample: sample, Fields: withSampleFields(nil, sample)}
	candidate := append(series[drop:], record)

	if s.meta != nil {
		body, err := json.Marshal(record.Fields)
		if err != nil {
			return false
		}
		var deleteSeqs []int64
		for _, dropped := range series[:drop] {
			if dropped.hasSeq {
				deleteSeqs = append(deleteSeqs, dropped.seq)
			}
		}
		adds := []wsmeta.UsageSample{{
			Harness:  sample.Harness,
			Group:    sample.Group,
			Kind:     sample.Kind,
			Source:   sample.Source,
			ResetsAt: sample.ResetsAt,
			AsOf:     sample.AsOf,
			Percent:  sample.Percent,
			Body:     body,
		}}
		seqs, err := s.meta.MutateUsageHistory(context.Background(), openRouterQuotaHistoryStoreKey, adds, nil, deleteSeqs)
		if err != nil {
			return false
		}
		if len(seqs) > 0 {
			candidate[len(candidate)-1].seq = seqs[0]
			candidate[len(candidate)-1].hasSeq = true
		}
		s.commitOpenRouterQuotaSeriesLocked(slotID, candidate)
		s.openRouterQuotaHist.rev++
		return true
	}

	// File fallback (no meta): flatten every series deterministically and
	// rewrite the dedicated cache file. Only commit in memory after the
	// write succeeds so a failed write keeps the previous file/series.
	slots := make([]string, 0, len(s.openRouterQuotaSeries)+1)
	seen := map[string]bool{}
	for slot := range s.openRouterQuotaSeries {
		if !seen[slot] {
			seen[slot] = true
			slots = append(slots, slot)
		}
	}
	if !seen[slotID] {
		slots = append(slots, slotID)
	}
	sort.Strings(slots)
	records := make([]map[string]json.RawMessage, 0, len(candidate))
	all := make([]planUsageHistoryRecord, 0, len(candidate))
	for _, slot := range slots {
		slotRecords := candidate
		if slot != slotID {
			slotRecords = s.openRouterQuotaSeries[slot]
		}
		for _, r := range slotRecords {
			records = append(records, r.Fields)
			all = append(all, r)
		}
	}
	rawSamples, err := json.Marshal(records)
	if err != nil {
		return false
	}
	fields := map[string]json.RawMessage{
		"schema_version": json.RawMessage(`1`),
		"samples":        rawSamples,
	}
	raw, err := json.Marshal(fields)
	if err != nil || s.write(openRouterQuotaHistoryCache, raw) != nil {
		return false
	}
	s.commitOpenRouterQuotaSeriesLocked(slotID, candidate)
	s.openRouterQuotaHist.file = planUsageHistoryFile{Fields: fields, Records: all}
	s.openRouterQuotaHist.ok, s.openRouterQuotaHist.err = true, nil
	if stat, err := s.statHistory(filepath.Join(s.dir, openRouterQuotaHistoryCache)); err == nil && !stat.missing {
		s.openRouterQuotaHist.stat = stat
	}
	s.openRouterQuotaHist.rev++
	return true
}

func (s *planUsageStore) commitOpenRouterQuotaSeriesLocked(slotID string, records []planUsageHistoryRecord) {
	if s.openRouterQuotaSeries == nil {
		s.openRouterQuotaSeries = map[string][]planUsageHistoryRecord{}
	}
	s.openRouterQuotaSeries[slotID] = records
}

// openRouterQuotaHistoryLocked is the memory-only viewer projection for one
// eligible entry window: it never appends, writes, or touches the network
// (a first file-mode call performs the one memoized fallback load). It
// returns nil unless entry carries an eligible seven_day window (valid
// percent, positive AsOf/ResetsAt, not reset-expired at nowMs) keyed by
// entry.Group, the opaque slot id, which strictly scopes the samples.
// Retained samples for that slot are returned age-pruned (35d) and capped
// (newest 12,500) in series order; an unavailable dedicated history
// reports status "unavailable" with no samples, mirroring historyFile.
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
	var cutoff int64
	if nowMs > 0 {
		cutoff = nowMs - planUsageHistoryAge.Milliseconds()
	}
	for _, record := range s.openRouterQuotaSeries[entry.Group] {
		if record.Sample.AsOf < cutoff {
			continue
		}
		projection.Samples = append(projection.Samples, record.Sample)
	}
	if len(projection.Samples) > planUsageHistoryCap {
		projection.Samples = projection.Samples[len(projection.Samples)-planUsageHistoryCap:]
	}
	if len(projection.Samples) > 0 {
		projection.Status = "ok"
	}
	return projection
}
