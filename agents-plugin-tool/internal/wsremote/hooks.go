package wsremote

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"

	"github.com/kang-sw/devenv/internal/wsmailbox"
)

var (
	_ DurableInputHooks = (*Store)(nil)
	_ BindingManager    = (*Store)(nil)
	_ RemoteIngress     = (*Store)(nil)
	_ OutboxConsumer    = (*Store)(nil)
	_ ClaimHook         = (*Store)(nil)
	_ TurnHooks         = (*Store)(nil)
	_ PeerHooks         = (*Store)(nil)
)

func (s *Store) validatePeer(sessionReplyID, handle string) (PeerRecord, error) {
	if err := s.syncRoomBindingLocked(); err != nil {
		return PeerRecord{}, err
	}
	p, ok := s.peers[handle]
	if !ok {
		if _, mesh := s.resolveMeshPeer(sessionReplyID, handle); mesh {
			mesh, err := s.validateMeshPeer(sessionReplyID, handle)
			if err != nil {
				return PeerRecord{}, err
			}
			return mesh.record(), nil
		}
	}
	if !ok || p.SessionReplyID != sessionReplyID || !p.RevokedAt.IsZero() ||
		s.active[peerKey(p)] != handle || !bindingAllows(s.binding(sessionReplyID), p.TrustedLocal) {
		return PeerRecord{}, refusal(PeerUnavailable, "remote peer is unknown, revoked, unbound or owned by another session")
	}
	if p.ClientID == RoomClientID && s.rooms.context.Binding != nil && !s.roomHandleAuthorized(p) {
		return PeerRecord{}, refusal(PeerUnavailable, "daemon-driven room belongs to a previous account binding")
	}
	return p, nil
}
func (s *Store) ValidatePeer(sessionReplyID, handle string) (PeerRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return PeerRecord{}, ErrClosed
	}
	return s.validatePeer(sessionReplyID, handle)
}
func (s *Store) RevokePeer(handle string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	p, ok := s.peers[handle]
	if !ok {
		return refusal(PeerUnavailable, "unknown remote peer")
	}
	if !p.RevokedAt.IsZero() {
		return nil
	}
	at := s.opts.Now()
	if err := s.write(func(tx *sql.Tx) error {
		_, e := tx.Exec("UPDATE remote_peers SET revoked_at=? WHERE handle=?", stamp(at), handle)
		return e
	}, nil); err != nil {
		return err
	}
	p.RevokedAt = at
	s.peers[handle] = p
	delete(s.active, peerKey(p))
	return nil
}
func (s *Store) RevokeClient(clientID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	var peers []PeerRecord
	for _, p := range s.peers {
		if p.ClientID == clientID && p.RevokedAt.IsZero() {
			peers = append(peers, p)
		}
	}
	if len(peers) == 0 {
		return nil
	}
	at := s.opts.Now()
	if err := s.write(func(tx *sql.Tx) error {
		_, e := tx.Exec("UPDATE remote_peers SET revoked_at=? WHERE client_id=? AND revoked_at IS NULL", stamp(at), clientID)
		return e
	}, nil); err != nil {
		return err
	}
	for _, p := range peers {
		p.RevokedAt = at
		s.peers[p.Handle] = p
		delete(s.active, peerKey(p))
	}
	return nil
}

// event uses a stable outbound ID per receipt/status; the original inbound
// event ID is carried in payload for correlation. All event kinds share one
// durable outbox and one level-triggered notification channel.
func (s *Store) event(d Delivery, kind, status string) OutboxRow {
	payload, _ := json.Marshal(struct {
		Status         string `json:"status"`
		EventID        string `json:"event_id"`
		Handle         string `json:"handle"`
		SessionReplyID string `json:"session_reply_id"`
	}{status, d.EventID, d.Handle, d.SessionReplyID})
	return OutboxRow{EventID: deliveryKey(InboundRequest{ClientID: d.Key, ConvID: kind, EventID: status}), ClientID: d.ClientID, ConvID: d.ConvID, Handle: d.Handle, Kind: kind, PayloadJSON: payload}
}
func (s *Store) deliveryReceipts(a admission, delivered OutboxRow) []OutboxRow {
	if a.Delivery.ClientID == RoomClientID {
		return nil
	}
	rows := []OutboxRow{delivered}
	if a.Consumed {
		rows = append(rows, s.event(a.Delivery, "receipt", "consumed_by_cli"))
	}
	return rows
}

// Claimed ignores local envelopes, wrong sessions and nonmatching remote
// copies. Correlation lives in private sidecar metadata, not Envelope fields.
func (s *Store) Claimed(sessionReplyID string, envelopes []wsmailbox.Envelope) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if err := s.claimMeshLocked(sessionReplyID, envelopes); err != nil {
		return err
	}
	updates := map[string]admission{}
	var rows []OutboxRow
	for _, e := range envelopes {
		key, ok := s.correlation[envelopeKey(sessionReplyID, e)]
		if !ok {
			continue
		}
		a := s.admissions[key]
		if a.Consumed || a.Delivery.Class != ManualPoll {
			continue
		}
		if _, ok := updates[key]; ok {
			continue
		}
		a.Consumed = true
		updates[key] = a
		// A fast claimant may run while Enqueue is still returning. Persist the
		// claim then emit its receipt after delivered, in the admission commit.
		if a.Status == "delivered" && a.Delivery.ClientID != RoomClientID {
			rows = append(rows, s.event(a.Delivery, "receipt", "consumed_by_cli"))
		}
	}
	if len(updates) == 0 {
		return nil
	}
	if err := s.write(func(tx *sql.Tx) error {
		for key := range updates {
			if _, e := tx.Exec("UPDATE inbound_dedupe SET consumed=1 WHERE delivery_key=?", key); e != nil {
				return e
			}
		}
		return nil
	}, rows); err != nil {
		return err
	}
	for key, a := range updates {
		s.admissions[key] = a
	}
	return nil
}
func (s *Store) Submitted(sessionReplyID string, envelopes []wsmailbox.Envelope) error {
	var handles []string
	for _, e := range envelopes {
		handles = append(handles, e.ReplyTo)
	}
	return s.SubmittedHandles(sessionReplyID, handles)
}

// SubmittedHandles is for runners retaining only accepted input handles.
// It records only active DM peers belonging to this session.
func (s *Store) SubmittedHandles(sessionReplyID string, handles []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	for _, handle := range handles {
		p, err := s.validatePeer(sessionReplyID, handle)
		if err != nil || p.ConvKind != DirectMessage {
			continue
		}
		if s.turns[sessionReplyID] == nil {
			s.turns[sessionReplyID] = map[string]bool{}
		}
		// A later accepted message from the same DM does not erase a reply.
		if _, ok := s.turns[sessionReplyID][handle]; !ok {
			s.turns[sessionReplyID][handle] = false
		}
	}
	return nil
}
func (s *Store) EndTurn(sessionReplyID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	var rows []OutboxRow
	for handle, answered := range s.turns[sessionReplyID] {
		if answered {
			continue
		}
		p, err := s.validatePeer(sessionReplyID, handle)
		if err != nil || p.ConvKind != DirectMessage {
			continue
		}
		// Status is per turn, so a fresh ID is needed if the same handle enters
		// another turn without a reply.
		r, err := s.outbound(p, "turn_status", "turn_ended_no_reply", "")
		if err != nil {
			return err
		}
		rows = append(rows, r)
	}
	if len(rows) > 0 {
		if err := s.write(nil, rows); err != nil {
			return err
		}
	}
	delete(s.turns, sessionReplyID)
	return nil
}
func (s *Store) outbound(p PeerRecord, kind, status, content string) (OutboxRow, error) {
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return OutboxRow{}, err
	}
	payload, _ := json.Marshal(struct {
		Status         string `json:"status,omitempty"`
		Content        string `json:"content,omitempty"`
		Handle         string `json:"handle"`
		SessionReplyID string `json:"session_reply_id"`
	}{status, content, p.Handle, p.SessionReplyID})
	return OutboxRow{EventID: hex.EncodeToString(token[:]), ClientID: p.ClientID, ConvID: p.ConvID, Handle: p.Handle, Kind: kind, PayloadJSON: payload}, nil
}
func (s *Store) SendReply(sessionReplyID, handle, content string) error {
	return s.send(sessionReplyID, handle, content, "reply")
}
func (s *Store) SystemNotice(sessionReplyID, handle, content string) error {
	return s.send(sessionReplyID, handle, content, "system_notice")
}
func (s *Store) send(sessionReplyID, handle, content, kind string) error {
	s.mu.Lock()
	var trip *MeshTrip
	var onTrip func(MeshTrip)
	var room bool
	defer func() {
		s.mu.Unlock()
		if room {
			s.finishRoomSend()
		}
		if trip != nil && onTrip != nil {
			onTrip(*trip)
		}
	}()
	if s.closed {
		return ErrClosed
	}
	_, browser := s.peers[handle]
	_, mesh := s.resolveMeshPeer(sessionReplyID, handle)
	if !browser && mesh {
		if kind == "system_notice" {
			if s.opts.Logf != nil {
				s.opts.Logf("remote mesh system notice suppressed")
			}
			return nil
		}
		var err error
		onTrip = s.mesh.context.OnTrip
		trip, err = s.sendMeshLocked(sessionReplyID, handle, content, kind)
		return err
	}
	p, err := s.validatePeer(sessionReplyID, handle)
	if err != nil {
		return err
	}
	if state, ok := s.rooms.manifests[p.ConvID]; ok && state.Manifest.FanoutMode == RoomFanoutDaemon && p.ConvKind == Group && s.roomHandleAuthorized(p) {
		err := s.sendRoomLocked(p, content, kind)
		room = err == nil && kind != "system_notice"
		return err
	}
	if p.ClientID == RoomClientID {
		return refusal(PeerUnavailable, "daemon-driven room is no longer active")
	}
	row, err := s.outbound(p, kind, "", content)
	if err != nil {
		return err
	}
	if err = s.write(nil, []OutboxRow{row}); err != nil {
		return err
	}
	if kind == "reply" {
		if _, ok := s.turns[sessionReplyID][handle]; ok {
			s.turns[sessionReplyID][handle] = true
		}
	}
	return nil
}
