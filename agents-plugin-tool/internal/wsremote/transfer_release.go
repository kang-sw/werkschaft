package wsremote

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/kang-sw/devenv/internal/wsattach"
	"github.com/kang-sw/devenv/internal/wsblob"
)

// DecideTransfer accepts only the current attachment-owner snapshot. The first
// binding decision changes durable state; later/mismatched decisions only echo.
func (s *Store) DecideTransfer(slot string, d TransferApprovalDecision) error {
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	d, err = ParseTransferApprovalDecision(raw)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	var owner RoomOwnerSlot
	for _, o := range s.attachmentOwnerSlots() {
		if o.SlotID == slot {
			owner = o
			break
		}
	}
	if owner.SlotID == "" {
		s.mu.Unlock()
		return nil
	}
	t, ok := s.transfers[d.TransferID]
	if !ok {
		s.mu.Unlock()
		return nil
	}
	if t.Status != "pending_approval" || !transferBound(t, d) {
		err = s.resendTransferStatusLocked(t, owner)
		s.mu.Unlock()
		return err
	}
	if !s.opts.Now().Before(t.ExpiresAt) {
		t.Status = "expired"
		t.Reason = "approval expired"
	} else {
		t.DecidedBy = slot
		if d.Decision == "deny" {
			t.Status = "denied"
			t.Reason = "owner denied transfer"
		} else {
			t.Status = "approved"
		}
	}
	err = s.transferWriteLocked(t, nil, nil, nil)
	s.mu.Unlock()
	if err == nil && transferTerminal(t.Status) {
		err = s.purgeTransfer(t.ID)
	}
	return err
}

// ReleaseTransfer is safe to call concurrently; one worker claims an approved
// row in memory, and the approved checkpoint survives cancellation or restart.
func (s *Store) ReleaseTransfer(ctx context.Context, id string) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	t, ok := s.transfers[id]
	if !ok || t.Status != "approved" || s.transferFlights[id] {
		s.mu.Unlock()
		return nil
	}
	s.transferFlights[id] = true
	c := s.attachments
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.transferFlights, id); s.mu.Unlock() }()
	ds, err := s.uploadTransfer(ctx, t, c)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.mu.Lock()
	current := s.transfers[id]
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	if current.Status != "approved" {
		s.mu.Unlock()
		return nil
	}
	var trip *MeshTrip
	if err == nil {
		switch t.Route {
		case "mesh":
			trip, err = s.releaseMeshTransferLocked(t, ds)
		case "room":
			if s.roomTransferRelease == nil {
				err = refusal(AttachmentUnavailable, "room attachment release unavailable")
			} else {
				err = s.roomTransferRelease(t, ds)
			}
		default:
			err = refusal(InvalidRequest, "unknown transfer route")
		}
	}
	if err != nil {
		t.Status = "failed"
		t.Reason = transferFailureReason(err)
		err = s.transferWriteLocked(t, nil, nil, nil)
	}
	terminal := transferTerminal(s.transfers[id].Status)
	onTrip := s.mesh.context.OnTrip
	s.mu.Unlock()
	if trip != nil && onTrip != nil {
		onTrip(*trip)
	}
	if terminal {
		if t.Route == "room" {
			err = errors.Join(err, s.finishRoomSend())
		}
		err = errors.Join(err, s.purgeTransfer(id))
	}
	return err
}
func (s *Store) uploadTransfer(ctx context.Context, t transferRecord, c AttachmentContext) ([]wsattach.Descriptor, error) {
	if c.BlobStore == nil || c.Capable == nil || !c.Capable() {
		return nil, refusal(AttachmentUnavailable, "the relay has no blob storage")
	}
	ds := make([]wsattach.Descriptor, 0, len(t.Attachments))
	for _, a := range t.Attachments {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		d, f, err := sealAttachment(a.snapshot(), s.transferDir(t.ID))
		if err != nil {
			return nil, err
		}
		if d.SHA256 != a.SHA256 || d.Size != a.Size {
			_ = f.Close()
			_ = os.Remove(f.Name())
			return nil, fmt.Errorf("snapshot integrity check failed")
		}
		d.AttachID = a.AttachID
		for attempt := 0; attempt < 3; attempt++ {
			err = c.BlobStore.Put(ctx, d.BlobID, f, wsblob.SealedSize(d.Size))
			if err == nil || ctx.Err() != nil || errors.Is(err, wsblob.ErrBlobExists) {
				break
			}
		}
		_ = f.Close()
		_ = os.Remove(f.Name())
		if err != nil {
			return nil, err
		}
		ds = append(ds, d)
	}
	return ds, nil
}
func (s *Store) releaseMeshTransferLocked(t transferRecord, ds []wsattach.Descriptor) (*MeshTrip, error) {
	p, err := s.validateMeshPeer(t.SenderSession, t.Handle)
	if err != nil {
		return nil, err
	}
	if len(t.Recipients) != 1 || t.Recipients[0].HostID != p.Peer.HostID || t.Recipients[0].SessionReplyID != p.Peer.SessionID {
		return nil, refusal(PeerUnavailable, "transfer recipient changed")
	}
	if err = s.transferCapabilityLocked(t.Recipients); err != nil {
		return nil, err
	}
	text := transferWireText(t, ds)
	edge := s.meshEdge(p)
	v := s.mesh.gate.LoopCheck(edge, t.Text)
	if v.Refused {
		if v.Tripped {
			s.mesh.gate.LoopRecord(edge, t.Text)
			return &MeshTrip{edge, v.Until, p.Peer}, meshBreakerRefusal(v.Until)
		}
		return nil, meshBreakerRefusal(v.Until)
	}
	id, err := NewMeshMailID()
	if err != nil {
		return nil, err
	}
	label := t.SenderSession
	if s.mesh.context.SessionLabel != nil {
		label = s.mesh.context.SessionLabel(t.SenderSession)
	}
	if label == "" {
		label = t.SenderSession
	}
	label = transferLabel(label)
	mail := MeshAttachMail{MailID: id, FromSession: t.SenderSession, FromLabel: label, ToSession: p.Peer.SessionID, Text: text, Hops: s.mesh.hops[t.SenderSession], TransferID: t.ID, Attachments: ds}
	var row MeshOutboxRow
	for attempt := 0; attempt < 2; attempt++ {
		row, err = s.meshRow(p, MeshPayload{V: 1, Kind: "attach_mail", SentAt: stamp(s.opts.Now()), AttachMail: &mail}, id)
		if err != nil {
			return nil, err
		}
		if MeshSealedPayloadFits(len(row.PayloadJSON)) {
			break
		}
		for i := range mail.Attachments {
			mail.Attachments[i].ThumbB64 = ""
		}
	}
	if !MeshSealedPayloadFits(len(row.PayloadJSON)) {
		return nil, refusal(AttachmentRejected, "message too large")
	}
	t.Status = "delivered"
	t.Reason = ""
	err = s.transferWriteLocked(t, []MeshOutboxRow{row}, nil, func(tx *sql.Tx) error { return saveMeshPeer(tx, p) })
	if err == nil {
		s.mesh.peers[p.Handle] = p
		s.mesh.gate.LoopRecord(edge, t.Text)
	}
	return nil, err
}
func transferWireText(t transferRecord, ds []wsattach.Descriptor) string {
	i := 0
	return wsattach.Rewrite(t.Text, func(wsattach.Tag) string {
		if i >= len(ds) {
			return ""
		}
		d := ds[i]
		i++
		return wsattach.WireTag(d.AttachID, d.Name)
	})
}
