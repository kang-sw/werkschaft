package wsmeta

import "context"

// SessionTokenUsageRangeRow aggregates retained non-carry usage for one identity.
type SessionTokenUsageRangeRow struct {
	Attribution      CostAttribution
	Harness          string
	AccountKey       string
	Model            string
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	Turns            int64
}

const sessionUsageRangeSQL = `SELECT harness, account_key, model,
 SUM(input_tokens), SUM(output_tokens), SUM(cache_read_tokens), SUM(cache_write_tokens), SUM(turns)
 FROM session_token_usage_turns
 WHERE ts_ms >= ? AND ts_ms < ? AND ` + sessionUsageNonCarry + `
 GROUP BY harness, account_key, model`

// LoadSessionTokenUsageRange reads a half-open timestamp range using the expiry
// partial index. Callers validate retention bounds and serialize pending flushes.
func (s *Store) LoadSessionTokenUsageRange(ctx context.Context, startMs, endMs int64) ([]SessionTokenUsageRangeRow, error) {
	var out []SessionTokenUsageRangeRow
	err := s.read(ctx, func(q querier) error {
		rows, err := q.QueryContext(driverCtx(ctx), sessionUsageRangeSQL, startMs, endMs)
		if err != nil {
			return err
		}
		for rows.Next() {
			var row SessionTokenUsageRangeRow
			if err := rows.Scan(&row.Harness, &row.AccountKey, &row.Model, &row.InputTokens, &row.OutputTokens, &row.CacheReadTokens, &row.CacheWriteTokens, &row.Turns); err != nil {
				rows.Close()
				return err
			}
			out = append(out, row)
		}
		err = rows.Err()
		rows.Close()
		if err != nil || len(out) == 0 {
			return err
		}
		attrs, err := loadSessionRangeCostAttribution(ctx, q, startMs, endMs)
		if err != nil {
			return err
		}
		for i := range out {
			out[i].Attribution = attrs[sessionCostModelKey{
				Harness: out[i].Harness, AccountKey: out[i].AccountKey, Model: out[i].Model,
			}]
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
