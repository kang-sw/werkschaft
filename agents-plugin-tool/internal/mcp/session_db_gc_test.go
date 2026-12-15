package mcp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func sessionGCFixture(t *testing.T) (*sessionDB, time.Time) {
	t.Helper()
	_, d := newSessionDBTestDirs(t)
	db := openTestSessionDB(t, d, true)
	if !db.complete.Load() {
		t.Fatal("fresh database import incomplete")
	}
	return db, time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
}

func sessionGCSeed(t *testing.T, db *sessionDB, key, parent, policy string, at time.Time) {
	t.Helper()
	mustClaimSessionDBKey(t, db, key, sessionKeyRecord{Root: "/work", Scope: "worker", Parent: parent}, policy, at)
}

func sessionGCExec(t *testing.T, db *sessionDB, query string, args ...any) {
	t.Helper()
	if _, err := db.db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func sessionGCCount(t *testing.T, db *sessionDB, key string) int {
	t.Helper()
	var n int
	if err := db.db.QueryRow("SELECT count(*) FROM sessions WHERE key = ?", key).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func sessionGCApprove(_ context.Context, rows []wsdashboard.SessionGCCandidate) (map[string]bool, error) {
	result := make(map[string]bool)
	for _, row := range rows {
		result[row.ReplyID] = true
	}
	return result, nil
}

func TestSessionGCCursorBackoffResume(t *testing.T) {
	db, now := sessionGCFixture(t)
	old := now.Add(-2 * time.Hour)
	// A protected prefix exceeds both a SQL batch and an entire bounded pass.
	for i := 0; i < 513; i++ {
		sessionGCSeed(t, db, fmt.Sprintf("protected-%04d", i), "", "", old)
	}
	sessionGCSeed(t, db, "zz-leaf", "", "", old)
	seen := 0
	check := func(ctx context.Context, rows []wsdashboard.SessionGCCandidate) (map[string]bool, error) {
		if len(rows) > 64 {
			t.Fatalf("unbounded batch: %d", len(rows))
		}
		seen += len(rows)
		return map[string]bool{wsmailbox.ReplyID("zz-leaf"): true}, nil
	}
	run := func(at time.Time) []string {
		t.Helper()
		deleted, err := db.pruneSessionRows(context.Background(), nil, at, time.Hour, check)
		if err != nil {
			t.Fatal(err)
		}
		return deleted
	}
	if got := run(now); len(got) != 0 || seen != 512 || db.gcKey != "protected-0511" || db.gcActivity != old.UnixNano() {
		t.Fatalf("first pass: deleted=%v seen=%d cursor=(%d,%s)", got, seen, db.gcActivity, db.gcKey)
	}
	if got := run(now); len(got) != 1 || got[0] != "zz-leaf" || db.gcKey != "" || db.gcActivity != 0 {
		t.Fatalf("resume: deleted=%v cursor=(%d,%s)", got, db.gcActivity, db.gcKey)
	}
	run(now)
	run(now)
	if !db.gcRetryAt.Equal(now.Add(12 * time.Hour)) {
		t.Fatalf("zero-progress backoff: %v", db.gcRetryAt)
	}
	before := seen
	run(now.Add(6 * time.Hour))
	if seen != before {
		t.Fatal("standard six-hour pass did not skip discovery")
	}
	run(now.Add(12*time.Hour - time.Nanosecond))
	if seen != before {
		t.Fatal("source called during backoff")
	}
	run(now.Add(12 * time.Hour))
	if seen != before+512 {
		t.Fatalf("retry boundary did not resume: %d -> %d", before, seen)
	}
	if sessionGCCount(t, db, "protected-0000") != 1 || sessionGCCount(t, db, "zz-leaf") != 0 {
		t.Fatal("wrong durable rows")
	}
}

func TestSessionGCAncestorsLeafAndStrictCutoff(t *testing.T) {
	db, now := sessionGCFixture(t)
	old := now.Add(-2 * time.Hour)
	for _, key := range []string{"ancestor", "parent", "policy", "leaf", "boundary", "recent"} {
		sessionGCSeed(t, db, key, "", "", old)
	}
	sessionGCExec(t, db, "UPDATE sessions SET policy_parent = 'ancestor' WHERE key = 'parent'")
	sessionGCSeed(t, db, "retained", "parent", "policy", old)
	sessionGCExec(t, db, "UPDATE sessions SET last_touched_at = ? WHERE key = 'boundary'", now.Add(-time.Hour).UnixNano())
	sessionGCExec(t, db, "UPDATE sessions SET last_touched_at = ? WHERE key = 'recent'", now.Add(-time.Hour+time.Nanosecond).UnixNano())
	check := func(ctx context.Context, rows []wsdashboard.SessionGCCandidate) (map[string]bool, error) {
		approved, err := sessionGCApprove(ctx, rows)
		delete(approved, wsmailbox.ReplyID("retained"))
		return approved, err
	}
	deleted, err := db.pruneSessionRows(context.Background(), nil, now, time.Hour, check)
	if err != nil || len(deleted) != 1 || deleted[0] != "leaf" {
		t.Fatalf("deleted=%v err=%v", deleted, err)
	}
	for _, key := range []string{"ancestor", "parent", "policy", "retained", "boundary", "recent"} {
		if sessionGCCount(t, db, key) != 1 {
			t.Fatalf("lost retained row %s", key)
		}
	}
}

func TestSessionGCInvalidIdentityAndProjection(t *testing.T) {
	for _, tc := range []struct{ name, query string }{
		{"json", "UPDATE sessions SET identity = x'7b'"},
		{"future", "UPDATE sessions SET identity = '{\"schema_version\":999}'"},
		{"reply", "UPDATE sessions SET reply_id = 'invalid'"},
		{"parent", "UPDATE sessions SET parent = 'different'"},
		{"scope", "UPDATE sessions SET scope = 'different'"},
		{"root", "UPDATE sessions SET root = 'different'"},
		{"key", "UPDATE sessions SET key = '../invalid'"},
		{"activity", "UPDATE sessions SET last_touched_at = 0"},
		{"companion", "UPDATE sessions SET identity = json_set(identity, '$.companion_role', 'pet')"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, now := sessionGCFixture(t)
			sessionGCSeed(t, db, "invalid", "", "", now.Add(-2*time.Hour))
			sessionGCExec(t, db, tc.query)
			called := false
			deleted, err := db.pruneSessionRows(context.Background(), nil, now, time.Hour, func(context.Context, []wsdashboard.SessionGCCandidate) (map[string]bool, error) {
				called = true
				return nil, nil
			})
			if err != nil || called || len(deleted) != 0 {
				t.Fatalf("invalid row reached source: called=%v deleted=%v err=%v", called, deleted, err)
			}
			var n int
			if err := db.db.QueryRow("SELECT count(*) FROM sessions").Scan(&n); err != nil || n != 1 {
				t.Fatalf("row lost: n=%d err=%v", n, err)
			}
		})
	}
}

func TestSessionGCFailClosed(t *testing.T) {
	for _, mode := range []string{"incomplete", "cancelled-before", "cancelled-check", "failed-check", "nil-check", "unapproved"} {
		t.Run(mode, func(t *testing.T) {
			db, now := sessionGCFixture(t)
			sessionGCSeed(t, db, "leaf", "", "", now.Add(-2*time.Hour))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			failure := errors.New("source unavailable")
			calls := 0
			check := wsdashboard.SessionGCCheck(func(ctx context.Context, rows []wsdashboard.SessionGCCandidate) (map[string]bool, error) {
				calls++
				switch mode {
				case "cancelled-check":
					cancel()
				case "failed-check":
					return nil, failure
				case "unapproved":
					return nil, nil
				}
				return sessionGCApprove(ctx, rows)
			})
			switch mode {
			case "incomplete":
				db.complete.Store(false)
			case "cancelled-before":
				cancel()
			case "nil-check":
				check = nil
			}
			deleted, err := db.pruneSessionRows(ctx, nil, now, time.Hour, check)
			if mode == "failed-check" && !errors.Is(err, failure) {
				t.Fatalf("lost source error: %v", err)
			}
			if mode == "cancelled-check" && !errors.Is(err, context.Canceled) {
				t.Fatalf("lost cancellation: %v", err)
			}
			if mode != "failed-check" && mode != "cancelled-check" && err != nil {
				t.Fatal(err)
			}
			if len(deleted) != 0 || sessionGCCount(t, db, "leaf") != 1 {
				t.Fatalf("fail-open: %v", deleted)
			}
			if (mode == "incomplete" || mode == "cancelled-before" || mode == "nil-check") && calls != 0 {
				t.Fatal("source called before eligibility gate")
			}
		})
	}
}

func TestSessionGCMutationBetweenDiscoveryAndDeletion(t *testing.T) {
	for _, mutation := range []string{"touch", "identity", "parent", "policy", "scope", "root", "reply", "new-child", "new-policy-child", "duplicate"} {
		t.Run(mutation, func(t *testing.T) {
			db, now := sessionGCFixture(t)
			old := now.Add(-2 * time.Hour)
			sessionGCSeed(t, db, "leaf", "", "", old)
			check := func(ctx context.Context, rows []wsdashboard.SessionGCCandidate) (map[string]bool, error) {
				// Discovery has completed; join a separate writer before approving deletion.
				// This also proves the source callback holds neither db.mu nor SQL rows.
				done := make(chan struct{})
				var writeErr error
				go func() {
					defer close(done)
					unlock := lockSessionKey(db.dirs, "leaf")
					defer unlock()
					db.mu.Lock()
					defer db.mu.Unlock()
					query := ""
					switch mutation {
					case "touch":
						query = fmt.Sprintf("UPDATE sessions SET last_touched_at = %d WHERE key = 'leaf'", now.UnixNano())
					case "identity":
						query = "UPDATE sessions SET identity = json_set(identity, '$.note', 'changed') WHERE key = 'leaf'"
					case "parent":
						query = "UPDATE sessions SET parent = 'changed' WHERE key = 'leaf'"
					case "policy":
						query = "UPDATE sessions SET policy_parent = 'changed' WHERE key = 'leaf'"
					case "scope":
						query = "UPDATE sessions SET scope = 'changed' WHERE key = 'leaf'"
					case "root":
						query = "UPDATE sessions SET root = 'changed' WHERE key = 'leaf'"
					case "reply":
						query = "UPDATE sessions SET reply_id = 'changed' WHERE key = 'leaf'"
					case "new-child", "new-policy-child", "duplicate":
						column := "parent"
						if mutation == "new-policy-child" {
							column = "policy_parent"
						}
						value := "leaf"
						if mutation == "duplicate" {
							_, writeErr = db.db.Exec("INSERT INTO sessions (key, reply_id, last_touched_at, identity) SELECT 'new-row', reply_id, ?, identity FROM sessions WHERE key = 'leaf'", now.UnixNano())
						} else {
							_, writeErr = db.db.Exec("INSERT INTO sessions (key, reply_id, last_touched_at, identity, "+column+") SELECT 'new-row', 'new-reply', ?, identity, ? FROM sessions WHERE key = 'leaf'", now.UnixNano(), value)
						}
						return
					}
					_, writeErr = db.db.Exec(query)
				}()
				wstestutil.WaitSignal(t, "concurrent writer committed", done)
				if writeErr != nil {
					t.Fatal(writeErr)
				}
				return sessionGCApprove(ctx, rows)
			}
			deleted, err := db.pruneSessionRows(context.Background(), nil, now, time.Hour, check)
			if err != nil || len(deleted) != 0 || sessionGCCount(t, db, "leaf") != 1 {
				t.Fatalf("changed row deleted: %v err=%v", deleted, err)
			}
		})
	}
}

func TestSessionGCCacheInvalidation(t *testing.T) {
	db, now := sessionGCFixture(t)
	records := NewSessionRecordCaches()
	sessionGCSeed(t, db, "leaf", "", "", now.Add(-2*time.Hour))
	db.mu.Lock()
	db.putIdentityLocked("leaf", []byte("cached"))
	db.mu.Unlock()
	guard := records.touchGuard(db.dirs)
	guard.touchMu.Lock()
	guard.lastTouched = map[string]time.Time{"leaf": now}
	guard.touchMu.Unlock()
	before := db.identityStats()
	deleted, err := db.pruneSessionRows(context.Background(), records, now, time.Hour, sessionGCApprove)
	if err != nil || len(deleted) != 1 {
		t.Fatalf("delete=%v err=%v", deleted, err)
	}
	after := db.identityStats()
	if after.entries != 0 || after.bytes != 0 || after.invalidations != before.invalidations+1 {
		t.Fatalf("stale identity cache: before=%+v after=%+v", before, after)
	}
	guard.touchMu.Lock()
	_, found := guard.lastTouched["leaf"]
	guard.touchMu.Unlock()
	if found {
		t.Fatal("stale touch cache entry")
	}
}

func TestSessionGCReclaimsFreelistAndTruncatesWAL(t *testing.T) {
	db, now := sessionGCFixture(t)
	sessionGCSeed(t, db, "expired", "", "", now.Add(-2*time.Hour))
	sessionGCSeed(t, db, "retained", "", "", now)
	sessionGCExec(t, db, "PRAGMA wal_autocheckpoint = 0")
	sessionGCExec(t, db, "UPDATE sessions SET agenda = zeroblob(2097152) WHERE key = 'expired'")
	sessionGCExec(t, db, "UPDATE sessions SET agenda = NULL WHERE key = 'expired'")
	freeBefore := sessionDBPragmaInt(t, db.db, "freelist_count")
	pagesBefore := sessionDBPragmaInt(t, db.db, "page_count")
	if freeBefore < 128 {
		t.Fatalf("fixture has insufficient freelist: %d", freeBefore)
	}
	wal := filepath.Join(db.dirs.cacheRoot(), sessionDBName+"-wal")
	info, err := os.Stat(wal)
	if err != nil || info.Size() == 0 {
		t.Fatalf("fixture WAL empty: info=%v err=%v", info, err)
	}
	deleted, err := db.pruneSessionRows(context.Background(), nil, now, time.Hour, sessionGCApprove)
	if err != nil || len(deleted) != 1 {
		t.Fatalf("delete=%v err=%v", deleted, err)
	}
	freeAfter := sessionDBPragmaInt(t, db.db, "freelist_count")
	pagesAfter := sessionDBPragmaInt(t, db.db, "page_count")
	if freeAfter >= freeBefore || pagesAfter >= pagesBefore {
		t.Fatalf("no physical reclamation: free %d -> %d pages %d -> %d", freeBefore, freeAfter, pagesBefore, pagesAfter)
	}
	info, err = os.Stat(wal)
	if err != nil || info.Size() != 0 {
		t.Fatalf("WAL not truncated: info=%v err=%v", info, err)
	}
	if sessionGCCount(t, db, "retained") != 1 || !db.gcMaintenanceAt.Equal(now) || db.gcDeleted != 0 {
		t.Fatal("maintenance lost retained data or did not reset counters")
	}
}

func TestSessionGCSourceFailureRecovery(t *testing.T) {
	for _, mode := range []string{"failure", "cancellation"} {
		t.Run(mode, func(t *testing.T) {
			db, now := sessionGCFixture(t)
			sessionGCSeed(t, db, "leaf", "", "", now.Add(-2*time.Hour))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			failure := errors.New("source unavailable")
			_, err := db.pruneSessionRows(ctx, nil, now, time.Hour, func(context.Context, []wsdashboard.SessionGCCandidate) (map[string]bool, error) {
				if mode == "cancellation" {
					cancel()
					return nil, nil
				}
				return nil, failure
			})
			want := failure
			if mode == "cancellation" {
				want = context.Canceled
			}
			if !errors.Is(err, want) || db.gcKey != "" || db.gcActivity != 0 || !db.gcRetryAt.IsZero() {
				t.Fatalf("unexamined page advanced: cursor=%s retry=%v err=%v", db.gcKey, db.gcRetryAt, err)
			}
			deleted, err := db.pruneSessionRows(context.Background(), nil, now, time.Hour, sessionGCApprove)
			if err != nil || len(deleted) != 1 || sessionGCCount(t, db, "leaf") != 0 {
				t.Fatalf("immediate recovery: deleted=%v err=%v", deleted, err)
			}
		})
	}
}

func TestSessionGCMaintenanceTriggers(t *testing.T) {
	for _, mode := range []string{"first", "below", "six-hours", "age", "count"} {
		t.Run(mode, func(t *testing.T) {
			db, now := sessionGCFixture(t)
			db.gcMaintenanceAt = now.Add(-24*time.Hour + time.Nanosecond)
			db.gcDeleted = 63
			if mode == "first" {
				db.gcMaintenanceAt = time.Time{}
			}
			if mode == "six-hours" {
				db.gcMaintenanceAt = now.Add(-6 * time.Hour)
			}
			if mode == "age" {
				db.gcMaintenanceAt = now.Add(-24 * time.Hour)
			}
			if mode == "count" {
				db.gcDeleted = 64
			}
			before := db.gcMaintenanceAt
			// Maintenance also runs while the discovery cursor is backed off.
			db.gcRetryAt = now.Add(12 * time.Hour)
			deleted, err := db.pruneSessionRows(context.Background(), nil, now, time.Hour, func(context.Context, []wsdashboard.SessionGCCandidate) (map[string]bool, error) {
				t.Fatal("source called during backoff")
				return nil, nil
			})
			if err != nil || len(deleted) != 0 {
				t.Fatalf("deleted=%v err=%v", deleted, err)
			}
			if mode == "below" || mode == "six-hours" {
				if db.gcDeleted != 63 || !db.gcMaintenanceAt.Equal(before) {
					t.Fatal("maintenance ran below thresholds")
				}
			} else if db.gcDeleted != 0 || !db.gcMaintenanceAt.Equal(now) {
				t.Fatal("maintenance trigger did not reset counters")
			}
		})
	}
}

func TestSessionGCCandidateIdentityAndActivityOrdering(t *testing.T) {
	db, now := sessionGCFixture(t)
	old := now.Add(-2 * time.Hour)
	// Reverse lexical key order so activity must be the primary sort column.
	fixtures := []struct {
		key, scope, parent, harness string
		age                         time.Duration
		parentless                  bool
	}{
		{"z-standalone", "lead", "", "codex", -time.Second, true},
		{"m-child-lead", "lead", "retained-parent", "claude", 0, false},
		{"a-worker", "worker", "", "pi", time.Second, false},
	}
	for _, f := range fixtures {
		mustClaimSessionDBKey(t, db, f.key, sessionKeyRecord{Root: "/work", Scope: f.scope, Parent: f.parent, Harness: f.harness}, "", old.Add(f.age))
	}
	calls := 0
	deleted, err := db.pruneSessionRows(context.Background(), nil, now, time.Hour, func(_ context.Context, rows []wsdashboard.SessionGCCandidate) (map[string]bool, error) {
		calls++
		if len(rows) != len(fixtures) {
			t.Fatalf("candidates=%+v", rows)
		}
		for i, row := range rows {
			f := fixtures[i]
			if row.ReplyID != wsmailbox.ReplyID(f.key) || row.Harness != f.harness || row.ParentlessLead != f.parentless {
				t.Fatalf("candidate %d = %+v; want key=%s harness=%s parentless=%v", i, row, f.key, f.harness, f.parentless)
			}
		}
		return nil, nil
	})
	if err != nil || len(deleted) != 0 || calls != 1 {
		t.Fatalf("deleted=%v calls=%d err=%v", deleted, calls, err)
	}
}

func TestSessionGCMaintenanceReclaimsBatch(t *testing.T) {
	db, now := sessionGCFixture(t)
	sessionGCExec(t, db, "CREATE TABLE gc_payload (payload BLOB)")
	sessionGCExec(t, db, "WITH RECURSIVE n(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x < 512) INSERT INTO gc_payload SELECT zeroblob(8192) FROM n")
	sessionGCExec(t, db, "DELETE FROM gc_payload")
	freelist := func() int {
		t.Helper()
		var n int
		if err := db.db.QueryRow("PRAGMA freelist_count").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := freelist()
	if before < 256 {
		t.Fatalf("insufficient freelist: %d", before)
	}
	db.gcRetryAt = now.Add(time.Hour)
	db.gcDeleted = sessionGCMaintenanceDeletes
	if _, err := db.pruneSessionRows(context.Background(), nil, now, time.Hour, sessionGCApprove); err != nil {
		t.Fatal(err)
	}
	if after := freelist(); before-after != 128 {
		t.Fatalf("reclaimed %d pages, want 128 (before=%d after=%d)", before-after, before, after)
	}
	if !db.gcMaintenanceAt.Equal(now) || db.gcDeleted != 0 {
		t.Fatal("successful maintenance retained debt")
	}
	var busy, log, checkpointed int
	if err := db.db.QueryRow("PRAGMA wal_checkpoint(PASSIVE)").Scan(&busy, &log, &checkpointed); err != nil {
		t.Fatal(err)
	}
	if busy != 0 || log != 0 || checkpointed != 0 {
		t.Fatalf("WAL not truncated: %d %d %d", busy, log, checkpointed)
	}
}

func TestSessionGCMaintenanceFailureRetainsDebt(t *testing.T) {
	db, now := sessionGCFixture(t)
	db.gcRetryAt = now.Add(time.Hour)
	db.gcMaintenanceAt = now.Add(-time.Hour)
	db.gcDeleted = sessionGCMaintenanceDeletes
	before := db.gcMaintenanceAt
	if err := db.db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pruneSessionRows(context.Background(), nil, now, time.Hour, sessionGCApprove); err == nil {
		t.Fatal("closed database maintenance succeeded")
	}
	if !db.gcMaintenanceAt.Equal(before) || db.gcDeleted != sessionGCMaintenanceDeletes {
		t.Fatal("failed maintenance cleared debt")
	}
}
