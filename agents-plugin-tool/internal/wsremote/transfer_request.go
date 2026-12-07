package wsremote

import (
	"encoding/json"
	"os"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsattach"
)

func (s *Store) requestMeshTransfer(req AttachSendRequest) (AttachSendResult, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return AttachSendResult{}, ErrClosed
	}
	p, err := s.validateMeshPeer(req.SessionReplyID, req.Handle)
	if err != nil {
		s.mu.Unlock()
		return AttachSendResult{}, err
	}
	t := transferRecord{Route: "mesh", SenderHost: s.mesh.context.HostID, SenderSession: req.SessionReplyID, Handle: req.Handle, ConvID: p.Peer.SessionID, Recipients: []TransferRecipient{{p.Peer.HostID, p.Peer.HostLabel, p.Peer.SessionID, p.Peer.SessionLabel}}}
	s.mu.Unlock()
	return s.requestTransfer(req, t, func() error {
		current, e := s.validateMeshPeer(req.SessionReplyID, req.Handle)
		if e != nil {
			return e
		}
		if current.Peer.HostID != p.Peer.HostID || current.Peer.SessionID != p.Peer.SessionID {
			return refusal(PeerUnavailable, "remote peer changed while preparing attachments")
		}
		return nil
	})
}

// requestTransfer is shared by direct mesh and room routes. validateLocked
// checks the route's current target set before and after the snapshot phase.
func (s *Store) requestTransfer(req AttachSendRequest, t transferRecord, validateLocked func() error) (result AttachSendResult, err error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return result, ErrClosed
	}
	err = validateLocked()
	if err == nil {
		err = s.transferCapabilityLocked(t.Recipients)
	}
	c := s.attachments
	s.mu.Unlock()
	if err != nil {
		return result, err
	}
	tags := wsattach.Parse(req.Content)
	if err = wsattach.ValidateCount(len(tags)); err != nil {
		return result, attachmentError(err, "attachment")
	}
	resolved := make([]wsattach.Resolved, 0, len(tags))
	defer func() {
		for _, r := range resolved {
			_ = r.Close()
		}
	}()
	for _, tag := range tags {
		r, e := wsattach.Resolve(tag.Path, req.Roots)
		if e != nil {
			return result, attachmentTagError(e, attachmentTagName(tag))
		}
		r.Name = attachmentTagName(tag)
		resolved = append(resolved, r)
	}
	t.ID, err = NewMeshMailID()
	if err != nil {
		return result, attachmentError(err, "attachment")
	}
	dir := s.transferDir(t.ID)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return result, attachmentError(err, "attachment")
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(dir)
		}
	}()
	for _, r := range resolved {
		snapshot, e := wsattach.TakeSnapshot(r, dir)
		if e != nil {
			return result, attachmentTagError(e, r.Name)
		}
		// Persist the frozen bytes before publishing a recoverable approval row.
		file, e := os.Open(snapshot.Path)
		if e != nil {
			return result, attachmentError(e, r.Name)
		}
		e = file.Sync()
		closeErr := file.Close()
		if e != nil {
			return result, attachmentError(e, r.Name)
		}
		if closeErr != nil {
			return result, attachmentError(closeErr, r.Name)
		}
		id, e := wsattach.NewAttachID()
		if e != nil {
			return result, attachmentError(e, r.Name)
		}
		t.Attachments = append(t.Attachments, transferAttachment{id, snapshot.Path, snapshot.SHA256, snapshot.Size, snapshot.Mime, snapshot.Kind, snapshot.Name, snapshot.ThumbB64})
	}
	t.Text = req.Content
	t.Status = "pending_approval"
	s.mu.Lock()
	defer func() {
		s.mu.Unlock()
		if committed && c.Notify != nil {
			c.Notify()
		}
	}()
	if s.closed {
		return result, ErrClosed
	}
	if err = validateLocked(); err != nil {
		return result, err
	}
	if err = s.transferCapabilityLocked(t.Recipients); err != nil {
		return result, err
	}
	t.CreatedAt = s.opts.Now()
	t.ExpiresAt = t.CreatedAt.Add(attachJobLifetime)
	t.UpdatedAt = t.CreatedAt
	rows, err := s.transferRequestRows(t)
	if err != nil {
		return result, err
	}
	if err = s.transferWriteLocked(t, nil, rows, nil); err != nil {
		return result, err
	}
	if _, ok := s.turns[req.SessionReplyID][req.Handle]; ok {
		s.turns[req.SessionReplyID][req.Handle] = true
	}
	committed = true
	return AttachSendResult{TransferID: t.ID, TransferStatus: t.Status}, nil
}
func transferLabel(label string) string {
	for len(label) > 128 {
		_, n := utf8.DecodeLastRuneInString(label)
		label = label[:len(label)-n]
	}
	return label
}

func (s *Store) transferRequestRows(t transferRecord) ([]RoomSyncRow, error) {
	id, err := RandomEnvelopeID()
	if err != nil {
		return nil, err
	}
	preview := []rune(wsattach.Rewrite(t.Text, func(tag wsattach.Tag) string { return wsattach.Placeholder(attachmentTagName(tag)) }))
	if len(preview) > 280 {
		preview = preview[:280]
	}
	label := t.SenderSession
	if s.mesh.context.SessionLabel != nil {
		label = s.mesh.context.SessionLabel(t.SenderSession)
	}
	if label == "" {
		label = t.SenderSession
	}
	label = transferLabel(label)
	env := TransferApprovalRequest{V: 1, Type: "transfer_approval_request", EventID: id, TransferID: t.ID, SenderHostID: t.SenderHost, SenderHostLabel: s.roomHostLabel(t.SenderHost), SenderSessionReplyID: t.SenderSession, SenderLabel: label, ConvID: t.ConvID, RoomTitle: t.RoomTitle, Recipients: t.Recipients, TextPreview: string(preview), CreatedAt: stamp(t.CreatedAt), ExpiresAt: stamp(t.ExpiresAt), TS: stamp(t.CreatedAt)}
	for _, a := range t.Attachments {
		env.Attachments = append(env.Attachments, TransferApprovalAttachment{a.AttachID, a.Name, a.Size, a.Mime, a.Kind, a.SHA256, a.ThumbB64})
	}
	for attempt := 0; attempt < 2; attempt++ {
		raw, e := json.Marshal(env)
		if e != nil {
			return nil, e
		}
		if envelopePayloadFits(len(raw)) {
			return s.transferSyncRows(t, id, env.Type, raw, s.attachmentOwnerSlots()), nil
		}
		for i := range env.Attachments {
			env.Attachments[i].ThumbB64 = ""
		}
	}
	return nil, refusal(AttachmentRejected, "message too large")
}
