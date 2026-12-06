package wsremoterelay

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

// Pause is Type 2 mutable state; inboxes are Type 3 queues. Mesh rows live in
// an additive table: older relays reject unknown kinds in their existing tables.
const meshSchema = `CREATE TABLE IF NOT EXISTS relay_mesh_records (
 kind TEXT NOT NULL, host TEXT NOT NULL, partition TEXT NOT NULL, id TEXT NOT NULL,
 value TEXT NOT NULL, PRIMARY KEY(kind,host,partition,id))`

type meshEdge struct{ dst, src string }

// MeshStore is the additive storage capability for v2 mesh routes. Custom v1
// Store implementations remain usable without implementing these operations.
type MeshStore interface {
	MeshPause() (*account.SignedMeshPause, error)
	CommitMeshPause(account.SignedMeshPause) error
	MeshAppend(dst, src, id, ciphertext string, now time.Time) (Envelope, bool, error)
	MeshReplay(dst string, after map[string]uint64, now time.Time) ([]MeshInbox, error)
	MeshAck(dst, src string, upTo uint64) error
	PruneMesh(now time.Time) error
}

// MeshInbox is a copied replay snapshot for one source, including an empty
// inbox whose watermark survived pruning. Envelopes use SlotID for the source.
type MeshInbox struct {
	Source    string
	Envelopes []Envelope
	Head      uint64
	Earliest  uint64
}

func isMeshKey(k recordKey) bool { return strings.HasPrefix(k.kind, "mesh_") }
func meshPauseKey() recordKey    { return recordKey{kind: "mesh_pause"} }
func meshHeadKey(k meshEdge) recordKey {
	return recordKey{"mesh_head", k.dst, k.src, ""}
}
func meshEnvelopeKey(k meshEdge, e Envelope) recordKey {
	return recordKey{"mesh_envelope", k.dst, k.src, fmt.Sprintf("%020d", e.Seq)}
}

func writeMeshRow(tx *sql.Tx, k recordKey, v *string) error {
	if v == nil {
		_, err := tx.Exec("DELETE FROM relay_mesh_records WHERE kind=? AND host=? AND partition=? AND id=?", k.kind, k.host, k.partition, k.id)
		return err
	}
	_, err := tx.Exec("INSERT INTO relay_mesh_records(kind,host,partition,id,value) VALUES(?,?,?,?,?) ON CONFLICT(kind,host,partition,id) DO UPDATE SET value=excluded.value", k.kind, k.host, k.partition, k.id, *v)
	return err
}

func (s *MemoryStore) meshQueue(k meshEdge) *queue {
	q := s.meshQueues[k]
	if q == nil {
		q = &queue{}
		s.meshQueues[k] = q
	}
	return q
}
func (s *MemoryStore) loadMesh() error {
	if _, err := s.db.Exec(meshSchema); err != nil {
		return err
	}
	rows, err := s.db.Query("SELECT kind,host,partition,id,value FROM relay_mesh_records")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var k recordKey
		var v string
		if err := rows.Scan(&k.kind, &k.host, &k.partition, &k.id, &v); err != nil {
			return err
		}
		s.records[k] = v
		edge := meshEdge{k.host, k.partition}
		switch k.kind {
		case "mesh_pause":
			var pause account.SignedMeshPause
			if err := json.Unmarshal([]byte(v), &pause); err != nil {
				return err
			}
		case "mesh_head":
			if err := json.Unmarshal([]byte(v), &s.meshQueue(edge).head); err != nil {
				return err
			}
		case "mesh_envelope":
			var e Envelope
			if err := json.Unmarshal([]byte(v), &e); err != nil {
				return err
			}
			q := s.meshQueue(edge)
			q.envelopes = append(q.envelopes, e)
			s.records[k] = ""
		default:
			return fmt.Errorf("unknown mesh record kind %q", k.kind)
		}
	}
	for _, q := range s.meshQueues {
		sort.Slice(q.envelopes, func(i, j int) bool { return q.envelopes[i].Seq < q.envelopes[j].Seq })
	}
	return rows.Err()
}

func (s *MemoryStore) MeshPause() (*account.SignedMeshPause, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	v, ok := s.records[meshPauseKey()]
	if !ok {
		return nil, nil
	}
	var p account.SignedMeshPause
	err := json.Unmarshal([]byte(v), &p)
	return &p, err
}

func meshPrune(k meshEdge, before, after []Envelope, changes map[recordKey]*string) {
	keep := make(map[uint64]bool, len(after))
	for _, e := range after {
		keep[e.Seq] = true
	}
	for _, e := range before {
		if !keep[e.Seq] {
			changes[meshEnvelopeKey(k, e)] = nil
		}
	}
}

// meshPurgeChanges joins account invalidation or a pause to the same WAL commit.
// Caller holds mu and publishes the returned empty queues only after commit.
func (s *MemoryStore) meshPurgeChanges(all bool, hosts map[string]bool, changes map[recordKey]*string) []meshEdge {
	var purged []meshEdge
	for k, q := range s.meshQueues {
		if (all || hosts[k.dst] || hosts[k.src]) && len(q.envelopes) > 0 {
			meshPrune(k, q.envelopes, nil, changes)
			purged = append(purged, k)
		}
	}
	return purged
}
func (s *MemoryStore) publishMeshPurge(keys []meshEdge) {
	for _, k := range keys {
		s.meshQueues[k].envelopes = nil
	}
}

func (s *MemoryStore) CommitMeshPause(p account.SignedMeshPause) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	changes := map[recordKey]*string{meshPauseKey(): value(string(b))}
	purged := s.meshPurgeChanges(p.Record.Paused, nil, changes)
	if err := s.commit(changes); err != nil {
		return err
	}
	s.publishMeshPurge(purged)
	return nil
}

func (s *MemoryStore) MeshAppend(dst, src, id, cipher string, now time.Time) (Envelope, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Envelope{}, false, ErrClosed
	}
	k := meshEdge{dst, src}
	q := s.meshQueue(k)
	live := retained(q, now)
	changes := map[recordKey]*string{}
	meshPrune(k, q.envelopes, live, changes)
	for _, e := range live {
		if e.EnvelopeID == id {
			if err := s.commit(changes); err != nil {
				return Envelope{}, false, err
			}
			q.envelopes = live
			return e, true, nil
		}
	}
	e := Envelope{SlotID: src, EnvelopeID: id, Seq: q.head + 1, Ciphertext: cipher, CreatedAt: now.UTC()}
	live = append(live, e)
	if len(live) > QueueCapacity {
		live = live[len(live)-QueueCapacity:]
	}
	meshPrune(k, q.envelopes, live, changes)
	changes[meshEnvelopeKey(k, e)] = value(encode(e))
	changes[meshHeadKey(k)] = value(encode(e.Seq))
	if err := s.commit(changes); err != nil {
		return Envelope{}, false, err
	}
	q.head, q.envelopes = e.Seq, live
	return e, false, nil
}

func (s *MemoryStore) MeshReplay(dst string, after map[string]uint64, now time.Time) ([]MeshInbox, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	changes := map[recordKey]*string{}
	remaining := map[meshEdge][]Envelope{}
	result := []MeshInbox{}
	for k, q := range s.meshQueues {
		if k.dst != dst {
			continue
		}
		live := retained(q, now)
		meshPrune(k, q.envelopes, live, changes)
		remaining[k] = live
		inbox := MeshInbox{Source: k.src, Head: q.head, Earliest: q.head + 1, Envelopes: []Envelope{}}
		if len(live) > 0 {
			inbox.Earliest = live[0].Seq
		}
		for _, e := range live {
			if e.Seq > after[k.src] {
				inbox.Envelopes = append(inbox.Envelopes, e)
			}
		}
		result = append(result, inbox)
	}
	if err := s.commit(changes); err != nil {
		return nil, err
	}
	for k, live := range remaining {
		s.meshQueues[k].envelopes = live
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Source < result[j].Source })
	return result, nil
}

func (s *MemoryStore) MeshAck(dst, src string, upTo uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	k := meshEdge{dst, src}
	q := s.meshQueues[k]
	if q == nil {
		return nil
	}
	live := make([]Envelope, 0, len(q.envelopes))
	for _, e := range q.envelopes {
		if e.Seq > upTo {
			live = append(live, e)
		}
	}
	changes := map[recordKey]*string{}
	meshPrune(k, q.envelopes, live, changes)
	if err := s.commit(changes); err != nil {
		return err
	}
	q.envelopes = live
	return nil
}

func (s *MemoryStore) PruneMesh(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	changes := map[recordKey]*string{}
	remaining := map[meshEdge][]Envelope{}
	for k, q := range s.meshQueues {
		live := retained(q, now)
		if len(live) != len(q.envelopes) {
			meshPrune(k, q.envelopes, live, changes)
			remaining[k] = live
		}
	}
	if err := s.commit(changes); err != nil {
		return err
	}
	for k, live := range remaining {
		s.meshQueues[k].envelopes = live
	}
	return nil
}
