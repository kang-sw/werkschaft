package wslockhistory

import (
	"database/sql"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wssqlite"
)

func entry(now time.Time) Entry {
	code := 0
	return Entry{AttemptID: uuid.NewString(), HostID: "local", Lane: "build", ExitCode: &code,
		Command: "build", StartedAt: now.Add(-time.Minute).UnixMilli(), FinishedAt: now.UnixMilli()}
}
func TestStoreCommitMergeReopenClear(t *testing.T) {
	now := time.Now()
	path := filepath.Join(t.TempDir(), StoreName)
	var calls atomic.Int64
	s, err := Open(path, WithClock(func() time.Time { return now }), WithOnChange(func() { calls.Add(1) }))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	e := entry(now)
	before := s.Ops()
	first, changed, err := s.Record(e)
	if err != nil || !changed || s.Ops() != before+1 || calls.Load() != 1 {
		t.Fatal(first, changed, err, s.Ops())
	}
	_, changed, err = s.Record(e)
	if err != nil || changed || s.Ops() != before+1 || calls.Load() != 1 {
		t.Fatal("unchanged write", changed, err)
	}
	release := e
	release.ReleaseTiming = true
	release.Outcome = wslock.OutcomeFenced
	release.StartedAt = now.Add(-30 * time.Second).UnixMilli()
	release.FinishedAt = now.Add(-time.Second).UnixMilli()
	release.SyncDirs = []string{"src"}
	release.FetchStatus = &wslock.FetchStatus{State: wslock.FetchPartial, Missing: []string{"logs"}}
	merged, changed, err := s.Record(release)
	if err != nil || !changed || merged.Outcome != "fenced" || merged.StartedAt != release.StartedAt {
		t.Fatal(merged, changed, err)
	}
	if len(s.Snapshot().Entries) != 1 || s.Ops() != before+2 {
		t.Fatal(s.Snapshot(), s.Ops())
	}
	// The older hosted timing cannot replace a release wake, in either order.
	_, changed, err = s.Record(e)
	if err != nil || changed {
		t.Fatal(changed, err)
	}
	snap := s.Snapshot()
	snap.Entries[0].SyncDirs[0] = "mutated"
	*snap.Entries[0].ExitCode = 99
	snap.Entries[0].FetchStatus.Missing[0] = "mutated"
	if !reflect.DeepEqual(s.Snapshot().Entries[0], merged) {
		t.Fatal("snapshot aliases writer")
	}
	before = s.Ops()
	for i := 0; i < 1000; i++ {
		_ = s.Snapshot()
		_ = s.Revision()
	}
	if s.Ops() != before {
		t.Fatal("reads touched store")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := s.Snapshot().Entries; len(got) != 1 || !reflect.DeepEqual(got[0], merged) {
		t.Fatal(got, merged)
	}
	before = s.Ops()
	n, err := s.Clear()
	if err != nil || n != 1 || s.Ops() != before+1 {
		t.Fatal(n, err)
	}
	n, err = s.Clear()
	if err != nil || n != 0 || s.Ops() != before+1 {
		t.Fatal("empty clear committed", n, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if len(reopened.Snapshot().Entries) != 0 {
		t.Fatal("clear not durable")
	}
}
func TestStoreWakeFirstAndTimingProvenance(t *testing.T) {
	now := time.Now()
	path := filepath.Join(t.TempDir(), StoreName)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	wake := entry(now)
	wake.ReleaseTiming = true
	wake.Outcome = "timeout"
	if _, _, err = s.Record(wake); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	hosted := wake
	hosted.ReleaseTiming = false
	hosted.Outcome = "fail"
	hosted.ExecID = "exec_job"
	hosted.Owner = "lead"
	hosted.StartedAt -= 1000
	hosted.FinishedAt += 1000
	got, changed, err := s.Record(hosted)
	if err != nil || !changed || got.ExecID != "exec_job" || got.StartedAt != wake.StartedAt || got.FinishedAt != wake.FinishedAt || got.Outcome != "timeout" || len(s.Snapshot().Entries) != 1 {
		t.Fatal(got, changed, err)
	}
}
func TestStoreExpiredInputDoesNotCommitEmptyState(t *testing.T) {
	now := time.Now()
	s, err := Open(filepath.Join(t.TempDir(), StoreName), WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	before := s.Ops()
	e := entry(now.Add(-Retention - time.Hour))
	if _, changed, err := s.Record(e); err != nil || changed || s.Ops() != before || s.Revision() != 0 {
		t.Fatal(changed, err, s.Ops(), s.Revision())
	}
}
func TestStorePartialReleaseTimingAndExpiredReopen(t *testing.T) {
	now := time.Now()
	path := filepath.Join(t.TempDir(), StoreName)
	s, err := Open(path, WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	e := entry(now)
	if _, _, err = s.Record(e); err != nil {
		t.Fatal(err)
	}
	// An older release without payload clocks must not block a later full wake.
	wake := Entry{AttemptID: e.AttemptID, Lane: e.Lane, ReleaseTiming: true}
	if _, _, err = s.Record(wake); err != nil {
		t.Fatal(err)
	}
	wake.StartedAt, wake.FinishedAt = e.StartedAt+1, e.FinishedAt+1
	got, _, err := s.Record(wake)
	if err != nil || got.StartedAt != wake.StartedAt || got.FinishedAt != wake.FinishedAt {
		t.Fatal(got, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path, WithClock(func() time.Time { return now.Add(Retention + time.Hour) }))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if len(s.Snapshot().Entries) != 0 || s.Ops() != 2 {
		t.Fatal(s.Snapshot(), s.Ops())
	}
}
func TestStoreEvictionSharesInsertingCommit(t *testing.T) {
	now := time.Now()
	s, err := Open(filepath.Join(t.TempDir(), StoreName), WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i := 0; i < MaxEntries; i++ {
		e := entry(now)
		e.FinishedAt = now.Add(time.Duration(i-MaxEntries) * time.Millisecond).UnixMilli()
		if _, _, err = s.Record(e); err != nil {
			t.Fatal(err)
		}
	}
	before := s.Ops()
	e := entry(now)
	if _, _, err = s.Record(e); err != nil {
		t.Fatal(err)
	}
	snap := s.Snapshot()
	if len(snap.Entries) != MaxEntries || s.Ops() != before+1 {
		t.Fatal(len(snap.Entries), s.Ops(), before)
	}
	now = now.Add(Retention + time.Second)
	before = s.Ops()
	fresh := entry(now)
	if _, _, err = s.Record(fresh); err != nil {
		t.Fatal(err)
	}
	if len(s.Snapshot().Entries) != 1 || s.Ops() != before+1 {
		t.Fatal("age pruning was not atomic", s.Snapshot(), s.Ops())
	}
	// Read SQLite through the held handle in this test only to prove pruning was durable in that commit.
	var count int
	if err = s.db.QueryRow("SELECT count(*) FROM lock_history").Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
}
func TestStoreValidationClampsAndSchema(t *testing.T) {
	now := time.Now()
	path := filepath.Join(t.TempDir(), StoreName)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	before := s.Ops()
	for _, bad := range []Entry{{AttemptID: "bad", Lane: "build"}, {AttemptID: uuid.NewString(), Lane: "../bad"}, {AttemptID: uuid.NewString(), Lane: "build", Outcome: "timeout_124"}, {AttemptID: uuid.NewString(), Lane: "build", HostID: "-bad"}} {
		if _, _, err = s.Record(bad); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	if s.Ops() != before {
		t.Fatal("invalid input wrote")
	}
	e := entry(now)
	e.Command = strings.Repeat("a", 20000)
	e.TimeoutSec = 900000
	e.SyncDirs = make([]string, 200)
	got, _, err := s.Record(e)
	if err != nil || len(got.Command) != 16384 || got.TimeoutSec != wslock.MaxTimeoutSec || len(got.SyncDirs) != 128 {
		t.Fatal(got, err)
	}
	var version int
	var mode string
	if err = s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		t.Fatal(version, err)
	}
	if err = s.db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Fatal(mode, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("PRAGMA user_version=2"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if newer, err := Open(path); err == nil {
		newer.Close()
		t.Fatal("opened future schema")
	}
}
