package wsremote

import (
	"context"
	"errors"
	"strings"

	"github.com/kang-sw/devenv/internal/wsattach"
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
	return s.sendRoomEventLocked(p, text, kind, nil)
}

type roomAttachmentDelivery struct {
	original    string
	descriptors []wsattach.Descriptor
	bound       []TransferRecipient
	transfer    *transferRecord
}

func (s *Store) sendRoomEventLocked(p PeerRecord, text, kind string, attachments *roomAttachmentDelivery) error {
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
	if !member && attachments == nil {
		return refusal(PeerUnavailable, "this session is not a member of the daemon-driven room")
	}
	recipients := make([]RoomMember, 0, len(m.Members))
	hasRemote := false
	for _, target := range m.Members {
		if target.Muted || target.HostID == host && target.SessionReplyID == p.SessionReplyID {
			continue
		}
		if attachments != nil && target.HostID != host && !roomBoundRecipient(attachments.bound, target) {
			continue
		}
		recipients = append(recipients, target)
		hasRemote = hasRemote || target.HostID != host
	}
	if attachments == nil && hasRemote && wsattach.HasTags(text) {
		return refusal(AttachmentUnavailable, "use attachment-aware delivery for room attachments")
	}
	id, err := NewMeshMailID()
	if err != nil {
		return err
	}
	if attachments != nil && attachments.transfer != nil {
		id = attachments.transfer.ID
	}
	if sender.Label == "" {
		sender.Label = p.SessionReplyID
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
	loopText := text
	if attachments != nil {
		loopText = attachments.original
	}
	detector := s.roomLoop(m.ConvID)
	var tripEdges []MeshEdge
	if len(allowed) > 0 {
		for _, target := range allowed {
			edge := s.roomEdge(host, p.SessionReplyID, target)
			verdict := detector.Check(edge, loopText)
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
	// Attachment release always admits same-host siblings, including when the
	// remote forwarding gate stopped the room.
	if attachments != nil {
		for _, target := range recipients {
			if target.HostID == host {
				pending = append(pending, roomDelivery(m, id, sender.Label, attachments.original, target.SessionReplyID))
			}
		}
	}
	delivered := map[string]bool{}
	observed := []MeshEdge{}
	for _, target := range allowed {
		if target.HostID != host {
			supported := s.rooms.context.PeerHasFeature != nil && s.rooms.context.PeerHasFeature(target.HostID, "daemon_room_fanout")
			if attachments != nil && (s.rooms.context.PeerHasFeature == nil || !s.rooms.context.PeerHasFeature(target.HostID, "attachments")) {
				supported = false
			}
			if !supported || s.mesh.gate == nil || s.mesh.gate.PeerAllowed(target.HostID) != nil {
				if !skippedSet[target.HostID] {
					skippedSet[target.HostID] = true
					skipped = append(skipped, s.roomHostLabel(target.HostID))
				}
				reason = RoomStopPeerUnsupported
				continue
			}
			hosts[target.HostID] = true
		} else if attachments == nil {
			pending = append(pending, roomDelivery(m, id, sender.Label, text, target.SessionReplyID))
		}
		delivered[tuple(target.HostID, target.SessionReplyID)] = true
		observed = append(observed, s.roomEdge(host, p.SessionReplyID, target))
	}
	meshRows := []MeshOutboxRow{}
	for remote := range hosts {
		remotePayload := payload
		if attachments != nil {
			remoteEvent := ev
			remoteEvent.Attachments = append([]wsattach.Descriptor(nil), attachments.descriptors...)
			for _, target := range recipients {
				if target.HostID == remote && delivered[tuple(target.HostID, target.SessionReplyID)] {
					remoteEvent.AttachmentRecipients = append(remoteEvent.AttachmentRecipients, RoomAttachmentRecipient{target.HostID, target.SessionReplyID})
				}
			}
			remotePayload.RoomEvent = &remoteEvent
		}
		row, e := s.roomMeshRow(remote, p.SessionReplyID, id, remotePayload)
		if e != nil && attachments != nil {
			for i := range remotePayload.RoomEvent.Attachments {
				remotePayload.RoomEvent.Attachments[i].ThumbB64 = ""
			}
			row, e = s.roomMeshRow(remote, p.SessionReplyID, id, remotePayload)
		}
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
	syncText := text
	var descriptors []wsattach.Descriptor
	if attachments != nil {
		descriptors = attachments.descriptors
		if len(descriptors) == 0 {
			syncText = attachments.original
		}
		if attachments.transfer != nil {
			t := attachments.transfer
			t.Skipped = nil
			for _, r := range t.Recipients {
				if !delivered[tuple(r.HostID, r.SessionReplyID)] {
					t.Skipped = append(t.Skipped, TransferSkipped{HostID: r.HostID, HostLabel: r.HostLabel, SessionReplyID: r.SessionReplyID})
					if !skippedSet[r.HostID] {
						skippedSet[r.HostID] = true
						skipped = append(skipped, r.HostLabel)
					}
				}
			}
			if len(t.Skipped) > 0 && reason == "" {
				reason = RoomStopPeerUnsupported
				event.StopReason = reason
			}
			t.Reason, t.Status = reason, "delivered"
		}
	}
	stopped := !forwarded
	if attachments != nil && attachments.transfer != nil && len(attachments.bound) > 0 && len(hosts) == 0 {
		stopped = true
	}
	syncRows, err := s.roomEventSync(state, RoomSyncEventEnvelope{OriginEventID: id, Attachments: descriptors,
		ConvID: m.ConvID, Role: "agent", OriginHostID: host, SessionReplyID: p.SessionReplyID,
		SenderLabel: sender.Label, Text: syncText, Hop: hop, ManifestRev: m.ManifestRev,
		ForwardingStopped: stopped, StopReason: reason, SkippedHosts: skipped}, "")
	if err != nil {
		return err
	}
	if attachments != nil && attachments.transfer != nil {
		err = s.commitRoomTransferLocked(*attachments.transfer, state, event, meshRows, syncRows)
	} else {
		err = s.roomWrite(&state, &event, meshRows, syncRows)
	}
	if err != nil {
		return err
	}
	// A rolled-back transaction must not count as a loop observation.
	for _, edge := range tripEdges {
		detector.Record(edge, loopText)
	}
	for _, edge := range observed {
		detector.Record(edge, loopText)
	}
	// Async attachment release retains its sender-notice outcome contract.
	if attachments == nil && len(pending) == 0 && len(meshRows) == 0 {
		switch reason {
		case RoomStopMeshUnavailable:
			return refusal(PeerUnavailable, "room send stopped: "+reason+"; enable agent mesh on this server")
		case RoomStopPeerUnsupported:
			return refusal(PeerUnavailable, "room send stopped: "+reason+"; check mesh access and daemon room support on peers: "+strings.Join(skipped, ", "))
		}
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
