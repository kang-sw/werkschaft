package wsmailarchive

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wssqlite"
)

func mustOpen(t *testing.T, dir, override string) *Store {
	t.Helper()
	s, err := Open(dir, override)
	if err != nil {
		t.Fatalf("Open(%q, %q): %v", dir, override, err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func openTestStore(t *testing.T) *Store {
	t.Helper()
	return mustOpen(t, t.TempDir(), "")
}

// setLoosePerm widens the file mode so a refused Open can be proven not to
// have tightened it (POSIX only; Windows ACLs are covered in
// private_windows_test.go).
func setLoosePerm(t *testing.T, path string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// assertFileUntouched proves a refused Open left the file bytes, its POSIX
// mode, and its sidecar set exactly as they were.
func assertFileUntouched(t *testing.T, path string, before []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(before) {
		t.Fatal("refused Open mutated the file bytes")
	}
	for _, side := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + side); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("refused Open left a %s sidecar (err=%v)", side, err)
		}
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o644 {
			t.Fatalf("refused Open changed file mode to %v, want 0o644 unchanged", info.Mode().Perm())
		}
	}
}

// rawExec runs one statement against the archive file through a throwaway
// connection (the store handle must already be closed).
func rawExec(t *testing.T, path, stmt string, args ...any) {
	t.Helper()
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(context.Background(), stmt, args...); err != nil {
		t.Fatalf("raw exec %q: %v", stmt, err)
	}
}

func rawQueryString(t *testing.T, path, query string, args ...any) string {
	t.Helper()
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var out string
	if err := db.QueryRowContext(context.Background(), query, args...).Scan(&out); err != nil {
		t.Fatalf("raw query %q: %v", query, err)
	}
	return out
}

func TestOpenFreshAndAdoption(t *testing.T) {
	dir := t.TempDir()
	s := mustOpen(t, dir, "")
	wantPath := filepath.Join(dir, DefaultDBName)
	if s.Path() != wantPath {
		t.Fatalf("Path() = %q, want %q", s.Path(), wantPath)
	}
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
	blob, err := s.PutBlob(context.Background(), owner, strings.NewReader("adopt-me"), "text/plain", nil, "")
	if err != nil {
		t.Fatalf("PutBlob: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Checkpointed close: copy ONLY the closed main file (no -wal/-shm/
	// -journal) to a fresh directory; the copy alone must carry the blob.
	mainBytes, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatal(err)
	}
	copyDir := t.TempDir()
	copied := filepath.Join(copyDir, DefaultDBName)
	if err := os.WriteFile(copied, mainBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	reopened := mustOpen(t, "", copied)
	if _, body := readBlobAll(t, reopened, owner, blob.SHA256); string(body) != "adopt-me" {
		t.Fatalf("read back from copied main file = %q, want adopt-me (without re-putting)", body)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(copied + "-wal")
		if err != nil {
			t.Fatalf("stat WAL sidecar: %v", err)
		}
		if info.Mode().Perm()&0o077 != 0 {
			t.Fatalf("WAL sidecar mode = %v, want owner-only", info.Mode().Perm())
		}
	}
}

func TestOpenRequiresPath(t *testing.T) {
	if _, err := Open("", ""); err == nil {
		t.Fatal("Open with no dir and no override unexpectedly succeeded")
	}
}

func TestOpenSpecialPathAdoption(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "weird #1 %40 [archive] & co")
	override := filepath.Join(dir, DefaultDBName)
	s := mustOpen(t, "", override)
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
	blob, err := s.PutBlob(context.Background(), owner, strings.NewReader("special"), "", nil, "")
	if err != nil {
		t.Fatalf("PutBlob: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	reopened := mustOpen(t, "", override)
	if reopened.Path() != override {
		t.Fatalf("Path() = %q, want %q", reopened.Path(), override)
	}
	if _, ok, err := reopened.LookupBlob(context.Background(), owner, blob.SHA256); err != nil || !ok {
		t.Fatalf("LookupBlob after adoption = ok=%v err=%v", ok, err)
	}
}

func TestOpenRefusesForeignDatabaseUntouched(t *testing.T) {
	path := filepath.Join(t.TempDir(), DefaultDBName)
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE other_data (v TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO other_data VALUES ('keep-me')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	setLoosePerm(t, path)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open("", path); !errors.Is(err, ErrForeignDatabase) {
		t.Fatalf("Open foreign database = %v, want ErrForeignDatabase", err)
	}
	assertFileUntouched(t, path, before)

	db2, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	var metaCount int
	if err := db2.QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='mail_archive_meta'`).Scan(&metaCount); err != nil {
		t.Fatal(err)
	}
	if metaCount != 0 {
		t.Fatal("foreign database gained mail_archive_meta; refusal mutated it")
	}
	var kept string
	if err := db2.QueryRow(`SELECT v FROM other_data`).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if kept != "keep-me" {
		t.Fatalf("foreign row = %q, want keep-me", kept)
	}
}

func TestOpenRefusesNonSQLiteUntouched(t *testing.T) {
	path := filepath.Join(t.TempDir(), DefaultDBName)
	garbage := []byte("this is not a sqlite database at all, do not overwrite")
	if err := os.WriteFile(path, garbage, 0o600); err != nil {
		t.Fatal(err)
	}
	setLoosePerm(t, path)
	if _, err := Open("", path); !errors.Is(err, ErrCorruptArchive) {
		t.Fatalf("Open non-sqlite = %v, want ErrCorruptArchive", err)
	}
	assertFileUntouched(t, path, garbage)
}

func TestOpenRefusesNewerSchema(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.db.ExecContext(context.Background(),
		`UPDATE mail_archive_meta SET value = '99' WHERE key = 'schema_version'`); err != nil {
		t.Fatal(err)
	}
	path := s.Path()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Open("", path); !errors.Is(err, ErrNewerSchema) {
		t.Fatalf("Open newer schema = %v, want ErrNewerSchema", err)
	}
}

func TestOpenRefusesPreexistingEmptyAndIncomplete(t *testing.T) {
	makeRawDB := func(t *testing.T, path string, stmts ...string) {
		t.Helper()
		db, err := sql.Open("sqlite", wssqlite.FileURI(path))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		for _, stmt := range stmts {
			if _, err := db.ExecContext(context.Background(), stmt); err != nil {
				t.Fatalf("setup %q: %v", stmt, err)
			}
		}
	}
	cases := []struct {
		name  string
		setup func(t *testing.T) (path string, open func() error, want error)
	}{
		{
			name: "zero-byte override",
			setup: func(t *testing.T) (string, func() error, error) {
				path := filepath.Join(t.TempDir(), DefaultDBName)
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				return path, func() error { _, err := Open("", path); return err }, ErrCorruptArchive
			},
		},
		{
			name: "zero-byte default path",
			setup: func(t *testing.T) (string, func() error, error) {
				dir := t.TempDir()
				path := filepath.Join(dir, DefaultDBName)
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				return path, func() error { _, err := Open(dir, ""); return err }, ErrCorruptArchive
			},
		},
		{
			name: "unrelated empty sqlite",
			setup: func(t *testing.T) (string, func() error, error) {
				path := filepath.Join(t.TempDir(), DefaultDBName)
				makeRawDB(t, path, `CREATE TABLE scratch (v TEXT)`, `DROP TABLE scratch`)
				return path, func() error { _, err := Open("", path); return err }, ErrForeignDatabase
			},
		},
		{
			name: "meta-only version 1",
			setup: func(t *testing.T) (string, func() error, error) {
				path := filepath.Join(t.TempDir(), DefaultDBName)
				makeRawDB(t, path,
					`CREATE TABLE mail_archive_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
					`INSERT INTO mail_archive_meta VALUES ('schema_version', '1')`)
				return path, func() error { _, err := Open("", path); return err }, ErrCorruptArchive
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path, open, want := tc.setup(t)
			setLoosePerm(t, path)
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := open(); !errors.Is(err, want) {
				t.Fatalf("Open = %v, want %v", err, want)
			}
			assertFileUntouched(t, path, before)
		})
	}
}

func TestOpenValidV1ReopenDoesNotRewriteMeta(t *testing.T) {
	s := openTestStore(t)
	path := s.Path()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// '01' parses as version 1; a adopting open that rewrote meta would
	// normalize it to '1'. A valid v1 reopen must run no meta write.
	rawExec(t, path, `UPDATE mail_archive_meta SET value = '01' WHERE key = 'schema_version'`)
	reopened := mustOpen(t, "", path)
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	if got := rawQueryString(t, path, `SELECT value FROM mail_archive_meta WHERE key = 'schema_version'`); got != "01" {
		t.Fatalf("schema_version after valid-v1 reopen = %q, want untouched '01'", got)
	}
}

// copyLiveArchive copies the main file and WAL of a live archive into a
// fresh directory - the file pair a crash would leave behind - and returns
// the copied archive path and WAL size in bytes.
func copyLiveArchive(t *testing.T, src string) (string, int64) {
	t.Helper()
	mainBytes, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	walBytes, err := os.ReadFile(src + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), DefaultDBName)
	if err := os.WriteFile(dst, mainBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst+"-wal", walBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	return dst, int64(len(walBytes))
}

// prepareCrashStore disables autocheckpoint and shrinks the page cache so a
// large transaction deterministically spills frames into the WAL.
func prepareCrashStore(t *testing.T, s *Store) {
	t.Helper()
	for _, stmt := range []string{
		`PRAGMA wal_autocheckpoint=0`,
		`PRAGMA cache_size=16`,
		`PRAGMA cache_spill=ON`,
	} {
		if _, err := s.db.ExecContext(context.Background(), stmt); err != nil {
			t.Fatalf("crash fixture pragma %q: %v", stmt, err)
		}
	}
}

// beginUncommittedBlobTx inserts one blob row plus chunks of ChunkSize zero-
// pattern bytes inside a still-open transaction, forcing WAL spill.
func beginUncommittedBlobTx(t *testing.T, s *Store, sha string, chunks int) *sql.Tx {
	t.Helper()
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(context.Background(),
		`INSERT INTO mail_blobs(sha256, size_bytes, chunk_count, mime, created_at) VALUES (?, ?, ?, 'application/octet-stream', '2026-12-21T00:00:00.000000000Z')`,
		sha, chunks*ChunkSize, chunks); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	chunk := make([]byte, ChunkSize)
	for n := 0; n < chunks; n++ {
		for i := range chunk {
			chunk[i] = byte(n + 1)
		}
		if _, err := tx.ExecContext(context.Background(),
			`INSERT INTO mail_blob_chunks(sha256, chunk_no, data) VALUES (?, ?, ?)`, sha, n, chunk); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
	}
	return tx
}

func countArchiveRows(t *testing.T, s *Store, query string, args ...any) int {
	t.Helper()
	var n int
	if err := s.db.QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestOpenRecoversCrashBeforeCommitUncommittedWAL reproduces the crash that
// permanently disabled startup: a large attachment transaction spills
// uncommitted frames into the WAL and the process dies before commit. The
// strict snapshot helper rejects the uncommitted tail, but Open must accept
// the known archive (its schema is in the main file), let SQLite recovery
// discard the tail, and expose none of the uncommitted blob.
func TestOpenRecoversCrashBeforeCommitUncommittedWAL(t *testing.T) {
	dir := t.TempDir()
	s := mustOpen(t, dir, "")
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
	oldBlob, err := s.PutBlob(context.Background(), owner, strings.NewReader("old-committed-data"), "text/plain", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	path := s.Path()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s2 := mustOpen(t, dir, "")
	prepareCrashStore(t, s2)
	ghostSHA := strings.Repeat("ab", 32)
	tx := beginUncommittedBlobTx(t, s2, ghostSHA, 32)
	crashPath, walSize := copyLiveArchive(t, path)
	if walSize < 1<<20 {
		tx.Rollback()
		t.Fatalf("crash fixture WAL = %d bytes, want >1MiB of spilled frames", walSize)
	}
	// Fixture sanity: the strict snapshot helper does reject this WAL (the
	// original defect), so a passing Open below proves recovery no longer
	// depends on it for a known archive.
	if snap, snapErr := wssqlite.OpenReadOnlySnapshot(context.Background(), crashPath,
		wssqlite.SnapshotOptions{ExclusiveWALRetainedBytes: archiveJournalSizeLimit}); snapErr == nil {
		_ = snap.Close()
		tx.Rollback()
		t.Fatal("snapshot helper unexpectedly accepted an uncommitted WAL tail")
	}
	tx.Rollback() // the crashed writer never commits; the copy keeps the tail

	reopened := mustOpen(t, "", crashPath)
	if _, body := readBlobAll(t, reopened, owner, oldBlob.SHA256); string(body) != "old-committed-data" {
		t.Fatalf("old committed blob after recovery = %q, want old-committed-data", body)
	}
	if n := countArchiveRows(t, reopened, `SELECT COUNT(*) FROM mail_blobs WHERE sha256 = ?`, ghostSHA); n != 0 {
		t.Fatalf("uncommitted blob rows after recovery = %d, want 0 (no exposure)", n)
	}
	if n := countArchiveRows(t, reopened, `SELECT COUNT(*) FROM mail_blob_chunks WHERE sha256 = ?`, ghostSHA); n != 0 {
		t.Fatalf("uncommitted chunk rows after recovery = %d, want 0 (no exposure)", n)
	}
	if n := countArchiveRows(t, reopened, `SELECT COUNT(*) FROM mail_blobs WHERE sha256 = ?`, oldBlob.SHA256); n != 1 {
		t.Fatalf("old committed blob rows after recovery = %d, want 1", n)
	}
	if _, err := reopened.PutBlob(context.Background(), owner, strings.NewReader("after-recovery"), "", nil, ""); err != nil {
		t.Fatalf("PutBlob after crash recovery: %v", err)
	}
}

// TestOpenRecoversCommittedWALAfterCrash: committed WAL frames that were
// never checkpointed before the crash must survive recovery intact.
func TestOpenRecoversCommittedWALAfterCrash(t *testing.T) {
	dir := t.TempDir()
	s := mustOpen(t, dir, "")
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
	oldBlob, err := s.PutBlob(context.Background(), owner, strings.NewReader("old-committed-data"), "text/plain", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	path := s.Path()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s2 := mustOpen(t, dir, "")
	prepareCrashStore(t, s2)
	committedBlob, err := s2.PutBlob(context.Background(), owner, strings.NewReader("committed-in-wal"), "text/plain", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	crashPath, walSize := copyLiveArchive(t, path)
	if walSize == 0 {
		t.Fatal("crash fixture WAL is empty, want committed frames")
	}

	reopened := mustOpen(t, "", crashPath)
	if _, body := readBlobAll(t, reopened, owner, oldBlob.SHA256); string(body) != "old-committed-data" {
		t.Fatalf("old blob after recovery = %q, want old-committed-data", body)
	}
	if _, body := readBlobAll(t, reopened, owner, committedBlob.SHA256); string(body) != "committed-in-wal" {
		t.Fatalf("committed-in-WAL blob after recovery = %q, want committed-in-wal", body)
	}
}

// TestOpenFreshSchemaCheckpointedInMain: a fresh Open folds the schema into
// the main file before returning, so a copy of the main file alone (taken
// while the store is still open) adopts as a valid archive.
func TestOpenFreshSchemaCheckpointedInMain(t *testing.T) {
	s := openTestStore(t)
	mainBytes, err := os.ReadFile(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	if len(mainBytes) == 0 {
		t.Fatal("fresh main file is empty before any checkpoint")
	}
	copyDir := t.TempDir()
	copied := filepath.Join(copyDir, DefaultDBName)
	if err := os.WriteFile(copied, mainBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(copyDir); err != nil || len(entries) != 1 {
		t.Fatalf("main-only copy dir entries = %v, err=%v; want only the main file", entries, err)
	}
	reopened := mustOpen(t, "", copied)
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
	blob, err := reopened.PutBlob(context.Background(), owner, strings.NewReader("fresh-main"), "", nil, "")
	if err != nil {
		t.Fatalf("PutBlob on main-only adoption: %v", err)
	}
	if _, body := readBlobAll(t, reopened, owner, blob.SHA256); string(body) != "fresh-main" {
		t.Fatalf("blob on main-only adoption = %q, want fresh-main", body)
	}
}

// TestOpenAdoptsWALOnlyInitialization: an archive whose schema was committed
// to the WAL but never checkpointed (crash during first creation) is
// adopted via the strict snapshot fallback, and that Open checkpoints the
// schema into the main file.
func TestOpenAdoptsWALOnlyInitialization(t *testing.T) {
	path := filepath.Join(t.TempDir(), DefaultDBName)
	rawDB, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	rawDB.SetMaxOpenConns(1)
	for _, stmt := range []string{
		`PRAGMA locking_mode=EXCLUSIVE`,
		`PRAGMA journal_mode=WAL`,
		`PRAGMA wal_autocheckpoint=0`,
		`PRAGMA auto_vacuum=INCREMENTAL`,
	} {
		if _, err := rawDB.ExecContext(context.Background(), stmt); err != nil {
			rawDB.Close()
			t.Fatalf("WAL-only fixture pragma %q: %v", stmt, err)
		}
	}
	tx, err := rawDB.BeginTx(context.Background(), nil)
	if err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	for _, stmt := range archiveSchema {
		if _, err := tx.ExecContext(context.Background(), stmt); err != nil {
			tx.Rollback()
			rawDB.Close()
			t.Fatalf("WAL-only fixture schema: %v", err)
		}
	}
	if _, err := tx.ExecContext(context.Background(),
		`INSERT INTO mail_archive_meta(key, value) VALUES(?, ?)`, metaKeySchemaVersion, strconv.Itoa(SchemaVersion)); err != nil {
		tx.Rollback()
		rawDB.Close()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	crashPath, walSize := copyLiveArchive(t, path)
	if walSize == 0 {
		rawDB.Close()
		t.Fatal("WAL-only fixture WAL is empty, want committed schema frames")
	}
	if err := rawDB.Close(); err != nil {
		t.Fatal(err)
	}

	reopened := mustOpen(t, "", crashPath)
	// The adopting Open must have checkpointed the schema into the main
	// file: a main-only copy taken now adopts on its own.
	mainBytes, err := os.ReadFile(crashPath)
	if err != nil {
		t.Fatal(err)
	}
	mainOnly := filepath.Join(t.TempDir(), DefaultDBName)
	if err := os.WriteFile(mainOnly, mainBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	mustOpen(t, "", mainOnly)
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
	blob, err := reopened.PutBlob(context.Background(), owner, strings.NewReader("wal-only-init"), "", nil, "")
	if err != nil {
		t.Fatalf("PutBlob on WAL-only adoption: %v", err)
	}
	if _, body := readBlobAll(t, reopened, owner, blob.SHA256); string(body) != "wal-only-init" {
		t.Fatalf("blob on WAL-only adoption = %q, want wal-only-init", body)
	}
}

func TestCheckpointResultErrorRequiresAllZero(t *testing.T) {
	if err := checkpointResultError(0, 0, 0); err != nil {
		t.Fatalf("all-zero TRUNCATE result = %v, want nil", err)
	}
	for _, tc := range []struct{ busy, log, checkpointed int64 }{
		{1, 0, 0}, {0, 5, 0}, {0, 5, 3}, {0, 0, 3}, {1, 5, 3},
	} {
		err := checkpointResultError(tc.busy, tc.log, tc.checkpointed)
		if !errors.Is(err, ErrCheckpointBusy) {
			t.Fatalf("result %+v = %v, want ErrCheckpointBusy", tc, err)
		}
		msg := err.Error()
		for _, frag := range []string{
			"busy=" + strconv.FormatInt(tc.busy, 10),
			"log=" + strconv.FormatInt(tc.log, 10),
			"checkpointed=" + strconv.FormatInt(tc.checkpointed, 10),
		} {
			if !strings.Contains(msg, frag) {
				t.Fatalf("diagnostic %q missing %q", msg, frag)
			}
		}
	}
}

func TestCheckpointCloseFailureStaysOpen(t *testing.T) {
	s := openTestStore(t)
	original := s.checkpointFn
	s.checkpointFn = func(context.Context) error {
		return ErrCheckpointFailed
	}
	defer func() { s.checkpointFn = original }()

	if err := s.Close(); !errors.Is(err, ErrCheckpointFailed) {
		t.Fatalf("Close with failing checkpoint = %v, want ErrCheckpointFailed", err)
	}
	// Fail-closed means the handle is still alive and usable, not half-closed.
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
	if _, err := s.PutBlob(context.Background(), owner, strings.NewReader("still-open"), "", nil, ""); err != nil {
		t.Fatalf("PutBlob after failed Close: %v", err)
	}

	s.checkpointFn = func(context.Context) error {
		return ErrCheckpointBusy
	}
	if err := s.Checkpoint(context.Background()); !errors.Is(err, ErrCheckpointBusy) {
		t.Fatalf("Checkpoint busy = %v, want ErrCheckpointBusy", err)
	}
	if err := s.Close(); !errors.Is(err, ErrCheckpointBusy) {
		t.Fatalf("Close busy = %v, want ErrCheckpointBusy (file must not be treated as copyable)", err)
	}

	s.checkpointFn = original
	if err := s.Close(); err != nil {
		t.Fatalf("Close after restoring checkpoint: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("second Close = %v, want nil (idempotent)", err)
	}
	if _, err := s.PutBlob(context.Background(), owner, strings.NewReader("x"), "", nil, ""); !errors.Is(err, ErrStoreClosed) {
		t.Fatalf("PutBlob after Close = %v, want ErrStoreClosed", err)
	}
}

func insertTestMessage(t *testing.T, s *Store, pluginID, wsID, msgID, subject, sortKeyText string) {
	t.Helper()
	now := "2026-12-21T00:00:00.000000000Z"
	err := s.withTx(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO mail_archive_messages(
				plugin_id, workspace_ext_id, ext_msg_id, folder_ext_id, sort_key, sort_key_text,
				sent_at, subject, recipients_text, plain_fallback, archived_at, updated_at)
			VALUES (?, ?, ?, 'inbox', 42, ?, ?, ?, 'rcpt', 'body text', ?, ?)`,
			pluginID, wsID, msgID, sortKeyText, now, subject, now, now)
		return err
	})
	if err != nil {
		t.Fatalf("insert test message: %v", err)
	}
}

func TestArchiveSchemaFTSSortKeyTextAndReverseIndexes(t *testing.T) {
	s := openTestStore(t)
	// Fresh initialization sets incremental auto_vacuum before any table and
	// opens in WAL mode: 2 = INCREMENTAL, "wal" journal mode.
	var autoVacuum int64
	var journalMode string
	if err := s.db.QueryRowContext(context.Background(), `PRAGMA auto_vacuum`).Scan(&autoVacuum); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRowContext(context.Background(), `PRAGMA journal_mode`).Scan(&journalMode); err != nil {
		t.Fatal(err)
	}
	if autoVacuum != 2 || journalMode != "wal" {
		t.Fatalf("auto_vacuum=%d journal_mode=%q, want 2/wal", autoVacuum, journalMode)
	}
	const exactSortKey = "1700000000000000000012345" // exceeds int64/utf8-safe text round-trip via INTEGER
	insertTestMessage(t, s, "p1", "w1", "m1", "quixotic zebra", exactSortKey)

	var gotText string
	var gotInt int64
	err := s.withTx(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx,
			`SELECT sort_key, sort_key_text FROM mail_archive_messages WHERE ext_msg_id = 'm1'`).
			Scan(&gotInt, &gotText)
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotInt != 42 || gotText != exactSortKey {
		t.Fatalf("sort_key=%d sort_key_text=%q, want 42/%q (literal INTEGER preserved, exact text kept)",
			gotInt, gotText, exactSortKey)
	}

	matchCount := func(term string) int {
		var n int
		err := s.withTx(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
			return tx.QueryRowContext(ctx,
				`SELECT COUNT(*) FROM mail_archive_fts WHERE mail_archive_fts MATCH ?`, term).Scan(&n)
		})
		if err != nil {
			t.Fatalf("FTS MATCH %q: %v", term, err)
		}
		return n
	}
	if matchCount("quixotic") != 1 {
		t.Fatal("FTS did not index inserted subject")
	}
	// Sibling-style update: retitle, then mark deleted-on-server. The AU
	// trigger must move the FTS entry and server_state flips must not wipe it.
	err = s.withTx(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			`UPDATE mail_archive_messages SET subject = 'striped zebra' WHERE ext_msg_id = 'm1'`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx,
			`UPDATE mail_archive_messages SET server_state = 'deleted_on_server', server_deleted_at = '2026-12-21T00:00:00.000000000Z' WHERE ext_msg_id = 'm1'`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if matchCount("quixotic") != 0 || matchCount("striped") != 1 {
		t.Fatalf("FTS triggers stale after update: quixotic=%d striped=%d", matchCount("quixotic"), matchCount("striped"))
	}

	var indexCount int
	err = s.withTx(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name IN (
				'idx_mail_message_blobs_sha256', 'idx_mail_draft_blobs_sha256',
				'idx_mail_arch_folder_sort_text', 'idx_mail_arch_folder_role',
				'idx_mail_drafts_scope')`).Scan(&indexCount)
	})
	if err != nil {
		t.Fatal(err)
	}
	if indexCount != 5 {
		t.Fatalf("reverse/sort-text/folder-role indexes present = %d, want 5", indexCount)
	}
}

// TestFTSAfterUpdateTriggerSkipsUnchangedIndexedAssignments proves the AU
// trigger's WHEN guard: an update that assigns every FTS-bearing column
// with its current value (a flag-only/star upsert shape) must not rebuild
// the FTS entry, while a genuine indexed-field change still reindexes.
// Trigger firing is observed with a sentinel: the FTS entry is deleted by
// hand first, so a firing trigger would resurrect the match and a skipped
// trigger leaves it absent. The manual delete only arms the sentinel in
// this throwaway store.
func TestFTSAfterUpdateTriggerSkipsUnchangedIndexedAssignments(t *testing.T) {
	s := openTestStore(t)
	insertTestMessage(t, s, "p1", "w1", "m1", "quixotic zebra", "1700000000000000000012345")

	matchCount := func(term string) int {
		t.Helper()
		var n int
		err := s.withTx(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM mail_archive_fts WHERE mail_archive_fts MATCH ?`, term).Scan(&n)
		})
		if err != nil {
			t.Fatalf("FTS MATCH %q: %v", term, err)
		}
		return n
	}
	if matchCount("quixotic") != 1 {
		t.Fatal("precondition: inserted subject not indexed")
	}
	err := s.withTx(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
		var rowID int64
		if err := tx.QueryRowContext(ctx, `SELECT rowid FROM mail_archive_messages WHERE ext_msg_id = 'm1'`).Scan(&rowID); err != nil {
			return err
		}
		// Arm the sentinel: hand-delete the FTS entry with its exact values
		// (insertTestMessage defaults: sender fields and attachment_names
		// are '', recipients_text 'rcpt', plain_fallback 'body text').
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO mail_archive_fts(mail_archive_fts, rowid, subject, sender_name, sender_email, recipients_text, plain_fallback, attachment_names)
			VALUES ('delete', ?, 'quixotic zebra', '', '', 'rcpt', 'body text', '')`, rowID); err != nil {
			return err
		}
		// Flag-only shape: every FTS-bearing column assigned its current
		// value alongside a flag flip. The WHEN guard must skip the cycle.
		if _, err := tx.ExecContext(ctx, `
			UPDATE mail_archive_messages SET
				subject = subject, sender_name = sender_name, sender_email = sender_email,
				recipients_text = recipients_text, plain_fallback = plain_fallback,
				attachment_names = attachment_names, is_starred = 1
			WHERE ext_msg_id = 'm1'`); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if matchCount("quixotic") != 0 {
		t.Fatal("unchanged indexed assignments rebuilt the FTS entry (AU trigger fired)")
	}
	// A genuine indexed-field change still reindexes through the trigger.
	// This leg uses a fresh row: the sentinel row's FTS entry was
	// hand-deleted above, and FTS5 rightly refuses a 'delete' of an absent
	// entry, so the genuine leg must not reuse it.
	insertTestMessage(t, s, "p1", "w1", "m2", "amber falcon", "1700000000000000000012346")
	if matchCount("amber") != 1 {
		t.Fatal("precondition: second inserted subject not indexed")
	}
	err = s.withTx(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE mail_archive_messages SET subject = 'velvet harbor' WHERE ext_msg_id = 'm2'`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if matchCount("amber") != 0 || matchCount("velvet") != 1 {
		t.Fatalf("genuine update not reindexed: amber=%d velvet=%d", matchCount("amber"), matchCount("velvet"))
	}
}
