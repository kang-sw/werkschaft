package wsremote

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"

	"github.com/kang-sw/devenv/internal/wsattach"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

func (e RoomEvent) validAttachmentRecipients() bool {
	if len(e.Attachments) == 0 {
		return len(e.AttachmentRecipients) == 0
	}
	if len(e.AttachmentRecipients) == 0 || len(e.AttachmentRecipients) > 64 {
		return false
	}
	seen := map[string]bool{}
	for _, r := range e.AttachmentRecipients {
		key := tuple(r.HostID, r.SessionReplyID)
		member, ok := roomMemberAt(e.Manifest, r.HostID, r.SessionReplyID)
		if !meshHostPattern.MatchString(r.HostID) || !wsmailbox.IsValidReplyID(r.SessionReplyID) || seen[key] || !ok || member.Muted {
			return false
		}
		seen[key] = true
	}
	return true
}

func roomBoundRecipient(bound []TransferRecipient, member RoomMember) bool {
	for _, r := range bound {
		if r.HostID == member.HostID && r.SessionReplyID == member.SessionReplyID {
			return true
		}
	}
	return false
}

func roomAttachmentPlaceholders(text string, ds []wsattach.Descriptor) string {
	if len(ds) == 0 {
		return wsattach.Rewrite(text, func(tag wsattach.Tag) string { return wsattach.Placeholder(attachmentTagName(tag)) })
	}
	results := make([]string, len(ds))
	for i, d := range ds {
		results[i] = wsattach.Placeholder(d.Name)
	}
	return rewriteAttachments(text, ds, results)
}

func (s *Store) roomAttachmentPeerLocked(req AttachSendRequest) (PeerRecord, roomState, error) {
	p, err := s.validatePeer(req.SessionReplyID, req.Handle)
	if err != nil {
		return p, roomState{}, err
	}
	st, ok := s.rooms.manifests[p.ConvID]
	if !ok || st.Manifest.FanoutMode != RoomFanoutDaemon || p.ConvKind != Group || !s.roomHandleAuthorized(p) {
		return p, st, refusal(PeerUnavailable, "daemon-driven room is no longer active")
	}
	if _, ok = roomMemberAt(st.Manifest, s.roomHostID(), req.SessionReplyID); !ok {
		return p, st, refusal(PeerUnavailable, "this session is not a member of the daemon-driven room")
	}
	return p, st, nil
}

func (s *Store) sendRoomAttachments(req AttachSendRequest) (AttachSendResult, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return AttachSendResult{}, ErrClosed
	}
	p, st, err := s.roomAttachmentPeerLocked(req)
	t := transferRecord{Route: "room", SenderHost: s.roomHostID(), SenderSession: req.SessionReplyID, Handle: req.Handle, ConvID: p.ConvID, RoomTitle: st.Manifest.Title}
	for _, m := range st.Manifest.Members {
		if !m.Muted && m.HostID != t.SenderHost {
			t.Recipients = append(t.Recipients, TransferRecipient{HostID: m.HostID, HostLabel: s.roomHostLabel(m.HostID), SessionReplyID: m.SessionReplyID, SessionLabel: m.Label})
		}
	}
	c := s.attachments
	upload := c.BlobStore != nil && c.Capable != nil && c.Capable() && len(s.attachmentOwnerSlots()) > 0
	s.mu.Unlock()
	if err != nil {
		return AttachSendResult{}, err
	}
	if len(t.Recipients) > 0 {
		return s.requestTransfer(req, t, func() error {
			current, _, e := s.roomAttachmentPeerLocked(req)
			if e == nil && current != p {
				return refusal(PeerUnavailable, "remote conversation changed while preparing attachments")
			}
			return e
		})
	}
	var ds []wsattach.Descriptor
	if upload {
		ds, err = s.uploadRoomOwnerAttachments(req)
		if err != nil {
			return AttachSendResult{}, err
		}
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return AttachSendResult{}, ErrClosed
	}
	current, latest, err := s.roomAttachmentPeerLocked(req)
	if err == nil && current != p {
		err = refusal(PeerUnavailable, "remote conversation changed while preparing attachments")
	}
	// Never silently widen an unapproved local-only send during file/network work.
	if err == nil {
		for _, m := range latest.Manifest.Members {
			if !m.Muted && m.HostID != s.roomHostID() {
				err = refusal(PeerUnavailable, "room recipients changed while preparing attachments")
				break
			}
		}
	}
	if err == nil {
		err = s.sendRoomEventLocked(p, transferWireText(transferRecord{Text: req.Content}, ds), "reply", &roomAttachmentDelivery{original: req.Content, descriptors: ds})
	}
	if err == nil {
		if _, ok := s.turns[req.SessionReplyID][req.Handle]; ok {
			s.turns[req.SessionReplyID][req.Handle] = true
		}
	}
	s.mu.Unlock()
	if err == nil {
		s.finishRoomSend()
	}
	return AttachSendResult{}, err
}

// Files and HTTP run outside Store.mu; reuse the transfer uploader without
// creating a transfer or requesting approval for owner-only copies.
func (s *Store) uploadRoomOwnerAttachments(req AttachSendRequest) ([]wsattach.Descriptor, error) {
	tags := wsattach.Parse(req.Content)
	if err := wsattach.ValidateCount(len(tags)); err != nil {
		return nil, attachmentError(err, "attachment")
	}
	resolved := make([]wsattach.Resolved, 0, len(tags))
	defer func() {
		for _, r := range resolved {
			_ = r.Close()
		}
	}()
	for _, tag := range tags {
		r, err := wsattach.Resolve(tag.Path, req.Roots)
		if err != nil {
			return nil, attachmentTagError(err, attachmentTagName(tag))
		}
		r.Name = attachmentTagName(tag)
		resolved = append(resolved, r)
	}
	id, err := NewMeshMailID()
	if err != nil {
		return nil, attachmentError(err, "attachment")
	}
	dir := s.transferDir(id)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, attachmentError(err, "attachment")
	}
	defer os.RemoveAll(dir)
	t := transferRecord{ID: id}
	for _, r := range resolved {
		a, err := wsattach.TakeSnapshot(r, dir)
		if err != nil {
			return nil, attachmentTagError(err, r.Name)
		}
		aid, err := wsattach.NewAttachID()
		if err != nil {
			return nil, attachmentError(err, r.Name)
		}
		t.Attachments = append(t.Attachments, transferAttachment{aid, a.Path, a.SHA256, a.Size, a.Mime, a.Kind, a.Name, a.ThumbB64})
	}
	ds, err := s.uploadTransfer(context.Background(), t, s.attachmentContext())
	if err != nil {
		return nil, refusal(AttachmentUnavailable, "attachment upload failed")
	}
	return ds, nil
}

func (s *Store) releaseRoomTransferLocked(t transferRecord, ds []wsattach.Descriptor) error {
	p, _, err := s.roomAttachmentPeerLocked(AttachSendRequest{SessionReplyID: t.SenderSession, Handle: t.Handle})
	if err != nil {
		return err
	}
	if p.ConvID != t.ConvID {
		return refusal(PeerUnavailable, "remote conversation changed while preparing attachments")
	}
	return s.sendRoomEventLocked(p, transferWireText(t, ds), "reply", &roomAttachmentDelivery{original: t.Text, descriptors: ds, bound: t.Recipients, transfer: &t})
}

// Type 2 additive result state preserves skipped outcomes after every owner
// drains its status row. Older binaries ignore this table and never rewrite it.
const roomTransferResultsSchema = `
CREATE TABLE IF NOT EXISTS remote_room_transfer_results(
 transfer_id TEXT PRIMARY KEY, skipped_json TEXT NOT NULL);`

func (s *Store) restoreRoomTransferResults() error {
	if _, err := s.conn.ExecContext(context.Background(), roomTransferResultsSchema); err != nil {
		return err
	}
	rows, err := s.conn.QueryContext(context.Background(), "SELECT transfer_id,skipped_json FROM remote_room_transfer_results")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, raw string
		if err = rows.Scan(&id, &raw); err != nil {
			return err
		}
		t, ok := s.transfers[id]
		if !ok {
			continue
		}
		if err = json.Unmarshal([]byte(raw), &t.Skipped); err != nil {
			return err
		}
		s.transfers[id] = t
	}
	return rows.Err()
}

func (s *Store) commitRoomTransferLocked(t transferRecord, st roomState, ev roomEventRow, mesh []MeshOutboxRow, owners []RoomSyncRow) error {
	skipped, err := json.Marshal(t.Skipped)
	if err != nil {
		return err
	}
	err = s.transferWriteLocked(t, mesh, owners, func(tx *sql.Tx) error {
		if err := saveRoomState(tx, &st); err != nil {
			return err
		}
		if err := saveRoomEvent(tx, &ev); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT INTO remote_room_transfer_results VALUES(?,?) ON CONFLICT(transfer_id) DO UPDATE SET skipped_json=excluded.skipped_json", t.ID, string(skipped))
		return err
	})
	if err == nil {
		s.rooms.manifests[st.Manifest.ConvID] = st
		s.rooms.events[ev.OriginEventID] = ev
	}
	return err
}
