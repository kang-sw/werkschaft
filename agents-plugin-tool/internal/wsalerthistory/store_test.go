package wsalerthistory

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wssqlite"
)

var epoch = time.Date(2026, 12, 7, 0, 0, 0, 123, time.UTC)

func openTest(t *testing.T, path string, opts ...Option) *Store {
	t.Helper()
	s, err := Open(path, opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}
func recordTest(t *testing.T, s *Store, e Entry) Entry {
	t.Helper()
	e, ok, err := s.Record(e)
	if err != nil || !ok {
		t.Fatalf("Record: %v %v", ok, err)
	}
	return e
}
func TestPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", StoreName)
	s := openTest(t, path, WithClock(func() time.Time { return epoch }))
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	e := Entry{AlertID: "a", Kind: KindAlarmFired, Urgency: "alarm", ReplyID: "r", SessionLabel: "label", Worktree: "wt", Branch: "b", Topic: "topic", Title: "title", Message: "message", AlarmID: "alarm", Condition: "condition", Reason: ReasonUser, CreatedAt: epoch.Format(time.RFC3339Nano)}
	recordTest(t, s, e)
	recordTest(t, s, Entry{AlertID: "b", Kind: KindCallUser, ReplyID: "r"})
	if _, err := s.Dismiss("a"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkRead("b"); err != nil {
		t.Fatal(err)
	}
	want := s.Snapshot()
	if want.Entries[0].AlertID != "b" || want.Entries[0].DismissedAt != "" || want.Entries[1].DismissedAt == "" || want.Entries[1].ReadAt == "" {
		t.Fatal(want)
	}
	e.ReadAt = epoch.Format(time.RFC3339Nano)
	e.DismissedAt = e.ReadAt
	e.DispatchedCompactionCount = -1 // No dispatch epoch: Record stores the unavailable sentinel.
	if want.Entries[1] != e {
		t.Fatalf("all fields: %+v", want)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openTest(t, path, WithClock(func() time.Time { return epoch }))
	if got := reopened.Snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
}
func TestMutationsAndNoOps(t *testing.T) {
	calls := 0
	var s *Store
	s = openTest(t, filepath.Join(t.TempDir(), StoreName), WithClock(func() time.Time { return epoch }), WithOnChange(func() {
		calls++
		// The callback may take the writer lock.
		if _, err := s.MarkRead("unknown"); err != nil {
			t.Error(err)
		}
	}))
	recordTest(t, s, Entry{AlertID: "a", Kind: KindCallUser, ReplyID: "r"})
	recordTest(t, s, Entry{AlertID: "b", Kind: KindCallUser, ReplyID: "r", Urgency: "alarm"})
	recordTest(t, s, Entry{AlertID: "c", Kind: KindCallUser, ReplyID: "r", Urgency: "alarm"})
	if got := s.Snapshot(); got.TotalUnread != 3 || got.AlarmUnread != 2 {
		t.Fatal(got)
	}
	if found, err := s.MarkRead("a"); !found || err != nil {
		t.Fatal(found, err)
	}
	if found, err := s.Dismiss("b"); !found || err != nil {
		t.Fatal(found, err)
	}
	selected, ids, err := s.MarkAllRead()
	if err != nil || !reflect.DeepEqual(selected, []string{"a", "b", "c"}) || !reflect.DeepEqual(ids, []string{"c"}) {
		t.Fatal(selected, ids, err)
	}
	ops, notifications := s.Ops(), calls
	for i := 0; i < 10; i++ {
		_ = s.Snapshot()
	}
	s.MarkRead("a")
	s.Dismiss("b")
	s.MarkAllRead()
	s.MarkRead("absent")
	s.Dismiss("absent")
	if s.Ops() != ops || calls != notifications {
		t.Fatal("unchanged operations wrote or notified")
	}
	if n, err := s.Clear(); n != 3 || err != nil {
		t.Fatal(n, err)
	}
	ops, notifications = s.Ops(), calls
	s.Clear()
	s.MarkAllRead()
	if s.Ops() != ops || calls != notifications {
		t.Fatal("empty operations wrote or notified")
	}
	if calls != 7 {
		t.Fatalf("notifications=%d", calls)
	}
}
func TestDedupeAndNormalization(t *testing.T) {
	s := openTest(t, filepath.Join(t.TempDir(), StoreName), WithClock(func() time.Time { return epoch }), WithIDGenerator(func() string { return "generated" }))
	a := recordTest(t, s, Entry{Kind: KindAlarmFired, ReplyID: "r", AlarmID: "alarm"})
	if a.AlertID != "generated" || a.Urgency != "normal" || a.CreatedAt != epoch.Format(time.RFC3339Nano) {
		t.Fatal(a)
	}
	ops := s.Ops()
	got, ok, err := s.Record(Entry{AlertID: a.AlertID, Kind: KindCallUser, ReplyID: "other"})
	if err != nil || ok || got != a {
		t.Fatal(got, ok, err)
	}
	_, ok, err = s.Record(Entry{AlertID: "cancel", Kind: KindAlarmCancelled, ReplyID: "r", AlarmID: "alarm"})
	if err != nil || ok || s.Ops() != ops {
		t.Fatal(ok, err)
	}
	c := recordTest(t, s, Entry{AlertID: "other", Kind: KindAlarmCancelled, ReplyID: "other", AlarmID: "alarm", Reason: ReasonSessionClosed})
	if c.ReadAt != c.CreatedAt || c.ReadAt == "" {
		t.Fatal(c)
	}
	_, ok, err = s.Record(Entry{AlertID: "again", Kind: KindAlarmCancelled, ReplyID: "other", AlarmID: "alarm", Reason: ReasonUser})
	if err != nil || ok {
		t.Fatal(ok, err)
	}
	if snap := s.Snapshot(); snap.TotalUnread != 1 {
		t.Fatal(snap)
	}
	for _, e := range []Entry{{Kind: "invalid", ReplyID: "r"}, {Kind: KindCallUser}} {
		if _, _, err := s.Record(e); err == nil {
			t.Fatal("accepted invalid entry")
		}
	}
}
func TestRetention(t *testing.T) {
	now := epoch
	path := filepath.Join(t.TempDir(), StoreName)
	s := openTest(t, path, WithClock(func() time.Time { return now }))
	for i := 0; i < 205; i++ {
		recordTest(t, s, Entry{AlertID: fmt.Sprint(i), Kind: KindCallUser, ReplyID: "r"})
	}
	snap := s.Snapshot()
	if len(snap.Entries) != 200 || snap.Entries[199].AlertID != "5" {
		t.Fatal(snap)
	}
	now = epoch.Add(Retention + time.Nanosecond)
	ops := s.Ops()
	if got := s.Snapshot(); len(got.Entries) != 0 || got.TotalUnread != 0 || got.AlarmUnread != 0 || s.Ops() != ops {
		t.Fatal(got)
	}
	recordTest(t, s, Entry{AlertID: "fresh", Kind: KindCallUser, ReplyID: "r"})
	if len(s.entries) != 1 {
		t.Fatal("write did not prune")
	}
	recordTest(t, s, Entry{AlertID: "malformed", Kind: KindCallUser, ReplyID: "r", CreatedAt: "invalid"})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	now = now.Add(Retention + time.Second)
	reopened := openTest(t, path, WithClock(func() time.Time { return now }))
	if got := reopened.Snapshot(); len(got.Entries) != 1 || got.Entries[0].AlertID != "malformed" {
		t.Fatal(got)
	}
}
func TestStartupPruningAndAdditiveColumns(t *testing.T) {
	path := filepath.Join(t.TempDir(), StoreName)
	s := openTest(t, path, WithClock(func() time.Time { return epoch }))
	s.Close()
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("ALTER TABLE alert_history ADD COLUMN future TEXT NOT NULL DEFAULT ''"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 205; i++ {
		created := epoch.Format(time.RFC3339)
		if i == 204 {
			created = epoch.Add(-Retention - time.Second).Format(time.RFC3339)
		}
		if _, err = db.Exec("INSERT INTO alert_history(alert_id,kind,urgency,reply_id,title,created_at) VALUES(?,?,?,?,?,?)", fmt.Sprint(i), KindCallUser, "normal", "r", "", created); err != nil {
			t.Fatal(err)
		}
	}
	reopened := openTest(t, path, WithClock(func() time.Time { return epoch }))
	got := reopened.Snapshot()
	if len(got.Entries) != 200 || got.Entries[0].AlertID != "203" || got.Entries[199].AlertID != "4" {
		t.Fatal(got)
	}
	var count int
	if err = db.QueryRow("SELECT COUNT(*) FROM alert_history").Scan(&count); err != nil || count != 200 {
		t.Fatal(count, err)
	}
	recordTest(t, reopened, Entry{AlertID: "new", Kind: KindCallUser, ReplyID: "r"})
}
func TestNewerAndClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), StoreName)
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("PRAGMA user_version=2"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if _, err = Open(path); !errors.Is(err, ErrStoreNewer) {
		t.Fatal(err)
	}
	s := openTest(t, filepath.Join(t.TempDir(), StoreName))
	recordTest(t, s, Entry{AlertID: "a", Kind: KindCallUser, ReplyID: "r"})
	before := s.Snapshot()
	s.Close()
	s.Close()
	_, _, err = s.Record(Entry{})
	if !errors.Is(err, ErrStoreClosed) {
		t.Fatal(err)
	}
	_, err = s.MarkRead("a")
	if !errors.Is(err, ErrStoreClosed) {
		t.Fatal(err)
	}
	_, _, err = s.MarkAllRead()
	if !errors.Is(err, ErrStoreClosed) {
		t.Fatal(err)
	}
	_, err = s.Dismiss("a")
	if !errors.Is(err, ErrStoreClosed) {
		t.Fatal(err)
	}
	_, err = s.Clear()
	if !errors.Is(err, ErrStoreClosed) {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s.Snapshot(), before) {
		t.Fatal("close lost snapshot")
	}
}
func TestConcurrentSnapshots(t *testing.T) {
	s := openTest(t, filepath.Join(t.TempDir(), StoreName), WithClock(func() time.Time { return epoch }))
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < 500; j++ {
				snap := s.Snapshot()
				if snap.TotalUnread != len(snap.Entries) {
					t.Error("inconsistent snapshot")
				}
			}
		}()
	}
	close(start)
	for i := 0; i < 50; i++ {
		recordTest(t, s, Entry{AlertID: fmt.Sprint(i), Kind: KindCallUser, ReplyID: "r"})
	}
	wg.Wait()
	// Holding the writer lock models a writer stalled in SQLite. Reads must
	// still complete synchronously, with no scheduling or elapsed-time premise.
	s.mu.Lock()
	_ = s.Snapshot()
	s.mu.Unlock()
}

func TestMarkAllReadSelectionAtMutation(t *testing.T) {
	now := epoch
	var s *Store
	addAfterCommit := false
	s = openTest(t, filepath.Join(t.TempDir(), StoreName), WithClock(func() time.Time { return now }), WithOnChange(func() {
		if addAfterCommit {
			addAfterCommit = false
			// finish releases the writer lock before notification. Insert an
			// arrival here, after selection but before MarkAllRead returns.
			recordTest(t, s, Entry{AlertID: "after", Kind: KindCallUser, ReplyID: "r"})
		}
	}))
	recordTest(t, s, Entry{AlertID: "expired", Kind: KindCallUser, ReplyID: "r"})
	now = epoch.Add(24 * time.Hour)
	recordTest(t, s, Entry{AlertID: "already", Kind: KindCallUser, ReplyID: "r", ReadAt: now.Format(time.RFC3339Nano)})
	recordTest(t, s, Entry{AlertID: "unread", Kind: KindCallUser, ReplyID: "r"})
	// A snapshot predating an arrival must not determine mutation selection.
	before := s.Snapshot()
	recordTest(t, s, Entry{AlertID: "arrived", Kind: KindCallUser, ReplyID: "r"})
	now = epoch.Add(Retention + time.Nanosecond)
	addAfterCommit = true
	selected, changed, err := s.MarkAllRead()
	if err != nil || !reflect.DeepEqual(selected, []string{"already", "unread", "arrived"}) || !reflect.DeepEqual(changed, []string{"unread", "arrived"}) {
		t.Fatalf("selected=%v changed=%v err=%v", selected, changed, err)
	}
	if len(before.Entries) != 3 || s.Snapshot().TotalUnread != 1 {
		t.Fatalf("snapshot=%+v after=%+v", before, s.Snapshot())
	}
	for _, e := range s.Snapshot().Entries {
		if (e.AlertID == "after") != (e.ReadAt == "") {
			t.Fatalf("mutation boundary lost: %+v", e)
		}
	}
	// Repeating mark-all still returns every live ID while reporting no
	// changes once all entries are read, and does not commit or notify.
	if _, _, err := s.MarkAllRead(); err != nil {
		t.Fatal(err)
	}
	ops := s.Ops()
	selected, changed, err = s.MarkAllRead()
	if err != nil || !reflect.DeepEqual(selected, []string{"already", "unread", "arrived", "after"}) || len(changed) != 0 || s.Ops() != ops {
		t.Fatalf("repeat selected=%v changed=%v ops=%d err=%v", selected, changed, s.Ops()-ops, err)
	}
}
