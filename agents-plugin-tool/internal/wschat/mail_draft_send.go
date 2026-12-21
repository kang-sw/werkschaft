package wschat

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// Human-only draft send. SendMailDraft is the single delegation point
// from a local draft to the adapter msg/send RPC: dashboard HTTP (and a
// future owner-approval path) call it; MCP never may. This file is the
// enforcement surface for that boundary — there is deliberately no AI
// variant.
//
// Serialization: the caller holds mailDraftMu for the whole operation
// (mutations take the same mutex), but no database lock is held across
// the RPC — the draft-row read, attachment staging, Send and the settle
// are separate short store/cache transactions, and Send's own locks are
// released between its phases. Idempotency: ClientMsgID is derived
// deterministically from the draft ID, so a retry after any failure —
// including a crash between the adapter send and the settle — replays
// Send's committed-row dedup instead of sending twice. External-link
// attachments have no msg/send channel: send fails closed (draft
// untouched) rather than silently dropping them.

const mailDraftClientMsgPrefix = "maildraft_"

// SendMailDraftInput identifies the draft and the revision the dashboard
// previewed; a mismatch is a typed conflict before anything is sent.
type SendMailDraftInput struct {
	PluginID         string
	WorkspaceID      string
	DraftID          string
	ExpectedRevision int64
}

// SendMailDraftResult is the committed send outcome.
type SendMailDraftResult struct {
	DraftID     string `json:"draft_id"`
	ClientMsgID string `json:"client_msg_id"`
	ExtMsgID    string `json:"ext_msg_id"`
	TSMS        int64  `json:"ts_ms,omitempty"`
	Seq         int64  `json:"seq,omitempty"`
}

func mailDraftClientMsgID(draftID string) string {
	return mailDraftClientMsgPrefix + draftID
}

// stageMailDraftAttachment bridges one archive-owned blob into the
// wsext blob store through its streaming stage/commit path, returning
// the canonical outbound reference. The archive reader is copied to the
// blob store's private staging file — no caller paths are accepted or
// returned, and bytes are never held whole in memory.
func (s *Service) stageMailDraftAttachment(ctx context.Context, pluginID string, owner wsmailarchive.Owner, ref MailDraftAttachmentRef, adapterMaxBytes int64) (OutboundAttachment, error) {
	blob, reader, err := s.optsMailArchiveStore().OpenBlob(ctx, owner, ref.SHA256)
	if err != nil {
		return OutboundAttachment{}, err
	}
	defer reader.Close()
	filename := ref.Filename
	if filename == "" {
		filename = "attachment-" + ref.SHA256[:12]
	}
	mime := ref.MIME
	if mime == "" {
		mime = blob.MIME
	}
	prepared, err := s.blobs.Prepare(pluginID, wsext.BlobPrepareParams{
		ExtRef: "maildraft:" + ref.SHA256, Mime: mime, SizeHint: blob.SizeBytes,
		Filename: filename, Purpose: wsext.BlobPurposeFull,
	}, adapterMaxBytes)
	if err != nil {
		return OutboundAttachment{}, err
	}
	abort := func() { _ = s.blobs.Abort(pluginID, wsext.BlobAbortParams{BlobToken: prepared.BlobToken}) }
	file, err := os.OpenFile(prepared.Path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		abort()
		return OutboundAttachment{}, err
	}
	written, copyErr := io.Copy(file, io.LimitReader(reader, blob.SizeBytes+1))
	closeErr := file.Close()
	if copyErr != nil {
		abort()
		return OutboundAttachment{}, copyErr
	}
	if closeErr != nil {
		abort()
		return OutboundAttachment{}, closeErr
	}
	if written != blob.SizeBytes {
		abort()
		return OutboundAttachment{}, fmt.Errorf("mail draft attachment %s changed size while staging", ref.SHA256[:12])
	}
	committed, err := s.blobs.Commit(ctx, pluginID, wsext.BlobCommitParams{
		BlobToken: prepared.BlobToken, SHA256: blob.SHA256, SizeBytes: blob.SizeBytes,
	})
	if err != nil {
		return OutboundAttachment{}, err
	}
	return OutboundAttachment{BlobID: committed.BlobID}, nil
}

func (s *Service) optsMailArchiveStore() *wsmailarchive.Store {
	if s.mailArchive != nil {
		return s.mailArchive
	}
	return s.opts.MailArchive
}

// SendMailDraft sends one draft through ComposeTarget + Send and settles
// it (CAS delete + alias sent) on success. On adapter failure the draft
// is returned untouched at its revision for a later retry.
func (s *Service) SendMailDraft(ctx context.Context, in SendMailDraftInput) (SendMailDraftResult, error) {
	if err := validateMailDraftScope(in.PluginID, in.WorkspaceID, in.DraftID); err != nil {
		return SendMailDraftResult{}, err
	}
	store, err := s.mailDraftStore()
	if err != nil {
		return SendMailDraftResult{}, err
	}
	s.mailDraftMu.Lock()
	defer s.mailDraftMu.Unlock()

	got, found, err := store.GetDraftWithSide(ctx, in.PluginID, in.WorkspaceID, in.DraftID)
	if err != nil {
		return SendMailDraftResult{}, mapMailDraftErr(err)
	}
	if !found {
		// A settled (already sent) draft resolves idempotently through
		// its side row: a dashboard retry after a lost response learns
		// the original outcome instead of a bare not-found.
		if side, ok, lerr := store.LookupDraftSide(ctx, in.DraftID); lerr == nil && ok &&
			side.EffectiveAliasState(false) == wsmailarchive.DraftAliasSent &&
			side.PluginID == in.PluginID && side.WorkspaceExtID == in.WorkspaceID {
			return SendMailDraftResult{
				DraftID: in.DraftID, ClientMsgID: side.ClientMsgID, ExtMsgID: side.ResultExtMsgID,
			}, nil
		}
		return SendMailDraftResult{}, fmt.Errorf("%w", ErrMailDraftNotFound)
	}
	if got.Draft.Revision != in.ExpectedRevision {
		return SendMailDraftResult{}, &MailDraftRevisionConflictError{
			DraftID: in.DraftID, CurrentRevision: got.Draft.Revision, ExpectedRevision: in.ExpectedRevision,
		}
	}
	if got.Side.AliasState == wsmailarchive.DraftAliasSent {
		return SendMailDraftResult{
			DraftID: in.DraftID, ClientMsgID: got.Side.ClientMsgID, ExtMsgID: got.Side.ResultExtMsgID,
		}, nil
	}

	atts, err := parseMailDraftAttachments(got.Draft)
	if err != nil {
		return SendMailDraftResult{}, err
	}
	for _, ref := range atts {
		if ref.ExternalLink {
			return SendMailDraftResult{}, invalid("draft has external-link attachments that cannot be sent yet; remove them first")
		}
	}
	to, err := parseMailDraftRecipients(got.Draft.ToJSON)
	if err != nil {
		return SendMailDraftResult{}, err
	}
	cc, err := parseMailDraftRecipients(got.Draft.CcJSON)
	if err != nil {
		return SendMailDraftResult{}, err
	}
	bcc, err := parseMailDraftRecipients(got.Draft.BccJSON)
	if err != nil {
		return SendMailDraftResult{}, err
	}

	target, err := s.ComposeTarget(ctx, in.PluginID, ConversationTarget{
		WorkspaceID: in.WorkspaceID, ConversationExtID: got.Side.SourceConversationExtID,
	})
	if err != nil {
		return SendMailDraftResult{}, err
	}
	_, limits, err := s.capabilities(ctx, in.PluginID)
	if err != nil {
		return SendMailDraftResult{}, err
	}

	params := SendParams{
		ConversationTarget: target,
		ClientMsgID:        mailDraftClientMsgID(in.DraftID),
		TextMD:             got.Draft.Body,
		MailMeta: &MailMeta{
			Subject: got.Draft.Subject, To: to, CC: cc, BCC: bcc,
			InReplyTo: got.Draft.InReplyTo, ReplyThreadID: got.Draft.ReplyThreadID,
		},
	}
	for _, ref := range atts {
		blob, owned, err := store.LookupBlob(ctx, got.Draft.Owner(), ref.SHA256)
		if err != nil {
			return SendMailDraftResult{}, err
		}
		if !owned {
			return SendMailDraftResult{}, invalid("draft attachment is no longer owned by the draft")
		}
		if limits.MaxAttachmentBytes > 0 && blob.SizeBytes > limits.MaxAttachmentBytes {
			return SendMailDraftResult{}, invalid("draft attachment exceeds max_attachment_bytes")
		}
		staged, err := s.stageMailDraftAttachment(ctx, in.PluginID, got.Draft.Owner(), ref, limits.MaxAttachmentBytes)
		if err != nil {
			return SendMailDraftResult{}, err
		}
		params.Attachments = append(params.Attachments, staged)
	}

	result, err := s.Send(ctx, in.PluginID, params)
	if err != nil {
		return SendMailDraftResult{}, err
	}
	out := SendMailDraftResult{
		DraftID: in.DraftID, ClientMsgID: params.ClientMsgID,
		ExtMsgID: result.ExtMsgID, TSMS: result.TsMs, Seq: result.Seq,
	}
	// Settle atomically (CAS delete + alias sent). Under mailDraftMu no
	// mutation can land between the read above and here in this process;
	// the CAS remains as belt and braces. On the unexpected conflict the
	// mail is already sent: report the committed result with the error
	// so the caller can retry — the retry re-derives the same
	// ClientMsgID, Send dedups, and this settle lands on the fresh
	// revision via the same path once the caller re-reads.
	if _, err := store.SettleDraftSent(ctx, in.PluginID, in.WorkspaceID, in.DraftID, in.ExpectedRevision, params.ClientMsgID, result.ExtMsgID); err != nil {
		if errors.Is(err, wsmailarchive.ErrDraftRevisionConflict) {
			var current int64
			if fresh, found, ferr := store.GetDraftWithSide(ctx, in.PluginID, in.WorkspaceID, in.DraftID); ferr == nil && found {
				current = fresh.Draft.Revision
				if _, serr := store.SettleDraftSent(ctx, in.PluginID, in.WorkspaceID, in.DraftID, current, params.ClientMsgID, result.ExtMsgID); serr == nil {
					s.publish(in.PluginID, "mail.draft.deleted", MailDraftEvent{
						DraftID: in.DraftID, PluginID: in.PluginID, WorkspaceExtID: in.WorkspaceID, Revision: current, Origin: got.Draft.Origin,
					})
					return out, nil
				}
			}
			return out, mapMailDraftErr(err)
		}
		return out, mapMailDraftErr(err)
	}
	s.publish(in.PluginID, "mail.draft.deleted", MailDraftEvent{
		DraftID: in.DraftID, PluginID: in.PluginID, WorkspaceExtID: in.WorkspaceID,
		Revision: in.ExpectedRevision, Origin: got.Draft.Origin,
	})
	return out, nil
}
