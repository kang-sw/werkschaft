package wsmeta

import (
	"context"
	"database/sql"
	"strings"
)

// SessionTokenUsageCarryPrefix marks retention carry rows (event_id "carry:<reply_id>:<harness>:<account_key>:<model>").
const SessionTokenUsageCarryPrefix = "carry:"

// SessionTokenUsageTurn is one append-only per-session ledger row.
type SessionTokenUsageTurn struct {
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
	Buckets              []HarnessTokenUsageBucket
	PruneBeforeMs        int64
	Daily                []HarnessTokenUsageDaily
	DailyPruneBeforeMs   int64
	Workspaces           []UsageProjectWorkspace
	SessionTurns         []SessionTokenUsageTurn
	SessionPruneBeforeMs int64 // >0: fold then delete non-carry rows older than this.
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
	// Identity is constant per reply; MAX chooses that identity while summing each group.
	_, err := tx.ExecContext(driverCtx(ctx), `
 INSERT INTO session_token_usage_turns (`+sessionUsageColumns+`)
 SELECT ? || reply_id || ':' || harness || ':' || account_key || ':' || model,
 MAX(ts_ms), MAX(root_reply_id), reply_id, MAX(agent_id), MAX(parent_id), harness, account_key, model,
 SUM(input_tokens), SUM(output_tokens), SUM(cache_read_tokens), SUM(cache_write_tokens), SUM(turns)
 FROM session_token_usage_turns WHERE ts_ms < ? AND substr(event_id,1,6) <> ?
 GROUP BY reply_id, harness, account_key, model
 ON CONFLICT(event_id) DO UPDATE SET
 ts_ms = MAX(session_token_usage_turns.ts_ms, excluded.ts_ms),
 root_reply_id = excluded.root_reply_id, agent_id = excluded.agent_id, parent_id = excluded.parent_id,
 input_tokens = session_token_usage_turns.input_tokens + excluded.input_tokens,
 output_tokens = session_token_usage_turns.output_tokens + excluded.output_tokens,
 cache_read_tokens = session_token_usage_turns.cache_read_tokens + excluded.cache_read_tokens,
 cache_write_tokens = session_token_usage_turns.cache_write_tokens + excluded.cache_write_tokens,
 turns = session_token_usage_turns.turns + excluded.turns`, SessionTokenUsageCarryPrefix, cutoff, SessionTokenUsageCarryPrefix)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(driverCtx(ctx), "DELETE FROM session_token_usage_turns WHERE ts_ms < ? AND substr(event_id,1,6) <> ?", cutoff, SessionTokenUsageCarryPrefix)
	return err
}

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
	err := s.read(ctx, func(r querier) error {
		rows, err := r.QueryContext(driverCtx(ctx), "SELECT "+sessionUsageColumns+" FROM session_token_usage_turns WHERE "+where+" ORDER BY ts_ms, event_id", args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var t SessionTokenUsageTurn
			if err := rows.Scan(&t.EventID, &t.TsMs, &t.RootReplyID, &t.ReplyID, &t.AgentID, &t.ParentID, &t.Harness, &t.AccountKey, &t.Model, &t.InputTokens, &t.OutputTokens, &t.CacheReadTokens, &t.CacheWriteTokens, &t.Turns); err != nil {
				return err
			}
			out = append(out, t)
		}
		return rows.Err()
	})
	return out, err
}
