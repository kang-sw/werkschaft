package wschat

import (
	"context"
	"io"

	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// Streaming draft-attachment upload (owner surface): appends one raw
// attachment stream to a draft at the expected revision. The store
// verifies scope and revision before consuming any bytes and commits
// the blob, the attachment reference and the revision bump atomically
// (see wsmailarchive.UploadDraftAttachment), so a stale or cancelled
// upload stores nothing and leaks no blob reference. This layer adds
// the per-draft serialization lock (held across the whole stream so a
// concurrent edit of the same draft waits, while other drafts stay
// editable) and the normal mail.draft.updated event on success — the
// same lock and event semantics as every other draft mutation.

// UploadMailDraftAttachment appends the streamed attachment to the
// draft and returns the updated owner view. filename must be a plain
// display name (no separators or controls); mime falls back to
// application/octet-stream when empty. A stale expectedRevision fails
// with *MailDraftRevisionConflictError carrying the current revision,
// before any byte is consumed.
func (s *Service) UploadMailDraftAttachment(ctx context.Context, pluginID, workspaceID, draftID string,
	expectedRevision int64, filename, mime string, r io.Reader) (MailDraftView, error) {
	if err := validateMailDraftScope(pluginID, workspaceID, draftID); err != nil {
		return MailDraftView{}, err
	}
	if err := wsmailarchive.ValidateDraftAttachmentFilename(filename); err != nil {
		return MailDraftView{}, mapMailDraftErr(err)
	}
	store, err := s.mailDraftStore()
	if err != nil {
		return MailDraftView{}, err
	}
	release, err := s.acquireMailDraftLock(ctx, draftID)
	if err != nil {
		return MailDraftView{}, err
	}
	defer release()
	updated, _, err := store.UploadDraftAttachment(ctx, pluginID, workspaceID, draftID, expectedRevision, filename, mime, r)
	if err != nil {
		return MailDraftView{}, mapMailDraftErr(err)
	}
	s.publishMailDraft(updated, "mail.draft.updated", "")
	return mailDraftView(updated)
}
