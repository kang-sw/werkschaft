package mcp

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wssqlite"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func newSessionDBTestDirs(t *testing.T) (string, sessionDirs) {
	t.Helper()
	root := wstestutil.CanonicalTempDir(t)
	return root, sessionDirs{
		sessions: filepath.Join(root, sessionsDirName),
		legacy:   filepath.Join(root, legacyKeysDirName),
	}
}

func openTestSessionDB(t *testing.T, d sessionDirs, exclusive bool) *sessionDB {
	t.Helper()
	db, err := openSessionDB(d, exclusive)
	if err != nil {
		t.Fatalf("openSessionDB(exclusive=%v): %v", exclusive, err)
	}
	wstestutil.CloseBeforeTempDir(t, db.close)
	return db
}

func sessionDBPragmaInt(t *testing.T, db *sql.DB, pragma string) int64 {
	t.Helper()
	var v int64
	if err := db.QueryRow("PRAGMA " + pragma).Scan(&v); err != nil {
		t.Fatalf("PRAGMA %s: %v", pragma, err)
	}
	return v
}

func sessionDBPragmaString(t *testing.T, db *sql.DB, pragma string) string {
	t.Helper()
	var v string
	if err := db.QueryRow("PRAGMA " + pragma).Scan(&v); err != nil {
		t.Fatalf("PRAGMA %s: %v", pragma, err)
	}
	return v
}

func sessionDBMetaValue(t *testing.T, db *sql.DB, key string) string {
	t.Helper()
	var v string
	if err := db.QueryRow(`SELECT value FROM session_meta WHERE key = ?`, key).Scan(&v); err != nil {
		t.Fatalf("session_meta[%q]: %v", key, err)
	}
	return v
}

func sessionDBObjects(t *testing.T, db *sql.DB, objType string) []string {
	t.Helper()
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = ? AND name NOT LIKE 'sqlite!_%' ESCAPE '!' ORDER BY name`, objType)
	if err != nil {
		t.Fatalf("query sqlite_master(%s): %v", objType, err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan sqlite_master(%s): %v", objType, err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows sqlite_master(%s): %v", objType, err)
	}
	return names
}

func sessionDBTableColumns(t *testing.T, db *sql.DB, table string) []string {
	t.Helper()
	rows, err := db.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		t.Fatalf("PRAGMA table_info(%s): %v", table, err)
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			t.Fatalf("scan table_info(%s): %v", table, err)
		}
		cols = append(cols, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows table_info(%s): %v", table, err)
	}
	return cols
}

func assertNoSessionDBSidecars(t *testing.T, dbPath string) {
	t.Helper()
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(dbPath + suffix); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("unexpected sidecar %s (stat err=%v)", filepath.Base(dbPath+suffix), err)
		}
	}
}

func TestSessionDBOpenFreshAndPragmas(t *testing.T) {
	t.Run("fresh_exclusive_without_legacy_dirs", func(t *testing.T) {
		root, d := newSessionDBTestDirs(t)
		dbPath := filepath.Join(root, sessionDBName)

		beforeIO := wsstate.FileIOCounters()
		db := openTestSessionDB(t, d, true)
		if got := recordIODelta(beforeIO, "read_dir"); got != 0 {
			t.Fatalf("openSessionDB read_dir delta = %d, want 0", got)
		}

		if !db.complete.Load() {
			t.Fatal("fresh install without legacy dirs should commit complete=true")
		}
		if db.identity == nil {
			t.Fatal("exclusive sessionDB should initialize identity cache")
		}
		if runtime.GOOS != "windows" {
			st, err := os.Stat(dbPath)
			if err != nil {
				t.Fatalf("stat sessions.db: %v", err)
			}
			if perm := st.Mode().Perm(); perm != 0o600 {
				t.Fatalf("sessions.db mode = %o, want 0600", perm)
			}
		}

		if got := sessionDBPragmaInt(t, db.db, "auto_vacuum"); got != 2 {
			t.Fatalf("auto_vacuum = %d, want 2 (INCREMENTAL)", got)
		}
		if got := sessionDBPragmaString(t, db.db, "journal_mode"); got != "wal" {
			t.Fatalf("journal_mode = %q, want wal", got)
		}
		if got := sessionDBPragmaString(t, db.db, "locking_mode"); got != "exclusive" {
			t.Fatalf("locking_mode = %q, want exclusive", got)
		}
		if got := sessionDBPragmaInt(t, db.db, "synchronous"); got != 1 {
			t.Fatalf("synchronous = %d, want 1 (NORMAL)", got)
		}
		if got := sessionDBPragmaInt(t, db.db, "journal_size_limit"); got != sessionDBJournalSizeLimit {
			t.Fatalf("journal_size_limit = %d, want %d", got, sessionDBJournalSizeLimit)
		}
		if got := sessionDBPragmaInt(t, db.db, "wal_autocheckpoint"); got <= 0 {
			t.Fatalf("wal_autocheckpoint = %d, want > 0", got)
		}
		if got := sessionDBPragmaInt(t, db.db, "busy_timeout"); got != sessionDBExclusiveBusyMS {
			t.Fatalf("busy_timeout = %d, want %d", got, sessionDBExclusiveBusyMS)
		}

		if got := sessionDBMetaValue(t, db.db, sessionMetaSchemaVersion); got != "1" {
			t.Fatalf("schema_version = %q, want 1", got)
		}
		if got := sessionDBMetaValue(t, db.db, sessionMetaImportCursor); got != "" {
			t.Fatalf("import_cursor = %q, want empty", got)
		}
		if got := sessionDBMetaValue(t, db.db, sessionMetaImportComplete); got != "1" {
			t.Fatalf("import_complete = %q, want 1", got)
		}

		wantTables := []string{"session_meta", "sessions"}
		if got := sessionDBObjects(t, db.db, "table"); fmt.Sprint(got) != fmt.Sprint(wantTables) {
			t.Fatalf("tables = %v, want %v", got, wantTables)
		}
		wantIndexes := []string{
			"sessions_activity",
			"sessions_parent",
			"sessions_policy",
			"sessions_reply",
			"sessions_root",
			"sessions_scope",
		}
		if got := sessionDBObjects(t, db.db, "index"); fmt.Sprint(got) != fmt.Sprint(wantIndexes) {
			t.Fatalf("indexes = %v, want %v", got, wantIndexes)
		}
		wantCols := []string{
			"key", "reply_id", "parent", "policy_parent", "scope", "root",
			"last_touched_at", "identity", "agenda", "todos", "whiteboard",
			"sublead", "playbook", "board_explorer", "board_sidecar", "prepare_state",
		}
		if got := sessionDBTableColumns(t, db.db, "sessions"); fmt.Sprint(got) != fmt.Sprint(wantCols) {
			t.Fatalf("sessions columns = %v, want %v", got, wantCols)
		}

		// Verify text '' defaults and nullable BLOB columns.
		if _, err := db.db.Exec(
			`INSERT INTO sessions (key, reply_id, last_touched_at, identity) VALUES (?, ?, ?, ?)`,
			"k-defaults", "r-defaults", int64(12345), []byte(`{"schema_version":2}`),
		); err != nil {
			t.Fatalf("insert minimal row: %v", err)
		}
		var parent, policyParent, scope, sRoot string
		var agenda, todos, whiteboard, sublead, playbook, explorer, sidecar, prepare sql.NullString
		if err := db.db.QueryRow(
			`SELECT parent, policy_parent, scope, root, agenda, todos, whiteboard, sublead, playbook, board_explorer, board_sidecar, prepare_state FROM sessions WHERE key = ?`,
			"k-defaults",
		).Scan(&parent, &policyParent, &scope, &sRoot, &agenda, &todos, &whiteboard, &sublead, &playbook, &explorer, &sidecar, &prepare); err != nil {
			t.Fatalf("scan minimal row: %v", err)
		}
		if parent != "" || policyParent != "" || scope != "" || sRoot != "" {
			t.Fatalf("text defaults = (%q,%q,%q,%q), want all empty", parent, policyParent, scope, sRoot)
		}
		for name, v := range map[string]sql.NullString{
			"agenda": agenda, "todos": todos, "whiteboard": whiteboard,
			"sublead": sublead, "playbook": playbook, "board_explorer": explorer, "board_sidecar": sidecar,
			"prepare_state": prepare,
		} {
			if v.Valid {
				t.Fatalf("column %s = %q, want SQL NULL", name, v.String)
			}
		}
	})

	t.Run("fresh_unbound_with_legacy_dir_never_scans_on_open", func(t *testing.T) {
		_, d := newSessionDBTestDirs(t)
		if err := os.MkdirAll(filepath.Join(d.sessions, "alpha-key"), 0o755); err != nil {
			t.Fatalf("mkdir legacy split dir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(d.sessions, "alpha-key", "key.json"), []byte(`{"schema_version":2,"root":"/w","scope":"lead"}`), 0o600); err != nil {
			t.Fatalf("write legacy key.json: %v", err)
		}

		beforeIO := wsstate.FileIOCounters()
		db := openTestSessionDB(t, d, false)
		if got := recordIODelta(beforeIO, "read_dir"); got != 0 {
			t.Fatalf("openSessionDB read_dir delta = %d, want 0", got)
		}
		if got := recordIODelta(beforeIO, "read_file"); got != 0 {
			t.Fatalf("openSessionDB read_file delta = %d, want 0", got)
		}

		if db.complete.Load() {
			t.Fatal("fresh DB with legacy dir present should start with complete=false")
		}
		if db.identity != nil {
			t.Fatal("unbound sessionDB should not allocate identity cache")
		}
		if got := sessionDBMetaValue(t, db.db, sessionMetaImportComplete); got != "0" {
			t.Fatalf("import_complete = %q, want 0", got)
		}
		if got := sessionDBPragmaString(t, db.db, "locking_mode"); got != "normal" {
			t.Fatalf("unbound locking_mode = %q, want normal", got)
		}
		if got := sessionDBPragmaInt(t, db.db, "wal_autocheckpoint"); got == 0 {
			t.Fatalf("unbound wal_autocheckpoint = %d, want non-zero", got)
		}
		if got := sessionDBPragmaInt(t, db.db, "busy_timeout"); got != sessionDBUnboundBusyMS {
			t.Fatalf("unbound busy_timeout = %d, want %d", got, sessionDBUnboundBusyMS)
		}
	})

	t.Run("empty_dirs_rejected", func(t *testing.T) {
		if db, err := openSessionDB(sessionDirs{}, false); err == nil {
			_ = db.close()
			t.Fatal("expected error for empty sessionDirs")
		}
	})
}

func TestSessionDBOpenExistingWALReopened(t *testing.T) {
	t.Run("without_prior_daemon_writes", func(t *testing.T) {
		_, d := newSessionDBTestDirs(t)
		if err := os.MkdirAll(d.legacy, 0o755); err != nil {
			t.Fatalf("mkdir legacy: %v", err)
		}
		first, err := openSessionDB(d, false)
		if err != nil {
			t.Fatalf("initial open: %v", err)
		}
		if err := first.close(); err != nil {
			t.Fatalf("initial close: %v", err)
		}

		reopenedExcl := openTestSessionDB(t, d, true)
		if reopenedExcl.complete.Load() {
			t.Fatal("reopened incomplete DB should keep complete=false")
		}
		if got := sessionDBPragmaString(t, reopenedExcl.db, "journal_mode"); got != "wal" {
			t.Fatalf("journal_mode = %q, want wal", got)
		}
		if got := sessionDBPragmaString(t, reopenedExcl.db, "locking_mode"); got != "exclusive" {
			t.Fatalf("locking_mode = %q, want exclusive", got)
		}
		if got := sessionDBPragmaInt(t, reopenedExcl.db, "auto_vacuum"); got != 2 {
			t.Fatalf("auto_vacuum = %d, want 2", got)
		}
		if err := reopenedExcl.close(); err != nil {
			t.Fatalf("close reopenedExcl: %v", err)
		}

		reopenedUnbound := openTestSessionDB(t, d, false)
		if got := sessionDBPragmaString(t, reopenedUnbound.db, "locking_mode"); got != "normal" {
			t.Fatalf("unbound locking_mode = %q, want normal", got)
		}
	})

	t.Run("with_prior_daemon_style_writes", func(t *testing.T) {
		root, d := newSessionDBTestDirs(t)
		dbPath := filepath.Join(root, sessionDBName)

		first, err := openSessionDB(d, true)
		if err != nil {
			t.Fatalf("open exclusive: %v", err)
		}
		if _, err := first.db.Exec(
			`INSERT INTO sessions (key, reply_id, scope, root, last_touched_at, identity, agenda) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			"daemon-key", "r-daemon", "lead", "/repo", int64(999), []byte(`{"schema_version":2,"root":"/repo","scope":"lead"}`), []byte(`{"mode":"plan"}`),
		); err != nil {
			_ = first.close()
			t.Fatalf("insert daemon row: %v", err)
		}
		if err := first.close(); err != nil {
			t.Fatalf("close exclusive: %v", err)
		}

		// Write additional WAL frames via a non-checkpointing external connection
		// so reopen exercises an existing WAL DB with prior writes.
		raw, err := sql.Open("sqlite", wssqlite.FileURI(dbPath)+"?_txlock=immediate")
		if err != nil {
			t.Fatalf("sql.Open raw: %v", err)
		}
		raw.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = raw.Close() })
		if _, err := raw.Exec(`PRAGMA wal_autocheckpoint=0`); err != nil {
			t.Fatalf("raw pragma: %v", err)
		}
		if _, err := raw.Exec(
			`INSERT INTO sessions (key, reply_id, scope, root, last_touched_at, identity) VALUES (?, ?, ?, ?, ?, ?)`,
			"wal-frame-key", "r-wal", "leaf", "/repo", int64(1001), []byte(`{"schema_version":2,"root":"/repo","scope":"leaf"}`),
		); err != nil {
			t.Fatalf("raw insert: %v", err)
		}
		if err := raw.Close(); err != nil {
			t.Fatalf("close raw: %v", err)
		}

		reopened := openTestSessionDB(t, d, true)
		if !reopened.complete.Load() {
			t.Fatal("reopened complete DB should keep complete=true")
		}
		var count int
		if err := reopened.db.QueryRow(`SELECT count(*) FROM sessions WHERE key IN ('daemon-key', 'wal-frame-key')`).Scan(&count); err != nil {
			t.Fatalf("count rows: %v", err)
		}
		if count != 2 {
			t.Fatalf("recovered rows = %d, want 2", count)
		}
		var agenda []byte
		if err := reopened.db.QueryRow(`SELECT agenda FROM sessions WHERE key = 'daemon-key'`).Scan(&agenda); err != nil {
			t.Fatalf("select agenda: %v", err)
		}
		if string(agenda) != `{"mode":"plan"}` {
			t.Fatalf("agenda = %q, want {\"mode\":\"plan\"}", string(agenda))
		}
	})
}

func TestSessionDBOpenRefusesCorruptOrIncompatibleWithoutRepair(t *testing.T) {
	cases := []struct {
		name      string
		wantErrIs error
		setup     func(t *testing.T, dbPath string, d sessionDirs)
	}{
		{
			name:      "newer_schema_version",
			wantErrIs: errSessionDBNewerSchema,
			setup: func(t *testing.T, dbPath string, d sessionDirs) {
				db, err := openSessionDB(d, false)
				if err != nil {
					t.Fatalf("seed open: %v", err)
				}
				if _, err := db.db.Exec(`UPDATE session_meta SET value = '2' WHERE key = ?`, sessionMetaSchemaVersion); err != nil {
					_ = db.close()
					t.Fatalf("bump schema_version: %v", err)
				}
				if err := db.close(); err != nil {
					t.Fatalf("seed close: %v", err)
				}
				assertNoSessionDBSidecars(t, dbPath)
			},
		},
		{
			name: "older_schema_version",
			setup: func(t *testing.T, dbPath string, _ sessionDirs) {
				raw, err := sql.Open("sqlite", wssqlite.FileURI(dbPath))
				if err != nil {
					t.Fatalf("raw open: %v", err)
				}
				defer raw.Close()
				for _, stmt := range []string{
					`CREATE TABLE session_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
					`CREATE TABLE sessions (key TEXT PRIMARY KEY)`,
					`INSERT INTO session_meta VALUES ('schema_version', '0')`,
				} {
					if _, err := raw.Exec(stmt); err != nil {
						t.Fatalf("%s: %v", stmt, err)
					}
				}
			},
		},
		{
			name: "invalid_schema_version",
			setup: func(t *testing.T, dbPath string, d sessionDirs) {
				db, err := openSessionDB(d, false)
				if err != nil {
					t.Fatalf("seed open: %v", err)
				}
				if _, err := db.db.Exec(`UPDATE session_meta SET value = 'v1' WHERE key = ?`, sessionMetaSchemaVersion); err != nil {
					_ = db.close()
					t.Fatalf("corrupt schema_version: %v", err)
				}
				if err := db.close(); err != nil {
					t.Fatalf("seed close: %v", err)
				}
			},
		},
		{
			name: "missing_schema_version",
			setup: func(t *testing.T, dbPath string, d sessionDirs) {
				db, err := openSessionDB(d, false)
				if err != nil {
					t.Fatalf("seed open: %v", err)
				}
				if _, err := db.db.Exec(`DELETE FROM session_meta WHERE key = ?`, sessionMetaSchemaVersion); err != nil {
					_ = db.close()
					t.Fatalf("delete schema_version: %v", err)
				}
				if err := db.close(); err != nil {
					t.Fatalf("seed close: %v", err)
				}
			},
		},
		{
			name: "missing_sessions_table",
			setup: func(t *testing.T, dbPath string, _ sessionDirs) {
				raw, err := sql.Open("sqlite", wssqlite.FileURI(dbPath))
				if err != nil {
					t.Fatalf("raw open: %v", err)
				}
				defer raw.Close()
				for _, stmt := range []string{
					`CREATE TABLE session_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
					`INSERT INTO session_meta VALUES ('schema_version', '1')`,
				} {
					if _, err := raw.Exec(stmt); err != nil {
						t.Fatalf("%s: %v", stmt, err)
					}
				}
			},
		},
		{
			name: "foreign_database",
			setup: func(t *testing.T, dbPath string, _ sessionDirs) {
				raw, err := sql.Open("sqlite", wssqlite.FileURI(dbPath))
				if err != nil {
					t.Fatalf("raw open: %v", err)
				}
				defer raw.Close()
				if _, err := raw.Exec(`CREATE TABLE unrelated (id INTEGER PRIMARY KEY, val TEXT); INSERT INTO unrelated (val) VALUES ('keep');`); err != nil {
					t.Fatalf("seed foreign db: %v", err)
				}
			},
		},
		{
			name: "corrupt_file_bytes",
			setup: func(t *testing.T, dbPath string, _ sessionDirs) {
				if err := os.WriteFile(dbPath, bytes.Repeat([]byte("corrupt-user-db-"), 256), 0o600); err != nil {
					t.Fatalf("write corrupt db: %v", err)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, d := newSessionDBTestDirs(t)
			dbPath := filepath.Join(root, sessionDBName)
			tc.setup(t, dbPath, d)

			before, err := os.ReadFile(dbPath)
			if err != nil {
				t.Fatalf("read before: %v", err)
			}
			for _, exclusive := range []bool{false, true} {
				got, openErr := openSessionDB(d, exclusive)
				if openErr == nil {
					_ = got.close()
					t.Fatalf("openSessionDB(exclusive=%v) succeeded, want error", exclusive)
				}
				if tc.wantErrIs != nil && !errors.Is(openErr, tc.wantErrIs) {
					t.Fatalf("openSessionDB(exclusive=%v) err = %v, want %v", exclusive, openErr, tc.wantErrIs)
				}
			}
			after, err := os.ReadFile(dbPath)
			if err != nil {
				t.Fatalf("read after: %v", err)
			}
			if !bytes.Equal(before, after) {
				t.Fatal("openSessionDB modified or repaired user database bytes")
			}
			assertNoSessionDBSidecars(t, dbPath)
		})
	}
}

func TestSessionDBOpenExclusiveContentionWithCompetingConnection(t *testing.T) {
	t.Run("fresh_exclusive_blocks_competing_zero_busy_conn", func(t *testing.T) {
		root, d := newSessionDBTestDirs(t)
		dbPath := filepath.Join(root, sessionDBName)
		db := openTestSessionDB(t, d, true)

		competing, err := sql.Open("sqlite", wssqlite.FileURI(dbPath)+"?_txlock=immediate")
		if err != nil {
			t.Fatalf("sql.Open competing: %v", err)
		}
		competing.SetMaxOpenConns(1)
		wstestutil.CloseBeforeTempDir(t, competing.Close)

		ctx := context.Background()
		cconn, err := competing.Conn(ctx)
		if err != nil {
			t.Fatalf("competing.Conn: %v", err)
		}
		defer cconn.Close()
		if _, err := cconn.ExecContext(ctx, `PRAGMA busy_timeout=0`); err != nil {
			t.Fatalf("PRAGMA busy_timeout=0: %v", err)
		}

		// While exclusive sessionDB is held open, competing write must fail immediately.
		tx, err := cconn.BeginTx(ctx, nil)
		if err == nil {
			_ = tx.Rollback()
			t.Fatal("competing BeginTx succeeded while exclusive sessionDB is held")
		}

		// Releasing exclusive sessionDB allows the competing zero-busy connection to write.
		if err := db.close(); err != nil {
			t.Fatalf("close exclusive db: %v", err)
		}
		tx, err = cconn.BeginTx(ctx, nil)
		if err != nil {
			t.Fatalf("competing BeginTx after exclusive close failed: %v", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO sessions (key, reply_id, last_touched_at, identity) VALUES ('k1', 'r1', 1, '{}')`); err != nil {
			_ = tx.Rollback()
			t.Fatalf("competing insert after release: %v", err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatalf("competing commit after release: %v", err)
		}
	})

	t.Run("reopened_exclusive_blocks_competing_zero_busy_conn", func(t *testing.T) {
		root, d := newSessionDBTestDirs(t)
		dbPath := filepath.Join(root, sessionDBName)

		seed, err := openSessionDB(d, true)
		if err != nil {
			t.Fatalf("seed open: %v", err)
		}
		if err := seed.close(); err != nil {
			t.Fatalf("seed close: %v", err)
		}

		reopened := openTestSessionDB(t, d, true)

		competing, err := sql.Open("sqlite", wssqlite.FileURI(dbPath)+"?_txlock=immediate")
		if err != nil {
			t.Fatalf("sql.Open competing: %v", err)
		}
		competing.SetMaxOpenConns(1)
		wstestutil.CloseBeforeTempDir(t, competing.Close)

		ctx := context.Background()
		cconn, err := competing.Conn(ctx)
		if err != nil {
			t.Fatalf("competing.Conn: %v", err)
		}
		defer cconn.Close()
		if _, err := cconn.ExecContext(ctx, `PRAGMA busy_timeout=0`); err != nil {
			t.Fatalf("PRAGMA busy_timeout=0: %v", err)
		}

		tx, err := cconn.BeginTx(ctx, nil)
		if err == nil {
			_ = tx.Rollback()
			t.Fatal("competing BeginTx succeeded while reopened exclusive sessionDB is held")
		}
		_ = reopened.close()
	})

	t.Run("competing_write_lock_blocks_exclusive_open", func(t *testing.T) {
		root, d := newSessionDBTestDirs(t)
		dbPath := filepath.Join(root, sessionDBName)

		seed, err := openSessionDB(d, false)
		if err != nil {
			t.Fatalf("seed open: %v", err)
		}
		if err := seed.close(); err != nil {
			t.Fatalf("seed close: %v", err)
		}

		holder, err := sql.Open("sqlite", wssqlite.FileURI(dbPath)+"?_txlock=immediate")
		if err != nil {
			t.Fatalf("sql.Open holder: %v", err)
		}
		holder.SetMaxOpenConns(1)
		wstestutil.CloseBeforeTempDir(t, holder.Close)

		ctx := context.Background()
		hconn, err := holder.Conn(ctx)
		if err != nil {
			t.Fatalf("holder.Conn: %v", err)
		}
		released := false
		release := func() {
			if !released {
				released = true
				_, _ = hconn.ExecContext(ctx, `ROLLBACK`)
				_ = hconn.Close()
				_ = holder.Close()
			}
		}
		t.Cleanup(release)

		if _, err := hconn.ExecContext(ctx, `PRAGMA busy_timeout=0`); err != nil {
			t.Fatalf("holder busy_timeout: %v", err)
		}
		if _, err := hconn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
			t.Fatalf("holder BEGIN IMMEDIATE: %v", err)
		}
		if _, err := hconn.ExecContext(ctx, `INSERT INTO sessions (key, reply_id, last_touched_at, identity) VALUES ('held', 'r-held', 1, '{}')`); err != nil {
			t.Fatalf("holder insert: %v", err)
		}

		if db, err := openSessionDB(d, true); err == nil {
			_ = db.close()
			t.Fatal("openSessionDB(exclusive=true) succeeded while competing connection held write transaction")
		}

		release()
		reopened := openTestSessionDB(t, d, true)
		var count int
		if err := reopened.db.QueryRow(`SELECT count(*) FROM sessions WHERE key = 'held'`).Scan(&count); err != nil {
			t.Fatalf("query after rollback: %v", err)
		}
		if count != 0 {
			t.Fatalf("rolled-back row count = %d, want 0", count)
		}
	})
}

func TestSessionDBSharingBindingLifecycle(t *testing.T) {
	t.Run("bind_shares_handle_and_enforces_canonical_root", func(t *testing.T) {
		root, d := newSessionDBTestDirs(t)
		otherRoot, otherDirs := newSessionDBTestDirs(t)

		r := NewSessionRecordCaches()
		wstestutil.CloseBeforeTempDir(t, r.Close)

		if err := r.BindSessions(""); err == nil {
			t.Fatal("BindSessions(\"\") succeeded, want error")
		}
		if err := r.BindSessions(root); err != nil {
			t.Fatalf("BindSessions(root): %v", err)
		}
		// Idempotent bind for equivalent non-canonical path resolving to the same root.
		nonCanonRoot := filepath.Join(root, ".", "sub", "..")
		if err := r.BindSessions(nonCanonRoot); err != nil {
			t.Fatalf("BindSessions(non-canonical same root): %v", err)
		}
		// Different root must fail.
		if err := r.BindSessions(otherRoot); err == nil {
			t.Fatal("BindSessions(otherRoot) succeeded on already-bound registry")
		}

		var firstPtr, secondPtr *sessionDB
		if err := r.withSessionDB(d, func(db *sessionDB) error {
			firstPtr = db
			if db.identity == nil {
				return errors.New("bound db should have identity cache initialized")
			}
			// Reentrant withSessionDB inside callback must not deadlock on r.mu.
			return r.withSessionDB(sessionDirs{
				sessions: filepath.Join(nonCanonRoot, sessionsDirName),
				legacy:   filepath.Join(nonCanonRoot, legacyKeysDirName),
			}, func(inner *sessionDB) error {
				secondPtr = inner
				return nil
			})
		}); err != nil {
			t.Fatalf("withSessionDB bound: %v", err)
		}
		if firstPtr == nil || firstPtr != secondPtr {
			t.Fatalf("bound withSessionDB returned distinct handles: %p vs %p", firstPtr, secondPtr)
		}

		if err := r.withSessionDB(otherDirs, func(*sessionDB) error {
			t.Fatal("callback ran for mismatched root")
			return nil
		}); err == nil {
			t.Fatal("withSessionDB(otherDirs) succeeded on bound registry, want error")
		}
	})

	t.Run("refusal_after_close", func(t *testing.T) {
		root, d := newSessionDBTestDirs(t)
		r := NewSessionRecordCaches()
		wstestutil.CloseBeforeTempDir(t, r.Close)

		if err := r.BindSessions(root); err != nil {
			t.Fatalf("BindSessions: %v", err)
		}
		var captured *sessionDB
		if err := r.withSessionDB(d, func(db *sessionDB) error {
			captured = db
			return nil
		}); err != nil {
			t.Fatalf("withSessionDB: %v", err)
		}
		if err := r.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if err := r.Close(); err != nil {
			t.Fatalf("second Close: %v", err)
		}

		if err := r.BindSessions(root); !errors.Is(err, errSessionDBClosed) {
			t.Fatalf("BindSessions after Close = %v, want errSessionDBClosed", err)
		}
		if err := r.withSessionDB(d, func(*sessionDB) error {
			t.Fatal("callback ran after Close")
			return nil
		}); !errors.Is(err, errSessionDBClosed) {
			t.Fatalf("withSessionDB after Close = %v, want errSessionDBClosed", err)
		}
		if err := r.ImportSessions(context.Background()); !errors.Is(err, errSessionDBClosed) {
			t.Fatalf("ImportSessions after Close = %v, want errSessionDBClosed", err)
		}
		if err := captured.db.Ping(); err == nil {
			t.Fatal("captured.db.Ping() succeeded after Close, want closed database error")
		}
	})

	t.Run("concurrent_unbound_open_close_and_shared_prior_to_bind", func(t *testing.T) {
		root, d := newSessionDBTestDirs(t)
		r := NewSessionRecordCaches()
		wstestutil.CloseBeforeTempDir(t, r.Close)

		// Unbound registry and nil-records sessionStore share the same root without SQLITE_BUSY.
		sUnshared := newSessionStore()
		sUnshared.cacheHome = root
		sShared := newSessionStore()
		sShared.cacheHome = root
		sShared.records = r

		const workers = 12
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()

		errs := make(chan error, workers)
		var wg sync.WaitGroup
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				store := sUnshared
				if idx%2 == 0 {
					store = sShared
				}
				key := fmt.Sprintf("unbound-%02d", idx)
				err := store.withSessionDB(d, func(db *sessionDB) error {
					if db.identity != nil {
						return errors.New("unbound sessionDB should not initialize identity cache")
					}
					_, err := db.db.ExecContext(
						ctx,
						`INSERT INTO sessions (key, reply_id, last_touched_at, identity) VALUES (?, ?, ?, ?)`,
						key, "r-"+key, int64(idx+1), []byte(`{"schema_version":2}`),
					)
					return err
				})
				errs <- err
			}(i)
		}
		done := make(chan struct{})
		go func() {
			wg.Wait()
			close(done)
		}()
		wstestutil.WaitSignal(t, "concurrent unbound withSessionDB workers", done)
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("concurrent unbound withSessionDB error: %v", err)
			}
		}

		// After unbound calls return, their handles must already be closed so
		// BindSessions can immediately open the DB in EXCLUSIVE mode.
		if err := r.BindSessions(root); err != nil {
			t.Fatalf("BindSessions after unbound ops: %v", err)
		}
		var gotKeys []string
		if err := sShared.withSessionDB(d, func(db *sessionDB) error {
			rows, err := db.db.Query(`SELECT key FROM sessions ORDER BY key`)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var k string
				if err := rows.Scan(&k); err != nil {
					return err
				}
				gotKeys = append(gotKeys, k)
			}
			return rows.Err()
		}); err != nil {
			t.Fatalf("verify rows after BindSessions: %v", err)
		}
		if len(gotKeys) != workers {
			t.Fatalf("rows = %v (len=%d), want %d", gotKeys, len(gotKeys), workers)
		}
		sort.Strings(gotKeys)
		if gotKeys[0] != "unbound-00" || gotKeys[workers-1] != fmt.Sprintf("unbound-%02d", workers-1) {
			t.Fatalf("unexpected keys = %v", gotKeys)
		}
	})

	t.Run("bind_waits_for_inflight_unbound_and_blocks_waiters_until_bound", func(t *testing.T) {
		root, d := newSessionDBTestDirs(t)
		r := NewSessionRecordCaches()
		wstestutil.CloseBeforeTempDir(t, r.Close)

		entered := make(chan struct{})
		release := make(chan struct{})
		unboundSignal := make(chan struct{})
		var unboundErr error
		go func() {
			defer close(unboundSignal)
			unboundErr = r.withSessionDB(d, func(db *sessionDB) error {
				close(entered)
				<-release
				return nil
			})
		}()
		wstestutil.WaitSignal(t, "unbound op entered", entered)

		bindSignal := make(chan struct{})
		var bindErr error
		go func() {
			defer close(bindSignal)
			bindErr = r.BindSessions(root)
		}()

		wstestutil.Wait(t, "BindSessions sets bindCh", func() (bool, string) {
			r.mu.Lock()
			hasBindCh := r.bindCh != nil
			r.mu.Unlock()
			return hasBindCh, fmt.Sprintf("bindCh=%v", hasBindCh)
		})

		waiterSignal := make(chan struct{})
		var waiterSawBound bool
		var waiterErr error
		go func() {
			defer close(waiterSignal)
			waiterErr = r.withSessionDB(d, func(db *sessionDB) error {
				waiterSawBound = db.identity != nil
				return nil
			})
		}()

		close(release)
		wstestutil.WaitSignal(t, "unbound op finished", unboundSignal)
		wstestutil.WaitSignal(t, "BindSessions finished", bindSignal)
		wstestutil.WaitSignal(t, "waiter withSessionDB finished", waiterSignal)
		if unboundErr != nil {
			t.Fatalf("unbound op: %v", unboundErr)
		}
		if bindErr != nil {
			t.Fatalf("BindSessions: %v", bindErr)
		}
		if waiterErr != nil {
			t.Fatalf("waiter withSessionDB: %v", waiterErr)
		}
		if !waiterSawBound {
			t.Fatal("withSessionDB queued behind BindSessions did not observe bound exclusive DB")
		}
	})
}
