package wsmeta

import (
	"context"
	"database/sql"
	"math"
	"strings"
)

// WerkUsageBucketMs is the fixed 3-hour UTC bucket width in milliseconds.
const WerkUsageBucketMs int64 = 3 * 60 * 60 * 1000

// WerkUsageRetentionDays is the legacy 14-day retention horizon for Werk
// 3-hour buckets. Downstream projections use the same horizon when they read
// ledger-derived OpenRouter detail.
const WerkUsageRetentionDays = 14

// WerkUsageRetentionMs is WerkUsageRetentionDays in milliseconds.
const WerkUsageRetentionMs int64 = int64(WerkUsageRetentionDays) * 24 * 60 * 60 * 1000

// FloorWerkBucketStart aligns a positive epoch-millisecond timestamp down to
// its 3-hour UTC boundary. Non-positive or sub-bucket timestamps return 0.
func FloorWerkBucketStart(ms int64) int64 {
	if ms < WerkUsageBucketMs {
		return 0
	}
	return (ms / WerkUsageBucketMs) * WerkUsageBucketMs
}

// WerkModelUsageKey identifies one persisted werk per-model usage aggregate.
// AccountKey is optional: empty for single-key providers (e.g. OpenRouter) and
// the non-secret ClientID for OpenAI SIWC accounts (1809).
type WerkModelUsageKey struct {
	Provider   string
	AccountKey string
	Model      string
}

// WerkModelUsage holds cumulative token and cost aggregates (or a batch delta
// to add) for one (Provider, AccountKey, Model) tuple.
type WerkModelUsage struct {
	Provider         string
	AccountKey       string
	Model            string
	Requests         int64
	InputTokens      int64
	OutputTokens     int64
	CachedTokens     int64
	CacheWriteTokens int64
	ReasoningTokens  int64
	CostUSD          float64
	UpdatedAt        int64
}

// WerkUsage converts this admitted event into a compatibility Werk per-model
// delta. It returns false when the event carries no Werk compatibility detail
// (or lacks provider/model identity). Input is normalized back to the legacy
// total by adding cache-read tokens to raw input; reasoning remains a subset of
// output and never adds to coverage. Cost is copied only when reported and is
// never estimated.
func (ev HarnessCostEvent) WerkUsage() (WerkModelUsage, bool) {
	if ev.Werk == nil {
		return WerkModelUsage{}, false
	}
	provider := strings.TrimSpace(ev.Provider)
	model := strings.TrimSpace(ev.Werk.Model)
	if provider == "" || model == "" {
		return WerkModelUsage{}, false
	}
	cacheRead := clampNonNegative(ev.CacheReadTokens)
	cost := 0.0
	if ev.Cost.Total != nil && !math.IsNaN(*ev.Cost.Total) && !math.IsInf(*ev.Cost.Total, 0) && *ev.Cost.Total > 0 {
		cost = *ev.Cost.Total
	}
	return WerkModelUsage{
		Provider:         provider,
		AccountKey:       strings.TrimSpace(ev.AccountKey),
		Model:            model,
		Requests:         1,
		InputTokens:      clampNonNegative(ev.InputTokens) + cacheRead,
		OutputTokens:     clampNonNegative(ev.OutputTokens),
		CachedTokens:     cacheRead,
		CacheWriteTokens: clampNonNegative(ev.CacheWriteTokens),
		ReasoningTokens:  clampNonNegative(ev.Werk.ReasoningTokens),
		CostUSD:          cost,
		UpdatedAt:        clampNonNegative(ev.TsMs),
	}, true
}

// Key returns the aggregate's map key.
func (u WerkModelUsage) Key() WerkModelUsageKey {
	return WerkModelUsageKey{
		Provider:   u.Provider,
		AccountKey: u.AccountKey,
		Model:      u.Model,
	}
}

// WerkModelUsageBucketKey identifies one persisted 3-hour UTC per-model bucket.
type WerkModelUsageBucketKey struct {
	BucketStart int64
	Provider    string
	AccountKey  string
	Model       string
}

// WerkModelUsageBucket holds token and cost aggregates (or a batch delta to
// add) for one (BucketStart, Provider, AccountKey, Model) 3-hour UTC bucket.
type WerkModelUsageBucket struct {
	BucketStart      int64
	Provider         string
	AccountKey       string
	Model            string
	Requests         int64
	InputTokens      int64
	OutputTokens     int64
	CachedTokens     int64
	CacheWriteTokens int64
	ReasoningTokens  int64
	CostUSD          float64
	UpdatedAt        int64
}

// Key returns the bucket's map key.
func (b WerkModelUsageBucket) Key() WerkModelUsageBucketKey {
	return WerkModelUsageBucketKey{
		BucketStart: b.BucketStart,
		Provider:    b.Provider,
		AccountKey:  b.AccountKey,
		Model:       b.Model,
	}
}

// OpenRouterBalanceBucket holds the latest observed OpenRouter balance/credit
// snapshot and accumulated detected top-up delta within one 3-hour UTC bucket.
type OpenRouterBalanceBucket struct {
	BucketStart  int64
	BalanceUSD   float64
	TotalCredits float64
	TotalUsage   float64
	TopupUSD     float64
	UpdatedAt    int64
}

func sanitizeWerkUsageDelta(d WerkModelUsage) (WerkModelUsage, bool) {
	d.Provider = strings.TrimSpace(d.Provider)
	d.AccountKey = strings.TrimSpace(d.AccountKey)
	d.Model = strings.TrimSpace(d.Model)
	if d.Provider == "" || d.Model == "" {
		return WerkModelUsage{}, false
	}
	if d.Requests < 0 {
		d.Requests = 0
	}
	if d.InputTokens < 0 {
		d.InputTokens = 0
	}
	if d.OutputTokens < 0 {
		d.OutputTokens = 0
	}
	if d.CachedTokens < 0 {
		d.CachedTokens = 0
	}
	if d.CacheWriteTokens < 0 {
		d.CacheWriteTokens = 0
	}
	if d.ReasoningTokens < 0 {
		d.ReasoningTokens = 0
	}
	if math.IsNaN(d.CostUSD) || math.IsInf(d.CostUSD, 0) || d.CostUSD < 0 {
		d.CostUSD = 0
	}
	if d.UpdatedAt < 0 {
		d.UpdatedAt = 0
	}
	return d, true
}

func sanitizeWerkUsageBucketDelta(b WerkModelUsageBucket) (WerkModelUsageBucket, bool) {
	b.BucketStart = FloorWerkBucketStart(b.BucketStart)
	if b.BucketStart <= 0 {
		return WerkModelUsageBucket{}, false
	}
	u, ok := sanitizeWerkUsageDelta(WerkModelUsage{
		Provider:         b.Provider,
		AccountKey:       b.AccountKey,
		Model:            b.Model,
		Requests:         b.Requests,
		InputTokens:      b.InputTokens,
		OutputTokens:     b.OutputTokens,
		CachedTokens:     b.CachedTokens,
		CacheWriteTokens: b.CacheWriteTokens,
		ReasoningTokens:  b.ReasoningTokens,
		CostUSD:          b.CostUSD,
		UpdatedAt:        b.UpdatedAt,
	})
	if !ok {
		return WerkModelUsageBucket{}, false
	}
	return WerkModelUsageBucket{
		BucketStart:      b.BucketStart,
		Provider:         u.Provider,
		AccountKey:       u.AccountKey,
		Model:            u.Model,
		Requests:         u.Requests,
		InputTokens:      u.InputTokens,
		OutputTokens:     u.OutputTokens,
		CachedTokens:     u.CachedTokens,
		CacheWriteTokens: u.CacheWriteTokens,
		ReasoningTokens:  u.ReasoningTokens,
		CostUSD:          u.CostUSD,
		UpdatedAt:        u.UpdatedAt,
	}, true
}

func sanitizeOpenRouterBalanceBucket(b OpenRouterBalanceBucket) (OpenRouterBalanceBucket, bool) {
	b.BucketStart = FloorWerkBucketStart(b.BucketStart)
	if b.BucketStart <= 0 {
		return OpenRouterBalanceBucket{}, false
	}
	if math.IsNaN(b.BalanceUSD) || math.IsInf(b.BalanceUSD, 0) ||
		math.IsNaN(b.TotalCredits) || math.IsInf(b.TotalCredits, 0) ||
		math.IsNaN(b.TotalUsage) || math.IsInf(b.TotalUsage, 0) {
		return OpenRouterBalanceBucket{}, false
	}
	if math.IsNaN(b.TopupUSD) || math.IsInf(b.TopupUSD, 0) || b.TopupUSD < 0 {
		b.TopupUSD = 0
	}
	if b.UpdatedAt < 0 {
		b.UpdatedAt = 0
	}
	return b, true
}

// AddWerkModelUsageDeltas folds a batch of per-model usage deltas into
// werk_model_usage in a single relaxed-durability WAL transaction. Empty or
// malformed entries are skipped; a batch with no valid entries commits nothing.
func (s *Store) AddWerkModelUsageDeltas(ctx context.Context, deltas []WerkModelUsage) error {
	return s.AddWerkModelUsageAndBucketDeltas(ctx, deltas, nil, 0, nil, 0, nil)
}

// AddWerkModelUsageAndBucketDeltas folds lifetime per-model usage deltas into
// werk_model_usage, folds 3-hour UTC bucket deltas into
// werk_model_usage_buckets, and prunes buckets older than pruneBeforeMs inside
// one relaxed-durability WAL transaction. Daily deltas and workspace mappings
// share that transaction; dailyPruneBeforeMs prunes only daily history.
func (s *Store) AddWerkModelUsageAndBucketDeltas(ctx context.Context, deltas []WerkModelUsage, buckets []WerkModelUsageBucket, pruneBeforeMs int64, daily []WerkModelUsageDaily, dailyPruneBeforeMs int64, workspaces []UsageProjectWorkspace) error {
	cleanDeltas := make([]WerkModelUsage, 0, len(deltas))
	for _, raw := range deltas {
		if d, ok := sanitizeWerkUsageDelta(raw); ok {
			cleanDeltas = append(cleanDeltas, d)
		}
	}
	cleanBuckets := make([]WerkModelUsageBucket, 0, len(buckets))
	for _, raw := range buckets {
		if b, ok := sanitizeWerkUsageBucketDelta(raw); ok {
			if pruneBeforeMs > 0 && b.BucketStart < pruneBeforeMs {
				continue
			}
			cleanBuckets = append(cleanBuckets, b)
		}
	}
	cleanDaily := sanitizeWerkModelUsageDaily(daily, dailyPruneBeforeMs)
	cleanWorkspaces := sanitizeUsageProjectWorkspaces(workspaces)
	if len(cleanDeltas) == 0 && len(cleanBuckets) == 0 && len(cleanDaily) == 0 && len(cleanWorkspaces) == 0 && pruneBeforeMs <= 0 && dailyPruneBeforeMs <= 0 {
		return nil
	}
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		if err := upsertWerkModelUsageTx(ctx, tx, cleanDeltas); err != nil {
			return err
		}
		if err := upsertWerkModelUsageBucketsTx(ctx, tx, cleanBuckets); err != nil {
			return err
		}
		if err := pruneWerkModelUsageBucketsTx(ctx, tx, pruneBeforeMs); err != nil {
			return err
		}
		if err := addWerkModelUsageDaily(ctx, tx, cleanDaily); err != nil {
			return err
		}
		if err := upsertUsageProjectWorkspaces(ctx, tx, cleanWorkspaces); err != nil {
			return err
		}
		if dailyPruneBeforeMs > 0 {
			if err := pruneWerkModelUsageDailyTx(ctx, tx, dailyPruneBeforeMs); err != nil {
				return err
			}
			if err := pruneUsageProjectWorkspaces(ctx, tx); err != nil {
				return err
			}
		}
		return nil
	})
}

func upsertWerkModelUsageTx(ctx context.Context, tx *sql.Tx, deltas []WerkModelUsage) error {
	if len(deltas) == 0 {
		return nil
	}
	stmt, err := tx.PrepareContext(driverCtx(ctx), `INSERT INTO werk_model_usage(
		provider, account_key, model,
		requests, input_tokens, output_tokens, cached_tokens, cache_write_tokens, reasoning_tokens, cost_usd, updated_at
	) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(provider, account_key, model) DO UPDATE SET
		requests = werk_model_usage.requests + excluded.requests,
		input_tokens = werk_model_usage.input_tokens + excluded.input_tokens,
		output_tokens = werk_model_usage.output_tokens + excluded.output_tokens,
		cached_tokens = werk_model_usage.cached_tokens + excluded.cached_tokens,
		cache_write_tokens = werk_model_usage.cache_write_tokens + excluded.cache_write_tokens,
		reasoning_tokens = werk_model_usage.reasoning_tokens + excluded.reasoning_tokens,
		cost_usd = werk_model_usage.cost_usd + excluded.cost_usd,
		updated_at = MAX(werk_model_usage.updated_at, excluded.updated_at)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, d := range deltas {
		if _, err := stmt.ExecContext(driverCtx(ctx),
			d.Provider, d.AccountKey, d.Model,
			d.Requests, d.InputTokens, d.OutputTokens,
			d.CachedTokens, d.CacheWriteTokens, d.ReasoningTokens,
			d.CostUSD, d.UpdatedAt,
		); err != nil {
			return err
		}
	}
	return nil
}

func upsertWerkModelUsageBucketsTx(ctx context.Context, tx *sql.Tx, buckets []WerkModelUsageBucket) error {
	if len(buckets) == 0 {
		return nil
	}
	stmt, err := tx.PrepareContext(driverCtx(ctx), `INSERT INTO werk_model_usage_buckets(
		bucket_start, provider, account_key, model,
		requests, input_tokens, output_tokens, cached_tokens, cache_write_tokens, reasoning_tokens, cost_usd, updated_at
	) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(bucket_start, provider, account_key, model) DO UPDATE SET
		requests = werk_model_usage_buckets.requests + excluded.requests,
		input_tokens = werk_model_usage_buckets.input_tokens + excluded.input_tokens,
		output_tokens = werk_model_usage_buckets.output_tokens + excluded.output_tokens,
		cached_tokens = werk_model_usage_buckets.cached_tokens + excluded.cached_tokens,
		cache_write_tokens = werk_model_usage_buckets.cache_write_tokens + excluded.cache_write_tokens,
		reasoning_tokens = werk_model_usage_buckets.reasoning_tokens + excluded.reasoning_tokens,
		cost_usd = werk_model_usage_buckets.cost_usd + excluded.cost_usd,
		updated_at = MAX(werk_model_usage_buckets.updated_at, excluded.updated_at)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, b := range buckets {
		if _, err := stmt.ExecContext(driverCtx(ctx),
			b.BucketStart, b.Provider, b.AccountKey, b.Model,
			b.Requests, b.InputTokens, b.OutputTokens,
			b.CachedTokens, b.CacheWriteTokens, b.ReasoningTokens,
			b.CostUSD, b.UpdatedAt,
		); err != nil {
			return err
		}
	}
	return nil
}

func pruneWerkModelUsageBucketsTx(ctx context.Context, tx *sql.Tx, pruneBeforeMs int64) error {
	if pruneBeforeMs <= 0 {
		return nil
	}
	_, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM werk_model_usage_buckets WHERE bucket_start < ?`, pruneBeforeMs)
	return err
}

func pruneWerkModelUsageDailyTx(ctx context.Context, tx *sql.Tx, pruneBeforeMs int64) error {
	if pruneBeforeMs <= 0 {
		return nil
	}
	_, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM werk_model_usage_daily WHERE day_start < ?`, pruneBeforeMs)
	return err
}

// UpsertOpenRouterBalanceBucket writes one 3-hour UTC OpenRouter balance
// snapshot and prunes rows older than pruneBeforeMs in one relaxed-durability
// WAL transaction. Malformed or non-finite entries commit nothing.
func (s *Store) UpsertOpenRouterBalanceBucket(ctx context.Context, bucket OpenRouterBalanceBucket, pruneBeforeMs int64) error {
	clean, ok := sanitizeOpenRouterBalanceBucket(bucket)
	if !ok {
		return nil
	}
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO openrouter_balance_buckets(
			bucket_start, balance_usd, total_credits, total_usage, topup_usd, updated_at
		) VALUES(?, ?, ?, ?, ?, ?)
		ON CONFLICT(bucket_start) DO UPDATE SET
			balance_usd = excluded.balance_usd,
			total_credits = excluded.total_credits,
			total_usage = excluded.total_usage,
			topup_usd = excluded.topup_usd,
			updated_at = excluded.updated_at
		WHERE excluded.updated_at >= openrouter_balance_buckets.updated_at`,
			clean.BucketStart, clean.BalanceUSD, clean.TotalCredits, clean.TotalUsage, clean.TopupUSD, clean.UpdatedAt,
		); err != nil {
			return err
		}
		if pruneBeforeMs > 0 {
			if _, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM openrouter_balance_buckets WHERE bucket_start < ?`, pruneBeforeMs); err != nil {
				return err
			}
		}
		return nil
	})
}
