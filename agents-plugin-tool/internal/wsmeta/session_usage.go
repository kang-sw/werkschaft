package wsmeta

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// SessionTokenUsageCarryPrefix marks retention carry rows (event_id "carry:<reply_id>:<harness>:<account_key>:<model>").
const SessionTokenUsageCarryPrefix = "carry:"

// SessionTokenUsageTurn is one append-only per-session ledger row.
type SessionTokenUsageTurn struct {
	Attribution      CostAttribution
	EventID          string
	TsMs             int64
	RootReplyID      string
	ReplyID          string
	AgentID          string
	ParentID         string
	Harness          string
	AccountKey       string
	Model            string
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	Turns            int64
}

func SessionTokenUsageCarryEventID(replyID, harness, accountKey, model string) string {
	return SessionTokenUsageCarryPrefix + strings.Join([]string{replyID, harness, accountKey, model}, ":")
}
func (t SessionTokenUsageTurn) IsCarry() bool {
	return strings.HasPrefix(t.EventID, SessionTokenUsageCarryPrefix)
}

// HarnessTokenUsageFlush is one debounced flush, written in one relaxed-WAL transaction.
type HarnessTokenUsageFlush struct {
	// CostEvents generate their own bucket, daily and session writes after admission.
	CostEvents []HarnessCostEvent
	// AcceptedCostIDs, when non-nil, receives the IDs newly accepted by this
	// flush only after the transaction commits; a failed flush leaves it untouched.
	AcceptedCostIDs      map[string]bool
	Buckets              []HarnessTokenUsageBucket
	PruneBeforeMs        int64
	Daily                []HarnessTokenUsageDaily
	DailyPruneBeforeMs   int64
	Workspaces           []UsageProjectWorkspace
	SessionTurns         []SessionTokenUsageTurn
	SessionPruneBeforeMs int64 // >0: fold then delete non-carry rows older than this.
	// WerkPruneBeforeMs, when >0, is an explicit legacy 14-day cutoff for
	// derived Werk compatibility buckets. Zero derives the cutoff from the
	// latest accepted event's original time so historical fixture reloads do
	// not depend on wall-clock now.
	WerkPruneBeforeMs int64
}

func sanitizeSessionTokenUsageTurns(turns []SessionTokenUsageTurn) []SessionTokenUsageTurn {
	var out []SessionTokenUsageTurn
	for _, t := range turns {
		for _, p := range []*string{&t.EventID, &t.RootReplyID, &t.ReplyID, &t.AgentID, &t.ParentID, &t.Harness, &t.AccountKey, &t.Model} {
			*p = strings.TrimSpace(*p)
		}
		if t.EventID == "" || t.ReplyID == "" || t.Harness == "" || t.Model == "" || t.TsMs <= 0 || t.IsCarry() {
			continue
		}
		if t.RootReplyID == "" {
			t.RootReplyID = t.ReplyID
		}
		if t.AgentID == "" {
			t.AgentID = t.ReplyID
		}
		for _, p := range []*int64{&t.InputTokens, &t.OutputTokens, &t.CacheReadTokens, &t.CacheWriteTokens, &t.Turns} {
			*p = clampNonNegative(*p)
		}
		if t.InputTokens == 0 && t.OutputTokens == 0 && t.CacheReadTokens == 0 && t.CacheWriteTokens == 0 && t.Turns == 0 {
			continue
		}
		if t.Turns == 0 {
			t.Turns = 1
		}
		out = append(out, t)
	}
	return out
}

const sessionUsageColumns = "event_id, ts_ms, root_reply_id, reply_id, agent_id, parent_id, harness, account_key, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, turns"

func addSessionTokenUsageTurns(ctx context.Context, tx *sql.Tx, turns []SessionTokenUsageTurn, cutoff int64) error {
	if len(turns) > 0 {
		stmt, err := tx.PrepareContext(driverCtx(ctx), "INSERT OR IGNORE INTO session_token_usage_turns ("+sessionUsageColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)")
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, t := range turns {
			if _, err := stmt.ExecContext(driverCtx(ctx), t.EventID, t.TsMs, t.RootReplyID, t.ReplyID, t.AgentID, t.ParentID, t.Harness, t.AccountKey, t.Model, t.InputTokens, t.OutputTokens, t.CacheReadTokens, t.CacheWriteTokens, t.Turns); err != nil {
				return err
			}
		}
	}
	if cutoff <= 0 {
		return nil
	}
	// A no-expiry flush does one indexed seek and never visits carry rows.
	var expired int
	err := tx.QueryRowContext(driverCtx(ctx), sessionUsageExpiryProbeSQL, cutoff).Scan(&expired)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(driverCtx(ctx), sessionUsageCarryFoldSQL, SessionTokenUsageCarryPrefix, cutoff); err != nil {
		return err
	}
	_, err = tx.ExecContext(driverCtx(ctx), sessionUsageExpiryDeleteSQL, cutoff)
	return err
}

// Keep the literal predicate identical to the partial index: a parameterized
// prefix cannot prove index eligibility, and carry rows must never be revisited.
const sessionUsageNonCarry = "substr(event_id,1,6) <> 'carry:'"
const sessionUsageExpiryWhere = "ts_ms < ? AND " + sessionUsageNonCarry
const sessionUsageExpiryProbeSQL = "SELECT 1 FROM session_token_usage_turns WHERE " + sessionUsageExpiryWhere + " LIMIT 1"
const sessionUsageExpiryDeleteSQL = "DELETE FROM session_token_usage_turns WHERE " + sessionUsageExpiryWhere
const sessionUsageCarryFoldSQL = `
 INSERT INTO session_token_usage_turns (` + sessionUsageColumns + `)
 SELECT ? || reply_id || ':' || harness || ':' || account_key || ':' || model,
 MAX(ts_ms), MAX(root_reply_id), reply_id, MAX(agent_id), MAX(parent_id), harness, account_key, model,
 SUM(input_tokens), SUM(output_tokens), SUM(cache_read_tokens), SUM(cache_write_tokens), SUM(turns)
 FROM session_token_usage_turns WHERE ` + sessionUsageExpiryWhere + `
 GROUP BY reply_id, harness, account_key, model
 ON CONFLICT(event_id) DO UPDATE SET
 ts_ms = MAX(session_token_usage_turns.ts_ms, excluded.ts_ms),
 root_reply_id = excluded.root_reply_id, agent_id = excluded.agent_id, parent_id = excluded.parent_id,
 input_tokens = session_token_usage_turns.input_tokens + excluded.input_tokens,
 output_tokens = session_token_usage_turns.output_tokens + excluded.output_tokens,
 cache_read_tokens = session_token_usage_turns.cache_read_tokens + excluded.cache_read_tokens,
 cache_write_tokens = session_token_usage_turns.cache_write_tokens + excluded.cache_write_tokens,
 turns = session_token_usage_turns.turns + excluded.turns`

// SessionTokenUsageQuery selects rows by reply OR root, optionally since a timestamp.
// Empty identity lists return no rows. Carry rows are included.
type SessionTokenUsageQuery struct {
	ReplyIDs     []string
	RootReplyIDs []string
	SinceMs      int64
}

func (s *Store) LoadSessionTokenUsageTurns(ctx context.Context, q SessionTokenUsageQuery) ([]SessionTokenUsageTurn, error) {
	var clauses []string
	var args []any
	for _, group := range []struct {
		col string
		ids []string
	}{{"reply_id", q.ReplyIDs}, {"root_reply_id", q.RootReplyIDs}} {
		if len(group.ids) == 0 {
			continue
		}
		clauses = append(clauses, group.col+" IN ("+strings.TrimSuffix(strings.Repeat("?,", len(group.ids)), ",")+")")
		for _, id := range group.ids {
			args = append(args, id)
		}
	}
	if len(clauses) == 0 {
		return nil, nil
	}
	where := "(" + strings.Join(clauses, " OR ") + ")"
	if q.SinceMs > 0 {
		where += " AND ts_ms >= ?"
		args = append(args, q.SinceMs)
	}
	var out []SessionTokenUsageTurn
	err := s.read(ctx, func(q querier) error {
		rows, err := q.QueryContext(driverCtx(ctx), "SELECT "+sessionUsageColumns+" FROM session_token_usage_turns WHERE "+where+" ORDER BY ts_ms, event_id", args...)
		if err != nil {
			return err
		}
		out, err = scanSessionUsageTurns(rows)
		rows.Close()
		if err != nil {
			return err
		}
		return attachSessionTurnAttribution(ctx, q, out)
	})
	return out, err
}

// LoadSessionTokenUsageChildren discovers retained edges even when the parent
// never emitted usage. DISTINCT keeps the result proportional to child identities.
func (s *Store) LoadSessionTokenUsageChildren(ctx context.Context, parentIDs []string) ([]string, error) {
	var out []string
	err := s.read(ctx, func(q querier) error {
		for start := 0; start < len(parentIDs); start += 256 {
			ids := parentIDs[start:min(start+256, len(parentIDs))]
			args := make([]any, len(ids))
			for i, id := range ids {
				args[i] = id
			}
			rows, err := q.QueryContext(driverCtx(ctx), "SELECT DISTINCT reply_id FROM session_token_usage_turns WHERE parent_id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+")", args...)
			if err != nil {
				return err
			}
			for rows.Next() {
				var id string
				if err := rows.Scan(&id); err != nil {
					rows.Close()
					return err
				}
				out = append(out, id)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

// SessionTokenUsageWindowRowCap bounds cold-warm working memory independently
// of ledger retention. Overflow refuses a partial projection; history stays on disk.
const SessionTokenUsageWindowRowCap = 16384

var ErrSessionTokenUsageWindowLimit = errors.New("session usage rolling window exceeds row limit")

type SessionTokenUsageSnapshot struct {
	Totals []SessionTokenUsageTurn // One cumulative aggregate per harness/account/model, including carry.
	Rows   []SessionTokenUsageTurn // Only non-carry turns in the requested rolling window.
}

const sessionUsageTotalsSQL = "SELECT '', MAX(ts_ms), MAX(root_reply_id), reply_id, MAX(agent_id), MAX(parent_id), harness, account_key, model, SUM(input_tokens), SUM(output_tokens), SUM(cache_read_tokens), SUM(cache_write_tokens), SUM(turns) FROM session_token_usage_turns WHERE reply_id = ? GROUP BY harness, account_key, model"
const sessionUsageWindowSQL = "SELECT " + sessionUsageColumns + " FROM session_token_usage_turns WHERE reply_id = ? AND ts_ms >= ? AND " + sessionUsageNonCarry + " ORDER BY ts_ms, event_id LIMIT ?"

func scanSessionUsageTurns(rows *sql.Rows) ([]SessionTokenUsageTurn, error) {
	var out []SessionTokenUsageTurn
	for rows.Next() {
		var t SessionTokenUsageTurn
		if err := rows.Scan(&t.EventID, &t.TsMs, &t.RootReplyID, &t.ReplyID, &t.AgentID, &t.ParentID, &t.Harness, &t.AccountKey, &t.Model, &t.InputTokens, &t.OutputTokens, &t.CacheReadTokens, &t.CacheWriteTokens, &t.Turns); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// LoadSessionTokenUsageSnapshot aggregates history in SQLite and materializes
// only a capped window. Callers serialize their debounced flush around this
// snapshot and pending-delta reconciliation.
func (s *Store) LoadSessionTokenUsageSnapshot(ctx context.Context, replyID string, sinceMs int64) (SessionTokenUsageSnapshot, error) {
	var out SessionTokenUsageSnapshot
	err := s.read(ctx, func(q querier) error {
		rows, err := q.QueryContext(driverCtx(ctx), sessionUsageTotalsSQL, replyID)
		if err != nil {
			return err
		}
		out.Totals, err = scanSessionUsageTurns(rows)
		rows.Close()
		if err != nil {
			return err
		}
		rows, err = q.QueryContext(driverCtx(ctx), sessionUsageWindowSQL, replyID, sinceMs, SessionTokenUsageWindowRowCap+1)
		if err != nil {
			return err
		}
		out.Rows, err = scanSessionUsageTurns(rows)
		rows.Close()
		if err != nil {
			return err
		}
		if len(out.Rows) > SessionTokenUsageWindowRowCap {
			return ErrSessionTokenUsageWindowLimit
		}
		if err := attachSessionSnapshotAttribution(ctx, q, replyID, &out); err != nil {
			return err
		}
		return s.hit("session-usage-snapshot-loaded")
	})
	if err != nil {
		return SessionTokenUsageSnapshot{}, err
	}
	return out, nil
}

// LoadSessionTokenUsageEventIDs tests only the pending identities supplied by a
// warm, including redeliveries older than its rolling window or recent-ID ring.
func (s *Store) LoadSessionTokenUsageEventIDs(ctx context.Context, eventIDs []string) (map[string]bool, error) {
	out := map[string]bool{}
	err := s.read(ctx, func(q querier) error {
		for start := 0; start < len(eventIDs); start += 256 {
			ids := eventIDs[start:min(start+256, len(eventIDs))]
			args := make([]any, len(ids))
			for i, id := range ids {
				args[i] = id
			}
			rows, err := q.QueryContext(driverCtx(ctx), "SELECT event_id FROM session_token_usage_turns WHERE event_id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+")", args...)
			if err != nil {
				return err
			}
			for rows.Next() {
				var id string
				if err := rows.Scan(&id); err != nil {
					rows.Close()
					return err
				}
				out[id] = true
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
		}
		return s.hit("session-usage-event-ids-loaded")
	})
	return out, err
}
