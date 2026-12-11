package wsmeta

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func sessionTurn(id, reply string, ts int64) SessionTokenUsageTurn {
	return SessionTokenUsageTurn{EventID: id, ReplyID: reply, RootReplyID: "root", ParentID: "parent", Harness: "h", Model: "m", TsMs: ts, InputTokens: 2, OutputTokens: 3, CacheReadTokens: 4, CacheWriteTokens: 5, Turns: 1}
}
func loadSessionTurns(t *testing.T, s *Store, q SessionTokenUsageQuery) []SessionTokenUsageTurn {
	t.Helper()
	rows, err := s.LoadSessionTokenUsageTurns(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}
func TestSessionUsageQueriesAndSanitize(t *testing.T) {
	s := openDailyUsageTestStore(t, Options{})
	ctx := context.Background()
	base := sessionTurn(" e ", " a ", 10)
	base.RootReplyID = ""
	base.AgentID = ""
	base.Harness = " h "
	base.Model = " m "
	base.AccountKey = " k "
	base.ParentID = " p "
	base.InputTokens = -1
	base.Turns = -1
	invalid := []SessionTokenUsageTurn{}
	for _, field := range []string{"event", "reply", "harness", "model", "timestamp", "zero", "carry"} {
		r := sessionTurn(field, "a", 12)
		switch field {
		case "event":
			r.EventID = ""
		case "reply":
			r.ReplyID = ""
		case "harness":
			r.Harness = ""
		case "model":
			r.Model = ""
		case "timestamp":
			r.TsMs = 0
		case "zero":
			r.InputTokens = 0
			r.OutputTokens = 0
			r.CacheReadTokens = 0
			r.CacheWriteTokens = 0
			r.Turns = 0
		case "carry":
			r.EventID = " carry:forged "
		}
		invalid = append(invalid, r)
	}
	turns := append([]SessionTokenUsageTurn{base, sessionTurn("b", "b", 20)}, invalid...)
	if err := s.FlushHarnessTokenUsage(ctx, HarnessTokenUsageFlush{SessionTurns: turns}); err != nil {
		t.Fatal(err)
	}
	duplicate := sessionTurn("e", "a", 100)
	duplicate.InputTokens = 999
	if err := s.FlushHarnessTokenUsage(ctx, HarnessTokenUsageFlush{SessionTurns: []SessionTokenUsageTurn{duplicate}}); err != nil {
		t.Fatal(err)
	}
	got := loadSessionTurns(t, s, SessionTokenUsageQuery{ReplyIDs: []string{"a"}})
	if len(got) != 1 {
		t.Fatalf("rows: %+v", got)
	}
	r := got[0]
	if r.TsMs != 10 || r.InputTokens != 0 || r.Turns != 1 || r.AgentID != "a" || r.RootReplyID != "a" || r.ParentID != "p" || r.AccountKey != "k" {
		t.Fatalf("sanitize/duplicate: %+v", r)
	}
	if got := loadSessionTurns(t, s, SessionTokenUsageQuery{RootReplyIDs: []string{"root"}}); len(got) != 1 || got[0].ReplyID != "b" {
		t.Fatalf("root: %+v", got)
	}
	if got := loadSessionTurns(t, s, SessionTokenUsageQuery{ReplyIDs: []string{"a"}, RootReplyIDs: []string{"root"}, SinceMs: 20}); len(got) != 1 || got[0].EventID != "b" {
		t.Fatalf("since/OR: %+v", got)
	}
	if got := loadSessionTurns(t, s, SessionTokenUsageQuery{}); len(got) != 0 {
		t.Fatal(got)
	}
}
func sessionSums(rows []SessionTokenUsageTurn) map[string][5]int64 {
	out := map[string][5]int64{}
	for _, r := range rows {
		v := out[r.ReplyID]
		v[0] += r.InputTokens
		v[1] += r.OutputTokens
		v[2] += r.CacheReadTokens
		v[3] += r.CacheWriteTokens
		v[4] += r.Turns
		out[r.ReplyID] = v
	}
	return out
}
func TestSessionUsageRetention(t *testing.T) {
	s := openDailyUsageTestStore(t, Options{})
	ctx := context.Background()
	q := SessionTokenUsageQuery{RootReplyIDs: []string{"root"}}
	rows := []SessionTokenUsageTurn{sessionTurn("1", "a", 10), sessionTurn("2", "a", 20), sessionTurn("3", "a", 30), sessionTurn("4", "b", 10)}
	if err := s.FlushHarnessTokenUsage(ctx, HarnessTokenUsageFlush{SessionTurns: rows}); err != nil {
		t.Fatal(err)
	}
	before := sessionSums(loadSessionTurns(t, s, q))
	for _, cutoff := range []int64{20, 30} {
		if err := s.FlushHarnessTokenUsage(ctx, HarnessTokenUsageFlush{SessionPruneBeforeMs: cutoff}); err != nil {
			t.Fatal(err)
		}
		got := loadSessionTurns(t, s, q)
		if !reflect.DeepEqual(before, sessionSums(got)) {
			t.Fatalf("sums changed: %+v", got)
		}
		for _, r := range got {
			if r.IsCarry() && (r.TsMs >= cutoff || r.AgentID != r.ReplyID || r.ParentID != "parent") {
				t.Fatalf("carry: %+v", r)
			}
		}
	}
	got := loadSessionTurns(t, s, SessionTokenUsageQuery{ReplyIDs: []string{"a"}})
	if len(got) != 2 || !got[0].IsCarry() || got[0].TsMs != 20 || got[0].Turns != 2 || got[1].EventID != "3" {
		t.Fatal(got)
	}
	late := sessionTurn("late", "a", 15)
	if err := s.FlushHarnessTokenUsage(ctx, HarnessTokenUsageFlush{SessionTurns: []SessionTokenUsageTurn{late}, SessionPruneBeforeMs: 30}); err != nil {
		t.Fatal(err)
	}
	got = loadSessionTurns(t, s, SessionTokenUsageQuery{ReplyIDs: []string{"a"}})
	if len(got) != 2 || got[0].TsMs != 20 || got[0].Turns != 3 {
		t.Fatal(got)
	}
	if got := loadSessionTurns(t, s, SessionTokenUsageQuery{RootReplyIDs: []string{"root"}, SinceMs: 30}); len(got) != 1 || got[0].IsCarry() {
		t.Fatal(got)
	}
}

func TestSessionUsageAtomicAndReopen(t *testing.T) {
	ctx := context.Background()
	commits := 0
	dir := t.TempDir()
	s, err := Open(dir, Options{CheckpointIdle: -1, Observe: func(stage string) {
		if stage == "before-commit" {
			commits++
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if _, err = s.Cutover(ctx, CutoverOptions{}); err != nil {
		t.Fatal(err)
	}
	f := HarnessTokenUsageFlush{
		Buckets:      []HarnessTokenUsageBucket{{BucketStart: UsageDayMs, Harness: "h", Model: "m", InputTokens: 1}},
		Daily:        []HarnessTokenUsageDaily{{DayStart: UsageDayMs, Harness: "h", Model: "m", InputTokens: 1}},
		SessionTurns: []SessionTokenUsageTurn{sessionTurn("e", "a", 10)},
	}
	commits = 0
	if err = s.FlushHarnessTokenUsage(ctx, f); err != nil {
		t.Fatal(err)
	}
	if commits != 1 {
		t.Fatalf("commits=%d", commits)
	}
	// A database-level insert fault proves global deltas roll back with session writes.
	err = s.write(ctx, relaxed, func(tx *sql.Tx) error {
		_, e := tx.Exec("CREATE TRIGGER reject_session BEFORE INSERT ON session_token_usage_turns BEGIN SELECT RAISE(ABORT, 'fixture'); END")
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	f.SessionTurns[0].EventID = "fail"
	if err = s.FlushHarnessTokenUsage(ctx, f); err == nil {
		t.Fatal("expected session insert fault")
	}
	buckets, err := s.LoadHarnessTokenUsage(ctx, 0)
	if err != nil || len(buckets) != 1 || buckets[0].InputTokens != 1 {
		t.Fatalf("rollback: %+v %v", buckets, err)
	}
	daily, err := s.LoadHarnessTokenUsageDaily(ctx, 0)
	if err != nil || len(daily) != 1 || daily[0].InputTokens != 1 {
		t.Fatalf("daily rollback: %+v %v", daily, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir, Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	if got := loadSessionTurns(t, s, SessionTokenUsageQuery{ReplyIDs: []string{"a"}}); len(got) != 1 || got[0].EventID != "e" {
		t.Fatal(got)
	}
}

func TestSessionUsageLegacyDDLUnchanged(t *testing.T) {
	s := openDailyUsageTestStore(t, Options{})
	{
		var got string
		err := s.read(context.Background(), func(q querier) error {
			return q.QueryRowContext(context.Background(), "SELECT sql FROM sqlite_master WHERE name = ?", "harness_token_usage_buckets").Scan(&got)
		})
		if err != nil {
			t.Fatal(err)
		}
		if got != `CREATE TABLE harness_token_usage_buckets (
		bucket_start INTEGER NOT NULL,
		harness TEXT NOT NULL,
		account_key TEXT NOT NULL,
		model TEXT NOT NULL,
		input_tokens INTEGER NOT NULL DEFAULT 0,
		output_tokens INTEGER NOT NULL DEFAULT 0,
		cache_read_tokens INTEGER NOT NULL DEFAULT 0,
		cache_write_tokens INTEGER NOT NULL DEFAULT 0,
		turns INTEGER NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (bucket_start, harness, account_key, model)
	)` {
			t.Fatalf("legacy DDL changed: %s", got)
		}
	}
	{
		var got string
		err := s.read(context.Background(), func(q querier) error {
			return q.QueryRowContext(context.Background(), "SELECT sql FROM sqlite_master WHERE name = ?", "harness_token_usage_daily").Scan(&got)
		})
		if err != nil {
			t.Fatal(err)
		}
		if got != `CREATE TABLE harness_token_usage_daily (
		day_start INTEGER NOT NULL,
		harness TEXT NOT NULL,
		account_key TEXT NOT NULL DEFAULT '',
		model TEXT NOT NULL,
		project_root TEXT NOT NULL DEFAULT '',
		input_tokens INTEGER NOT NULL DEFAULT 0,
		output_tokens INTEGER NOT NULL DEFAULT 0,
		cache_read_tokens INTEGER NOT NULL DEFAULT 0,
		cache_write_tokens INTEGER NOT NULL DEFAULT 0,
		turns INTEGER NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY(day_start, harness, account_key, model, project_root)
	)` {
			t.Fatalf("legacy DDL changed: %s", got)
		}
	}
}

func assertSessionUsageIndexedPlan(t *testing.T, s *Store, index, query string, args ...any) {
	t.Helper()
	var details []string
	err := s.read(context.Background(), func(q querier) error {
		rows, err := q.QueryContext(context.Background(), "EXPLAIN QUERY PLAN "+query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				return err
			}
			details = append(details, detail)
		}
		return rows.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	plan := strings.Join(details, "\n")
	if !strings.Contains(plan, "USING INDEX "+index) || strings.Contains(plan, "SCAN session_token_usage_turns") {
		t.Fatalf("unindexed session history query:\n%s", plan)
	}
	t.Logf("plan: %s", plan)
}

func TestSessionUsageRetentionIndexedAndNoExpiry(t *testing.T) {
	s := openDailyUsageTestStore(t, Options{})
	ctx := context.Background()
	for _, tc := range []struct {
		name, query string
		args        []any
	}{
		{"probe", sessionUsageExpiryProbeSQL, []any{int64(30)}},
		{"fold", sessionUsageCarryFoldSQL, []any{SessionTokenUsageCarryPrefix, int64(30)}},
		{"delete", sessionUsageExpiryDeleteSQL, []any{int64(30)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertSessionUsageIndexedPlan(t, s, "idx_session_token_usage_expiry", tc.query, tc.args...)
		})
	}
	if err := s.FlushHarnessTokenUsage(ctx, HarnessTokenUsageFlush{
		SessionTurns:         []SessionTokenUsageTurn{sessionTurn("old", "self", 10), sessionTurn("kept", "self", 100)},
		SessionPruneBeforeMs: 30,
	}); err != nil {
		t.Fatal(err)
	}
	q := SessionTokenUsageQuery{ReplyIDs: []string{"self"}}
	before := loadSessionTurns(t, s, q)
	if len(before) != 2 || !before[0].IsCarry() {
		t.Fatal(before)
	}
	// The carry is below the cutoff. An expiry probe must skip it on every
	// ordinary flush rather than folding or deleting retained rows again.
	for i := 0; i < 3; i++ {
		if err := s.FlushHarnessTokenUsage(ctx, HarnessTokenUsageFlush{SessionPruneBeforeMs: 30}); err != nil {
			t.Fatal(err)
		}
		if after := loadSessionTurns(t, s, q); !reflect.DeepEqual(before, after) {
			t.Fatalf("no-expiry flush changed rows: before=%+v after=%+v", before, after)
		}
	}
}

func TestSessionUsageSnapshotAggregatesHistoryAndBoundsWindow(t *testing.T) {
	s := openDailyUsageTestStore(t, Options{})
	ctx := context.Background()
	const now int64 = 1000000
	oldCount := SessionTokenUsageWindowRowCap + 100
	turns := make([]SessionTokenUsageTurn, 0, oldCount+4)
	for i := 0; i < oldCount; i++ {
		turns = append(turns, sessionTurn(fmt.Sprint(i), "self", 100))
	}
	turns = append(turns, sessionTurn("carry-source", "self", 10))
	for i := 0; i < 3; i++ {
		turns = append(turns, sessionTurn(fmt.Sprintf("recent%d", i), "self", now))
	}
	if err := s.FlushHarnessTokenUsage(ctx, HarnessTokenUsageFlush{SessionTurns: turns, SessionPruneBeforeMs: 50}); err != nil {
		t.Fatal(err)
	}
	snap, err := s.LoadSessionTokenUsageSnapshot(ctx, "self", now-100)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Totals) != 1 || len(snap.Rows) != 3 {
		t.Fatalf("snapshot loaded history instead of aggregate/window: groups=%d rows=%d", len(snap.Totals), len(snap.Rows))
	}
	want := int64(oldCount + 4)
	sum := snap.Totals[0]
	if sum.InputTokens != 2*want || sum.OutputTokens != 3*want || sum.CacheReadTokens != 4*want || sum.CacheWriteTokens != 5*want || sum.Turns != want {
		t.Fatalf("aggregate omitted carry or old history: %+v", sum)
	}
	for _, row := range snap.Rows {
		if row.TsMs < now-100 || row.IsCarry() {
			t.Fatalf("history entered window: %+v", row)
		}
	}
	assertSessionUsageIndexedPlan(t, s, "idx_session_token_usage_reply_ts", sessionUsageTotalsSQL, "self")
	assertSessionUsageIndexedPlan(t, s, "idx_session_token_usage_reply_ts", sessionUsageWindowSQL, "self", now-100, SessionTokenUsageWindowRowCap+1)
	// An overflowing recent window returns no partial totals or rows.
	_, err = s.LoadSessionTokenUsageSnapshot(ctx, "self", 1)
	if !errors.Is(err, ErrSessionTokenUsageWindowLimit) {
		t.Fatalf("expected bounded window overflow, got %v", err)
	}
}

func TestSessionUsageChildrenWithoutParentRows(t *testing.T) {
	s := openDailyUsageTestStore(t, Options{})
	turn := sessionTurn("leaf", "leaf", 10)
	turn.RootReplyID, turn.ParentID = "top", "middle"
	other := sessionTurn("sibling", "sibling", 10)
	other.ParentID = "top"
	if err := s.FlushHarnessTokenUsage(context.Background(), HarnessTokenUsageFlush{SessionTurns: []SessionTokenUsageTurn{turn, other}}); err != nil {
		t.Fatal(err)
	}
	children, err := s.LoadSessionTokenUsageChildren(context.Background(), []string{"middle"})
	if err != nil || !reflect.DeepEqual(children, []string{"leaf"}) {
		t.Fatalf("persisted child edges: %v %v", children, err)
	}
	assertSessionUsageIndexedPlan(t, s, "idx_session_token_usage_parent", "SELECT DISTINCT reply_id FROM session_token_usage_turns WHERE parent_id IN (?)", "middle")
}
