package wsmeta

import (
	"context"
	"fmt"
)

// UsageHistoryOpenRouter is the dedicated OpenRouter weekly-quota history
// document key in usage_history_docs/usage_samples. It is a separate
// namespace from the default/Codex/AgY histories so old readers never see
// OpenRouter rows and their writers never touch them (T0 isolation).
const UsageHistoryOpenRouter = "openrouter"

// The fixed column identity every OpenRouter quota sample row carries. The
// per-slot queries below are scoped by (history, harness, grp, kind), the
// leading columns of the usage_samples_series index, so one slot's rows are
// read without scanning other slots or materializing bodies of cold keys.
const (
	openRouterQuotaHarness = "openrouter"
	openRouterQuotaKind    = "seven_day"
)

// OpenRouterQuotaSlotMeta is the minimal per-slot startup metadata for the
// OpenRouter quota history: counts and the oldest/newest indexed columns
// only. It never carries sample bodies, so cold (rotated/inactive) keys cost
// one small record each at startup instead of their full decoded series.
type OpenRouterQuotaSlotMeta struct {
	Group          string
	Count          int64
	OldestAsOf     int64
	NewestAsOf     int64
	NewestResetsAt int64
	NewestPercent  float64
}

// OpenRouterQuotaSeqRef identifies one stored sample row for deletion.
type OpenRouterQuotaSeqRef struct {
	Seq  int64
	AsOf int64
}

// OpenRouterQuotaSlotMeta returns per-slot aggregates for every slot in the
// OpenRouter quota history, newest-window columns included. Counts and
// oldest/newest as_of come from the covering series index; only the single
// newest row per slot is looked up for its resets_at/percent columns. No
// body_json is read.
func (s *Store) OpenRouterQuotaSlotMeta(ctx context.Context) ([]OpenRouterQuotaSlotMeta, error) {
	var out []OpenRouterQuotaSlotMeta
	err := s.read(ctx, func(q querier) error {
		if err := s.requireImported(ctx, q); err != nil {
			return err
		}
		out = nil
		return loadOpenRouterQuotaSlotMeta(ctx, q, &out)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func loadOpenRouterQuotaSlotMeta(ctx context.Context, q querier, out *[]OpenRouterQuotaSlotMeta) error {
	rows, err := q.QueryContext(driverCtx(ctx), `SELECT grp, COUNT(*), MIN(as_of), MAX(as_of)
		FROM usage_samples
		WHERE history = ? AND harness = ? AND kind = ?
		GROUP BY grp ORDER BY grp`, UsageHistoryOpenRouter, openRouterQuotaHarness, openRouterQuotaKind)
	if err != nil {
		return err
	}
	type agg struct {
		meta    OpenRouterQuotaSlotMeta
		maxAsOf int64
	}
	var aggs []agg
	for rows.Next() {
		var a agg
		if err := rows.Scan(&a.meta.Group, &a.meta.Count, &a.meta.OldestAsOf, &a.maxAsOf); err != nil {
			rows.Close()
			return err
		}
		a.meta.NewestAsOf = a.maxAsOf
		aggs = append(aggs, a)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	*out = make([]OpenRouterQuotaSlotMeta, 0, len(aggs))
	for _, a := range aggs {
		// Newest-window columns for this slot: among rows at the maximum
		// as_of, take the trend-order maximum (resets_at identity text,
		// then highest seq), one indexed point lookup per slot.
		var resetsAt int64
		var percent float64
		err := q.QueryRowContext(driverCtx(ctx), `SELECT resets_at, percent FROM usage_samples
			WHERE history = ? AND harness = ? AND grp = ? AND kind = ? AND as_of = ?
			ORDER BY CAST(resets_at AS TEXT) DESC, seq DESC LIMIT 1`,
			UsageHistoryOpenRouter, openRouterQuotaHarness, a.meta.Group, openRouterQuotaKind, a.maxAsOf).
			Scan(&resetsAt, &percent)
		if err != nil {
			return err
		}
		a.meta.NewestResetsAt = resetsAt
		a.meta.NewestPercent = percent
		*out = append(*out, a.meta)
	}
	return nil
}

// OpenRouterQuotaSamples returns up to limit stored samples for one slot in
// trend-descending order (newest first), optionally restricted to
// as_of >= sinceAsOf. The caller validates bodies; this query is the lazy
// per-slot load that replaces wholesale startup hydration. Limit must be
// positive: a non-positive limit is an error rather than an unbounded read.
func (s *Store) OpenRouterQuotaSamples(ctx context.Context, group string, sinceAsOf int64, hasSince bool, limit int) ([]UsageSample, error) {
	if group == "" {
		return nil, fmt.Errorf("wsmeta: empty openrouter quota group")
	}
	if limit <= 0 {
		return nil, fmt.Errorf("wsmeta: openrouter quota sample limit must be positive")
	}
	var out []UsageSample
	err := s.read(ctx, func(q querier) error {
		if err := s.requireImported(ctx, q); err != nil {
			return err
		}
		query := `SELECT seq, harness, grp, kind, source, resets_at, as_of, percent, body_json
			FROM usage_samples
			WHERE history = ? AND harness = ? AND grp = ? AND kind = ?`
		args := []any{UsageHistoryOpenRouter, openRouterQuotaHarness, group, openRouterQuotaKind}
		if hasSince {
			query += ` AND as_of >= ?`
			args = append(args, sinceAsOf)
		}
		query += ` ORDER BY as_of DESC, CAST(resets_at AS TEXT) DESC, seq DESC LIMIT ?`
		args = append(args, limit)
		rows, err := q.QueryContext(driverCtx(ctx), query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		out = nil
		for rows.Next() {
			var v UsageSample
			var body []byte
			if err := rows.Scan(&v.Seq, &v.Harness, &v.Group, &v.Kind, &v.Source, &v.ResetsAt, &v.AsOf, &v.Percent, &body); err != nil {
				return err
			}
			v.Body = body
			out = append(out, v)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// OpenRouterQuotaOldestSeqs returns the trend-oldest stored rows of one
// slot (oldest first), for cap enforcement. limit must be positive.
func (s *Store) OpenRouterQuotaOldestSeqs(ctx context.Context, group string, sinceAsOf int64, hasSince bool, limit int) ([]OpenRouterQuotaSeqRef, error) {
	return s.openRouterQuotaSeqs(ctx, group, 0, false, sinceAsOf, hasSince, false, limit)
}

// OpenRouterQuotaExpiredSeqs returns every stored row of one slot with
// as_of < beforeAsOf (oldest first), for 35-day physical expiry. Only a due
// slot is ever queried this way.
func (s *Store) OpenRouterQuotaExpiredSeqs(ctx context.Context, group string, beforeAsOf int64) ([]OpenRouterQuotaSeqRef, error) {
	return s.openRouterQuotaSeqs(ctx, group, beforeAsOf, true, 0, false, true, 0)
}

func (s *Store) openRouterQuotaSeqs(ctx context.Context, group string, beforeAsOf int64, hasBefore bool, sinceAsOf int64, hasSince bool, unbounded bool, limit int) ([]OpenRouterQuotaSeqRef, error) {
	if group == "" {
		return nil, fmt.Errorf("wsmeta: empty openrouter quota group")
	}
	if !unbounded && limit <= 0 {
		return nil, fmt.Errorf("wsmeta: openrouter quota seq limit must be positive")
	}
	var out []OpenRouterQuotaSeqRef
	err := s.read(ctx, func(q querier) error {
		if err := s.requireImported(ctx, q); err != nil {
			return err
		}
		query := `SELECT seq, as_of FROM usage_samples
			WHERE history = ? AND harness = ? AND grp = ? AND kind = ?`
		args := []any{UsageHistoryOpenRouter, openRouterQuotaHarness, group, openRouterQuotaKind}
		if hasBefore {
			query += ` AND as_of < ?`
			args = append(args, beforeAsOf)
		}
		if hasSince {
			query += ` AND as_of >= ?`
			args = append(args, sinceAsOf)
		}
		query += ` ORDER BY as_of ASC, CAST(resets_at AS TEXT) ASC, seq ASC`
		if !unbounded {
			query += ` LIMIT ?`
			args = append(args, limit)
		}
		rows, err := q.QueryContext(driverCtx(ctx), query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		out = nil
		for rows.Next() {
			var ref OpenRouterQuotaSeqRef
			if err := rows.Scan(&ref.Seq, &ref.AsOf); err != nil {
				return err
			}
			out = append(out, ref)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
