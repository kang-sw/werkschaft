package wsmeta

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestOpenIsOwnerOnlyExclusiveAndShmFree(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "dashboard")
	s, err := Open(dir, testOpts())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Commit(ctx, testCommit()); err != nil {
		t.Fatal(err)
	}
	var mode, locking string
	if err := s.db.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %q, %v", mode, err)
	}
	if err := s.db.QueryRowContext(ctx, `PRAGMA locking_mode`).Scan(&locking); err != nil || locking != "exclusive" {
		t.Fatalf("locking_mode = %q, %v", locking, err)
	}
	if _, err := os.Stat(s.Path() + "-shm"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("-shm exists: %v", err)
	}
	if runtime.GOOS != "windows" {
		for _, p := range []string{s.Path(), s.Path() + "-wal"} {
			info, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm()&0o077 != 0 {
				t.Fatalf("%s mode %v is not owner-only", p, info.Mode().Perm())
			}
		}
	}
	// A second daemon cannot open the database while this one holds it.
	if s2, err := Open(dir, testOpts()); err == nil {
		_ = s2.Close()
		t.Fatal("second open succeeded while the first held the database")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// Close checkpoints the WAL away, then a successor opens.
	if info, err := os.Stat(s.Path() + "-wal"); err == nil && info.Size() != 0 {
		t.Fatalf("WAL holds %d bytes after close", info.Size())
	}
	s2 := openTest(t, dir, testOpts())
	if done, err := s2.ImportComplete(ctx); err != nil || !done {
		t.Fatalf("successor sees complete=%v err=%v", done, err)
	}
	if err := s.Checkpoint(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("checkpoint on a closed store = %v", err)
	}
}

func TestOpenRefusesNewerSchema(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "dashboard")
	s, err := Open(dir, testOpts())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", filepath.Join(dir, DBName))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`UPDATE meta SET value = '2' WHERE key = 'schema_version'`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir, testOpts()); !errors.Is(err, ErrNewerSchema) {
		t.Fatalf("open newer schema = %v", err)
	}
}

func importedStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := legacyFixture(t)
	s := openTest(t, dir, testOpts())
	if _, err := s.Commit(context.Background(), testCommit()); err != nil {
		t.Fatal(err)
	}
	return s, dir
}

func TestRecordsReturnsEmptyAfterImport(t *testing.T) {
	s := openTest(t, filepath.Join(t.TempDir(), "dashboard"), testOpts())
	if _, err := s.Commit(context.Background(), testCommit()); err != nil {
		t.Fatal(err)
	}
	records, err := s.Records(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 0 {
		t.Fatalf("records = %d, want empty", len(records))
	}
}

func TestRecordsAssemblesSnapshotDeltasAndCursors(t *testing.T) {
	s, _ := importedStore(t)
	ctx := context.Background()
	if err := s.PutRecord(ctx, "assembly", "generation-1", []byte("{\"reply_id\":\"assembly\",\"holder_id\":\"holder-1\",\"holder_seq\":2,\"status\":\"open\"}")); err != nil {
		t.Fatal(err)
	}
	if err := s.PatchRecord(ctx, "assembly", map[string]json.RawMessage{
		"status": json.RawMessage(`"closed"`),
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHolderCursor(ctx, "assembly", "holder-1", 9); err != nil {
		t.Fatal(err)
	}
	records, err := s.Records(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got AgentRecord
	for _, record := range records {
		if record.ReplyID == "assembly" {
			got = record
			break
		}
	}
	if got.ReplyID == "" {
		t.Fatal("assembled record is missing")
	}
	var members map[string]any
	if err := json.Unmarshal(got.JSON, &members); err != nil {
		t.Fatal(err)
	}
	if members["status"] != "closed" || members["holder_seq"] != float64(9) {
		t.Fatalf("assembled members = %#v", members)
	}
	if got.SessionGen != "generation-1" || got.Deltas != 1 || got.HolderCursors["holder-1"] != 9 {
		t.Fatalf("assembled metadata = %#v", got)
	}
}

func recordMembers(t *testing.T, s *Store, id string) (map[string]any, AgentRecord) {
	t.Helper()
	rec, ok, err := s.Record(context.Background(), id)
	if err != nil || !ok {
		t.Fatalf("record %s: ok=%v err=%v", id, ok, err)
	}
	return decode(t, rec.JSON), rec
}

func TestLiveWritesWaitForTheImport(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, filepath.Join(t.TempDir(), "dashboard"), testOpts())
	if err := s.SetHolderCursor(ctx, "a", "h", 1); !errors.Is(err, ErrNotImported) {
		t.Fatalf("cursor before import = %v", err)
	}
	if err := s.PutRecord(ctx, "a", "", []byte(`{}`)); !errors.Is(err, ErrNotImported) {
		t.Fatalf("put before import = %v", err)
	}
}

func TestHolderCursorIsKeyedByConversationAndHolder(t *testing.T) {
	ctx := context.Background()
	s, dir := importedStore(t)
	before := treeState(t, dir)

	if err := s.SetHolderCursor(ctx, "hostedlead", "h1", 9); err != nil {
		t.Fatal(err)
	}
	if m, _ := recordMembers(t, s, "hostedlead"); m["holder_seq"].(float64) != 9 {
		t.Fatalf("holder_seq = %v, want 9", m["holder_seq"])
	}
	// The cursor only advances.
	if err := s.SetHolderCursor(ctx, "hostedlead", "h1", 8); err != nil {
		t.Fatal(err)
	}
	if m, rec := recordMembers(t, s, "hostedlead"); m["holder_seq"].(float64) != 9 || rec.Deltas != 0 {
		t.Fatalf("holder_seq = %v deltas %d after a lower cursor", m["holder_seq"], rec.Deltas)
	}
	// A holder change: the old holder's cursor never applies to the new one.
	if err := s.PatchRecord(ctx, "hostedlead", map[string]json.RawMessage{"holder_id": json.RawMessage(`"h3"`), "holder_seq": json.RawMessage(`null`)}); err != nil {
		t.Fatal(err)
	}
	if m, _ := recordMembers(t, s, "hostedlead"); m["holder_id"] != "h3" || m["holder_seq"] != nil {
		t.Fatalf("after holder change: %v", m)
	}
	if err := s.SetHolderCursor(ctx, "hostedlead", "h3", 2); err != nil {
		t.Fatal(err)
	}
	m, rec := recordMembers(t, s, "hostedlead")
	if m["holder_seq"].(float64) != 2 || !reflect.DeepEqual(rec.HolderCursors, map[string]uint64{"h3": 2}) {
		t.Fatalf("new holder cursor: %v %v", m["holder_seq"], rec.HolderCursors)
	}
	// A late write from the superseded holder is refused and leaves the
	// current holder's cursor in place.
	if err := s.SetHolderCursor(ctx, "hostedlead", "h1", 50); !errors.Is(err, ErrStaleHolder) {
		t.Fatalf("late old-holder cursor = %v", err)
	}
	m, rec = recordMembers(t, s, "hostedlead")
	if m["holder_seq"].(float64) != 2 || !reflect.DeepEqual(rec.HolderCursors, map[string]uint64{"h3": 2}) {
		t.Fatalf("after a late old-holder write: %v %v", m["holder_seq"], rec.HolderCursors)
	}
	// Another conversation's cursor is untouched.
	if _, w := recordMembers(t, s, "worker"); !reflect.DeepEqual(w.HolderCursors, map[string]uint64{"h2": 3}) {
		t.Fatalf("worker cursors = %v", w.HolderCursors)
	}
	if err := s.SetHolderCursor(ctx, "nosuch", "h", 1); !errors.Is(err, ErrNoRecord) {
		t.Fatalf("cursor on a missing record = %v", err)
	}
	// Live writes never publish to legacy paths.
	if after := treeState(t, dir); !reflect.DeepEqual(before, after) {
		t.Fatal("a live write touched a legacy file")
	}
}

func TestRecordDeltasStayBoundedAndSurviveRestart(t *testing.T) {
	ctx := context.Background()
	s, dir := importedStore(t)
	for i := 1; i <= RecordDeltaBound; i++ {
		raw, _ := json.Marshal(i)
		if err := s.PatchRecord(ctx, "worker", map[string]json.RawMessage{"sends": raw}); err != nil {
			t.Fatal(err)
		}
	}
	m, rec := recordMembers(t, s, "worker")
	if rec.Deltas != RecordDeltaBound || m["sends"].(float64) != RecordDeltaBound {
		t.Fatalf("deltas %d sends %v", rec.Deltas, m["sends"])
	}
	// The next patch folds every delta into the snapshot.
	if err := s.PatchRecord(ctx, "worker", map[string]json.RawMessage{"turn_open": json.RawMessage(`true`)}); err != nil {
		t.Fatal(err)
	}
	m, rec = recordMembers(t, s, "worker")
	if rec.Deltas != 0 || m["sends"].(float64) != RecordDeltaBound || m["turn_open"] != true || m["parent"] == nil {
		t.Fatalf("after compaction: deltas %d record %v", rec.Deltas, m)
	}
	if err := s.PatchRecord(ctx, "worker", map[string]json.RawMessage{"mail": json.RawMessage(`["hi"]`)}); err != nil {
		t.Fatal(err)
	}
	if err := s.PatchRecord(ctx, "worker", nil); err != nil {
		t.Fatal(err)
	}
	want, _ := recordMembers(t, s, "worker")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2 := openTest(t, dir, testOpts())
	snap, err := s2.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := decode(t, snap.Records["worker"].JSON); !reflect.DeepEqual(got, want) || snap.Records["worker"].Deltas != 1 {
		t.Fatalf("restored record = %v (deltas %d), want %v", got, snap.Records["worker"].Deltas, want)
	}
	if err := s2.PatchRecord(ctx, "nosuch", map[string]json.RawMessage{"a": json.RawMessage(`1`)}); !errors.Is(err, ErrNoRecord) {
		t.Fatalf("patch on a missing record = %v", err)
	}
	if err := s2.DeleteRecord(ctx, "worker"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s2.Record(ctx, "worker"); err != nil || ok {
		t.Fatalf("deleted record: ok=%v err=%v", ok, err)
	}
	if err := s2.PutRecord(ctx, "fresh", "gen", []byte(`{"reply_id":"fresh","holder_id":"hx","holder_seq":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := s2.SetHolderCursor(ctx, "fresh", "hx", 5); err != nil {
		t.Fatal(err)
	}
	if m, _ := recordMembers(t, s2, "fresh"); m["holder_seq"].(float64) != 5 {
		t.Fatalf("fresh holder_seq = %v", m["holder_seq"])
	}
}

// A cache root with URI metacharacters opens the database inside it, not a
// truncated path (the driver splits a plain DSN at '?').
func TestOpenUnderRootWithURIMetacharacters(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("'?' is not a valid Windows file name character")
	}
	ctx := context.Background()
	base := t.TempDir()
	dir := filepath.Join(base, "cache?copy#1 %41", "dashboard")
	s := openTest(t, dir, testOpts())
	if _, err := s.Commit(ctx, testCommit()); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, DBName))
	if err != nil || info.Size() == 0 {
		t.Fatalf("database in the named root: %v size %v", err, info)
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "cache?copy#1 %41" {
			t.Fatalf("stray file %q beside the root", e.Name())
		}
	}
	s2 := openTest(t, dir, testOpts())
	if done, err := s2.ImportComplete(ctx); err != nil || !done {
		t.Fatalf("reopen sees complete=%v err=%v", done, err)
	}
}

// A relative root resolves once against the working directory: the
// database, its hardening and legacy capture all use the same directory.
func TestOpenResolvesARelativeRoot(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(base); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })
	put(t, filepath.Join(base, "dash"), "sessions/a/label.json", `{"label":"A"}`)
	s := openTest(t, "dash", testOpts())
	if !filepath.IsAbs(s.Path()) {
		t.Fatalf("database path %q is relative", s.Path())
	}
	if _, err := s.Commit(ctx, testCommit()); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(base, "dash", DBName)); err != nil || info.Size() == 0 {
		t.Fatalf("database under the relative root: %v", err)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(filepath.Join(base, "dash", DBName)); info.Mode().Perm() != 0o600 {
			t.Fatalf("database mode %v", info.Mode().Perm())
		}
	}
	s2 := openTest(t, filepath.Join(base, "dash"), testOpts())
	snap, err := s2.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.Labels["a"]; !ok {
		t.Fatalf("label under the relative root not imported: %+v", snap.Labels)
	}
}

func TestOpenDeadlineDoesNotClaimContention(t *testing.T) {
	s := &Store{path: "metadata.sqlite"}
	err := s.openError("migrate", context.DeadlineExceeded)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "migrate") || strings.Contains(err.Error(), "busy") {
		t.Fatalf("misleading initialization error: %v", err)
	}
}
