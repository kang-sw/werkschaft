// Package wsalarm holds one-shot user alarms and their ephemeral evaluation state.
package wsalarm

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wssqlite"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const storeSchemaVersion = 1

const (
	StoreName                = "user-alarms.db"
	MaxAlarmsPerSession      = 16
	MaxConditionRunes        = 500
	DefaultRejectionCooldown = 60 * time.Second
	DefaultDebounceDelay     = 8 * time.Second
	MaxRejectionSummaryRunes = 240
)

var (
	ErrStoreNewer            = errors.New("alarm store has a newer schema")
	ErrStoreClosed           = errors.New("alarm store is closed")
	ErrEmptyCondition        = errors.New("alarm condition is empty")
	ErrConditionTooLong      = errors.New("alarm condition is too long")
	ErrAlarmLimit            = errors.New("session alarm limit reached")
	ErrNotHostedTopLevelLead = errors.New("alarms require a hosted top-level lead")
)

type Alarm struct {
	ID        string `json:"id"`
	ReplyID   string `json:"reply_id"`
	Condition string `json:"condition"`
	CreatedAt string `json:"created_at"`
}

// ActivityFingerprint is RAM-only activity tracking; it is never persisted.
type ActivityFingerprint struct {
	RingTailName string
	BoardVersion string
}

// RejectionRecord is RAM-only rejection memory, discarded on restart.
type RejectionRecord struct {
	AlarmID     string
	Fingerprint ActivityFingerprint
	RejectedAt  time.Time
	LeadSummary string
}
type SessionSnapshot struct {
	Alarms              []Alarm
	Rejections          map[string]RejectionRecord
	LastEvaluated       ActivityFingerprint
	BaselineInitialized bool
	EvalPending         bool
	Rev                 int64
}
type Option func(*Store)

func WithClock(f func() time.Time) Option          { return func(s *Store) { s.clock = f } }
func WithRejectionCooldown(d time.Duration) Option { return func(s *Store) { s.cooldown = d } }
func WithOnChange(f func(string)) Option           { return func(s *Store) { s.onChange = f } }
func WithIDGenerator(f func() string) Option       { return func(s *Store) { s.id = f } }

// Store is Type 2 small mutable state: held SQLite recovery storage with RAM reads.
// Ops counts logical loads and committed mutations, not SQLite's internal syscalls.
type Store struct {
	mu            sync.Mutex
	db            *sql.DB
	schemaPending bool
	path          string
	closed        bool
	sessions      map[string]*SessionSnapshot
	seq           int64
	ops           int64
	clock         func() time.Time
	cooldown      time.Duration
	onChange      func(string)
	id            func() string
}

func randomID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
func Open(path string, opts ...Option) (*Store, error) {
	s := &Store{path: path, sessions: make(map[string]*SessionSnapshot), clock: time.Now, cooldown: DefaultRejectionCooldown, id: randomID}
	for _, o := range opts {
		o(s)
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return s, nil
	} else if err != nil {
		return nil, err
	}
	if err := s.openDB(); err != nil {
		return nil, err
	}
	if s.schemaPending {
		if err := s.write("SELECT 1"); err != nil {
			s.db.Close()
			return nil, err
		}
		s.ops--
	}
	rows, err := s.db.Query("SELECT id,reply_id,condition,created_at,seq FROM user_alarms ORDER BY seq")
	if err != nil {
		s.db.Close()
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a Alarm
		var seq int64
		if err = rows.Scan(&a.ID, &a.ReplyID, &a.Condition, &a.CreatedAt, &seq); err != nil {
			rows.Close()
			s.db.Close()
			return nil, err
		}
		v := s.session(a.ReplyID)
		v.Alarms = append(v.Alarms, a)
		v.Rev = 1
		if seq > s.seq {
			s.seq = seq
		}
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		s.db.Close()
		return nil, err
	}
	s.ops++
	return s, nil
}
func (s *Store) openDB() error {
	if s.db != nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", wssqlite.FileURI(s.path))
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	fail := func(err error) error { db.Close(); return err }
	var version int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return fail(err)
	}
	if version > storeSchemaVersion {
		return fail(fmt.Errorf("%w: %d", ErrStoreNewer, version))
	}
	for _, q := range []string{"PRAGMA journal_mode=WAL", "PRAGMA synchronous=NORMAL", "PRAGMA busy_timeout=5000"} {
		if _, err = db.Exec(q); err != nil {
			return fail(err)
		}
	}
	s.schemaPending = version < storeSchemaVersion
	s.db = db
	return nil
}
func (s *Store) session(reply string) *SessionSnapshot {
	v := s.sessions[reply]
	if v == nil {
		v = &SessionSnapshot{Rejections: make(map[string]RejectionRecord)}
		s.sessions[reply] = v
	}
	return v
}
func clone(v *SessionSnapshot) SessionSnapshot {
	if v == nil {
		return SessionSnapshot{}
	}
	out := *v
	out.Alarms = append([]Alarm(nil), v.Alarms...)
	out.Rejections = make(map[string]RejectionRecord, len(v.Rejections))
	for k, r := range v.Rejections {
		out.Rejections[k] = r
	}
	return out
}
func (s *Store) notify(reply string) {
	if s.onChange != nil {
		s.onChange(reply)
	}
}

const storeSchema = "CREATE TABLE user_alarms(id TEXT NOT NULL,reply_id TEXT NOT NULL,condition TEXT NOT NULL,created_at TEXT NOT NULL,seq INTEGER NOT NULL,PRIMARY KEY(reply_id,id)); PRAGMA user_version=1"

func (s *Store) write(q string, args ...any) error {
	err := sqliteRetry(context.Background(), func() error {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if s.schemaPending {
			if _, err = tx.Exec(storeSchema); err != nil {
				return err
			}
		}
		if _, err = tx.Exec(q, args...); err != nil {
			return err
		}
		return tx.Commit()
	})
	if err == nil {
		s.schemaPending = false
		s.ops++
	}
	return err
}

func (s *Store) Add(reply, condition string, fp ActivityFingerprint) (a Alarm, list []Alarm, rev int64, err error) {
	s.mu.Lock()
	defer func() {
		s.mu.Unlock()
		if err == nil {
			s.notify(reply)
		}
	}()
	if s.closed {
		err = ErrStoreClosed
		return
	}
	condition = strings.TrimSpace(condition)
	if condition == "" {
		err = ErrEmptyCondition
		return
	}
	if utf8.RuneCountInString(condition) > MaxConditionRunes {
		err = ErrConditionTooLong
		return
	}
	v := s.sessions[reply]
	if v != nil && len(v.Alarms) >= MaxAlarmsPerSession {
		err = ErrAlarmLimit
		return
	}
	id := ""
	for tries := 0; tries < 1024; tries++ {
		id = s.id()
		collision := false
		if v != nil {
			for _, old := range v.Alarms {
				if old.ID == id {
					collision = true
					break
				}
			}
		}
		if !collision && id != "" {
			break
		}
		id = ""
	}
	if id == "" {
		err = errors.New("generate unique alarm ID")
		return
	}
	if err = s.openDB(); err != nil {
		return
	}
	a = Alarm{id, reply, condition, s.clock().UTC().Format(time.RFC3339Nano)}
	if err = s.write("INSERT INTO user_alarms(id,reply_id,condition,created_at,seq) VALUES(?,?,?,?,?)", a.ID, reply, a.Condition, a.CreatedAt, s.seq+1); err != nil {
		return
	}
	s.seq++
	v = s.session(reply)
	v.Alarms = append(v.Alarms, a)
	v.Rev++
	if !v.BaselineInitialized || !v.EvalPending {
		v.LastEvaluated = fp
		v.BaselineInitialized = true
	}
	return a, append([]Alarm(nil), v.Alarms...), v.Rev, nil
}
func (s *Store) Cancel(reply, id string) (found bool, list []Alarm, rev int64, err error) {
	s.mu.Lock()
	defer func() {
		s.mu.Unlock()
		if found && err == nil {
			s.notify(reply)
		}
	}()
	if s.closed {
		return false, nil, 0, ErrStoreClosed
	}
	v := s.sessions[reply]
	if v == nil {
		return
	}
	list = append([]Alarm(nil), v.Alarms...)
	rev = v.Rev
	for i, a := range v.Alarms {
		if a.ID != id {
			continue
		}
		if err = s.write("DELETE FROM user_alarms WHERE reply_id=? AND id=?", reply, id); err != nil {
			return
		}
		v.Alarms = append(v.Alarms[:i], v.Alarms[i+1:]...)
		delete(v.Rejections, id)
		v.Rev++
		if len(v.Alarms) == 0 {
			v.EvalPending = false
		}
		return true, append([]Alarm(nil), v.Alarms...), v.Rev, nil
	}
	return
}
func (s *Store) Disarm(reply, id string) (bool, error) {
	ok, _, _, err := s.Cancel(reply, id)
	return ok, err
}
func (s *Store) CancelAll(reply string) (n int, rev int64, err error) {
	removed, rev, err := s.CancelAllRemoved(reply)
	return len(removed), rev, err
}

// CancelAllRemoved returns only alarms deleted by this call. The removal set
// is captured under the same lock as the delete so a racing Disarm cannot
// appear in cancellation history.
func (s *Store) CancelAllRemoved(reply string) (removed []Alarm, rev int64, err error) {
	s.mu.Lock()
	defer func() {
		s.mu.Unlock()
		if len(removed) > 0 && err == nil {
			s.notify(reply)
		}
	}()
	if s.closed {
		return nil, 0, ErrStoreClosed
	}
	v := s.sessions[reply]
	if v == nil {
		return
	}
	if len(v.Alarms) == 0 {
		return nil, v.Rev, nil
	}
	snapshot := append([]Alarm(nil), v.Alarms...)
	if err = s.write("DELETE FROM user_alarms WHERE reply_id=?", reply); err != nil {
		return nil, v.Rev, err
	}
	removed = snapshot
	v.Alarms = nil
	clear(v.Rejections)
	v.EvalPending = false
	v.Rev++
	return removed, v.Rev, nil
}
func (s *Store) PurgeSession(reply string) (n int, err error) {
	removed, err := s.PurgeSessionRemoved(reply)
	return len(removed), err
}

// PurgeSessionRemoved captures the committed removal set under the delete
// lock, including each alarm's condition for post-purge history recording.
func (s *Store) PurgeSessionRemoved(reply string) (removed []Alarm, err error) {
	s.mu.Lock()
	defer func() {
		s.mu.Unlock()
		if len(removed) > 0 && err == nil {
			s.notify(reply)
		}
	}()
	if s.closed {
		return nil, ErrStoreClosed
	}
	v := s.sessions[reply]
	if v == nil {
		return
	}
	if len(v.Alarms) > 0 {
		snapshot := append([]Alarm(nil), v.Alarms...)
		if err = s.write("DELETE FROM user_alarms WHERE reply_id=?", reply); err != nil {
			return nil, err
		}
		removed = snapshot
		v.Rev++
	}
	delete(s.sessions, reply)
	return
}
func (s *Store) Reconcile(exists func(string) bool) (int, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return 0, ErrStoreClosed
	}
	s.mu.Unlock()
	keys := s.Sessions()
	total := 0
	for _, k := range keys {
		if !exists(k) {
			n, err := s.PurgeSession(k)
			total += n
			if err != nil {
				return total, err
			}
		}
	}
	return total, nil
}
func (s *Store) SnapshotForSession(reply string) SessionSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return clone(s.sessions[reply])
}
func (s *Store) List(reply string) ([]Alarm, int64) {
	v := s.SnapshotForSession(reply)
	return v.Alarms, v.Rev
}
func (s *Store) Rev(reply string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v := s.sessions[reply]; v != nil {
		return v.Rev
	}
	return 0
}
func (s *Store) HasActive(reply string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.sessions[reply]
	return v != nil && len(v.Alarms) > 0
}
func (s *Store) Sessions() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for k, v := range s.sessions {
		if len(v.Alarms) > 0 {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}
func (s *Store) EnsureBaseline(reply string, fp ActivityFingerprint) (ActivityFingerprint, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ActivityFingerprint{}, false
	}
	v := s.session(reply)
	was := v.BaselineInitialized
	if !was {
		v.LastEvaluated = fp
		v.BaselineInitialized = true
	}
	return v.LastEvaluated, !was
}
func (s *Store) LastEvaluated(reply string) (ActivityFingerprint, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.sessions[reply]
	if v == nil {
		return ActivityFingerprint{}, false
	}
	return v.LastEvaluated, v.BaselineInitialized
}
func (s *Store) SetLastEvaluated(reply string, fp ActivityFingerprint) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		v := s.session(reply)
		v.LastEvaluated = fp
		v.BaselineInitialized = true
	}
}
func (s *Store) EvalPending(reply string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.sessions[reply]
	return v != nil && v.EvalPending
}
func (s *Store) SetEvalPending(reply string, b bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.session(reply).EvalPending = b
	}
}
func (s *Store) RecordRejection(reply, id string, fp ActivityFingerprint, summary string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	v := s.sessions[reply]
	if v == nil {
		return
	}
	for _, a := range v.Alarms {
		if a.ID == id {
			r := []rune(summary)
			if len(r) > MaxRejectionSummaryRunes {
				r = r[:MaxRejectionSummaryRunes]
			}
			v.Rejections[id] = RejectionRecord{id, fp, s.clock(), string(r)}
			return
		}
	}
}
func (s *Store) Rejection(reply, id string) (RejectionRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.sessions[reply]
	if v == nil {
		return RejectionRecord{}, false
	}
	r, ok := v.Rejections[id]
	return r, ok
}
func (s *Store) InCooldown(reply, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.sessions[reply]
	if v == nil {
		return false
	}
	r, ok := v.Rejections[id]
	return ok && s.clock().Sub(r.RejectedAt) < s.cooldown
}
func (s *Store) Ops() int64 { s.mu.Lock(); defer s.mu.Unlock(); return s.ops }
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.db == nil {
		return nil
	}
	_, err := s.db.Exec("PRAGMA wal_checkpoint(PASSIVE)")
	return errors.Join(err, s.db.Close())
}

const (
	sqliteAttempts  = 8
	sqliteBaseDelay = 10 * time.Millisecond
	sqliteMaxDelay  = 120 * time.Millisecond
)

// sqliteRetry reruns fn on SQLITE_BUSY/LOCKED with bounded backoff.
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
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) {
		primary := sqliteErr.Code() & 0xff
		return primary == sqlite3.SQLITE_BUSY || primary == sqlite3.SQLITE_LOCKED
	}
	text := strings.ToUpper(err.Error())
	return strings.Contains(text, "SQLITE_BUSY") || strings.Contains(text, "SQLITE_LOCKED") || strings.Contains(text, "DATABASE IS LOCKED")
}
