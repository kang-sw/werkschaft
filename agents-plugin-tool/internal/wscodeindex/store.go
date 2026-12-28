package wscodeindex

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"

	"github.com/kang-sw/devenv/internal/wssqlite"
	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// storeFileName is the per-clone index inside the layout's shared directory.
// It is regenerable: deleting it only costs a cold re-index.
const storeFileName = "code-index.sqlite"

// storeSchemaVersion is recorded in meta.schema_version. A database written by
// a newer schema is refused rather than migrated down.
const storeSchemaVersion = 1

// extractorVersion changes whenever extraction output for the same bytes can
// change; it is part of every parser version.
const extractorVersion = "extractor-v2"

// parserVersionPrefix is shared by every current parser version. Rows whose
// parser_version lacks it were written by another engine or extractor.
const parserVersionPrefix = "gotreesitter@" + grammarModuleVersion + "+" + extractorVersion + "+"

// parserVersion keys extraction output for one grammar. The language suffix
// keeps identical bytes at a .ts and a .js path apart, since each grammar
// yields different symbols for the same blob. A per-language revision
// (parserRevisions) follows it, so one language's extractor change
// re-extracts only that language's blobs.
func parserVersion(lang string) string {
	revision, ok := parserRevisions[lang]
	if !ok {
		revision = defaultParserRevision
	}
	return parserVersionPrefix + lang + revision
}

// defaultParserRevision is the revision of every language without its own
// entry in parserRevisions. Generation 1 was the empty suffix; +r2 records
// blobs.truncated.
const defaultParserRevision = "+r2"

// parserRevisions is "+r<N>" for a language whose extraction changed more
// often than defaultParserRevision under the current extractorVersion. Bump
// a language here instead of extractorVersion when no other language changed.
var parserRevisions = map[string]string{
	// +r2 was the dedicated C/C++ extractor, +r3 records blobs.truncated, +r4
	// ends spans at their own "}" and drops class-body macro calls. cpp +r5
	// drops macro calls that swallowed a stray "}" in error recovery.
	"c":   "+r4",
	"cpp": "+r5",
	// +r2 added Meta["fields"] to type rows, +r3 records blobs.truncated.
	"go":         "+r3",
	"javascript": "+r3",
	"rust":       "+r3",
	"tsx":        "+r3",
	"typescript": "+r3",
}

const (
	storeBusyTimeoutMillis = 5000
	storeJournalSizeLimit  = 64 << 20
	storeMaxOpenConns      = 4
	storeMaxIdleConns      = 2
	// storeCacheSizeKiB is each connection's page cache in KiB (a negative
	// cache_size). The 2 MB default thrashes on FTS scans of a large index;
	// at storeMaxOpenConns the bound is about 80 MiB per clone store.
	storeCacheSizeKiB = 20000
)

var errStoreNewerSchema = errors.New("code index was written by a newer ws version")

// storeSchema creates the index. blobs and symbols are immutable and keyed by
// (blob_oid, parser_version); worktrees and worktree_files are the mutable
// per-worktree snapshot that scopes every query. symbols_fts is an external
// content trigram index kept in step by the insert and delete triggers;
// symbols are never updated in place. blobs.truncated (an extraction bound
// left symbols out) joined schema version 1 later: addTruncatedColumn adds it
// to older databases, and its default serves writers that do not name it.
const storeSchema = `
CREATE TABLE IF NOT EXISTS meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS blobs (
  blob_oid       TEXT NOT NULL,
  parser_version TEXT NOT NULL,
  lang           TEXT NOT NULL,
  has_error      INTEGER NOT NULL DEFAULT 0,
  tier1          INTEGER NOT NULL DEFAULT 0,
  tier2          INTEGER NOT NULL DEFAULT 0,
  tier3          INTEGER NOT NULL DEFAULT 0,
  truncated      INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (blob_oid, parser_version)
);
CREATE TABLE IF NOT EXISTS symbols (
  id             INTEGER PRIMARY KEY,
  blob_oid       TEXT NOT NULL,
  parser_version TEXT NOT NULL,
  kind           TEXT NOT NULL,
  tier           INTEGER NOT NULL,
  name           TEXT NOT NULL,
  qname          TEXT NOT NULL,
  sig            TEXT NOT NULL,
  start_line     INTEGER NOT NULL CHECK (start_line >= 1),
  end_line       INTEGER NOT NULL CHECK (end_line >= start_line),
  meta           TEXT
);
CREATE INDEX IF NOT EXISTS symbols_blob ON symbols(blob_oid, parser_version, tier, start_line);
CREATE VIRTUAL TABLE IF NOT EXISTS symbols_fts USING fts5(
  name, qname, sig,
  content='symbols', content_rowid='id',
  tokenize='trigram'
);
CREATE TRIGGER IF NOT EXISTS symbols_fts_ai AFTER INSERT ON symbols BEGIN
  INSERT INTO symbols_fts(rowid, name, qname, sig) VALUES (new.id, new.name, new.qname, new.sig);
END;
CREATE TRIGGER IF NOT EXISTS symbols_fts_ad AFTER DELETE ON symbols BEGIN
  INSERT INTO symbols_fts(symbols_fts, rowid, name, qname, sig) VALUES ('delete', old.id, old.name, old.qname, old.sig);
END;
CREATE TABLE IF NOT EXISTS worktrees (
  id        INTEGER PRIMARY KEY,
  root      TEXT NOT NULL UNIQUE,
  revision  TEXT NOT NULL,
  head_oid  TEXT,
  last_seen INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS worktree_files (
  worktree_id    INTEGER NOT NULL,
  path           TEXT NOT NULL,
  blob_oid       TEXT NOT NULL,
  parser_version TEXT NOT NULL,
  dirty          INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (worktree_id, path)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS worktree_files_blob ON worktree_files(blob_oid, parser_version, worktree_id);
`

// Mapping writer SQL. The indexer runs these on the per-clone single writer;
// blob rows and the mapping that references them commit in one transaction
// (insertBlob, then mapFileSQL), so a GC sweep never sees a parsed blob
// without its mapping. Every such transaction first claims the worktree
// row (claimWorktree in integrity.go).
const (
	// mapFileSQL maps a worktree-relative, '/'-separated path to a blob under
	// parserVersion(lang). Args: worktree_id, path, blob_oid, parser_version,
	// dirty. It inserts only when that blob row exists, so a mapping never
	// points at a blob another process's sweep removed, and it leaves an
	// unchanged row untouched. Zero rows affected means unchanged or missing;
	// blobExistsSQL in the same transaction tells them apart, and a missing
	// blob is parsed and inserted before mapping again.
	mapFileSQL = `INSERT INTO worktree_files(worktree_id, path, blob_oid, parser_version, dirty)
SELECT ?1, ?2, ?3, ?4, ?5 WHERE EXISTS (SELECT 1 FROM blobs WHERE blob_oid = ?3 AND parser_version = ?4)
ON CONFLICT(worktree_id, path) DO UPDATE SET
  blob_oid = excluded.blob_oid, parser_version = excluded.parser_version, dirty = excluded.dirty
WHERE blob_oid <> excluded.blob_oid OR parser_version <> excluded.parser_version OR dirty <> excluded.dirty`

	// unmapFileSQL drops a deleted or now-unindexed path. Args: worktree_id, path.
	unmapFileSQL = `DELETE FROM worktree_files WHERE worktree_id = ? AND path = ?`

	// blobExistsSQL selects 1 when a blob row exists. Args: blob_oid, parser_version.
	blobExistsSQL = `SELECT 1 FROM blobs WHERE blob_oid = ? AND parser_version = ?`
)

// storeDSN applies the pragmas on every pooled connection so a reconnect
// never drops them. busy_timeout comes first so the WAL switch waits out a
// contending process; _txlock=immediate takes the write lock at BEGIN, so a
// writer never fails a read-to-write upgrade against another process.
// temp_store=MEMORY keeps the query's bounded top-N sorter off temp files.
// cache_size keeps hot FTS and mapping pages resident per connection;
// mmap_size stays at its default so no file mapping is held open.
func storeDSN(path string) string {
	return wssqlite.FileURI(path) + fmt.Sprintf(
		"?_pragma=busy_timeout(%d)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=journal_size_limit(%d)&_pragma=temp_store(MEMORY)&_pragma=cache_size(-%d)&_txlock=immediate",
		storeBusyTimeoutMillis, storeJournalSizeLimit, storeCacheSizeKiB)
}

// checkpointStore runs one best-effort wal_checkpoint(TRUNCATE) outside any
// transaction, so a bulk write does not leave a large WAL that every later
// read must search. It runs with busy_timeout 0 on its own connection: a
// reader or writer in any process makes it return busy at once instead of
// holding the write lock while it waits, and a busy or failed checkpoint is
// ignored (the WAL is then reset by a later automatic checkpoint). The
// connection's busy_timeout is restored before it returns to the pool, or
// the connection is discarded.
func checkpointStore(ctx context.Context, db *sql.DB) {
	if ctx.Err() != nil {
		return
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA busy_timeout = 0`); err != nil {
		discardConn(conn)
		return
	}
	var busy, log, done int
	_ = conn.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &log, &done)
	if _, err := conn.ExecContext(context.Background(), fmt.Sprintf(`PRAGMA busy_timeout = %d`, storeBusyTimeoutMillis)); err != nil {
		discardConn(conn)
	}
}

// discardConn marks conn bad so database/sql closes it instead of pooling it
// with altered pragmas.
func discardConn(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
}

// openStore opens (creating when absent) sharedDir/code-index.sqlite. The
// directory must be on a local filesystem; SMB, NFS, other network mounts,
// UNC paths and mapped network drives are refused before SQLite runs.
func openStore(ctx context.Context, sharedDir string) (*sql.DB, error) {
	if sharedDir == "" {
		return nil, errors.New("wscodeindex: empty shared directory")
	}
	if err := os.MkdirAll(sharedDir, 0o700); err != nil {
		return nil, fmt.Errorf("wscodeindex: create shared directory: %w", err)
	}
	if err := checkLocalFS(sharedDir); err != nil {
		return nil, err
	}
	path := filepath.Join(sharedDir, storeFileName)
	// Fix the creation mode before SQLite opens the file. Windows keeps its
	// inherited ACL and must not hold an extra handle.
	if runtime.GOOS != "windows" {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, fmt.Errorf("wscodeindex: create index: %w", err)
		}
		if err := f.Close(); err != nil {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite", storeDSN(path))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(storeMaxOpenConns)
	db.SetMaxIdleConns(storeMaxIdleConns)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	if err := initStore(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func initStore(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("wscodeindex: init index: %w", err)
	}
	defer tx.Rollback()
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'meta'`).Scan(&exists); err != nil {
		return fmt.Errorf("wscodeindex: init index: %w", err)
	}
	if exists > 0 {
		var raw string
		err := tx.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("wscodeindex: read schema version: %w", err)
		}
		if err == nil {
			v, perr := strconv.Atoi(raw)
			if perr != nil || v > storeSchemaVersion {
				return fmt.Errorf("wscodeindex: schema version %q: %w", raw, errStoreNewerSchema)
			}
		}
	}
	if _, err := tx.ExecContext(ctx, storeSchema); err != nil {
		return fmt.Errorf("wscodeindex: create schema: %w", err)
	}
	if err := addTruncatedColumn(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO meta(key, value) VALUES ('schema_version', ?) ON CONFLICT(key) DO NOTHING`,
		strconv.Itoa(storeSchemaVersion)); err != nil {
		return fmt.Errorf("wscodeindex: record schema version: %w", err)
	}
	return tx.Commit()
}

// addTruncatedColumn adds blobs.truncated to a database created before it.
// tx holds the write lock from its BEGIN (_txlock=immediate), so of several
// processes opening the store at once one adds the column and the others,
// which look only after it commits, find it.
func addTruncatedColumn(ctx context.Context, tx *sql.Tx) error {
	var found int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM pragma_table_info('blobs') WHERE name = 'truncated'`).Scan(&found); err != nil {
		return fmt.Errorf("wscodeindex: read blob columns: %w", err)
	}
	if found > 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `ALTER TABLE blobs ADD COLUMN truncated INTEGER NOT NULL DEFAULT 0`); err != nil {
		return fmt.Errorf("wscodeindex: add truncated column: %w", err)
	}
	return nil
}

// insertBlob records one parsed blob under parserVersion(lang) with its
// symbols, tier counts, and extract's two flags, inside the caller's
// transaction. It is idempotent: an existing (blob_oid, parser_version) row
// is left untouched and its symbols are not inserted again. Tier 3 is a
// query-time text fallback and is stored as 0.
func insertBlob(ctx context.Context, tx *sql.Tx, oid, lang string, symbols []Symbol, hasError, truncated bool) error {
	if oid == "" || lang == "" {
		return errors.New("wscodeindex: insert blob: empty blob oid or language")
	}
	tier1, tier2 := 0, 0
	for i := range symbols {
		switch symbols[i].Tier {
		case tierConfirmed:
			tier1++
		case tierCandidate:
			tier2++
		default:
			return fmt.Errorf("wscodeindex: insert blob %s: symbol %q has tier %d", oid, symbols[i].QName, symbols[i].Tier)
		}
	}
	version := parserVersion(lang)
	res, err := tx.ExecContext(ctx, `INSERT INTO blobs(blob_oid, parser_version, lang, has_error, tier1, tier2, tier3, truncated)
VALUES (?, ?, ?, ?, ?, ?, 0, ?) ON CONFLICT(blob_oid, parser_version) DO NOTHING`,
		oid, version, lang, boolInt(hasError), tier1, tier2, boolInt(truncated))
	if err != nil {
		return fmt.Errorf("wscodeindex: insert blob %s: %w", oid, err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return nil
	}
	if len(symbols) == 0 {
		return nil
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO symbols(blob_oid, parser_version, kind, tier, name, qname, sig, start_line, end_line, meta)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("wscodeindex: insert symbols: %w", err)
	}
	defer stmt.Close()
	for i := range symbols {
		s := &symbols[i]
		var meta any
		if len(s.Meta) > 0 {
			b, err := json.Marshal(s.Meta)
			if err != nil {
				return fmt.Errorf("wscodeindex: encode meta of %q: %w", s.QName, err)
			}
			meta = string(b)
		}
		if _, err := stmt.ExecContext(ctx, oid, version, s.Kind, s.Tier, s.Name, s.QName, s.Sig, s.Start, s.End, meta); err != nil {
			return fmt.Errorf("wscodeindex: insert symbol %q of %s: %w", s.QName, oid, err)
		}
	}
	return nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
