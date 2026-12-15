package wslockhistory

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wssqlite"
)

func entry(now time.Time) Entry {
	code := 0
	return Entry{AttemptID: uuid.NewString(), HostID: "local", Lane: "build", ExitCode: &code,
		Command: "build", StartedAt: now.Add(-time.Minute).UnixMilli(), FinishedAt: now.UnixMilli()}
}
func TestStoreCommitMergeReopen(t *testing.T) {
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

func TestStoreWave2aFieldsMergeCloneAndT0Compat(t *testing.T) {
	now := time.Now()
	path := filepath.Join(t.TempDir(), StoreName)
	s, err := Open(path, WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	// Wave 1 baseline entry without Wave 2a fields remains readable at user_version=1.
	legacy := entry(now.Add(-2 * time.Minute))
	if _, _, err = s.Record(legacy); err != nil {
		t.Fatal(err)
	}
	// Hosted finish arrives first with priority/exclusive/breakaway, then release wake adds capacity/slot_index=0/slots.
	id := uuid.NewString()
	code := 0
	hosted := Entry{
		AttemptID: id, HostID: "local", Lane: "multi", Outcome: wslock.OutcomePass, ExitCode: &code,
		Command: "go test ./...", StartedAt: now.Add(-time.Minute).UnixMilli(), FinishedAt: now.UnixMilli(),
		Exclusive: true, Priority: wslock.PriorityUser, JobBreakaway: true,
	}
	if _, changed, err := s.Record(hosted); err != nil || !changed {
		t.Fatal(changed, err)
	}
	slotZero := 0
	wake := Entry{
		AttemptID: id, HostID: "local", Lane: "multi", Outcome: wslock.OutcomePass, ExitCode: &code,
		ReleaseTiming: true, StartedAt: now.Add(-50 * time.Second).UnixMilli(), FinishedAt: now.UnixMilli(),
		Capacity: 3, SlotIndex: &slotZero, Slots: []int{0, 1, 2},
	}
	merged, changed, err := s.Record(wake)
	if err != nil || !changed {
		t.Fatal(merged, changed, err)
	}
	if merged.Capacity != 3 || merged.SlotIndex == nil || *merged.SlotIndex != 0 || !reflect.DeepEqual(merged.Slots, []int{0, 1, 2}) || !merged.Exclusive || merged.Priority != wslock.PriorityUser || !merged.JobBreakaway {
		t.Fatalf("merged = %+v", merged)
	}
	// Mutating returned Snapshot pointers/slices must not alias stored entries.
	snap := s.Snapshot()
	for i := range snap.Entries {
		if snap.Entries[i].AttemptID == id {
			*snap.Entries[i].SlotIndex = 9
			snap.Entries[i].Slots[0] = 9
		}
	}
	for _, got := range s.Snapshot().Entries {
		if got.AttemptID == id && (*got.SlotIndex != 0 || got.Slots[0] != 0) {
			t.Fatalf("snapshot aliased Wave 2a fields: %+v", got)
		}
	}
	// Clamping and normalization: over-limit capacity clamps, invalid slot indexes (negative or >= MaxLaneSlots) drop without Slots fallback, unknown priority clears.
	neg := -1
	clamped := entry(now)
	clamped.Capacity = wslock.MaxLaneSlots + 50
	clamped.SlotIndex = &neg
	clamped.Slots = []int{-1, 2, wslock.MaxLaneSlots + 5}
	clamped.Priority = "bogus"
	gotClamped, _, err := s.Record(clamped)
	if err != nil || gotClamped.Capacity != wslock.MaxLaneSlots || gotClamped.SlotIndex != nil || !reflect.DeepEqual(gotClamped.Slots, []int{2}) || gotClamped.Priority != "" {
		t.Fatalf("clamped = %+v err=%v", gotClamped, err)
	}
	high := wslock.MaxLaneSlots
	highIdx := entry(now)
	highIdx.SlotIndex = &high
	highIdx.Slots = []int{3}
	gotHigh, _, err := s.Record(highIdx)
	if err != nil || gotHigh.SlotIndex != nil || !reflect.DeepEqual(gotHigh.Slots, []int{3}) {
		t.Fatalf("high SlotIndex = %+v err=%v", gotHigh, err)
	}
	// When SlotIndex is nil (not explicitly invalid), valid Slots[0] populates SlotIndex.
	fromSlots := entry(now)
	fromSlots.Slots = []int{4}
	gotFromSlots, _, err := s.Record(fromSlots)
	if err != nil || gotFromSlots.SlotIndex == nil || *gotFromSlots.SlotIndex != 4 {
		t.Fatalf("fromSlots = %+v err=%v", gotFromSlots, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path, WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	var found bool
	for _, got := range reopened.Snapshot().Entries {
		if got.AttemptID == id {
			found = true
			if !reflect.DeepEqual(got, merged) {
				t.Fatalf("reopened = %+v want %+v", got, merged)
			}
		}
	}
	if !found {
		t.Fatal("merged entry missing after reopen")
	}
}

func TestExternalHistoryMergeAttribution(t *testing.T) {
	external := Entry{External: true, PID: 42, Owner: "unknown external", Outcome: wslock.OutcomeReleased}
	fenced := merge(external, Entry{Outcome: wslock.OutcomeFenced})
	if !fenced.External || fenced.PID != 42 || fenced.Outcome != wslock.OutcomeFenced {
		t.Fatal(fenced)
	}
	managed := Entry{ExecID: "exec_owned", Owner: "lead", Outcome: wslock.OutcomePass}
	for _, got := range []Entry{merge(external, managed), merge(managed, external)} {
		if got.External || got.Owner != "lead" || got.PID != 42 || got.Outcome != wslock.OutcomePass {
			t.Fatal(got)
		}
	}
}

// This is the column list and upsert used by baseline 3ead9f959.
const baselineHistoryUpsert = "INSERT INTO lock_history(attempt_id,finished_at,release_timing,entry) VALUES(?,?,?,?) ON CONFLICT(attempt_id) DO UPDATE SET finished_at=excluded.finished_at,release_timing=excluded.release_timing,entry=excluded.entry"

func TestStoreElasticMetadataSurvivesBaselineWriter(t *testing.T) {
	now := time.Unix(1800000000, 0)
	path := filepath.Join(t.TempDir(), StoreName)
	clock := WithClock(func() time.Time { return now })
	s, err := Open(path, clock)
	if err != nil {
		t.Fatal(err)
	}
	e := entry(now)
	e.Tier, e.BaseCapacity = "elastic", 2
	if _, _, err := s.Record(e); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e.Tier, e.BaseCapacity = "", 0
	e.Owner, e.ReleaseTiming = "baseline enrichment", true
	second := entry(now.Add(time.Second))
	for _, legacy := range []Entry{e, second} {
		raw, err := json.Marshal(legacy)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(baselineHistoryUpsert, legacy.AttemptID, legacy.FinishedAt, legacy.ReleaseTiming, string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got := s.Snapshot().Entries
	if len(got) != 2 {
		t.Fatal(got)
	}
	if got[1].AttemptID != e.AttemptID || got[1].Tier != "elastic" || got[1].BaseCapacity != 2 || got[1].Owner != e.Owner || !got[1].ReleaseTiming {
		t.Fatal(got[1])
	}
	if got[0].AttemptID != second.AttemptID || got[0].Tier != "" || got[0].BaseCapacity != 0 {
		t.Fatal(got[0])
	}
}

func TestStoreLaneFallbackSurvivesBaselineWriter(t *testing.T) {
	now := time.Unix(1800000000, 0)
	path := filepath.Join(t.TempDir(), StoreName)
	clock := WithClock(func() time.Time { return now })
	s, err := Open(path, clock)
	if err != nil {
		t.Fatal(err)
	}
	e := entry(now)
	e.RequestedLane, e.LaneFallback = "heavy", true
	if _, _, err := s.Record(e); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e.RequestedLane, e.LaneFallback = "", false
	e.Owner, e.ReleaseTiming = "baseline enrichment", true
	second := entry(now.Add(time.Second))
	for _, legacy := range []Entry{e, second} {
		raw, err := json.Marshal(legacy)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(baselineHistoryUpsert, legacy.AttemptID, legacy.FinishedAt, legacy.ReleaseTiming, string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got := s.Snapshot().Entries
	if len(got) != 2 {
		t.Fatal(got)
	}
	if got[1].AttemptID != e.AttemptID || got[1].RequestedLane != "heavy" || !got[1].LaneFallback || got[1].Owner != e.Owner || !got[1].ReleaseTiming {
		t.Fatal(got[1])
	}
	if got[0].AttemptID != second.AttemptID || got[0].RequestedLane != "" || got[0].LaneFallback {
		t.Fatal(got[0])
	}
}

func TestStoreMigratesBaselineSchemaInPlace(t *testing.T) {
	now := time.Unix(1800000000, 0)
	path := filepath.Join(t.TempDir(), StoreName)
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE lock_history (attempt_id TEXT PRIMARY KEY, finished_at INTEGER NOT NULL, release_timing INTEGER NOT NULL, entry TEXT NOT NULL); PRAGMA user_version=1"); err != nil {
		t.Fatal(err)
	}
	e := entry(now)
	raw, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(baselineHistoryUpsert, e.AttemptID, e.FinishedAt, false, string(raw)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		s, err := Open(path, WithClock(func() time.Time { return now }))
		if err != nil {
			t.Fatal(err)
		}
		var version int
		if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 1 {
			t.Fatal(version, err)
		}
		got := s.Snapshot().Entries
		if len(got) != 1 || !reflect.DeepEqual(got[0], clone(e)) {
			t.Fatal(got, e)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStorePrunedNewInputNoopAndExistingDeletion(t *testing.T) {
	now := time.Now()
	s, err := Open(filepath.Join(t.TempDir(), StoreName), WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	kept := entry(now)
	if _, _, err := s.Record(kept); err != nil {
		t.Fatal(err)
	}
	before, rev := s.Ops(), s.Revision()
	old := entry(now.Add(-Retention - time.Millisecond))
	if _, changed, err := s.Record(old); err != nil || changed || s.Ops() != before || s.Revision() != rev {
		t.Fatal("pruning only new input must not commit", changed, err, s.Ops())
	}
	update := kept
	update.ReleaseTiming = true
	update.FinishedAt = old.FinishedAt
	if _, changed, err := s.Record(update); err != nil || !changed || s.Ops() != before+1 || len(s.Snapshot().Entries) != 0 {
		t.Fatal("updating then pruning an existing row must delete", changed, err, s.Ops())
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM lock_history").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}

func TestStoreSevenDayBoundary(t *testing.T) {
	if Retention != 7*24*time.Hour || MaxEntries != 10000 {
		t.Fatal(Retention, MaxEntries)
	}
	now := time.Now()
	s, err := Open(filepath.Join(t.TempDir(), StoreName), WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cutoff := entry(now.Add(-7 * 24 * time.Hour))
	for _, e := range []Entry{entry(now.Add(-3 * 24 * time.Hour)), cutoff, entry(now.Add(-7*24*time.Hour - time.Millisecond))} {
		if _, _, err := s.Record(e); err != nil {
			t.Fatal(err)
		}
	}
	rows := s.Snapshot().Entries
	if len(rows) != 2 || rows[1].AttemptID != cutoff.AttemptID {
		t.Fatal(rows)
	}
}

func TestStoreLaneFallbackMergeSticky(t *testing.T) {
	now := time.Now()
	for _, reverse := range []bool{false, true} {
		s, err := Open(filepath.Join(t.TempDir(), StoreName))
		if err != nil {
			t.Fatal(err)
		}
		e := entry(now)
		fallback := e
		fallback.RequestedLane = "heavy"
		fallback.LaneFallback = true
		a, b := fallback, e
		if reverse {
			a, b = b, a
		}
		if _, _, err = s.Record(a); err != nil {
			t.Fatal(err)
		}
		got, _, err := s.Record(b)
		if err != nil {
			t.Fatal(err)
		}
		if got.RequestedLane != "heavy" || !got.LaneFallback {
			t.Fatal(got)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStoreCallReasonRoundTripDistinctFromOutcomeReason(t *testing.T) {
	now := time.Unix(1800000000, 0)
	path := filepath.Join(t.TempDir(), StoreName)
	clock := WithClock(func() time.Time { return now })
	s, err := Open(path, clock)
	if err != nil {
		t.Fatal(err)
	}
	e := entry(now)
	e.Reason = "fenced due to holder timeout"
	e.CallReason = "run mcp unit tests"
	got, changed, err := s.Record(e)
	if err != nil || !changed {
		t.Fatalf("Record failed: changed=%v err=%v", changed, err)
	}
	if got.CallReason != "run mcp unit tests" || got.Reason != "fenced due to holder timeout" {
		t.Fatalf("unexpected recorded entry: %+v", got)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	rows := reopened.Snapshot().Entries
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want 1", len(rows))
	}
	if rows[0].CallReason != "run mcp unit tests" || rows[0].Reason != "fenced due to holder timeout" {
		t.Fatalf("reopened entry mismatch: %+v", rows[0])
	}
}

func TestStoreCallReasonStickyMerge(t *testing.T) {
	now := time.Unix(1800000000, 0)
	for _, tc := range []struct {
		name       string
		wakeFirst  bool
		wantReason string
	}{
		{name: "hosted_then_wake", wakeFirst: false, wantReason: "timeout"},
		{name: "wake_then_hosted", wakeFirst: true, wantReason: "fenced"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := Open(filepath.Join(t.TempDir(), StoreName), WithClock(func() time.Time { return now }))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			hosted := entry(now)
			hosted.ExecID = "exec_call_reason"
			hosted.Owner = "lead"
			hosted.CallReason = "verify auth flow"
			hosted.Reason = ""

			wake := entry(now)
			wake.AttemptID = hosted.AttemptID
			wake.ReleaseTiming = true
			wake.CallReason = ""
			wake.Reason = tc.wantReason

			first, second := hosted, wake
			if tc.wakeFirst {
				first, second = wake, hosted
			}
			if _, _, err := s.Record(first); err != nil {
				t.Fatal(err)
			}
			got, changed, err := s.Record(second)
			if err != nil || !changed {
				t.Fatalf("second Record failed: changed=%v err=%v", changed, err)
			}
			if got.CallReason != "verify auth flow" || got.Reason != tc.wantReason {
				t.Fatalf("merged = %+v, want CallReason=%q Reason=%q", got, "verify auth flow", tc.wantReason)
			}
		})
	}

	// First non-empty CallReason wins without blocking Reason fill.
	s, err := Open(filepath.Join(t.TempDir(), StoreName), WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	first := entry(now)
	first.CallReason = "initial caller intent"
	first.Reason = ""
	if _, _, err := s.Record(first); err != nil {
		t.Fatal(err)
	}
	second := entry(now)
	second.AttemptID = first.AttemptID
	second.CallReason = "second caller intent"
	second.Reason = "lock outcome"
	got, changed, err := s.Record(second)
	if err != nil || !changed {
		t.Fatalf("overwrite merge failed: changed=%v err=%v", changed, err)
	}
	if got.CallReason != "initial caller intent" || got.Reason != "lock outcome" {
		t.Fatalf("got = %+v, want CallReason=%q Reason=%q", got, "initial caller intent", "lock outcome")
	}
}

func TestStoreCallReasonNormalizeUTF8Bound(t *testing.T) {
	now := time.Unix(1800000000, 0)
	s, err := Open(filepath.Join(t.TempDir(), StoreName), WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Exact 512 bytes (509 ASCII + 3-byte Korean rune) stays intact, and Reason (>512) is not bounded to 512.
	exact := entry(now)
	exact.CallReason = strings.Repeat("a", 509) + "한"
	exact.Reason = strings.Repeat("r", 700)
	gotExact, _, err := s.Record(exact)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotExact.CallReason) != 512 || !utf8.ValidString(gotExact.CallReason) || gotExact.CallReason != exact.CallReason {
		t.Fatalf("exact 512-byte CallReason modified: len=%d valid=%v", len(gotExact.CallReason), utf8.ValidString(gotExact.CallReason))
	}
	if len(gotExact.Reason) != 700 {
		t.Fatalf("Reason was unexpectedly bounded: len=%d", len(gotExact.Reason))
	}

	// 3-byte Korean rune straddling byte 512 truncates cleanly at valid UTF-8 boundary.
	korean := entry(now)
	korean.CallReason = strings.Repeat("a", 510) + "한글"
	gotKorean, _, err := s.Record(korean)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotKorean.CallReason) != 510 || !utf8.ValidString(gotKorean.CallReason) || gotKorean.CallReason != strings.Repeat("a", 510) {
		t.Fatalf("korean boundary truncation failed: len=%d valid=%v got=%q", len(gotKorean.CallReason), utf8.ValidString(gotKorean.CallReason), gotKorean.CallReason)
	}

	// 4-byte emoji straddling byte 512 truncates cleanly at valid UTF-8 boundary.
	emoji := entry(now)
	emoji.CallReason = strings.Repeat("b", 509) + "😀"
	gotEmoji, _, err := s.Record(emoji)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotEmoji.CallReason) != 509 || !utf8.ValidString(gotEmoji.CallReason) || gotEmoji.CallReason != strings.Repeat("b", 509) {
		t.Fatalf("emoji boundary truncation failed: len=%d valid=%v got=%q", len(gotEmoji.CallReason), utf8.ValidString(gotEmoji.CallReason), gotEmoji.CallReason)
	}
}

func TestStoreCallReasonMigrationAndSurvivesBaselineWriter(t *testing.T) {
	now := time.Unix(1800000000, 0)
	path := filepath.Join(t.TempDir(), StoreName)
	clock := WithClock(func() time.Time { return now })

	// Pre-existing schema-1 DB without call_reason column.
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE lock_history (attempt_id TEXT PRIMARY KEY, finished_at INTEGER NOT NULL, release_timing INTEGER NOT NULL, entry TEXT NOT NULL); PRAGMA user_version=1"); err != nil {
		t.Fatal(err)
	}
	legacyRow := entry(now.Add(-time.Second))
	legacyRaw, err := json.Marshal(legacyRow)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(baselineHistoryUpsert, legacyRow.AttemptID, legacyRow.FinishedAt, false, string(legacyRaw)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path, clock)
	if err != nil {
		t.Fatal(err)
	}
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		s.Close()
		t.Fatalf("user_version = %d, err = %v", version, err)
	}
	e := entry(now)
	e.CallReason = "build release binary"
	e.Reason = "completed"
	if _, changed, err := s.Record(e); err != nil || !changed {
		s.Close()
		t.Fatalf("Record failed: changed=%v err=%v", changed, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Simulate an older 0.55.x baseline writer rewriting the entry JSON without call_reason.
	db, err = sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	e.CallReason = ""
	e.Owner = "baseline enrichment"
	e.ReleaseTiming = true
	e.Reason = "baseline reason"
	second := entry(now.Add(time.Second))
	for _, legacy := range []Entry{e, second} {
		raw, err := json.Marshal(legacy)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(baselineHistoryUpsert, legacy.AttemptID, legacy.FinishedAt, legacy.ReleaseTiming, string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got := reopened.Snapshot().Entries
	if len(got) != 3 {
		t.Fatalf("got %d entries, want 3: %+v", len(got), got)
	}
	// Newest first: second (now+1s), e (now), legacyRow (now-1s).
	if got[0].AttemptID != second.AttemptID || got[0].CallReason != "" {
		t.Fatalf("second entry = %+v", got[0])
	}
	if got[1].AttemptID != e.AttemptID || got[1].CallReason != "build release binary" || got[1].Owner != "baseline enrichment" || !got[1].ReleaseTiming || got[1].Reason != "baseline reason" {
		t.Fatalf("upgraded entry lost call_reason or baseline fields: %+v", got[1])
	}
	if got[2].AttemptID != legacyRow.AttemptID || got[2].CallReason != "" {
		t.Fatalf("legacy entry = %+v", got[2])
	}
}

func TestStoreCancelledTimingDurableMerge(t *testing.T) {
	now := time.Unix(1800000000, 0)
	zero, one := 0, 1
	for _, outcome := range []string{wslock.OutcomeCancelled, wslock.OutcomeFail, wslock.OutcomePass} {
		for _, index := range []*int{nil, &zero} {
			for _, exclusive := range []bool{false, true} {
				for _, reverse := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s/index=%v/exclusive=%v/reverse=%v", outcome, index != nil, exclusive, reverse), func(t *testing.T) {
						path := filepath.Join(t.TempDir(), StoreName)
						clock := WithClock(func() time.Time { return now })
						s, err := Open(path, clock)
						if err != nil {
							t.Fatal(err)
						}
						defer func() { s.Close() }()
						hosted := entry(now)
						hosted.Outcome = outcome
						hosted.ExecID = "hosted"
						wake := Entry{AttemptID: hosted.AttemptID, HostID: hosted.HostID, Lane: hosted.Lane,
							Outcome: wslock.OutcomeCancelled, ReleaseTiming: true,
							EnqueuedAt: now.Add(-time.Minute).UnixMilli(), FinishedAt: now.UnixMilli(),
							SlotIndex: index, Exclusive: exclusive}
						first, second := hosted, wake
						if reverse {
							first, second = second, first
						}
						for _, e := range []Entry{first, second, hosted} {
							if _, _, err := s.Record(e); err != nil {
								t.Fatal(err)
							}
							if err := s.Close(); err != nil {
								t.Fatal(err)
							}
							s, err = Open(path, clock)
							if err != nil {
								t.Fatal(err)
							}
						}
						got := s.Snapshot().Entries[0]
						if got.StartedAt != 0 || !got.ReleaseTiming || got.Outcome != wslock.OutcomeCancelled ||
							got.EnqueuedAt != wake.EnqueuedAt || got.FinishedAt != wake.FinishedAt ||
							got.Exclusive != exclusive || !reflect.DeepEqual(got.SlotIndex, index) || len(got.Slots) != 0 {
							t.Fatalf("unacquired cancellation lost: %+v", got)
						}
					})
				}
			}
		}
	}
	// Genuine acquisition evidence must survive a partial cancellation wake,
	// regardless of arrival order, and a full release must enrich partial timing.
	for _, tc := range []struct {
		name  string
		start bool
		slots []int
		index *int
	}{
		{"controller_start_slot_zero", true, []int{0}, &zero},
		{"controller_start_only", true, nil, nil},
		{"explicit_slot_zero", false, []int{0}, &zero},
		{"nonzero_index", false, nil, &one},
	} {
		for _, reverse := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/reverse=%v", tc.name, reverse), func(t *testing.T) {
				path := filepath.Join(t.TempDir(), StoreName)
				clock := WithClock(func() time.Time { return now })
				s, err := Open(path, clock)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { s.Close() }()
				full := entry(now)
				full.ReleaseTiming = true
				full.Outcome = wslock.OutcomeCancelled
				full.Slots, full.SlotIndex = tc.slots, tc.index
				if !tc.start {
					full.ReleaseTiming = false
				}
				partial := Entry{AttemptID: full.AttemptID, HostID: full.HostID, Lane: full.Lane,
					Outcome: wslock.OutcomeCancelled, ReleaseTiming: true, FinishedAt: full.FinishedAt}
				first, second := full, partial
				if reverse {
					first, second = second, first
				}
				for _, e := range []Entry{first, second} {
					if _, _, err := s.Record(e); err != nil {
						t.Fatal(err)
					}
					if err := s.Close(); err != nil {
						t.Fatal(err)
					}
					s, err = Open(path, clock)
					if err != nil {
						t.Fatal(err)
					}
				}
				got := s.Snapshot().Entries[0]
				if got.StartedAt != full.StartedAt || !reflect.DeepEqual(got.Slots, full.Slots) ||
					!reflect.DeepEqual(got.SlotIndex, full.SlotIndex) {
					t.Fatalf("acquisition evidence lost: %+v", got)
				}
			})
		}
	}
}
