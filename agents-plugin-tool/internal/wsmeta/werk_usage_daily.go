package wsmeta

import (
	"context"
	"database/sql"
	"strings"
)

// WerkModelUsageDailyKey identifies one UTC day and project usage row.
type WerkModelUsageDailyKey struct {
	DayStart    int64
	Provider    string
	AccountKey  string
	Model       string
	ProjectRoot string
}

// WerkModelUsageDaily holds cumulative daily usage or an additive delta.
// ProjectRoot is normalized by the caller.
type WerkModelUsageDaily struct {
	DayStart         int64
	Provider         string
	AccountKey       string
	Model            string
	ProjectRoot      string
	Requests         int64
	InputTokens      int64
	OutputTokens     int64
	CachedTokens     int64
	CacheWriteTokens int64
	ReasoningTokens  int64
	CostUSD          float64
	UpdatedAt        int64
}

// Key returns the daily row's map key.
func (d WerkModelUsageDaily) Key() WerkModelUsageDailyKey {
	return WerkModelUsageDailyKey{
		DayStart:    d.DayStart,
		Provider:    d.Provider,
		AccountKey:  d.AccountKey,
		Model:       d.Model,
		ProjectRoot: d.ProjectRoot,
	}
}

func sanitizeWerkModelUsageDaily(rows []WerkModelUsageDaily, pruneBeforeMs int64) []WerkModelUsageDaily {
	clean := make([]WerkModelUsageDaily, 0, len(rows))
	for _, d := range rows {
		d.DayStart = FloorUTCDayStart(d.DayStart)
		if d.DayStart <= 0 || (pruneBeforeMs > 0 && d.DayStart < pruneBeforeMs) {
			continue
		}
		b, ok := sanitizeWerkUsageBucketDelta(WerkModelUsageBucket{
			BucketStart:      d.DayStart,
			Provider:         d.Provider,
			AccountKey:       d.AccountKey,
			Model:            d.Model,
			Requests:         d.Requests,
			InputTokens:      d.InputTokens,
			OutputTokens:     d.OutputTokens,
			CachedTokens:     d.CachedTokens,
			CacheWriteTokens: d.CacheWriteTokens,
			ReasoningTokens:  d.ReasoningTokens,
			CostUSD:          d.CostUSD,
			UpdatedAt:        d.UpdatedAt,
		})
		if !ok {
			continue
		}
		clean = append(clean, WerkModelUsageDaily{
			DayStart:         d.DayStart,
			ProjectRoot:      strings.TrimSpace(d.ProjectRoot),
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
	}
	return clean
}

func addWerkModelUsageDaily(ctx context.Context, tx *sql.Tx, rows []WerkModelUsageDaily) error {
	if len(rows) == 0 {
		return nil
	}
	stmt, err := tx.PrepareContext(driverCtx(ctx), `INSERT INTO werk_model_usage_daily(
		day_start, provider, account_key, model, project_root,
		requests, input_tokens, output_tokens, cached_tokens, cache_write_tokens, reasoning_tokens, cost_usd, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(day_start, provider, account_key, model, project_root) DO UPDATE SET
		requests = werk_model_usage_daily.requests + excluded.requests,
		input_tokens = werk_model_usage_daily.input_tokens + excluded.input_tokens,
		output_tokens = werk_model_usage_daily.output_tokens + excluded.output_tokens,
		cached_tokens = werk_model_usage_daily.cached_tokens + excluded.cached_tokens,
		cache_write_tokens = werk_model_usage_daily.cache_write_tokens + excluded.cache_write_tokens,
		reasoning_tokens = werk_model_usage_daily.reasoning_tokens + excluded.reasoning_tokens,
		cost_usd = werk_model_usage_daily.cost_usd + excluded.cost_usd,
		updated_at = MAX(werk_model_usage_daily.updated_at, excluded.updated_at)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, d := range rows {
		if _, err := stmt.ExecContext(driverCtx(ctx),
			d.DayStart, d.Provider, d.AccountKey, d.Model, d.ProjectRoot,
			d.Requests, d.InputTokens, d.OutputTokens, d.CachedTokens, d.CacheWriteTokens, d.ReasoningTokens, d.CostUSD, d.UpdatedAt,
		); err != nil {
			return err
		}
	}
	return nil
}

// LoadWerkModelUsageDaily reads daily rows at or after sinceMs in key order.
func (s *Store) LoadWerkModelUsageDaily(ctx context.Context, sinceMs int64) (out []WerkModelUsageDaily, err error) {
	err = s.read(ctx, func(q querier) error {
		var err error
		out, err = loadWerkModelUsageDaily(ctx, q, sinceMs)
		return err
	})
	return out, err
}

func loadWerkModelUsageDaily(ctx context.Context, q querier, sinceMs int64) ([]WerkModelUsageDaily, error) {
	if sinceMs < 0 {
		sinceMs = 0
	}
	rows, err := q.QueryContext(driverCtx(ctx), `
		SELECT day_start, provider, account_key, model, project_root,
		       requests, input_tokens, output_tokens, cached_tokens, cache_write_tokens, reasoning_tokens, cost_usd, updated_at
		FROM werk_model_usage_daily
		WHERE day_start >= ?
		ORDER BY day_start, provider, account_key, model, project_root
	`, sinceMs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WerkModelUsageDaily
	for rows.Next() {
		var d WerkModelUsageDaily
		if err := rows.Scan(
			&d.DayStart, &d.Provider, &d.AccountKey, &d.Model, &d.ProjectRoot,
			&d.Requests, &d.InputTokens, &d.OutputTokens, &d.CachedTokens, &d.CacheWriteTokens, &d.ReasoningTokens, &d.CostUSD, &d.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
