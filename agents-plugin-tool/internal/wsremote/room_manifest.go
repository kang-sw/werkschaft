package wsremote

import (
	"sort"
	"unicode/utf8"
)

func (s *Store) RoomManifest(convID string) (RoomManifest, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.syncRoomBindingLocked() != nil {
		return RoomManifest{}, false
	}
	st, ok := s.rooms.manifests[convID]
	if !ok {
		return RoomManifest{}, false
	}
	return cloneRoomContent(st.Manifest), true
}

func roomRemoteHosts(localHost string, manifests ...RoomManifest) []string {
	seen := map[string]bool{}
	var hosts []string
	for _, m := range manifests {
		for _, member := range m.Members {
			if member.HostID == "" || member.HostID == localHost || seen[member.HostID] {
				continue
			}
			seen[member.HostID] = true
			hosts = append(hosts, member.HostID)
		}
	}
	sort.Strings(hosts)
	return hosts
}

// UpsertRoomManifest applies a device-authored manifest by Decision 11 LWW.
// Newer manifests replicate via mesh to (old ∪ new) remote member hosts and
// echo room_sync_manifest to other owner slots. Lower-or-equal candidates are
// dropped and answered with the current manifest to fromSlot when it is an owner slot.
func (s *Store) UpsertRoomManifest(fromSlot string, m RoomManifest) error {
	if m.Validate() != nil {
		return refusal(InvalidRequest, "invalid room manifest")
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
	cur, exists := s.rooms.manifests[m.ConvID]
	if exists && !RoomManifestNewer(m, cur.Manifest) {
		syncRows, err := s.roomManifestEcho(cur.Manifest, fromSlot)
		if err != nil || len(syncRows) == 0 {
			return err
		}
		if err := s.roomWrite(nil, nil, nil, syncRows); err != nil {
			return err
		}
		notify = s.rooms.context.Notify
		return nil
	}
	now := s.opts.Now()
	next := roomState{
		Manifest:  cloneRoomContent(m),
		CreatedAt: now,
		UpdatedAt: now,
	}
	hosts := []string{}
	if exists {
		next.HopCount = cur.HopCount
		next.ResetEventID = cur.ResetEventID
		next.ResetSeq = cur.ResetSeq
		next.PrevResetEventID = cur.PrevResetEventID
		next.CreatedAt = cur.CreatedAt
		hosts = roomRemoteHosts(s.roomHostID(), cur.Manifest, next.Manifest)
	} else {
		hosts = roomRemoteHosts(s.roomHostID(), next.Manifest)
	}
	meshRows := make([]MeshOutboxRow, 0, len(hosts))
	for _, host := range hosts {
		manifestCopy := cloneRoomContent(next.Manifest)
		row, err := s.roomMeshRow(host, "", "", MeshPayload{
			V: 1, Kind: "room_manifest", SentAt: stamp(now), Manifest: &manifestCopy,
		})
		if err != nil {
			return err
		}
		meshRows = append(meshRows, row)
	}
	syncRows, err := s.roomManifestSync(next.Manifest, s.roomOwnerSlots(), fromSlot)
	if err != nil {
		return err
	}
	if err := s.roomWrite(&next, nil, meshRows, syncRows); err != nil {
		return err
	}
	if len(syncRows) > 0 {
		notify = s.rooms.context.Notify
	}
	return nil
}

// AdmitRoomManifest applies a mesh-replicated manifest when srcHost belongs to
// either the stored or candidate manifest. It never re-replicates or broadcasts
// to other slots; lower-or-equal candidates echo the stored manifest to
// m.UpdatedByDevice when that slot is an owner slot here.
func (s *Store) AdmitRoomManifest(srcHost string, m RoomManifest) error {
	if !meshHostPattern.MatchString(srcHost) || m.Validate() != nil {
		return refusal(InvalidRequest, "invalid room manifest")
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
	cur, exists := s.rooms.manifests[m.ConvID]
	if !roomContainsHost(m, srcHost) && (!exists || !roomContainsHost(cur.Manifest, srcHost)) {
		return nil
	}
	if exists && !RoomManifestNewer(m, cur.Manifest) {
		syncRows, err := s.roomManifestEcho(cur.Manifest, m.UpdatedByDevice)
		if err != nil || len(syncRows) == 0 {
			return err
		}
		if err := s.roomWrite(nil, nil, nil, syncRows); err != nil {
			return err
		}
		notify = s.rooms.context.Notify
		return nil
	}
	now := s.opts.Now()
	next := roomState{
		Manifest:  cloneRoomContent(m),
		CreatedAt: now,
		UpdatedAt: now,
	}
	if exists {
		next.HopCount = cur.HopCount
		next.ResetEventID = cur.ResetEventID
		next.ResetSeq = cur.ResetSeq
		next.PrevResetEventID = cur.PrevResetEventID
		next.CreatedAt = cur.CreatedAt
	}
	return s.roomWrite(&next, nil, nil, nil)
}

func roomManifestEmpty(m RoomManifest) bool {
	return m.ConvID == "" && m.ManifestRev == 0 && m.UpdatedByDevice == "" &&
		m.Title == "" && m.FanoutMode == "" && len(m.Members) == 0 && m.HopBudget == 0 && !m.Paused
}

// ApplyRoomControl handles device-authored pause, resume, and reset_hops.
// Device reset_hops envelopes omit manifest; the stored manifest is resolved
// under lock before replicating room_control via mesh.
func (s *Store) ApplyRoomControl(fromSlot string, c RoomControl) error {
	if !roomIDPattern.MatchString(c.ConvID) || !roomIDPattern.MatchString(c.ControlID) || !roomAction(c.Action) {
		return refusal(InvalidRequest, "invalid room control")
	}
	if c.Action == "reset_hops" {
		if !roomManifestEmpty(c.Manifest) && c.Validate() != nil {
			return refusal(InvalidRequest, "invalid room control")
		}
	} else if c.Validate() != nil {
		return refusal(InvalidRequest, "invalid room control")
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
	if _, duplicate := s.rooms.events[c.ControlID]; duplicate {
		return nil
	}
	ev := roomEventRow{OriginEventID: c.ControlID, ConvID: c.ConvID, Role: "control", Status: "control", CreatedAt: s.opts.Now()}
	now := s.opts.Now()
	cur, exists := s.rooms.manifests[c.ConvID]
	if c.Action == "reset_hops" {
		if !exists {
			return nil
		}
		if cur.ResetEventID == c.ControlID || !roomResetNewer(cur, c.ControlID) {
			return nil
		}
		next := cloneRoomState(cur)
		next.HopCount = 0
		next.PrevResetEventID = next.ResetEventID
		next.ResetEventID = c.ControlID
		next.ResetSeq = nextRoomResetSeq(cur.ResetSeq, c.ControlID)
		next.UpdatedAt = now
		hosts := roomRemoteHosts(s.roomHostID(), next.Manifest)
		meshRows := make([]MeshOutboxRow, 0, len(hosts))
		for _, host := range hosts {
			ctrl := RoomControl{
				ConvID:    c.ConvID,
				Action:    c.Action,
				ControlID: c.ControlID,
				Manifest:  cloneRoomContent(next.Manifest),
			}
			row, err := s.roomMeshRow(host, "", "", MeshPayload{
				V: 1, Kind: "room_control", SentAt: stamp(now), Control: &ctrl,
			})
			if err != nil {
				return err
			}
			meshRows = append(meshRows, row)
		}
		syncRows, err := s.roomResetSync(next)
		if err != nil {
			return err
		}
		if err := s.roomWrite(&next, &ev, meshRows, syncRows); err != nil {
			return err
		}
		s.roomLoop(c.ConvID).ResetAll()
		notify = s.rooms.context.Notify
		return nil
	}
	if exists && !RoomManifestNewer(c.Manifest, cur.Manifest) {
		syncRows, err := s.roomManifestEcho(cur.Manifest, fromSlot)
		if err != nil || len(syncRows) == 0 {
			return err
		}
		if err := s.roomWrite(nil, nil, nil, syncRows); err != nil {
			return err
		}
		notify = s.rooms.context.Notify
		return nil
	}
	next := roomState{
		Manifest:  cloneRoomContent(c.Manifest),
		CreatedAt: now,
		UpdatedAt: now,
	}
	var hosts []string
	if exists {
		next.HopCount = cur.HopCount
		next.ResetEventID = cur.ResetEventID
		next.ResetSeq = cur.ResetSeq
		next.PrevResetEventID = cur.PrevResetEventID
		next.CreatedAt = cur.CreatedAt
		hosts = roomRemoteHosts(s.roomHostID(), cur.Manifest, next.Manifest)
	} else {
		hosts = roomRemoteHosts(s.roomHostID(), next.Manifest)
	}
	meshRows := make([]MeshOutboxRow, 0, len(hosts))
	for _, host := range hosts {
		ctrl := RoomControl{
			ConvID:    c.ConvID,
			Action:    c.Action,
			ControlID: c.ControlID,
			Manifest:  cloneRoomContent(next.Manifest),
		}
		row, err := s.roomMeshRow(host, "", "", MeshPayload{
			V: 1, Kind: "room_control", SentAt: stamp(now), Control: &ctrl,
		})
		if err != nil {
			return err
		}
		meshRows = append(meshRows, row)
	}
	syncRows, err := s.roomManifestSync(next.Manifest, s.roomOwnerSlots(), fromSlot)
	if err != nil {
		return err
	}
	if err := s.roomWrite(&next, &ev, meshRows, syncRows); err != nil {
		return err
	}
	if c.Action == "resume" {
		s.roomLoop(c.ConvID).ResetAll()
	}
	if len(syncRows) > 0 {
		notify = s.rooms.context.Notify
	}
	return nil
}

// AdmitRoomControl applies the embedded manifest by LWW (never re-replicating),
// then authorizes the control action against the resulting stored manifest.
func (s *Store) AdmitRoomControl(srcHost string, c RoomControl) error {
	if !meshHostPattern.MatchString(srcHost) || c.Validate() != nil {
		return refusal(InvalidRequest, "invalid room control")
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
	cur, exists := s.rooms.manifests[c.ConvID]
	if !roomContainsHost(c.Manifest, srcHost) && (!exists || !roomContainsHost(cur.Manifest, srcHost)) {
		return nil
	}
	if _, duplicate := s.rooms.events[c.ControlID]; duplicate {
		return nil
	}
	ev := roomEventRow{OriginEventID: c.ControlID, ConvID: c.ConvID, Role: "control", Status: "control", CreatedAt: s.opts.Now()}
	now := s.opts.Now()
	next := roomState{}
	if exists {
		next = cloneRoomState(cur)
	}
	manifestChanged := false
	stateChanged := false
	var syncRows []RoomSyncRow
	if !exists || RoomManifestNewer(c.Manifest, cur.Manifest) {
		next.Manifest = cloneRoomContent(c.Manifest)
		if !exists {
			next.CreatedAt = now
		}
		next.UpdatedAt = now
		manifestChanged = true
		stateChanged = true
	} else if c.Action != "reset_hops" || RoomManifestNewer(cur.Manifest, c.Manifest) {
		var err error
		syncRows, err = s.roomManifestEcho(cur.Manifest, c.Manifest.UpdatedByDevice)
		if err != nil {
			return err
		}
	}
	resetLoop := false
	if roomContainsHost(next.Manifest, srcHost) {
		switch c.Action {
		case "reset_hops":
			if next.ResetEventID != c.ControlID && roomResetNewer(next, c.ControlID) {
				next.HopCount = 0
				next.PrevResetEventID = next.ResetEventID
				next.ResetEventID = c.ControlID
				next.ResetSeq = nextRoomResetSeq(cur.ResetSeq, c.ControlID)
				next.UpdatedAt = now
				stateChanged = true
				resetLoop = true
			}
		case "resume":
			if !next.Manifest.Paused && (manifestChanged || !RoomManifestNewer(next.Manifest, c.Manifest)) {
				resetLoop = true
			}
		}
	}
	if c.Action == "reset_hops" && stateChanged {
		rows, err := s.roomResetSync(next)
		if err != nil {
			return err
		}
		syncRows = append(syncRows, rows...)
	}
	var stPtr *roomState
	if stateChanged {
		stPtr = &next
	}
	if roomContainsHost(next.Manifest, srcHost) || stPtr != nil || len(syncRows) > 0 {
		if err := s.roomWrite(stPtr, &ev, nil, syncRows); err != nil {
			return err
		}
	}
	if resetLoop {
		s.roomLoop(c.ConvID).ResetAll()
	}
	if len(syncRows) > 0 {
		notify = s.rooms.context.Notify
	}
	return nil
}

// RoomHumanMessage records one owner human message per event_id in a daemon
// room, resets room hop accounting and loop state, and echoes a display-only
// human sync event to every owner slot except fromSlot.
func (s *Store) RoomHumanMessage(fromSlot string, m MessageEnvelope) error {
	if !validOptionalAttachments(m.Attachments) || !roomIDPattern.MatchString(m.EventID) || !roomIDPattern.MatchString(m.ConvID) ||
		!utf8.ValidString(m.Sender) || !utf8.ValidString(m.Text) ||
		(m.ConvKind != "" && m.ConvKind != Group) {
		return refusal(InvalidRequest, "invalid room human message")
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
	cur, exists := s.rooms.manifests[m.ConvID]
	if !exists || cur.Manifest.FanoutMode != RoomFanoutDaemon {
		return nil
	}
	if _, dup := s.rooms.events[m.EventID]; dup {
		return nil
	}
	now := s.opts.Now()
	next := cloneRoomState(cur)
	next.HopCount = 0
	next.PrevResetEventID = next.ResetEventID
	next.ResetEventID = m.EventID
	next.ResetSeq = cur.ResetSeq + 1
	next.UpdatedAt = now
	host := s.roomHostID()
	ev := roomEventRow{
		OriginEventID: m.EventID,
		ConvID:        m.ConvID,
		OriginHostID:  host,
		OriginSession: "",
		Role:          "human",
		Hop:           0,
		Status:        "human",
		StopReason:    "",
		CreatedAt:     now,
	}
	syncRows, err := s.roomEventSync(next, RoomSyncEventEnvelope{
		Attachments:    m.Attachments,
		OriginEventID:  m.EventID,
		ConvID:         m.ConvID,
		Role:           "human",
		OriginHostID:   host,
		SessionReplyID: "",
		SenderLabel:    m.Sender,
		Text:           m.Text,
		Hop:            0,
		ManifestRev:    next.Manifest.ManifestRev,
		SkippedHosts:   []string{},
		TS:             stamp(now),
	}, fromSlot)
	if err != nil {
		return err
	}
	if err := s.roomWrite(&next, &ev, nil, syncRows); err != nil {
		return err
	}
	s.roomLoop(m.ConvID).ResetAll()
	if len(syncRows) > 0 {
		notify = s.rooms.context.Notify
	}
	return nil
}
