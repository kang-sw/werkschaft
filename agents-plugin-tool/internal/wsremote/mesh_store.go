package wsremote

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"time"
)

type meshAdmission struct {
	Request        MeshInbound
	Delivery       Delivery
	Status, Reason string
	Consumed       bool
	CreatedAt      time.Time
}
type meshStore struct {
	epoch, pauseSeq uint64
	context         MeshContext
	gate            MeshGate
	directory       []MeshPeerSession
	peers           map[string]meshPeer
	admissions      map[string]meshAdmission
	outbox          map[int64]MeshOutboxRow
	notices         map[string]meshNotice
	hops            map[string]int64
	signal          chan struct{}
	maintenance     uint64
}

const meshSchema = `
CREATE TABLE IF NOT EXISTS remote_mesh_peers(
 handle TEXT PRIMARY KEY, session_reply_id TEXT NOT NULL, peer_host_id TEXT NOT NULL, peer_session_id TEXT NOT NULL,
 peer_host_label TEXT NOT NULL, peer_session_label TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS remote_mesh_dedupe(
 src_host_id TEXT NOT NULL, mail_id TEXT NOT NULL, session_reply_id TEXT NOT NULL, status TEXT NOT NULL, reason TEXT NOT NULL,
 consumed INTEGER NOT NULL, created_at TEXT NOT NULL, delivery_key TEXT NOT NULL,
 request_json TEXT NOT NULL, delivery_json TEXT NOT NULL, PRIMARY KEY(src_host_id,mail_id));
CREATE TABLE IF NOT EXISTS remote_mesh_outbox(
 seq INTEGER PRIMARY KEY AUTOINCREMENT, kind TEXT NOT NULL, mail_id TEXT NOT NULL, handle TEXT NOT NULL,
 session_reply_id TEXT NOT NULL, peer_host_id TEXT NOT NULL, peer_session_id TEXT NOT NULL, payload_json TEXT NOT NULL,
 state TEXT NOT NULL, pause_gen INTEGER NOT NULL, created_at TEXT NOT NULL, accepted_at TEXT,
 UNIQUE(kind,peer_host_id,mail_id));
CREATE TABLE IF NOT EXISTS remote_mesh_notices(
 id TEXT PRIMARY KEY, session_reply_id TEXT NOT NULL, kind TEXT NOT NULL, count INTEGER NOT NULL, created_at TEXT NOT NULL, posted INTEGER NOT NULL DEFAULT 0);
`

func (s *Store) restoreMesh() error {
	s.mesh = meshStore{peers: map[string]meshPeer{}, admissions: map[string]meshAdmission{},
		outbox: map[int64]MeshOutboxRow{}, notices: map[string]meshNotice{}, hops: map[string]int64{}, signal: make(chan struct{}, 1)}
	ctx := context.Background()
	if _, err := s.conn.ExecContext(ctx, meshSchema); err != nil {
		return err
	}
	rows, err := s.conn.QueryContext(ctx, "SELECT handle,session_reply_id,peer_host_id,peer_session_id,peer_host_label,peer_session_label,created_at,updated_at FROM remote_mesh_peers")
	if err != nil {
		return err
	}
	for rows.Next() {
		var p meshPeer
		var created, updated string
		if err = rows.Scan(&p.Handle, &p.Owner, &p.Peer.HostID, &p.Peer.SessionID, &p.Peer.HostLabel, &p.Peer.SessionLabel, &created, &updated); err != nil {
			break
		}
		p.CreatedAt, p.UpdatedAt = parseStamp(created), parseStamp(updated)
		s.mesh.peers[p.Handle] = p
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return err
	}
	rows, err = s.conn.QueryContext(ctx, "SELECT request_json,delivery_json,status,reason,consumed,created_at FROM remote_mesh_dedupe")
	if err != nil {
		return err
	}
	latest := map[string]time.Time{}
	for rows.Next() {
		var a meshAdmission
		var req, del, created string
		if err = rows.Scan(&req, &del, &a.Status, &a.Reason, &a.Consumed, &created); err != nil {
			break
		}
		if err = json.Unmarshal([]byte(req), &a.Request); err != nil {
			break
		}
		if err = json.Unmarshal([]byte(del), &a.Delivery); err != nil {
			break
		}
		a.CreatedAt = parseStamp(created)
		s.mesh.admissions[meshDeliveryKey(a.Request)] = a
		if a.Status != "refused" {
			s.correlation[envelopeKey(a.Delivery.SessionReplyID, a.Delivery.Envelope)] = a.Delivery.Key
			at := parseStamp(a.Delivery.Envelope.SentAt)
			if nano := at.UnixNano(); nano > s.lastStamp {
				s.lastStamp = nano
			}
			if a.Status == "delivered" && at.After(latest[a.Request.ToSession]) {
				latest[a.Request.ToSession] = at
				s.mesh.hops[a.Request.ToSession] = a.Request.Hops + 1
			}
		}
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return err
	}
	rows, err = s.conn.QueryContext(ctx, "SELECT seq,kind,mail_id,handle,session_reply_id,peer_host_id,peer_session_id,payload_json,state,pause_gen,created_at,COALESCE(accepted_at,'') FROM remote_mesh_outbox")
	if err != nil {
		return err
	}
	for rows.Next() {
		var r MeshOutboxRow
		var payload, created, accepted string
		if err = rows.Scan(&r.Seq, &r.Kind, &r.MailID, &r.Handle, &r.SessionReplyID, &r.PeerHostID, &r.PeerSessionID, &payload, &r.State, &r.PauseGen, &created, &accepted); err != nil {
			break
		}
		r.PayloadJSON = json.RawMessage(payload)
		r.CreatedAt, r.AcceptedAt = parseStamp(created), parseStamp(accepted)
		s.mesh.outbox[r.Seq] = r
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return err
	}
	if err := s.restoreMeshNotices(); err != nil {
		return err
	}
	if err := s.restoreMeshEngine(); err != nil {
		return err
	}
	return s.meshWrite(nil, nil, true)
}
func saveMeshPeer(tx *sql.Tx, p meshPeer) error {
	_, err := tx.Exec("INSERT INTO remote_mesh_peers VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(handle) DO UPDATE SET peer_host_label=excluded.peer_host_label,peer_session_label=excluded.peer_session_label,updated_at=excluded.updated_at",
		p.Handle, p.Owner, p.Peer.HostID, p.Peer.SessionID, p.Peer.HostLabel, p.Peer.SessionLabel, stamp(p.CreatedAt), stamp(p.UpdatedAt))
	return err
}

// meshWrite is the mesh-only Type 3 delta transaction. No browser queue or
// peer row is touched. Readers use memory; retention is amortized on writes.
func (s *Store) meshWrite(delta func(*sql.Tx) error, outbound []MeshOutboxRow, maintain bool) error {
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
	added := make([]MeshOutboxRow, 0, len(outbound))
	var replaced []int64
	for _, r := range outbound {
		// An upgrade gets a fresh sequence: an ACK already in flight for
		// delivered must not delete a newly queued consumed receipt.
		for seq, old := range s.mesh.outbox {
			if old.Kind == r.Kind && old.PeerHostID == r.PeerHostID && old.MailID == r.MailID {
				if _, err = tx.Exec("DELETE FROM remote_mesh_outbox WHERE seq=?", seq); err != nil {
					return err
				}
				replaced = append(replaced, seq)
			}
		}
		var seq int64
		err = tx.QueryRow("INSERT INTO remote_mesh_outbox(kind,mail_id,handle,session_reply_id,peer_host_id,peer_session_id,payload_json,state,pause_gen,created_at) VALUES(?,?,?,?,?,?,?,?,?,?) RETURNING seq",
			r.Kind, r.MailID, r.Handle, r.SessionReplyID, r.PeerHostID, r.PeerSessionID, string(r.PayloadJSON), r.State, r.PauseGen, stamp(r.CreatedAt)).Scan(&seq)
		if err != nil {
			return err
		}
		r.Seq = seq
		added = append(added, r)
	}
	s.mesh.maintenance++
	var pruned []string
	var expired []int64
	if maintain || s.mesh.maintenance%64 == 0 {
		pruned = s.meshRetentionCandidates()
		for _, key := range pruned {
			a := s.mesh.admissions[key]
			if _, err = tx.Exec("DELETE FROM remote_mesh_dedupe WHERE src_host_id=? AND mail_id=?", a.Request.SrcHostID, a.Request.MailID); err != nil {
				return err
			}
		}
	}
	cutoff := s.opts.Now().Add(-7 * 24 * time.Hour)
	for seq, r := range s.mesh.outbox {
		if r.State == "accepted" && r.CreatedAt.Before(cutoff) {
			if _, err = tx.Exec("DELETE FROM remote_mesh_outbox WHERE seq=?", seq); err != nil {
				return err
			}
			expired = append(expired, seq)
		}
	}
	var publishRooms func()
	if maintain || s.mesh.maintenance%64 == 0 {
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
		a := s.mesh.admissions[key]
		if a.Status != "refused" {
			delete(s.correlation, envelopeKey(a.Request.ToSession, a.Delivery.Envelope))
		}
		delete(s.mesh.admissions, key)
	}
	for _, seq := range expired {
		delete(s.mesh.outbox, seq)
	}
	for _, seq := range replaced {
		delete(s.mesh.outbox, seq)
	}
	for _, r := range added {
		s.mesh.outbox[r.Seq] = r
	}
	if len(added) > 0 {
		s.meshNotify()
	}
	return nil
}
func (s *Store) meshRetentionCandidates() []string {
	keys := []string{}
	for key, a := range s.mesh.admissions {
		if a.Status == "prepared" || a.Status == "delivered" && a.Delivery.Class == ManualPoll && !a.Consumed {
			continue
		}
		if _, busy := s.flights[key]; !busy {
			keys = append(keys, key)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := s.mesh.admissions[keys[i]].CreatedAt, s.mesh.admissions[keys[j]].CreatedAt
		if a.Equal(b) {
			return keys[i] < keys[j]
		}
		return a.After(b)
	})
	out := []string{}
	cutoff := s.opts.Now().Add(-7 * 24 * time.Hour)
	for i, key := range keys {
		if i >= 10000 || s.mesh.admissions[key].CreatedAt.Before(cutoff) {
			out = append(out, key)
		}
	}
	return out
}
