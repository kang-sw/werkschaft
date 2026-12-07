package wsremote

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wssqlite"
	_ "modernc.org/sqlite"
)

const DBName = "remote-mailbox.sqlite"
const MaxPendingPerClient = 2000

var ErrClosed = errors.New("wsremote: store closed")

type admission struct {
	Request  InboundRequest
	Delivery Delivery
	Status   string
	Consumed bool
}

// Store holds one Type 3 SQLite connection for recovery and serves all reads
// from memory. No mailbox operation runs with mu or a DB transaction held.
type Store struct {
	mu                  sync.Mutex
	db                  *sql.DB
	conn                *sql.Conn
	opts                Options
	closed              bool
	bindings            map[string]BindingRecord
	bindingTargets      map[string]string
	peers               map[string]PeerRecord
	active              map[string]string
	admissions          map[string]admission
	correlation         map[string]string
	pending             map[int64]OutboxRow
	flights             map[string]chan struct{}
	turns               map[string]map[string]bool
	signal              chan struct{}
	lastStamp           int64
	maintenance         uint64
	inputs              map[inputKey]stagedInput
	mesh                meshStore
	rooms               roomStore
	attachments         AttachmentContext
	attachJobs          map[string]attachJob
	attachWake          chan struct{}
	transfers           map[string]transferRecord
	transferWake        chan struct{}
	transferFlights     map[string]bool
	transferCleanup     map[string]bool
	transferNotices     map[string]transferNoticeRecord
	roomTransferRelease roomTransferReleaseFunc
	dir                 string
}

func Open(dir string, opts Options) (*Store, error) {
	if dir == "" {
		return nil, fmt.Errorf("wsremote: empty state directory")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Classify == nil {
		opts.Classify = func(string) SessionClass { return Ineligible }
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", wssqlite.FileURI(filepath.Join(dir, DBName)))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	conn, err := db.Conn(context.Background())
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	s := &Store{db: db, conn: conn, opts: opts, dir: dir, bindings: map[string]BindingRecord{},
		peers: map[string]PeerRecord{}, active: map[string]string{}, admissions: map[string]admission{},
		correlation: map[string]string{}, pending: map[int64]OutboxRow{},
		flights: map[string]chan struct{}{}, turns: map[string]map[string]bool{}, signal: make(chan struct{}, 1)}
	for _, stmt := range []string{
		"PRAGMA busy_timeout=2000", "PRAGMA locking_mode=EXCLUSIVE",
		"PRAGMA journal_mode=WAL", "PRAGMA synchronous=NORMAL",
	} {
		if _, err = conn.ExecContext(context.Background(), stmt); err != nil {
			_ = s.Close()
			return nil, err
		}
	}
	var version int
	if err = conn.QueryRowContext(context.Background(), "PRAGMA user_version").Scan(&version); err != nil {
		_ = s.Close()
		return nil, err
	}
	if version > 1 {
		_ = s.Close()
		return nil, fmt.Errorf("wsremote: unsupported sidecar schema %d", version)
	}
	if _, err = conn.ExecContext(context.Background(), schema); err == nil {
		err = s.restore()
	}
	if err == nil {
		err = s.restoreInputs()
	}
	if err == nil {
		err = s.restoreMesh()
	}
	if err == nil {
		err = s.restoreRooms()
	}
	if err == nil {
		err = s.restoreAttachJobs()
	}
	if err == nil {
		err = s.restoreTransfers()
	}
	if err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

const schema = `
CREATE TABLE IF NOT EXISTS remote_bindings(
 session_reply_id TEXT PRIMARY KEY, mode TEXT NOT NULL CHECK(mode IN ('unbound','local_only','remote_bound')), updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS remote_peers(
 handle TEXT PRIMARY KEY, client_id TEXT NOT NULL, conv_id TEXT NOT NULL, conv_kind TEXT NOT NULL,
 room_title TEXT NOT NULL, session_reply_id TEXT NOT NULL, created_at TEXT NOT NULL, revoked_at TEXT,
 trusted_local INTEGER NOT NULL);
CREATE UNIQUE INDEX IF NOT EXISTS remote_peers_active ON remote_peers(client_id,conv_id,session_reply_id) WHERE revoked_at IS NULL;
CREATE TABLE IF NOT EXISTS inbound_dedupe(
 client_id TEXT NOT NULL, conv_id TEXT NOT NULL, event_id TEXT NOT NULL, session_reply_id TEXT NOT NULL,
 status TEXT NOT NULL CHECK(status IN ('prepared','delivered')), created_at TEXT NOT NULL,
 delivery_key TEXT NOT NULL UNIQUE, request_json TEXT NOT NULL, delivery_json TEXT NOT NULL, consumed INTEGER NOT NULL DEFAULT 0,
 UNIQUE(client_id,conv_id,event_id,session_reply_id));
CREATE TABLE IF NOT EXISTS outbound_outbox(
 seq INTEGER PRIMARY KEY AUTOINCREMENT, event_id TEXT NOT NULL, client_id TEXT NOT NULL,
 conv_id TEXT NOT NULL, handle TEXT NOT NULL, kind TEXT NOT NULL CHECK(kind IN ('reply','receipt','turn_status','system_notice')),
 payload_json TEXT NOT NULL, created_at TEXT NOT NULL, acked_at TEXT);
CREATE INDEX IF NOT EXISTS outbound_pending ON outbound_outbox(client_id,seq) WHERE acked_at IS NULL;
CREATE TABLE IF NOT EXISTS remote_inputs(
 session_reply_id TEXT NOT NULL, input_id TEXT NOT NULL, handles_json TEXT NOT NULL, submitted INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(session_reply_id,input_id));
PRAGMA user_version=1;
`

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	return errors.Join(s.conn.Close(), s.db.Close())
}
func stamp(t time.Time) string      { return t.UTC().Format(time.RFC3339Nano) }
func parseStamp(t string) time.Time { v, _ := time.Parse(time.RFC3339Nano, t); return v }
func tuple(parts ...string) string  { b, _ := json.Marshal(parts); return string(b) }
func peerKey(p PeerRecord) string   { return tuple(p.ClientID, p.ConvID, p.SessionReplyID) }

func (s *Store) restore() error {
	ctx := context.Background()
	rows, err := s.conn.QueryContext(ctx, "SELECT session_reply_id,mode,updated_at FROM remote_bindings")
	if err != nil {
		return err
	}
	for rows.Next() {
		var r BindingRecord
		var at string
		if err = rows.Scan(&r.SessionReplyID, &r.Mode, &at); err != nil {
			break
		}
		r.UpdatedAt = parseStamp(at)
		s.bindings[r.SessionReplyID] = r
	}
	err = errors.Join(err, rows.Err(), rows.Close())
	if err != nil {
		return err
	}
	rows, err = s.conn.QueryContext(ctx, "SELECT handle,client_id,conv_id,conv_kind,room_title,session_reply_id,created_at,COALESCE(revoked_at,''),trusted_local FROM remote_peers")
	if err != nil {
		return err
	}
	for rows.Next() {
		var p PeerRecord
		var created, revoked string
		if err = rows.Scan(&p.Handle, &p.ClientID, &p.ConvID, &p.ConvKind, &p.RoomTitle, &p.SessionReplyID, &created, &revoked, &p.TrustedLocal); err != nil {
			break
		}
		p.CreatedAt = parseStamp(created)
		p.RevokedAt = parseStamp(revoked)
		s.peers[p.Handle] = p
		if revoked == "" {
			s.active[peerKey(p)] = p.Handle
		}
	}
	err = errors.Join(err, rows.Err(), rows.Close())
	if err != nil {
		return err
	}
	rows, err = s.conn.QueryContext(ctx, "SELECT request_json,delivery_json,status,consumed FROM inbound_dedupe")
	if err != nil {
		return err
	}
	for rows.Next() {
		var a admission
		var req, del string
		if err = rows.Scan(&req, &del, &a.Status, &a.Consumed); err != nil {
			break
		}
		if err = json.Unmarshal([]byte(req), &a.Request); err != nil {
			break
		}
		if err = json.Unmarshal([]byte(del), &a.Delivery); err != nil {
			break
		}
		s.admissions[a.Delivery.Key] = a
		s.correlation[envelopeKey(a.Delivery.SessionReplyID, a.Delivery.Envelope)] = a.Delivery.Key
		if at := parseStamp(a.Delivery.Envelope.SentAt).UnixNano(); at > s.lastStamp {
			s.lastStamp = at
		}
	}
	err = errors.Join(err, rows.Err(), rows.Close())
	if err != nil {
		return err
	}
	rows, err = s.conn.QueryContext(ctx, "SELECT seq,event_id,client_id,conv_id,handle,kind,payload_json,created_at FROM outbound_outbox WHERE acked_at IS NULL ORDER BY seq")
	if err != nil {
		return err
	}
	for rows.Next() {
		var r OutboxRow
		var at, payload string
		if err = rows.Scan(&r.Seq, &r.EventID, &r.ClientID, &r.ConvID, &r.Handle, &r.Kind, &payload, &at); err != nil {
			break
		}
		r.CreatedAt = parseStamp(at)
		r.PayloadJSON = json.RawMessage(payload)
		s.pending[r.Seq] = r
	}
	return errors.Join(err, rows.Err(), rows.Close())
}

func (s *Store) SetBinding(sessionReplyID string, mode BindingMode) error {
	if !validSession(sessionReplyID) {
		return refusal(InvalidRequest, "invalid session reply ID")
	}
	if mode != Unbound && mode != LocalOnly && mode != RemoteBound {
		return refusal(InvalidRequest, "invalid binding mode")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if mode == Unbound {
		sessionReplyID = s.bindingTargetLocked(sessionReplyID)
	}
	if s.binding(sessionReplyID) == mode {
		return nil
	}
	r := BindingRecord{SessionReplyID: sessionReplyID, Mode: mode, UpdatedAt: s.opts.Now()}
	if err := s.write(func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO remote_bindings VALUES(?,?,?) ON CONFLICT(session_reply_id) DO UPDATE SET mode=excluded.mode,updated_at=excluded.updated_at", sessionReplyID, mode, stamp(r.UpdatedAt))
		return err
	}, nil); err != nil {
		return err
	}
	s.bindings[sessionReplyID] = r
	return nil
}
func (s *Store) binding(id string) BindingMode {
	if r, ok := s.bindings[id]; ok {
		return r.Mode
	}
	return Unbound
}
func (s *Store) GetBinding(sessionReplyID string) (BindingMode, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", ErrClosed
	}
	return s.binding(sessionReplyID), nil
}
func (s *Store) ListBindings() ([]BindingRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	out := make([]BindingRecord, 0, len(s.bindings))
	for _, r := range s.bindings {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SessionReplyID < out[j].SessionReplyID })
	return out, nil
}
func (s *Store) SubscribeOutbox() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.pending) > 0 {
		s.notify()
	}
	return s.signal
}
func (s *Store) notify() {
	select {
	case s.signal <- struct{}{}:
	default:
	}
}
func (s *Store) ListPendingOutbox(clientID string, limit int) ([]OutboxRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	if err := s.syncRoomBindingLocked(); err != nil {
		return nil, err
	}
	out := s.pendingFor(clientID)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	for i := range out {
		out[i].PayloadJSON = append(json.RawMessage(nil), out[i].PayloadJSON...)
	}
	return out, nil
}
func (s *Store) pendingFor(clientID string) []OutboxRow {
	var out []OutboxRow
	for _, r := range s.pending {
		if r.ClientID == clientID {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out
}
func (s *Store) AckOutbox(seq int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if _, ok := s.pending[seq]; !ok {
		return nil
	}
	if err := s.write(func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE outbound_outbox SET acked_at=? WHERE seq=? AND acked_at IS NULL", stamp(s.opts.Now()), seq)
		return err
	}, nil); err != nil {
		return err
	}
	delete(s.pending, seq)
	return nil
}

// write commits a delta and its outbound events atomically, then publishes the
// same delta to the memory outbox. Called only with mu held, never by callbacks.
func (s *Store) write(delta func(*sql.Tx) error, outbound []OutboxRow) error {
	tx, err := s.conn.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if delta != nil {
		if err = delta(tx); err != nil {
			return err
		}
	}
	var added []OutboxRow
	var removed []int64
	clients := map[string][]OutboxRow{}
	insert := func(r OutboxRow) (OutboxRow, error) {
		if r.CreatedAt.IsZero() {
			r.CreatedAt = s.opts.Now()
		}
		result, e := tx.Exec("INSERT INTO outbound_outbox(event_id,client_id,conv_id,handle,kind,payload_json,created_at) VALUES(?,?,?,?,?,?,?)", r.EventID, r.ClientID, r.ConvID, r.Handle, r.Kind, string(r.PayloadJSON), stamp(r.CreatedAt))
		if e != nil {
			return r, e
		}
		r.Seq, e = result.LastInsertId()
		return r, e
	}
	for _, r := range outbound {
		r, err = insert(r)
		if err != nil {
			return err
		}
		added = append(added, r)
		if _, ok := clients[r.ClientID]; !ok {
			clients[r.ClientID] = s.pendingFor(r.ClientID)
		}
		clients[r.ClientID] = append(clients[r.ClientID], r)
	}
	for client, rows := range clients {
		if len(rows) <= MaxPendingPerClient {
			continue
		}
		n := len(rows) - MaxPendingPerClient + 1
		gap := gapPayload{Status: "gap"}
		for _, r := range rows[:n] {
			if _, err = tx.Exec("DELETE FROM outbound_outbox WHERE seq=?", r.Seq); err != nil {
				return err
			}
			removed = append(removed, r.Seq)
			gap.include(r)
		}
		payload, _ := json.Marshal(gap)
		marker, e := insert(OutboxRow{EventID: fmt.Sprintf("gap:%s:%d", client, rows[len(rows)-1].Seq), ClientID: client, Kind: "system_notice", PayloadJSON: payload})
		if e != nil {
			return e
		}
		added = append(added, marker)
	}
	// Acknowledgements expire after 24 hours or beyond the global 10,000-row
	// acknowledged tail cap. Maintenance is
	// piggybacked on writes and never makes a reader touch the database.
	if _, err = tx.Exec("DELETE FROM outbound_outbox WHERE acked_at IS NOT NULL AND julianday(acked_at)<julianday(?)", stamp(s.opts.Now().Add(-24*time.Hour))); err != nil {
		return err
	}
	var pruned []string
	s.maintenance++
	if s.maintenance%64 == 0 {
		for _, key := range s.retentionCandidates() {
			// Delta may have staged attribution not yet published in memory.
			result, e := tx.Exec("DELETE FROM inbound_dedupe WHERE delivery_key=? AND NOT EXISTS (SELECT 1 FROM remote_inputs, json_each(remote_inputs.handles_json) WHERE json_each.value=?)", key, s.admissions[key].Delivery.Handle)
			if e != nil {
				return e
			}
			n, e := result.RowsAffected()
			if e != nil {
				return e
			}
			if n > 0 {
				pruned = append(pruned, key)
			}
		}
		if _, err = tx.Exec("DELETE FROM outbound_outbox WHERE acked_at IS NOT NULL AND seq NOT IN (SELECT seq FROM outbound_outbox WHERE acked_at IS NOT NULL ORDER BY seq DESC LIMIT 10000)"); err != nil {
			return err
		}
	}
	var publishRooms func()
	if s.maintenance%64 == 0 {
		publishRooms, err = s.roomMaintenance(tx)
		if err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if publishRooms != nil {
		publishRooms()
	}
	for _, key := range pruned {
		a := s.admissions[key]
		delete(s.correlation, envelopeKey(a.Delivery.SessionReplyID, a.Delivery.Envelope))
		delete(s.admissions, key)
	}
	for _, r := range added {
		s.pending[r.Seq] = r
	}
	for _, seq := range removed {
		delete(s.pending, seq)
	}
	if len(added) > 0 {
		s.notify()
	}
	return nil
}

type gapPayload struct {
	Status      string `json:"status"`
	FromSeq     int64  `json:"from_seq"`
	ThroughSeq  int64  `json:"through_seq"`
	DroppedRows int64  `json:"dropped_rows"`
}

func (g *gapPayload) include(r OutboxRow) {
	lo, hi, count := r.Seq, r.Seq, int64(1)
	var prior gapPayload
	if r.Kind == "system_notice" && json.Unmarshal(r.PayloadJSON, &prior) == nil && prior.Status == "gap" {
		lo, hi, count = prior.FromSeq, prior.ThroughSeq, prior.DroppedRows
	}
	if g.FromSeq == 0 || lo < g.FromSeq {
		g.FromSeq = lo
	}
	if hi > g.ThroughSeq {
		g.ThroughSeq = hi
	}
	g.DroppedRows += count
}

// retentionCandidates runs only on amortized writes. Active attribution and
// prepared deliveries and unclaimed manual polls remain recoverable regardless
// of age or terminal cap.
func (s *Store) retentionCandidates() []string {
	const cap = 10000
	protected := map[string]bool{}
	for _, handles := range s.turns {
		for handle := range handles {
			protected[handle] = true
		}
	}
	for _, input := range s.inputs {
		for _, handle := range input.handles {
			protected[handle] = true
		}
	}
	var keys []string
	for key, a := range s.admissions {
		if a.Status == "delivered" && (a.Delivery.Class != ManualPoll || a.Consumed) && !protected[a.Delivery.Handle] {
			if _, busy := s.flights[key]; !busy {
				keys = append(keys, key)
			}
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := parseStamp(s.admissions[keys[i]].Delivery.Envelope.SentAt), parseStamp(s.admissions[keys[j]].Delivery.Envelope.SentAt)
		if a.Equal(b) {
			return keys[i] < keys[j]
		}
		return a.After(b)
	})
	var out []string
	cutoff := s.opts.Now().Add(-7 * 24 * time.Hour)
	for i, key := range keys {
		if i >= cap || parseStamp(s.admissions[key].Delivery.Envelope.SentAt).Before(cutoff) {
			out = append(out, key)
		}
	}
	return out
}
