package wschat

import (
	"context"
	"io"

	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// Streaming draft-attachment upload (owner surface): appends one raw
// attachment stream to a draft at the expected revision. The store
// preflights scope and revision under its lock before consuming any
// bytes, spools the stream to a private file outside Store.mu and
// any SQLite transaction, then rechecks scope and revision (CAS) and
// commits the blob, the attachment reference and the revision bump
// atomically from the spool (see wsmailarchive.UploadDraftAttachment),
// so a stale or cancelled upload stores nothing and leaks no blob
// reference, and a slow stream never blocks unrelated archive work
// behind the store's global lock. This layer adds the per-draft
// serialization lock, held across the whole upload (spool included)
// so a concurrent edit of the same draft through this service waits,
// while other drafts stay editable; a direct archive write to the
// same draft instead races the commit-phase revision recheck and
// fails the upload with a conflict. Success publishes the normal
// mail.draft.updated event, like every other draft mutation.

// UploadMailDraftAttachment appends the streamed attachment to the
// draft and returns the updated owner view. filename must be a plain
// display name (no separators or controls); mime falls back to
// application/octet-stream when empty. A stale expectedRevision fails
// with *MailDraftRevisionConflictError carrying the current revision:
// before any byte is consumed when already stale at entry, or at the
// commit recheck when a concurrent write moved the revision while the
// stream was spooling.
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
