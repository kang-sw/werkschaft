package mcp

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wssqlite"
)

// prepareV1Columns are the version-1 session columns before board_sidecar.
const prepareV1Columns = `key TEXT PRIMARY KEY, reply_id TEXT NOT NULL,
	parent TEXT NOT NULL DEFAULT '', policy_parent TEXT NOT NULL DEFAULT '',
	scope TEXT NOT NULL DEFAULT '', root TEXT NOT NULL DEFAULT '',
	last_touched_at INTEGER NOT NULL, identity BLOB NOT NULL,
	agenda BLOB, todos BLOB, whiteboard BLOB, sublead BLOB, playbook BLOB, board_explorer BLOB`

func rawSessionDB(t *testing.T, d sessionDirs) *sql.DB {
	t.Helper()
	if err := os.MkdirAll(d.cacheRoot(), 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", wssqlite.FileURI(filepath.Join(d.cacheRoot(), sessionDBName)))
	if err != nil {
		t.Fatal(err)
	}
	raw.SetMaxOpenConns(1)
	return raw
}

func mustExecPrepare(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func newPrepareLedgerStore(t *testing.T) (*sessionStore, string) {
	t.Helper()
	cacheRoot, _ := lineageCacheHome(t)
	store := newSessionStore()
	store.records = boundLineageRecords(t, cacheRoot)
	key, err := store.mint(t.TempDir(), roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	return store, key
}

// fillPrepareLedger stores one entry in every clearable ledger field.
func fillPrepareLedger(t *testing.T, s *sessionStore, key string) PrepareLedger {
	t.Helper()
	ledger, err := s.updatePrepareLedger(key, func(l *PrepareLedger) error {
		l.UnlockedTools = []string{"agent.spawn"}
		l.DeliveredSections["rule"] = "h1"
		l.DeliveredSchemas["agent.spawn"] = "h2"
		l.DeliveredNotes["repo:note"] = "h3"
		l.PendingRuleIDs = []string{"later"}
		l.PendingTools = []string{"git.log"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return ledger
}

func mustPrepareLedger(t *testing.T, s *sessionStore, key string) PrepareLedger {
	t.Helper()
	ledger, _, err := s.loadPrepareLedger(key)
	if err != nil {
		t.Fatal(err)
	}
	return ledger
}

func assertPrepareLedgerCleared(t *testing.T, l PrepareLedger, epoch int64) {
	t.Helper()
	if l.Epoch != epoch || len(l.UnlockedTools)+len(l.DeliveredSections)+len(l.DeliveredSchemas)+len(l.DeliveredNotes)+len(l.PendingRuleIDs)+len(l.PendingTools) != 0 {
		t.Fatalf("ledger = %+v, want empty at epoch %d", l, epoch)
	}
}

func assertPrepareLedgerKept(t *testing.T, l, want PrepareLedger) {
	t.Helper()
	if got, want := mustMarshalJSON(t, l), mustMarshalJSON(t, want); string(got) != string(want) {
		t.Fatalf("ledger changed:\n got %s\nwant %s", got, want)
	}
}

func TestSessionDBPrepareStateForwardUpgrade(t *testing.T) {
	for _, tc := range []struct {
		name, extra string
		columns     int
	}{
		{"pre_board_sidecar", "", 14},
		{"board_sidecar_only", ", board_sidecar BLOB", 15},
	} {
		for _, exclusive := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/exclusive=%t", tc.name, exclusive), func(t *testing.T) {
				cacheRoot, d := lineageCacheHome(t)
				raw := rawSessionDB(t, d)
				mustExecPrepare(t, raw, `CREATE TABLE session_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL) WITHOUT ROWID`)
				mustExecPrepare(t, raw, `CREATE TABLE sessions (`+prepareV1Columns+tc.extra+`)`)
				mustExecPrepare(t, raw, `INSERT INTO session_meta (key, value) VALUES ('schema_version', '1'), ('import_cursor', ''), ('import_complete', '1')`)
				identity := mustMarshalJSON(t, sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Root: cacheRoot, Scope: string(roleLead)})
				mustExecPrepare(t, raw, `INSERT INTO sessions (key, reply_id, scope, root, last_touched_at, identity) VALUES ('old-key', ?, ?, ?, 7, ?)`,
					wsmailbox.ReplyID("old-key"), string(roleLead), cacheRoot, []byte(identity))
				if got := len(sessionDBTableColumns(t, raw, "sessions")); got != tc.columns {
					t.Fatalf("fixture has %d columns, want %d", got, tc.columns)
				}
				if err := raw.Close(); err != nil {
					t.Fatal(err)
				}

				db := openTestSessionDB(t, d, exclusive)
				cols := sessionDBTableColumns(t, db.db, "sessions")
				if len(cols) != 16 || cols[14] != "board_sidecar" || cols[15] != "prepare_state" {
					t.Fatalf("columns = %v", cols)
				}
				if got := sessionDBMetaValue(t, db.db, sessionMetaSchemaVersion); got != "1" || sessionDBSchemaVersion != 1 {
					t.Fatalf("schema version = %q, constant %d; want 1", got, sessionDBSchemaVersion)
				}
				store := newSessionStoreWithRecords(t, db, d)
				if _, found, err := store.loadPrepareLedger("old-key"); found || err != nil {
					t.Fatalf("upgraded ledger found=%v err=%v", found, err)
				}
				if l, reset, err := store.resetPrepareLedger("old-key", "", false); err != nil || !reset || l.Epoch != 1 {
					t.Fatalf("first reset = %+v, %v, %v", l, reset, err)
				}
			})
		}
	}
}

// A current database must open while another process holds the write lock.
func TestSessionDBPrepareStateOpenTakesNoWriteLock(t *testing.T) {
	_, d := lineageCacheHome(t)
	if err := openTestSessionDB(t, d, false).close(); err != nil {
		t.Fatal(err)
	}
	raw := rawSessionDB(t, d)
	defer raw.Close()
	mustExecPrepare(t, raw, `BEGIN IMMEDIATE`)
	defer raw.Exec(`ROLLBACK`)

	db := openTestSessionDB(t, d, false)
	if got := len(sessionDBTableColumns(t, db.db, "sessions")); got != 16 {
		t.Fatalf("columns = %d, want 16", got)
	}
	// Control: the held lock does refuse a writer.
	if _, err := db.db.Exec(`PRAGMA busy_timeout=0`); err != nil {
		t.Fatal(err)
	}
	if tx, err := db.db.BeginTx(context.Background(), nil); err == nil {
		_ = tx.Rollback()
		t.Fatal("competing write lock was not held")
	}
}

func TestPrepareLedgerColumnAbsent(t *testing.T) {
	_, d := lineageCacheHome(t)
	db := openTestSessionDB(t, d, false)
	store := newSessionStoreWithRecords(t, db, d)
	key, err := store.mint(t.TempDir(), roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	mustExecPrepare(t, db.db, `ALTER TABLE sessions DROP COLUMN prepare_state`)
	if l, found, err := store.loadPrepareLedger(key); err != nil || found || l.Epoch != 0 {
		t.Fatalf("load without column = %+v, %v, %v", l, found, err)
	}
}

// v0562Classify is classifySessionSchema and hasSessionSidecarColumn as
// v0.56.2 shipped them (session_db_open.go), reduced to one verdict.
func v0562Classify(db *sql.DB) error {
	objects := map[string]string{}
	rows, err := db.Query(`SELECT type, name FROM sqlite_master WHERE type IN ('table', 'view') AND name NOT LIKE 'sqlite!_%' ESCAPE '!'`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var typ, name string
		if err := rows.Scan(&typ, &name); err != nil {
			return errors.Join(err, rows.Close())
		}
		objects[name] = typ
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if objects["session_meta"] != "table" || objects["sessions"] != "table" {
		return fmt.Errorf("unexpected objects %v", objects)
	}
	var raw string
	if err := db.QueryRow(`SELECT value FROM session_meta WHERE key = ?`, "schema_version").Scan(&raw); err != nil {
		return err
	}
	if version, err := strconv.Atoi(raw); err != nil || version != 1 {
		return fmt.Errorf("schema_version %q is not 1: %v", raw, err)
	}
	rows, err = db.Query(`PRAGMA table_info(sessions)`)
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return errors.Join(err, rows.Close())
		}
		found = found || name == "board_sidecar"
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	if !found {
		return errors.New("board_sidecar missing: v0.56.2 would ALTER the table")
	}
	return nil
}

// The statements are frozen from v0.56.2 session_db_{import,keys,parts}.go.
func TestSessionDBPrepareStateV0562WriterKeepsLedger(t *testing.T) {
	_, d := lineageCacheHome(t)
	db := openTestSessionDB(t, d, false)
	store := newSessionStoreWithRecords(t, db, d)
	key, err := store.mint(t.TempDir(), roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	fillPrepareLedger(t, store, key)
	column := func(db *sql.DB, key string) []byte {
		t.Helper()
		var raw []byte
		if err := db.QueryRow(`SELECT prepare_state FROM sessions WHERE key = ?`, key).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	before := column(db.db, key)
	if len(before) == 0 {
		t.Fatal("fixture ledger is empty")
	}
	if err := db.close(); err != nil {
		t.Fatal(err)
	}

	old := rawSessionDB(t, d)
	defer old.Close()
	if err := v0562Classify(old); err != nil {
		t.Fatalf("v0.56.2 refuses the database: %v", err)
	}
	const insert15 = `
INSERT OR IGNORE INTO sessions (
    key, reply_id, parent, policy_parent, scope, root, last_touched_at,
    identity, agenda, todos, whiteboard, sublead, playbook, board_explorer, board_sidecar
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
`
	identity := []byte(`{"schema_version":2,"root":"/w","scope":"lead"}`)
	for _, k := range []string{"old-writer-key", key} { // the second is ignored
		mustExecPrepare(t, old, insert15, k, wsmailbox.ReplyID(k), "", "", "lead", "/w", int64(5), identity, nil, nil, nil, nil, nil, nil, nil)
	}
	mustExecPrepare(t, old, `
INSERT OR IGNORE INTO sessions (
    key, reply_id, parent, policy_parent, scope, root, last_touched_at, identity
) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
`, "old-claimed-key", "r", "", "", "lead", "/w", int64(5), identity)
	mustExecPrepare(t, old, "UPDATE sessions SET identity = ?, parent = ?, scope = ?, root = ?, agenda = ?, todos = ?, whiteboard = NULL, last_touched_at = ? WHERE key = ?",
		identity, "", "lead", "/w", []byte(`{"a":1}`), []byte(`[]`), int64(9), key)
	for _, col := range []string{"policy_parent", "sublead", "playbook", "board_explorer", "board_sidecar"} {
		mustExecPrepare(t, old, "UPDATE sessions SET "+col+" = ? WHERE key = ?", "", key)
	}
	var gotIdentity, agenda, todos, board []byte
	if err := old.QueryRow("SELECT identity, agenda, todos, whiteboard FROM sessions WHERE key = ?", key).Scan(&gotIdentity, &agenda, &todos, &board); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotIdentity, identity) || string(agenda) != `{"a":1}` {
		t.Fatalf("v0.56.2 read identity=%s agenda=%s", gotIdentity, agenda)
	}
	if after := column(old, key); !bytes.Equal(before, after) {
		t.Fatalf("v0.56.2 writer changed prepare_state:\n%s\n%s", before, after)
	}
	for _, k := range []string{"old-writer-key", "old-claimed-key"} {
		if raw := column(old, k); raw != nil {
			t.Fatalf("v0.56.2 insert of %s stored prepare_state %s", k, raw)
		}
	}
}

func TestPrepareLedgerCurrentWritersKeepColumn(t *testing.T) {
	store, key := newPrepareLedgerStore(t)
	want := fillPrepareLedger(t, store, key)
	if err := store.setAgenda(key, "plan", json.RawMessage(`"x"`)); err != nil {
		t.Fatal(err)
	}
	if err := store.mutateRecord(key, partKey, func(rec *sessionRecord) error { rec.HarnessCwd = "/elsewhere"; return nil }); err != nil {
		t.Fatal(err)
	}
	assertPrepareLedgerKept(t, mustPrepareLedger(t, store, key), want)
}

func TestPrepareLedgerStore(t *testing.T) {
	store, key := newPrepareLedgerStore(t)
	at := time.Date(2026, 12, 27, 3, 4, 5, 0, time.FixedZone("KST", 9*3600))
	store.now = func() time.Time { return at }
	if _, found, err := store.loadPrepareLedger(key); found || err != nil {
		t.Fatalf("fresh ledger found=%v err=%v", found, err)
	}
	if _, _, err := store.loadPrepareLedger("absent-key"); !errors.Is(err, errSessionNotFound) {
		t.Fatalf("missing session load err = %v", err)
	}
	if _, _, err := store.resetPrepareLedger("absent-key", "", false); !errors.Is(err, errSessionNotFound) {
		t.Fatalf("missing session reset err = %v", err)
	}
	filled := fillPrepareLedger(t, store, key)
	if filled.UpdatedAt != "2026-12-26T18:04:05Z" {
		t.Fatalf("UpdatedAt = %q", filled.UpdatedAt)
	}
	boom := errors.New("boom")
	if _, err := store.updatePrepareLedger(key, func(l *PrepareLedger) error { l.Epoch = 99; return boom }); !errors.Is(err, boom) {
		t.Fatalf("update err = %v", err)
	}
	assertPrepareLedgerKept(t, mustPrepareLedger(t, store, key), filled)

	// force_redeliver drops delivery state only.
	forced, err := store.updatePrepareLedger(key, func(l *PrepareLedger) error { l.ClearDelivered(); return nil })
	if err != nil || forced.Epoch != filled.Epoch || len(forced.UnlockedTools) != 1 ||
		len(forced.DeliveredSections)+len(forced.DeliveredSchemas)+len(forced.DeliveredNotes) != 0 ||
		!slices.Equal(forced.PendingRuleIDs, filled.PendingRuleIDs) || !slices.Equal(forced.PendingTools, filled.PendingTools) {
		t.Fatalf("ClearDelivered = %+v, %v", forced, err)
	}

	for i, step := range []struct {
		token string
		reset bool
		epoch int64
	}{{"a", true, 1}, {"a", false, 1}, {"b", true, 2}, {"", true, 3}, {"", true, 4}} {
		want := fillPrepareLedger(t, store, key)
		got, reset, err := store.resetPrepareLedger(key, step.token, false)
		if err != nil || reset != step.reset || got.Epoch != step.epoch || got.LastResetToken != step.token {
			t.Fatalf("reset %d = %+v, %v, %v", i, got, reset, err)
		}
		stored := mustPrepareLedger(t, store, key)
		if step.reset {
			assertPrepareLedgerCleared(t, stored, step.epoch)
		} else {
			assertPrepareLedgerKept(t, stored, want)
		}
	}

	sessionTestExec(t, store, key, `UPDATE sessions SET prepare_state = ? WHERE key = ?`, []byte(`{bad`), key)
	if _, _, err := store.loadPrepareLedger(key); err == nil {
		t.Fatal("malformed ledger loaded")
	}
	if l, reset, err := store.resetPrepareLedger(key, "c", false); err != nil || !reset || l.Epoch != 1 {
		t.Fatalf("reset of malformed ledger = %+v, %v, %v", l, reset, err)
	}
}

func TestPrepareLedgerConcurrentReadModifyWrite(t *testing.T) {
	cacheRoot, _ := lineageCacheHome(t)
	shared := newSessionStore()
	key, err := shared.mint(cacheRoot, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	const workers, rounds = 6, 8
	var wg sync.WaitGroup
	errs := make(chan error, 2*workers*rounds)
	run := func(fn func(i int) error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range rounds {
				if err := fn(i); err != nil {
					errs <- err
				}
			}
		}()
	}
	for w := range workers {
		run(func(i int) error {
			// A store per call stands for a separate process.
			_, err := newSessionStore().updatePrepareLedger(key, func(l *PrepareLedger) error {
				l.DeliveredSections[fmt.Sprintf("%d-%d", w, i)] = "h"
				return nil
			})
			return err
		})
	}
	wg.Wait()
	if got := len(mustPrepareLedger(t, shared, key).DeliveredSections); got != workers*rounds {
		t.Fatalf("delivered sections = %d, want %d", got, workers*rounds)
	}
	for w := range workers {
		run(func(i int) error {
			_, _, err := shared.resetPrepareLedger(key, "", false)
			return err
		})
		run(func(i int) error {
			_, err := shared.updatePrepareLedger(key, func(l *PrepareLedger) error {
				l.DeliveredSchemas[fmt.Sprint(w, i)] = "h"
				return nil
			})
			return err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if got := mustPrepareLedger(t, shared, key).Epoch; got != workers*rounds {
		t.Fatalf("epoch = %d, want %d", got, workers*rounds)
	}
}

func TestRenderHostedRestoreResetsPrepareLedger(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()
	initGit(t, root)
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test"})
	t.Cleanup(s.Close)
	t.Cleanup(func() { drainMCPBackground(t) })
	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	render := func(cause, token string) {
		t.Helper()
		if _, err := RenderHostedRestoreBundle(os.Environ(), root, HostedRender{Harness: "claude", CompactionRestoreToken: token}, key, cause, nil); err != nil {
			t.Fatal(err)
		}
	}
	filled := fillPrepareLedger(t, s.sessions, key)
	render("restart", "")
	render("restart", "handoff-1")
	assertPrepareLedgerKept(t, mustPrepareLedger(t, s.sessions, key), filled)
	render("compaction", "handoff-1")
	assertPrepareLedgerCleared(t, mustPrepareLedger(t, s.sessions, key), 1)
	filled = fillPrepareLedger(t, s.sessions, key)
	render("compaction", "handoff-1")
	assertPrepareLedgerKept(t, mustPrepareLedger(t, s.sessions, key), filled)
	render("compaction", "handoff-2")
	assertPrepareLedgerCleared(t, mustPrepareLedger(t, s.sessions, key), 2)

	// A failed reset is logged and does not fail the bundle.
	sessionTestExec(t, s.sessions, key, `CREATE TRIGGER refuse BEFORE UPDATE OF prepare_state ON sessions BEGIN SELECT RAISE(ABORT, 'refused'); END`)
	var log bytes.Buffer
	if _, err := RenderHostedRestoreBundle(os.Environ(), root, HostedRender{Harness: "claude", Log: &log}, key, "compaction", nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "reset prepare ledger") {
		t.Fatalf("log = %q", log.String())
	}
}

func TestCompactResetsTargetPrepareLedger(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()
	runner := &compactAgendaTestRunner{}
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Agents: runner})
	t.Cleanup(s.Close)
	caller, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	child, err := s.sessions.mint(root, roleDelegate, caller)
	if err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		name, target string
		result       wsagent.CompactResult
		reset        string
	}{
		{"self", "", wsagent.CompactResult{Status: "queued"}, caller},
		{"self by key", caller, wsagent.CompactResult{Status: "pending"}, caller},
		{"child address", "id:child", wsagent.CompactResult{Status: "queued", TargetSessionKey: child}, child},
		{"child key", child, wsagent.CompactResult{Status: "queued"}, child},
		{"unresolved address", "id:child", wsagent.CompactResult{Status: "queued"}, ""},
		{"refused", "", wsagent.CompactResult{Status: "unsupported"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := map[string]PrepareLedger{caller: fillPrepareLedger(t, s.sessions, caller), child: fillPrepareLedger(t, s.sessions, child)}
			var notified []string
			s.onPrepareReset = func(key string, epoch int64) { notified = append(notified, fmt.Sprintf("%s@%d", key, epoch)) }
			runner.result = tc.result
			args := map[string]any{"format": "json"}
			if tc.target != "" {
				args["target"] = tc.target
			}
			resp := keyedCall(t, s, 100+i, caller, "compact", args)
			if toolIsError(t, resp) {
				t.Fatal(resp)
			}
			if strings.Contains(resp, child) || strings.Contains(strings.ToLower(resp), "targetsessionkey") || strings.Contains(resp, "target_session_key") {
				t.Fatalf("compact reply exposes the target key: %s", resp)
			}
			for key, was := range before {
				got := mustPrepareLedger(t, s.sessions, key)
				if key == tc.reset {
					assertPrepareLedgerCleared(t, got, was.Epoch+1)
				} else {
					assertPrepareLedgerKept(t, got, was)
				}
			}
			var want []string
			if tc.reset != "" {
				want = []string{fmt.Sprintf("%s@%d", tc.reset, before[tc.reset].Epoch+1)}
			}
			if fmt.Sprint(notified) != fmt.Sprint(want) {
				t.Fatalf("onPrepareReset calls = %v, want %v", notified, want)
			}
		})
	}
}

func TestWorkflowManualReviveResetsPrepareLedger(t *testing.T) {
	setupMailboxTestEnv(t)
	t.Setenv(envHostedSession, "")
	t.Setenv(envHostedSessionKey, "")
	root := t.TempDir()
	initGit(t, root)
	s := NewServer(root, "test")
	t.Cleanup(s.Close)
	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	for i, tool := range []string{"workflow_manual", "workflow_state"} {
		was := fillPrepareLedger(t, s.sessions, key)
		if resp := keyedCall(t, s, 10+i, key, tool, nil); toolIsError(t, resp) {
			t.Fatal(resp)
		}
		assertPrepareLedgerCleared(t, mustPrepareLedger(t, s.sessions, key), was.Epoch+1)
	}

	var resets int
	s.onPrepareReset = func(string, int64) { resets++ }
	for i, args := range []map[string]any{{}, {"root": root}} {
		if resp := keyedCall(t, s, 20+i, freshBootstrapKey, "workflow_manual", args); toolIsError(t, resp) {
			t.Fatal(resp)
		}
	}
	for i, tool := range []string{"workflow_manual", "workflow_state"} {
		keyedCall(t, s, 30+i, "never-minted-key", tool, nil)
	}
	if resets != 0 {
		t.Fatalf("fresh bootstrap or unknown key reset %d ledgers", resets)
	}
	var stored int
	d, err := s.sessions.dirs()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.sessions.withSessionDB(d, func(db *sessionDB) error {
		return db.db.QueryRow(`SELECT count(*) FROM sessions WHERE prepare_state IS NOT NULL`).Scan(&stored)
	}); err != nil || stored != 1 {
		t.Fatalf("sessions with a ledger = %d, %v; want only the revived one", stored, err)
	}

	was := fillPrepareLedger(t, s.sessions, key)
	hostedSessionEnv(t, key)
	hosted := NewServer(root, "test")
	t.Cleanup(hosted.Close)
	for i, tool := range []string{"workflow_manual", "workflow_state"} {
		if resp := keyedCall(t, hosted, 40+i, key, tool, nil); toolIsError(t, resp) {
			t.Fatal(resp)
		}
	}
	assertPrepareLedgerKept(t, mustPrepareLedger(t, s.sessions, key), was)
}
