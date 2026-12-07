package wsremote

import (
	"context"
	"errors"
	"strings"
)

func roomMemberAt(m RoomManifest, host, session string) (RoomMember, bool) {
	for _, member := range m.Members {
		if member.HostID == host && member.SessionReplyID == session {
			return member, true
		}
	}
	return RoomMember{}, false
}

func roomDelivery(m RoomManifest, id, sender, text, target string) InboundRequest {
	labels := make([]string, 0, len(m.Members))
	for _, member := range m.Members {
		labels = append(labels, member.Label)
	}
	return InboundRequest{ClientID: RoomClientID, ConvID: m.ConvID, EventID: id,
		SessionReplyID: target, ConvKind: Group, RoomTitle: m.Title,
		Sender: sender, Members: strings.Join(labels, ", "), Content: text}
}

func (s *Store) roomEdge(host, session string, member RoomMember) MeshEdge {
	return MeshEdge{Src: MeshEndpoint{host, session}, Dst: MeshEndpoint{member.HostID, member.SessionReplyID}}
}

// The gate and context callbacks are immutable snapshots: these calls do not
// enter the bridge, classify live sessions, or perform network work.
func (s *Store) roomLocalAllowed(session string) error {
	if s.mesh.gate == nil {
		return refusal(MeshDisabled, "agent mesh is disabled on this server")
	}
	return s.mesh.gate.LocalAllowed(session)
}
func roomMeshPaused(err error) bool {
	var remote *Error
	return errors.As(err, &remote) && remote.Code == MeshPaused
}

// sendRoomLocked stages the entire origin outcome before publishing any of it.
// Mailbox admission and bridge notification run only after the caller unlocks.
func (s *Store) sendRoomLocked(p PeerRecord, text, kind string) error {
	if kind == "system_notice" {
		if s.opts.Logf != nil {
			s.opts.Logf("remote room system notice suppressed")
		}
		return nil
	}
	state := s.rooms.manifests[p.ConvID]
	m := state.Manifest
	host := s.roomHostID()
	sender, member := roomMemberAt(m, host, p.SessionReplyID)
	if !member {
		return refusal(PeerUnavailable, "this session is not a member of the daemon-driven room")
	}
	recipients := make([]RoomMember, 0, len(m.Members))
	hasRemote := false
	for _, target := range m.Members {
		if target.Muted || target.HostID == host && target.SessionReplyID == p.SessionReplyID {
			continue
		}
		recipients = append(recipients, target)
		hasRemote = hasRemote || target.HostID != host
	}
	if hasRemote && strings.Contains(text, "<ws:attach") {
		return refusal(InvalidRequest, "attachments are not yet supported in daemon-driven group rooms with members on other servers")
	}
	id, err := NewMeshMailID()
	if err != nil {
		return err
	}
	hop := state.HopCount + 1
	ev := RoomEvent{OriginEventID: id, ConvID: m.ConvID, FromSession: p.SessionReplyID,
		FromLabel: sender.Label, Text: text, Hop: hop, ResetEventID: state.ResetEventID, Manifest: m}
	payload := MeshPayload{V: 1, Kind: "room_event", SentAt: stamp(s.opts.Now()), RoomEvent: &ev}
	wire, err := EncodeMeshPayload(payload)
	if err != nil {
		return err
	}
	if !MeshSealedPayloadFits(len(wire)) {
		return refusal(InvalidRequest, "message too large for the agent mesh")
	}
	reason := ""
	allowed := recipients
	localErr := s.roomLocalAllowed(p.SessionReplyID)
	if m.Paused || roomMeshPaused(localErr) {
		reason, allowed = RoomStopPaused, nil
	} else {
		if hasRemote && localErr != nil {
			reason = RoomStopMeshUnavailable
			allowed = nil
			for _, target := range recipients {
				if target.HostID == host {
					allowed = append(allowed, target)
				}
			}
		}
		if len(allowed) > 0 && m.HopBudget > 0 && hop > m.HopBudget {
			reason, allowed = RoomStopHopLimit, nil
		}
	}
	detector := s.roomLoop(m.ConvID)
	var tripEdges []MeshEdge
	if len(allowed) > 0 {
		for _, target := range allowed {
			edge := s.roomEdge(host, p.SessionReplyID, target)
			verdict := detector.Check(edge, text)
			if verdict.Refused {
				reason = RoomStopLoopBreaker
				if verdict.Tripped {
					tripEdges = append(tripEdges, edge)
				}
			}
		}
		if reason == RoomStopLoopBreaker {
			allowed = nil
		}
	}
	skipped := []string{}
	skippedSet := map[string]bool{}
	hosts := map[string]bool{}
	pending := []InboundRequest{}
	observed := []MeshEdge{}
	for _, target := range allowed {
		if target.HostID != host {
			supported := s.rooms.context.PeerHasFeature != nil && s.rooms.context.PeerHasFeature(target.HostID, "daemon_room_fanout")
			if !supported || s.mesh.gate == nil || s.mesh.gate.PeerAllowed(target.HostID) != nil {
				if !skippedSet[target.HostID] {
					skippedSet[target.HostID] = true
					skipped = append(skipped, s.roomHostLabel(target.HostID))
				}
				reason = RoomStopPeerUnsupported
				continue
			}
			hosts[target.HostID] = true
		} else {
			pending = append(pending, roomDelivery(m, id, sender.Label, text, target.SessionReplyID))
		}
		observed = append(observed, s.roomEdge(host, p.SessionReplyID, target))
	}
	meshRows := []MeshOutboxRow{}
	for remote := range hosts {
		row, e := s.roomMeshRow(remote, p.SessionReplyID, id, payload)
		if e != nil {
			return e
		}
		meshRows = append(meshRows, row)
	}
	forwarded := len(observed) > 0
	event := roomEventRow{OriginEventID: id, ConvID: m.ConvID, OriginHostID: host,
		OriginSession: p.SessionReplyID, Role: "agent", Hop: hop, Status: "stopped",
		StopReason: reason, Pending: pending, CreatedAt: s.opts.Now()}
	if forwarded {
		event.Status = "fanned_out"
		state.HopCount = hop
	}
	state.UpdatedAt = s.opts.Now()
	syncRows, err := s.roomEventSync(state, RoomSyncEventEnvelope{OriginEventID: id,
		ConvID: m.ConvID, Role: "agent", OriginHostID: host, SessionReplyID: p.SessionReplyID,
		SenderLabel: sender.Label, Text: text, Hop: hop, ManifestRev: m.ManifestRev,
		ForwardingStopped: !forwarded, StopReason: reason, SkippedHosts: skipped}, "")
	if err != nil {
		return err
	}
	if err = s.roomWrite(&state, &event, meshRows, syncRows); err != nil {
		return err
	}
	// A rolled-back transaction must not count as a loop observation.
	for _, edge := range tripEdges {
		detector.Record(edge, text)
	}
	for _, edge := range observed {
		detector.Record(edge, text)
	}
	return nil
}

// finishRoomSend attempts immediate local sibling delivery and wakes the bridge
// after the origin event has already committed. A transient local enqueue error
// is logged and retried independently by the bridge actor rather than turning an
// accepted room send into a caller-visible failure that would duplicate fan-out.
func (s *Store) finishRoomSend() {
	if err := s.DeliverPendingRoomLocal(context.Background()); err != nil && s.opts.Logf != nil {
		s.opts.Logf("remote room local delivery deferred for retry: %v", err)
	}
	s.mu.Lock()
	notify := s.rooms.context.Notify
	s.mu.Unlock()
	if notify != nil {
		notify()
	}
}
