package wsremote

import (
	"context"
	"errors"

	"github.com/kang-sw/devenv/internal/wsattach"
)

func (b *Bridge) admitDeviceAttachments(d PairedDevice, m MessageEnvelope) bool {
	if wsattach.ValidateList(m.Attachments) != nil || validateRequest(inboundMessage(m, d.DeviceID, false)) != nil {
		receipt, _ := b.rejected(m, InvalidRequest)
		// Invalid descriptors are consumed, just like invalid wire payloads.
		_ = b.sendEphemeral(d, receipt)
		return true
	}
	s, ok := b.opts.Mailbox.(*Store)
	if !ok {
		receipt, _ := b.rejected(m, AttachmentUnavailable)
		_ = b.sendEphemeral(d, receipt)
		return true
	}
	return s.queueAttachJob(attachJob{
		ID: tuple(string(attachJobDevice), d.DeviceID, m.ConvID, m.EventID), Source: attachJobDevice,
		Request: attachJobRequest{Device: m, ClientID: d.DeviceID, SlotID: d.SlotID, Attachments: m.Attachments},
	}) == nil
}

func (s *Store) admitMeshAttachments(ctx context.Context, host, label string, m MeshAttachMail) error {
	if err := m.Validate(); err != nil {
		return err
	}
	r := MeshInbound{SrcHostID: host, SrcHostLabel: label, MailID: m.MailID,
		FromSession: m.FromSession, FromLabel: m.FromLabel, ToSession: m.ToSession, Text: m.Text, Hops: m.Hops}
	c := s.attachmentContext()
	if c.SessionInbox == nil {
		_, err := s.AdmitMesh(ctx, r)
		return err
	}
	if _, ok := c.SessionInbox(m.ToSession); !ok {
		// Let the existing mesh admission persist its normal refusal and receipt.
		_, err := s.AdmitMesh(ctx, r)
		return err
	}
	return s.queueAttachJob(attachJob{ID: tuple(string(attachJobMesh), host, m.MailID), Source: attachJobMesh,
		Request: attachJobRequest{Mesh: r, Attachments: m.Attachments}})
}

// WakeAttachmentJobs rechecks the injected clock without waiting for a timer.
// It also lets a caller wake retries after restoring connectivity.
func (b *Bridge) WakeAttachmentJobs() {
	if s, ok := b.opts.Mailbox.(*Store); ok {
		signalBridge(s.attachWake)
	}
}

func (b *Bridge) startAttachmentJobs() {
	s, ok := b.opts.Mailbox.(*Store)
	if !ok {
		return
	}
	b.workers.Add(1)
	go func() { defer b.workers.Done(); b.attachmentJobWorker(s) }()
}

// completeDeviceAttachment runs only on the bridge actor. No downloaded local
// path or descriptor is copied into the room echo (room carriage owns that).
func (b *Bridge) completeDeviceAttachment(j attachJob, admissionErr error) error {
	m := j.Request.Device
	var refused *Error
	if errors.As(admissionErr, &refused) {
		if d, ok := b.deviceForSlot(j.Request.SlotID); ok && d.DeviceID == j.Request.ClientID {
			receipt, _ := b.rejected(m, refused.Code)
			if err := b.sendEphemeral(d, receipt); err != nil {
				return err
			}
		}
	}
	m.Attachments = nil
	m.Text = wsattach.Rewrite(m.Text, func(wsattach.Tag) string { return "" })
	if !b.admitRoomHuman(j.Request.SlotID, m) {
		return errors.New("wsremote: room human echo pending")
	}
	return nil
}

func (b *Bridge) deliverAttachmentJob(s *Store, j attachJob) error {
	switch j.Source {
	case attachJobDevice:
		r := inboundMessage(j.Request.Device, j.Request.ClientID, false)
		r.Content = j.Request.Text
		_, err := s.AdmitInbound(b.ctx, r)
		var refused *Error
		if err != nil && !errors.As(err, &refused) {
			return err
		}
		// call joins the actor completion, so row deletion follows both delivery
		// bookkeeping and room echo. A crash in between replays their stable IDs.
		return b.call(b.ctx, func() error { return b.completeDeviceAttachment(j, err) })
	case attachJobMesh:
		r := j.Request.Mesh
		r.Text = j.Request.Text
		_, err := s.AdmitMesh(b.ctx, r)
		return err
	default:
		return errors.New("wsremote: unsupported attachment job source")
	}
}
