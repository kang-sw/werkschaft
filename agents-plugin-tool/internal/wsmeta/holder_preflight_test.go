package wsmeta

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
)

func holderPreflightLegacyJSON(t *testing.T, id string, overrides map[string]any) string {
	t.Helper()
	rec := map[string]any{
		"schema_version": 1,
		"reply_id":       id,
		"ws_session_key": "key-" + id,
		"root":           "/repo",
		"backend":        "claude",
		"holder_id":      "h1",
		"holder_seq":     1,
		"lead":           false,
		"turn_open":      false,
		"host_pid":       0,
		"closed_at":      "",
		"handed_off_at":  "",
		"durable_turn":   nil,
		"durable_steers": []any{},
		"unknown_member": "kept",
	}
	for k, v := range overrides {
		if v == nil {
			delete(rec, k)
		} else {
			rec[k] = v
		}
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func holderPreflightWriteLegacy(t *testing.T, dir, id, raw string) {
	t.Helper()
	p := filepath.Join(dir, sessionsDirName, id, "agent.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
}

func holderPreflightSnapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		desc := info.Mode().String() + " " + fmt.Sprint(info.Size())
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			desc += " -> " + target
		case info.Mode().IsRegular():
			raw, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(raw)
			desc += " " + hex.EncodeToString(sum[:])
		}
		out[filepath.ToSlash(rel)] = desc
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func holderPreflightCollect(t *testing.T, dir string) map[string]json.RawMessage {
	t.Helper()
	got := map[string]json.RawMessage{}
	if err := VisitHolderRecords(context.Background(), dir, func(replyID string, raw json.RawMessage) error {
		if _, exists := got[replyID]; exists {
			t.Fatalf("duplicate visited reply-id %s", replyID)
		}
		got[replyID] = append(json.RawMessage(nil), raw...)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return got
}

func holderPreflightIDs(got map[string]json.RawMessage) []string {
	ids := make([]string, 0, len(got))
	for id := range got {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func holderPreflightCleanStore(t *testing.T, dir string) *Store {
	t.Helper()
	s := openTest(t, dir, testOpts())
	if _, err := s.Commit(context.Background(), testCommit()); err != nil {
		t.Fatal(err)
	}
	return s
}

func holderPreflightExec(t *testing.T, s *Store, query string, args ...any) {
	t.Helper()
	if _, err := s.db.ExecContext(context.Background(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func holderPreflightRequireError(t *testing.T, err error, contains string) {
	t.Helper()
	if err == nil {
		t.Fatalf("error = nil, want error containing %q", contains)
	}
	if contains != "" && !strings.Contains(err.Error(), contains) {
		t.Fatalf("error = %v, want containing %q", err, contains)
	}
}

func holderPreflightRequireSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symbolic links unavailable: %v", err)
		}
		t.Fatal(err)
	}
}

func TestVisitHolderRecordsArgumentsAndEmptyStates(t *testing.T) {
	ctx := context.Background()
	if err := VisitHolderRecords(ctx, "", func(string, json.RawMessage) error { return nil }); err == nil {
		t.Fatal("empty dir accepted")
	}
	if err := VisitHolderRecords(ctx, t.TempDir(), nil); err == nil {
		t.Fatal("nil visitor accepted")
	}
	missing := filepath.Join(t.TempDir(), "missing")
	got := holderPreflightCollect(t, missing)
	if len(got) != 0 {
		t.Fatalf("missing dir visited %v", got)
	}
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := VisitHolderRecords(ctx, file, func(string, json.RawMessage) error { return nil }); err == nil {
		t.Fatal("non-directory dashboard accepted")
	}
	// nil context is accepted and defaults to Background.
	empty := t.TempDir()
	if err := VisitHolderRecords(nil, empty, func(string, json.RawMessage) error { return nil }); err != nil {
		t.Fatalf("nil context: %v", err)
	}
	// Clean imported database with no records is stable and creates no sidecars.
	dbDir := t.TempDir()
	s := holderPreflightCleanStore(t, dbDir)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	before := holderPreflightSnapshot(t, dbDir)
	if got := holderPreflightCollect(t, dbDir); len(got) != 0 {
		t.Fatalf("clean db visited %v", got)
	}
	if after := holderPreflightSnapshot(t, dbDir); !reflect.DeepEqual(before, after) {
		t.Fatalf("clean db changed:\nbefore %v\nafter  %v", before, after)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(filepath.Join(dbDir, DBName+suffix)); !os.IsNotExist(err) {
			t.Fatalf("read-only visit created %s sidecar: %v", suffix, err)
		}
	}
}

func TestVisitHolderRecordsLegacyEnumerationAndValidation(t *testing.T) {
	dir := t.TempDir()
	holderPreflightWriteLegacy(t, dir, "alpha", holderPreflightLegacyJSON(t, "alpha", map[string]any{"holder_id": "h-alpha"}))
	holderPreflightWriteLegacy(t, dir, "beta", holderPreflightLegacyJSON(t, "beta", map[string]any{"holder_id": "h-beta"}))
	// Entries without a session directory or agent.json are ignored.
	if err := os.MkdirAll(filepath.Join(dir, sessionsDirName, "nosession"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, sessionsDirName, "Not-Valid"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, sessionsDirName, "Not-Valid", "agent.json"), []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := holderPreflightSnapshot(t, dir)
	got := holderPreflightCollect(t, dir)
	if ids := holderPreflightIDs(got); !reflect.DeepEqual(ids, []string{"alpha", "beta"}) {
		t.Fatalf("ids = %v", ids)
	}
	var alpha map[string]any
	if err := json.Unmarshal(got["alpha"], &alpha); err != nil {
		t.Fatal(err)
	}
	if alpha["holder_id"] != "h-alpha" || alpha["ws_session_key"] != "key-alpha" {
		t.Fatalf("alpha record = %v", alpha)
	}
	if after := holderPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
		t.Fatalf("legacy visit changed tree:\nbefore %v\nafter  %v", before, after)
	}
	if _, err := os.Stat(filepath.Join(dir, DBName)); !os.IsNotExist(err) {
		t.Fatalf("visit created metadata database: %v", err)
	}

	// Visitor errors and cancellation propagate.
	sentinel := errors.New("stop visitor")
	if err := VisitHolderRecords(context.Background(), dir, func(string, json.RawMessage) error { return sentinel }); !errors.Is(err, sentinel) {
		t.Fatalf("visitor error = %v", err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := VisitHolderRecords(canceled, dir, func(string, json.RawMessage) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled visit = %v", err)
	}
}

func TestVisitHolderRecordsLegacyFailures(t *testing.T) {
	cases := []struct {
		name     string
		setup    func(t *testing.T, dir string)
		contains string
	}{
		{"malformed", func(t *testing.T, dir string) {
			holderPreflightWriteLegacy(t, dir, "bad", `{bad`)
		}, "malformed"},
		{"not-object", func(t *testing.T, dir string) {
			holderPreflightWriteLegacy(t, dir, "bad", `[]`)
		}, "malformed"},
		{"future", func(t *testing.T, dir string) {
			holderPreflightWriteLegacy(t, dir, "future", holderPreflightLegacyJSON(t, "future", map[string]any{"schema_version": 99}))
		}, "future schema_version"},
		{"missing-key", func(t *testing.T, dir string) {
			holderPreflightWriteLegacy(t, dir, "nokey", holderPreflightLegacyJSON(t, "nokey", map[string]any{"ws_session_key": nil}))
		}, "incomplete"},
		{"missing-root", func(t *testing.T, dir string) {
			holderPreflightWriteLegacy(t, dir, "noroot", holderPreflightLegacyJSON(t, "noroot", map[string]any{"root": ""}))
		}, "incomplete"},
		{"wrong-reply-id", func(t *testing.T, dir string) {
			holderPreflightWriteLegacy(t, dir, "wrongid", holderPreflightLegacyJSON(t, "other", nil))
		}, "incomplete"},
		{"sessions-file", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, sessionsDirName), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "not a directory"},
		{"agent-directory", func(t *testing.T, dir string) {
			if err := os.MkdirAll(filepath.Join(dir, sessionsDirName, "adir", "agent.json"), 0o700); err != nil {
				t.Fatal(err)
			}
		}, "not a regular file"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tc.setup(t, dir)
			before := holderPreflightSnapshot(t, dir)
			err := VisitHolderRecords(context.Background(), dir, func(string, json.RawMessage) error { return nil })
			holderPreflightRequireError(t, err, tc.contains)
			if after := holderPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
				t.Fatalf("failure changed tree:\nbefore %v\nafter  %v", before, after)
			}
		})
	}

	t.Run("symlinks", func(t *testing.T) {
		dir := t.TempDir()
		holderPreflightRequireSymlink(t, filepath.Join(t.TempDir(), "outside"), filepath.Join(dir, sessionsDirName))
		err := VisitHolderRecords(context.Background(), dir, func(string, json.RawMessage) error { return nil })
		holderPreflightRequireError(t, err, "symbolic link")
	})
	t.Run("session-symlink", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, sessionsDirName), 0o700); err != nil {
			t.Fatal(err)
		}
		outside := t.TempDir()
		holderPreflightRequireSymlink(t, outside, filepath.Join(dir, sessionsDirName, "linked"))
		err := VisitHolderRecords(context.Background(), dir, func(string, json.RawMessage) error { return nil })
		holderPreflightRequireError(t, err, "symbolic link")
	})
	t.Run("agent-symlink", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(t.TempDir(), "agent.json")
		if err := os.WriteFile(target, []byte(holderPreflightLegacyJSON(t, "linked", nil)), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, sessionsDirName, "linked"), 0o700); err != nil {
			t.Fatal(err)
		}
		holderPreflightRequireSymlink(t, target, filepath.Join(dir, sessionsDirName, "linked", "agent.json"))
		err := VisitHolderRecords(context.Background(), dir, func(string, json.RawMessage) error { return nil })
		holderPreflightRequireError(t, err, "symbolic link")
	})
	t.Run("sidecar-without-database", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, DBName+"-wal"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		before := holderPreflightSnapshot(t, dir)
		err := VisitHolderRecords(context.Background(), dir, func(string, json.RawMessage) error { return nil })
		holderPreflightRequireError(t, err, "uncertain")
		if after := holderPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
			t.Fatalf("uncertain sidecar changed tree:\nbefore %v\nafter  %v", before, after)
		}
	})
}

func TestVisitHolderRecordsSQLiteReadOnlyAndSchema(t *testing.T) {
	t.Run("common-deltas-cursors", func(t *testing.T) {
		dir := t.TempDir()
		s := holderPreflightCleanStore(t, dir)
		ctx := context.Background()
		rec := []byte(holderPreflightLegacyJSON(t, "alpha", map[string]any{"holder_id": "h-alpha", "holder_seq": 1}))
		if err := s.PutRecord(ctx, "alpha", "gen1", rec); err != nil {
			t.Fatal(err)
		}
		if err := s.PatchRecord(ctx, "alpha", map[string]json.RawMessage{
			"label": json.RawMessage(`"patched"`),
		}); err != nil {
			t.Fatal(err)
		}
		if err := s.SetHolderCursor(ctx, "alpha", "h-alpha", 9); err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		before := holderPreflightSnapshot(t, dir)
		got := holderPreflightCollect(t, dir)
		if ids := holderPreflightIDs(got); !reflect.DeepEqual(ids, []string{"alpha"}) {
			t.Fatalf("ids = %v", ids)
		}
		var decoded map[string]any
		if err := json.Unmarshal(got["alpha"], &decoded); err != nil {
			t.Fatal(err)
		}
		if decoded["label"] != "patched" || decoded["holder_seq"] != float64(9) {
			t.Fatalf("assembled record = %v", decoded)
		}
		if after := holderPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
			t.Fatalf("db visit changed tree:\nbefore %v\nafter  %v", before, after)
		}
	})

	schemaCases := []struct {
		name     string
		setup    func(t *testing.T, dir string)
		contains string
	}{
		{"future-schema", func(t *testing.T, dir string) {
			s := holderPreflightCleanStore(t, dir)
			holderPreflightExec(t, s, `UPDATE meta SET value = '99' WHERE key = 'schema_version'`)
			_ = s.Close()
		}, "future schema_version"},
		{"zero-schema", func(t *testing.T, dir string) {
			s := holderPreflightCleanStore(t, dir)
			holderPreflightExec(t, s, `UPDATE meta SET value = '0' WHERE key = 'schema_version'`)
			_ = s.Close()
		}, "unsupported schema_version"},
		{"malformed-schema", func(t *testing.T, dir string) {
			s := holderPreflightCleanStore(t, dir)
			holderPreflightExec(t, s, `UPDATE meta SET value = 'abc' WHERE key = 'schema_version'`)
			_ = s.Close()
		}, "malformed"},
		{"missing-schema", func(t *testing.T, dir string) {
			s := holderPreflightCleanStore(t, dir)
			holderPreflightExec(t, s, `DELETE FROM meta WHERE key = 'schema_version'`)
			_ = s.Close()
		}, "missing schema_version"},
		{"missing-table", func(t *testing.T, dir string) {
			s := holderPreflightCleanStore(t, dir)
			holderPreflightExec(t, s, `DROP TABLE agent_record_deltas`)
			_ = s.Close()
		}, "missing table agent_record_deltas"},
		{"orphan-delta", func(t *testing.T, dir string) {
			s := holderPreflightCleanStore(t, dir)
			holderPreflightExec(t, s, `PRAGMA foreign_keys=OFF`)
			holderPreflightExec(t, s, `INSERT INTO agent_record_deltas(reply_id, seq, patch_json) VALUES('ghost', 1, '{}')`)
			_ = s.Close()
		}, "orphan delta"},
		{"orphan-cursor", func(t *testing.T, dir string) {
			s := holderPreflightCleanStore(t, dir)
			holderPreflightExec(t, s, `PRAGMA foreign_keys=OFF`)
			holderPreflightExec(t, s, `INSERT INTO agent_holder_cursors(reply_id, holder_id, holder_seq) VALUES('ghost', 'h', 1)`)
			_ = s.Close()
		}, "orphan cursor"},
		{"gapped-next-delta", func(t *testing.T, dir string) {
			s := holderPreflightCleanStore(t, dir)
			holderPreflightExec(t, s, `INSERT INTO agent_records(reply_id, session_gen, snapshot_json, next_delta) VALUES(?, 'g', ?, 3)`, "alpha", holderPreflightLegacyJSON(t, "alpha", nil))
			_ = s.Close()
		}, "gapped delta sequence"},
		{"gapped-delta-sequence", func(t *testing.T, dir string) {
			s := holderPreflightCleanStore(t, dir)
			holderPreflightExec(t, s, `INSERT INTO agent_records(reply_id, session_gen, snapshot_json, next_delta) VALUES(?, 'g', ?, 3)`, "alpha", holderPreflightLegacyJSON(t, "alpha", nil))
			holderPreflightExec(t, s, `INSERT INTO agent_record_deltas(reply_id, seq, patch_json) VALUES('alpha', 2, '{"label":"x"}')`)
			_ = s.Close()
		}, "gapped delta sequence"},
		{"malformed-record", func(t *testing.T, dir string) {
			s := holderPreflightCleanStore(t, dir)
			holderPreflightExec(t, s, `INSERT INTO agent_records(reply_id, session_gen, snapshot_json, next_delta) VALUES('alpha', 'g', '{bad', 1)`)
			_ = s.Close()
		}, "malformed"},
	}
	for _, tc := range schemaCases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tc.setup(t, dir)
			before := holderPreflightSnapshot(t, dir)
			err := VisitHolderRecords(context.Background(), dir, func(string, json.RawMessage) error { return nil })
			holderPreflightRequireError(t, err, tc.contains)
			if after := holderPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
				t.Fatalf("failure changed tree:\nbefore %v\nafter  %v", before, after)
			}
		})
	}

	t.Run("non-empty-wal", func(t *testing.T) {
		dir := t.TempDir()
		s := holderPreflightCleanStore(t, dir)
		_ = s.Close()
		if err := os.WriteFile(filepath.Join(dir, DBName+"-wal"), []byte("pending"), 0o600); err != nil {
			t.Fatal(err)
		}
		before := holderPreflightSnapshot(t, dir)
		err := VisitHolderRecords(context.Background(), dir, func(string, json.RawMessage) error { return nil })
		holderPreflightRequireError(t, err, "WAL is malformed")
		if after := holderPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
			t.Fatalf("wal failure changed tree:\nbefore %v\nafter  %v", before, after)
		}
	})
	t.Run("non-empty-journal", func(t *testing.T) {
		dir := t.TempDir()
		s := holderPreflightCleanStore(t, dir)
		_ = s.Close()
		if err := os.WriteFile(filepath.Join(dir, DBName+"-journal"), []byte("pending"), 0o600); err != nil {
			t.Fatal(err)
		}
		err := VisitHolderRecords(context.Background(), dir, func(string, json.RawMessage) error { return nil })
		holderPreflightRequireError(t, err, "non-empty journal")
	})
	t.Run("corrupt-database", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, DBName), []byte("not a sqlite database"), 0o600); err != nil {
			t.Fatal(err)
		}
		before := holderPreflightSnapshot(t, dir)
		err := VisitHolderRecords(context.Background(), dir, func(string, json.RawMessage) error { return nil })
		holderPreflightRequireError(t, err, "unreadable")
		if after := holderPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
			t.Fatalf("corrupt db changed tree:\nbefore %v\nafter  %v", before, after)
		}
	})
	t.Run("db-symlink", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(t.TempDir(), "target.sqlite")
		if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		holderPreflightRequireSymlink(t, target, filepath.Join(dir, DBName))
		err := VisitHolderRecords(context.Background(), dir, func(string, json.RawMessage) error { return nil })
		holderPreflightRequireError(t, err, "unreadable")
	})
	t.Run("sidecar-symlink", func(t *testing.T) {
		dir := t.TempDir()
		s := holderPreflightCleanStore(t, dir)
		_ = s.Close()
		target := filepath.Join(t.TempDir(), "sidecar")
		if err := os.WriteFile(target, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		holderPreflightRequireSymlink(t, target, filepath.Join(dir, DBName+"-wal"))
		err := VisitHolderRecords(context.Background(), dir, func(string, json.RawMessage) error { return nil })
		holderPreflightRequireError(t, err, "unreadable")
	})
}

func TestVisitHolderRecordsIncompleteImportAndDurablePrecedence(t *testing.T) {
	t.Run("incomplete-import-matches-legacy", func(t *testing.T) {
		dir := t.TempDir()
		s := holderPreflightCleanStore(t, dir)
		ctx := context.Background()
		common := []byte(holderPreflightLegacyJSON(t, "alpha", map[string]any{"holder_id": "h1"}))
		if err := s.PutRecord(ctx, "alpha", "g", common); err != nil {
			t.Fatal(err)
		}
		holderPreflightExec(t, s, `UPDATE meta SET value = 'staging' WHERE key = 'import_state'`)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		legacy := holderPreflightLegacyJSON(t, "alpha", map[string]any{"holder_id": "h1", "unknown_member": "legacy-only"})
		holderPreflightWriteLegacy(t, dir, "alpha", legacy)
		holderPreflightWriteLegacy(t, dir, "beta", holderPreflightLegacyJSON(t, "beta", nil))
		before := holderPreflightSnapshot(t, dir)
		got := holderPreflightCollect(t, dir)
		if ids := holderPreflightIDs(got); !reflect.DeepEqual(ids, []string{"alpha", "beta"}) {
			t.Fatalf("ids = %v", ids)
		}
		// Matching shapes merge by preferring the common SQLite projection.
		if strings.Contains(string(got["alpha"]), "legacy-only") {
			t.Fatalf("common projection did not win: %s", got["alpha"])
		}
		if !strings.Contains(string(got["beta"]), "key-beta") {
			t.Fatalf("legacy record missing: %s", got["beta"])
		}
		if after := holderPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
			t.Fatalf("visit changed tree:\nbefore %v\nafter  %v", before, after)
		}
	})
	t.Run("incomplete-import-conflict", func(t *testing.T) {
		dir := t.TempDir()
		s := holderPreflightCleanStore(t, dir)
		ctx := context.Background()
		if err := s.PutRecord(ctx, "alpha", "g", []byte(holderPreflightLegacyJSON(t, "alpha", map[string]any{"holder_id": "h-common"}))); err != nil {
			t.Fatal(err)
		}
		holderPreflightExec(t, s, `UPDATE meta SET value = 'staging' WHERE key = 'import_state'`)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		holderPreflightWriteLegacy(t, dir, "alpha", holderPreflightLegacyJSON(t, "alpha", map[string]any{"holder_id": "h-legacy"}))
		before := holderPreflightSnapshot(t, dir)
		err := VisitHolderRecords(ctx, dir, func(string, json.RawMessage) error { return nil })
		holderPreflightRequireError(t, err, "ambiguous")
		if after := holderPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
			t.Fatalf("conflict changed tree:\nbefore %v\nafter  %v", before, after)
		}
	})
	t.Run("complete-import-ignores-legacy", func(t *testing.T) {
		dir := t.TempDir()
		s := holderPreflightCleanStore(t, dir)
		ctx := context.Background()
		if err := s.PutRecord(ctx, "alpha", "g", []byte(holderPreflightLegacyJSON(t, "alpha", map[string]any{"holder_id": "h-common"}))); err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		// A frozen malformed legacy file must not affect a completed import.
		holderPreflightWriteLegacy(t, dir, "broken", "{bad")
		holderPreflightWriteLegacy(t, dir, "alpha", holderPreflightLegacyJSON(t, "alpha", map[string]any{"holder_id": "h-legacy"}))
		got := holderPreflightCollect(t, dir)
		if ids := holderPreflightIDs(got); !reflect.DeepEqual(ids, []string{"alpha"}) {
			t.Fatalf("ids = %v", ids)
		}
		if !strings.Contains(string(got["alpha"]), "h-common") {
			t.Fatalf("common record = %s", got["alpha"])
		}
	})
	t.Run("durable-overrides-projections", func(t *testing.T) {
		dir := t.TempDir()
		s := holderPreflightCleanStore(t, dir)
		ctx := context.Background()
		if err := s.PutRecord(ctx, "alpha", "g", []byte(holderPreflightLegacyJSON(t, "alpha", map[string]any{"holder_id": "h-common"}))); err != nil {
			t.Fatal(err)
		}
		durable := holderPreflightLegacyJSON(t, "alpha", map[string]any{"backend": "codex", "holder_id": "h-durable"})
		if err := s.PutDurableAgentRecord(ctx, DurableAgentRecord{ReplyID: "alpha", Backend: "codex", JSON: json.RawMessage(durable)}); err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		holderPreflightWriteLegacy(t, dir, "alpha", holderPreflightLegacyJSON(t, "alpha", map[string]any{"holder_id": "h-legacy"}))
		got := holderPreflightCollect(t, dir)
		if ids := holderPreflightIDs(got); !reflect.DeepEqual(ids, []string{"alpha"}) {
			t.Fatalf("ids = %v", ids)
		}
		if !strings.Contains(string(got["alpha"]), "h-durable") {
			t.Fatalf("durable record did not win: %s", got["alpha"])
		}
	})
	t.Run("durable-backend-mismatch", func(t *testing.T) {
		dir := t.TempDir()
		s := holderPreflightCleanStore(t, dir)
		ctx := context.Background()
		durable := holderPreflightLegacyJSON(t, "alpha", map[string]any{"backend": "codex"})
		if err := s.PutDurableAgentRecord(ctx, DurableAgentRecord{ReplyID: "alpha", Backend: "claude", JSON: json.RawMessage(durable)}); err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		err := VisitHolderRecords(ctx, dir, func(string, json.RawMessage) error { return nil })
		holderPreflightRequireError(t, err, "backend mismatch")
	})
	t.Run("durable-malformed-shape", func(t *testing.T) {
		dir := t.TempDir()
		s := holderPreflightCleanStore(t, dir)
		ctx := context.Background()
		holderPreflightExec(t, s, `INSERT INTO durable_agent_records(reply_id, backend, record_json) VALUES('alpha', 'claude', '{"reply_id":"alpha"}')`)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		err := VisitHolderRecords(ctx, dir, func(string, json.RawMessage) error { return nil })
		holderPreflightRequireError(t, err, "incomplete")
	})
}

func TestVisitHolderRecordsLongPages(t *testing.T) {
	dir := t.TempDir()
	s := holderPreflightCleanStore(t, dir)
	ctx := context.Background()
	const count = 260
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("common%03d", i)
		rec := []byte(holderPreflightLegacyJSON(t, id, map[string]any{"holder_id": "h-" + id}))
		if err := s.PutRecord(ctx, id, "g", rec); err != nil {
			t.Fatal(err)
		}
		if i%50 == 0 {
			if err := s.PatchRecord(ctx, id, map[string]json.RawMessage{"label": json.RawMessage(`"paged"`)}); err != nil {
				t.Fatal(err)
			}
			if err := s.SetHolderCursor(ctx, id, "h-"+id, 3); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("durable%03d", i)
		rec := holderPreflightLegacyJSON(t, id, map[string]any{"backend": "codex", "holder_id": "d-" + id})
		if err := s.PutDurableAgentRecord(ctx, DurableAgentRecord{ReplyID: id, Backend: "codex", JSON: json.RawMessage(rec)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	before := holderPreflightSnapshot(t, dir)
	got := holderPreflightCollect(t, dir)
	if len(got) != count*2 {
		t.Fatalf("visited %d records, want %d", len(got), count*2)
	}
	for _, prefix := range []string{"common", "durable"} {
		for i := 0; i < count; i++ {
			id := fmt.Sprintf("%s%03d", prefix, i)
			if _, ok := got[id]; !ok {
				t.Fatalf("missing visited key %s across batch boundary", id)
			}
		}
	}
	var assembled map[string]any
	if err := json.Unmarshal(got["common050"], &assembled); err != nil {
		t.Fatal(err)
	}
	if assembled["label"] != "paged" || assembled["holder_seq"] != float64(3) {
		t.Fatalf("paged record = %v", assembled)
	}
	if after := holderPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
		t.Fatalf("long page visit changed tree:\nbefore %v\nafter  %v", before, after)
	}
}

func TestVisitHolderRecordsLiveUncheckpointedWAL(t *testing.T) {
	dir := t.TempDir()
	s := holderPreflightCleanStore(t, dir)
	ctx := context.Background()
	rec := []byte(holderPreflightLegacyJSON(t, "alpha", map[string]any{"holder_id": "h-live", "holder_seq": 1}))
	if err := s.PutRecord(ctx, "alpha", "g", rec); err != nil {
		t.Fatal(err)
	}
	if err := s.PatchRecord(ctx, "alpha", map[string]json.RawMessage{"label": json.RawMessage(`"live"`)}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHolderCursor(ctx, "alpha", "h-live", 7); err != nil {
		t.Fatal(err)
	}
	durable := holderPreflightLegacyJSON(t, "beta", map[string]any{"backend": "codex", "holder_id": "h-beta"})
	if err := s.PutDurableAgentRecord(ctx, DurableAgentRecord{ReplyID: "beta", Backend: "codex", JSON: json.RawMessage(durable)}); err != nil {
		t.Fatal(err)
	}
	walPath := filepath.Join(dir, DBName+"-wal")
	walInfo, err := os.Stat(walPath)
	if err != nil || walInfo.Size() <= 32 {
		t.Fatalf("live WAL not uncheckpointed: info=%v err=%v", walInfo, err)
	}
	if _, err := os.Stat(filepath.Join(dir, DBName+"-shm")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("live EXCLUSIVE store unexpectedly has -shm: %v", err)
	}
	before := holderPreflightSnapshot(t, dir)
	got := holderPreflightCollect(t, dir)
	if ids := holderPreflightIDs(got); !reflect.DeepEqual(ids, []string{"alpha", "beta"}) {
		t.Fatalf("ids = %v, want alpha beta", ids)
	}
	var assembled map[string]any
	if err := json.Unmarshal(got["alpha"], &assembled); err != nil {
		t.Fatal(err)
	}
	if assembled["label"] != "live" || assembled["holder_seq"] != float64(7) {
		t.Fatalf("live assembled record = %v, want label live and holder_seq 7", assembled)
	}
	if after := holderPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
		t.Fatalf("live WAL visit changed tree:\nbefore %v\nafter  %v", before, after)
	}
	if info, err := os.Stat(walPath); err != nil || info.Size() <= 32 {
		t.Fatalf("live WAL was checkpointed or removed: info=%v err=%v", info, err)
	}
}

func TestVisitHolderRecordsRecycledWAL(t *testing.T) {
	dir := t.TempDir()
	s := holderPreflightCleanStore(t, dir)
	ctx := context.Background()
	rec := []byte(holderPreflightLegacyJSON(t, "alpha", map[string]any{"holder_id": "h-live", "holder_seq": 1}))
	if err := s.PutRecord(ctx, "alpha", "g", rec); err != nil {
		t.Fatal(err)
	}
	// First generation: enough single-record deltas that the rewound WAL
	// keeps a physical stale tail after the smaller rewrite below.
	for i := 0; i < 32; i++ {
		patch := map[string]json.RawMessage{"label": json.RawMessage(fmt.Sprintf(`"stale-%02d"`, i))}
		if err := s.PatchRecord(ctx, "alpha", patch); err != nil {
			t.Fatal(err)
		}
	}
	walPath := filepath.Join(dir, DBName+"-wal")
	// Synchronous PASSIVE checkpoint: unlike Close, PASSIVE does not
	// truncate the WAL, so the next write rewinds to frame zero and leaves
	// the older generation's frames after its shorter current prefix.
	// testOpts disables the background checkpoint timer, so this scan is
	// the only checkpoint between the two generations.
	s.mu.Lock()
	var busy, logFrames, checkpointed int
	cpErr := s.db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(PASSIVE)").Scan(&busy, &logFrames, &checkpointed)
	s.mu.Unlock()
	if cpErr != nil {
		t.Fatal(cpErr)
	}
	if busy != 0 || checkpointed != logFrames || checkpointed == 0 {
		t.Fatalf("PASSIVE checkpoint incomplete: busy=%d log=%d checkpointed=%d", busy, logFrames, checkpointed)
	}
	walInfo, err := os.Stat(walPath)
	if err != nil {
		t.Fatal(err)
	}
	checkpointedWALSize := walInfo.Size()
	if _, err := os.Stat(filepath.Join(dir, DBName+"-shm")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("live EXCLUSIVE store unexpectedly has -shm after PASSIVE checkpoint: %v", err)
	}

	// Smaller rewrite (three transactions against the first generation's
	// dozens of frames): the latest delta, a new holder cursor, and an
	// active durable record carrying the fields a cutover must block on.
	if err := s.PatchRecord(ctx, "alpha", map[string]json.RawMessage{"label": json.RawMessage(`"recycled-latest"`)}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHolderCursor(ctx, "alpha", "h-live", 11); err != nil {
		t.Fatal(err)
	}
	durable := holderPreflightLegacyJSON(t, "beta", map[string]any{
		"backend":      "codex",
		"holder_id":    "h-beta",
		"turn_open":    true,
		"durable_turn": map[string]any{"turn_id": "turn-recycled"},
	})
	if err := s.PutDurableAgentRecord(ctx, DurableAgentRecord{ReplyID: "beta", Backend: "codex", JSON: json.RawMessage(durable)}); err != nil {
		t.Fatal(err)
	}

	// Physical layout: a current-salt commit prefix, then stale frames
	// from the checkpointed generation still occupying the retained WAL.
	walBytes, err := os.ReadFile(walPath)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(walBytes)) != checkpointedWALSize {
		t.Fatalf("smaller rewrite changed WAL size: checkpointed %d bytes, now %d", checkpointedWALSize, len(walBytes))
	}
	if len(walBytes) < 32 {
		t.Fatalf("WAL too short: %d bytes", len(walBytes))
	}
	pageSize := binary.BigEndian.Uint32(walBytes[8:12])
	if pageSize == 0 {
		t.Fatal("WAL header has zero page size")
	}
	frameSize := 24 + int(pageSize)
	if (len(walBytes)-32)%frameSize != 0 {
		t.Fatalf("WAL size %d is not a whole number of %d-byte frames", len(walBytes), frameSize)
	}
	salt1 := binary.BigEndian.Uint32(walBytes[16:20])
	salt2 := binary.BigEndian.Uint32(walBytes[20:24])
	totalFrames := (len(walBytes) - 32) / frameSize
	currentFrames, staleFrames := 0, 0
	lastCurrentCommit := false
	for i := 0; i < totalFrames; i++ {
		off := 32 + i*frameSize
		frameSalt1 := binary.BigEndian.Uint32(walBytes[off+8 : off+12])
		frameSalt2 := binary.BigEndian.Uint32(walBytes[off+12 : off+16])
		if staleFrames == 0 && frameSalt1 == salt1 && frameSalt2 == salt2 {
			currentFrames++
			lastCurrentCommit = binary.BigEndian.Uint32(walBytes[off+4:off+8]) != 0
			continue
		}
		if staleFrames == 0 && !lastCurrentCommit {
			t.Fatalf("stale frame %d appears before any current commit (current=%d)", i, currentFrames)
		}
		staleFrames++
		if age := salt1 - frameSalt1; age == 0 {
			t.Fatalf("stale frame %d carries current salt1 with mismatched salt2", i)
		}
	}
	if currentFrames == 0 || !lastCurrentCommit {
		t.Fatalf("no complete current commit in WAL prefix: current=%d lastCommit=%v", currentFrames, lastCurrentCommit)
	}
	if staleFrames == 0 {
		t.Fatalf("recycled WAL has no stale tail: %d current frames", currentFrames)
	}
	if _, err := os.Stat(filepath.Join(dir, DBName+"-shm")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("live EXCLUSIVE store unexpectedly has -shm after rewrite: %v", err)
	}

	before := holderPreflightSnapshot(t, dir)
	got := holderPreflightCollect(t, dir)
	if ids := holderPreflightIDs(got); !reflect.DeepEqual(ids, []string{"alpha", "beta"}) {
		t.Fatalf("ids = %v, want alpha beta", ids)
	}
	// VisitHolderRecords only observes records; assert the latest values
	// and the blocker fields directly (the dashboard owns rejecting a
	// cutover over them).
	var alpha map[string]any
	if err := json.Unmarshal(got["alpha"], &alpha); err != nil {
		t.Fatal(err)
	}
	if alpha["label"] != "recycled-latest" || alpha["holder_id"] != "h-live" || alpha["holder_seq"] != float64(11) {
		t.Fatalf("recycled assembled record = %v, want label recycled-latest, holder_id h-live, holder_seq 11", alpha)
	}
	var beta map[string]any
	if err := json.Unmarshal(got["beta"], &beta); err != nil {
		t.Fatal(err)
	}
	if beta["backend"] != "codex" || beta["holder_id"] != "h-beta" || beta["turn_open"] != true {
		t.Fatalf("recycled durable record = %v, want backend codex, holder_id h-beta, turn_open true", beta)
	}
	turn, ok := beta["durable_turn"].(map[string]any)
	if !ok || turn["turn_id"] != "turn-recycled" {
		t.Fatalf("recycled durable_turn = %v, want nonnull turn object with turn_id turn-recycled", beta["durable_turn"])
	}
	if after := holderPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
		t.Fatalf("recycled WAL visit changed tree:\nbefore %v\nafter  %v", before, after)
	}
	if _, err := os.Stat(filepath.Join(dir, DBName+"-shm")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("visit created -shm: %v", err)
	}
	if info, err := os.Stat(walPath); err != nil || info.Size() != checkpointedWALSize {
		t.Fatalf("visit changed recycled WAL: info=%v err=%v", info, err)
	}
}

func TestVisitHolderRecordsRejectsBadWALChecksum(t *testing.T) {
	dir := t.TempDir()
	s := holderPreflightCleanStore(t, dir)
	ctx := context.Background()
	rec := []byte(holderPreflightLegacyJSON(t, "alpha", map[string]any{"holder_id": "h-live"}))
	if err := s.PutRecord(ctx, "alpha", "g", rec); err != nil {
		t.Fatal(err)
	}
	walPath := filepath.Join(dir, DBName+"-wal")
	walBytes, err := os.ReadFile(walPath)
	if err != nil || len(walBytes) <= 32+24+8 {
		t.Fatalf("live WAL unreadable: len=%d err=%v", len(walBytes), err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	corrupt := append([]byte(nil), walBytes...)
	corrupt[32+24+8] ^= 0xff
	if err := os.WriteFile(walPath, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	before := holderPreflightSnapshot(t, dir)
	err = VisitHolderRecords(context.Background(), dir, func(string, json.RawMessage) error { return nil })
	holderPreflightRequireError(t, err, "checksum")
	if after := holderPreflightSnapshot(t, dir); !reflect.DeepEqual(before, after) {
		t.Fatalf("bad WAL checksum changed tree:\nbefore %v\nafter  %v", before, after)
	}
}
