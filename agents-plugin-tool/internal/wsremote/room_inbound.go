package wsremote

import (
	"context"
	"errors"
	"sort"
)

// AdmitRoomEvent is a terminal mesh admission, never an origin fan-out. Its
// exact local requests survive changes to the room while an enqueue retries.
func (s *Store) AdmitRoomEvent(ctx context.Context, srcHost string, ev RoomEvent) error {
	if !meshHostPattern.MatchString(srcHost) || ev.Validate() != nil {
		return refusal(InvalidRequest, "invalid room event")
	}
	if len(ev.Attachments) > 0 {
		return s.queueRoomAttachments(srcHost, ev)
	}
	return s.admitRoomEvent(ctx, srcHost, ev, nil, nil)
}

func (s *Store) admitRoomEvent(ctx context.Context, srcHost string, ev RoomEvent, staged map[string]string, binding *meshBinding) error {
	key := "room-event:" + ev.OriginEventID
	if err := s.acquire(ctx, key); err != nil {
		return err
	}
	defer s.release(key)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	if err := s.syncRoomBindingLocked(); err != nil {
		s.mu.Unlock()
		return err
	}
	if len(ev.Attachments) > 0 && !s.roomAttachmentBindingMatches(binding) {
		s.mu.Unlock()
		return nil
	}
	if _, exists := s.rooms.events[ev.OriginEventID]; exists {
		s.mu.Unlock()
		return s.deliverRoomLocal(ctx, ev.OriginEventID)
	}
	state, exists := s.rooms.manifests[ev.ConvID]
	reason := ""
	var changed *roomState
	// The source must belong to an already held or newly proposed manifest
	// before it may update room membership through an embedded manifest.
	if !roomContainsHost(state.Manifest, srcHost) && !roomContainsHost(ev.Manifest, srcHost) {
		reason = "not_member"
	} else {
		if !exists || RoomManifestNewer(ev.Manifest, state.Manifest) {
			state.Manifest = cloneRoomContent(ev.Manifest)
			if !exists {
				state.CreatedAt = s.opts.Now()
			}
			state.UpdatedAt = s.opts.Now()
			changed = &state
		}
		if state.Manifest.FanoutMode != RoomFanoutDaemon {
			reason = "not_daemon"
		} else if state.Manifest.Paused {
			reason = RoomStopPaused
		} else if _, found := roomMemberAt(state.Manifest, srcHost, ev.FromSession); !found {
			reason = "not_member"
		}
	}
	event := roomEventRow{OriginEventID: ev.OriginEventID, ConvID: ev.ConvID,
		OriginHostID: srcHost, OriginSession: ev.FromSession, Role: "agent", Hop: ev.Hop,
		Status: "refused", StopReason: reason, CreatedAt: s.opts.Now()}
	var observations []MeshEdge
	if reason == "" {
		if ev.ResetEventID == state.ResetEventID && ev.Hop > state.HopCount {
			state.HopCount = ev.Hop
			state.UpdatedAt = s.opts.Now()
			changed = &state
		}
		detector := s.roomLoop(ev.ConvID)
		for _, member := range state.Manifest.Members {
			if member.Muted || member.HostID != s.roomHostID() || member.HostID == srcHost && member.SessionReplyID == ev.FromSession {
				continue
			}
			if len(ev.Attachments) > 0 && !roomAttachmentTarget(ev, s.roomHostID(), member.SessionReplyID) {
				continue
			}
			if staged != nil {
				if _, ok := staged[member.SessionReplyID]; !ok {
					continue
				}
			}
			edge := s.roomEdge(srcHost, ev.FromSession, member)
			observations = append(observations, edge)
			if err := s.roomLocalAllowed(member.SessionReplyID); err != nil {
				event.StopReason = RoomStopMeshUnavailable
				if roomMeshPaused(err) {
					event.StopReason = RoomStopPaused
				}
				continue
			}
			if detector.Check(edge, ev.Text).Refused {
				event.StopReason = RoomStopLoopBreaker
				continue
			}
			sender := s.roomHostLabel(srcHost) + " / " + ev.FromLabel
			text := ev.Text
			if staged != nil {
				text = staged[member.SessionReplyID]
			}
			event.Pending = append(event.Pending, roomDelivery(state.Manifest, ev.OriginEventID, sender, text, member.SessionReplyID))
		}
		if len(event.Pending) > 0 {
			event.Status = "delivered"
		}
	}
	if len(ev.Attachments) > 0 && !s.roomAttachmentBindingMatches(binding) {
		s.mu.Unlock()
		return nil
	}
	err := s.roomWrite(changed, &event, nil, nil)
	if err == nil {
		detector := s.roomLoop(ev.ConvID)
		for _, edge := range observations {
			detector.Record(edge, ev.Text)
		}
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if event.Status == "refused" && s.opts.Logf != nil {
		s.opts.Logf("remote room event refused: %s", event.StopReason)
	}
	return s.deliverRoomLocal(ctx, ev.OriginEventID)
}

// These helpers keep received content independent of the caller's member slice.
func cloneRoomContent(m RoomManifest) RoomManifest {
	m.Members = append([]RoomMember(nil), m.Members...)
	return m
}
func roomContainsHost(m RoomManifest, host string) bool {
	for _, member := range m.Members {
		if member.HostID == host {
			return true
		}
	}
	return false
}

// DeliverPendingRoomLocal replays only persisted requests; it never recomputes
// recipients or observes the detector. AdmitInbound supplies durable witnesses.
func (s *Store) DeliverPendingRoomLocal(ctx context.Context) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	if err := s.syncRoomBindingLocked(); err != nil {
		s.mu.Unlock()
		return err
	}
	ids := []string{}
	for id, event := range s.rooms.events {
		if len(event.Pending) > 0 {
			ids = append(ids, id)
		}
	}
	s.mu.Unlock()
	sort.Strings(ids)
	var errs []error
	for _, id := range ids {
		if err := s.deliverRoomLocal(ctx, id); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Store) deliverRoomLocal(ctx context.Context, id string) error {
	key := "room-local:" + id
	if err := s.acquire(ctx, key); err != nil {
		return err
	}
	defer s.release(key)
	for {
		s.mu.Lock()
		if err := s.syncRoomBindingLocked(); err != nil {
			s.mu.Unlock()
			return err
		}
		event, exists := s.rooms.events[id]
		if !exists || len(event.Pending) == 0 {
			s.mu.Unlock()
			return nil
		}
		request := event.Pending[0]
		request.RoomBinding = s.rooms.binding
		s.mu.Unlock()
		_, err := s.AdmitInbound(ctx, request)
		if err != nil {
			var terminal *Error
			if !errors.As(err, &terminal) {
				return err
			}
			// Eligibility and binding refusals are terminal outcomes. A failed queue
			// or SQLite write remains pending and keeps the mesh cursor unadvanced.
			if s.opts.Logf != nil {
				s.opts.Logf("remote room local delivery refused: %v", err)
			}
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return ErrClosed
		}
		if err := s.syncRoomBindingLocked(); err != nil {
			s.mu.Unlock()
			return err
		}
		event, exists = s.rooms.events[id]
		if !exists || len(event.Pending) == 0 {
			s.mu.Unlock()
			return nil
		}
		event.Pending = append([]InboundRequest(nil), event.Pending[1:]...)
		err = s.roomWrite(nil, &event, nil, nil)
		s.mu.Unlock()
		if err != nil {
			return err
		}
	}
}
