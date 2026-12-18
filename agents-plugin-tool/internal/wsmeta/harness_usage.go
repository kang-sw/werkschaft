package wsmeta

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// HarnessUsageBucketMs is the fixed 1-hour UTC bucket width in milliseconds.
const HarnessUsageBucketMs int64 = 60 * 60 * 1000

// HarnessUsageRetentionDays is the default 35-day retention horizon for 1-hour
// token usage buckets.
const HarnessUsageRetentionDays = 35

// HarnessUsageRetentionMs is HarnessUsageRetentionDays in milliseconds.
const HarnessUsageRetentionMs int64 = int64(HarnessUsageRetentionDays) * 24 * HarnessUsageBucketMs

// FloorHarnessBucketStart aligns a positive epoch-millisecond timestamp down
// to its 1-hour UTC boundary. Non-positive timestamps return 0.
func FloorHarnessBucketStart(ms int64) int64 {
	if ms <= 0 {
		return 0
	}
	return (ms / HarnessUsageBucketMs) * HarnessUsageBucketMs
}

// HarnessTokenUsageKey identifies one 1-hour UTC token usage bucket.
type HarnessTokenUsageKey struct {
	BucketStart int64
	Harness     string
	AccountKey  string
	Model       string
}

// HarnessTokenUsageBucket holds cumulative token deltas (or a delta to add)
// for one (BucketStart, Harness, AccountKey, Model) 1-hour UTC bucket.
// InputTokens is always normalized raw non-cached input tokens.
type HarnessTokenUsageBucket struct {
	Attribution CostAttribution
	BucketStart int64
	Harness     string
	AccountKey  string
	Model       string
	// OpenRouterFingerprint is populated only on OpenRouterUsage snapshot rows:
	// canonical lowercase SHA-256 hex or empty when unattributed.
	OpenRouterFingerprint string `json:"-"`
	InputTokens           int64
	OutputTokens          int64
	CacheReadTokens       int64
	CacheWriteTokens      int64
	Turns                 int64
	UpdatedAt             int64
}

// Key returns the bucket's map key.
func (b HarnessTokenUsageBucket) Key() HarnessTokenUsageKey {
	return HarnessTokenUsageKey{
		BucketStart: b.BucketStart,
		Harness:     b.Harness,
		AccountKey:  b.AccountKey,
		Model:       b.Model,
	}
}

func clampNonNegative(v int64) int64 {
	if v < 0 {
		return 0
	}
	return v
}

func sanitizeHarnessTokenUsageBucket(b HarnessTokenUsageBucket) (HarnessTokenUsageBucket, bool) {
	b.Harness = strings.TrimSpace(b.Harness)
	b.AccountKey = strings.TrimSpace(b.AccountKey)
	b.Model = strings.TrimSpace(b.Model)
	if b.Harness == "" || b.Model == "" {
		return HarnessTokenUsageBucket{}, false
	}
	if b.BucketStart <= 0 && b.UpdatedAt > 0 {
		b.BucketStart = FloorHarnessBucketStart(b.UpdatedAt)
	} else {
		b.BucketStart = FloorHarnessBucketStart(b.BucketStart)
	}
	if b.BucketStart <= 0 {
		return HarnessTokenUsageBucket{}, false
	}
	b.InputTokens = clampNonNegative(b.InputTokens)
	b.OutputTokens = clampNonNegative(b.OutputTokens)
	b.CacheReadTokens = clampNonNegative(b.CacheReadTokens)
	b.CacheWriteTokens = clampNonNegative(b.CacheWriteTokens)
	b.Turns = clampNonNegative(b.Turns)
	if b.UpdatedAt < 0 {
		b.UpdatedAt = 0
	}
	return b, true
}

// RecordHarnessTokenUsage upserts a single token usage delta into its 1-hour UTC
// bucket for atMs and optionally prunes buckets older than 35 days relative to
// atMs (when pruneBeforeMs > 0, that explicit threshold is used instead).
func (s *Store) RecordHarnessTokenUsage(
	ctx context.Context,
	atMs int64,
	harness, accountKey, model string,
	inputTokens, outputTokens, cacheReadTokens, cacheWriteTokens, turns int64,
	pruneBeforeMs int64,
) error {
	if atMs <= 0 {
		atMs = time.Now().UnixMilli()
	}
	bucket := HarnessTokenUsageBucket{
		BucketStart:      FloorHarnessBucketStart(atMs),
		Harness:          harness,
		AccountKey:       accountKey,
		Model:            model,
		InputTokens:      inputTokens,
		OutputTokens:     outputTokens,
		CacheReadTokens:  cacheReadTokens,
		CacheWriteTokens: cacheWriteTokens,
		Turns:            turns,
		UpdatedAt:        atMs,
	}
	if pruneBeforeMs <= 0 && bucket.BucketStart > HarnessUsageRetentionMs {
		pruneBeforeMs = bucket.BucketStart - HarnessUsageRetentionMs
	}
	daily := HarnessTokenUsageDaily{
		DayStart: FloorUTCDayStart(atMs), Harness: harness, AccountKey: accountKey, Model: model,
		InputTokens: inputTokens, OutputTokens: outputTokens,
		CacheReadTokens: cacheReadTokens, CacheWriteTokens: cacheWriteTokens, Turns: turns, UpdatedAt: atMs,
	}
	return s.AddHarnessTokenUsageBuckets(ctx, []HarnessTokenUsageBucket{bucket}, pruneBeforeMs, []HarnessTokenUsageDaily{daily}, 0, nil)
}

// AddHarnessTokenUsageBuckets atomically upserts batched 1-hour token usage
// bucket deltas in one relaxed WAL transaction and optionally deletes buckets
// strictly older than pruneBeforeMs (when > 0). Daily deltas and workspace
// mappings share that transaction; dailyPruneBeforeMs prunes only daily history.
func (s *Store) AddHarnessTokenUsageBuckets(ctx context.Context, buckets []HarnessTokenUsageBucket, pruneBeforeMs int64, daily []HarnessTokenUsageDaily, dailyPruneBeforeMs int64, workspaces []UsageProjectWorkspace) error {
	return s.FlushHarnessTokenUsage(ctx, HarnessTokenUsageFlush{
		Buckets: buckets, PruneBeforeMs: pruneBeforeMs, Daily: daily,
		DailyPruneBeforeMs: dailyPruneBeforeMs, Workspaces: workspaces,
	})
}

// FlushHarnessTokenUsage writes global usage and session history in one relaxed-WAL transaction.
func (s *Store) FlushHarnessTokenUsage(ctx context.Context, f HarnessTokenUsageFlush) error {
	buckets, pruneBeforeMs := f.Buckets, f.PruneBeforeMs
	daily, dailyPruneBeforeMs, workspaces := f.Daily, f.DailyPruneBeforeMs, f.Workspaces
	turns := sanitizeSessionTokenUsageTurns(f.SessionTurns)
	clean := make([]HarnessTokenUsageBucket, 0, len(buckets))
	for _, b := range buckets {
		if sb, ok := sanitizeHarnessTokenUsageBucket(b); ok {
			clean = append(clean, sb)
		}
	}
	cleanDaily := sanitizeHarnessTokenUsageDaily(daily, dailyPruneBeforeMs)
	cleanWorkspaces := sanitizeUsageProjectWorkspaces(workspaces)
	cleanCost := sanitizeHarnessCostEvents(f.CostEvents, dailyPruneBeforeMs)
	// Cost detail follows session turns. The legacy bucket-only writer can
	// prune hours independently while callers still need per-turn attribution.
	detailCutoff := f.SessionPruneBeforeMs
	if len(clean) == 0 && len(cleanDaily) == 0 && len(cleanWorkspaces) == 0 && len(cleanCost) == 0 && pruneBeforeMs <= 0 && dailyPruneBeforeMs <= 0 && len(turns) == 0 && f.SessionPruneBeforeMs <= 0 && f.WerkPruneBeforeMs <= 0 {
		settleHarnessCostAcceptedIDs(f.AcceptedCostIDs, nil)
		return nil
	}
	var acceptedIDs []string
	err := s.write(ctx, relaxed, func(tx *sql.Tx) error {
		acceptedIDs = nil
		costAccepted, derivedBuckets, derivedDaily, derivedTurns, werkAdmitted, err := applyHarnessCostEvents(ctx, tx, cleanCost, detailCutoff, dailyPruneBeforeMs, detailCutoff > 0, f.WerkPruneBeforeMs)
		if err != nil {
			return err
		}
		acceptedIDs = costAccepted
		if len(clean) > 0 || len(derivedBuckets) > 0 {
			allBuckets := make([]HarnessTokenUsageBucket, 0, len(clean)+len(derivedBuckets))
			allBuckets = append(allBuckets, clean...)
			allBuckets = append(allBuckets, derivedBuckets...)
			stmt, err := tx.PrepareContext(driverCtx(ctx), `
				INSERT INTO harness_token_usage_buckets (
					bucket_start, harness, account_key, model,
					input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, turns, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT(bucket_start, harness, account_key, model) DO UPDATE SET
					input_tokens = harness_token_usage_buckets.input_tokens + excluded.input_tokens,
					output_tokens = harness_token_usage_buckets.output_tokens + excluded.output_tokens,
					cache_read_tokens = harness_token_usage_buckets.cache_read_tokens + excluded.cache_read_tokens,
					cache_write_tokens = harness_token_usage_buckets.cache_write_tokens + excluded.cache_write_tokens,
					turns = harness_token_usage_buckets.turns + excluded.turns,
					updated_at = MAX(harness_token_usage_buckets.updated_at, excluded.updated_at)
			`)
			if err != nil {
				return err
			}
			defer stmt.Close()
			for _, b := range allBuckets {
				if _, err := stmt.ExecContext(driverCtx(ctx),
					b.BucketStart, b.Harness, b.AccountKey, b.Model,
					b.InputTokens, b.OutputTokens, b.CacheReadTokens, b.CacheWriteTokens, b.Turns, b.UpdatedAt,
				); err != nil {
					return err
				}
			}
		}
		if pruneBeforeMs > 0 {
			if _, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM harness_token_usage_buckets WHERE bucket_start < ?`, pruneBeforeMs); err != nil {
				return err
			}
		}
		allDaily := make([]HarnessTokenUsageDaily, 0, len(cleanDaily)+len(derivedDaily))
		allDaily = append(allDaily, cleanDaily...)
		allDaily = append(allDaily, derivedDaily...)
		if err := addHarnessTokenUsageDaily(ctx, tx, allDaily); err != nil {
			return err
		}
		if err := upsertUsageProjectWorkspaces(ctx, tx, cleanWorkspaces); err != nil {
			return err
		}
		if dailyPruneBeforeMs > 0 {
			if _, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM harness_token_usage_daily WHERE day_start < ?`, dailyPruneBeforeMs); err != nil {
				return err
			}
			if _, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM harness_cost_daily WHERE day_start < ?`, dailyPruneBeforeMs); err != nil {
				return err
			}
			if _, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM harness_cost_seen WHERE ts_ms < ?`, dailyPruneBeforeMs); err != nil {
				return err
			}
			if werkAdmitted {
				if err := pruneWerkModelUsageDailyTx(ctx, tx, dailyPruneBeforeMs); err != nil {
					return err
				}
			}
			if err := pruneUsageProjectWorkspaces(ctx, tx); err != nil {
				return err
			}
		}
		allTurns := make([]SessionTokenUsageTurn, 0, len(turns)+len(derivedTurns))
		allTurns = append(allTurns, turns...)
		allTurns = append(allTurns, derivedTurns...)
		return addSessionTokenUsageTurns(ctx, tx, allTurns, f.SessionPruneBeforeMs)
	})
	if err != nil {
		return err
	}
	settleHarnessCostAcceptedIDs(f.AcceptedCostIDs, acceptedIDs)
	return nil
}

// LoadHarnessTokenUsage reads stored 1-hour buckets at or after sinceMs.
func (s *Store) LoadHarnessTokenUsage(ctx context.Context, sinceMs int64) ([]HarnessTokenUsageBucket, error) {
	if sinceMs < 0 {
		sinceMs = 0
	}
	var out []HarnessTokenUsageBucket
	err := s.read(ctx, func(q querier) error {
		var err error
		out, err = loadHarnessTokenUsageBuckets(ctx, q, sinceMs)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func loadHarnessTokenUsageBuckets(ctx context.Context, q querier, sinceMs int64) ([]HarnessTokenUsageBucket, error) {
	rows, err := q.QueryContext(driverCtx(ctx), `
			SELECT bucket_start, harness, account_key, model,
			       input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, turns, updated_at
			FROM harness_token_usage_buckets
			WHERE bucket_start >= ?
			ORDER BY bucket_start ASC, harness ASC, account_key ASC, model ASC
		`, sinceMs)
	if err != nil {
		return nil, err
	}
	var out []HarnessTokenUsageBucket
	for rows.Next() {
		var b HarnessTokenUsageBucket
		if err := rows.Scan(
			&b.BucketStart, &b.Harness, &b.AccountKey, &b.Model,
			&b.InputTokens, &b.OutputTokens, &b.CacheReadTokens, &b.CacheWriteTokens, &b.Turns, &b.UpdatedAt,
		); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, b)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}
	attrs, err := loadHarnessBucketCostAttribution(ctx, q, sinceMs)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Attribution = attrs[out[i].Key()]
	}
	return out, nil
}
