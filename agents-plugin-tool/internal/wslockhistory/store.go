// Package wslockhistory retains completed lock attempts with RAM-only reads.
package wslockhistory

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wssqlite"
	_ "modernc.org/sqlite"
)

const (
	StoreName  = "exec-lock-history.db"
	MaxEntries = 10000
	Retention  = 7 * 24 * time.Hour
)

var ErrStoreClosed = errors.New("execution history store is closed")

// Entry deliberately contains no session address. ReleaseTiming identifies a
// controller's payload clock, which takes precedence over the holder's clock.
// It is persisted separately so merge order is stable across daemon restarts.
type Entry struct {
	External      bool                `json:"external,omitempty"`
	PID           int                 `json:"pid,omitempty"`
	AttemptID     string              `json:"attempt_id"`
	HostID        string              `json:"host_id"`
	Lane          string              `json:"lane"`
	ExecID        string              `json:"exec_id"`
	Owner         string              `json:"owner"`
	Outcome       string              `json:"outcome"`
	ExitCode      *int                `json:"exit_code"`
	Signal        string              `json:"signal,omitempty"`
	ShortLabel    string              `json:"short_label"`
	Command       string              `json:"command"`
	Cwd           string              `json:"cwd"`
	EnqueuedAt    int64               `json:"enqueued_at,omitempty"`
	StartedAt     int64               `json:"started_at"`
	FinishedAt    int64               `json:"finished_at"`
	TimeoutSec    int                 `json:"timeout_sec"`
	SyncDirs      []string            `json:"sync_dirs"`
	FetchPaths    []string            `json:"fetch_paths"`
	FetchStatus   *wslock.FetchStatus `json:"fetch_status"`
	Reason        string              `json:"reason,omitempty"`
	CallReason    string              `json:"call_reason,omitempty"`
	Tier          string              `json:"tier,omitempty"`
	BaseCapacity  int                 `json:"base_capacity,omitempty"`
	Capacity      int                 `json:"capacity,omitempty"`
	SlotIndex     *int                `json:"slot_index,omitempty"`
	Slots         []int               `json:"slots,omitempty"`
	Exclusive     bool                `json:"exclusive,omitempty"`
	Priority      string              `json:"priority,omitempty"`
	JobBreakaway  bool                `json:"job_breakaway,omitempty"`
	ReleaseTiming bool                `json:"-"`
	// Lane is the effective pool lane. RequestedLane/LaneFallback record an
	// undeclared CLI lane that fell back to "default"; like Tier/BaseCapacity
	// they persist in additive defaulted lock_history columns because an older
	// binary's baseline rewrite of the entry JSON drops unknown fields.
	RequestedLane string `json:"requested_lane,omitempty"`
	LaneFallback  bool   `json:"lane_fallback,omitempty"`
}
type Snapshot struct {
	Revision uint64
	Entries  []Entry // Newest completion first; owned by the caller.
}
type Option func(*Store)

func WithClock(f func() time.Time) Option { return func(s *Store) { s.clock = f } }
func WithOnChange(f func()) Option        { return func(s *Store) { s.onChange = f } }

// Store is Type 4 queried structured history. Ops counts startup loads and
// committed mutations (equivalent to wsalerthistory), not SQLite syscalls.
// Snapshot and Revision never call SQLite or perform filesystem operations.
type Store struct {
	mu        sync.Mutex
	db        *sql.DB
	entries   []Entry
	published atomic.Pointer[Snapshot]
	ops       atomic.Int64
	revision  uint64
	closed    bool
	clock     func() time.Time
	onChange  func()
}

func Open(path string, opts ...Option) (*Store, error) {
	s := &Store{clock: time.Now}
	for _, opt := range opts {
		opt(s)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		return nil, err
	}
	s.db = db
	db.SetMaxOpenConns(1)
	fail := func(err error) (*Store, error) { _ = db.Close(); return nil, err }
	var version int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return fail(err)
	}
	if version > 1 {
		return fail(fmt.Errorf("execution history store has a newer schema: %d", version))
	}
	for _, q := range []string{"PRAGMA busy_timeout=5000", "PRAGMA journal_mode=WAL", "PRAGMA synchronous=NORMAL"} {
		if _, err = db.Exec(q); err != nil {
			return fail(err)
		}
	}
	if version == 0 {
		if err = s.transaction(func(tx *sql.Tx) error {
			_, e := tx.Exec("CREATE TABLE lock_history (attempt_id TEXT PRIMARY KEY, finished_at INTEGER NOT NULL, release_timing INTEGER NOT NULL, entry TEXT NOT NULL, tier TEXT NOT NULL DEFAULT '', base_capacity INTEGER NOT NULL DEFAULT 0, requested_lane TEXT NOT NULL DEFAULT '', lane_fallback INTEGER NOT NULL DEFAULT 0, call_reason TEXT NOT NULL DEFAULT ''); PRAGMA user_version=1")
			return e
		}); err != nil {
			return fail(err)
		}
	}
	// Keep schema 1: older writers name their columns and preserve these additions.
	if err = s.transaction(func(tx *sql.Tx) error {
		rows, err := tx.Query("PRAGMA table_info(lock_history)")
		if err != nil {
			return err
		}
		columns := make(map[string]bool)
		for rows.Next() {
			var cid, notNull, primaryKey int
			var name, kind string
			var defaultValue sql.NullString
			if err := rows.Scan(&cid, &name, &kind, &notNull, &defaultValue, &primaryKey); err != nil {
				_ = rows.Close()
				return err
			}
			columns[name] = true
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for _, column := range []struct{ name, definition string }{
			{"tier", "TEXT NOT NULL DEFAULT ''"},
			{"base_capacity", "INTEGER NOT NULL DEFAULT 0"},
			{"requested_lane", "TEXT NOT NULL DEFAULT ''"},
			{"lane_fallback", "INTEGER NOT NULL DEFAULT 0"},
			{"call_reason", "TEXT NOT NULL DEFAULT ''"},
		} {
			if !columns[column.name] {
				if _, err := tx.Exec("ALTER TABLE lock_history ADD COLUMN " + column.name + " " + column.definition); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		return fail(err)
	}
	rows, err := db.Query("SELECT entry,release_timing,tier,base_capacity,requested_lane,lane_fallback,call_reason FROM lock_history ORDER BY finished_at,attempt_id")
	if err != nil {
		return fail(err)
	}
	for rows.Next() {
		var raw string
		var e Entry
		var release bool
		var tier string
		var baseCapacity int
		var requestedLane string
		var laneFallback bool
		var callReason string
		if err = rows.Scan(&raw, &release, &tier, &baseCapacity, &requestedLane, &laneFallback, &callReason); err == nil {
			err = json.Unmarshal([]byte(raw), &e)
		}
		if err != nil {
			_ = rows.Close()
			return fail(err)
		}
		if tier != "" {
			e.Tier = tier
		}
		if baseCapacity > 0 {
			e.BaseCapacity = baseCapacity
		}
		if requestedLane != "" {
			e.RequestedLane = requestedLane
		}
		e.LaneFallback = e.LaneFallback || laneFallback
		if callReason != "" {
			e.CallReason = callReason
		}
		e.ReleaseTiming = release
		s.entries = append(s.entries, e)
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return fail(err)
	}
	s.ops.Add(1)
	kept, dropped := prune(s.entries, s.clock())
	if len(dropped) > 0 {
		if err = s.transaction(func(tx *sql.Tx) error { return deleteEntries(tx, dropped) }); err != nil {
			return fail(err)
		}
		s.ops.Add(1)
		s.revision++
	}
	s.entries = kept
	s.publish()
	if len(dropped) > 0 && s.onChange != nil {
		s.onChange()
	}
	return s, nil
}
func (s *Store) transaction(fn func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}
func bounded(v string, n int) string {
	v = strings.ToValidUTF8(v, "")
	if len(v) > n {
		v = v[:n]
		v = strings.ToValidUTF8(v, "")
	}
	return v
}
func paths(v []string) []string {
	out := make([]string, 0, min(len(v), 128))
	for _, p := range v[:min(len(v), 128)] {
		out = append(out, bounded(p, 4096))
	}
	return out
}
func normalize(e Entry) (Entry, error) {
	id, err := uuid.Parse(e.AttemptID)
	if err != nil || id == uuid.Nil || id.String() != e.AttemptID {
		return e, errors.New("invalid canonical attempt UUID")
	}
	if wslock.ValidateLane(e.Lane) != nil {
		return e, errors.New("invalid history lane")
	}
	if e.HostID == "" {
		e.HostID = "local"
	}
	if e.HostID != "local" && wslockremote.ValidateProfileName(e.HostID) != nil {
		return e, errors.New("invalid history host")
	}
	e.ExecID = bounded(e.ExecID, 128)
	e.Owner = bounded(e.Owner, 256)
	e.Signal = bounded(e.Signal, 64)
	e.Command = bounded(e.Command, 16384)
	e.Cwd = bounded(e.Cwd, 4096)
	e.ShortLabel = bounded(e.ShortLabel, 160)
	e.Reason = bounded(e.Reason, 2048)
	e.CallReason = bounded(e.CallReason, 512)
	e.TimeoutSec = max(0, min(e.TimeoutSec, wslock.MaxTimeoutSec))
	e.EnqueuedAt = max(0, e.EnqueuedAt)
	e.StartedAt = max(0, e.StartedAt)
	e.FinishedAt = max(0, e.FinishedAt)
	e.Capacity = max(0, min(e.Capacity, wslock.MaxLaneSlots))
	if len(e.Slots) > 0 {
		slots := make([]int, 0, min(len(e.Slots), wslock.MaxLaneSlots))
		for _, sl := range e.Slots {
			if sl >= 0 && sl < wslock.MaxLaneSlots {
				slots = append(slots, sl)
				if len(slots) >= wslock.MaxLaneSlots {
					break
				}
			}
		}
		if len(slots) > 0 {
			e.Slots = slots
		} else {
			e.Slots = nil
		}
	} else {
		e.Slots = nil
	}
	if e.SlotIndex != nil {
		if *e.SlotIndex >= 0 && *e.SlotIndex < wslock.MaxLaneSlots {
			idx := *e.SlotIndex
			e.SlotIndex = &idx
		} else {
			e.SlotIndex = nil
		}
	} else if len(e.Slots) > 0 {
		idx := e.Slots[0]
		e.SlotIndex = &idx
	}
	if e.Priority != "" && e.Priority != wslock.PriorityNormal && e.Priority != wslock.PriorityUser {
		e.Priority = ""
	}
	e.SyncDirs = paths(e.SyncDirs)
	e.FetchPaths = paths(e.FetchPaths)
	if e.ExitCode != nil {
		code := *e.ExitCode
		e.ExitCode = &code
	}
	if e.FetchStatus != nil {
		f := *e.FetchStatus
		switch f.State {
		case wslock.FetchOK, wslock.FetchPartial, wslock.FetchFailed, wslock.FetchSkipped:
		default:
			return e, errors.New("invalid fetch status")
		}
		f.Fetched = paths(f.Fetched)
		f.Missing = paths(f.Missing)
		f.Error = bounded(f.Error, 2048)
		e.FetchStatus = &f
	}
	if e.Outcome != "" && !wslock.ValidOutcome(e.Outcome) {
		return e, errors.New("invalid history outcome")
	}
	return e, nil
}
func merge(old, next Entry) Entry {
	out := old
	out.External = old.External || next.External
	if out.PID == 0 {
		out.PID = next.PID
	}
	if old.ExecID != "" || next.ExecID != "" {
		out.External = false
		if next.ExecID != "" && next.Owner != "" {
			out.Owner = next.Owner
		}
	}
	out.Outcome = wslock.MergeOutcome(old.Outcome, next.Outcome)
	fill := func(dst *string, src string) {
		if *dst == "" {
			*dst = src
		}
	}
	fill(&out.ExecID, next.ExecID)
	fill(&out.Owner, next.Owner)
	fill(&out.Signal, next.Signal)
	fill(&out.Command, next.Command)
	fill(&out.Cwd, next.Cwd)
	fill(&out.ShortLabel, next.ShortLabel)
	fill(&out.Reason, next.Reason)
	fill(&out.CallReason, next.CallReason)
	fill(&out.RequestedLane, next.RequestedLane)
	out.LaneFallback = old.LaneFallback || next.LaneFallback
	if out.ExitCode == nil {
		out.ExitCode = next.ExitCode
	}
	if out.TimeoutSec == 0 {
		out.TimeoutSec = next.TimeoutSec
	}
	if len(out.SyncDirs) == 0 {
		out.SyncDirs = next.SyncDirs
	}
	if len(out.FetchPaths) == 0 {
		out.FetchPaths = next.FetchPaths
	}
	if out.FetchStatus == nil {
		out.FetchStatus = next.FetchStatus
	}
	if out.Capacity == 0 || next.ReleaseTiming && next.Capacity > 0 {
		out.Capacity = next.Capacity
	} else if next.Capacity > out.Capacity {
		out.Capacity = next.Capacity
	}
	if out.SlotIndex == nil || next.ReleaseTiming && next.SlotIndex != nil {
		out.SlotIndex = next.SlotIndex
	}
	if len(out.Slots) == 0 || next.ReleaseTiming && len(next.Slots) > 0 {
		out.Slots = next.Slots
	}
	out.Exclusive = out.Exclusive || next.Exclusive
	if next.Tier != "" {
		out.Tier = next.Tier
	}
	if next.BaseCapacity > 0 {
		out.BaseCapacity = next.BaseCapacity
	}
	out.JobBreakaway = out.JobBreakaway || next.JobBreakaway
	if next.Priority == wslock.PriorityUser || out.Priority == "" && next.Priority != "" {
		out.Priority = next.Priority
	}
	if out.EnqueuedAt == 0 || next.ReleaseTiming && next.EnqueuedAt != 0 {
		out.EnqueuedAt = next.EnqueuedAt
	}
	// A controller with only queue evidence owns the zero acquisition clock too.
	// Legacy wakes may carry a synthetic index zero; explicit slots and positive
	// controller starts still prove acquisition. Keep this derivable after reopen.
	queuedWithoutStart := func(e Entry) bool {
		return e.ReleaseTiming && e.EnqueuedAt > 0 && e.StartedAt == 0 &&
			e.SlotIndex == nil && len(e.Slots) == 0
	}
	cancelledWithoutStart := func(e Entry) bool {
		return e.ReleaseTiming && e.Outcome == wslock.OutcomeCancelled && e.StartedAt == 0
	}
	switch {
	case next.ReleaseTiming && next.StartedAt > 0:
		out.StartedAt = next.StartedAt
	case old.ReleaseTiming && old.StartedAt > 0:
		// Preserve a genuine controller start through partial release updates.
	case (queuedWithoutStart(old) || queuedWithoutStart(next)) &&
		len(out.Slots) == 0 && out.SlotIndex == nil:
		out.StartedAt = 0
	case (cancelledWithoutStart(old) || cancelledWithoutStart(next)) &&
		len(out.Slots) == 0 && (out.SlotIndex == nil || *out.SlotIndex == 0):
		out.StartedAt = 0
	case out.StartedAt == 0:
		out.StartedAt = next.StartedAt
	}
	if out.FinishedAt == 0 || next.ReleaseTiming && next.FinishedAt != 0 {
		out.FinishedAt = next.FinishedAt
	}
	out.ReleaseTiming = old.ReleaseTiming || next.ReleaseTiming
	return out
}
func (s *Store) publish() {
	snap := &Snapshot{Revision: s.revision, Entries: make([]Entry, len(s.entries))}
	for i, e := range s.entries {
		snap.Entries[len(s.entries)-1-i] = e
	}
	s.published.Store(snap)
}
func clone(e Entry) Entry {
	e.SyncDirs = append([]string{}, e.SyncDirs...)
	e.FetchPaths = append([]string{}, e.FetchPaths...)
	if e.SlotIndex != nil {
		idx := *e.SlotIndex
		e.SlotIndex = &idx
	}
	if len(e.Slots) > 0 {
		e.Slots = append([]int(nil), e.Slots...)
	} else {
		e.Slots = nil
	}
	if e.ExitCode != nil {
		code := *e.ExitCode
		e.ExitCode = &code
	}
	if e.FetchStatus != nil {
		f := *e.FetchStatus
		f.Fetched = append([]string{}, f.Fetched...)
		f.Missing = append([]string{}, f.Missing...)
		e.FetchStatus = &f
	}
	return e
}
func (s *Store) Snapshot() Snapshot {
	snap := s.published.Load()
	out := Snapshot{Entries: []Entry{}}
	if snap != nil {
		out.Revision = snap.Revision
		for _, e := range snap.Entries {
			out.Entries = append(out.Entries, clone(e))
		}
	}
	return out
}
func (s *Store) Revision() uint64 {
	if snap := s.published.Load(); snap != nil {
		return snap.Revision
	}
	return 0
}
func (s *Store) Ops() int64 { return s.ops.Load() }
func (s *Store) finish(changed bool) {
	s.mu.Unlock()
	if changed && s.onChange != nil {
		s.onChange()
	}
}

// Record upserts by attempt UUID. Enrichment and oldest-first count/age
// retention share the inserting transaction; an identical merge writes nothing.
func (s *Store) Record(e Entry) (Entry, bool, error) {
	e, err := normalize(e)
	if err != nil {
		return e, false, err
	}
	s.mu.Lock()
	changed := false
	defer func() { s.finish(changed) }()
	if s.closed {
		return e, false, ErrStoreClosed
	}
	next := append([]Entry{}, s.entries...)
	found := -1
	for i, old := range next {
		if old.AttemptID == e.AttemptID {
			found = i
			e = merge(old, e)
			break
		}
	}
	if e.Outcome == "" {
		code := -1
		if e.ExitCode != nil {
			code = *e.ExitCode
		}
		e.Outcome = wslock.OutcomeFromExit(code)
	}
	if e.FinishedAt == 0 {
		e.FinishedAt = s.clock().UnixMilli()
	}
	if e.ShortLabel == "" {
		e.ShortLabel = bounded(e.Command, 160)
	}
	if found >= 0 {
		if reflect.DeepEqual(next[found], e) {
			return clone(e), false, nil
		}
		next[found] = e
	} else {
		next = append(next, e)
	}
	sort.Slice(next, func(i, j int) bool {
		if next[i].FinishedAt != next[j].FinishedAt {
			return next[i].FinishedAt < next[j].FinishedAt
		}
		return next[i].AttemptID < next[j].AttemptID
	})
	next, dropped := prune(next, s.clock())
	// Only a newly inserted row pruned by itself can leave the store unchanged.
	// Updating an existing row that is then pruned must commit its deletion.
	if found < 0 && len(dropped) == 1 && dropped[0].AttemptID == e.AttemptID {
		return clone(e), false, nil
	}
	raw, err := json.Marshal(e)
	if err != nil {
		return e, false, err
	}
	err = s.transaction(func(tx *sql.Tx) error {
		if _, err := tx.Exec("INSERT INTO lock_history(attempt_id,finished_at,release_timing,entry,tier,base_capacity,requested_lane,lane_fallback,call_reason) VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(attempt_id) DO UPDATE SET finished_at=excluded.finished_at,release_timing=excluded.release_timing,entry=excluded.entry,tier=excluded.tier,base_capacity=excluded.base_capacity,requested_lane=excluded.requested_lane,lane_fallback=excluded.lane_fallback,call_reason=excluded.call_reason", e.AttemptID, e.FinishedAt, e.ReleaseTiming, string(raw), e.Tier, e.BaseCapacity, e.RequestedLane, e.LaneFallback, e.CallReason); err != nil {
			return err
		}
		return deleteEntries(tx, dropped)
	})
	if err != nil {
		return e, false, err
	}
	s.entries = next
	s.revision++
	s.ops.Add(1)
	s.publish()
	changed = true
	return clone(e), true, nil
}
func prune(entries []Entry, now time.Time) (kept, dropped []Entry) {
	kept = entries
	cutoff := now.Add(-Retention).UnixMilli()
	for len(kept) > 0 && (len(kept) > MaxEntries || kept[0].FinishedAt < cutoff) {
		dropped = append(dropped, kept[0])
		kept = kept[1:]
	}
	return
}
func deleteEntries(tx *sql.Tx, dropped []Entry) error {
	for _, e := range dropped {
		if _, err := tx.Exec("DELETE FROM lock_history WHERE attempt_id=?", e.AttemptID); err != nil {
			return err
		}
	}
	return nil
}
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	_, err := s.db.Exec("PRAGMA wal_checkpoint(PASSIVE)")
	return errors.Join(err, s.db.Close())
}
