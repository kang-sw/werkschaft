package wsremote

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"time"
)

const (
	roomRetentionWindow = 7 * 24 * time.Hour
	roomEventCap        = 10000
)

// RoomContext supplies lock-free bridge/engine snapshots to the Store.
// Notify wakes the bridge drain and is invoked only after s.mu unlocks.
type RoomContext struct {
	HostID         string
	Binding        func() meshBinding
	OwnerDevice    func(deviceID string) string
	OwnerSlots     func() []RoomOwnerSlot
	PeerHasFeature func(hostID, feature string) bool
	HostLabel      func(hostID string) string
	Notify         func()
}

// RoomSyncRow is an immutable owner carbon-copy outbox entry.
type RoomSyncRow struct {
	Seq                                     int64
	Binding                                 meshBinding
	DeviceID, SlotID, EventID, ConvID, Kind string
	PayloadJSON                             json.RawMessage
	CreatedAt                               time.Time
}

type roomStore struct {
	context   RoomContext
	binding   meshBinding
	bound     bool
	handles   map[string]roomHandle
	manifests map[string]roomState
	events    map[string]roomEventRow
	sync      map[int64]RoomSyncRow
	loops     map[string]*MeshLoopDetector
	signal    chan struct{}
}

type roomState struct {
	Manifest         RoomManifest
	HopCount         int64
	ResetEventID     string
	PrevResetEventID string
	ResetSeq         int64
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

type roomEventRow struct {
	OriginEventID, ConvID, OriginHostID, OriginSession, Role string
	Hop                                                      int64
	Status, StopReason                                       string
	Pending                                                  []InboundRequest
	CreatedAt                                                time.Time
}

// Additive T0 schema; PRAGMA user_version stays 1 so older binaries ignore these tables.
const roomSchema = `
CREATE TABLE IF NOT EXISTS remote_room_reset_order(
 conv_id TEXT PRIMARY KEY, reset_seq INTEGER NOT NULL,
 reset_event_id TEXT NOT NULL DEFAULT '', prev_reset_event_id TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS remote_room_manifests(
 conv_id TEXT PRIMARY KEY, manifest_rev INTEGER NOT NULL, updated_by_device TEXT NOT NULL,
 title TEXT NOT NULL, fanout_mode TEXT NOT NULL, members_json TEXT NOT NULL,
 hop_budget INTEGER NOT NULL, paused INTEGER NOT NULL, hop_count INTEGER NOT NULL,
 reset_event_id TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS remote_room_events(
 origin_event_id TEXT PRIMARY KEY, conv_id TEXT NOT NULL, origin_host_id TEXT NOT NULL,
 origin_session TEXT NOT NULL, role TEXT NOT NULL, hop INTEGER NOT NULL, status TEXT NOT NULL,
 stop_reason TEXT NOT NULL, pending_json TEXT NOT NULL, created_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS remote_room_sync_outbox(
 seq INTEGER PRIMARY KEY AUTOINCREMENT, device_id TEXT NOT NULL, slot_id TEXT NOT NULL,
 event_id TEXT NOT NULL, conv_id TEXT NOT NULL, kind TEXT NOT NULL, payload_json TEXT NOT NULL,
 created_at TEXT NOT NULL, UNIQUE(device_id, event_id));
`

func (s *Store) SetRoomContext(c RoomContext) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rooms.context = c
	s.roomTransferRelease = s.releaseRoomTransferLocked
}

func (s *Store) restoreRooms() error {
	s.rooms = roomStore{
		context:   s.rooms.context,
		manifests: map[string]roomState{},
		events:    map[string]roomEventRow{},
		sync:      map[int64]RoomSyncRow{},
		loops:     map[string]*MeshLoopDetector{},
		signal:    make(chan struct{}, 1),
	}
	ctx := context.Background()
	if _, err := s.conn.ExecContext(ctx, roomSchema); err != nil {
		return err
	}
	if err := s.ensureRoomResetOrder(); err != nil {
		return err
	}
	if err := s.restoreRoomBinding(); err != nil {
		return err
	}
	rows, err := s.conn.QueryContext(ctx, `SELECT m.conv_id,manifest_rev,updated_by_device,title,fanout_mode,members_json,
 hop_budget,paused,hop_count,m.reset_event_id,created_at,updated_at,
 COALESCE(o.reset_seq,0),COALESCE(o.reset_event_id,''),COALESCE(o.prev_reset_event_id,'')
 FROM remote_room_manifests m LEFT JOIN remote_room_reset_order o ON o.conv_id=m.conv_id`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var st roomState
		var membersJSON, created, updated, orderResetID string
		if err = rows.Scan(&st.Manifest.ConvID, &st.Manifest.ManifestRev, &st.Manifest.UpdatedByDevice,
			&st.Manifest.Title, &st.Manifest.FanoutMode, &membersJSON, &st.Manifest.HopBudget,
			&st.Manifest.Paused, &st.HopCount, &st.ResetEventID, &created, &updated, &st.ResetSeq, &orderResetID, &st.PrevResetEventID); err != nil {
			break
		}
		// A room-capable older writer preserves the order table but may change
		// the manifest token. Reconcile that write as a causal successor.
		if st.ResetEventID != orderResetID {
			st.ResetSeq++
			st.PrevResetEventID = orderResetID
		}
		if err = json.Unmarshal([]byte(membersJSON), &st.Manifest.Members); err != nil {
			break
		}
		if st.Manifest.Members == nil {
			st.Manifest.Members = []RoomMember{}
		}
		st.CreatedAt, st.UpdatedAt = parseStamp(created), parseStamp(updated)
		s.rooms.manifests[st.Manifest.ConvID] = st
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return err
	}
	rows, err = s.conn.QueryContext(ctx, "SELECT origin_event_id,conv_id,origin_host_id,origin_session,role,hop,status,stop_reason,pending_json,created_at FROM remote_room_events")
	if err != nil {
		return err
	}
	for rows.Next() {
		var ev roomEventRow
		var pendingJSON, created string
		if err = rows.Scan(&ev.OriginEventID, &ev.ConvID, &ev.OriginHostID, &ev.OriginSession,
			&ev.Role, &ev.Hop, &ev.Status, &ev.StopReason, &pendingJSON, &created); err != nil {
			break
		}
		if pendingJSON != "" {
			if err = json.Unmarshal([]byte(pendingJSON), &ev.Pending); err != nil {
				break
			}
		}
		ev.CreatedAt = parseStamp(created)
		s.rooms.events[ev.OriginEventID] = ev
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return err
	}
	rows, err = s.conn.QueryContext(ctx, "SELECT seq,device_id,slot_id,event_id,conv_id,kind,payload_json,created_at FROM remote_room_sync_outbox ORDER BY seq")
	if err != nil {
		return err
	}
	for rows.Next() {
		var r RoomSyncRow
		var payload, created string
		if err = rows.Scan(&r.Seq, &r.DeviceID, &r.SlotID, &r.EventID, &r.ConvID, &r.Kind, &payload, &created); err != nil {
			break
		}
		r.Binding = s.rooms.binding
		r.PayloadJSON = json.RawMessage(payload)
		r.CreatedAt = parseStamp(created)
		s.rooms.sync[r.Seq] = r
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return err
	}
	if len(s.roomEventRetentionCandidates()) == 0 && len(s.roomSyncExpiredCandidates()) == 0 {
		return nil
	}
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	post, err := s.roomMaintenance(tx)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if post != nil {
		post()
	}
	return nil
}

func cloneRoomState(st roomState) roomState {
	st.Manifest = cloneRoomContent(st.Manifest)
	if st.Manifest.Members == nil {
		st.Manifest.Members = []RoomMember{}
	}
	return st
}

func cloneRoomEvent(ev roomEventRow) roomEventRow {
	if len(ev.Pending) > 0 {
		ev.Pending = append([]InboundRequest(nil), ev.Pending...)
	} else {
		ev.Pending = nil
	}
	return ev
}

func saveRoomState(tx *sql.Tx, state *roomState) error {
	if state == nil {
		return nil
	}
	members := state.Manifest.Members
	if members == nil {
		members = []RoomMember{}
	}
	membersJSON, err := json.Marshal(members)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO remote_room_manifests(
 conv_id,manifest_rev,updated_by_device,title,fanout_mode,members_json,
 hop_budget,paused,hop_count,reset_event_id,created_at,updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(conv_id) DO UPDATE SET
 manifest_rev=excluded.manifest_rev,
 updated_by_device=excluded.updated_by_device,
 title=excluded.title,
 fanout_mode=excluded.fanout_mode,
 members_json=excluded.members_json,
 hop_budget=excluded.hop_budget,
 paused=excluded.paused,
 hop_count=excluded.hop_count,
 reset_event_id=excluded.reset_event_id,
 updated_at=excluded.updated_at`,
		state.Manifest.ConvID, state.Manifest.ManifestRev, state.Manifest.UpdatedByDevice,
		state.Manifest.Title, state.Manifest.FanoutMode, string(membersJSON),
		state.Manifest.HopBudget, state.Manifest.Paused, state.HopCount,
		state.ResetEventID, stamp(state.CreatedAt), stamp(state.UpdatedAt))
	if err == nil && state.ResetSeq > 0 {
		_, err = tx.Exec(`INSERT INTO remote_room_reset_order(conv_id,reset_seq,reset_event_id,prev_reset_event_id) VALUES(?,?,?,?)
 ON CONFLICT(conv_id) DO UPDATE SET reset_seq=excluded.reset_seq,reset_event_id=excluded.reset_event_id,prev_reset_event_id=excluded.prev_reset_event_id
 WHERE excluded.reset_seq >= reset_seq AND (excluded.reset_seq != reset_seq OR excluded.reset_event_id != reset_event_id OR excluded.prev_reset_event_id != prev_reset_event_id)`,
			state.Manifest.ConvID, state.ResetSeq, state.ResetEventID, state.PrevResetEventID)
	}
	return err
}

func saveRoomEvent(tx *sql.Tx, event *roomEventRow) error {
	if event == nil {
		return nil
	}
	pendingJSON := ""
	if len(event.Pending) > 0 {
		raw, err := json.Marshal(event.Pending)
		if err != nil {
			return err
		}
		pendingJSON = string(raw)
	}
	_, err := tx.Exec(`INSERT INTO remote_room_events(
 origin_event_id,conv_id,origin_host_id,origin_session,role,hop,status,stop_reason,pending_json,created_at)
VALUES(?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(origin_event_id) DO UPDATE SET
 conv_id=excluded.conv_id,
 origin_host_id=excluded.origin_host_id,
 origin_session=excluded.origin_session,
 role=excluded.role,
 hop=excluded.hop,
 status=excluded.status,
 stop_reason=excluded.stop_reason,
 pending_json=excluded.pending_json`,
		event.OriginEventID, event.ConvID, event.OriginHostID, event.OriginSession,
		event.Role, event.Hop, event.Status, event.StopReason, pendingJSON, stamp(event.CreatedAt))
	return err
}

// roomWrite commits manifest, event, mesh outbox, and owner sync rows atomically
// via meshWrite and publishes RAM only after commit. Callers hold s.mu and must
// invoke RoomContext.Notify only after unlocking.
func (s *Store) roomWrite(state *roomState, event *roomEventRow, mesh []MeshOutboxRow, sync []RoomSyncRow) error {
	if state == nil && event == nil && len(mesh) == 0 && len(sync) == 0 {
		return nil
	}
	now := s.opts.Now()
	var st roomState
	var stPtr *roomState
	if state != nil {
		st = cloneRoomState(*state)
		if st.CreatedAt.IsZero() {
			if prior, ok := s.rooms.manifests[st.Manifest.ConvID]; ok && !prior.CreatedAt.IsZero() {
				st.CreatedAt = prior.CreatedAt
			} else {
				st.CreatedAt = now
			}
		}
		if st.UpdatedAt.IsZero() {
			st.UpdatedAt = now
		}
		stPtr = &st
	}
	var ev roomEventRow
	var evPtr *roomEventRow
	if event != nil {
		ev = cloneRoomEvent(*event)
		for i := range ev.Pending {
			ev.Pending[i].RoomBinding = s.rooms.binding
		}
		if ev.CreatedAt.IsZero() {
			ev.CreatedAt = now
		}
		evPtr = &ev
	}
	var addedSync []RoomSyncRow
	err := s.meshWrite(func(tx *sql.Tx) error {
		if err := saveRoomState(tx, stPtr); err != nil {
			return err
		}
		if err := saveRoomEvent(tx, evPtr); err != nil {
			return err
		}
		for _, r := range sync {
			r.Binding = s.rooms.binding
			if r.CreatedAt.IsZero() {
				r.CreatedAt = now
			}
			r.PayloadJSON = append(json.RawMessage(nil), r.PayloadJSON...)
			res, err := tx.Exec(
				"INSERT OR IGNORE INTO remote_room_sync_outbox(device_id,slot_id,event_id,conv_id,kind,payload_json,created_at) VALUES(?,?,?,?,?,?,?)",
				r.DeviceID, r.SlotID, r.EventID, r.ConvID, r.Kind, string(r.PayloadJSON), stamp(r.CreatedAt))
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n > 0 {
				r.Seq, err = res.LastInsertId()
				if err != nil {
					return err
				}
				addedSync = append(addedSync, r)
			}
		}
		return nil
	}, mesh, false)
	if err != nil {
		return err
	}
	if stPtr != nil {
		if s.rooms.manifests == nil {
			s.rooms.manifests = map[string]roomState{}
		}
		s.rooms.manifests[st.Manifest.ConvID] = st
	}
	if evPtr != nil {
		if s.rooms.events == nil {
			s.rooms.events = map[string]roomEventRow{}
		}
		s.rooms.events[ev.OriginEventID] = ev
	}
	if len(addedSync) > 0 {
		if s.rooms.sync == nil {
			s.rooms.sync = map[int64]RoomSyncRow{}
		}
		for _, r := range addedSync {
			s.rooms.sync[r.Seq] = r
		}
		s.roomSignal()
	}
	return nil
}

func (s *Store) roomSignal() {
	if s.rooms.signal == nil {
		return
	}
	select {
	case s.rooms.signal <- struct{}{}:
	default:
	}
}

func (s *Store) notifyRoomSync() {
	s.mu.Lock()
	notify := s.rooms.context.Notify
	s.mu.Unlock()
	if notify != nil {
		notify()
	}
}

func (s *Store) roomLoop(convID string) *MeshLoopDetector {
	if s.rooms.loops == nil {
		s.rooms.loops = map[string]*MeshLoopDetector{}
	}
	d := s.rooms.loops[convID]
	if d == nil {
		d = NewMeshLoopDetector(s.opts.Now)
		s.rooms.loops[convID] = d
	}
	return d
}

func (s *Store) roomOwnerSlots() []RoomOwnerSlot {
	if s.rooms.context.OwnerSlots == nil {
		return nil
	}
	return s.rooms.context.OwnerSlots()
}

func (s *Store) roomHostLabel(host string) string {
	if s.rooms.context.HostLabel != nil {
		if label := s.rooms.context.HostLabel(host); label != "" {
			return label
		}
	}
	return host
}

func (s *Store) roomHostID() string {
	if s.rooms.context.HostID != "" {
		return s.rooms.context.HostID
	}
	return s.mesh.context.HostID
}

func (s *Store) roomMeshRow(host, session, id string, payload MeshPayload) (MeshOutboxRow, error) {
	now := s.opts.Now()
	if payload.V == 0 {
		payload.V = 1
	}
	if payload.SentAt == "" {
		payload.SentAt = stamp(now)
	}
	wire, err := EncodeMeshPayload(payload)
	if err != nil {
		return MeshOutboxRow{}, err
	}
	if !MeshSealedPayloadFits(len(wire)) {
		return MeshOutboxRow{}, refusal(InvalidRequest, "message too large for the agent mesh")
	}
	if id == "" {
		id, err = NewMeshMailID()
		if err != nil {
			return MeshOutboxRow{}, err
		}
	}
	return MeshOutboxRow{
		Kind:           payload.Kind,
		MailID:         id,
		Handle:         "",
		SessionReplyID: session,
		PeerHostID:     host,
		PeerSessionID:  "",
		PayloadJSON:    wire,
		State:          "pending",
		PauseGen:       s.meshPauseGen(),
		CreatedAt:      now,
	}, nil
}

// roomMaintenance prunes expired/over-cap non-pending room events and expired
// room sync rows inside an active write transaction. It is nil-safe before
// restoreRooms (including during restoreMesh and legacy Store fixtures).
func (s *Store) roomMaintenance(tx *sql.Tx) (func(), error) {
	if s.rooms.events == nil && s.rooms.sync == nil {
		return nil, nil
	}
	events := s.roomEventRetentionCandidates()
	syncSeqs := s.roomSyncExpiredCandidates()
	if len(events) == 0 && len(syncSeqs) == 0 {
		return nil, nil
	}
	for _, id := range events {
		if _, err := tx.Exec("DELETE FROM remote_room_events WHERE origin_event_id=?", id); err != nil {
			return nil, err
		}
	}
	for _, seq := range syncSeqs {
		if _, err := tx.Exec("DELETE FROM remote_room_sync_outbox WHERE seq=?", seq); err != nil {
			return nil, err
		}
	}
	return func() {
		for _, id := range events {
			delete(s.rooms.events, id)
		}
		for _, seq := range syncSeqs {
			delete(s.rooms.sync, seq)
		}
	}, nil
}

func (s *Store) roomEventRetentionCandidates() []string {
	if len(s.rooms.events) == 0 {
		return nil
	}
	keys := make([]string, 0, len(s.rooms.events))
	for id, ev := range s.rooms.events {
		if len(ev.Pending) > 0 {
			continue
		}
		keys = append(keys, id)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := s.rooms.events[keys[i]].CreatedAt, s.rooms.events[keys[j]].CreatedAt
		if a.Equal(b) {
			return keys[i] < keys[j]
		}
		return a.After(b)
	})
	cutoff := s.opts.Now().Add(-roomRetentionWindow)
	var out []string
	for i, id := range keys {
		// Control dedupe must cover the mesh replay window even under row-cap pressure.
		ev := s.rooms.events[id]
		if ev.Role == "control" && !ev.CreatedAt.Before(cutoff) {
			continue
		}
		if i >= roomEventCap || ev.CreatedAt.Before(cutoff) {
			out = append(out, id)
		}
	}
	return out
}

func (s *Store) roomSyncExpiredCandidates() []int64 {
	if len(s.rooms.sync) == 0 {
		return nil
	}
	cutoff := s.opts.Now().Add(-roomRetentionWindow)
	var out []int64
	for seq, r := range s.rooms.sync {
		if r.CreatedAt.Before(cutoff) {
			out = append(out, seq)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
