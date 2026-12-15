package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

func TestSessionGCBoundRetentionAndRevival(t *testing.T) {
	cache, records, store, _, clock := boundSessionFixture(t)
	now := *clock
	old := now.Add(-181 * 24 * time.Hour)
	db := records.sessionDB
	keys := map[string]bool{"archived-lead": true, "recent-deleted": true, "expired-cli": false, "expired-worker": false, "orphan-data": false}
	for key := range keys {
		if key == "orphan-data" {
			continue
		}
		scope := string(roleDelegate)
		if key == "archived-lead" || key == "recent-deleted" || key == "expired-cli" {
			scope = "lead"
		}
		at := old
		if key == "recent-deleted" {
			at = now.Add(-24 * time.Hour)
		}
		mustClaimSessionDBKey(t, db, key, sessionKeyRecord{Root: cache, Scope: scope, Harness: "codex"}, "", at)
	}
	if err := store.mutateRecordParts("archived-lead", partKey|partAgenda|partTodos, partKey|partAgenda|partTodos, func(r *sessionRecord) error {
		r.Agenda = map[string]json.RawMessage{"resume": json.RawMessage(`{"step":7}`)}
		r.Todos = []todoItem{{Key: "resume", Title: "Continue work", Status: todoWip}}
		r.Overrides = map[string]string{"review_phase": "lite"}
		r.Note = "keep this context"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	before, ok := store.readState("archived-lead", partKey|partAgenda|partTodos)
	if !ok {
		t.Fatal("missing seeded lead")
	}
	// Restore inactivity after setup writes and the snapshot read.
	sessionGCExec(t, db, "UPDATE sessions SET last_touched_at = ? WHERE key = ?", old.UnixNano(), "archived-lead")
	registry, state, _, _ := seedDoStatePruneFixture(t, cache, now, keys, nil)
	histories := map[string]string{}
	for key := range keys {
		dir := sideHistory(t, db, key, old)
		path := filepath.Join(dir, "retained-history")
		if err := os.WriteFile(path, []byte("durable mailbox history"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
		histories[key] = path
	}
	// Use the real mailbox store as well. This current entry does not assert
	// recovery of aged bodies from the independently rotating live ring.
	if _, err := appendMailboxHistory(cache, "archived-lead", []mailboxHistoryEntry{{Direction: mailboxHistoryRecv, Counterparty: "sender", Body: "resume message"}}); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	check := func(_ context.Context, cs []wsdashboard.SessionGCCandidate) (map[string]bool, error) {
		allowed := map[string]bool{}
		for _, c := range cs {
			seen[c.ReplyID] = true
			if c.ReplyID == wsmailbox.ReplyID("expired-cli") && !c.Missing && !c.ParentlessLead {
				t.Fatal("CLI candidate must be a parentless lead")
			}
			// Simulate the dashboard retaining a non-deleted archived lead.
			allowed[c.ReplyID] = c.ReplyID != wsmailbox.ReplyID("archived-lead")
		}
		return allowed, nil
	}
	if err := records.PruneSessions(context.Background(), now, 180*24*time.Hour, check, registry); err != nil {
		t.Fatal(err)
	}
	assertDoStateKeys(t, state, keys)
	for key, keep := range keys {
		sideExists(t, histories[key], keep)
		if keep {
			body, err := os.ReadFile(histories[key])
			if err != nil || string(body) != "durable mailbox history" {
				t.Fatalf("history %s: %q %v", key, body, err)
			}
		}
		if key != "orphan-data" && (sessionGCCount(t, db, key) == 1) != keep {
			t.Errorf("identity %s retention mismatch", key)
		}
	}
	if !seen[wsmailbox.ReplyID("archived-lead")] || seen[wsmailbox.ReplyID("recent-deleted")] {
		t.Fatalf("unexpected policy candidates: %v", seen)
	}
	// The hosted revival entrypoint must reuse the retained key and all its state.
	if err := (&AgentKeyStore{store: store}).EnsureLead(cache, "archived-lead"); err != nil {
		t.Fatal(err)
	}
	after, ok := store.readState("archived-lead", partKey|partAgenda|partTodos)
	if !ok || !reflect.DeepEqual(before.Agenda, after.Agenda) || !reflect.DeepEqual(before.Todos, after.Todos) || !reflect.DeepEqual(before.Overrides, after.Overrides) || before.Note != after.Note {
		t.Fatalf("revival lost state: %+v", after)
	}
	history, err := readMailboxHistory(cache, "archived-lead")
	if err != nil || len(history) != 1 || history[0].Body != "resume message" {
		t.Fatalf("current mailbox history: %+v %v", history, err)
	}
	body, err := os.ReadFile(histories["archived-lead"])
	if err != nil || string(body) != "durable mailbox history" {
		t.Fatalf("revival lost disk history: %q %v", body, err)
	}
	assertDoStateKeys(t, state, keys)
}

func TestSessionGCBoundFailClosed(t *testing.T) {
	for _, mode := range []string{"incomplete", "callback-error", "cancelled", "database-error"} {
		t.Run(mode, func(t *testing.T) {
			cache, records, _, _, clock := boundSessionFixture(t)
			now := *clock
			db := records.sessionDB
			sessionGCSeed(t, db, "expired-session", "", "", now.Add(-181*24*time.Hour))
			keys := map[string]bool{"expired-session": true, "orphan-data": true}
			registry, state, _, _ := seedDoStatePruneFixture(t, cache, now, keys, nil)
			paths := []string{}
			for key := range keys {
				paths = append(paths, sideHistory(t, db, key, now.Add(-181*24*time.Hour)))
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			failure := errors.New("dashboard unavailable")
			check := func(ctx context.Context, cs []wsdashboard.SessionGCCandidate) (map[string]bool, error) {
				calls++
				if mode == "callback-error" {
					return nil, failure
				}
				return sessionGCApprove(ctx, cs)
			}
			switch mode {
			case "incomplete":
				db.complete.Store(false)
			case "cancelled":
				cancel()
			case "database-error":
				sessionGCExec(t, db, "ALTER TABLE sessions RENAME TO unavailable_sessions")
			}
			err := records.PruneSessions(ctx, now, 180*24*time.Hour, check, registry)
			if mode == "incomplete" {
				db.complete.Store(true)
				if err != nil || calls != 0 {
					t.Fatalf("incomplete import: calls=%d err=%v", calls, err)
				}
			} else if err == nil {
				t.Fatal("failure was not returned")
			}
			if mode == "callback-error" && !errors.Is(err, failure) {
				t.Fatalf("callback error: %v", err)
			}
			if mode == "cancelled" && !errors.Is(err, context.Canceled) {
				t.Fatalf("cancellation: %v", err)
			}
			if mode == "database-error" {
				sessionGCExec(t, db, "ALTER TABLE unavailable_sessions RENAME TO sessions")
			}
			if sessionGCCount(t, db, "expired-session") != 1 {
				t.Fatal("failure deleted identity")
			}
			assertDoStateKeys(t, state, keys)
			for _, path := range paths {
				sideExists(t, path, true)
			}
		})
	}
}

func TestSessionGCBoundCustomRetention(t *testing.T) {
	_, records, _, _, clock := boundSessionFixture(t)
	now := *clock
	db := records.sessionDB
	sessionGCSeed(t, db, "custom-expired", "", "", now.Add(-8*24*time.Hour))
	sessionGCSeed(t, db, "custom-recent", "", "", now.Add(-6*24*time.Hour))
	if err := records.PruneSessions(context.Background(), now, 7*24*time.Hour, sessionGCApprove, nil); err != nil {
		t.Fatal(err)
	}
	if sessionGCCount(t, db, "custom-expired") != 0 || sessionGCCount(t, db, "custom-recent") != 1 {
		t.Fatal("custom retention ignored")
	}
}

func TestSessionGCSessionKeyAbsent(t *testing.T) {
	root, records, _, _, now := boundSessionFixture(t)
	ctx := context.Background()
	db := records.sessionDB
	key := "absence-probe"
	id := wsmailbox.ReplyID(key)
	if !records.SessionKeyAbsent(ctx, id) {
		t.Fatal("complete bound store did not confirm absence")
	}
	sessionGCSeed(t, db, key, "", "", *now)
	if records.SessionKeyAbsent(ctx, id) {
		t.Fatal("present row reported absent")
	}
	// Membership uses reply_id, rather than interpreting the ID as a key.
	sessionGCExec(t, db, "UPDATE sessions SET reply_id = ? WHERE key = ?", "alias", key)
	if records.SessionKeyAbsent(ctx, "alias") || !records.SessionKeyAbsent(ctx, id) {
		t.Fatal("reply ID index membership ignored")
	}
	sessionGCExec(t, db, "DELETE FROM sessions WHERE key = ?", key)
	if !records.SessionKeyAbsent(ctx, "alias") {
		t.Fatal("deleted row still reported present")
	}
	if err := records.Close(); err != nil {
		t.Fatal(err)
	}
	if records.SessionKeyAbsent(ctx, id) {
		t.Fatal("closed registry confirmed absence")
	}
	reopened := NewSessionRecordCaches()
	t.Cleanup(func() { _ = reopened.Close() })
	if err := reopened.BindSessions(root); err != nil {
		t.Fatal(err)
	}
	if !reopened.SessionKeyAbsent(ctx, "alias") {
		t.Fatal("reopened store did not confirm durable absence")
	}
}

func TestSessionGCSessionKeyAbsentFailClosed(t *testing.T) {
	for _, mode := range []string{"nil", "unbound", "nil-context", "cancelled", "invalid", "incomplete", "binding", "missing-db", "database-error", "closed-db"} {
		t.Run(mode, func(t *testing.T) {
			_, records, _, _, _ := boundSessionFixture(t)
			ctx := context.Background()
			id := "absent"
			switch mode {
			case "nil":
				records = nil
			case "unbound":
				records = NewSessionRecordCaches()
			case "nil-context":
				ctx = nil
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "invalid":
				id = "id:absent"
			case "incomplete":
				records.sessionDB.complete.Store(false)
				defer records.sessionDB.complete.Store(true)
			case "binding":
				records.bindCh = make(chan struct{})
				defer func() { records.bindCh = nil }()
			case "missing-db":
				db := records.sessionDB
				records.sessionDB = nil
				defer func() { records.sessionDB = db }()
			case "database-error":
				sessionGCExec(t, records.sessionDB, "ALTER TABLE sessions RENAME TO unavailable_sessions")
			case "closed-db":
				if err := records.sessionDB.db.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if records.SessionKeyAbsent(ctx, id) {
				t.Fatal("uncertain store confirmed absence")
			}
			if got := records.AbsentSessionKeys(ctx, []string{id}); got != nil {
				t.Fatalf("uncertain store confirmed batch absence: %v", got)
			}
		})
	}
}

func TestSessionGCAbsentSessionKeys(t *testing.T) {
	_, records, _, _, now := boundSessionFixture(t)
	ctx := context.Background()
	sessionGCSeed(t, records.sessionDB, "batch-present", "", "", *now)
	sessionGCExec(t, records.sessionDB, "UPDATE sessions SET reply_id = ? WHERE key = ?", "batchalias", "batch-present")
	ids := []string{"batchalias", wsmailbox.ReplyID("batch-present"), "missing", "missing"}
	want := map[string]bool{wsmailbox.ReplyID("batch-present"): true, "missing": true}
	if got := records.AbsentSessionKeys(ctx, ids); !reflect.DeepEqual(got, want) {
		t.Fatalf("mixed membership = %v, want %v", got, want)
	}
	page := make([]string, 64)
	for i := range page {
		page[i] = "missing"
	}
	if got := records.AbsentSessionKeys(ctx, page); !reflect.DeepEqual(got, map[string]bool{"missing": true}) {
		t.Fatalf("64-entry page = %v", got)
	}
	for _, invalid := range [][]string{nil, {}, append(page, "missing"), {"missing", "id:invalid"}} {
		if got := records.AbsentSessionKeys(ctx, invalid); got != nil {
			t.Fatalf("invalid page confirmed absence: %v", got)
		}
	}
	if err := records.Close(); err != nil {
		t.Fatal(err)
	}
	if got := records.AbsentSessionKeys(ctx, ids); got != nil {
		t.Fatalf("closed store = %v", got)
	}
}
