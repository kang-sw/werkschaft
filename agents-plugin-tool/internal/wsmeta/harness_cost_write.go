package wsmeta

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
)

const harnessCostEventColumns = `event_id, ts_ms, root_reply_id, reply_id, agent_id, parent_id,
 harness, account_key, provider, model, project_root, event_kind,
 input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, turns,
 cost_total_usd, cost_input_usd, cost_output_usd, cost_cache_read_usd, cost_cache_write_usd,
 total_from_provider, provenance, event_count`

const harnessCostEventPlaceholders = `?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?`

// Keep the literal predicate identical to the partial index: a parameterized
// prefix cannot prove index eligibility, and carry rows must never be revisited.
const harnessCostNonCarry = "substr(event_id,1,6) <> 'carry:'"
const harnessCostExpiryWhere = "ts_ms < ? AND " + harnessCostNonCarry
const harnessCostExpiryProbeSQL = "SELECT 1 FROM harness_cost_events WHERE " + harnessCostExpiryWhere + " LIMIT 1"
const harnessCostExpiryDeleteSQL = "DELETE FROM harness_cost_events WHERE " + harnessCostExpiryWhere

const harnessCostCarryConflictSQL = `
 ts_ms = MAX(harness_cost_events.ts_ms, excluded.ts_ms),
 input_tokens = harness_cost_events.input_tokens + excluded.input_tokens,
 output_tokens = harness_cost_events.output_tokens + excluded.output_tokens,
 cache_read_tokens = harness_cost_events.cache_read_tokens + excluded.cache_read_tokens,
 cache_write_tokens = harness_cost_events.cache_write_tokens + excluded.cache_write_tokens,
 turns = harness_cost_events.turns + excluded.turns,
 cost_total_usd = CASE
   WHEN harness_cost_events.cost_total_usd IS NULL THEN excluded.cost_total_usd
   WHEN excluded.cost_total_usd IS NULL THEN harness_cost_events.cost_total_usd
   ELSE harness_cost_events.cost_total_usd + excluded.cost_total_usd END,
 cost_input_usd = CASE
   WHEN harness_cost_events.cost_input_usd IS NULL THEN excluded.cost_input_usd
   WHEN excluded.cost_input_usd IS NULL THEN harness_cost_events.cost_input_usd
   ELSE harness_cost_events.cost_input_usd + excluded.cost_input_usd END,
 cost_output_usd = CASE
   WHEN harness_cost_events.cost_output_usd IS NULL THEN excluded.cost_output_usd
   WHEN excluded.cost_output_usd IS NULL THEN harness_cost_events.cost_output_usd
   ELSE harness_cost_events.cost_output_usd + excluded.cost_output_usd END,
 cost_cache_read_usd = CASE
   WHEN harness_cost_events.cost_cache_read_usd IS NULL THEN excluded.cost_cache_read_usd
   WHEN excluded.cost_cache_read_usd IS NULL THEN harness_cost_events.cost_cache_read_usd
   ELSE harness_cost_events.cost_cache_read_usd + excluded.cost_cache_read_usd END,
 cost_cache_write_usd = CASE
   WHEN harness_cost_events.cost_cache_write_usd IS NULL THEN excluded.cost_cache_write_usd
   WHEN excluded.cost_cache_write_usd IS NULL THEN harness_cost_events.cost_cache_write_usd
   ELSE harness_cost_events.cost_cache_write_usd + excluded.cost_cache_write_usd END,
 total_from_provider = CASE
   WHEN harness_cost_events.total_from_provider IS NULL OR excluded.total_from_provider IS NULL
        OR harness_cost_events.total_from_provider <> excluded.total_from_provider THEN NULL
   ELSE harness_cost_events.total_from_provider END,
 event_count = harness_cost_events.event_count + excluded.event_count`

const harnessCostCarryUpsertSQL = `INSERT INTO harness_cost_events (` + harnessCostEventColumns + `)
 VALUES (` + harnessCostEventPlaceholders + `)
 ON CONFLICT(event_id) DO UPDATE SET ` + harnessCostCarryConflictSQL

const harnessCostCarryFoldSQL = `
 INSERT INTO harness_cost_events (` + harnessCostEventColumns + `)
 SELECT ? ||
        length(CAST(root_reply_id AS BLOB)) || ':' || root_reply_id ||
        length(CAST(reply_id AS BLOB)) || ':' || reply_id ||
        length(CAST(agent_id AS BLOB)) || ':' || agent_id ||
        length(CAST(parent_id AS BLOB)) || ':' || parent_id ||
        length(CAST(harness AS BLOB)) || ':' || harness ||
        length(CAST(account_key AS BLOB)) || ':' || account_key ||
        length(CAST(provider AS BLOB)) || ':' || provider ||
        length(CAST(model AS BLOB)) || ':' || model ||
        length(CAST(project_root AS BLOB)) || ':' || project_root ||
        length(CAST(event_kind AS BLOB)) || ':' || event_kind ||
        length(CAST(provenance AS BLOB)) || ':' || provenance,
 MAX(ts_ms), root_reply_id, reply_id, agent_id, parent_id,
 harness, account_key, provider, model, project_root, event_kind,
 SUM(input_tokens), SUM(output_tokens), SUM(cache_read_tokens), SUM(cache_write_tokens), SUM(turns),
 SUM(cost_total_usd), SUM(cost_input_usd), SUM(cost_output_usd), SUM(cost_cache_read_usd), SUM(cost_cache_write_usd),
 CASE WHEN COUNT(total_from_provider) = COUNT(*) AND MIN(total_from_provider) = MAX(total_from_provider)
      THEN MIN(total_from_provider) ELSE NULL END,
 provenance, SUM(event_count)
 FROM harness_cost_events WHERE ` + harnessCostExpiryWhere + `
 GROUP BY root_reply_id, reply_id, agent_id, parent_id, harness, account_key, provider, model, project_root, event_kind, provenance
 ON CONFLICT(event_id) DO UPDATE SET ` + harnessCostCarryConflictSQL

const harnessCostDailyUpsertSQL = `INSERT INTO harness_cost_daily(
 day_start, harness, account_key, provider, model, project_root, provenance,
 cost_total_usd, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, event_count, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(day_start, harness, account_key, provider, model, project_root, provenance) DO UPDATE SET
 cost_total_usd = harness_cost_daily.cost_total_usd + excluded.cost_total_usd,
 input_tokens = harness_cost_daily.input_tokens + excluded.input_tokens,
 output_tokens = harness_cost_daily.output_tokens + excluded.output_tokens,
 cache_read_tokens = harness_cost_daily.cache_read_tokens + excluded.cache_read_tokens,
 cache_write_tokens = harness_cost_daily.cache_write_tokens + excluded.cache_write_tokens,
 event_count = harness_cost_daily.event_count + excluded.event_count,
 updated_at = MAX(harness_cost_daily.updated_at, excluded.updated_at)`

const harnessCostSessionCarryUpsertSQL = `INSERT INTO session_token_usage_turns (` + sessionUsageColumns + `)
 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(event_id) DO UPDATE SET
 ts_ms = MAX(session_token_usage_turns.ts_ms, excluded.ts_ms),
 root_reply_id = excluded.root_reply_id, agent_id = excluded.agent_id, parent_id = excluded.parent_id,
 input_tokens = session_token_usage_turns.input_tokens + excluded.input_tokens,
 output_tokens = session_token_usage_turns.output_tokens + excluded.output_tokens,
 cache_read_tokens = session_token_usage_turns.cache_read_tokens + excluded.cache_read_tokens,
 cache_write_tokens = session_token_usage_turns.cache_write_tokens + excluded.cache_write_tokens,
 turns = session_token_usage_turns.turns + excluded.turns`

func sanitizeHarnessCostEvents(events []HarnessCostEvent, dailyCutoff int64) []HarnessCostEvent {
	if len(events) == 0 {
		return nil
	}
	out := make([]HarnessCostEvent, 0, len(events))
	for _, raw := range events {
		e := raw
		for _, p := range []*string{&e.EventID, &e.RootReplyID, &e.ReplyID, &e.AgentID, &e.ParentID, &e.Harness, &e.AccountKey, &e.Model} {
			*p = strings.TrimSpace(*p)
		}
		e.Provider = strings.TrimSpace(e.Provider)
		e.ProjectRoot = strings.TrimSpace(e.ProjectRoot)
		e.EventKind = strings.TrimSpace(e.EventKind)
		if e.Provider != ProviderOpenRouter {
			e.OpenRouterFingerprint = ""
		} else {
			e.OpenRouterFingerprint = normalizeOpenRouterFingerprint(e.OpenRouterFingerprint)
		}
		e.Cost = normalizeReportedCost(e.Cost)
		if e.EventID == "" || strings.HasPrefix(e.EventID, HarnessCostCarryPrefix) || e.TsMs <= 0 || e.Harness == "" || e.Model == "" {
			continue
		}
		if dailyCutoff > 0 && FloorUTCDayStart(e.TsMs) < dailyCutoff {
			continue
		}
		if e.RootReplyID == "" && e.ReplyID != "" {
			e.RootReplyID = e.ReplyID
		}
		if e.AgentID == "" && e.ReplyID != "" {
			e.AgentID = e.ReplyID
		}
		e.InputTokens = clampNonNegative(e.InputTokens)
		e.OutputTokens = clampNonNegative(e.OutputTokens)
		e.CacheReadTokens = clampNonNegative(e.CacheReadTokens)
		e.CacheWriteTokens = clampNonNegative(e.CacheWriteTokens)
		e.Turns = clampNonNegative(e.Turns)
		if e.InputTokens == 0 && e.OutputTokens == 0 && e.CacheReadTokens == 0 && e.CacheWriteTokens == 0 &&
			e.Turns == 0 && !harnessCostPresent(e.Cost) {
			continue
		}
		if e.Turns == 0 {
			e.Turns = 1
		}
		out = append(out, e)
	}
	return out
}

func harnessCostCarryEventID(e HarnessCostEvent, provenance string) string {
	var b strings.Builder
	b.WriteString(HarnessCostCarryPrefix)
	for _, field := range []string{e.RootReplyID, e.ReplyID, e.AgentID, e.ParentID, e.Harness, e.AccountKey, e.Provider, e.Model, e.ProjectRoot, e.EventKind, provenance} {
		b.WriteString(strconv.Itoa(len(field)))
		b.WriteByte(':')
		b.WriteString(field)
	}
	return b.String()
}

func nullableCostFloat(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullableCostBool(p *bool) any {
	if p == nil {
		return nil
	}
	if *p {
		return 1
	}
	return 0
}

func harnessCostEventArgs(eventID string, e HarnessCostEvent, provenance string, eventCount int64) []any {
	return []any{
		eventID, e.TsMs, e.RootReplyID, e.ReplyID, e.AgentID, e.ParentID,
		e.Harness, e.AccountKey, e.Provider, e.Model, e.ProjectRoot, e.EventKind,
		e.InputTokens, e.OutputTokens, e.CacheReadTokens, e.CacheWriteTokens, e.Turns,
		nullableCostFloat(e.Cost.Total), nullableCostFloat(e.Cost.Input), nullableCostFloat(e.Cost.Output),
		nullableCostFloat(e.Cost.CacheRead), nullableCostFloat(e.Cost.CacheWrite),
		nullableCostBool(e.Cost.TotalFromProvider), provenance, eventCount,
	}
}

// applyHarnessCostEvents admits each raw event once inside the caller's held
// transaction, writes its detail/carry and daily provenance rows, and derives
// legacy hourly, daily and session rows only for accepted events. Expired
// detail is folded into carry rows and deleted through the partial expiry
// index. It returns fresh derived slices for the caller to combine with legacy
// inputs; retrying the transaction never reuses a mutated batch.
func applyHarnessCostEvents(
	ctx context.Context, tx *sql.Tx,
	events []HarnessCostEvent,
	detailCutoff, dailyCutoff int64,
	pruneDetail bool,
	werkPruneBefore int64,
) (accepted []string, derivedBuckets []HarnessTokenUsageBucket, derivedDaily []HarnessTokenUsageDaily, derivedTurns []SessionTokenUsageTurn, werkAdmitted bool, err error) {
	var acceptedEvents []HarnessCostEvent
	if len(events) > 0 {
		seenStmt, e := tx.PrepareContext(driverCtx(ctx), `INSERT OR IGNORE INTO harness_cost_seen(event_id, ts_ms) VALUES (?, ?)`)
		if e != nil {
			return nil, nil, nil, nil, false, e
		}
		defer seenStmt.Close()
		for _, ev := range events {
			if dailyCutoff > 0 && FloorUTCDayStart(ev.TsMs) < dailyCutoff {
				continue
			}
			res, e := seenStmt.ExecContext(driverCtx(ctx), ev.EventID, ev.TsMs)
			if e != nil {
				return nil, nil, nil, nil, false, e
			}
			inserted, e := res.RowsAffected()
			if e != nil {
				return nil, nil, nil, nil, false, e
			}
			if inserted == 0 {
				continue
			}
			// A pre-upgrade legacy turn already supplied this event's token
			// denominator. Keep the durable seen row so replay stays blocked
			// after detail pruning, but do not accept or double-count it.
			var one int
			e = tx.QueryRowContext(driverCtx(ctx), `SELECT 1 FROM session_token_usage_turns WHERE event_id = ? LIMIT 1`, ev.EventID).Scan(&one)
			if e == nil {
				continue
			}
			if !errors.Is(e, sql.ErrNoRows) {
				return nil, nil, nil, nil, false, e
			}
			acceptedEvents = append(acceptedEvents, ev)
			accepted = append(accepted, ev.EventID)
		}
	}

	var lateSessionTurns []SessionTokenUsageTurn
	var werkLifetime []WerkModelUsage
	var werkBuckets []WerkModelUsageBucket
	var werkDaily []WerkModelUsageDaily
	var maxWerkTs int64
	if len(acceptedEvents) > 0 {
		detailStmt, e := tx.PrepareContext(driverCtx(ctx), `INSERT INTO harness_cost_events (`+harnessCostEventColumns+`) VALUES (`+harnessCostEventPlaceholders+`)`)
		if e != nil {
			return nil, nil, nil, nil, false, e
		}
		defer detailStmt.Close()
		carryStmt, e := tx.PrepareContext(driverCtx(ctx), harnessCostCarryUpsertSQL)
		if e != nil {
			return nil, nil, nil, nil, false, e
		}
		defer carryStmt.Close()
		dailyStmt, e := tx.PrepareContext(driverCtx(ctx), harnessCostDailyUpsertSQL)
		if e != nil {
			return nil, nil, nil, nil, false, e
		}
		defer dailyStmt.Close()
		var kindStmt *sql.Stmt
		for _, ev := range acceptedEvents {
			if ev.OpenRouterFingerprint == "" {
				continue
			}
			kindStmt, e = tx.PrepareContext(driverCtx(ctx), `INSERT INTO harness_cost_event_kinds(encoded_kind, event_kind, fingerprint) VALUES (?, ?, ?) ON CONFLICT(encoded_kind) DO NOTHING`)
			if e != nil {
				return nil, nil, nil, nil, false, e
			}
			defer kindStmt.Close()
			break
		}

		for _, ev := range acceptedEvents {
			if ev.OpenRouterFingerprint != "" {
				encodedKind := openRouterEnrichedEventKind(ev.EventKind, ev.OpenRouterFingerprint)
				if _, e := kindStmt.ExecContext(driverCtx(ctx), encodedKind, ev.EventKind, ev.OpenRouterFingerprint); e != nil {
					return nil, nil, nil, nil, false, e
				}
				ev.EventKind = encodedKind
			}
			provenance := harnessCostProvenance(ev.Cost)
			if detailCutoff > 0 && ev.TsMs < detailCutoff {
				carryID := harnessCostCarryEventID(ev, provenance)
				args := harnessCostEventArgs(carryID, ev, provenance, 1)
				if _, e := carryStmt.ExecContext(driverCtx(ctx), args...); e != nil {
					return nil, nil, nil, nil, false, e
				}
			} else {
				args := harnessCostEventArgs(ev.EventID, ev, provenance, 1)
				if _, e := detailStmt.ExecContext(driverCtx(ctx), args...); e != nil {
					return nil, nil, nil, nil, false, e
				}
			}

			totalUSD := 0.0
			if ev.Cost.Total != nil {
				totalUSD = *ev.Cost.Total
			}
			dayStart := FloorUTCDayStart(ev.TsMs)
			if _, e := dailyStmt.ExecContext(driverCtx(ctx),
				dayStart, ev.Harness, ev.AccountKey, ev.Provider, ev.Model, ev.ProjectRoot, provenance,
				totalUSD, ev.InputTokens, ev.OutputTokens, ev.CacheReadTokens, ev.CacheWriteTokens, 1, ev.TsMs,
			); e != nil {
				return nil, nil, nil, nil, false, e
			}

			if bucketStart := FloorHarnessBucketStart(ev.TsMs); bucketStart > 0 &&
				(detailCutoff <= 0 || bucketStart >= detailCutoff) {
				derivedBuckets = append(derivedBuckets, HarnessTokenUsageBucket{
					BucketStart:      bucketStart,
					Harness:          ev.Harness,
					AccountKey:       ev.AccountKey,
					Model:            ev.Model,
					InputTokens:      ev.InputTokens,
					OutputTokens:     ev.OutputTokens,
					CacheReadTokens:  ev.CacheReadTokens,
					CacheWriteTokens: ev.CacheWriteTokens,
					Turns:            ev.Turns,
					UpdatedAt:        ev.TsMs,
				})
			}
			if dayStart > 0 {
				derivedDaily = append(derivedDaily, HarnessTokenUsageDaily{
					DayStart:         dayStart,
					Harness:          ev.Harness,
					AccountKey:       ev.AccountKey,
					Model:            ev.Model,
					ProjectRoot:      ev.ProjectRoot,
					InputTokens:      ev.InputTokens,
					OutputTokens:     ev.OutputTokens,
					CacheReadTokens:  ev.CacheReadTokens,
					CacheWriteTokens: ev.CacheWriteTokens,
					Turns:            ev.Turns,
					UpdatedAt:        ev.TsMs,
				})
			}
			if ev.ReplyID != "" {
				turn := SessionTokenUsageTurn{
					EventID:          ev.EventID,
					TsMs:             ev.TsMs,
					RootReplyID:      ev.RootReplyID,
					ReplyID:          ev.ReplyID,
					AgentID:          ev.AgentID,
					ParentID:         ev.ParentID,
					Harness:          ev.Harness,
					AccountKey:       ev.AccountKey,
					Model:            ev.Model,
					InputTokens:      ev.InputTokens,
					OutputTokens:     ev.OutputTokens,
					CacheReadTokens:  ev.CacheReadTokens,
					CacheWriteTokens: ev.CacheWriteTokens,
					Turns:            ev.Turns,
				}
				if turn.RootReplyID == "" {
					turn.RootReplyID = turn.ReplyID
				}
				if turn.AgentID == "" {
					turn.AgentID = turn.ReplyID
				}
				if detailCutoff > 0 && ev.TsMs < detailCutoff {
					lateSessionTurns = append(lateSessionTurns, turn)
				} else {
					derivedTurns = append(derivedTurns, turn)
				}
			}
			if usage, ok := ev.WerkUsage(); ok {
				werkLifetime = append(werkLifetime, usage)
				if bucketStart := FloorWerkBucketStart(ev.TsMs); bucketStart > 0 {
					werkBuckets = append(werkBuckets, WerkModelUsageBucket{
						BucketStart:      bucketStart,
						Provider:         usage.Provider,
						AccountKey:       usage.AccountKey,
						Model:            usage.Model,
						Requests:         usage.Requests,
						InputTokens:      usage.InputTokens,
						OutputTokens:     usage.OutputTokens,
						CachedTokens:     usage.CachedTokens,
						CacheWriteTokens: usage.CacheWriteTokens,
						ReasoningTokens:  usage.ReasoningTokens,
						CostUSD:          usage.CostUSD,
						UpdatedAt:        usage.UpdatedAt,
					})
				}
				if dayStart := FloorUTCDayStart(ev.TsMs); dayStart > 0 && (dailyCutoff <= 0 || dayStart >= dailyCutoff) {
					werkDaily = append(werkDaily, WerkModelUsageDaily{
						DayStart:         dayStart,
						Provider:         usage.Provider,
						AccountKey:       usage.AccountKey,
						Model:            usage.Model,
						ProjectRoot:      strings.TrimSpace(ev.ProjectRoot),
						Requests:         usage.Requests,
						InputTokens:      usage.InputTokens,
						OutputTokens:     usage.OutputTokens,
						CachedTokens:     usage.CachedTokens,
						CacheWriteTokens: usage.CacheWriteTokens,
						ReasoningTokens:  usage.ReasoningTokens,
						CostUSD:          usage.CostUSD,
						UpdatedAt:        usage.UpdatedAt,
					})
				}
				if ev.TsMs > maxWerkTs {
					maxWerkTs = ev.TsMs
				}
			}
		}
	}

	werkCutoff := werkPruneBefore
	if werkCutoff <= 0 && len(werkLifetime) > 0 {
		var existingMax int64
		if e := tx.QueryRowContext(driverCtx(ctx), `SELECT COALESCE(MAX(bucket_start),0) FROM werk_model_usage_buckets`).Scan(&existingMax); e != nil {
			return nil, nil, nil, nil, false, e
		}
		if existingMax > maxWerkTs {
			maxWerkTs = existingMax
		}
	}
	if werkCutoff <= 0 && maxWerkTs > WerkUsageRetentionMs {
		werkCutoff = FloorWerkBucketStart(maxWerkTs - WerkUsageRetentionMs)
	}
	if werkCutoff > 0 && len(werkBuckets) > 0 {
		kept := werkBuckets[:0]
		for _, b := range werkBuckets {
			if b.BucketStart >= werkCutoff {
				kept = append(kept, b)
			}
		}
		werkBuckets = kept
	}
	if err := upsertWerkModelUsageTx(ctx, tx, werkLifetime); err != nil {
		return nil, nil, nil, nil, false, err
	}
	if err := upsertWerkModelUsageBucketsTx(ctx, tx, werkBuckets); err != nil {
		return nil, nil, nil, nil, false, err
	}
	if err := addWerkModelUsageDaily(ctx, tx, werkDaily); err != nil {
		return nil, nil, nil, nil, false, err
	}
	if len(werkLifetime) > 0 {
		if err := pruneWerkModelUsageBucketsTx(ctx, tx, werkCutoff); err != nil {
			return nil, nil, nil, nil, false, err
		}
	}

	if len(lateSessionTurns) > 0 {
		stmt, e := tx.PrepareContext(driverCtx(ctx), harnessCostSessionCarryUpsertSQL)
		if e != nil {
			return nil, nil, nil, nil, false, e
		}
		defer stmt.Close()
		for _, t := range lateSessionTurns {
			carryID := SessionTokenUsageCarryEventID(t.ReplyID, t.Harness, t.AccountKey, t.Model)
			if _, e := stmt.ExecContext(driverCtx(ctx),
				carryID, t.TsMs, t.RootReplyID, t.ReplyID, t.AgentID, t.ParentID,
				t.Harness, t.AccountKey, t.Model,
				t.InputTokens, t.OutputTokens, t.CacheReadTokens, t.CacheWriteTokens, t.Turns,
			); e != nil {
				return nil, nil, nil, nil, false, e
			}
		}
	}

	if pruneDetail && detailCutoff > 0 {
		var one int
		e := tx.QueryRowContext(driverCtx(ctx), harnessCostExpiryProbeSQL, detailCutoff).Scan(&one)
		if e == nil {
			if _, e = tx.ExecContext(driverCtx(ctx), harnessCostCarryFoldSQL, HarnessCostCarryPrefix, detailCutoff); e != nil {
				return nil, nil, nil, nil, false, e
			}
			if _, e = tx.ExecContext(driverCtx(ctx), harnessCostExpiryDeleteSQL, detailCutoff); e != nil {
				return nil, nil, nil, nil, false, e
			}
		} else if !errors.Is(e, sql.ErrNoRows) {
			return nil, nil, nil, nil, false, e
		}
	}
	return accepted, derivedBuckets, derivedDaily, derivedTurns, len(werkLifetime) > 0, nil
}

// HarnessCostSeen reports whether eventID is durably admitted, either through
// this ledger's seen table or an existing pre-upgrade session turn. It is a
// point lookup on the held store.
func (s *Store) HarnessCostSeen(ctx context.Context, eventID string) (bool, error) {
	eventID = strings.TrimSpace(eventID)
	if eventID == "" {
		return false, nil
	}
	var seen int
	err := s.read(ctx, func(q querier) error {
		return q.QueryRowContext(driverCtx(ctx),
			`SELECT EXISTS(SELECT 1 FROM harness_cost_seen WHERE event_id = ?)
			     OR EXISTS(SELECT 1 FROM session_token_usage_turns WHERE event_id = ?)`,
			eventID, eventID,
		).Scan(&seen)
	})
	if err != nil {
		return false, err
	}
	return seen != 0, nil
}

func settleHarnessCostAcceptedIDs(dst map[string]bool, ids []string) {
	if dst == nil {
		return
	}
	for id := range dst {
		delete(dst, id)
	}
	for _, id := range ids {
		dst[id] = true
	}
}
