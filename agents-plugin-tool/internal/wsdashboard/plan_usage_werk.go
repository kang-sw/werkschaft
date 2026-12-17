package wsdashboard

import (
	"context"
	"errors"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

const (
	defaultWerkUsageFlushDebounce = 30 * time.Second
	werkUsageRetentionDays        = 14
	werkUsageRetentionMs          = int64(werkUsageRetentionDays) * 24 * int64(time.Hour/time.Millisecond)
	werkHistoryWindowDays         = 8
	werkHistoryWindowMs           = int64(werkHistoryWindowDays) * 24 * int64(time.Hour/time.Millisecond)
)

// WerkUsageDelta carries one completed werk model request's token and cost
// figures into the daemon's batched per-model usage store. AccountKey is
// optional: empty for OpenRouter and the non-secret ClientID for OpenAI SIWC.
type WerkUsageDelta struct {
	ProjectRoot      string
	Provider         string
	AccountKey       string
	Model            string
	InputTokens      int64
	OutputTokens     int64
	CachedTokens     int64
	CacheWriteTokens int64
	ReasoningTokens  int64
	CostUSD          float64
	At               int64
}

// werkModelUsageRow is the JSON-projected per-model breakdown embedded in
// werk usage cards (OpenRouter and OpenAI SIWC).
type werkModelUsageRow struct {
	Model            string                       `json:"model"`
	Requests         int64                        `json:"requests,omitempty"`
	InputTokens      int64                        `json:"inputTokens"`
	OutputTokens     int64                        `json:"outputTokens"`
	CachedTokens     int64                        `json:"cachedTokens,omitempty"`
	CacheWriteTokens int64                        `json:"cacheWriteTokens,omitempty"`
	ReasoningTokens  int64                        `json:"reasoningTokens,omitempty"`
	Tokens           int64                        `json:"tokens,omitempty"`
	CostUSD          float64                      `json:"costUsd,omitempty"`
	CostSources      usageCostSources             `json:"costSources"`
	UnpricedTokens   int64                        `json:"unpricedTokens,omitempty"`
	LegacyCostUSD    float64                      `json:"legacyCostUsd,omitempty"`
	LegacyTokens     int64                        `json:"legacyTokens,omitempty"`
	Harnesses        []usageModelHarnessBreakdown `json:"harnesses,omitempty"`
	InputSource      string                       `json:"inputSource,omitempty"`
	OutputSource     string                       `json:"outputSource,omitempty"`
	CacheReadSource  string                       `json:"cacheReadSource,omitempty"`
	CacheWriteSource string                       `json:"cacheWriteSource,omitempty"`
	UpdatedAt        int64                        `json:"updatedAt,omitempty"`
}

// werkHistoryPayload is the additive /rail/usage?history=1 werkHistory payload.
type werkHistoryPayload struct {
	SchemaVersion  int                        `json:"schemaVersion"`
	BucketMs       int64                      `json:"bucketMs"`
	WindowEnd      int64                      `json:"windowEnd"`
	RetentionDays  int                        `json:"retentionDays"`
	ModelBuckets   []werkModelBucketView      `json:"modelBuckets"`
	BalanceBuckets []openRouterBalanceViewRow `json:"balanceBuckets"`
}

type werkModelBucketView struct {
	BucketStart      int64                        `json:"bucketStart"`
	Provider         string                       `json:"provider"`
	Model            string                       `json:"model"`
	Requests         int64                        `json:"requests,omitempty"`
	InputTokens      int64                        `json:"inputTokens"`
	OutputTokens     int64                        `json:"outputTokens"`
	CachedTokens     int64                        `json:"cachedTokens,omitempty"`
	CacheWriteTokens int64                        `json:"cacheWriteTokens,omitempty"`
	ReasoningTokens  int64                        `json:"reasoningTokens,omitempty"`
	Tokens           int64                        `json:"tokens,omitempty"`
	CostUSD          float64                      `json:"costUsd,omitempty"`
	CostSources      usageCostSources             `json:"costSources"`
	UnpricedTokens   int64                        `json:"unpricedTokens,omitempty"`
	LegacyCostUSD    float64                      `json:"legacyCostUsd,omitempty"`
	LegacyTokens     int64                        `json:"legacyTokens,omitempty"`
	Harnesses        []usageModelHarnessBreakdown `json:"harnesses,omitempty"`
	InputSource      string                       `json:"inputSource,omitempty"`
	OutputSource     string                       `json:"outputSource,omitempty"`
	CacheReadSource  string                       `json:"cacheReadSource,omitempty"`
	CacheWriteSource string                       `json:"cacheWriteSource,omitempty"`
}

type openRouterBalanceViewRow struct {
	BucketStart  int64   `json:"bucketStart"`
	Balance      float64 `json:"balance"`
	TotalCredits float64 `json:"totalCredits"`
	TotalUsage   float64 `json:"totalUsage"`
	TopupUSD     float64 `json:"topupUsd"`
	UpdatedAt    int64   `json:"updatedAt"`
}

func (s *planUsageStore) loadWerkUsageFromMetaLocked(snap *wsmeta.Snapshot) {
	if snap == nil {
		return
	}
	if len(snap.WerkModelUsage) > 0 {
		if s.werkUsage == nil {
			s.werkUsage = make(map[wsmeta.WerkModelUsageKey]wsmeta.WerkModelUsage, len(snap.WerkModelUsage))
		}
		for k, v := range snap.WerkModelUsage {
			s.werkUsage[k] = v
		}
	}
	if len(snap.WerkModelUsageBuckets) > 0 {
		if s.werkBuckets == nil {
			s.werkBuckets = make(map[wsmeta.WerkModelUsageBucketKey]wsmeta.WerkModelUsageBucket, len(snap.WerkModelUsageBuckets))
		}
		for k, v := range snap.WerkModelUsageBuckets {
			s.werkBuckets[k] = v
		}
	}
	if len(snap.OpenRouterBalanceBuckets) > 0 {
		if s.openRouterBuckets == nil {
			s.openRouterBuckets = make(map[int64]wsmeta.OpenRouterBalanceBucket, len(snap.OpenRouterBalanceBuckets))
		}
		for k, v := range snap.OpenRouterBalanceBuckets {
			s.openRouterBuckets[k] = v
		}
	}
}

func sanitizeWerkUsageDelta(d WerkUsageDelta) (wsmeta.WerkModelUsage, bool) {
	provider := strings.TrimSpace(d.Provider)
	model := strings.TrimSpace(d.Model)
	accountKey := strings.TrimSpace(d.AccountKey)
	if provider == "" || model == "" {
		return wsmeta.WerkModelUsage{}, false
	}
	clamp := func(v int64) int64 {
		if v < 0 {
			return 0
		}
		return v
	}
	cost := d.CostUSD
	if math.IsNaN(cost) || math.IsInf(cost, 0) || cost < 0 {
		cost = 0
	}
	at := d.At
	if at < 0 {
		at = 0
	}
	return wsmeta.WerkModelUsage{
		Provider:         provider,
		AccountKey:       accountKey,
		Model:            model,
		Requests:         1,
		InputTokens:      clamp(d.InputTokens),
		OutputTokens:     clamp(d.OutputTokens),
		CachedTokens:     clamp(d.CachedTokens),
		CacheWriteTokens: clamp(d.CacheWriteTokens),
		ReasoningTokens:  clamp(d.ReasoningTokens),
		CostUSD:          cost,
		UpdatedAt:        at,
	}, true
}

func foldWerkUsage(dst *wsmeta.WerkModelUsage, add wsmeta.WerkModelUsage) {
	if dst.Provider == "" {
		dst.Provider = add.Provider
		dst.AccountKey = add.AccountKey
		dst.Model = add.Model
	}
	dst.Requests += add.Requests
	dst.InputTokens += add.InputTokens
	dst.OutputTokens += add.OutputTokens
	dst.CachedTokens += add.CachedTokens
	dst.CacheWriteTokens += add.CacheWriteTokens
	dst.ReasoningTokens += add.ReasoningTokens
	dst.CostUSD += add.CostUSD
	if add.UpdatedAt > dst.UpdatedAt {
		dst.UpdatedAt = add.UpdatedAt
	}
}

func foldWerkUsageBucket(dst *wsmeta.WerkModelUsageBucket, add wsmeta.WerkModelUsageBucket) {
	if dst.Provider == "" {
		dst.BucketStart = add.BucketStart
		dst.Provider = add.Provider
		dst.AccountKey = add.AccountKey
		dst.Model = add.Model
	}
	dst.Requests += add.Requests
	dst.InputTokens += add.InputTokens
	dst.OutputTokens += add.OutputTokens
	dst.CachedTokens += add.CachedTokens
	dst.CacheWriteTokens += add.CacheWriteTokens
	dst.ReasoningTokens += add.ReasoningTokens
	dst.CostUSD += add.CostUSD
	if add.UpdatedAt > dst.UpdatedAt {
		dst.UpdatedAt = add.UpdatedAt
	}
}

func (s *planUsageStore) werkDebounce() time.Duration {
	if s.werkFlushDebounce > 0 {
		return s.werkFlushDebounce
	}
	return defaultWerkUsageFlushDebounce
}

// recordWerkUsage folds one completed werk response into memory immediately so
// /rail/usage reads stay zero-I/O, and schedules a debounced SQLite delta flush.
func (s *planUsageStore) recordWerkUsage(d WerkUsageDelta) {
	if s == nil {
		return
	}
	d.ProjectRoot = normalizeUsageProjectRoot(d.ProjectRoot)
	delta, ok := sanitizeWerkUsageDelta(d)
	if !ok {
		return
	}
	if delta.UpdatedAt == 0 {
		delta.UpdatedAt = s.nowTime().UnixMilli()
	}
	key := delta.Key()
	bucketStart := wsmeta.FloorWerkBucketStart(delta.UpdatedAt)
	var bDelta wsmeta.WerkModelUsageBucket
	if bucketStart > 0 {
		bDelta = wsmeta.WerkModelUsageBucket{
			BucketStart:      bucketStart,
			Provider:         delta.Provider,
			AccountKey:       delta.AccountKey,
			Model:            delta.Model,
			Requests:         delta.Requests,
			InputTokens:      delta.InputTokens,
			OutputTokens:     delta.OutputTokens,
			CachedTokens:     delta.CachedTokens,
			CacheWriteTokens: delta.CacheWriteTokens,
			ReasoningTokens:  delta.ReasoningTokens,
			CostUSD:          delta.CostUSD,
			UpdatedAt:        delta.UpdatedAt,
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.werkUsage == nil {
		s.werkUsage = map[wsmeta.WerkModelUsageKey]wsmeta.WerkModelUsage{}
	}
	cur := s.werkUsage[key]
	foldWerkUsage(&cur, delta)
	s.werkUsage[key] = cur

	if bucketStart > 0 {
		if s.werkBuckets == nil {
			s.werkBuckets = map[wsmeta.WerkModelUsageBucketKey]wsmeta.WerkModelUsageBucket{}
		}
		bk := bDelta.Key()
		bCur := s.werkBuckets[bk]
		foldWerkUsageBucket(&bCur, bDelta)
		s.werkBuckets[bk] = bCur
	}

	daily := werkDailyFromBucket(bDelta, d.ProjectRoot)
	if daily.DayStart > 0 {
		if s.werkDaily == nil {
			s.werkDaily = map[wsmeta.WerkModelUsageDailyKey]wsmeta.WerkModelUsageDaily{}
		}
		addWerkDaily(s.werkDaily, daily)
	}
	if s.meta == nil {
		return
	}
	if daily.DayStart > 0 {
		if s.werkDailyPending == nil {
			s.werkDailyPending = map[wsmeta.WerkModelUsageDailyKey]wsmeta.WerkModelUsageDaily{}
		}
		addWerkDaily(s.werkDailyPending, daily)
	}

	if s.werkPending == nil {
		s.werkPending = map[wsmeta.WerkModelUsageKey]wsmeta.WerkModelUsage{}
	}
	pend := s.werkPending[key]
	foldWerkUsage(&pend, delta)
	s.werkPending[key] = pend

	if bucketStart > 0 {
		if s.werkBucketPending == nil {
			s.werkBucketPending = map[wsmeta.WerkModelUsageBucketKey]wsmeta.WerkModelUsageBucket{}
		}
		bk := bDelta.Key()
		bPend := s.werkBucketPending[bk]
		foldWerkUsageBucket(&bPend, bDelta)
		s.werkBucketPending[bk] = bPend
	}

	if s.closed {
		return
	}
	if s.werkFlushTimer == nil {
		s.werkFlushTimer = time.AfterFunc(s.werkDebounce(), s.flushWerkUsageFromTimer)
	}
}

func (s *planUsageStore) flushWerkUsageFromTimer() {
	s.mu.Lock()
	s.werkFlushTimer = nil
	if s.closed || s.meta == nil || (len(s.werkPending) == 0 && len(s.werkBucketPending) == 0) {
		s.mu.Unlock()
		return
	}
	s.probes.Add(1)
	ctx := s.lifetimeCtx
	s.mu.Unlock()
	defer s.probes.Done()
	_ = s.flushWerkUsage(ctx)
}

func (s *planUsageStore) stopWerkFlushLocked() {
	if s.werkFlushTimer != nil {
		s.werkFlushTimer.Stop()
		s.werkFlushTimer = nil
	}
}

func werkRetentionCutoffMs(nowMs int64) int64 {
	if nowMs <= werkUsageRetentionMs {
		return 0
	}
	return wsmeta.FloorWerkBucketStart(nowMs - werkUsageRetentionMs)
}

// flushWerkUsage drains accumulated in-memory per-model lifetime and 3-hour
// bucket deltas into wsmeta in one WAL transaction with 14-day retention
// pruning. Transient write errors restore both drained batches so no usage is
// dropped.
func (s *planUsageStore) flushWerkUsage(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.usageFlushMu.Lock()
	defer s.usageFlushMu.Unlock()
	s.mu.Lock()
	s.stopWerkFlushLocked()
	meta := s.meta
	if meta == nil || (len(s.werkPending) == 0 && len(s.werkBucketPending) == 0) {
		s.mu.Unlock()
		return nil
	}
	batch := make([]wsmeta.WerkModelUsage, 0, len(s.werkPending))
	for _, v := range s.werkPending {
		batch = append(batch, v)
	}
	s.werkPending = nil
	bucketBatch := make([]wsmeta.WerkModelUsageBucket, 0, len(s.werkBucketPending))
	for _, v := range s.werkBucketPending {
		bucketBatch = append(bucketBatch, v)
	}
	s.werkBucketPending = nil
	dailyBatch := make([]wsmeta.WerkModelUsageDaily, 0, len(s.werkDailyPending))
	roots := map[string]bool{}
	for _, v := range s.werkDailyPending {
		dailyBatch = append(dailyBatch, v)
		roots[v.ProjectRoot] = true
	}
	s.werkDailyPending = nil
	now := s.nowTime()
	pruneBefore := werkRetentionCutoffMs(now.UnixMilli())
	dailyPruneBefore := s.dailyRetentionCutoffMs(now)
	workspaces := s.usageWorkspaceBatchLocked(roots, now.UnixMilli())
	s.mu.Unlock()

	if ctx == nil {
		ctx = context.Background()
	}
	err := meta.AddWerkModelUsageAndBucketDeltas(ctx, batch, bucketBatch, pruneBefore, dailyBatch, dailyPruneBefore, workspaces)
	if err != nil {
		s.mu.Lock()
		if len(batch) > 0 {
			if s.werkPending == nil {
				s.werkPending = make(map[wsmeta.WerkModelUsageKey]wsmeta.WerkModelUsage, len(batch))
			}
			for _, v := range batch {
				k := v.Key()
				cur := s.werkPending[k]
				foldWerkUsage(&cur, v)
				s.werkPending[k] = cur
			}
		}
		if len(bucketBatch) > 0 {
			if s.werkBucketPending == nil {
				s.werkBucketPending = make(map[wsmeta.WerkModelUsageBucketKey]wsmeta.WerkModelUsageBucket, len(bucketBatch))
			}
			for _, v := range bucketBatch {
				k := v.Key()
				cur := s.werkBucketPending[k]
				foldWerkUsageBucket(&cur, v)
				s.werkBucketPending[k] = cur
			}
		}
		if len(dailyBatch) > 0 {
			if s.werkDailyPending == nil {
				s.werkDailyPending = map[wsmeta.WerkModelUsageDailyKey]wsmeta.WerkModelUsageDaily{}
			}
			for _, v := range dailyBatch {
				addWerkDaily(s.werkDailyPending, v)
			}
		}
		if !s.closed && !errors.Is(err, wsmeta.ErrClosed) && s.werkFlushTimer == nil {
			s.werkFlushTimer = time.AfterFunc(s.werkDebounce(), s.flushWerkUsageFromTimer)
		}
		s.mu.Unlock()
		return err
	}
	if err == nil {
		s.mu.Lock()
		s.applyUsageWorkspacesLocked(workspaces)
		for k := range s.werkDaily {
			if k.DayStart < dailyPruneBefore {
				delete(s.werkDaily, k)
			}
		}
		s.pruneUsageWorkspacesLocked()
		for k := range s.werkBuckets {
			if k.BucketStart < pruneBefore {
				delete(s.werkBuckets, k)
			}
		}
		pruneOpenRouterUsageLocked(s.openRouterUsage, pruneBefore)
		s.mu.Unlock()
	}
	return err
}

// werkHistoryView projects sparse 3-hour model usage buckets and OpenRouter
// balance snapshots across the last 8 days strictly from RAM (zero disk I/O).
func (s *planUsageStore) werkHistoryView(nowMs int64) *werkHistoryPayload {
	if s == nil {
		return nil
	}
	bucketNow := wsmeta.FloorWerkBucketStart(nowMs)
	if bucketNow <= 0 {
		return nil
	}
	windowEnd := bucketNow + wsmeta.WerkUsageBucketMs
	cutoff := windowEnd - werkHistoryWindowMs

	var activeOpenAIClientID string
	openAIStore := s.openAIStore()
	if openAIStore != nil {
		if id := openAIStore.ActiveOpenAIUsageIdentity(); id.Configured {
			activeOpenAIClientID = strings.TrimSpace(id.ClientID)
		}
	}

	catalog := s.pricingCatalog()

	s.mu.Lock()
	defer s.mu.Unlock()
	if activeOpenAIClientID == "" && openAIStore == nil {
		activeOpenAIClientID = strings.TrimSpace(s.werkOpenAIClientID)
	}

	type aggKey struct {
		bucketStart int64
		provider    string
		model       string
	}
	openRouterProvider := string(wscred.ProviderOpenRouter)
	openAIProvider := string(wscred.ProviderOpenAI)

	agg := map[aggKey]*werkModelBucketView{}
	for _, b := range s.werkBuckets {
		if b.BucketStart < cutoff {
			continue
		}
		switch b.Provider {
		case openRouterProvider:
			// OpenRouter legacy rows are folded by openRouterUnifiedHistoryLocked
			// so admitted ledger detail and legacy overlap stay deduplicated.
			continue
		case openAIProvider:
			if activeOpenAIClientID == "" || b.AccountKey != activeOpenAIClientID {
				continue
			}
		default:
			continue
		}
		if b.Requests == 0 && b.InputTokens == 0 && b.OutputTokens == 0 &&
			b.CachedTokens == 0 && b.CacheWriteTokens == 0 && b.ReasoningTokens == 0 && b.CostUSD == 0 {
			continue
		}
		k := aggKey{bucketStart: b.BucketStart, provider: b.Provider, model: b.Model}
		row := agg[k]
		if row == nil {
			row = &werkModelBucketView{
				BucketStart: b.BucketStart,
				Provider:    b.Provider,
				Model:       b.Model,
			}
			agg[k] = row
		}
		row.Requests += b.Requests
		row.InputTokens += b.InputTokens
		row.OutputTokens += b.OutputTokens
		row.CachedTokens += b.CachedTokens
		row.CacheWriteTokens += b.CacheWriteTokens
		row.ReasoningTokens += b.ReasoningTokens
		row.CostUSD += b.CostUSD
	}

	modelBuckets := make([]werkModelBucketView, 0, len(agg))
	for _, row := range agg {
		modelBuckets = append(modelBuckets, *row)
	}
	modelBuckets = append(modelBuckets, s.openRouterUnifiedHistoryLocked(catalog, cutoff)...)
	sort.Slice(modelBuckets, func(i, j int) bool {
		if modelBuckets[i].BucketStart != modelBuckets[j].BucketStart {
			return modelBuckets[i].BucketStart < modelBuckets[j].BucketStart
		}
		if modelBuckets[i].Provider != modelBuckets[j].Provider {
			return modelBuckets[i].Provider < modelBuckets[j].Provider
		}
		return modelBuckets[i].Model < modelBuckets[j].Model
	})

	balanceBuckets := make([]openRouterBalanceViewRow, 0, len(s.openRouterBuckets))
	for _, b := range s.openRouterBuckets {
		if b.BucketStart < cutoff {
			continue
		}
		balanceBuckets = append(balanceBuckets, openRouterBalanceViewRow{
			BucketStart:  b.BucketStart,
			Balance:      b.BalanceUSD,
			TotalCredits: b.TotalCredits,
			TotalUsage:   b.TotalUsage,
			TopupUSD:     b.TopupUSD,
			UpdatedAt:    b.UpdatedAt,
		})
	}
	sort.Slice(balanceBuckets, func(i, j int) bool {
		return balanceBuckets[i].BucketStart < balanceBuckets[j].BucketStart
	})

	if len(modelBuckets) == 0 && len(balanceBuckets) == 0 {
		return nil
	}
	return &werkHistoryPayload{
		SchemaVersion:  1,
		BucketMs:       wsmeta.WerkUsageBucketMs,
		WindowEnd:      windowEnd,
		RetentionDays:  werkUsageRetentionDays,
		ModelBuckets:   modelBuckets,
		BalanceBuckets: balanceBuckets,
	}
}

// werkModelRowsLocked returns per-model usage rows for provider and accountKey
// from memory (zero disk I/O). When filterAccount is true, only rows matching
// accountKey are included; otherwise all account keys for provider are folded
// by model.
func (s *planUsageStore) werkModelRowsLocked(provider string, filterAccount bool, accountKey string, tokenFirst bool) ([]werkModelUsageRow, int64, int64, float64, int64) {
	if provider == string(wscred.ProviderOpenRouter) {
		rows, totalIn, totalOut, totalCost, latestAt := s.openRouterUnifiedModelsLocked(s.pricingCatalog())
		if tokenFirst && len(rows) > 1 {
			sort.Slice(rows, func(i, j int) bool {
				ti := rows[i].InputTokens + rows[i].OutputTokens
				tj := rows[j].InputTokens + rows[j].OutputTokens
				if ti != tj {
					return ti > tj
				}
				return rows[i].Model < rows[j].Model
			})
		}
		return rows, totalIn, totalOut, totalCost, latestAt
	}
	if len(s.werkUsage) == 0 {
		return nil, 0, 0, 0, 0
	}
	byModel := map[string]*werkModelUsageRow{}
	var totalIn, totalOut, latestAt int64
	var totalCost float64
	for _, u := range s.werkUsage {
		if u.Provider != provider {
			continue
		}
		if filterAccount && u.AccountKey != accountKey {
			continue
		}
		row := byModel[u.Model]
		if row == nil {
			row = &werkModelUsageRow{Model: u.Model}
			byModel[u.Model] = row
		}
		row.Requests += u.Requests
		row.InputTokens += u.InputTokens
		row.OutputTokens += u.OutputTokens
		row.CachedTokens += u.CachedTokens
		row.CacheWriteTokens += u.CacheWriteTokens
		row.ReasoningTokens += u.ReasoningTokens
		row.CostUSD += u.CostUSD
		if u.UpdatedAt > row.UpdatedAt {
			row.UpdatedAt = u.UpdatedAt
		}
		totalIn += u.InputTokens
		totalOut += u.OutputTokens
		totalCost += u.CostUSD
		if u.UpdatedAt > latestAt {
			latestAt = u.UpdatedAt
		}
	}
	if len(byModel) == 0 {
		return nil, 0, 0, 0, 0
	}
	rows := make([]werkModelUsageRow, 0, len(byModel))
	for _, row := range byModel {
		rows = append(rows, *row)
	}
	sort.Slice(rows, func(i, j int) bool {
		if tokenFirst {
			ti := rows[i].InputTokens + rows[i].OutputTokens
			tj := rows[j].InputTokens + rows[j].OutputTokens
			if ti != tj {
				return ti > tj
			}
		} else if rows[i].CostUSD != rows[j].CostUSD {
			return rows[i].CostUSD > rows[j].CostUSD
		}
		ti := rows[i].InputTokens + rows[i].OutputTokens
		tj := rows[j].InputTokens + rows[j].OutputTokens
		if ti != tj {
			return ti > tj
		}
		return rows[i].Model < rows[j].Model
	})
	return rows, totalIn, totalOut, totalCost, latestAt
}
