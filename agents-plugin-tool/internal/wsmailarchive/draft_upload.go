package wsmailarchive

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"strings"
	"unicode"
)

// Draft-attachment streaming upload: one revision-checked mutation that
// streams the request body through the same 128 KiB chunk staging as
// PutBlob and appends the resulting attachment reference to the draft,
// atomically. Scope and revision are verified inside the upload
// transaction before a single byte is read, so a stale upload consumes
// nothing; a cancelled, truncated, or otherwise failed stream rolls the
// whole transaction back — no staged chunks, no blob row, no draft
// reference, and no revision bump survive. There is no size cap: the
// stream is bounded only by the caller's reader and archive storage,
// matching PutBlob. The mutation preserves normal patch semantics
// (EditDraft): an undo snapshot of the prior content is pushed, the
// draft is marked human-edited, and the revision advances by one, so
// undoing right after an upload removes the attachment again.

// ValidateDraftAttachmentFilename rejects an attachment filename that
// cannot be a plain display name: empty or whitespace-only, surrounding
// whitespace, path separators ("/" or "\"), "." / ".." segments, or any
// control character. Filenames are metadata only — payloads are stored
// by SHA-256 — but a separator-bearing name must never reach the draft
// (or a later download), where it could be mistaken for a path. The
// check runs before any stream bytes are consumed; callers pass the
// raw query value byte-exact.
func ValidateDraftAttachmentFilename(filename string) error {
	if strings.TrimSpace(filename) == "" {
		return fmt.Errorf("%w: attachment filename is required", ErrInvalidDraft)
	}
	if filename != strings.TrimSpace(filename) {
		return fmt.Errorf("%w: attachment filename %q has surrounding whitespace", ErrInvalidDraft, filename)
	}
	if filename == "." || filename == ".." {
		return fmt.Errorf("%w: attachment filename %q is not a plain name", ErrInvalidDraft, filename)
	}
	if strings.ContainsAny(filename, `/\`) {
		return fmt.Errorf("%w: attachment filename %q must not contain path separators", ErrInvalidDraft, filename)
	}
	if strings.IndexFunc(filename, unicode.IsControl) >= 0 {
		return fmt.Errorf("%w: attachment filename %q contains control characters", ErrInvalidDraft, filename)
	}
	return nil
}

// UploadDraftAttachment streams r as a new attachment of the named draft
// at expectedRevision and returns the updated draft plus the appended
// reference. mime is trimmed; empty defaults to
// application/octet-stream (a deduplicated blob keeps the first
// writer's MIME, like PutBlob). The draft must exist in the exact
// plugin/workspace scope at expectedRevision — checked before r is
// read — else ErrDraftNotFound or *DraftRevisionConflict with nothing
// consumed and nothing stored. On success the blob, the draft blob
// reference set, the appended attachment, the undo snapshot and the
// revision bump commit together or not at all.
func (s *Store) UploadDraftAttachment(ctx context.Context, pluginID, workspaceExtID, draftID string,
	expectedRevision int64, filename, mime string, r io.Reader) (DraftWithSide, DraftAttachmentRef, error) {
	if err := ValidateDraftAttachmentFilename(filename); err != nil {
		return DraftWithSide{}, DraftAttachmentRef{}, err
	}
	if expectedRevision < 1 {
		return DraftWithSide{}, DraftAttachmentRef{}, fmt.Errorf("%w: expected revision must be >= 1", ErrInvalidDraft)
	}
	if r == nil {
		return DraftWithSide{}, DraftAttachmentRef{}, fmt.Errorf("%w: nil attachment stream", ErrInvalidDraft)
	}
	mime = strings.TrimSpace(mime)
	if mime == "" {
		mime = defaultMIME
	}
	if strings.ContainsAny(mime, "\r\n") {
		return DraftWithSide{}, DraftAttachmentRef{}, fmt.Errorf("%w: invalid mime %q", ErrInvalidDraft, mime)
	}
	if err := ctx.Err(); err != nil {
		return DraftWithSide{}, DraftAttachmentRef{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return DraftWithSide{}, DraftAttachmentRef{}, ErrStoreClosed
	}

	// Begin under retry before touching the stream; after this point the
	// transaction is never replayed (the stream cannot be rewound),
	// exactly like PutBlob.
	var tx *sql.Tx
	if err := busyRetry(ctx, func(shielded context.Context) error {
		var beginErr error
		tx, beginErr = s.db.BeginTx(shielded, nil)
		return beginErr
	}); err != nil {
		return DraftWithSide{}, DraftAttachmentRef{}, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	shielded, err := shield(ctx)
	if err != nil {
		return DraftWithSide{}, DraftAttachmentRef{}, err
	}

	// Scope + revision gate before any byte is consumed: a stale or
	// foreign-scope upload leaves the reader untouched.
	cur, side, err := loadDraftForMutationTx(shielded, tx, pluginID, workspaceExtID, draftID, expectedRevision, nil)
	if err != nil {
		return DraftWithSide{}, DraftAttachmentRef{}, err
	}
	atts, err := parseAttachments(cur)
	if err != nil {
		return DraftWithSide{}, DraftAttachmentRef{}, err
	}

	now := formatArchiveTime(s.nowUTC())
	blob, err := stageBlobTx(ctx, shielded, tx, r, mime, nil, "", now)
	if err != nil {
		return DraftWithSide{}, DraftAttachmentRef{}, err
	}
	ref := DraftAttachmentRef{
		SHA256:    blob.SHA256,
		Filename:  filename,
		MIME:      blob.MIME,
		SizeBytes: blob.SizeBytes,
	}
	// Make the new blob draft-owned inside this transaction so the
	// mutation's scope-ownership validation admits it; the reference
	// set replacement below then installs exactly the retained set.
	if err := insertBlobRefTx(shielded, tx, cur.Owner(), blob.SHA256); err != nil {
		return DraftWithSide{}, DraftAttachmentRef{}, err
	}

	stack, err := parseUndoStack(cur)
	if err != nil {
		return DraftWithSide{}, DraftAttachmentRef{}, err
	}
	snap, err := snapshotOf(cur, expectedRevision+1)
	if err != nil {
		return DraftWithSide{}, DraftAttachmentRef{}, err
	}
	stack = pushUndo(stack, snap)
	attsJSON, err := marshalAttachments(append(atts, ref))
	if err != nil {
		return DraftWithSide{}, DraftAttachmentRef{}, err
	}
	undoJSON, err := marshalUndoStack(stack)
	if err != nil {
		return DraftWithSide{}, DraftAttachmentRef{}, err
	}

	next := cur
	next.AttachmentsJSON = attsJSON
	next.UndoStackJSON = undoJSON
	next.BlobSHAs = retainedSHAs(append(atts, ref), stack)
	nextSide := side
	nextSide.HumanEdited = true
	nextSide.LastEditedBy = "human"

	out, err := writeDraftMutationTx(shielded, tx, cur, side, next, nextSide, expectedRevision, nil, nil, now)
	if err != nil {
		return DraftWithSide{}, DraftAttachmentRef{}, err
	}
	if err := tx.Commit(); err != nil {
		return DraftWithSide{}, DraftAttachmentRef{}, err
	}
	committed = true
	return out, ref, nil
}
