package wsremote

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

func (s *Store) SubscribeRoomSync() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rooms.signal == nil {
		s.rooms.signal = make(chan struct{}, 1)
	}
	if len(s.rooms.sync) > 0 {
		s.roomSignal()
	}
	return s.rooms.signal
}

func (s *Store) PendingRoomSync(deviceID string, limit int) ([]RoomSyncRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	if err := s.syncRoomBindingLocked(); err != nil {
		return nil, err
	}
	out := []RoomSyncRow{}
	for _, r := range s.rooms.sync {
		if r.DeviceID == deviceID {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		manifestI := out[i].Kind == "room_sync_manifest"
		manifestJ := out[j].Kind == "room_sync_manifest"
		if manifestI != manifestJ {
			return manifestI
		}
		return out[i].Seq < out[j].Seq
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	for i := range out {
		out[i].PayloadJSON = append(json.RawMessage(nil), out[i].PayloadJSON...)
	}
	return out, nil
}

func (s *Store) RoomSyncAccepted(seq int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if err := s.syncRoomBindingLocked(); err != nil {
		return err
	}
	if _, ok := s.rooms.sync[seq]; !ok {
		return nil
	}
	if err := s.meshWrite(func(tx *sql.Tx) error {
		_, err := tx.Exec("DELETE FROM remote_room_sync_outbox WHERE seq=?", seq)
		return err
	}, nil, false); err != nil {
		return err
	}
	delete(s.rooms.sync, seq)
	return nil
}

// QueueRoomManifestsForSlot queues the current room_sync_manifest of every
// daemon-mode room in which this host is a member for a slot that newly gained
// the room_sync capability.
func (s *Store) QueueRoomManifestsForSlot(slot RoomOwnerSlot) error {
	if slot.DeviceID == "" || slot.SlotID == "" {
		return refusal(InvalidRequest, "invalid room owner slot")
	}
	var notify func()
	s.mu.Lock()
	defer func() {
		s.mu.Unlock()
		if notify != nil {
			notify()
		}
	}()
	if s.closed {
		return ErrClosed
	}
	if err := s.syncRoomBindingLocked(); err != nil {
		return err
	}
	if !s.hasRoomOwnerSlot(slot) {
		return nil
	}
	host := s.roomHostID()
	if host == "" {
		return nil
	}
	ids := make([]string, 0, len(s.rooms.manifests))
	for id, st := range s.rooms.manifests {
		if st.Manifest.FanoutMode == RoomFanoutDaemon && roomContainsHost(st.Manifest, host) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	sort.Strings(ids)
	syncRows := make([]RoomSyncRow, 0, len(ids))
	for _, id := range ids {
		rows, err := s.roomManifestSync(s.rooms.manifests[id].Manifest, []RoomOwnerSlot{slot}, "")
		if err != nil {
			return err
		}
		syncRows = append(syncRows, rows...)
	}
	if len(syncRows) == 0 {
		return nil
	}
	if err := s.roomWrite(nil, nil, nil, syncRows); err != nil {
		return err
	}
	notify = s.rooms.context.Notify
	return nil
}

// PruneRoomSync removes sync outbox rows belonging to unpaired devices or
// older than the 7-day retention window.
func (s *Store) PruneRoomSync(liveDeviceIDs map[string]bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if err := s.syncRoomBindingLocked(); err != nil {
		return err
	}
	cutoff := s.opts.Now().Add(-roomRetentionWindow)
	var seqs []int64
	for seq, r := range s.rooms.sync {
		if !liveDeviceIDs[r.DeviceID] || r.CreatedAt.Before(cutoff) {
			seqs = append(seqs, seq)
		}
	}
	if len(seqs) == 0 {
		return nil
	}
	sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })
	if err := s.meshWrite(func(tx *sql.Tx) error {
		for _, seq := range seqs {
			if _, err := tx.Exec("DELETE FROM remote_room_sync_outbox WHERE seq=?", seq); err != nil {
				return err
			}
		}
		return nil
	}, nil, false); err != nil {
		return err
	}
	for _, seq := range seqs {
		delete(s.rooms.sync, seq)
	}
	return nil
}

func (s *Store) roomEventSync(st roomState, env RoomSyncEventEnvelope, excludeSlot string) ([]RoomSyncRow, error) {
	targets := filterRoomSlots(s.roomOwnerSlots(), excludeSlot)
	if len(targets) == 0 {
		return nil, nil
	}
	now := s.opts.Now()
	if env.ConvID == "" {
		env.ConvID = st.Manifest.ConvID
	}
	if env.ManifestRev == 0 {
		env.ManifestRev = st.Manifest.ManifestRev
	}
	if env.OriginHostID == "" {
		env.OriginHostID = s.roomHostID()
	}
	if env.EventID == "" {
		env.EventID = NormalizeWireEnvelopeID("room-sync:" + env.OriginEventID)
	}
	if env.TS == "" {
		env.TS = stamp(now)
	}
	wireID := env.EventID
	// Legacy clients require exact envelope keys; event_id is opaque. Each
	// per-slot attachment copy below inherits the causal reset suffix.
	env.EventID += ":hop-reset:" + roomResetMetadata(st)
	rows := make([]RoomSyncRow, 0, len(targets))
	attachmentSlots := map[string]bool{}
	for _, slot := range s.attachmentOwnerSlots() {
		attachmentSlots[tuple(slot.DeviceID, slot.SlotID)] = true
	}
	for _, slot := range targets {
		copy := env
		copy.Attachments = append(copy.Attachments[:0:0], env.Attachments...)
		copy.Text = roomAttachmentPlaceholders(env.Text, env.Attachments)
		if !attachmentSlots[tuple(slot.DeviceID, slot.SlotID)] {
			copy.Attachments = nil
		}
		raw, err := MarshalRoomSyncEvent(copy)
		if err != nil {
			return nil, err
		}
		if !envelopePayloadFits(len(raw)) {
			for i := range copy.Attachments {
				copy.Attachments[i].ThumbB64 = ""
			}
			raw, err = MarshalRoomSyncEvent(copy)
			if err != nil {
				return nil, err
			}
			if !envelopePayloadFits(len(raw)) {
				return nil, refusal(AttachmentRejected, "message too large")
			}
		}
		rows = append(rows, RoomSyncRow{
			DeviceID:    slot.DeviceID,
			SlotID:      slot.SlotID,
			EventID:     wireID,
			ConvID:      env.ConvID,
			Kind:        "room_sync_event",
			PayloadJSON: append(json.RawMessage(nil), raw...),
			CreatedAt:   now,
		})
	}
	return rows, nil
}

func (s *Store) roomManifestSync(m RoomManifest, slots []RoomOwnerSlot, excludeSlot string, reset ...roomState) ([]RoomSyncRow, error) {
	targets := filterRoomSlots(slots, excludeSlot)
	if len(targets) == 0 {
		return nil, nil
	}
	id, err := RandomEnvelopeID()
	if err != nil {
		return nil, err
	}
	now := s.opts.Now()
	st := s.rooms.manifests[m.ConvID]
	if len(reset) > 0 {
		st = reset[0]
	}
	raw, err := MarshalRoomSyncManifest(RoomSyncManifestEnvelope{
		EventID:  id + ":hop-reset:" + roomResetMetadata(st),
		Manifest: cloneRoomContent(m),
		TS:       stamp(now),
	})
	if err != nil {
		return nil, err
	}
	rows := make([]RoomSyncRow, 0, len(targets))
	for _, slot := range targets {
		rows = append(rows, RoomSyncRow{
			DeviceID:    slot.DeviceID,
			SlotID:      slot.SlotID,
			EventID:     id,
			ConvID:      m.ConvID,
			Kind:        "room_sync_manifest",
			PayloadJSON: append(json.RawMessage(nil), raw...),
			CreatedAt:   now,
		})
	}
	return rows, nil
}

func (s *Store) roomManifestEcho(m RoomManifest, slotID string) ([]RoomSyncRow, error) {
	if slotID == "" {
		return nil, nil
	}
	for _, slot := range s.roomOwnerSlots() {
		if slot.SlotID == slotID {
			return s.roomManifestSync(m, []RoomOwnerSlot{slot}, "")
		}
	}
	return nil, nil
}

func (s *Store) hasRoomOwnerSlot(want RoomOwnerSlot) bool {
	for _, slot := range s.roomOwnerSlots() {
		if slot.DeviceID == want.DeviceID && slot.SlotID == want.SlotID {
			return true
		}
	}
	return false
}

func filterRoomSlots(slots []RoomOwnerSlot, excludeSlot string) []RoomOwnerSlot {
	if len(slots) == 0 {
		return nil
	}
	seen := map[string]bool{}
	out := make([]RoomOwnerSlot, 0, len(slots))
	for _, slot := range slots {
		if slot.DeviceID == "" || slot.SlotID == "" || (excludeSlot != "" && slot.SlotID == excludeSlot) {
			continue
		}
		if seen[slot.DeviceID] {
			continue
		}
		seen[slot.DeviceID] = true
		out = append(out, slot)
	}
	return out
}

// Reset notifications reuse manifest envelopes without changing their schema.
// Keep the transport ID stable and place optional causal data only in the
// payload's opaque event_id, as with roomEventSync.
func (s *Store) roomResetSync(st roomState) ([]RoomSyncRow, error) {
	return s.roomManifestSync(st.Manifest, s.roomOwnerSlots(), "", st)
}

// Ordered reset IDs from clients carry a Lamport generation in the existing
// opaque control ID. Plain legacy IDs advance the local durable generation.
func nextRoomResetSeq(current int64, id string) int64 {
	at := strings.LastIndex(id, ":rs:")
	if at >= 0 {
		n, err := strconv.ParseInt(id[at+4:], 10, 64)
		if err == nil && n > 0 {
			return n
		}
	}
	return current + 1
}
func roomResetMetadata(st roomState) string {
	raw, _ := json.Marshal([]any{st.ResetSeq, st.ResetEventID, st.PrevResetEventID})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func roomResetNewer(st roomState, id string) bool {
	n := nextRoomResetSeq(st.ResetSeq, id)
	return n > st.ResetSeq || (n == st.ResetSeq && id > st.ResetEventID)
}
