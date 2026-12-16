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
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wssqlite"
	"github.com/kang-sw/devenv/internal/wstestutil"
	sqlite3 "modernc.org/sqlite/lib"
)

var lineageTestEpoch = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

func lineageTestOpts() lineageDBOptions {
	return lineageDBOptions{now: func() time.Time { return lineageTestEpoch }}
}

func openLineageTestDB(t *testing.T, path string, opts lineageDBOptions) *lineageIndexDB {
	t.Helper()
	db, err := openLineageDB(path, opts)
	if err != nil {
		t.Fatalf("openLineageDB: %v", err)
	}
	t.Cleanup(func() { _ = db.close() })
	return db
}

// rawLineageDB opens path with no lineage logic, for fixtures and probes.
func rawLineageDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	raw, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	raw.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = raw.Close() })
	return raw
}

func rawExec(t *testing.T, raw *sql.DB, stmts ...string) {
	t.Helper()
	for _, stmt := range stmts {
		if _, err := raw.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
}

func lineagePragmaInt(t *testing.T, db *sql.DB, pragma string) int64 {
	t.Helper()
	var v int64
	if err := db.QueryRow("PRAGMA " + pragma).Scan(&v); err != nil {
		t.Fatalf("PRAGMA %s: %v", pragma, err)
	}
	return v
}

func lineageMeta(t *testing.T, db *sql.DB, key string) string {
	t.Helper()
	var v string
	if err := db.QueryRow(`SELECT value FROM meta WHERE key = ?`, key).Scan(&v); err != nil {
		t.Fatalf("meta %s: %v", key, err)
	}
	return v
}

func lineageTableNames(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite!_%' ESCAPE '!' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		names = append(names, n)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return names
}

func assertLineageV2(t *testing.T, db *lineageIndexDB) {
	t.Helper()
	if got := lineagePragmaInt(t, db.db, "auto_vacuum"); got != 2 {
		t.Fatalf("auto_vacuum = %d, want 2", got)
	}
	var mode string
	if err := db.db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %q, %v", mode, err)
	}
	if got := lineageMeta(t, db.db, "schema_version"); got != "2" {
		t.Fatalf("schema_version = %q", got)
	}
	if got := lineageTableNames(t, db.db); strings.Join(got, ",") != "edges,meta" {
		t.Fatalf("tables = %v", got)
	}
	rows, err := db.db.Query(`PRAGMA table_info(edges)`)
	if err != nil {
		t.Fatalf("table_info(edges): %v", err)
	}
	defer rows.Close()
	type colInfo struct {
		name    string
		notnull int
		hasDflt bool
	}
	var cols []colInfo
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		cols = append(cols, colInfo{name: name, notnull: notnull, hasDflt: dflt.Valid})
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want := []colInfo{
		{name: "key", notnull: 1, hasDflt: false},
		{name: "parent", notnull: 1, hasDflt: false},
		{name: "scope", notnull: 1, hasDflt: false},
		{name: "root", notnull: 1, hasDflt: false},
		{name: "legacy", notnull: 1, hasDflt: true},
	}
	if fmt.Sprint(cols) != fmt.Sprint(want) {
		t.Fatalf("edges columns = %+v, want %+v", cols, want)
	}
}

func assertNoLineageSidecars(t *testing.T, path string) {
	t.Helper()
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(path + suffix); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s present (stat err %v)", filepath.Base(path+suffix), err)
		}
	}
}

func sortedLineageRows(rows []lineageRow) []lineageRow {
	out := append([]lineageRow(nil), rows...)
	sort.Slice(out, func(i, j int) bool { return out[i].key < out[j].key })
	return out
}

// fillAndPruneLineage commits n wide rows, then deletes all but keep of
// them, leaving free pages behind.
func fillAndPruneLineage(t *testing.T, db *lineageIndexDB, n, keep int) {
	t.Helper()
	ctx := context.Background()
	parent := strings.Repeat("p", 200)
	ops := make([]lineageOp, 0, n)
	for i := 0; i < n; i++ {
		ops = append(ops, lineageOp{row: lineageRow{key: fmt.Sprintf("key-%06d", i), parent: parent}})
	}
	if err := db.apply(ctx, ops); err != nil {
		t.Fatal(err)
	}
	dels := make([]lineageOp, 0, n-keep)
	for i := keep; i < n; i++ {
		dels = append(dels, lineageOp{row: lineageRow{key: fmt.Sprintf("key-%06d", i)}, del: true})
	}
	if err := db.apply(ctx, dels); err != nil {
		t.Fatal(err)
	}
}

func TestLineageDBFreshCreate(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), lineageDBName)
	db := openLineageTestDB(t, path, lineageTestOpts())
	assertLineageV2(t, db)
	if got := lineageMeta(t, db.db, "last_compact"); got != strconv.FormatInt(lineageTestEpoch.UnixNano(), 10) {
		t.Fatalf("last_compact = %q", got)
	}
	if db.opens.Load() != 1 {
		t.Fatalf("opens = %d", db.opens.Load())
	}
	if runtime.GOOS != "windows" {
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := st.Mode().Perm(); perm != 0o600 {
			t.Fatalf("mode = %v, want 0600", perm)
		}
	}
	rows, err := db.loadAll(context.Background())
	if err != nil || len(rows) != 0 {
		t.Fatalf("loadAll = %v, %v", rows, err)
	}
}

func TestLineageDBApplyLoadRoundtrip(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), lineageDBName)
	db := openLineageTestDB(t, path, lineageTestOpts())
	ctx := context.Background()
	if err := db.apply(ctx, []lineageOp{
		{row: lineageRow{key: "a", parent: "", scope: "lead", root: "/r/a"}},
		{row: lineageRow{key: "b", parent: "a", scope: "delegate", root: "/r/a", legacy: true}},
		{row: lineageRow{key: "c", parent: "a", scope: "leaf", root: "/r/c"}},
		{row: lineageRow{key: "d", parent: "c", scope: "delegate", root: "/r/d"}},
	}); err != nil {
		t.Fatal(err)
	}
	// In order: c is replaced then deleted, d's upsert replaces parent, scope,
	// root, and legacy, and deleting an absent key is a no-op.
	if err := db.apply(ctx, []lineageOp{
		{row: lineageRow{key: "c", parent: "b", scope: "leaf", root: "/r/c"}},
		{row: lineageRow{key: "c"}, del: true},
		{row: lineageRow{key: "d", parent: "b", scope: "leaf", root: "/r/d2", legacy: true}},
		{row: lineageRow{key: "missing"}, del: true},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.apply(ctx, nil); err != nil {
		t.Fatal(err)
	}
	want := []lineageRow{
		{key: "a", scope: "lead", root: "/r/a"},
		{key: "b", parent: "a", scope: "delegate", root: "/r/a", legacy: true},
		{key: "d", parent: "b", scope: "leaf", root: "/r/d2", legacy: true},
	}
	rows, err := db.loadAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := sortedLineageRows(rows); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
	if db.writes.Load() != 2 || db.queries.Load() != 1 || db.rowsRead.Load() != 3 {
		t.Fatalf("counters writes=%d queries=%d rows=%d", db.writes.Load(), db.queries.Load(), db.rowsRead.Load())
	}
	if err := db.close(); err != nil {
		t.Fatal(err)
	}
	if err := db.close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	if err := db.apply(ctx, []lineageOp{{row: want[0]}}); !errors.Is(err, errLineageClosed) {
		t.Fatalf("apply after close = %v", err)
	}
	reopened := openLineageTestDB(t, path, lineageTestOpts())
	rows, err = reopened.loadAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := sortedLineageRows(rows); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("reopened rows = %v, want %v", got, want)
	}
}

func TestLineageDBReopenCurrentWritesNothing(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), lineageDBName)
	db := openLineageTestDB(t, path, lineageTestOpts())
	if err := db.apply(context.Background(), []lineageOp{{row: lineageRow{key: "a", parent: "p"}}}); err != nil {
		t.Fatal(err)
	}
	if err := db.close(); err != nil {
		t.Fatal(err)
	}
	assertNoLineageSidecars(t, path)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	later := lineageDBOptions{now: func() time.Time { return lineageTestEpoch.Add(time.Hour) }}
	reopened, err := openLineageDB(path, later)
	if err != nil {
		t.Fatal(err)
	}
	if got := lineageMeta(t, reopened.db, "last_compact"); got != strconv.FormatInt(lineageTestEpoch.UnixNano(), 10) {
		t.Fatalf("reopen rewrote last_compact: %q", got)
	}
	if err := reopened.close(); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("reopening a current-schema index changed its bytes")
	}
}

func TestLineageDBNewerSchemaUntouched(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), lineageDBName)
	db := openLineageTestDB(t, path, lineageTestOpts())
	if _, err := db.db.Exec(`UPDATE meta SET value = '3' WHERE key = 'schema_version'`); err != nil {
		t.Fatal(err)
	}
	if err := db.close(); err != nil {
		t.Fatal(err)
	}
	assertNoLineageSidecars(t, path)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := openLineageDB(path, lineageTestOpts())
	if opened != nil || !errors.Is(err, errLineageNewerSchema) || !errors.Is(err, errLineageUnavailable) {
		t.Fatalf("openLineageDB = %v, %v", opened, err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("newer-schema index bytes changed")
	}
	assertNoLineageSidecars(t, path)
}

func TestLineageDBOlderSchemaRebuilt(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		wantAuto int64
		stmts    []string
	}{
		{
			name:     "v0",
			wantAuto: 0,
			// A WAL file without auto_vacuum: the rebuild must VACUUM to change it.
			stmts: []string{
				`PRAGMA journal_mode=WAL`,
				`CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
				`CREATE TABLE edges (key TEXT PRIMARY KEY, parent TEXT NOT NULL)`,
				`CREATE TABLE old_extra (x)`,
				`INSERT INTO meta VALUES ('schema_version', '0')`,
				`INSERT INTO edges VALUES ('stale', 'p')`,
			},
		},
		{
			name:     "v1",
			wantAuto: 2,
			stmts: []string{
				`PRAGMA auto_vacuum=INCREMENTAL`,
				`PRAGMA journal_mode=WAL`,
				`CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
				`CREATE TABLE edges (key TEXT PRIMARY KEY, parent TEXT NOT NULL, legacy INTEGER NOT NULL DEFAULT 0) WITHOUT ROWID`,
				`INSERT INTO meta VALUES ('schema_version', '1'), ('last_compact', '0')`,
				`INSERT INTO edges VALUES ('stale', 'p', 1)`,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), lineageDBName)
			raw := rawLineageDB(t, path)
			rawExec(t, raw, tc.stmts...)
			if got := lineagePragmaInt(t, raw, "auto_vacuum"); got != tc.wantAuto {
				t.Fatalf("fixture auto_vacuum = %d, want %d", got, tc.wantAuto)
			}
			if err := raw.Close(); err != nil {
				t.Fatal(err)
			}
			db := openLineageTestDB(t, path, lineageTestOpts())
			assertLineageV2(t, db)
			rows, err := db.loadAll(context.Background())
			if err != nil || len(rows) != 0 {
				t.Fatalf("rebuilt rows = %v, %v", rows, err)
			}
		})
	}
}

func TestLineageDBRejectsV1InsertWithoutPoisoningV2(t *testing.T) {
	path := filepath.Join(t.TempDir(), lineageDBName)
	db := openLineageTestDB(t, path, lineageTestOpts())
	ctx := context.Background()
	want := lineageRow{key: "v2-row", parent: "p", scope: "delegate", root: "/r/v2"}
	if err := db.apply(ctx, []lineageOp{{row: want}}); err != nil {
		t.Fatal(err)
	}

	// Simulate an already-open v1 handle running its 3-column edges upsert
	// against the rebuilt v2 table: NOT NULL without DEFAULT rejects it.
	raw := rawLineageDB(t, path)
	for _, tc := range []struct {
		name string
		key  string
	}{
		{name: "new-key", key: "v1-new"},
		{name: "existing-key", key: want.key},
	} {
		_, err := raw.Exec(
			`INSERT INTO edges (key, parent, legacy) VALUES (?, ?, ?) ON CONFLICT(key) DO UPDATE SET parent = excluded.parent, legacy = excluded.legacy`,
			tc.key, "v1-parent", 1,
		)
		if err == nil {
			t.Fatalf("%s: v1 3-column insert unexpectedly succeeded on v2 schema", tc.name)
		}
		if code := lineageSQLiteCode(err); code != sqlite3.SQLITE_CONSTRAINT {
			t.Fatalf("%s: sqlite code = %d, want %d (%v)", tc.name, code, sqlite3.SQLITE_CONSTRAINT, err)
		}
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	rows, err := db.loadAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(rows) != fmt.Sprint([]lineageRow{want}) {
		t.Fatalf("v2 rows after rejected v1 inserts = %+v, want [%+v]", rows, want)
	}
}

func TestLineageDBForeignFileRebuilt(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), lineageDBName)
	// A rollback-mode file with an unrelated table, an index and a view, and
	// no meta.
	raw := rawLineageDB(t, path)
	rawExec(t, raw,
		`CREATE TABLE unrelated (id INTEGER PRIMARY KEY AUTOINCREMENT, v TEXT)`,
		`CREATE INDEX unrelated_v ON unrelated (v)`,
		`CREATE VIEW unrelated_view AS SELECT v FROM unrelated`,
		`INSERT INTO unrelated (v) VALUES ('x')`,
	)
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	db := openLineageTestDB(t, path, lineageTestOpts())
	assertLineageV2(t, db)
	var objects int
	if err := db.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name LIKE 'unrelated%'`).Scan(&objects); err != nil || objects != 0 {
		t.Fatalf("foreign objects left = %d, %v", objects, err)
	}
}

func TestLineageDBCorruptReplaced(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		fixture func(t *testing.T, path string)
	}{
		{"garbage", func(t *testing.T, path string) {
			if err := os.WriteFile(path, bytes.Repeat([]byte("not a sqlite database. "), 400), 0o600); err != nil {
				t.Fatal(err)
			}
			// A stale sidecar of the corrupt generation goes too.
			if err := os.WriteFile(path+"-wal", []byte("stale wal"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"unparsable-version", func(t *testing.T, path string) {
			db, err := openLineageDB(path, lineageTestOpts())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.db.Exec(`UPDATE meta SET value = 'v-one' WHERE key = 'schema_version'`); err != nil {
				t.Fatal(err)
			}
			if err := db.apply(context.Background(), []lineageOp{{row: lineageRow{key: "old"}}}); err != nil {
				t.Fatal(err)
			}
			if err := db.close(); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), lineageDBName)
			tc.fixture(t, path)
			var removed []string
			opts := lineageTestOpts()
			opts.remove = func(p string) error {
				removed = append(removed, filepath.Base(p))
				return os.Remove(p)
			}
			db := openLineageTestDB(t, path, opts)
			assertLineageV2(t, db)
			if len(removed) == 0 || removed[len(removed)-1] != lineageDBName {
				t.Fatalf("removed = %v", removed)
			}
			rows, err := db.loadAll(context.Background())
			if err != nil || len(rows) != 0 {
				t.Fatalf("fresh rows = %v, %v", rows, err)
			}
		})
	}
}

func TestLineageDBCorruptRemoveFails(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), lineageDBName)
	garbage := bytes.Repeat([]byte("garbage!"), 1024)
	if err := os.WriteFile(path, garbage, 0o600); err != nil {
		t.Fatal(err)
	}
	opts := lineageTestOpts()
	denied := errors.New("file in use")
	opts.remove = func(string) error { return denied }
	db, err := openLineageDB(path, opts)
	if db != nil || !errors.Is(err, errLineageUnavailable) || !errors.Is(err, denied) {
		t.Fatalf("openLineageDB = %v, %v", db, err)
	}
	got, rerr := os.ReadFile(path)
	if rerr != nil || !bytes.Equal(got, garbage) {
		t.Fatalf("corrupt file changed: %v", rerr)
	}
}

func TestLineageDBCompactShrinksFreelist(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), lineageDBName)
	db := openLineageTestDB(t, path, lineageTestOpts())
	ctx := context.Background()
	// Below both triggers: nothing to do, nothing written.
	idle, err := db.compact(ctx, lineageTestEpoch.Add(time.Hour))
	if err != nil || idle.due || idle.ran || idle.skipped {
		t.Fatalf("idle compact = %+v, %v", idle, err)
	}
	fillAndPruneLineage(t, db, 3000, 100)
	free := lineagePragmaInt(t, db.db, "freelist_count")
	pages := lineagePragmaInt(t, db.db, "page_count")
	if free < lineageCompactMinFreePages || float64(free)/float64(pages) < lineageCompactFreeRatio {
		t.Fatalf("fixture free=%d pages=%d does not cross the ratio trigger", free, pages)
	}
	now := lineageTestEpoch.Add(2 * time.Hour)
	res, err := db.compact(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if !res.due || !res.ran || res.skipped || res.freeBefore != free || res.freeAfter >= res.freeBefore {
		t.Fatalf("compact = %+v (free before %d)", res, free)
	}
	if got := lineagePragmaInt(t, db.db, "freelist_count"); got != res.freeAfter {
		t.Fatalf("freelist_count = %d, result %d", got, res.freeAfter)
	}
	if got := lineageMeta(t, db.db, "last_compact"); got != strconv.FormatInt(now.UnixNano(), 10) {
		t.Fatalf("last_compact = %q", got)
	}
	if db.compactRuns.Load() != 1 || db.compactSkips.Load() != 0 {
		t.Fatalf("runs=%d skips=%d", db.compactRuns.Load(), db.compactSkips.Load())
	}
	rows, err := db.loadAll(ctx)
	if err != nil || len(rows) != 100 {
		t.Fatalf("rows after compact = %d, %v", len(rows), err)
	}
}

func TestLineageDBCompactAgeTrigger(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), lineageDBName)
	db := openLineageTestDB(t, path, lineageTestOpts())
	ctx := context.Background()
	if got := lineagePragmaInt(t, db.db, "freelist_count"); got >= lineageCompactMinFreePages {
		t.Fatalf("fixture freelist_count = %d", got)
	}
	early, err := db.compact(ctx, lineageTestEpoch.Add(29*24*time.Hour))
	if err != nil || early.due {
		t.Fatalf("29-day compact = %+v, %v", early, err)
	}
	now := lineageTestEpoch.Add(31 * 24 * time.Hour)
	res, err := db.compact(ctx, now)
	if err != nil || !res.due || !res.ran {
		t.Fatalf("31-day compact = %+v, %v", res, err)
	}
	if got := lineageMeta(t, db.db, "last_compact"); got != strconv.FormatInt(now.UnixNano(), 10) {
		t.Fatalf("last_compact = %q", got)
	}
	// The stamp moved: the same instant is no longer due.
	again, err := db.compact(ctx, now)
	if err != nil || again.due {
		t.Fatalf("repeat compact = %+v, %v", again, err)
	}
}

func TestLineageDBCompactAsyncJoinedByClose(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), lineageDBName)
	db, err := openLineageDB(path, lineageTestOpts())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.close() })
	now := lineageTestEpoch.Add(31 * 24 * time.Hour)
	db.compactAsync(now)
	wstestutil.Wait(t, "async compaction pass finished", func() (bool, string) {
		runs := db.compactRuns.Load()
		return runs == 1 && !db.compacting.Load(), fmt.Sprintf("runs=%d compacting=%v", runs, db.compacting.Load())
	})
	if got := lineageMeta(t, db.db, "last_compact"); got != strconv.FormatInt(now.UnixNano(), 10) {
		t.Fatalf("last_compact = %q", got)
	}

	// close joins a pass it races: whether the goroutine got past its closed
	// check or not, the single-flight flag is clear once close returns.
	db.compactAsync(now.Add(31 * 24 * time.Hour))
	if err := db.close(); err != nil {
		t.Fatal(err)
	}
	if db.compacting.Load() {
		t.Fatal("close returned before the compaction goroutine finished")
	}
	db.compactAsync(now) // after close: a no-op, no goroutine
	if db.compacting.Load() {
		t.Fatal("compactAsync after close set the flag")
	}
	if _, err := db.compact(context.Background(), now); !errors.Is(err, errLineageClosed) {
		t.Fatalf("compact after close = %v", err)
	}
}

func TestLineageDBBusySkipsAndFailsFast(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), lineageDBName)
	opts := lineageTestOpts()
	opts.writeBusy = 50 * time.Millisecond
	db := openLineageTestDB(t, path, opts)
	ctx := context.Background()
	fillAndPruneLineage(t, db, 3000, 100)
	freeBefore := lineagePragmaInt(t, db.db, "freelist_count")

	holder := rawLineageDB(t, path)
	hconn, err := holder.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hconn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	released := false
	release := func() {
		if !released {
			released = true
			_, _ = hconn.ExecContext(ctx, `ROLLBACK`)
			_ = hconn.Close()
		}
	}
	t.Cleanup(release)

	now := lineageTestEpoch.Add(31 * 24 * time.Hour)
	res, err := db.compact(ctx, now)
	if err != nil {
		t.Fatalf("compact under a held write lock = %v", err)
	}
	if !res.due || res.ran || !res.skipped {
		t.Fatalf("compact under lock = %+v", res)
	}
	if err := db.apply(ctx, []lineageOp{{row: lineageRow{key: "late", parent: "p"}}}); err == nil || !lineageIsBusy(err) {
		t.Fatalf("apply under a held write lock = %v, want busy", err)
	}
	if db.writes.Load() != 2 || db.compactSkips.Load() != 1 {
		t.Fatalf("writes=%d skips=%d", db.writes.Load(), db.compactSkips.Load())
	}
	release()

	if got := lineagePragmaInt(t, db.db, "freelist_count"); got != freeBefore {
		t.Fatalf("skipped pass changed freelist_count %d -> %d", freeBefore, got)
	}
	if got := lineageMeta(t, db.db, "last_compact"); got != strconv.FormatInt(lineageTestEpoch.UnixNano(), 10) {
		t.Fatalf("skipped pass stamped last_compact %q", got)
	}
	if err := db.apply(ctx, []lineageOp{{row: lineageRow{key: "late", parent: "p"}}}); err != nil {
		t.Fatalf("apply after release: %v", err)
	}
	res, err = db.compact(ctx, now)
	if err != nil || !res.ran || res.freeAfter >= freeBefore {
		t.Fatalf("compact after release = %+v, %v", res, err)
	}
}
