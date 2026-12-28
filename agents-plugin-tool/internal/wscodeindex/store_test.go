package wscodeindex

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func openTestStore(t *testing.T) *sql.DB {
	t.Helper()
	dir := t.TempDir()
	db, err := openStore(context.Background(), dir)
	if err != nil {
		t.Fatalf("openStore: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func sym(kind, name, qname, sig string, start, end, tier int) Symbol {
	return Symbol{Kind: kind, Name: name, QName: qname, Sig: sig, Start: start, End: end, Tier: tier}
}

func seedBlob(t *testing.T, db *sql.DB, oid, lang string, syms ...Symbol) {
	t.Helper()
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := insertBlob(ctx, tx, oid, lang, syms, false, false); err != nil {
		t.Fatalf("insertBlob %s: %v", oid, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// seedRawBlob writes a blob under an arbitrary parser version, such as one
// left by an older extractor.
func seedRawBlob(t *testing.T, db *sql.DB, oid, version string, syms ...Symbol) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO blobs(blob_oid, parser_version, lang, tier1) VALUES (?, ?, 'go', ?)`, oid, version, len(syms)); err != nil {
		t.Fatal(err)
	}
	for _, s := range syms {
		if _, err := db.Exec(`INSERT INTO symbols(blob_oid, parser_version, kind, tier, name, qname, sig, start_line, end_line)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, oid, version, s.Kind, s.Tier, s.Name, s.QName, s.Sig, s.Start, s.End); err != nil {
			t.Fatal(err)
		}
	}
}

func seedWorktree(t *testing.T, db *sql.DB, root string) int64 {
	t.Helper()
	var id int64
	if err := db.QueryRow(`INSERT INTO worktrees(root, revision, head_oid, last_seen) VALUES (?, ?, 'head0', 1)
ON CONFLICT(root) DO UPDATE SET last_seen = excluded.last_seen RETURNING id`, root, newRevision()).Scan(&id); err != nil {
		t.Fatalf("upsert worktree %s: %v", root, err)
	}
	return id
}

func mapPath(t *testing.T, db *sql.DB, wt int64, path, oid, lang string, dirty bool) {
	t.Helper()
	res, err := db.Exec(mapFileSQL, wt, path, oid, parserVersion(lang), boolInt(dirty))
	if err != nil {
		t.Fatalf("map %s: %v", path, err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		t.Fatalf("map %s affected %d rows, want 1", path, n)
	}
}

func countRows(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

func TestStoreOpenPragmasPerConnection(t *testing.T) {
	ctx := context.Background()
	db := openTestStore(t)
	// Hold two pooled connections at once so each runs the DSN pragmas.
	conns := make([]*sql.Conn, 2)
	for i := range conns {
		c, err := db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		conns[i] = c
	}
	for i, c := range conns {
		var mode string
		var busy, syncMode, tempStore int
		if err := c.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode); err != nil {
			t.Fatal(err)
		}
		if err := c.QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&busy); err != nil {
			t.Fatal(err)
		}
		if err := c.QueryRowContext(ctx, `PRAGMA synchronous`).Scan(&syncMode); err != nil {
			t.Fatal(err)
		}
		if err := c.QueryRowContext(ctx, `PRAGMA temp_store`).Scan(&tempStore); err != nil {
			t.Fatal(err)
		}
		if mode != "wal" || busy != storeBusyTimeoutMillis || syncMode != 1 || tempStore != 2 {
			t.Fatalf("conn %d: journal_mode=%s busy_timeout=%d synchronous=%d temp_store=%d", i, mode, busy, syncMode, tempStore)
		}
	}
}

func TestStoreReopenAndNewerSchema(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := openStore(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	seedBlob(t, db, "b1", "go", sym(kindFn, "F", "F", "func F()", 1, 1, tierConfirmed))
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = openStore(ctx, dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if n := countRows(t, db, `SELECT count(*) FROM symbols`); n != 1 {
		t.Fatalf("symbols after reopen = %d, want 1", n)
	}
	if _, err := db.Exec(`UPDATE meta SET value = '99' WHERE key = 'schema_version'`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = openStore(ctx, dir)
	if err == nil {
		db.Close()
		t.Fatal("open accepted a newer schema")
	}
	if !errors.Is(err, errStoreNewerSchema) {
		t.Fatalf("open newer schema: %v", err)
	}
}

func TestStoreParserVersionPerLanguage(t *testing.T) {
	ts, js := parserVersion("typescript"), parserVersion("javascript")
	if ts == js || !strings.HasPrefix(ts, parserVersionPrefix) || !strings.HasPrefix(js, parserVersionPrefix) {
		t.Fatalf("parser versions %q %q", ts, js)
	}
	if !strings.Contains(ts, grammarModuleVersion) || !strings.Contains(ts, extractorVersion) {
		t.Fatalf("parser version %q lacks engine or extractor version", ts)
	}
}

// TestStoreExtractorV1RowsAreStale pins the extractor-v2 invalidation: rows
// written by the extractor-v1 loader, which skipped the grammar runtime's
// post-decode repairs, are not current, so the refresh re-extracts their
// blobs and the sweep drops the old rows.
func TestStoreExtractorV1RowsAreStale(t *testing.T) {
	v1 := "gotreesitter@" + grammarModuleVersion + "+extractor-v1+go"
	if strings.HasPrefix(v1, parserVersionPrefix) {
		t.Fatalf("extractor-v1 version %q matches the current prefix %q", v1, parserVersionPrefix)
	}
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	seedRawBlob(t, db, "o1", v1, sym(kindFn, "Old", "Old", "", 1, 1, tierConfirmed))
	if _, err := db.Exec(`INSERT INTO worktree_files VALUES (?, 'a.go', 'o1', ?, 0)`, wt, v1); err != nil {
		t.Fatal(err)
	}
	// The refresh's existence check misses, so the blob is parsed again, and
	// until then no current mapping can point at it.
	if err := db.QueryRow(blobExistsSQL, "o1", parserVersion("go")).Scan(new(int)); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("extractor-v1 blob counts as current: %v", err)
	}
	res, err := db.Exec(mapFileSQL, wt, "a.go", "o1", parserVersion("go"), 0)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := res.RowsAffected(); n != 0 {
		t.Fatal("mapped the current version onto an extractor-v1 blob")
	}
	seedBlob(t, db, "o1", "go", sym(kindFn, "New", "New", "", 1, 1, tierConfirmed))
	mapPath(t, db, wt, "a.go", "o1", "go", false)
	sweepAll(t, db, []string{"/w/a"}, gcLimits{rows: gcBatchRows, blobs: gcBatchBlobs}, 50)
	if blobExists(t, db, "o1", v1) || !blobExists(t, db, "o1", parserVersion("go")) {
		t.Fatal("sweep kept the extractor-v1 blob or dropped the re-extracted one")
	}
}

func TestStoreInsertBlobIdempotentCounts(t *testing.T) {
	ctx := context.Background()
	db := openTestStore(t)
	first := []Symbol{
		sym(kindType, "Server", "Server", "type Server struct", 1, 9, tierConfirmed),
		sym(kindMethod, "Close", "Server::Close", "func (s *Server) Close() error", 11, 20, tierConfirmed),
		sym(kindFn, "Broken", "Broken", "func Broken(", 22, 22, tierCandidate),
	}
	first[1].Meta = map[string]any{"doc_lines": float64(2)}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := insertBlob(ctx, tx, "oid1", "go", first, true, false); err != nil {
		t.Fatal(err)
	}
	// A repeat in the same transaction and a later one are no-ops.
	if err := insertBlob(ctx, tx, "oid1", "go", first[:1], false, true); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	seedBlob(t, db, "oid1", "go", first[:1]...)
	var hasErr, t1, t2, t3, truncated int
	if err := db.QueryRow(`SELECT has_error, tier1, tier2, tier3, truncated FROM blobs WHERE blob_oid = 'oid1' AND parser_version = ?`,
		parserVersion("go")).Scan(&hasErr, &t1, &t2, &t3, &truncated); err != nil {
		t.Fatal(err)
	}
	if hasErr != 1 || t1 != 2 || t2 != 1 || t3 != 0 || truncated != 0 {
		t.Fatalf("blob row has_error=%d tier1=%d tier2=%d tier3=%d truncated=%d", hasErr, t1, t2, t3, truncated)
	}
	if n := countRows(t, db, `SELECT count(*) FROM symbols`); n != 3 {
		t.Fatalf("symbols = %d, want 3", n)
	}
	if n := countRows(t, db, `SELECT count(*) FROM symbols_fts WHERE symbols_fts MATCH '"Close"'`); n != 1 {
		t.Fatalf("fts rows for Close = %d, want 1", n)
	}
	// The same bytes under another language are a separate blob row.
	seedBlob(t, db, "oid1", "python", sym(kindFn, "py", "py", "def py()", 1, 1, tierConfirmed))
	if n := countRows(t, db, `SELECT count(*) FROM blobs WHERE blob_oid = 'oid1'`); n != 2 {
		t.Fatalf("blob rows for oid1 = %d, want 2", n)
	}
	// An invalid tier rolls the whole blob back.
	tx, err = db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := insertBlob(ctx, tx, "bad", "go", []Symbol{sym(kindFn, "X", "X", "", 1, 1, 3)}, false, false); err == nil {
		t.Fatal("insertBlob accepted tier 3")
	}
	_ = tx.Rollback()
	if n := countRows(t, db, `SELECT count(*) FROM blobs WHERE blob_oid = 'bad'`); n != 0 {
		t.Fatalf("rolled back blob persisted")
	}
	if _, err := db.Exec(`INSERT INTO symbols_fts(symbols_fts) VALUES ('integrity-check')`); err != nil {
		t.Fatalf("fts integrity: %v", err)
	}
}

func TestStoreMapFileRequiresBlob(t *testing.T) {
	db := openTestStore(t)
	wt := seedWorktree(t, db, "/w/a")
	res, err := db.Exec(mapFileSQL, wt, "a.go", "missing", parserVersion("go"), 0)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := res.RowsAffected(); n != 0 {
		t.Fatalf("mapped a missing blob")
	}
	if err := db.QueryRow(blobExistsSQL, "missing", parserVersion("go")).Scan(new(int)); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("blobExists missing: %v", err)
	}
	seedBlob(t, db, "o1", "go")
	seedBlob(t, db, "o2", "go")
	mapPath(t, db, wt, "a.go", "o1", "go", false)
	// An unchanged mapping writes nothing; a changed one updates in place.
	res, err = db.Exec(mapFileSQL, wt, "a.go", "o1", parserVersion("go"), 0)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := res.RowsAffected(); n != 0 {
		t.Fatalf("unchanged mapping affected %d rows", n)
	}
	mapPath(t, db, wt, "a.go", "o2", "go", true)
	var oid string
	var dirty int
	if err := db.QueryRow(`SELECT blob_oid, dirty FROM worktree_files WHERE worktree_id = ? AND path = 'a.go'`, wt).Scan(&oid, &dirty); err != nil {
		t.Fatal(err)
	}
	if oid != "o2" || dirty != 1 {
		t.Fatalf("mapping = %s dirty=%d", oid, dirty)
	}
	if _, err := db.Exec(unmapFileSQL, wt, "a.go"); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, db, `SELECT count(*) FROM worktree_files`); n != 0 {
		t.Fatalf("unmap left %d rows", n)
	}
	if again := seedWorktree(t, db, "/w/a"); again != wt {
		t.Fatalf("upsert worktree id changed %d -> %d", wt, again)
	}
}

func TestStoreCacheSizePerConnection(t *testing.T) {
	ctx := context.Background()
	db := openTestStore(t)
	// Every pooled connection runs the DSN pragmas, so hold the whole pool.
	conns := make([]*sql.Conn, storeMaxOpenConns)
	for i := range conns {
		c, err := db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		conns[i] = c
	}
	for i, c := range conns {
		var cacheSize, mmapSize int64
		if err := c.QueryRowContext(ctx, `PRAGMA cache_size`).Scan(&cacheSize); err != nil {
			t.Fatal(err)
		}
		if err := c.QueryRowContext(ctx, `PRAGMA mmap_size`).Scan(&mmapSize); err != nil {
			t.Fatal(err)
		}
		if cacheSize != -storeCacheSizeKiB || mmapSize != 0 {
			t.Fatalf("conn %d: cache_size=%d mmap_size=%d, want %d and 0", i, cacheSize, mmapSize, -storeCacheSizeKiB)
		}
	}
	if storeCacheSizeKiB != 20000 || storeMaxOpenConns != 4 {
		t.Fatalf("cache bound %d KiB x %d connections changed", storeCacheSizeKiB, storeMaxOpenConns)
	}
}

func TestStoreSchemaVersionOne(t *testing.T) {
	ctx := context.Background()
	if storeSchemaVersion != 1 || storeFileName != "code-index.sqlite" {
		t.Fatalf("schema version %d file %q", storeSchemaVersion, storeFileName)
	}
	dir := t.TempDir()
	for open := 0; open < 2; open++ {
		db, err := openStore(ctx, dir)
		if err != nil {
			t.Fatalf("open %d: %v", open, err)
		}
		var v string
		if err := db.QueryRow(`SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		if v != "1" {
			t.Fatalf("open %d: schema_version %q, want 1", open, v)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, storeFileName)); err != nil {
		t.Fatalf("store file: %v", err)
	}
}

// walSize is the size of the store's WAL file; a missing file counts as
// empty.
func walSize(t *testing.T, sharedDir string) int64 {
	t.Helper()
	fi, err := os.Stat(filepath.Join(sharedDir, storeFileName+"-wal"))
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return fi.Size()
}

func TestStoreCheckpointTruncatesWAL(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := openStore(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	seedBlob(t, db, "b1", "go", sym(kindFn, "F", "F", "func F()", 1, 1, tierConfirmed))
	if walSize(t, dir) == 0 {
		t.Fatal("a commit left an empty WAL")
	}

	// A reader holding an older snapshot makes the checkpoint return busy at
	// once (busy_timeout 0), leaving the WAL in place.
	reader, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reader.ExecContext(ctx, `BEGIN DEFERRED`); err != nil {
		t.Fatal(err)
	}
	if n := 0; reader.QueryRowContext(ctx, `SELECT count(*) FROM symbols`).Scan(&n) != nil || n != 1 {
		t.Fatalf("reader snapshot: %d symbols", n)
	}
	seedBlob(t, db, "b2", "go", sym(kindFn, "G", "G", "func G()", 1, 1, tierConfirmed))
	checkpointStore(ctx, db)
	if walSize(t, dir) == 0 {
		t.Fatal("checkpoint truncated the WAL under a live reader")
	}
	// The checkpoint connection went back to the pool with busy_timeout
	// restored: every other pooled connection still waits 5000 ms.
	others := make([]*sql.Conn, storeMaxOpenConns-1)
	for i := range others {
		c, err := db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		others[i] = c
		var busy int
		if err := c.QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&busy); err != nil {
			t.Fatal(err)
		}
		if busy != storeBusyTimeoutMillis {
			t.Fatalf("pooled conn %d: busy_timeout %d after a busy checkpoint", i, busy)
		}
	}
	for _, c := range others {
		_ = c.Close()
	}
	if _, err := reader.ExecContext(ctx, `ROLLBACK`); err != nil {
		t.Fatal(err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}

	// Without readers the checkpoint resets the WAL to zero bytes.
	checkpointStore(ctx, db)
	if n := walSize(t, dir); n != 0 {
		t.Fatalf("WAL holds %d bytes after an uncontended checkpoint", n)
	}
	if n := countRows(t, db, `SELECT count(*) FROM symbols`); n != 2 {
		t.Fatalf("symbols after checkpoint = %d, want 2", n)
	}
	// A cancelled context skips the checkpoint.
	seedBlob(t, db, "b3", "go", sym(kindFn, "H", "H", "func H()", 1, 1, tierConfirmed))
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	checkpointStore(cancelled, db)
	if walSize(t, dir) == 0 {
		t.Fatal("a cancelled checkpoint truncated the WAL")
	}
}

// TestStoreBulkRefreshTruncatesWAL pins where the refresh checkpoints: a
// cold refresh that flushes a full write batch leaves an empty WAL, while a
// small cold refresh and an incremental refresh leave theirs to SQLite.
func TestStoreBulkRefreshTruncatesWAL(t *testing.T) {
	clock := useFakeClock(t)
	h := newManagerHarness(t, managerConfig{}, "go")
	files := map[string]string{}
	for i := 0; i <= writeBatchBlobs; i++ { // writeBatchBlobs+1 distinct blobs
		files[fmt.Sprintf("p/f%03d.go", i)] = fmt.Sprintf("package p\n\nfunc F%03d() {}\n", i)
	}
	bulk := newGitRepo(t, files)
	opts := h.opts(bulk)
	if got := h.search(opts, "F000"); got.Confirmed != 1 {
		t.Fatalf("bulk search: %+v", got)
	}
	if n := walSize(t, h.shared); n != 0 {
		t.Fatalf("bulk cold refresh left %d WAL bytes", n)
	}

	// An incremental refresh of the same clone writes without a checkpoint.
	bulk.write("p/f000.go", "package p\n\nfunc F000() {}\n\nfunc Extra() {}\n")
	clock.advance(snapshotTTL)
	if got := h.search(opts, "Extra"); got.Confirmed != 1 {
		t.Fatalf("incremental search: %+v", got)
	}
	if walSize(t, h.shared) == 0 {
		t.Fatal("incremental refresh checkpointed the WAL")
	}

	// A small cold refresh of another clone flushes no full batch.
	small := newGitRepo(t, map[string]string{"a.go": "package a\n\nfunc Alpha() {}\n"})
	smallOpts := h.opts(small)
	smallOpts.SharedDir = filepath.Join(t.TempDir(), "small-shared")
	if got := h.search(smallOpts, "Alpha"); got.Confirmed != 1 {
		t.Fatalf("small search: %+v", got)
	}
	if walSize(t, smallOpts.SharedDir) == 0 {
		t.Fatal("small cold refresh checkpointed the WAL")
	}
}

func TestStoreParserVersionFieldsRevisionAndMetaRoundTrip(t *testing.T) {
	t.Parallel()
	for _, lang := range []string{"go", "typescript", "tsx", "javascript", "rust"} {
		if got, want := parserVersion(lang), parserVersionPrefix+lang+"+r3"; got != want {
			t.Errorf("parserVersion(%q) = %q, want %q", lang, got, want)
		}
	}
	if got, want := parserVersion("python"), parserVersionPrefix+"python+r2"; got != want {
		t.Errorf("parserVersion(python) = %q, want %q", got, want)
	}

	db := openTestStore(t)
	row := sym(kindType, "S", "S", "type S struct", 1, 3, 1)
	row.Meta = map[string]any{"fields": "a int, b []struct{...}, +2 more"}
	seedBlob(t, db, "oid", "go", row)
	var raw string
	if err := db.QueryRow(`SELECT meta FROM symbols WHERE blob_oid = 'oid'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, row.Meta) {
		t.Fatalf("meta = %v, want %v", got, row.Meta)
	}
}

// storeBlobsV057 is the blobs table as v0.57.0 creates it, and
// insertBlobV057 the way that version writes to it.
const (
	storeBlobsV057 = `
CREATE TABLE blobs (
  blob_oid       TEXT NOT NULL,
  parser_version TEXT NOT NULL,
  lang           TEXT NOT NULL,
  has_error      INTEGER NOT NULL DEFAULT 0,
  tier1          INTEGER NOT NULL DEFAULT 0,
  tier2          INTEGER NOT NULL DEFAULT 0,
  tier3          INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (blob_oid, parser_version)
)`
	insertBlobV057 = `INSERT INTO blobs(blob_oid, parser_version, lang, has_error, tier1, tier2, tier3)
VALUES (?, ?, ?, ?, ?, ?, 0) ON CONFLICT(blob_oid, parser_version) DO NOTHING`
)

// A schema version 1 store without blobs.truncated gains it exactly once,
// however many processes open it at the same time, and the v0.57.0 process
// that still holds it open keeps reading and writing.
func TestStoreTruncatedColumnMigration(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	old, err := sql.Open("sqlite", storeDSN(filepath.Join(dir, storeFileName)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = old.Close() })
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := old.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	columns := func(db *sql.DB) string {
		t.Helper()
		var names string
		if err := db.QueryRow(`SELECT group_concat(name, ' ') FROM (SELECT name FROM pragma_table_info('blobs') ORDER BY cid)`).Scan(&names); err != nil {
			t.Fatal(err)
		}
		return names
	}
	exec(storeBlobsV057)
	exec(storeSchema) // the tables that did not change; blobs exists
	exec(`INSERT INTO meta(key, value) VALUES ('schema_version', '1')`)
	r2 := parserVersionPrefix + "go+r2"
	exec(insertBlobV057, "before", r2, "go", 1, 2, 0)
	if got := columns(old); strings.Contains(got, "truncated") {
		t.Fatalf("the old store already has the column: %s", got)
	}

	const openers = 8
	var (
		wg    sync.WaitGroup
		dbs   [openers]*sql.DB
		errs  [openers]error
		start = make(chan struct{})
	)
	for i := range openers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			dbs[i], errs[i] = openStore(ctx, dir)
		}()
	}
	close(start)
	wg.Wait()
	for i, db := range dbs {
		if errs[i] == nil {
			t.Cleanup(func() { _ = db.Close() })
		}
	}
	if err := errors.Join(errs[:]...); err != nil {
		t.Fatalf("simultaneous opens: %v", err)
	}
	want := columns(openTestStore(t))
	for i, db := range dbs {
		if got := columns(db); got != want {
			t.Fatalf("opener %d: columns %q, want those of a new store %q", i, got, want)
		}
	}
	db, err := openStore(ctx, dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var version string
	if err := db.QueryRow(`SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if got := columns(db); got != want || version != "1" {
		t.Fatalf("reopened: schema version %s, columns %q, want 1 and %q", version, got, want)
	}

	// The old process does not name the column: its rows count as whole.
	exec(insertBlobV057, "after", r2, "go", 0, 1, 0)
	var hasError bool
	var tier1, tier2 int
	if err := old.QueryRow(`SELECT has_error, tier1, tier2 FROM blobs WHERE blob_oid = 'before' AND parser_version = ?`, r2).
		Scan(&hasError, &tier1, &tier2); err != nil || !hasError || tier1 != 2 {
		t.Fatalf("old reader: has_error %v, tier1 %d, %v", hasError, tier1, err)
	}
	// The same bytes are extracted again under the new revision.
	if err := db.QueryRow(blobExistsSQL, "before", parserVersion("go")).Scan(new(int)); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("a v0.57.0 blob counts as current: %v", err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := insertBlob(ctx, tx, "before", "go", nil, false, true); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		oid, version        string
		hasError, truncated bool
	}{
		{"before", r2, true, false},
		{"after", r2, false, false},
		{"before", parserVersion("go"), false, true},
	} {
		var hasError, truncated bool
		if err := db.QueryRow(`SELECT has_error, truncated FROM blobs WHERE blob_oid = ? AND parser_version = ?`,
			row.oid, row.version).Scan(&hasError, &truncated); err != nil {
			t.Fatal(err)
		}
		if hasError != row.hasError || truncated != row.truncated {
			t.Errorf("%s %s: has_error %v, truncated %v; want %v, %v", row.oid, row.version, hasError, truncated, row.hasError, row.truncated)
		}
	}
}
