package wsremote

import (
	"context"
	"database/sql"
	"errors"
)

// Type 2 metadata scopes all room tables as one binding. The bridge commits
// its epoch first; every room access reconciles it before using any room row.
// A crash between databases therefore repeats this atomic mailbox cleanup.
const roomBindingSchema = `
CREATE TABLE IF NOT EXISTS remote_room_binding(
 id INTEGER PRIMARY KEY CHECK(id=1), epoch INTEGER NOT NULL,
 account_id TEXT NOT NULL, relay_url TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS remote_room_handles(
 handle TEXT PRIMARY KEY, epoch INTEGER NOT NULL, account_id TEXT NOT NULL,
 relay_url TEXT NOT NULL, owner_slot TEXT NOT NULL);
`

type roomHandle struct {
	Binding   meshBinding
	OwnerSlot string
}

func (s *Store) restoreRoomBinding() error {
	if _, err := s.conn.ExecContext(context.Background(), roomBindingSchema); err != nil {
		return err
	}
	s.rooms.handles = map[string]roomHandle{}
	err := s.conn.QueryRowContext(context.Background(), "SELECT epoch,account_id,relay_url FROM remote_room_binding WHERE id=1").Scan(
		&s.rooms.binding.Epoch, &s.rooms.binding.AccountID, &s.rooms.binding.RelayURL)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	s.rooms.bound = err == nil
	rows, err := s.conn.QueryContext(context.Background(), "SELECT handle,epoch,account_id,relay_url,owner_slot FROM remote_room_handles")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var handle string
		var h roomHandle
		if err := rows.Scan(&handle, &h.Binding.Epoch, &h.Binding.AccountID, &h.Binding.RelayURL, &h.OwnerSlot); err != nil {
			return err
		}
		s.rooms.handles[handle] = h
	}
	return rows.Err()
}

// Caller holds s.mu. No file reads: the bridge callback is a RAM snapshot.
func (s *Store) syncRoomBindingLocked() error {
	if s.rooms.context.Binding == nil {
		return nil
	}
	binding := s.rooms.context.Binding()
	if s.rooms.bound && s.rooms.binding == binding {
		return nil
	}
	tx, err := s.conn.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Unscoped pre-upgrade room rows cannot establish account ownership. Owners
	// resynchronize their retained manifests rather than adopting ambiguous data.
	_, err = tx.Exec(`DELETE FROM remote_room_manifests; DELETE FROM remote_room_reset_order;
DELETE FROM remote_room_events;
DELETE FROM remote_attach_jobs WHERE source='room';
DELETE FROM remote_room_sync_outbox;
DELETE FROM inbound_dedupe WHERE client_id='ws-room' OR json_extract(delivery_json,'$.Handle') IN (SELECT handle FROM remote_room_handles);
DELETE FROM outbound_outbox WHERE handle IN (SELECT handle FROM remote_room_handles);
DELETE FROM remote_mesh_outbox WHERE kind IN ('room_manifest','room_event','room_control');
UPDATE remote_peers SET revoked_at=? WHERE (client_id='ws-room' OR handle IN (SELECT handle FROM remote_room_handles)) AND revoked_at IS NULL;
DELETE FROM remote_room_handles;`, stamp(s.opts.Now()))
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO remote_room_binding VALUES(1,?,?,?) ON CONFLICT(id) DO UPDATE SET
 epoch=excluded.epoch,account_id=excluded.account_id,relay_url=excluded.relay_url`, binding.Epoch, binding.AccountID, binding.RelayURL)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	for id, j := range s.attachJobs {
		if j.Source == attachJobRoom {
			delete(s.attachJobs, id)
		}
	}
	oldHandles := s.rooms.handles
	s.rooms.binding, s.rooms.bound = binding, true
	s.rooms.manifests = map[string]roomState{}
	s.rooms.events = map[string]roomEventRow{}
	s.rooms.sync = map[int64]RoomSyncRow{}
	s.rooms.handles = map[string]roomHandle{}
	s.rooms.loops = map[string]*MeshLoopDetector{}
	for handle, p := range s.peers {
		_, roomOwned := oldHandles[handle]
		if (p.ClientID == RoomClientID || roomOwned) && p.RevokedAt.IsZero() {
			p.RevokedAt = s.opts.Now()
			s.peers[handle] = p
			delete(s.active, peerKey(p))
		}
	}
	for key, a := range s.admissions {
		_, roomOwned := oldHandles[a.Delivery.Handle]
		if a.Request.ClientID == RoomClientID || roomOwned {
			delete(s.correlation, envelopeKey(a.Request.SessionReplyID, a.Delivery.Envelope))
			delete(s.admissions, key)
		}
	}
	for seq, row := range s.pending {
		if _, owned := oldHandles[row.Handle]; owned {
			delete(s.pending, seq)
		}
	}
	for seq, row := range s.mesh.outbox {
		if row.Kind == "room_manifest" || row.Kind == "room_event" || row.Kind == "room_control" {
			delete(s.mesh.outbox, seq)
		}
	}
	return nil
}

func (s *Store) roomOwnerDevice(device string) string {
	if s.rooms.context.OwnerDevice != nil {
		return s.rooms.context.OwnerDevice(device)
	}
	for _, slot := range s.roomOwnerSlots() {
		if slot.DeviceID == device {
			return slot.SlotID
		}
	}
	return ""
}

func (s *Store) roomHandleForRequest(r InboundRequest) (roomHandle, bool) {
	if r.ConvKind != Group {
		return roomHandle{}, false
	}
	if r.ClientID == RoomClientID {
		return roomHandle{Binding: s.rooms.binding}, true
	}
	slot := s.roomOwnerDevice(r.ClientID)
	return roomHandle{Binding: s.rooms.binding, OwnerSlot: slot}, slot != "" && !r.TrustedLocal
}

func saveRoomHandle(tx *sql.Tx, handle string, h roomHandle) error {
	_, err := tx.Exec(`INSERT INTO remote_room_handles VALUES(?,?,?,?,?) ON CONFLICT(handle) DO UPDATE SET
 epoch=excluded.epoch,account_id=excluded.account_id,relay_url=excluded.relay_url,owner_slot=excluded.owner_slot`,
		handle, h.Binding.Epoch, h.Binding.AccountID, h.Binding.RelayURL, h.OwnerSlot)
	return err
}

func (s *Store) roomHandleAuthorized(p PeerRecord) bool {
	h, ok := s.rooms.handles[p.Handle]
	if !ok || h.Binding != s.rooms.binding {
		return false
	}
	if s.rooms.context.Binding != nil && h.Binding != s.rooms.context.Binding() {
		return false
	}
	return p.ClientID == RoomClientID || h.OwnerSlot != "" && h.OwnerSlot == s.roomOwnerDevice(p.ClientID)
}

func (s *Store) checkRoomRequestLocked(r InboundRequest) error {
	if err := s.syncRoomBindingLocked(); err != nil {
		return err
	}
	if s.rooms.context.Binding != nil && r.RoomBinding != s.rooms.binding && (r.ClientID == RoomClientID || r.RoomBinding != (meshBinding{})) {
		return refusal(PeerUnavailable, "daemon-driven room belongs to a previous account binding")
	}
	return nil
}

// The binding is trusted admission metadata, not caller-authored event content.
// Old requests omit it; explicit stale bindings are checked before comparison.
func sameInboundRequest(a, b InboundRequest) bool {
	a.RoomBinding, b.RoomBinding = meshBinding{}, meshBinding{}
	return a == b
}

// roomAttachmentBindingMatches is called under s.mu. Nil is a pre-upgrade
// unscoped job, which cannot establish ownership in an account-bound store.
func (s *Store) roomAttachmentBindingMatches(binding *meshBinding) bool {
	if binding == nil {
		return s.rooms.context.Binding == nil
	}
	return *binding == s.rooms.binding && (s.rooms.context.Binding == nil || *binding == s.rooms.context.Binding())
}

func (s *Store) roomAttachmentCurrent(j attachJob) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false, ErrClosed
	}
	if err := s.syncRoomBindingLocked(); err != nil {
		return false, err
	}
	return s.roomAttachmentBindingMatches(j.Request.RoomBinding), nil
}

// A stale worker must not delete a new binding's job if the event ID is reused.
func (s *Store) deleteRoomAttachmentJob(j attachJob) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	current, exists := s.attachJobs[j.ID]
	if !exists {
		return nil
	}
	a, b := current.Request.RoomBinding, j.Request.RoomBinding
	if (a == nil) != (b == nil) || a != nil && *a != *b {
		return nil
	}
	return s.deleteAttachJobLocked(j.ID)
}
