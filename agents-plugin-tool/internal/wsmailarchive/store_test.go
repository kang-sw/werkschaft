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

func TestOpenRepairsPreUpdateOfFTSTrigger(t *testing.T) {
	s := openTestStore(t)
	path := s.Path()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	rawExec(t, path, `DROP TRIGGER mail_archive_fts_au`)
	rawExec(t, path, `CREATE TRIGGER mail_archive_fts_au AFTER UPDATE ON mail_archive_messages BEGIN
		INSERT INTO mail_archive_fts(mail_archive_fts, rowid, subject, sender_name, sender_email, recipients_text, plain_fallback, attachment_names)
		VALUES ('delete', old.rowid, old.subject, old.sender_name, old.sender_email, old.recipients_text, old.plain_fallback, old.attachment_names);
		INSERT INTO mail_archive_fts(rowid, subject, sender_name, sender_email, recipients_text, plain_fallback, attachment_names)
		VALUES (new.rowid, new.subject, new.sender_name, new.sender_email, new.recipients_text, new.plain_fallback, new.attachment_names);
	END`)
	reopened := mustOpen(t, "", path)
	var sqlText string
	if err := reopened.db.QueryRowContext(context.Background(),
		`SELECT sql FROM sqlite_master WHERE type='trigger' AND name='mail_archive_fts_au'`).Scan(&sqlText); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.ToUpper(sqlText), "UPDATE OF") {
		t.Fatalf("fts_au trigger after reopen lacks UPDATE OF: %s", sqlText)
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
				'idx_mail_arch_folder_sort_text', 'idx_mail_drafts_scope')`).Scan(&indexCount)
	})
	if err != nil {
		t.Fatal(err)
	}
	if indexCount != 4 {
		t.Fatalf("reverse/sort-text indexes present = %d, want 4", indexCount)
	}
}
