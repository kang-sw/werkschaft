package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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
	empty := planUsageHistoryFile{Fields: map[string]json.RawMessage{}}
	s.openRouterQuotaHist = planUsageHistoryMemo{ok: true, file: empty}
	s.openRouterQuotaHist.rev++
	if s.meta == nil {
		// No store to query lazily (hand-built snapshots in tests): seed
		// metadata from the snapshot's indexed columns only, never bodies.
		if snap != nil {
			if issue, ok := snap.ImportIssues[openRouterQuotaHistoryCache]; ok {
				s.openRouterQuotaHist.err = fmt.Errorf("usage history %s: %s", issue.Status, issue.Detail)
			}
		}
		if s.openRouterQuotaHist.err == nil {
			s.seedOpenRouterQuotaMetaLocked(aggregateOpenRouterQuotaMetaFromSnap(snap))
		}
		s.openRouterQuotaSeeded = true
		s.loadOpenRouterQuotaMarkersLocked(snap)
		s.openRouterQuotaLoaded = true
		return
	}
	// SQLite mode: seed only per-slot metadata. Even when snap came from a
	// full Load (tests), its openrouter bodies are ignored and dropped —
	// the dashboard never retains the full series.
	if snap != nil {
		if issue, ok := snap.ImportIssues[openRouterQuotaHistoryCache]; ok {
			s.openRouterQuotaHist.err = fmt.Errorf("usage history %s: %s", issue.Status, issue.Detail)
			s.openRouterQuotaSeeded = true
			s.openRouterQuotaLoaded = true
			s.loadOpenRouterQuotaMarkersLocked(snap)
			return
		}
	}
	metas := []wsmeta.OpenRouterQuotaSlotMeta(nil)
	if snap != nil && len(snap.OpenRouterQuotaSlots) > 0 {
		metas = snap.OpenRouterQuotaSlots
	} else {
		q, err := s.meta.OpenRouterQuotaSlotMeta(context.Background())
		if err != nil {
			s.openRouterQuotaHist.err = err
			s.openRouterQuotaSeeded = true
			s.openRouterQuotaLoaded = true
			s.loadOpenRouterQuotaMarkersLocked(snap)
			return
		}
		metas = q
	}
	s.seedOpenRouterQuotaMetaLocked(metas)
	s.openRouterQuotaSeeded = true
	s.loadOpenRouterQuotaMarkersLocked(snap)
	s.openRouterQuotaLoaded = true
}

// seedOpenRouterQuotaMetaLocked installs startup metadata (one small record
// per slot), seeds latest windows, and builds the expiry heap from it.
func (s *planUsageStore) seedOpenRouterQuotaMetaLocked(metas []wsmeta.OpenRouterQuotaSlotMeta) {
	s.openRouterQuotaMeta = map[string]openRouterQuotaSlotMeta{}
	s.openRouterQuotaLatest = map[string]planUsageWindow{}
	s.openRouterQuotaExpiry = nil
	s.openRouterQuotaExpiryIdx = map[string]*openRouterQuotaExpiryEntry{}
	s.openRouterQuotaPendingSeqs = nil
	for _, m := range metas {
		if !validOpenRouterQuotaSlotID(m.Group) || m.Count <= 0 {
			continue
		}
		meta := openRouterQuotaSlotMeta{
			count:      m.Count,
			oldestAsOf: m.OldestAsOf,
			hasOldest:  true,
			newest: planUsageWindow{
				Kind: openRouterQuotaKind, Percent: m.NewestPercent,
				ResetsAt: m.NewestResetsAt, AsOf: m.NewestAsOf,
			},
			hasNewest: true,
		}
		s.openRouterQuotaMeta[m.Group] = meta
		s.openRouterQuotaLatest[m.Group] = meta.newest
	}
	for slotID := range s.openRouterQuotaMeta {
		s.refreshOpenRouterQuotaExpiryLocked(slotID)
	}
}

// aggregateOpenRouterQuotaMetaFromSnap derives per-slot metadata from a
// snapshot's indexed columns (no bodies retained). Used only when no live
// store is attached; production startup uses LoadForDashboard metadata or
// the indexed DB aggregate.
func aggregateOpenRouterQuotaMetaFromSnap(snap *wsmeta.Snapshot) []wsmeta.OpenRouterQuotaSlotMeta {
	if snap == nil {
		return nil
	}
	if len(snap.OpenRouterQuotaSlots) > 0 {
		return snap.OpenRouterQuotaSlots
	}
	uh, ok := snap.UsageHistory[openRouterQuotaHistoryStoreKey]
	if !ok {
		return nil
	}
	bySlot := map[string]*wsmeta.OpenRouterQuotaSlotMeta{}
	newest := map[string]planUsageSample{}
	var order []string
	for _, row := range uh.Samples {
		if row.Harness != openRouterQuotaHarness || row.Kind != openRouterQuotaKind || !validOpenRouterQuotaSlotID(row.Group) {
			continue
		}
		m := bySlot[row.Group]
		if m == nil {
			m = &wsmeta.OpenRouterQuotaSlotMeta{Group: row.Group, OldestAsOf: row.AsOf}
			bySlot[row.Group] = m
			order = append(order, row.Group)
		}
		m.Count++
		if row.AsOf < m.OldestAsOf {
			m.OldestAsOf = row.AsOf
		}
		sample := planUsageSample{Harness: row.Harness, Group: row.Group, Kind: row.Kind, Source: row.Source, ResetsAt: row.ResetsAt, AsOf: row.AsOf, Percent: row.Percent}
		if cur, held := newest[row.Group]; !held || usageTrendBefore(cur, sample) {
			newest[row.Group] = sample
			m.NewestAsOf, m.NewestResetsAt, m.NewestPercent = row.AsOf, row.ResetsAt, row.Percent
		}
	}
	sort.Strings(order)
	out := make([]wsmeta.OpenRouterQuotaSlotMeta, 0, len(order))
	for _, slotID := range order {
		out = append(out, *bySlot[slotID])
	}
	return out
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
		if s.openRouterQuotaSeeded {
			s.openRouterQuotaLoaded = true
			return
		}
		metas, err := s.meta.OpenRouterQuotaSlotMeta(context.Background())
		if err != nil {
			return
		}
		if !s.openRouterQuotaHist.ok {
			s.openRouterQuotaHist.ok = true
			s.openRouterQuotaHist.file = planUsageHistoryFile{Fields: map[string]json.RawMessage{}}
		}
		s.seedOpenRouterQuotaMetaLocked(metas)
		s.openRouterQuotaSeeded = true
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
	if s.meta != nil {
		return s.appendOpenRouterQuotaSampleMetaLocked(sample, supersedeMarker)
	}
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

// appendOpenRouterQuotaSampleMetaLocked is the SQLite-mode append: one
// targeted MutateUsageHistory carrying the new sample plus queued expiry
// deletes and this slot's oldest cap-excess deletes (looked up by indexed
// per-slot query only when the slot is at cap, so ordinary appends never
// scan other slots' rows). Only a successful write advances the slot
// metadata, clears pending, invalidates this slot's cached view (other
// slots stay hot), and drops a superseded marker. Any failure leaves
// metadata, pending (expiry seqs only), and the marker untouched.
func (s *planUsageStore) appendOpenRouterQuotaSampleMetaLocked(sample planUsageSample, supersedeMarker bool) bool {
	slotID := sample.Group
	if !s.openRouterQuotaSeeded || s.openRouterQuotaFailed[slotID] {
		return false
	}
	m := s.openRouterQuotaMeta[slotID]
	need := 0
	if excess := m.count + 1 - planUsageHistoryCap; excess > 0 {
		need = int(excess)
	}
	var dropSeqs []int64
	nextOldestAsOf := int64(0)
	hasNextOldest := false
	if need > 0 {
		refs, err := s.meta.OpenRouterQuotaOldestSeqs(context.Background(), slotID, 0, false, need+len(s.openRouterQuotaPendingSeqs)+1)
		if err != nil {
			return false
		}
		pending := make(map[int64]bool, len(s.openRouterQuotaPendingSeqs))
		for _, seq := range s.openRouterQuotaPendingSeqs {
			pending[seq] = true
		}
		var logical []wsmeta.OpenRouterQuotaSeqRef
		for _, ref := range refs {
			if pending[ref.Seq] {
				continue
			}
			logical = append(logical, ref)
		}
		if len(logical) < need {
			return false // metadata/DB drift: fail safe, write nothing
		}
		for _, ref := range logical[:need] {
			dropSeqs = append(dropSeqs, ref.Seq)
		}
		if len(logical) > need {
			nextOldestAsOf, hasNextOldest = logical[need].AsOf, true
		}
	}
	body, err := json.Marshal(withSampleFields(nil, sample))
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
	if _, err := s.meta.MutateUsageHistory(context.Background(), openRouterQuotaHistoryStoreKey, adds, nil, deletes); err != nil {
		return false
	}
	s.openRouterQuotaPendingSeqs = nil
	m.count = m.count - int64(need) + 1
	if need > 0 {
		if hasNextOldest {
			m.oldestAsOf, m.hasOldest = nextOldestAsOf, true
		} else {
			m.oldestAsOf, m.hasOldest = sample.AsOf, true
		}
	} else if !m.hasOldest {
		m.oldestAsOf, m.hasOldest = sample.AsOf, true
	}
	m.newest = openRouterQuotaWindowFromSample(sample)
	m.hasNewest = true
	if s.openRouterQuotaMeta == nil {
		s.openRouterQuotaMeta = map[string]openRouterQuotaSlotMeta{}
	}
	s.openRouterQuotaMeta[slotID] = m
	s.invalidateOpenRouterQuotaViewLocked(slotID)
	if supersedeMarker {
		s.forgetOpenRouterQuotaMarkerLocked(slotID)
	}
	s.refreshOpenRouterQuotaExpiryLocked(slotID)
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
			s.touchOpenRouterQuotaViewLocked(entry.Group, nowMs)
			return view.proj
		}
	}
	var records []planUsageHistoryRecord
	if s.meta != nil {
		// SQLite mode: lazy indexed load of this slot only. Raw rows are
		// validated, projected, and discarded; only the bounded projected
		// view is retained.
		recs, ok := s.loadOpenRouterQuotaSlotLocked(entry.Group, nowMs)
		if !ok {
			projection.Status = "unavailable"
			return projection
		}
		records = recs
	} else {
		series := s.openRouterQuotaSeries[entry.Group]
		start := 0
		if nowMs > 0 {
			cutoff := nowMs - planUsageHistoryAge.Milliseconds()
			start = sort.Search(len(series), func(i int) bool { return series[i].Sample.AsOf >= cutoff })
		}
		records = series[start:]
	}
	projEntry := entry
	projEntry.Harness = openRouterQuotaHarness
	projEntry.Source = openRouterUsageSource
	projEntry.Windows = []planUsageWindow{*window}
	projection.Samples = projectPlanUsageHistory(records, []planUsageEntry{projEntry})
	if len(projection.Samples) > 0 {
		projection.Status = "ok"
	}
	if nowMs > 0 {
		until := window.ResetsAt
		if len(records) > 0 {
			until = min(until, records[0].Sample.AsOf+planUsageHistoryAge.Milliseconds())
		}
		s.cacheOpenRouterQuotaViewLocked(entry.Group, openRouterQuotaView{
			rev: s.openRouterQuotaHist.rev, reset: window.ResetsAt, asOf: window.AsOf,
			until: until, proj: projection,
		}, nowMs)
	}
	return projection
}

// loadOpenRouterQuotaSlotLocked lazily loads and validates one slot's rows
// in SQLite mode (bounded by the per-slot cap, trend-ordered). Validation
// is scoped to this slot: an invalid row marks only this slot failed
// (projection/appends for it fail safe; neighbors are untouched). A query
// error is transient and marks nothing. Returned records carry sanitized
// fixed-shape samples only — no raw bodies or unknown fields.
func (s *planUsageStore) loadOpenRouterQuotaSlotLocked(slotID string, nowMs int64) ([]planUsageHistoryRecord, bool) {
	if s.openRouterQuotaFailed[slotID] {
		return nil, false
	}
	var cutoff int64
	hasCutoff := nowMs > 0
	if hasCutoff {
		cutoff = nowMs - planUsageHistoryAge.Milliseconds()
	}
	rows, err := s.meta.OpenRouterQuotaSamples(context.Background(), slotID, cutoff, hasCutoff, planUsageHistoryCap)
	if err != nil {
		return nil, false
	}
	records := make([]planUsageHistoryRecord, 0, len(rows))
	for _, row := range rows {
		var v planUsageSample
		var fields map[string]json.RawMessage
		if json.Unmarshal(row.Body, &v) != nil || !validOpenRouterQuotaSample(v) || v.Group != slotID || json.Unmarshal(row.Body, &fields) != nil {
			s.failOpenRouterQuotaSlotLocked(slotID)
			return nil, false
		}
		for _, key := range openRouterQuotaHistorySpec.requiredKeys {
			if value, ok := fields[key]; !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				s.failOpenRouterQuotaSlotLocked(slotID)
				return nil, false
			}
		}
		records = append(records, planUsageHistoryRecord{Sample: v, seq: row.Seq, hasSeq: true})
	}
	sort.Slice(records, func(i, j int) bool {
		if usageTrendBefore(records[i].Sample, records[j].Sample) {
			return true
		}
		if usageTrendBefore(records[j].Sample, records[i].Sample) {
			return false
		}
		return records[i].seq < records[j].seq
	})
	return records, true
}

func (s *planUsageStore) failOpenRouterQuotaSlotLocked(slotID string) {
	if s.openRouterQuotaFailed == nil {
		s.openRouterQuotaFailed = map[string]bool{}
	}
	s.openRouterQuotaFailed[slotID] = true
	s.invalidateOpenRouterQuotaViewLocked(slotID)
}
