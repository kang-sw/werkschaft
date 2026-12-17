package wsmeta

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
)

// Cost attribution reads join the additive cost ledger to legacy usage rows on
// the held read connection. They aggregate into a map keyed by the legacy
// grouping instead of joining legacy token columns, so multiple cost sources
// (provider, project, event kind, provenance) can never multiply a token sum.
const harnessCostAttributionWhere = `c.provenance IN ('provider_actual', 'pi_estimate') AND c.cost_total_usd IS NOT NULL`

const harnessCostAttributionSelect = `COALESCE(SUM(CASE WHEN c.provenance = 'provider_actual' THEN c.cost_total_usd END), 0),
 COALESCE(SUM(CASE WHEN c.provenance = 'provider_actual' THEN c.event_count END), 0),
 COALESCE(SUM(CASE WHEN c.provenance = 'provider_actual' THEN c.input_tokens END), 0),
 COALESCE(SUM(CASE WHEN c.provenance = 'provider_actual' THEN c.output_tokens END), 0),
 COALESCE(SUM(CASE WHEN c.provenance = 'provider_actual' THEN c.cache_read_tokens END), 0),
 COALESCE(SUM(CASE WHEN c.provenance = 'provider_actual' THEN c.cache_write_tokens END), 0),
 COALESCE(SUM(CASE WHEN c.provenance = 'pi_estimate' THEN c.cost_total_usd END), 0),
 COALESCE(SUM(CASE WHEN c.provenance = 'pi_estimate' THEN c.event_count END), 0),
 COALESCE(SUM(CASE WHEN c.provenance = 'pi_estimate' THEN c.input_tokens END), 0),
 COALESCE(SUM(CASE WHEN c.provenance = 'pi_estimate' THEN c.output_tokens END), 0),
 COALESCE(SUM(CASE WHEN c.provenance = 'pi_estimate' THEN c.cache_read_tokens END), 0),
 COALESCE(SUM(CASE WHEN c.provenance = 'pi_estimate' THEN c.cache_write_tokens END), 0)`

const sessionUsageNonCarryS = "substr(s.event_id,1,6) <> 'carry:'"

const sessionCostDetailSQL = `SELECT c.event_id, ` + harnessCostAttributionSelect + `
 FROM harness_cost_events c
 WHERE ` + harnessCostAttributionWhere + ` AND c.event_id IN (%s)
 GROUP BY c.event_id`

// A session carry row owns every expired cost row in its session grouping:
// the current cost carry rows plus detail rows whose legacy detail was pruned
// by an older binary that never touched the additive cost ledger.
const sessionCostCarrySQL = `SELECT c.reply_id, c.harness, c.account_key, c.model, ` + harnessCostAttributionSelect + `
 FROM harness_cost_events c
 WHERE ` + harnessCostAttributionWhere + `
   AND c.reply_id <> ''
   AND c.reply_id IN (%s)
   AND (substr(c.event_id,1,6) = 'carry:'
        OR NOT EXISTS (SELECT 1 FROM session_token_usage_turns s WHERE s.event_id = c.event_id))
 GROUP BY c.reply_id, c.harness, c.account_key, c.model`

const sessionUsageTotalsCostSQL = `SELECT c.harness, c.account_key, c.model, ` + harnessCostAttributionSelect + `
 FROM harness_cost_events c
 JOIN session_token_usage_turns s ON s.event_id = c.event_id
 WHERE s.reply_id = ? AND s.reply_id <> '' AND ` + sessionUsageNonCarryS + `
   AND c.reply_id <> '' AND ` + harnessCostAttributionWhere + `
 GROUP BY c.harness, c.account_key, c.model`

const sessionUsageCarryCostSQL = `SELECT c.harness, c.account_key, c.model, ` + harnessCostAttributionSelect + `
 FROM harness_cost_events c
 WHERE ` + harnessCostAttributionWhere + `
   AND c.reply_id = ? AND c.reply_id <> ''
   AND (substr(c.event_id,1,6) = 'carry:'
        OR NOT EXISTS (SELECT 1 FROM session_token_usage_turns s WHERE s.event_id = c.event_id))
   AND EXISTS (
     SELECT 1 FROM session_token_usage_turns s
     WHERE s.reply_id = c.reply_id AND s.harness = c.harness
       AND s.account_key = c.account_key AND s.model = c.model
       AND substr(s.event_id,1,6) = 'carry:'
   )
 GROUP BY c.harness, c.account_key, c.model`

const sessionUsageRangeCostSQL = `SELECT c.harness, c.account_key, c.model, ` + harnessCostAttributionSelect + `
 FROM harness_cost_events c
 JOIN session_token_usage_turns s ON s.event_id = c.event_id
 WHERE s.ts_ms >= ? AND s.ts_ms < ? AND ` + sessionUsageNonCarryS + `
   AND c.reply_id <> '' AND ` + harnessCostAttributionWhere + `
 GROUP BY c.harness, c.account_key, c.model`

var harnessBucketCostSQL = `SELECT ((c.ts_ms / ` + strconv.FormatInt(HarnessUsageBucketMs, 10) + `) * ` +
	strconv.FormatInt(HarnessUsageBucketMs, 10) + `) AS bucket_start,
 c.harness, c.account_key, c.model, ` + harnessCostAttributionSelect + `
 FROM harness_cost_events c
 WHERE c.ts_ms >= ? AND substr(c.event_id,1,6) <> 'carry:' AND ` + harnessCostAttributionWhere + `
 GROUP BY bucket_start, c.harness, c.account_key, c.model`

const harnessDailyCostSQL = `SELECT c.day_start, c.harness, c.account_key, c.model, c.project_root, ` + harnessCostAttributionSelect + `
 FROM harness_cost_daily c
 WHERE c.day_start >= ? AND ` + harnessCostAttributionWhere + `
 GROUP BY c.day_start, c.harness, c.account_key, c.model, c.project_root`

type sessionCostKey struct {
	ReplyID    string
	Harness    string
	AccountKey string
	Model      string
}

type sessionCostModelKey struct {
	Harness    string
	AccountKey string
	Model      string
}

func costAttributionDests(a *CostAttribution) []any {
	return []any{
		&a.ProviderActual.USD, &a.ProviderActual.Events,
		&a.ProviderActual.Input, &a.ProviderActual.Output,
		&a.ProviderActual.CacheRead, &a.ProviderActual.CacheWrite,
		&a.PiEstimate.USD, &a.PiEstimate.Events,
		&a.PiEstimate.Input, &a.PiEstimate.Output,
		&a.PiEstimate.CacheRead, &a.PiEstimate.CacheWrite,
	}
}

func scanCostAttribution(rows *sql.Rows, keyDests ...any) (CostAttribution, error) {
	var attr CostAttribution
	dests := make([]any, 0, len(keyDests)+12)
	dests = append(dests, keyDests...)
	dests = append(dests, costAttributionDests(&attr)...)
	err := rows.Scan(dests...)
	return attr, err
}

func addCostAttribution[K comparable](m map[K]CostAttribution, key K, add CostAttribution) {
	cur := m[key]
	cur.Add(add)
	m[key] = cur
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func loadSessionCostDetailAttribution(ctx context.Context, q querier, eventIDs []string) (map[string]CostAttribution, error) {
	out := map[string]CostAttribution{}
	if len(eventIDs) == 0 {
		return out, nil
	}
	for start := 0; start < len(eventIDs); start += 256 {
		ids := eventIDs[start:min(start+256, len(eventIDs))]
		args := make([]any, len(ids))
		for i, id := range ids {
			args[i] = id
		}
		rows, err := q.QueryContext(driverCtx(ctx), strings.Replace(sessionCostDetailSQL, "%s", placeholders(len(ids)), 1), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			attr, err := scanCostAttribution(rows, &id)
			if err != nil {
				rows.Close()
				return nil, err
			}
			addCostAttribution(out, id, attr)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func loadSessionCarryAttribution(ctx context.Context, q querier, replyIDs []string) (map[sessionCostKey]CostAttribution, error) {
	out := map[sessionCostKey]CostAttribution{}
	if len(replyIDs) == 0 {
		return out, nil
	}
	for start := 0; start < len(replyIDs); start += 256 {
		ids := replyIDs[start:min(start+256, len(replyIDs))]
		args := make([]any, len(ids))
		for i, id := range ids {
			args[i] = id
		}
		rows, err := q.QueryContext(driverCtx(ctx), strings.Replace(sessionCostCarrySQL, "%s", placeholders(len(ids)), 1), args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var key sessionCostKey
			attr, err := scanCostAttribution(rows, &key.ReplyID, &key.Harness, &key.AccountKey, &key.Model)
			if err != nil {
				rows.Close()
				return nil, err
			}
			addCostAttribution(out, key, attr)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func loadSessionCostGroupAttribution(ctx context.Context, q querier, query string, args ...any) (map[sessionCostModelKey]CostAttribution, error) {
	out := map[sessionCostModelKey]CostAttribution{}
	rows, err := q.QueryContext(driverCtx(ctx), query, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var key sessionCostModelKey
		attr, err := scanCostAttribution(rows, &key.Harness, &key.AccountKey, &key.Model)
		if err != nil {
			rows.Close()
			return nil, err
		}
		addCostAttribution(out, key, attr)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	return out, nil
}

func attachSessionTurnAttribution(ctx context.Context, q querier, turns []SessionTokenUsageTurn) error {
	if len(turns) == 0 {
		return nil
	}
	var detailIDs, carryReplies []string
	seenDetail, seenReply := map[string]bool{}, map[string]bool{}
	for _, t := range turns {
		if t.IsCarry() {
			if t.ReplyID != "" && !seenReply[t.ReplyID] {
				seenReply[t.ReplyID] = true
				carryReplies = append(carryReplies, t.ReplyID)
			}
		} else if t.EventID != "" && !seenDetail[t.EventID] {
			seenDetail[t.EventID] = true
			detailIDs = append(detailIDs, t.EventID)
		}
	}
	detail, err := loadSessionCostDetailAttribution(ctx, q, detailIDs)
	if err != nil {
		return err
	}
	carry, err := loadSessionCarryAttribution(ctx, q, carryReplies)
	if err != nil {
		return err
	}
	for i := range turns {
		if turns[i].IsCarry() {
			turns[i].Attribution = carry[sessionCostKey{
				ReplyID: turns[i].ReplyID, Harness: turns[i].Harness,
				AccountKey: turns[i].AccountKey, Model: turns[i].Model,
			}]
		} else {
			turns[i].Attribution = detail[turns[i].EventID]
		}
	}
	return nil
}

func attachSessionSnapshotAttribution(ctx context.Context, q querier, replyID string, snap *SessionTokenUsageSnapshot) error {
	direct, err := loadSessionCostGroupAttribution(ctx, q, sessionUsageTotalsCostSQL, replyID)
	if err != nil {
		return err
	}
	carried, err := loadSessionCostGroupAttribution(ctx, q, sessionUsageCarryCostSQL, replyID)
	if err != nil {
		return err
	}
	for i := range snap.Totals {
		key := sessionCostModelKey{Harness: snap.Totals[i].Harness, AccountKey: snap.Totals[i].AccountKey, Model: snap.Totals[i].Model}
		attr := direct[key]
		attr.Add(carried[key])
		snap.Totals[i].Attribution = attr
	}
	return attachSessionTurnAttribution(ctx, q, snap.Rows)
}

func loadSessionRangeCostAttribution(ctx context.Context, q querier, startMs, endMs int64) (map[sessionCostModelKey]CostAttribution, error) {
	return loadSessionCostGroupAttribution(ctx, q, sessionUsageRangeCostSQL, startMs, endMs)
}

func alignHarnessBucketLowerBound(sinceMs int64) int64 {
	if sinceMs <= 0 {
		return 0
	}
	return ((sinceMs + HarnessUsageBucketMs - 1) / HarnessUsageBucketMs) * HarnessUsageBucketMs
}

func loadHarnessBucketCostAttribution(ctx context.Context, q querier, sinceMs int64) (map[HarnessTokenUsageKey]CostAttribution, error) {
	out := map[HarnessTokenUsageKey]CostAttribution{}
	rows, err := q.QueryContext(driverCtx(ctx), harnessBucketCostSQL, alignHarnessBucketLowerBound(sinceMs))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var key HarnessTokenUsageKey
		attr, err := scanCostAttribution(rows, &key.BucketStart, &key.Harness, &key.AccountKey, &key.Model)
		if err != nil {
			rows.Close()
			return nil, err
		}
		addCostAttribution(out, key, attr)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	return out, nil
}

func loadHarnessDailyCostAttribution(ctx context.Context, q querier, sinceMs int64) (map[HarnessTokenUsageDailyKey]CostAttribution, error) {
	if sinceMs < 0 {
		sinceMs = 0
	}
	out := map[HarnessTokenUsageDailyKey]CostAttribution{}
	rows, err := q.QueryContext(driverCtx(ctx), harnessDailyCostSQL, sinceMs)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var key HarnessTokenUsageDailyKey
		attr, err := scanCostAttribution(rows, &key.DayStart, &key.Harness, &key.AccountKey, &key.Model, &key.ProjectRoot)
		if err != nil {
			rows.Close()
			return nil, err
		}
		addCostAttribution(out, key, attr)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	return out, nil
}
