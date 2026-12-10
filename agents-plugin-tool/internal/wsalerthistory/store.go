// Package wsalerthistory stores durable user attention history with RAM-only reads.
package wsalerthistory

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wssqlite"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	StoreName           = "alert-history.db"
	MaxEntries          = 200
	Retention           = 30 * 24 * time.Hour
	KindCallUser        = "call_user"
	KindAlarmFired      = "alarm_fired"
	KindAlarmCancelled  = "alarm_cancelled"
	ReasonUser          = "user"
	ReasonSessionClosed = "session_closed"
	schemaVersion       = 1
)

var (
	ErrStoreNewer  = errors.New("alert history store has a newer schema")
	ErrStoreClosed = errors.New("alert history store is closed")
)

type Entry struct {
	Command      *Command `json:"command,omitempty"`
	OpenGen      uint64   `json:"-"`
	WorktreeRoot string   `json:"-"`
	AlertID      string   `json:"alert_id"`
	Kind         string   `json:"kind"`
	Urgency      string   `json:"urgency"`
	ReplyID      string   `json:"reply_id"`
	SessionLabel string   `json:"session_label,omitempty"`
	Worktree     string   `json:"worktree,omitempty"`
	Branch       string   `json:"branch,omitempty"`
	Topic        string   `json:"topic,omitempty"`
	Title        string   `json:"title"`
	Message      string   `json:"message,omitempty"`
	AlarmID      string   `json:"alarm_id,omitempty"`
	Condition    string   `json:"condition,omitempty"`
	Reason       string   `json:"reason,omitempty"`
	CreatedAt    string   `json:"created_at"`
	ReadAt       string   `json:"read_at,omitempty"`
	DismissedAt  string   `json:"dismissed_at,omitempty"`
	// DispatchedDaemonEpoch and DispatchedCompactionCount snapshot the lead's
	// compaction window when a command alert was dispatched (daemon-side
	// only). An empty epoch or a negative count is unavailable (a legacy row,
	// a non-resident lead) and always reads as outside the window.
	DispatchedDaemonEpoch     string `json:"-"`
	DispatchedCompactionCount int    `json:"-"`
}
type Snapshot struct {
	Entries     []Entry // Newest first; callers must treat entries as read-only.
	TotalUnread int
	AlarmUnread int
}
type Option func(*Store)

func WithClock(f func() time.Time) Option    { return func(s *Store) { s.clock = f } }
func WithOnChange(f func()) Option           { return func(s *Store) { s.onChange = f } }
func WithIDGenerator(f func() string) Option { return func(s *Store) { s.id = f } }

// Store is Type 2 small mutable state. Ops counts logical loads and committed
// mutations, rather than SQLite's internal file syscalls.
type Store struct {
	mu        sync.Mutex
	db        *sql.DB
	entries   []Entry // In insertion order, owned by the writer.
	published atomic.Pointer[Snapshot]
	ops       atomic.Int64
	closed    bool
	clock     func() time.Time
	id        func() string
	onChange  func()
}

const columns = "alert_id,kind,urgency,reply_id,session_label,worktree,branch,topic,title,message,alarm_id,condition,reason,created_at,read_at,dismissed_at"
const schema = `CREATE TABLE alert_history (
 seq INTEGER PRIMARY KEY,
 alert_id TEXT NOT NULL UNIQUE,
 kind TEXT NOT NULL,
 urgency TEXT NOT NULL,
 reply_id TEXT NOT NULL,
 session_label TEXT NOT NULL DEFAULT '',
 worktree TEXT NOT NULL DEFAULT '',
 branch TEXT NOT NULL DEFAULT '',
 topic TEXT NOT NULL DEFAULT '',
 title TEXT NOT NULL,
 message TEXT NOT NULL DEFAULT '',
 alarm_id TEXT NOT NULL DEFAULT '',
 condition TEXT NOT NULL DEFAULT '',
 reason TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL,
 read_at TEXT NOT NULL DEFAULT '',
 dismissed_at TEXT NOT NULL DEFAULT ''
); PRAGMA user_version=1`

func Open(path string, opts ...Option) (*Store, error) {
	s := &Store{clock: time.Now, id: func() string {
		var b [16]byte
		if _, err := rand.Read(b[:]); err != nil {
			panic(err)
		}
		return hex.EncodeToString(b[:])
	}}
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
	fail := func(err error) (*Store, error) { db.Close(); return nil, err }
	var version int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return fail(err)
	}
	if version > schemaVersion {
		return fail(fmt.Errorf("%w: %d", ErrStoreNewer, version))
	}
	for _, q := range []string{"PRAGMA busy_timeout=5000", "PRAGMA journal_mode=WAL", "PRAGMA synchronous=NORMAL"} {
		if err = sqliteRetry(context.Background(), func() error { _, e := db.Exec(q); return e }); err != nil {
			return fail(err)
		}
	}
	if version == 0 {
		if err = s.transaction(func(tx *sql.Tx) error { _, e := tx.Exec(schema); return e }); err != nil {
			return fail(err)
		}
	}
	if err = s.transaction(func(tx *sql.Tx) error { return ensureExtensions(context.Background(), tx) }); err != nil {
		return fail(err)
	}
	rows, err := db.Query("SELECT " + columns + commandColumns + " FROM alert_history ORDER BY seq")
	if err != nil {
		return fail(err)
	}
	for rows.Next() {
		var e Entry
		var raw, status, execID, cmdError, executedAt string
		var exitCode *int
		if err = rows.Scan(&e.AlertID, &e.Kind, &e.Urgency, &e.ReplyID, &e.SessionLabel, &e.Worktree, &e.Branch, &e.Topic, &e.Title, &e.Message, &e.AlarmID, &e.Condition, &e.Reason, &e.CreatedAt, &e.ReadAt, &e.DismissedAt, &raw, &status, &execID, &exitCode, &cmdError, &executedAt, &e.OpenGen, &e.WorktreeRoot, &e.DispatchedDaemonEpoch, &e.DispatchedCompactionCount); err != nil {
			rows.Close()
			return fail(err)
		}
		if raw != "" {
			var c Command
			if err = json.Unmarshal([]byte(raw), &c); err != nil {
				rows.Close()
				return fail(err)
			}
			c.Status = status
			c.ExecID = execID
			c.ExitCode = exitCode
			c.Error = cmdError
			c.ExecutedAt = executedAt
			e.Command = &c
		}
		s.entries = append(s.entries, e)
	}
	err = errors.Join(rows.Err(), rows.Close())
	if err != nil {
		return fail(err)
	}
	s.ops.Add(1)
	kept, dropped := prune(s.entries, s.clock())
	if len(dropped) > 0 {
		if err = s.transaction(func(tx *sql.Tx) error { return deleteEntries(tx, dropped) }); err != nil {
			return fail(err)
		}
		s.ops.Add(1)
	}
	s.entries = kept
	s.publish()
	if len(dropped) > 0 && s.onChange != nil {
		s.onChange()
	}
	return s, nil
}
func expired(e Entry, now time.Time) bool {
	t, err := time.Parse(time.RFC3339Nano, e.CreatedAt)
	return err == nil && t.Before(now.Add(-Retention))
}
func prune(entries []Entry, now time.Time) (kept, dropped []Entry) {
	for _, e := range entries {
		if expired(e, now) {
			dropped = append(dropped, e)
		} else {
			kept = append(kept, e)
		}
	}
	if len(kept) > MaxEntries {
		n := len(kept) - MaxEntries
		dropped = append(dropped, kept[:n]...)
		kept = kept[n:]
	}
	return
}
func deleteEntries(tx *sql.Tx, entries []Entry) error {
	for _, e := range entries {
		if _, err := tx.Exec("DELETE FROM alert_history WHERE alert_id=?", e.AlertID); err != nil {
			return err
		}
	}
	return nil
}
func (s *Store) transaction(fn func(*sql.Tx) error) error {
	return sqliteRetry(context.Background(), func() error {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err = fn(tx); err != nil {
			return err
		}
		return tx.Commit()
	})
}
func (s *Store) publish() {
	snap := Snapshot{Entries: make([]Entry, len(s.entries))}
	for i, e := range s.entries {
		snap.Entries[len(s.entries)-1-i] = cloneEntry(e)
		if e.ReadAt == "" {
			snap.TotalUnread++
			if e.Urgency == "alarm" {
				snap.AlarmUnread++
			}
		}
	}
	s.published.Store(&snap)
}

// Snapshot never takes the writer lock, including while SQLite is committing.
func (s *Store) Snapshot() Snapshot {
	snap := s.published.Load()
	if snap == nil {
		return Snapshot{}
	}
	now := s.clock()
	out := Snapshot{Entries: make([]Entry, 0, len(snap.Entries))}
	for _, e := range snap.Entries {
		if expired(e, now) {
			continue
		}
		out.Entries = append(out.Entries, cloneEntry(e))
		if e.ReadAt == "" {
			out.TotalUnread++
			if e.Urgency == "alarm" {
				out.AlarmUnread++
			}
		}
	}
	return out
}
func (s *Store) finish(changed bool) {
	s.mu.Unlock()
	if changed && s.onChange != nil {
		s.onChange()
	}
}
func (s *Store) Record(e Entry) (Entry, bool, error) {
	e = cloneEntry(e)
	s.mu.Lock()
	changed := false
	defer func() { s.finish(changed) }()
	if s.closed {
		return e, false, ErrStoreClosed
	}
	if e.Kind != KindCallUser && e.Kind != KindAlarmFired && e.Kind != KindAlarmCancelled {
		return e, false, errors.New("invalid alert history kind")
	}
	if e.ReplyID == "" {
		return e, false, errors.New("alert history reply ID is empty")
	}
	if e.AlertID == "" {
		e.AlertID = s.id()
	}
	if e.CreatedAt == "" {
		e.CreatedAt = s.clock().UTC().Format(time.RFC3339Nano)
	}
	if e.Urgency == "" {
		e.Urgency = "normal"
	}
	if e.Kind == KindAlarmCancelled && e.ReadAt == "" {
		e.ReadAt = e.CreatedAt
	}
	if e.DispatchedDaemonEpoch == "" {
		// No window snapshot: store the legacy column default, never a count
		// that could read as valid.
		e.DispatchedCompactionCount = -1
	}
	for _, old := range s.entries {
		if old.AlertID == e.AlertID {
			return cloneEntry(old), false, nil
		}
		if e.Kind == KindAlarmCancelled && e.AlarmID != "" && old.ReplyID == e.ReplyID && old.AlarmID == e.AlarmID && (old.Kind == KindAlarmFired || old.Kind == KindAlarmCancelled) {
			return e, false, nil
		}
	}
	next := append(append([]Entry(nil), s.entries...), e)
	next, dropped := prune(next, s.clock())
	err := s.transaction(func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO alert_history ("+columns+commandColumns+") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
			e.AlertID, e.Kind, e.Urgency, e.ReplyID, e.SessionLabel, e.Worktree, e.Branch, e.Topic, e.Title, e.Message, e.AlarmID, e.Condition, e.Reason, e.CreatedAt, e.ReadAt, e.DismissedAt, commandJSON(e.Command), commandValue(e.Command, "status"), commandValue(e.Command, "exec"), commandValue(e.Command, "exit"), commandValue(e.Command, "error"), commandValue(e.Command, "at"), e.OpenGen, e.WorktreeRoot, e.DispatchedDaemonEpoch, e.DispatchedCompactionCount)
		if err != nil {
			return err
		}
		return deleteEntries(tx, dropped)
	})
	if err != nil {
		return e, false, err
	}
	s.entries = next
	s.ops.Add(1)
	s.publish()
	changed = true
	return cloneEntry(e), true, nil
}

// update edits selected entries on a private copy and commits only changed rows.
func (s *Store) update(id string, all, dismiss bool) (found bool, selected, ids []string, err error) {
	s.mu.Lock()
	changed := false
	defer func() { s.finish(changed) }()
	if s.closed {
		return false, nil, nil, ErrStoreClosed
	}
	next := append([]Entry(nil), s.entries...)
	now := s.clock()
	stamp := now.UTC().Format(time.RFC3339Nano)
	for i := range next {
		e := &next[i]
		if (!all && e.AlertID != id) || (all && expired(*e, now)) {
			continue
		}
		found = true
		selected = append(selected, e.AlertID)
		before := *e
		if e.ReadAt == "" {
			e.ReadAt = stamp
		}
		if dismiss && e.DismissedAt == "" {
			e.DismissedAt = stamp
		}
		if *e != before {
			ids = append(ids, e.AlertID)
		}
	}
	if len(ids) == 0 {
		return
	}
	err = s.transaction(func(tx *sql.Tx) error {
		for i, e := range next {
			if e == s.entries[i] {
				continue
			}
			if _, err := tx.Exec("UPDATE alert_history SET read_at=?,dismissed_at=? WHERE alert_id=?", e.ReadAt, e.DismissedAt, e.AlertID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return found, nil, nil, err
	}
	s.entries = next
	s.ops.Add(1)
	s.publish()
	changed = true
	return
}
func (s *Store) MarkRead(id string) (bool, error) {
	found, _, _, err := s.update(id, false, false)
	return found, err
}

// MarkAllRead returns the live IDs selected under the writer lock, including
// already-read entries, and separately the IDs whose read_at changed.
func (s *Store) MarkAllRead() (selected, changed []string, err error) {
	_, selected, changed, err = s.update("", true, false)
	return
}
func (s *Store) Dismiss(id string) (bool, error) {
	found, _, _, err := s.update(id, false, true)
	return found, err
}
func (s *Store) Clear() (int, error) {
	s.mu.Lock()
	changed := false
	defer func() { s.finish(changed) }()
	if s.closed {
		return 0, ErrStoreClosed
	}
	n := len(s.entries)
	if n == 0 {
		return 0, nil
	}
	if err := s.transaction(func(tx *sql.Tx) error { _, err := tx.Exec("DELETE FROM alert_history"); return err }); err != nil {
		return 0, err
	}
	s.entries = nil
	s.ops.Add(1)
	s.publish()
	changed = true
	return n, nil
}
func (s *Store) Ops() int64 { return s.ops.Load() }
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

const (
	sqliteAttempts  = 8
	sqliteBaseDelay = 10 * time.Millisecond
	sqliteMaxDelay  = 120 * time.Millisecond
)

func sqliteRetry(ctx context.Context, fn func() error) error {
	var err error
	delay := sqliteBaseDelay
	for attempt := 0; attempt < sqliteAttempts; attempt++ {
		err = fn()
		if !sqliteBusy(err) || attempt == sqliteAttempts-1 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		delay = min(delay*2, sqliteMaxDelay)
	}
	return err
}
func sqliteBusy(err error) bool {
	if err == nil {
		return false
	}
	var se *sqlite.Error
	if errors.As(err, &se) {
		primary := se.Code() & 0xff
		return primary == sqlite3.SQLITE_BUSY || primary == sqlite3.SQLITE_LOCKED
	}
	text := strings.ToUpper(err.Error())
	return strings.Contains(text, "SQLITE_BUSY") || strings.Contains(text, "SQLITE_LOCKED") || strings.Contains(text, "DATABASE IS LOCKED")
}
