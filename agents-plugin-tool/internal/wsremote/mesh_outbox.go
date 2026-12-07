package wsremote

import (
	"database/sql"
	"encoding/json"
	"sort"
	"time"
	"unicode/utf8"
)

// MeshOutboxRow is immutable to consumers. Only pending rows are sent; accepted
// mail waits for a receipt. PayloadJSON is a complete, unsealed MeshPayload.
type MeshOutboxRow struct {
	Seq                                                             int64
	Kind, MailID, Handle, SessionReplyID, PeerHostID, PeerSessionID string
	PayloadJSON                                                     json.RawMessage
	State                                                           string
	PauseGen                                                        int64
	CreatedAt, AcceptedAt                                           time.Time
}

func (s *Store) meshNotify() {
	select {
	case s.mesh.signal <- struct{}{}:
	default:
	}
}
func (s *Store) SubscribeMeshOutbox() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.mesh.outbox {
		if r.State == "pending" {
			s.meshNotify()
			break
		}
	}
	return s.mesh.signal
}
func (s *Store) PendingMeshOutbox(limit int) ([]MeshOutboxRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	out := []MeshOutboxRow{}
	for _, r := range s.mesh.outbox {
		if r.State == "pending" {
			r.PayloadJSON = append(json.RawMessage(nil), r.PayloadJSON...)
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
func (s *Store) MeshAccepted(seq int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	r, ok := s.mesh.outbox[seq]
	if !ok || r.State == "accepted" {
		return nil
	}
	at := s.opts.Now()
	if err := s.meshWrite(func(tx *sql.Tx) error {
		if !isMeshMailKind(r.Kind) {
			_, err := tx.Exec("DELETE FROM remote_mesh_outbox WHERE seq=?", seq)
			return err
		}
		_, err := tx.Exec("UPDATE remote_mesh_outbox SET state='accepted',accepted_at=? WHERE seq=?", stamp(at), seq)
		return err
	}, nil, false); err != nil {
		return err
	}
	if isMeshMailKind(r.Kind) {
		r.State, r.AcceptedAt = "accepted", at
		s.mesh.outbox[seq] = r
	} else {
		delete(s.mesh.outbox, seq)
	}
	return nil
}
func (s *Store) MeshReceipt(peerHostID, mailID, status, reason string) (*MeshOutboxRow, error) {
	p := MeshPayload{V: 1, Kind: "receipt", SentAt: stamp(s.opts.Now()), Receipt: &MeshReceipt{mailID, status, reason}}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	for seq, r := range s.mesh.outbox {
		if !isMeshMailKind(r.Kind) || r.PeerHostID != peerHostID || r.MailID != mailID {
			continue
		}
		if err := s.meshWrite(func(tx *sql.Tx) error {
			_, err := tx.Exec("DELETE FROM remote_mesh_outbox WHERE seq=?", seq)
			return err
		}, nil, false); err != nil {
			return nil, err
		}
		delete(s.mesh.outbox, seq)
		r.PayloadJSON = append(json.RawMessage(nil), r.PayloadJSON...)
		return &r, nil
	}
	return nil, nil
}
func (s *Store) meshRow(p meshPeer, payload MeshPayload, mailID string) (MeshOutboxRow, error) {
	wire, err := EncodeMeshPayload(payload)
	if err != nil {
		return MeshOutboxRow{}, err
	}
	return MeshOutboxRow{Kind: payload.Kind, MailID: mailID, Handle: p.Handle, SessionReplyID: p.Owner,
		PeerHostID: p.Peer.HostID, PeerSessionID: p.Peer.SessionID, PayloadJSON: wire, State: "pending",
		PauseGen: s.meshPauseGen(), CreatedAt: s.opts.Now()}, nil
}
func (s *Store) QueueMeshBreaker(peerHostID string, b MeshBreaker) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	id, err := NewMeshMailID()
	if err != nil {
		return err
	}
	p, err := s.meshPeer(b.FromSession, MeshPeerSession{HostID: peerHostID, SessionID: b.ToSession})
	if err != nil {
		return err
	}
	row, err := s.meshRow(p, MeshPayload{V: 1, Kind: "breaker", SentAt: stamp(s.opts.Now()), Breaker: &b}, id)
	if err != nil {
		return err
	}
	return s.meshWrite(nil, []MeshOutboxRow{row}, false)
}
func (s *Store) DiscardMeshOutbox(peerHostID string) ([]MeshOutboxRow, error) {
	return s.discardMeshOutbox(peerHostID, "")
}

func (s *Store) discardMeshOutbox(peerHostID, noticeKind string) ([]MeshOutboxRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	out := []MeshOutboxRow{}
	for _, r := range s.mesh.outbox {
		if peerHostID == "" || r.PeerHostID == peerHostID {
			r.PayloadJSON = append(json.RawMessage(nil), r.PayloadJSON...)
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return out, nil
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	notices, err := s.meshDiscardIntents(out, noticeKind)
	if err != nil {
		return nil, err
	}
	if err := s.meshWrite(func(tx *sql.Tx) error {
		for _, n := range notices {
			if _, err := tx.Exec("INSERT INTO remote_mesh_notices(id,session_reply_id,kind,count,created_at) VALUES(?,?,?,?,?)", n.ID, n.SessionReplyID, n.Kind, n.Count, stamp(n.CreatedAt)); err != nil {
				return err
			}
		}
		for _, r := range out {
			if _, err := tx.Exec("DELETE FROM remote_mesh_outbox WHERE seq=?", r.Seq); err != nil {
				return err
			}
		}
		return nil
	}, nil, false); err != nil {
		return nil, err
	}
	for _, r := range out {
		delete(s.mesh.outbox, r.Seq)
	}
	for _, n := range notices {
		s.mesh.notices[n.ID] = n
	}
	return out, nil
}

// sendMeshLocked returns the trip for the caller to dispatch after unlocking.
func (s *Store) sendMeshLocked(owner, handle, text, kind string) (*MeshTrip, error) {
	p, err := s.validateMeshPeer(owner, handle)
	if err != nil {
		return nil, err
	}
	if kind == "system_notice" {
		return nil, nil
	}
	edge := s.meshEdge(p)
	v := s.mesh.gate.LoopCheck(edge, text)
	if v.Refused {
		if v.Tripped {
			s.mesh.gate.LoopRecord(edge, text)
			return &MeshTrip{edge, v.Until, p.Peer}, meshBreakerRefusal(v.Until)
		}
		return nil, meshBreakerRefusal(v.Until)
	}
	id, err := NewMeshMailID()
	if err != nil {
		return nil, err
	}
	label := owner
	if s.mesh.context.SessionLabel != nil {
		label = s.mesh.context.SessionLabel(owner)
	}
	for len(label) > 128 {
		_, size := utf8.DecodeLastRuneInString(label)
		label = label[:len(label)-size]
	}
	if label == "" {
		label = owner
	}
	mail := MeshMail{id, owner, label, p.Peer.SessionID, text, s.mesh.hops[owner]}
	row, err := s.meshRow(p, MeshPayload{V: 1, Kind: "mail", SentAt: stamp(s.opts.Now()), Mail: &mail}, id)
	if err != nil {
		return nil, err
	}
	if !MeshSealedPayloadFits(len(row.PayloadJSON)) {
		return nil, refusal(InvalidRequest, "message too large for the agent mesh")
	}
	prior, exists := s.mesh.peers[p.Handle]
	// The latest exposed labels replace stale labels without changing identity.
	for _, peer := range s.mesh.directory {
		if peer.HostID == p.Peer.HostID && peer.SessionID == p.Peer.SessionID {
			p.Peer = peer
			break
		}
	}
	changed := !exists || prior.Peer != p.Peer
	if changed {
		p.UpdatedAt = s.opts.Now()
	}
	if err = s.meshWrite(func(tx *sql.Tx) error {
		if changed {
			return saveMeshPeer(tx, p)
		}
		return nil
	}, []MeshOutboxRow{row}, false); err != nil {
		return nil, err
	}
	s.mesh.peers[p.Handle] = p
	s.mesh.gate.LoopRecord(edge, text)
	return nil, nil
}
