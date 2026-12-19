package mcp

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wssqlite"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// splitKeyPath returns key's key.json path in the split layout.
func splitKeyPath(t *testing.T, s *sessionStore, key string) string {
	t.Helper()
	d, err := s.dirs()
	if err != nil {
		t.Fatalf("dirs: %v", err)
	}
	return d.partPath(key, partKey)
}

// writeRawLegacyRecordForTest writes body as key's legacy one-file record
// (keys/<key>.json) and returns its path.
func writeRawLegacyRecordForTest(t *testing.T, s *sessionStore, key, body string) string {
	t.Helper()
	d, err := s.dirs()
	if err != nil {
		t.Fatalf("dirs: %v", err)
	}
	if err := os.MkdirAll(d.legacy, 0o755); err != nil {
		t.Fatalf("create legacy keys dir: %v", err)
	}
	path := d.legacyPath(key)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write legacy record %q: %v", key, err)
	}
	return path
}

// writeLegacyRecordForTest writes record as key's legacy one-file record and
// returns its path.
func writeLegacyRecordForTest(t *testing.T, s *sessionStore, key string, record sessionRecord) string {
	t.Helper()
	payload, err := json.Marshal(record)
	if err != nil {
		t.Fatalf("marshal legacy record: %v", err)
	}
	return writeRawLegacyRecordForTest(t, s, key, string(payload))
}

// fullLegacyRecord is a legacy record carrying every field, for checking that
// serving and migrating it keep each one.
func fullLegacyRecord(root, parent string) sessionRecord {
	return sessionRecord{
		sessionKeyRecord: sessionKeyRecord{
			SchemaVersion:         1,
			Root:                  root,
			Scope:                 string(roleLead),
			Parent:                parent,
			Overrides:             map[string]string{"review_phase": "full"},
			Note:                  "a note",
			ReviewTrackNudgeShown: true,
			MailboxReplyOpened:    true,
		},
		Agenda: map[string]json.RawMessage{"implement": json.RawMessage(`{"stage":"build"}`)},
		Todos:  []todoItem{{Key: "a", Title: "Step A", Status: todoWip}, {Key: "b", Title: "Step B", Status: todoPending}},
		Whiteboard: &wswhiteboard.State{
			Counter: 4,
			Seq:     7,
			Topics:  []wswhiteboard.TopicDoc{{Name: "alpha", Body: "notes"}},
		},
	}
}

// Board opens migrate content independently of the session layout. Pin the
// fixture's converted shape without using the production migration as oracle.
func fullMigratedLegacyRecord(root, parent string) sessionRecord {
	r := fullLegacyRecord(root, parent)
	r.Whiteboard.EntrySeq, r.Whiteboard.PanelCounter = 1, 1
	r.Whiteboard.Topics[0].Entries = []wswhiteboard.Entry{{
		ID: "e1", Kind: wswhiteboard.EntryPanel, PanelID: "p1", LegacyContent: true,
		Recap: "Current content", Text: "notes", At: "", Imported: true,
	}}
	return r
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func readFileForTest(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

// assertRecordContent compares every persisted field of got with want, the
// schema version aside.
func assertRecordContent(t *testing.T, got, want sessionRecord) {
	t.Helper()
	got.SchemaVersion, want.SchemaVersion = 0, 0
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(want)
	if !bytes.Equal(gotJSON, wantJSON) {
		t.Fatalf("record content\n got %s\nwant %s", gotJSON, wantJSON)
	}
}

func TestSplitLayoutMintLookupChildrenAndMtime(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "cache")
	t.Setenv("WS_CACHE_HOME", cache)
	now := time.Now().Truncate(time.Second)
	s := newSessionStore()
	s.now = func() time.Time { return now }
	parent, err := s.mint("/work/lead", roleLead, "")
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	child, err := s.mint("/work/child", roleDelegate, parent)
	if err != nil {
		t.Fatalf("mint child: %v", err)
	}

	parentRow := sessionTestRow(t, s, parent)
	var stored sessionKeyRecord
	if err := json.Unmarshal(parentRow.identity, &stored); err != nil {
		t.Fatalf("identity JSON: %v", err)
	}
	if stored.SchemaVersion != sessionRecordSchemaVersion || stored.Root != "/work/lead" || stored.Scope != string(roleLead) ||
		parentRow.replyID != wsmailbox.ReplyID(parent) || parentRow.root != "/work/lead" || parentRow.scope != string(roleLead) || parentRow.parent != "" {
		t.Fatalf("parent SQL row = %+v, identity = %+v", parentRow, stored)
	}
	childRow := sessionTestRow(t, s, child)
	if childRow.parent != parent || childRow.root != "/work/child" || childRow.scope != string(roleDelegate) {
		t.Fatalf("child SQL row = %+v", childRow)
	}

	d, err := s.dirs()
	if err != nil {
		t.Fatalf("dirs: %v", err)
	}
	if exists(d.sessions) || exists(d.legacy) {
		t.Fatal("mint must not create legacy sessions/ or keys/ directories")
	}

	if entry, ok := s.lookup(child); !ok || entry.root != "/work/child" || entry.scope != roleDelegate || entry.parent != parent {
		t.Fatalf("lookup(child) = %+v, %v", entry, ok)
	}
	children, err := s.children(parent, 0)
	if err != nil || len(children) != 1 || children[0].key != child {
		t.Fatalf("children = %+v, %v", children, err)
	}

	old := now.Add(-2 * touchGuardWindow).Truncate(time.Second)
	sessionTestSetTouched(t, s, parent, old)
	if got, ok := s.recordMtime(parent); !ok || !got.Equal(old) {
		t.Fatalf("recordMtime = %v, %v; want %v", got, ok, old)
	}
	// Advance past touchGuardWindow so lookup refreshes last_touched_at in
	// sessions.db without touching legacy directories.
	now = now.Add(touchGuardWindow + time.Minute)
	if _, ok := s.lookup(parent); !ok {
		t.Fatal("lookup(parent) failed")
	}
	if got := sessionTestTouched(t, s, parent); !got.Equal(now) {
		t.Fatalf("lookup last_touched_at = %v, want %v", got, now)
	}
	if exists(d.sessions) || exists(d.legacy) {
		t.Fatal("lookup/touch must not create legacy directories")
	}
}

func newBoardSessionStoreForTest(t *testing.T) *sessionStore {
	t.Helper()
	s := newSessionStore()
	s.boards = NewWhiteboardStores("", nil)
	t.Cleanup(func() {
		if err := s.boards.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

// Reading a legacy record performs read-through import into sessions.db while
// leaving legacy files byte-identical and creating no split directories. Opening
// its board converts the board authority without changing the inline rollback bytes.
func TestLegacyRecordServesWithoutMigrating(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	s := newBoardSessionStoreForTest(t)
	root := t.TempDir()
	want := fullLegacyRecord(root, "split-lead-00")
	// Seed the legacy record before opening sessions.db so import_complete=0.
	legacyPath := writeLegacyRecordForTest(t, s, "legacy-child-00", want)
	inlineBefore := readFileForTest(t, legacyPath)
	old := time.Now().Add(-2 * touchGuardWindow).Truncate(time.Second)
	if err := os.Chtimes(legacyPath, old, old); err != nil {
		t.Fatal(err)
	}
	writeSessionRecordForTest(t, s, "split-lead-00", root, roleLead, "")

	if got, ok := s.recordMtime("legacy-child-00"); !ok || !got.Equal(old) {
		t.Fatalf("recordMtime(legacy) = %v, %v; want %v", got, ok, old)
	}
	entry, ok := s.lookup("legacy-child-00")
	if !ok || entry.root != root || entry.scope != roleLead || entry.parent != "split-lead-00" {
		t.Fatalf("lookup(legacy) = %+v, %v", entry, ok)
	}
	if !mtimeOf(t, legacyPath).Equal(old) {
		t.Fatal("lookup must not mutate legacy file mtime")
	}
	if touched := sessionTestTouched(t, s, "legacy-child-00"); !touched.After(old) {
		t.Fatalf("lookup did not refresh SQL last_touched_at: got %v, want after %v", touched, old)
	}
	for _, parts := range []recordPart{partKey, partTodos, partAll} {
		got, ok := s.readState("legacy-child-00", parts)
		if !ok {
			t.Fatalf("readState(legacy, %d) failed", parts)
		}
		expected := sessionRecord{sessionKeyRecord: want.sessionKeyRecord}
		if parts&partAgenda != 0 {
			expected.Agenda = want.Agenda
		}
		if parts&partTodos != 0 {
			expected.Todos = want.Todos
		}
		if parts&partWhiteboard != 0 {
			expected.Whiteboard = fullMigratedLegacyRecord(root, "split-lead-00").Whiteboard
		}
		assertRecordContent(t, got, expected)
	}
	row := sessionTestRow(t, s, "legacy-child-00")
	if !row.agenda.Valid || !row.todos.Valid || !row.whiteboard.Valid {
		t.Fatalf("read-through SQL row missing parts: agenda=%v todos=%v wb=%v", row.agenda.Valid, row.todos.Valid, row.whiteboard.Valid)
	}
	if v, ok := s.getOverride("legacy-child-00", "review_phase"); !ok || v != "full" {
		t.Fatalf("getOverride(legacy) = %q, %v", v, ok)
	}
	children, err := s.children("split-lead-00", 0)
	if err != nil || len(children) != 1 || children[0].key != "legacy-child-00" || children[0].note != "a note" {
		t.Fatalf("children over a legacy child = %+v, %v", children, err)
	}
	d, _ := s.dirs()
	if exists(d.keyDir("legacy-child-00")) {
		t.Fatal("a read created the legacy key's split directory")
	}
	if got := readFileForTest(t, legacyPath); !bytes.Equal(got, inlineBefore) {
		t.Fatal("a board read changed the inline rollback snapshot")
	}

	// A no-op mutation writes nothing and creates no split files or directories.
	if err := s.deleteOverride("legacy-child-00", "absent.item"); err != nil {
		t.Fatalf("deleteOverride(absent): %v", err)
	}
	if exists(d.keyDir("legacy-child-00")) || !exists(legacyPath) {
		t.Fatal("a no-op mutation wrote split files or removed the legacy record")
	}
}

// The first metadata write reads through into sessions.db and updates SQLite,
// leaving legacy files untouched and creating no split directories or part files.
func TestLegacyRecordMigratesOnFirstWrite(t *testing.T) {
	for _, tc := range []struct {
		name  string
		write func(s *sessionStore, key string) error
		apply func(r *sessionRecord)
	}{
		{
			name: "agenda",
			write: func(s *sessionStore, key string) error {
				return s.setAgenda(key, "scratch", json.RawMessage(`{"x":1}`))
			},
			apply: func(r *sessionRecord) { r.Agenda["scratch"] = json.RawMessage(`{"x":1}`) },
		},
		{
			name: "whiteboard",
			write: func(s *sessionStore, key string) error {
				return s.mutateRecordParts(key, partAll, partWhiteboard, func(r *sessionRecord) error {
					r.Whiteboard.Seq++
					return nil
				})
			},
			apply: func(r *sessionRecord) { r.Whiteboard.Seq++ },
		},
		{
			name:  "key",
			write: func(s *sessionStore, key string) error { return s.setOverride(key, "some.item", "v") },
			apply: func(r *sessionRecord) { r.Overrides["some.item"] = "v" },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
			s := newBoardSessionStoreForTest(t)
			const key = "legacy-lead-00"
			want := fullLegacyRecord(t.TempDir(), "")
			legacyPath := writeLegacyRecordForTest(t, s, key, want)
			inlineBefore := readFileForTest(t, legacyPath)
			var original map[string]json.RawMessage
			if err := json.Unmarshal(inlineBefore, &original); err != nil {
				t.Fatal(err)
			}

			if err := tc.write(s, key); err != nil {
				t.Fatalf("write: %v", err)
			}
			tc.apply(&want)

			if got := readFileForTest(t, legacyPath); !bytes.Equal(got, inlineBefore) {
				t.Fatal("the first write changed the inline rollback snapshot")
			}
			d, _ := s.dirs()
			if exists(d.keyDir(key)) {
				t.Fatal("write created a split key directory")
			}
			row := sessionTestRow(t, s, key)
			if !row.whiteboard.Valid || !bytes.Equal(bytes.TrimSpace([]byte(row.whiteboard.String)), bytes.TrimSpace(original["whiteboard"])) {
				t.Fatalf("SQLite whiteboard column = %q, want original %s", row.whiteboard.String, original["whiteboard"])
			}
			var stored sessionKeyRecord
			if err := json.Unmarshal(row.identity, &stored); err != nil {
				t.Fatal(err)
			}
			if stored.SchemaVersion != sessionRecordSchemaVersion {
				t.Fatalf("migrated identity schema_version = %d, want %d", stored.SchemaVersion, sessionRecordSchemaVersion)
			}
			got, ok := s.readState(key, partAll)
			if !ok {
				t.Fatal("readState after migration failed")
			}
			// The current board is converted; the assertions above still pin both
			// original rollback bytes on disk and in SQLite.
			want.Whiteboard = fullMigratedLegacyRecord(want.Root, want.Parent).Whiteboard
			if tc.name == "whiteboard" {
				want.Whiteboard.Seq++
			}
			assertRecordContent(t, got, want)
		})
	}
}

// Crash-shaped session layouts keep SQLite/split precedence over legacy files,
// ignore orphan part files without key.json, and leave legacy files untouched.
func TestCrashShapedLayouts(t *testing.T) {
	t.Run("both layouts", func(t *testing.T) {
		t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
		s := newBoardSessionStoreForTest(t)
		const key = "both-layouts-00"
		legacyPath := writeLegacyRecordForTest(t, s, key, fullLegacyRecord(t.TempDir(), ""))
		original := readFileForTest(t, legacyPath)
		root := t.TempDir()
		writeSessionRecordForTest(t, s, key, root, roleLead, "")

		if entry, ok := s.lookup(key); !ok || entry.root != root {
			t.Fatalf("lookup = %+v, %v; want the SQLite record", entry, ok)
		}
		if rec, ok := s.readState(key, partAll); !ok || rec.Root != root || rec.Agenda != nil {
			t.Fatalf("readState = %+v, %v; want the SQLite record alone", rec, ok)
		}
		if !exists(legacyPath) {
			t.Fatal("a read removed the legacy record file")
		}
		if err := s.setAgenda(key, "k", json.RawMessage(`{}`)); err != nil {
			t.Fatal(err)
		}
		if got := readFileForTest(t, legacyPath); !bytes.Equal(got, original) {
			t.Fatal("the next write changed the inline rollback snapshot")
		}
		d, _ := s.dirs()
		if exists(d.keyDir(key)) {
			t.Fatal("write created a split key directory")
		}
		if rec, ok := s.readState(key, partAll); !ok || rec.Root != root || len(rec.Agenda) != 1 || rec.Todos != nil {
			t.Fatalf("readState after write = %+v, %v", rec, ok)
		}
	})
	t.Run("parts without key.json", func(t *testing.T) {
		t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
		s := newBoardSessionStoreForTest(t)
		const key = "half-moved-00"
		want := fullLegacyRecord(t.TempDir(), "")
		want.Todos = nil
		legacyPath := writeLegacyRecordForTest(t, s, key, want)
		original := readFileForTest(t, legacyPath)
		d, _ := s.dirs()
		if err := os.MkdirAll(d.keyDir(key), 0o755); err != nil {
			t.Fatal(err)
		}
		stale := filepath.Join(d.keyDir(key), partTodos.fileName())
		if err := os.WriteFile(stale, []byte(`[{"key":"stale","title":"Stale","status":"pending"}]`), 0o600); err != nil {
			t.Fatal(err)
		}

		if rec, ok := s.readState(key, partAll); !ok || rec.Todos != nil || rec.Note != "a note" {
			t.Fatalf("readState = %+v, %v; want the legacy record", rec, ok)
		}
		if err := s.setOverride(key, "x", "y"); err != nil {
			t.Fatal(err)
		}
		want.Overrides["x"] = "y"
		if got := readFileForTest(t, legacyPath); !bytes.Equal(got, original) || !exists(stale) || exists(d.partPath(key, partKey)) {
			t.Fatalf("write must preserve legacy disk files untouched and create no key.json (stale=%v)", exists(stale))
		}
		row := sessionTestRow(t, s, key)
		if row.todos.Valid {
			t.Fatalf("orphan todos.json leaked into SQLite: %q", row.todos.String)
		}
		got, ok := s.readState(key, partAll)
		if !ok {
			t.Fatal("readState after migration failed")
		}
		want.Whiteboard = fullMigratedLegacyRecord(want.Root, want.Parent).Whiteboard
		assertRecordContent(t, got, want)
	})
}

// TestPartWritesAreIndependent pins payload independence: a write updates only
// its own column (or board DB) without mutating sibling SQLite payloads or
// creating legacy split files.
func TestPartWritesAreIndependent(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	s := newBoardSessionStoreForTest(t)
	root := t.TempDir()
	key, err := s.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.setAgenda(key, "a", json.RawMessage(`{"v":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.mutateTodos(key, func([]todoItem) ([]todoItem, error) {
		return []todoItem{{Key: "t", Title: "T", Status: todoPending}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.mutateRecordParts(key, partAll, partWhiteboard, func(r *sessionRecord) error {
		r.Whiteboard = &wswhiteboard.State{Seq: 1}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	d, _ := s.dirs()
	if exists(d.keyDir(key)) || exists(d.legacyPath(key)) {
		t.Fatal("SQLite writes must not create legacy split or single files")
	}

	boardSeq := func() int {
		rec, ok := s.readState(key, partWhiteboard)
		if !ok || rec.Whiteboard == nil {
			t.Fatal("readState(partWhiteboard) failed")
		}
		return rec.Whiteboard.Seq
	}
	for _, tc := range []struct {
		name    string
		write   func() error
		changed recordPart
	}{
		{"agenda", func() error { return s.setAgenda(key, "a", json.RawMessage(`{"v":2}`)) }, partAgenda},
		{"todos", func() error {
			return s.mutateTodos(key, func(list []todoItem) ([]todoItem, error) {
				return append(list, todoItem{Key: "u", Title: "U", Status: todoPending}), nil
			})
		}, partTodos},
		{"whiteboard", func() error {
			return s.mutateRecordParts(key, partAll, partWhiteboard, func(r *sessionRecord) error {
				r.Whiteboard.Seq++
				return nil
			})
		}, partWhiteboard},
		{"key", func() error { return s.setOverride(key, "item", "v") }, partKey},
	} {
		before := sessionTestRow(t, s, key)
		beforeSeq := boardSeq()
		if err := tc.write(); err != nil {
			t.Fatalf("%s write: %v", tc.name, err)
		}
		after := sessionTestRow(t, s, key)
		afterSeq := boardSeq()

		idChanged := !bytes.Equal(before.identity, after.identity)
		agendaChanged := before.agenda != after.agenda
		todosChanged := before.todos != after.todos
		wbColChanged := before.whiteboard != after.whiteboard
		boardChanged := beforeSeq != afterSeq

		if idChanged != (tc.changed == partKey) {
			t.Fatalf("%s write identity changed=%v, want %v", tc.name, idChanged, tc.changed == partKey)
		}
		if agendaChanged != (tc.changed == partAgenda) {
			t.Fatalf("%s write agenda changed=%v, want %v", tc.name, agendaChanged, tc.changed == partAgenda)
		}
		if todosChanged != (tc.changed == partTodos) {
			t.Fatalf("%s write todos changed=%v, want %v", tc.name, todosChanged, tc.changed == partTodos)
		}
		if wbColChanged {
			t.Fatalf("%s write mutated legacy whiteboard column", tc.name)
		}
		if boardChanged != (tc.changed == partWhiteboard) {
			t.Fatalf("%s write board seq changed=%v, want %v", tc.name, boardChanged, tc.changed == partWhiteboard)
		}
	}

	if exists(d.keyDir(key)) {
		t.Fatal("writes must never create a legacy key directory")
	}

	// Emptying a part clears its SQLite column to NULL; the record still reads.
	if err := s.clearAllAgenda(key); err != nil {
		t.Fatal(err)
	}
	if row := sessionTestRow(t, s, key); row.agenda.Valid {
		t.Fatalf("an emptied agenda must clear agenda to NULL, got %q", row.agenda.String)
	}
	if rec, ok := s.readState(key, partAll); !ok || rec.Agenda != nil || len(rec.Todos) != 2 || rec.Whiteboard == nil {
		t.Fatalf("readState after clearing the agenda = %+v, %v", rec, ok)
	}
}

// TestBackgroundImportPreservesBothLayouts pins non-destructive background
// import across truly stale (>180d) and fresh split/legacy records, malformed
// identities, and orphan directories: valid rows land in sessions.db with
// preserved timestamps while all legacy bytes, mtimes, and dirs stay intact.
func TestBackgroundImportPreservesBothLayouts(t *testing.T) {
	cache := wstestutil.CanonicalTempDir(t)
	t.Setenv("WS_CACHE_HOME", cache)
	d := sessionDirs{
		sessions: filepath.Join(cache, sessionsDirName),
		legacy:   filepath.Join(cache, legacyKeysDirName),
	}

	now := time.Now().Truncate(time.Second)
	staleTime := now.Add(-200 * 24 * time.Hour)
	freshTime := now.Add(-time.Hour)

	staleLegacyBody := []byte(`{"schema_version":1,"root":"/w/stale-legacy","scope":"lead"}`)
	freshLegacyBody := []byte(`{"schema_version":1,"root":"/w/fresh-legacy","scope":"lead"}`)
	staleSplitID := []byte(`{"schema_version":2,"root":"/w/stale-split","scope":"lead"}`)
	staleSplitAgenda := []byte(`{"implement":{"stage":"legacy"}}`)
	freshSplitID := []byte(`{"schema_version":2,"root":"/w/fresh-split","scope":"delegate"}`)
	badBody := []byte("{not json")

	type fileSnapshot struct {
		path  string
		bytes []byte
		mtime time.Time
	}
	files := []fileSnapshot{
		{
			path:  writeSingleLegacyFixtureFile(t, d, "stale-legacy-00", staleLegacyBody, staleTime),
			bytes: staleLegacyBody,
			mtime: staleTime,
		},
		{
			path:  writeSingleLegacyFixtureFile(t, d, "fresh-legacy-00", freshLegacyBody, freshTime),
			bytes: freshLegacyBody,
			mtime: freshTime,
		},
		{
			path:  writeSplitFixtureFile(t, d, "stale-split-00", partAgenda.fileName(), staleSplitAgenda, staleTime),
			bytes: staleSplitAgenda,
			mtime: staleTime,
		},
		{
			path:  writeSplitFixtureFile(t, d, "stale-split-00", partKey.fileName(), staleSplitID, staleTime),
			bytes: staleSplitID,
			mtime: staleTime,
		},
		{
			path:  writeSplitFixtureFile(t, d, "fresh-split-00", partKey.fileName(), freshSplitID, freshTime),
			bytes: freshSplitID,
			mtime: freshTime,
		},
		{
			path:  writeSplitFixtureFile(t, d, "malformed-key-00", partKey.fileName(), badBody, staleTime),
			bytes: badBody,
			mtime: staleTime,
		},
		{
			path:  writeSingleLegacyFixtureFile(t, d, "malformed-legacy-00", badBody, staleTime),
			bytes: badBody,
			mtime: staleTime,
		},
	}

	orphanTimes := map[string]time.Time{
		"orphan-old-00": staleTime,
		"orphan-new-00": freshTime,
	}
	for k, mtime := range orphanTimes {
		dir := d.keyDir(k)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
		if err := os.Chtimes(dir, mtime, mtime); err != nil {
			t.Fatalf("chtimes %s: %v", dir, err)
		}
	}

	records := NewSessionRecordCaches()
	wstestutil.CloseBeforeTempDir(t, records.Close)
	if err := records.BindSessions(cache); err != nil {
		t.Fatalf("BindSessions: %v", err)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if err := records.ImportSessions(ctx); err != nil {
		t.Fatalf("ImportSessions: %v", err)
	}
	if !records.sessionDB.complete.Load() {
		t.Fatal("ImportSessions did not mark complete=true")
	}
	if got := sessionDBMetaValue(t, records.sessionDB.db, sessionMetaImportComplete); got != "1" {
		t.Fatalf("import_complete = %q, want 1", got)
	}

	for _, f := range files {
		if got := readFileForTest(t, f.path); !bytes.Equal(got, f.bytes) {
			t.Fatalf("legacy file %s bytes changed during import", f.path)
		}
		if got := mtimeOf(t, f.path); !got.Equal(f.mtime) {
			t.Fatalf("legacy file %s mtime = %v, want %v", f.path, got, f.mtime)
		}
	}
	for _, k := range []string{"stale-split-00", "fresh-split-00", "malformed-key-00"} {
		if !exists(d.keyDir(k)) {
			t.Fatalf("split directory %s removed during import", k)
		}
	}
	for k, wantMtime := range orphanTimes {
		dir := d.keyDir(k)
		if !exists(dir) {
			t.Fatalf("orphan directory %s removed during import", k)
		}
		if got := mtimeOf(t, dir); !got.Equal(wantMtime) {
			t.Fatalf("orphan directory %s mtime = %v, want %v", dir, got, wantMtime)
		}
	}
	if exists(filepath.Join(d.sessions, pruneMarkerName)) {
		t.Fatal("background import must not create .prune-marker")
	}

	var count int
	if err := records.sessionDB.db.QueryRow(`SELECT count(*) FROM sessions`).Scan(&count); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if count != 4 {
		t.Fatalf("imported session count = %d, want 4", count)
	}

	for _, tc := range []struct {
		key   string
		root  string
		scope string
		mtime time.Time
	}{
		{"stale-legacy-00", "/w/stale-legacy", "lead", staleTime},
		{"fresh-legacy-00", "/w/fresh-legacy", "lead", freshTime},
		{"stale-split-00", "/w/stale-split", "lead", staleTime},
		{"fresh-split-00", "/w/fresh-split", "delegate", freshTime},
	} {
		row := readSessionDBRow(t, records.sessionDB.db, tc.key)
		if row.root != tc.root || row.scope != tc.scope || row.lastTouchedAt != tc.mtime.UnixNano() {
			t.Fatalf("%s row = (root=%q, scope=%q, touched=%d), want (%q, %q, %d)",
				tc.key, row.root, row.scope, row.lastTouchedAt, tc.root, tc.scope, tc.mtime.UnixNano())
		}
	}
	staleSplitRow := readSessionDBRow(t, records.sessionDB.db, "stale-split-00")
	if !staleSplitRow.agenda.Valid || staleSplitRow.agenda.String != string(staleSplitAgenda) {
		t.Fatalf("stale-split-00 agenda = %+v, want %s", staleSplitRow.agenda, staleSplitAgenda)
	}

	for _, badKey := range []string{"malformed-key-00", "malformed-legacy-00", "orphan-old-00", "orphan-new-00", "absent-key"} {
		assertSessionRowMissing(t, records.sessionDB.db, badKey)
	}
}

// TestClaimKeyRefusesTakenCandidates pins mint's uniqueness claim: a legacy
// record file, a split record, and a bare directory all hold the name, and of
// concurrent claims of one free name exactly one wins.
func TestClaimKeyRefusesTakenCandidates(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	s := newSessionStore()
	d, _ := s.dirs()
	payload := []byte(`{"schema_version":2,"root":"/w","scope":"lead"}`)

	writeLegacyRecordForTest(t, s, "legacy-taken-00", fullLegacyRecord("/w", ""))
	writeSessionRecordForTest(t, s, "split-taken-00", "/w", roleLead, "")
	if err := os.MkdirAll(d.keyDir("bare-dir-00"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"legacy-taken-00", "split-taken-00", "bare-dir-00"} {
		claimed, err := s.claimKey(d, key, payload)
		if err != nil || claimed {
			t.Fatalf("claimKey(%s) = %v, %v; want taken", key, claimed, err)
		}
	}
	if exists(d.keyDir("legacy-taken-00")) {
		t.Fatal("a refused claim must not leave a directory behind")
	}

	const racers = 16
	var wins int
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			claimed, err := newSessionStore().claimKey(d, "raced-key-00", payload)
			if err != nil {
				t.Errorf("claimKey: %v", err)
			}
			if claimed {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if wins != 1 {
		t.Fatalf("%d concurrent claims of one name won, want exactly 1", wins)
	}
	if entry, ok := s.lookup("raced-key-00"); !ok || entry.root != "/w" {
		t.Fatalf("the winning claim must be a readable record: %+v, %v", entry, ok)
	}
	if row := sessionTestRow(t, s, "raced-key-00"); row.root != "/w" {
		t.Fatalf("SQL row for raced-key-00 = %+v", row)
	}
	if exists(d.keyDir("raced-key-00")) || exists(d.legacyPath("raced-key-00")) {
		t.Fatal("claimKey must not create legacy files for the winning key")
	}
}

// TestDashboardSourceSeesBothLayouts pins the daemon's session reads over a
// SQLite-backed record and a legacy one, and that its reads never write split files.
func TestDashboardSourceSeesBothLayouts(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	project := t.TempDir()
	src := &DashboardSessionSource{store: newBoardSessionStoreForTest(t), stateDir: func() (string, error) { return t.TempDir(), nil }}
	s := src.store

	// Seed the legacy record before opening sessions.db so import_complete=0.
	const legacyKey = "legacy-lead-00"
	legacy := fullLegacyRecord(project, "")
	legacyPath := writeLegacyRecordForTest(t, s, legacyKey, legacy)
	legacyBefore := readFileForTest(t, legacyPath)

	dbKey, err := s.mint(project, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.mutateRecordParts(dbKey, partAll, partWhiteboard, func(r *sessionRecord) error {
		r.Whiteboard = &wswhiteboard.State{Seq: 2}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		key string
		seq int
	}{{dbKey, 2}, {legacyKey, legacy.Whiteboard.Seq}} {
		reg := wsdashboard.Registration{ReplyID: wsmailbox.ReplyID(tc.key), Project: project}
		data, ok, err := src.ReadSession(reg)
		if err != nil {
			t.Fatalf("ReadSession(%s) error: %v", tc.key, err)
		}
		if !ok || !data.HasBoard || data.Fingerprint == "" {
			t.Fatalf("ReadSession(%s) = %+v, %v", tc.key, data, ok)
		}
		page, ok, err := src.ReadPage(reg)
		if err != nil {
			t.Fatalf("ReadPage(%s) error: %v", tc.key, err)
		}
		if !ok || !page.HasBoard || page.Seq != tc.seq {
			t.Fatalf("ReadPage(%s) = board %v seq %d, %v; want seq %d", tc.key, page.HasBoard, page.Seq, ok, tc.seq)
		}
	}

	// A whiteboard write changes the SQLite session's fingerprint.
	reg := wsdashboard.Registration{ReplyID: wsmailbox.ReplyID(dbKey), Project: project}
	before, _, err := src.ReadSession(reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.mutateRecordParts(dbKey, partAll, partWhiteboard, func(r *sessionRecord) error {
		r.Whiteboard.Seq++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	after, _, err := src.ReadSession(reg)
	if err != nil {
		t.Fatal(err)
	}
	if after.Fingerprint == before.Fingerprint {
		t.Fatal("a whiteboard write must change the session fingerprint")
	}

	d, _ := s.dirs()
	if exists(d.keyDir(legacyKey)) || exists(d.keyDir(dbKey)) || !bytes.Equal(readFileForTest(t, legacyPath), legacyBefore) {
		t.Fatal("dashboard reads must not write split directories or modify legacy files")
	}
}

// TestRecordLockSerializesWritersAcrossStores pins cross-store concurrency:
// separate unshared sessionStore instances open sessions.db independently, and
// their concurrent writes to different agenda keys and to the todo list of one
// key all survive.
func TestRecordLockSerializesWritersAcrossStores(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	seed := newSessionStore()
	key, err := seed.mint("/work", roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	const stores, writes = 6, 15
	var wg sync.WaitGroup
	for i := 0; i < stores; i++ {
		i := i
		s := newSessionStore()
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < writes; j++ {
				name := fmt.Sprintf("s%d-w%d", i, j)
				if err := s.setAgenda(key, name, json.RawMessage(`{"v":1}`)); err != nil {
					t.Errorf("setAgenda(%s): %v", name, err)
				}
				if err := s.mutateTodos(key, func(list []todoItem) ([]todoItem, error) {
					return append(list, todoItem{Key: name, Title: name, Status: todoPending}), nil
				}); err != nil {
					t.Errorf("mutateTodos(%s): %v", name, err)
				}
			}
		}()
	}
	wg.Wait()
	rec, ok := newSessionStore().readState(key, partAll)
	if !ok {
		t.Fatal("record unreadable after concurrent writes")
	}
	if len(rec.Agenda) != stores*writes || len(rec.Todos) != stores*writes {
		t.Fatalf("lost updates: %d agenda keys and %d todos, want %d each", len(rec.Agenda), len(rec.Todos), stores*writes)
	}
	d, _ := seed.dirs()
	if exists(d.sessions) || exists(d.legacy) {
		t.Fatal("cross-store writes must not create legacy directories")
	}
}

// TestFailedReplaceKeepsPreviousRecord pins SQLite transaction rollback: a
// failing SQLite trigger aborts the UPDATE, returns the error, leaves the prior
// SQLite row intact, and leaves subsequent writes unblocked once dropped.
func TestFailedReplaceKeepsPreviousRecord(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	s := newSessionStore()
	key, err := s.mint("/work", roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.enterMode(key, "implement", json.RawMessage(`{"v":1}`), []todoItem{{Key: "a", Title: "A", Status: todoPending}}); err != nil {
		t.Fatal(err)
	}
	beforeRow := sessionTestRow(t, s, key)
	want, _ := s.readState(key, partAll)

	sessionTestExec(t, s, key, `
		CREATE TRIGGER test_abort_session_update BEFORE UPDATE ON sessions
		BEGIN
			SELECT RAISE(ABORT, 'injected sqlite update failure');
		END;`)

	if err := s.enterMode(key, "implement", json.RawMessage(`{"v":2}`), []todoItem{{Key: "b", Title: "B", Status: todoPending}}); err == nil || !strings.Contains(err.Error(), "injected sqlite update failure") {
		t.Fatalf("enterMode under failing trigger = %v, want injected sqlite update failure", err)
	}
	if err := s.setOverride(key, "item", "v"); err == nil || !strings.Contains(err.Error(), "injected sqlite update failure") {
		t.Fatalf("setOverride under failing trigger = %v, want injected sqlite update failure", err)
	}

	afterFail := sessionTestRow(t, s, key)
	if !bytes.Equal(afterFail.identity, beforeRow.identity) ||
		afterFail.agenda != beforeRow.agenda ||
		afterFail.todos != beforeRow.todos ||
		afterFail.lastTouchedAt != beforeRow.lastTouchedAt {
		t.Fatalf("failed SQLite write mutated row:\n got %+v\nwant %+v", afterFail, beforeRow)
	}
	got, ok := s.readState(key, partAll)
	if !ok {
		t.Fatal("record unreadable after failed write")
	}
	assertRecordContent(t, got, want)

	sessionTestExec(t, s, key, `DROP TRIGGER test_abort_session_update;`)
	if err := s.setAgenda(key, "after", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("write after trigger removal: %v", err)
	}
	d, _ := s.dirs()
	if exists(d.sessions) || exists(d.legacy) {
		t.Fatal("writes must not create legacy directories")
	}
}

// TestRecordLockTimeoutIsAnError pins that a competing SQLite write lock held
// past busy_timeout fails the write, from the store and from a tool call, and
// changes nothing.
func TestRecordLockTimeoutIsAnError(t *testing.T) {
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	server := NewServer(root, "test")
	key, _ := parseLoginResponse(t, callLogin(t, server, 905000, root, nil))
	d, err := server.sessions.dirs()
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(d.cacheRoot(), sessionDBName)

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

	if _, err := hconn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		t.Fatalf("holder BEGIN IMMEDIATE: %v", err)
	}

	if err := server.sessions.setAgenda(key, "notes", json.RawMessage(`{}`)); err == nil || !strings.Contains(strings.ToLower(err.Error()), "locked") {
		t.Fatalf("setAgenda under held SQLite write lock = %v, want database locked error", err)
	}
	if got := callToolWithKey(t, server, 5001, key, "agenda.set", map[string]any{
		"key": "notes", "value": map[string]any{"v": 1},
	}); !strings.Contains(strings.ToLower(got), "locked") {
		t.Fatalf("agenda.set under held SQLite write lock: %s", got)
	}
	release()
	if rec, ok := server.sessions.readState(key, partAll); !ok || rec.Agenda != nil {
		t.Fatalf("a locked write changed the record: %+v, %v", rec, ok)
	}
	if exists(d.sessions) || exists(d.legacy) {
		t.Fatal("locked writes must not create legacy directories")
	}
}

// TestWriteToUnknownKeyCreatesNothing pins that a write to an unknown key
// fails and inserts no row, while a legacy key reads through into sessions.db
// without creating split directories or record lock files.
func TestWriteToUnknownKeyCreatesNothing(t *testing.T) {
	t.Run("unknown_key", func(t *testing.T) {
		t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
		s := newSessionStore()
		d, _ := s.dirs()
		if err := s.setAgenda("unknown-key-00", "a", json.RawMessage(`{}`)); err == nil || !strings.Contains(err.Error(), "session key not found") {
			t.Fatalf("setAgenda(unknown) = %v, want session key not found", err)
		}
		if exists(d.sessions) || exists(d.legacy) {
			t.Fatal("a write to an unknown key created legacy directories")
		}
		if err := s.withSessionDB(d, func(db *sessionDB) error {
			assertSessionRowMissing(t, db.db, "unknown-key-00")
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("legacy_key_read_through", func(t *testing.T) {
		t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
		s := newSessionStore()
		d, _ := s.dirs()
		legacyPath := writeLegacyRecordForTest(t, s, "legacy-lock-00", fullLegacyRecord("/w", ""))
		before := readFileForTest(t, legacyPath)

		if err := s.setAgenda("legacy-lock-00", "a", json.RawMessage(`{}`)); err != nil {
			t.Fatalf("setAgenda(legacy): %v", err)
		}
		if exists(d.keyDir("legacy-lock-00")) || !bytes.Equal(readFileForTest(t, legacyPath), before) {
			t.Fatal("a legacy write must import into sessions.db without creating split files or modifying legacy bytes")
		}
		row := sessionTestRow(t, s, "legacy-lock-00")
		if !row.agenda.Valid || !strings.Contains(row.agenda.String, `"a":{}`) {
			t.Fatalf("legacy write agenda = %+v", row.agenda)
		}
	})
}

func TestActivityMarkTouchThrottleAndCleanup(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	now := time.Now().Truncate(time.Second)
	s := newSessionStore()
	s.now = func() time.Time { return now }

	key, err := s.mint("/work", roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.dirs()
	if err != nil {
		t.Fatal(err)
	}
	seedMtime := now.Add(-10 * time.Minute)
	sessionTestSetTouched(t, s, key, seedMtime)
	sessionTestExec(t, s, key, `
		CREATE TABLE test_activity_updates (seq INTEGER PRIMARY KEY AUTOINCREMENT, touched_at INTEGER);
		CREATE TRIGGER test_activity_counter AFTER UPDATE OF last_touched_at ON sessions
		BEGIN
			INSERT INTO test_activity_updates (touched_at) VALUES (NEW.last_touched_at);
		END;`)
	touchUpdates := func() int {
		var n int
		if err := s.withSessionDB(d, func(db *sessionDB) error {
			db.mu.Lock()
			defer db.mu.Unlock()
			return db.db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM test_activity_updates`).Scan(&n)
		}); err != nil {
			t.Fatalf("count touch updates: %v", err)
		}
		return n
	}

	// Cold touch reads sessions.db to seed lastTouched from last_touched_at,
	// performing zero UPDATEs within touchGuardWindow.
	s.touch(d, key)
	if got := touchUpdates(); got != 0 {
		t.Fatalf("cold touch within guard ran %d updates, want 0", got)
	}
	if got := sessionTestTouched(t, s, key); !got.Equal(seedMtime) {
		t.Fatalf("cold touch within guard window altered last_touched_at: got %v want %v", got, seedMtime)
	}

	// Repeated touches within touchGuardWindow (including while s.mu is held)
	// perform zero updates and do not deadlock.
	for range 10 {
		s.touch(d, key)
	}
	s.mu.Lock()
	s.touch(d, key)
	s.mu.Unlock()
	if got := touchUpdates(); got != 0 {
		t.Fatalf("warm touches within touchGuardWindow ran %d updates, want 0", got)
	}

	// recordMtime always reads sessions.db directly even while lastTouched is warm.
	backdated := now.Add(-3 * touchGuardWindow)
	sessionTestExec(t, s, key, `UPDATE sessions SET last_touched_at = ? WHERE key = ?`, backdated.UnixNano(), key)
	if gotMtime, ok := s.recordMtime(key); !ok || !gotMtime.Equal(backdated) {
		t.Fatalf("recordMtime = (%v, %v), want (%v, true)", gotMtime, ok, backdated)
	}

	// Restore seedMtime cleanly so the post-window touch tests the window boundary.
	sessionTestExec(t, s, key, `UPDATE sessions SET last_touched_at = ? WHERE key = ?; DELETE FROM test_activity_updates;`, seedMtime.UnixNano(), key)

	// Advance clock past touchGuardWindow from seeded mtime: touch updates
	// last_touched_at in sessions.db to now, then suppresses subsequent updates.
	now = seedMtime.Add(touchGuardWindow)
	s.mu.Lock()
	s.touch(d, key)
	s.mu.Unlock()
	if got := touchUpdates(); got != 1 {
		t.Fatalf("post-window touch ran %d updates, want 1", got)
	}
	if got := sessionTestTouched(t, s, key); !got.Equal(now) {
		t.Fatalf("post-window touch last_touched_at = %v, want %v", got, now)
	}
	s.touch(d, key)
	if got := touchUpdates(); got != 1 {
		t.Fatalf("re-warmed touch ran %d total updates, want 1", got)
	}

	// claimKey clears any stale lastTouched entry for a reclaimed key name.
	const reclaimed = "reclaimed-key-00"
	s.recordLastTouched(reclaimed, now)
	claimed, err := s.claimKey(d, reclaimed, []byte(`{"schema_version":2,"root":"/work","scope":"lead"}`))
	if err != nil || !claimed {
		t.Fatalf("claimKey(%s) = (%v, %v)", reclaimed, claimed, err)
	}
	s.touchMu.Lock()
	_, stillPresent := s.lastTouched[reclaimed]
	s.touchMu.Unlock()
	if stillPresent {
		t.Fatal("claimKey did not clear stale lastTouched entry")
	}

	// sweepLastTouched sweeps expired lastTouched entries while retaining unexpired ones.
	s.recordLastTouched("expired-key-00", now.Add(-touchGuardWindow))
	s.recordLastTouched("active-key-00", now)
	s.sweepLastTouched(now)
	s.touchMu.Lock()
	_, expiredLeft := s.lastTouched["expired-key-00"]
	_, activeLeft := s.lastTouched["active-key-00"]
	s.touchMu.Unlock()
	if expiredLeft {
		t.Fatal("sweepLastTouched did not sweep expired lastTouched entry")
	}
	if !activeLeft {
		t.Fatal("sweepLastTouched swept active lastTouched entry")
	}
	if exists(d.sessions) || exists(d.legacy) {
		t.Fatal("activity mark operations must not create legacy directories")
	}
}

func TestTouchGuardBoundedGrowthAndEvictionThrottle(t *testing.T) {
	t.Run("stale_evicted_before_active_chunk", func(t *testing.T) {
		t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
		now := time.Now().Truncate(time.Second)
		s := newSessionStore()
		g := s.touchState()

		half := touchGuardMaxEntries / 2
		for i := range half {
			s.recordLastTouched(fmt.Sprintf("stale-key-%04d", i), now.Add(-touchGuardWindow))
		}
		for i := range touchGuardMaxEntries - half {
			s.recordLastTouched(fmt.Sprintf("active-key-%04d", i), now)
		}
		if got := len(g.lastTouched); got != touchGuardMaxEntries {
			t.Fatalf("pre-overflow len(lastTouched) = %d, want %d", got, touchGuardMaxEntries)
		}

		s.recordLastTouched("fresh-overflow-00", now)
		wantLen := (touchGuardMaxEntries - half) + 1
		if got := len(g.lastTouched); got != wantLen {
			t.Fatalf("post-stale-sweep len(lastTouched) = %d, want %d", got, wantLen)
		}
		if _, ok := g.lastTouched["fresh-overflow-00"]; !ok {
			t.Fatal("fresh-overflow-00 missing after stale sweep")
		}
		if _, ok := g.lastTouched["active-key-0000"]; !ok {
			t.Fatal("active-key-0000 was evicted even though stale entries freed capacity")
		}
		if _, ok := g.lastTouched["stale-key-0000"]; ok {
			t.Fatal("stale-key-0000 was not swept at capacity")
		}
	})

	t.Run("amortized_chunk_trim_and_eviction_does_not_bypass_db_throttle", func(t *testing.T) {
		t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
		now := time.Now().Truncate(time.Second)
		s := newSessionStore()
		s.now = func() time.Time { return now }

		trackedKey, err := s.mint("/work", roleLead, "")
		if err != nil {
			t.Fatal(err)
		}
		d, err := s.dirs()
		if err != nil {
			t.Fatal(err)
		}
		seedMtime := now.Add(-10 * time.Minute)
		sessionTestSetTouched(t, s, trackedKey, seedMtime)
		sessionTestExec(t, s, trackedKey, `
			CREATE TABLE test_activity_updates (seq INTEGER PRIMARY KEY AUTOINCREMENT, touched_at INTEGER);
			CREATE TRIGGER test_activity_counter AFTER UPDATE OF last_touched_at ON sessions
			BEGIN
				INSERT INTO test_activity_updates (touched_at) VALUES (NEW.last_touched_at);
			END;`)
		touchUpdates := func() int {
			var n int
			if err := s.withSessionDB(d, func(db *sessionDB) error {
				db.mu.Lock()
				defer db.mu.Unlock()
				return db.db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM test_activity_updates`).Scan(&n)
			}); err != nil {
				t.Fatalf("count touch updates: %v", err)
			}
			return n
		}

		// Cold touch warms trackedKey in lastTouched without writing last_touched_at.
		s.touch(d, trackedKey)
		if got := touchUpdates(); got != 0 {
			t.Fatalf("cold touch ran %d updates, want 0", got)
		}

		g := s.touchGuard(d)
		for i := 0; len(g.lastTouched) < touchGuardMaxEntries; i++ {
			s.recordLastTouched(fmt.Sprintf("fill-key-%05d", i), now)
		}
		if got := len(g.lastTouched); got != touchGuardMaxEntries {
			t.Fatalf("filled len(lastTouched) = %d, want %d", got, touchGuardMaxEntries)
		}

		// Inserting one more active key trims a chunk amortized at capacity.
		s.recordLastTouched("chunk-trigger-00", now)
		wantAfterTrim := touchGuardMaxEntries - touchGuardEvictChunk + 1
		if got := len(g.lastTouched); got != wantAfterTrim {
			t.Fatalf("len(lastTouched) after chunk trim = %d, want %d", got, wantAfterTrim)
		}

		// Keep inserting active keys until trackedKey is evicted from lastTouched,
		// verifying the map never exceeds touchGuardMaxEntries.
		evicted := false
		for i := range 128 * touchGuardEvictChunk {
			s.recordLastTouched(fmt.Sprintf("churn-key-%06d", i), now)
			if got := len(g.lastTouched); got > touchGuardMaxEntries {
				t.Fatalf("len(lastTouched) = %d exceeded cap %d", got, touchGuardMaxEntries)
			}
			if _, ok := g.lastTouched[trackedKey]; !ok {
				evicted = true
				break
			}
		}
		if !evicted {
			t.Fatalf("trackedKey %s was not evicted after churn", trackedKey)
		}

		// Touching the evicted key within touchGuardWindow is a SQL cache miss
		// and must NOT write last_touched_at.
		s.touch(d, trackedKey)
		if got := touchUpdates(); got != 0 {
			t.Fatalf("touch after cache eviction ran %d updates, want 0", got)
		}
		if got := sessionTestTouched(t, s, trackedKey); !got.Equal(seedMtime) {
			t.Fatalf("touch after eviction altered last_touched_at: got %v want %v", got, seedMtime)
		}
		if _, ok := g.lastTouched[trackedKey]; !ok {
			t.Fatal("touch after eviction did not re-warm trackedKey in lastTouched")
		}

		// Fill back to capacity and exercise the optimistic touch() insertion path.
		for i := 0; len(g.lastTouched) < touchGuardMaxEntries; i++ {
			s.recordLastTouched(fmt.Sprintf("opt-fill-%05d", i), now)
		}
		optKey, err := s.mint("/work", roleLead, "")
		if err != nil {
			t.Fatal(err)
		}
		s.touch(d, optKey)
		if got := len(g.lastTouched); got > touchGuardMaxEntries {
			t.Fatalf("len(lastTouched) after optimistic touch = %d, exceeded cap %d", got, touchGuardMaxEntries)
		}
		if _, ok := g.lastTouched[optKey]; !ok {
			t.Fatal("optimistic touch key missing from lastTouched")
		}

		// After touchGuardWindow elapses, touching trackedKey updates last_touched_at once.
		now = seedMtime.Add(touchGuardWindow)
		s.touch(d, trackedKey)
		if got := touchUpdates(); got != 1 {
			t.Fatalf("post-window touch ran %d updates, want 1", got)
		}
	})
}
