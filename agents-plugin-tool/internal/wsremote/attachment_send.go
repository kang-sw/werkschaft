package wsremote

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"

	"github.com/kang-sw/devenv/internal/wsattach"
	"github.com/kang-sw/devenv/internal/wsblob"
)

var _ AttachPeerHooks = (*Store)(nil)

// SendReplyAttachments snapshots Type 5 files before uploading opaque blobs.
// Only classification and the final Type 3 outbox commit hold the store lock.
func (s *Store) SendReplyAttachments(req AttachSendRequest) (AttachSendResult, error) {
	result := AttachSendResult{}
	if !wsattach.HasTags(req.Content) {
		return result, s.SendReply(req.SessionReplyID, req.Handle, req.Content)
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return result, ErrClosed
	}
	peer, err := s.validatePeer(req.SessionReplyID, req.Handle)
	if err != nil {
		s.mu.Unlock()
		return result, err
	}
	if peer.ConvKind == Mesh {
		s.mu.Unlock()
		return s.requestMeshTransfer(req)
	}
	state, room := s.rooms.manifests[peer.ConvID]
	if room && state.Manifest.FanoutMode == RoomFanoutDaemon && peer.ConvKind == Group && s.roomHandleAuthorized(peer) || peer.ClientID == RoomClientID {
		s.mu.Unlock()
		return s.sendRoomAttachments(req)
	}
	c, dir := s.attachments, s.dir
	s.mu.Unlock()

	if peer.ClientID == LocalDrawerClientID {
		text := wsattach.Rewrite(req.Content, func(tag wsattach.Tag) string {
			return wsattach.Placeholder(attachmentTagName(tag))
		})
		return result, s.SendReply(req.SessionReplyID, req.Handle, text)
	}
	if c.BlobStore == nil || c.Capable == nil || !c.Capable() {
		return result, refusal(AttachmentUnavailable, "the relay has no blob storage")
	}
	tags := wsattach.Parse(req.Content)
	if err := wsattach.ValidateCount(len(tags)); err != nil {
		return result, attachmentError(err, "attachment")
	}

	// Resolve the whole list first: a later invalid path cannot leave an
	// uploaded prefix, and snapshotting reads only these verified handles.
	resolved := make([]wsattach.Resolved, 0, len(tags))
	defer func() {
		for _, r := range resolved {
			_ = r.Close()
		}
	}()
	for _, tag := range tags {
		r, err := wsattach.Resolve(tag.Path, req.Roots)
		if err != nil {
			return result, attachmentTagError(err, attachmentTagName(tag))
		}
		r.Name = attachmentTagName(tag)
		resolved = append(resolved, r)
	}
	temp, err := os.MkdirTemp(dir, "attachments-")
	if err != nil {
		return result, attachmentError(err, "attachment")
	}
	defer os.RemoveAll(temp)
	snapshots := make([]wsattach.Snapshot, 0, len(resolved))
	for _, r := range resolved {
		snapshot, err := wsattach.TakeSnapshot(r, temp)
		if err != nil {
			return result, attachmentTagError(err, r.Name)
		}
		snapshots = append(snapshots, snapshot)
	}
	descriptors := make([]wsattach.Descriptor, 0, len(snapshots))
	ciphertexts := make([]*os.File, 0, len(snapshots))
	defer func() {
		for _, f := range ciphertexts {
			_ = f.Close()
		}
	}()
	for _, snapshot := range snapshots {
		d, ciphertext, err := sealAttachment(snapshot, temp)
		if err != nil {
			return result, attachmentError(err, snapshot.Name)
		}
		descriptors = append(descriptors, d)
		ciphertexts = append(ciphertexts, ciphertext)
	}
	text := wsattach.Rewrite(req.Content, func(tag wsattach.Tag) string {
		return wsattach.Placeholder(attachmentTagName(tag))
	})

	// Generate the exact durable reply identity and timestamp before checking
	// the same envelope encoding and size guard the bridge will use.
	row, err := s.outbound(peer, "reply", "", text)
	if err != nil {
		return result, attachmentError(err, "attachment")
	}
	row.CreatedAt = s.opts.Now()
	if err = budgetReplyAttachments(&row, descriptors); err != nil {
		return result, err
	}
	for i, d := range descriptors {
		if err = c.BlobStore.Put(context.Background(), d.BlobID, ciphertexts[i], wsblob.SealedSize(d.Size)); err != nil {
			return result, refusal(AttachmentUnavailable, "attachment upload failed")
		}
	}

	// Revocation, binding, room routing and capability may have changed while
	// file/network work ran. Refuse rather than publishing to a changed route.
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return result, ErrClosed
	}
	current, err := s.validatePeer(req.SessionReplyID, req.Handle)
	if err != nil {
		return result, err
	}
	if current != peer {
		return result, refusal(PeerUnavailable, "remote peer changed while preparing attachments")
	}
	if state, ok := s.rooms.manifests[current.ConvID]; ok && state.Manifest.FanoutMode == RoomFanoutDaemon && current.ConvKind == Group && s.roomHandleAuthorized(current) {
		return result, refusal(PeerUnavailable, "remote conversation changed while preparing attachments")
	}
	if c.Capable == nil || !c.Capable() {
		return result, refusal(AttachmentUnavailable, "the relay has no blob storage")
	}
	if err = s.write(nil, []OutboxRow{row}); err != nil {
		return result, err
	}
	if _, ok := s.turns[req.SessionReplyID][req.Handle]; ok {
		s.turns[req.SessionReplyID][req.Handle] = true
	}
	return result, nil
}

func attachmentTagName(tag wsattach.Tag) string {
	if tag.Name != "" {
		return wsattach.SanitizeName(tag.Name)
	}
	return wsattach.SanitizeName(tag.Path)
}

func attachmentTagError(err error, name string) error {
	// Retain the validator's reason but use the sender's sanitized display name.
	mapped := attachmentError(err, name)
	if e, ok := err.(*wsattach.Error); ok {
		if i := strings.LastIndex(e.Detail, ": "); i >= 0 {
			return refusal(AttachmentRejected, name+e.Detail[i:])
		}
	}
	return mapped
}

func sealAttachment(snapshot wsattach.Snapshot, dir string) (d wsattach.Descriptor, ciphertext *os.File, err error) {
	plain, err := os.Open(snapshot.Path)
	if err != nil {
		return d, nil, err
	}
	defer plain.Close()
	key, err := wsblob.NewKey()
	if err != nil {
		return d, nil, err
	}
	d.BlobID, err = wsblob.NewBlobID()
	if err != nil {
		return d, nil, err
	}
	d.AttachID, err = wsattach.NewAttachID()
	if err != nil {
		return d, nil, err
	}
	ciphertext, err = os.CreateTemp(dir, "sealed-*")
	if err != nil {
		return d, nil, err
	}
	size, hash, err := wsblob.Seal(ciphertext, plain, key)
	if err != nil {
		_ = ciphertext.Close()
		return d, nil, err
	}
	d.CEK, d.Nonce = wsblob.EncodeCEK(key.CEK), wsblob.EncodeNonce(key.Nonce)
	d.SHA256, d.Size = hex.EncodeToString(hash[:]), size
	d.Name, d.Mime, d.Kind = snapshot.Name, snapshot.Mime, snapshot.Kind
	if d.Kind == "image" {
		d.ThumbB64 = snapshot.ThumbB64
	}
	return d, ciphertext, nil
}

func budgetReplyAttachments(row *OutboxRow, descriptors []wsattach.Descriptor) error {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(row.PayloadJSON, &payload); err != nil {
		return err
	}
	for attempt := 0; attempt < 2; attempt++ {
		payload["attachments"], _ = json.Marshal(descriptors)
		row.PayloadJSON, _ = json.Marshal(payload)
		wire, err := encodeOutbox(*row, false)
		if err != nil {
			return err
		}
		if envelopePayloadFits(len(wire)) {
			return nil
		}
		for i := range descriptors {
			descriptors[i].ThumbB64 = ""
		}
	}
	return refusal(AttachmentRejected, "message too large")
}
