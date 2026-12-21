package wsdashboard

import (
	"context"
	"sort"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// telemetryRange merges a bounded ledger aggregate with the current debounce.
// The caller validates exact retention bounds before this explicit history read.
func (s *planUsageStore) telemetryRange(ctx context.Context, startMs, endMs int64) ([]wsmeta.HarnessTokenUsageBucket, error) {
	// Bounded empty reset interval: return before any lock, DB read, or
	// pending-RAM scan. Callers admit equality only for reset anchors.
	if startMs == endMs {
		return nil, nil
	}
	s.usageFlushMu.Lock()
	defer s.usageFlushMu.Unlock()

	s.mu.Lock()
	meta := s.meta
	s.mu.Unlock()
	var rows []wsmeta.SessionTokenUsageRangeRow
	if meta != nil {
		var err error
		rows, err = meta.LoadSessionTokenUsageRange(ctx, startMs, endMs)
		if err != nil {
			return nil, err
		}
	}

	s.mu.Lock()
	pending := make([]wsmeta.SessionTokenUsageTurn, 0, len(s.sessionPending))
	var ids []string
	for _, t := range s.sessionPending {
		if !t.IsCarry() && t.TsMs >= startMs && t.TsMs < endMs {
			pending = append(pending, t)
			ids = append(ids, t.EventID)
		}
	}
	s.mu.Unlock()

	// Identity lookup deliberately has no time predicate: a replay's persisted
	// timestamp may lie outside this range, but the persisted event still wins.
	persisted := map[string]bool{}
	if meta != nil && len(ids) > 0 {
		var err error
		persisted, err = meta.LoadSessionTokenUsageEventIDs(ctx, ids)
		if err != nil {
			return nil, err
		}
	}
	aggregates := map[wsmeta.HarnessTokenUsageKey]wsmeta.HarnessTokenUsageBucket{}
	add := func(row wsmeta.SessionTokenUsageRangeRow) {
		key := wsmeta.HarnessTokenUsageKey{Harness: normalizeTokenMatrixHarness(row.Harness), AccountKey: row.AccountKey, Model: row.Model}
		b := aggregates[key]
		b.Harness, b.AccountKey, b.Model = key.Harness, key.AccountKey, key.Model
		b.InputTokens += row.InputTokens
		b.OutputTokens += row.OutputTokens
		b.CacheReadTokens += row.CacheReadTokens
		b.CacheWriteTokens += row.CacheWriteTokens
		b.Turns += row.Turns
		b.Attribution.Add(row.Attribution)
		aggregates[key] = b
	}
	for _, row := range rows {
		add(row)
	}
	for _, t := range pending {
		if !persisted[t.EventID] {
			persisted[t.EventID] = true
			add(wsmeta.SessionTokenUsageRangeRow{Attribution: t.Attribution, Harness: t.Harness, AccountKey: t.AccountKey, Model: t.Model,
				InputTokens: t.InputTokens, OutputTokens: t.OutputTokens, CacheReadTokens: t.CacheReadTokens, CacheWriteTokens: t.CacheWriteTokens, Turns: t.Turns})
		}
	}
	out := make([]wsmeta.HarnessTokenUsageBucket, 0, len(aggregates))
	for _, b := range aggregates {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Harness != out[j].Harness {
			return out[i].Harness < out[j].Harness
		}
		if out[i].AccountKey != out[j].AccountKey {
			return out[i].AccountKey < out[j].AccountKey
		}
		return out[i].Model < out[j].Model
	})
	return out, nil
}
