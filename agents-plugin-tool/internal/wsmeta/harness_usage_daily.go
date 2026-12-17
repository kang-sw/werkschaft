package wsmeta

import (
	"context"
	"database/sql"
	"strings"
)

// HarnessTokenUsageDailyKey identifies one UTC day and project usage row.
type HarnessTokenUsageDailyKey struct {
	DayStart    int64
	Harness     string
	AccountKey  string
	Model       string
	ProjectRoot string
}

// HarnessTokenUsageDaily holds cumulative daily usage or an additive delta.
// ProjectRoot is normalized by the caller.
type HarnessTokenUsageDaily struct {
	Attribution      CostAttribution
	DayStart         int64
	Harness          string
	AccountKey       string
	Model            string
	ProjectRoot      string
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	Turns            int64
	UpdatedAt        int64
}

// Key returns the daily row's map key.
func (d HarnessTokenUsageDaily) Key() HarnessTokenUsageDailyKey {
	return HarnessTokenUsageDailyKey{
		DayStart:    d.DayStart,
		Harness:     d.Harness,
		AccountKey:  d.AccountKey,
		Model:       d.Model,
		ProjectRoot: d.ProjectRoot,
	}
}

func sanitizeHarnessTokenUsageDaily(rows []HarnessTokenUsageDaily, pruneBeforeMs int64) []HarnessTokenUsageDaily {
	clean := make([]HarnessTokenUsageDaily, 0, len(rows))
	for _, d := range rows {
		d.DayStart = FloorUTCDayStart(d.DayStart)
		if d.DayStart <= 0 || (pruneBeforeMs > 0 && d.DayStart < pruneBeforeMs) {
			continue
		}
		b, ok := sanitizeHarnessTokenUsageBucket(HarnessTokenUsageBucket{
			BucketStart:      d.DayStart,
			Harness:          d.Harness,
			AccountKey:       d.AccountKey,
			Model:            d.Model,
			InputTokens:      d.InputTokens,
			OutputTokens:     d.OutputTokens,
			CacheReadTokens:  d.CacheReadTokens,
			CacheWriteTokens: d.CacheWriteTokens,
			Turns:            d.Turns,
			UpdatedAt:        d.UpdatedAt,
		})
		if !ok {
			continue
		}
		clean = append(clean, HarnessTokenUsageDaily{
			DayStart:         d.DayStart,
			ProjectRoot:      strings.TrimSpace(d.ProjectRoot),
			Harness:          b.Harness,
			AccountKey:       b.AccountKey,
			Model:            b.Model,
			InputTokens:      b.InputTokens,
			OutputTokens:     b.OutputTokens,
			CacheReadTokens:  b.CacheReadTokens,
			CacheWriteTokens: b.CacheWriteTokens,
			Turns:            b.Turns,
			UpdatedAt:        b.UpdatedAt,
		})
	}
	return clean
}

func addHarnessTokenUsageDaily(ctx context.Context, tx *sql.Tx, rows []HarnessTokenUsageDaily) error {
	if len(rows) == 0 {
		return nil
	}
	stmt, err := tx.PrepareContext(driverCtx(ctx), `INSERT INTO harness_token_usage_daily(
		day_start, harness, account_key, model, project_root,
		input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, turns, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(day_start, harness, account_key, model, project_root) DO UPDATE SET
		input_tokens = harness_token_usage_daily.input_tokens + excluded.input_tokens,
		output_tokens = harness_token_usage_daily.output_tokens + excluded.output_tokens,
		cache_read_tokens = harness_token_usage_daily.cache_read_tokens + excluded.cache_read_tokens,
		cache_write_tokens = harness_token_usage_daily.cache_write_tokens + excluded.cache_write_tokens,
		turns = harness_token_usage_daily.turns + excluded.turns,
		updated_at = MAX(harness_token_usage_daily.updated_at, excluded.updated_at)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, d := range rows {
		if _, err := stmt.ExecContext(driverCtx(ctx),
			d.DayStart, d.Harness, d.AccountKey, d.Model, d.ProjectRoot,
			d.InputTokens, d.OutputTokens, d.CacheReadTokens, d.CacheWriteTokens, d.Turns, d.UpdatedAt,
		); err != nil {
			return err
		}
	}
	return nil
}

// LoadHarnessTokenUsageDaily reads daily rows at or after sinceMs in key order.
func (s *Store) LoadHarnessTokenUsageDaily(ctx context.Context, sinceMs int64) (out []HarnessTokenUsageDaily, err error) {
	err = s.read(ctx, func(q querier) error {
		var err error
		out, err = loadHarnessTokenUsageDaily(ctx, q, sinceMs)
		return err
	})
	return out, err
}

func loadHarnessTokenUsageDaily(ctx context.Context, q querier, sinceMs int64) ([]HarnessTokenUsageDaily, error) {
	if sinceMs < 0 {
		sinceMs = 0
	}
	rows, err := q.QueryContext(driverCtx(ctx), `
		SELECT day_start, harness, account_key, model, project_root,
		       input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, turns, updated_at
		FROM harness_token_usage_daily
		WHERE day_start >= ?
		ORDER BY day_start, harness, account_key, model, project_root
	`, sinceMs)
	if err != nil {
		return nil, err
	}
	var out []HarnessTokenUsageDaily
	for rows.Next() {
		var d HarnessTokenUsageDaily
		if err := rows.Scan(
			&d.DayStart, &d.Harness, &d.AccountKey, &d.Model, &d.ProjectRoot,
			&d.InputTokens, &d.OutputTokens, &d.CacheReadTokens, &d.CacheWriteTokens, &d.Turns, &d.UpdatedAt,
		); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, d)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}
	attrs, err := loadHarnessDailyCostAttribution(ctx, q, sinceMs)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Attribution = attrs[out[i].Key()]
	}
	return out, nil
}
