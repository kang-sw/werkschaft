package wsremoterelay

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wssqlite"
	_ "modernc.org/sqlite"
)

var ErrClosed = errors.New("relay store closed")

// Store operations are atomic and safe for concurrent callers. Append commits
// the envelope and its watermark before returning. Queue also expires records.
// Revoke purges both directions but retains all sequence watermarks.
// Implementations must never expose mutable internal slices or records.
type Store interface {
	Directory() (DirectoryState, error)
	CommitDirectory(DirectoryChange) error
	Slots(host string) ([]Slot, error)
	SaveSlot(host string, slot Slot) error
	Revoke(host, slot string) error
	Pairs(host string) ([]Pair, error)
	Pair(host, code string) (Pair, bool, error)
	PrunePairs(now time.Time) error
	SavePair(host string, pair Pair) error
	DeletePair(host, code string) error
	Approve(host string, pair Pair, slot Slot) error
	Append(host, slot string, direction Direction, id, ciphertext string, now time.Time) (Envelope, bool, error)
	Queue(host, slot string, direction Direction, after uint64, now time.Time) ([]Envelope, uint64, uint64, error)
	Ack(host, slot string, direction Direction, upTo uint64) error
	Close() error
}

type recordKey struct{ kind, host, partition, id string }
type queueKey struct {
	host, slot string
	direction  Direction
}
type queue struct {
	head      uint64
	envelopes []Envelope
}

// MemoryStore caches all live records. SQLiteStore uses this same state machine
// and persists only changed records in a single transaction per mutation.
type MemoryStore struct {
	mu         sync.Mutex
	closed     bool
	records    map[recordKey]string
	slots      map[string]map[string]Slot
	queues     map[queueKey]*queue
	meshQueues map[meshEdge]*queue
	db         *sql.DB
}

type SQLiteStore struct{ *MemoryStore }

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{records: make(map[recordKey]string), slots: make(map[string]map[string]Slot), queues: make(map[queueKey]*queue), meshQueues: make(map[meshEdge]*queue)}
}

// OpenSQLite opens one held connection in WAL/FULL mode and reads recovery data
// once. A database belongs to one live Store; sharing it across processes is not
// supported because reads intentionally use the in-memory cache.
func OpenSQLite(path string) (*SQLiteStore, error) {
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	fail := func(err error) (*SQLiteStore, error) { _ = db.Close(); return nil, err }
	for _, stmt := range []string{
		"PRAGMA journal_mode=WAL", "PRAGMA synchronous=FULL", "PRAGMA busy_timeout=5000",
		"CREATE TABLE IF NOT EXISTS relay_records (kind TEXT NOT NULL, host TEXT NOT NULL, partition TEXT NOT NULL, id TEXT NOT NULL, value TEXT NOT NULL, PRIMARY KEY(kind,host,partition,id))",
	} {
		if _, err = db.Exec(stmt); err != nil {
			return fail(err)
		}
	}
	s := NewMemoryStore()
	s.db = db
	rows, err := db.Query("SELECT kind,host,partition,id,value FROM relay_records")
	if err != nil {
		return fail(err)
	}
	for rows.Next() {
		var k recordKey
		var value string
		if err = rows.Scan(&k.kind, &k.host, &k.partition, &k.id, &value); err != nil {
			break
		}
		s.records[k] = value
	}
	if err == nil {
		err = rows.Err()
	}
	closeErr := rows.Close()
	if err != nil {
		return fail(err)
	}
	if closeErr != nil {
		return fail(closeErr)
	}
	if err := s.loadDirectory(); err != nil {
		return fail(err)
	}
	for k, v := range s.records {
		if isDirectoryKey(k) {
			continue
		}
		switch k.kind {
		case "head":
			var head uint64
			if err := json.Unmarshal([]byte(v), &head); err != nil {
				return fail(fmt.Errorf("relay head: %w", err))
			}
			s.getQueue(queueKey{k.host, k.id, Direction(k.partition)}).head = head
		case "envelope":
			var e Envelope
			if err := json.Unmarshal([]byte(v), &e); err != nil {
				return fail(fmt.Errorf("relay envelope: %w", err))
			}
			slot := e.SlotID
			if Direction(k.partition) == ToHost {
				slot = ""
			}
			q := s.getQueue(queueKey{k.host, slot, Direction(k.partition)})
			q.envelopes = append(q.envelopes, e)
			s.records[k] = "" // Keep existence only; ciphertext lives in the queue.
		case "slot":
			slot, err := decodeSlot(v)
			if err != nil {
				return fail(err)
			}
			if s.slots[k.host] == nil {
				s.slots[k.host] = map[string]Slot{}
			}
			s.slots[k.host][k.id] = slot
		case "pair":
			if _, err := decodePair(v); err != nil {
				return fail(err)
			}
		default:
			return fail(fmt.Errorf("unknown relay record kind %q", k.kind))
		}
	}
	for _, q := range s.queues {
		sort.Slice(q.envelopes, func(i, j int) bool { return q.envelopes[i].Seq < q.envelopes[j].Seq })
	}
	if err := s.loadMesh(); err != nil {
		return fail(err)
	}
	return &SQLiteStore{s}, nil
}

func encode(v any) string { b, _ := json.Marshal(v); return string(b) }
func slotValue(slot Slot) string {
	return encode(struct{ ID, Hash string }{slot.SlotID, slot.TokenHash})
}
func decodeSlot(v string) (Slot, error) {
	var wire struct{ ID, Hash string }
	err := json.Unmarshal([]byte(v), &wire)
	return Slot{wire.ID, wire.Hash}, err
}

// Pair's token hash is private on the wire, but part of recovery.
type storedPair struct {
	Pair       Pair
	RedeemHash string
}

func pairValue(p Pair) string { return encode(storedPair{p, p.RedeemHash}) }
func decodePair(v string) (Pair, error) {
	var row storedPair
	err := json.Unmarshal([]byte(v), &row)
	row.Pair.RedeemHash = row.RedeemHash
	return row.Pair, err
}

// commit is called under mu; failed persistence never publishes cache changes.
// nil values are deletes. No application file opens/stats occur here.
func (s *MemoryStore) commit(changes map[recordKey]*string) error {
	for k, v := range changes {
		old, exists := s.records[k]
		if v == nil && !exists || v != nil && exists && old == *v {
			delete(changes, k)
		}
	}
	if s.closed {
		return ErrClosed
	}
	if len(changes) == 0 {
		return nil
	}
	if s.db != nil {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for k, v := range changes {
			if isMeshKey(k) {
				err = writeMeshRow(tx, k, v)
			} else if isDirectoryKey(k) {
				err = writeDirectoryRow(tx, k, v)
			} else if v == nil {
				_, err = tx.Exec("DELETE FROM relay_records WHERE kind=? AND host=? AND partition=? AND id=?", k.kind, k.host, k.partition, k.id)
			} else {
				_, err = tx.Exec("INSERT INTO relay_records(kind,host,partition,id,value) VALUES(?,?,?,?,?) ON CONFLICT(kind,host,partition,id) DO UPDATE SET value=excluded.value", k.kind, k.host, k.partition, k.id, *v)
			}
			if err != nil {
				return err
			}
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	for k, v := range changes {
		if k.kind == "slot" {
			if v == nil {
				delete(s.slots[k.host], k.id)
				if len(s.slots[k.host]) == 0 {
					delete(s.slots, k.host)
				}
			} else {
				slot, _ := decodeSlot(*v)
				if s.slots[k.host] == nil {
					s.slots[k.host] = map[string]Slot{}
				}
				s.slots[k.host][k.id] = slot
			}
		}
		if v == nil {
			delete(s.records, k)
		} else {
			if k.kind == "envelope" || k.kind == "mesh_envelope" {
				s.records[k] = ""
			} else {
				s.records[k] = *v
			}
		}
	}
	return nil
}
func value(v string) *string { return &v }
func (s *MemoryStore) Slots(host string) ([]Slot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	out := []Slot{}
	for _, slot := range s.slots[host] {
		out = append(out, slot)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SlotID < out[j].SlotID })
	return out, nil
}
func (s *MemoryStore) SaveSlot(host string, slot Slot) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.commit(map[recordKey]*string{{"slot", host, "", slot.SlotID}: value(slotValue(slot))})
}
func (s *MemoryStore) Pairs(host string) ([]Pair, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	out := []Pair{}
	for k, v := range s.records {
		if k.kind == "pair" && k.host == host {
			p, err := decodePair(v)
			if err != nil {
				return nil, err
			}
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PairingCode < out[j].PairingCode })
	return out, nil
}
func (s *MemoryStore) SavePair(host string, p Pair) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.commit(map[recordKey]*string{{"pair", host, "", p.PairingCode}: value(pairValue(p))})
}
func (s *MemoryStore) DeletePair(host, code string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.commit(map[recordKey]*string{{"pair", host, "", code}: nil})
}
func (s *MemoryStore) Approve(host string, p Pair, slot Slot) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.commit(map[recordKey]*string{
		{"pair", host, "", p.PairingCode}: value(pairValue(p)),
		{"slot", host, "", slot.SlotID}:   value(slotValue(slot)),
	})
}
func normalized(host, slot string, d Direction) queueKey {
	if d == ToHost {
		slot = ""
	}
	return queueKey{host, slot, d}
}
func (s *MemoryStore) getQueue(k queueKey) *queue {
	q := s.queues[k]
	if q == nil {
		q = &queue{}
		s.queues[k] = q
	}
	return q
}
func envelopeKey(k queueKey, e Envelope) recordKey {
	return recordKey{"envelope", k.host, string(k.direction), fmt.Sprintf("%s/%020d", k.slot, e.Seq)}
}
func retained(q *queue, now time.Time) []Envelope {
	out := make([]Envelope, 0, len(q.envelopes))
	for _, e := range q.envelopes {
		if e.CreatedAt.Add(QueueTTL).After(now) {
			out = append(out, e)
		}
	}
	return out
}
func pruneChanges(k queueKey, before, after []Envelope, changes map[recordKey]*string) {
	keep := make(map[uint64]bool, len(after))
	for _, e := range after {
		keep[e.Seq] = true
	}
	for _, e := range before {
		if !keep[e.Seq] {
			changes[envelopeKey(k, e)] = nil
		}
	}
}
func (s *MemoryStore) Append(host, slot string, d Direction, id, cipher string, now time.Time) (Envelope, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Envelope{}, false, ErrClosed
	}
	if _, ok := s.records[recordKey{"slot", host, "", slot}]; !ok {
		return Envelope{}, false, errors.New("unknown_slot")
	}
	k := normalized(host, slot, d)
	q := s.getQueue(k)
	live := retained(q, now)
	changes := map[recordKey]*string{}
	pruneChanges(k, q.envelopes, live, changes)
	for _, e := range live {
		if e.SlotID == slot && e.EnvelopeID == id {
			if err := s.commit(changes); err != nil {
				return Envelope{}, false, err
			}
			q.envelopes = live
			return e, true, nil
		}
	}
	e := Envelope{SlotID: slot, EnvelopeID: id, Seq: q.head + 1, Ciphertext: cipher, CreatedAt: now.UTC()}
	live = append(live, e)
	if len(live) > QueueCapacity {
		live = live[len(live)-QueueCapacity:]
	}
	pruneChanges(k, q.envelopes, live, changes)
	changes[envelopeKey(k, e)] = value(encode(e))
	changes[recordKey{"head", host, string(d), k.slot}] = value(encode(e.Seq))
	if err := s.commit(changes); err != nil {
		return Envelope{}, false, err
	}
	q.head = e.Seq
	q.envelopes = live
	return e, false, nil
}
func (s *MemoryStore) Queue(host, slot string, d Direction, after uint64, now time.Time) ([]Envelope, uint64, uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, 0, 0, ErrClosed
	}
	k := normalized(host, slot, d)
	q := s.getQueue(k)
	live := retained(q, now)
	changes := map[recordKey]*string{}
	pruneChanges(k, q.envelopes, live, changes)
	if err := s.commit(changes); err != nil {
		return nil, 0, 0, err
	}
	q.envelopes = live
	earliest := q.head + 1
	if len(live) > 0 {
		earliest = live[0].Seq
	}
	out := []Envelope{}
	for _, e := range live {
		if e.Seq > after {
			out = append(out, e)
		}
	}
	return out, q.head, earliest, nil
}
func (s *MemoryStore) Ack(host, slot string, d Direction, upTo uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	k := normalized(host, slot, d)
	q := s.getQueue(k)
	live := make([]Envelope, 0, len(q.envelopes))
	for _, e := range q.envelopes {
		if e.Seq > upTo {
			live = append(live, e)
		}
	}
	changes := map[recordKey]*string{}
	pruneChanges(k, q.envelopes, live, changes)
	if err := s.commit(changes); err != nil {
		return err
	}
	q.envelopes = live
	return nil
}
func (s *MemoryStore) Revoke(host, slot string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	changes := map[recordKey]*string{{"slot", host, "", slot}: nil}
	remaining := map[queueKey][]Envelope{}
	for k, q := range s.queues {
		if k.host != host {
			continue
		}
		live := make([]Envelope, 0, len(q.envelopes))
		for _, e := range q.envelopes {
			if e.SlotID != slot {
				live = append(live, e)
			}
		}
		pruneChanges(k, q.envelopes, live, changes)
		remaining[k] = live
	}
	if err := s.commit(changes); err != nil {
		return err
	}
	for k, live := range remaining {
		s.queues[k].envelopes = live
	}
	return nil
}
func (s *MemoryStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

// Pair uses the persisted primary key rather than scanning pairing records.
func (s *MemoryStore) Pair(host, code string) (Pair, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Pair{}, false, ErrClosed
	}
	v, ok := s.records[recordKey{"pair", host, "", code}]
	if !ok {
		return Pair{}, false, nil
	}
	p, err := decodePair(v)
	return p, true, err
}
func (s *MemoryStore) PrunePairs(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	changes := map[recordKey]*string{}
	for k, v := range s.records {
		if k.kind == "pair" {
			p, err := decodePair(v)
			if err != nil {
				return err
			}
			if !p.ExpiresAt.Add(pairTombstoneGrace).After(now) {
				changes[k] = nil
			}
		}
	}
	return s.commit(changes)
}
