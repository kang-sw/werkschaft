package wsmailarchive

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// Draft-attachment streaming upload: one revision-checked mutation in
// three phases, so the slow caller stream never holds Store.mu or a
// SQLite transaction. Phase 1 (preflight) verifies draft scope and
// expected revision under Store.mu in a short transaction that is
// rolled back and released immediately, so a stale or foreign-scope
// upload consumes nothing. Phase 2 spools the raw stream in bounded
// 128 KiB chunks outside Store.mu and any transaction into a private
// spool file beside the archive database (no full payload in RAM).
// Phase 3 re-acquires Store.mu, re-verifies scope and revision inside
// the commit transaction (a concurrent same-draft write surfaces as a
// revision conflict with nothing stored), streams the spool through
// the same 128 KiB chunk staging as PutBlob, and appends the
// attachment reference atomically. A cancelled, truncated, or
// otherwise failed stream stores nothing: no staged chunks, no blob
// row, no draft reference, and no revision bump survive, and the
// spool file is closed and removed on every exit path. There is no
// size cap: the stream is bounded only by the caller's reader and
// archive storage, matching PutBlob. The mutation preserves normal
// patch semantics (EditDraft): an undo snapshot of the prior content
// is pushed, the draft is marked human-edited, and the revision
// advances by one, so undoing right after an upload removes the
// attachment again.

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
// plugin/workspace scope at expectedRevision — preflight-checked
// before r is read, and rechecked inside the commit transaction
// after spooling — else ErrDraftNotFound or *DraftRevisionConflict
// with nothing consumed (preflight) or nothing stored (commit
// recheck). On success the blob, the draft blob reference set, the
// appended attachment, the undo snapshot and the revision bump
// commit together or not at all.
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

	// Phase 1: preflight scope + revision under Store.mu, releasing
	// the lock immediately, so a stale or foreign-scope upload fails
	// before a single byte is read and no spool file is created.
	if err := s.preflightDraftRevision(ctx, pluginID, workspaceExtID, draftID, expectedRevision); err != nil {
		return DraftWithSide{}, DraftAttachmentRef{}, err
	}

	// Phase 2: spool the raw stream outside Store.mu and any SQLite
	// transaction into a private file beside the archive database.
	// createDraftUploadSpool is owner-only from the moment of creation
	// on every platform (0600 via os.CreateTemp on Unix; a protected
	// owner-only DACL via CREATE_NEW on Windows, where os.CreateTemp
	// would instead inherit the parent directory's ACL), so the raw
	// attachment bytes are never readable by anyone else even when the
	// archive directory is shared. Only one 128 KiB chunk is held in
	// RAM at a time.
	spool, err := createDraftUploadSpool(filepath.Dir(s.path))
	if err != nil {
		return DraftWithSide{}, DraftAttachmentRef{}, fmt.Errorf("wsmailarchive: create draft upload spool: %w", err)
	}
	spoolPath := spool.Name()
	defer func() {
		// Close before Remove on every exit path (success, conflict,
		// stream error, cancellation): Windows cannot unlink an open
		// file, so reversing this order would leak a locked temp.
		_ = spool.Close()
		_ = os.Remove(spoolPath)
	}()
	if err := spoolUploadStream(ctx, spool, r); err != nil {
		return DraftWithSide{}, DraftAttachmentRef{}, err
	}
	if _, err := spool.Seek(0, io.SeekStart); err != nil {
		return DraftWithSide{}, DraftAttachmentRef{}, fmt.Errorf("wsmailarchive: rewind draft upload spool: %w", err)
	}

	// Phase 3: commit. Re-acquire Store.mu and a transaction, re-verify
	// scope + revision, then stream the local spool through chunk
	// staging and append the attachment in the same transaction.
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return DraftWithSide{}, DraftAttachmentRef{}, ErrStoreClosed
	}

	// Begin under retry before touching the spool; after this point the
	// transaction is never replayed, exactly like PutBlob.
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

	// Scope + revision recheck before staged bytes are consumed: a
	// concurrent same-draft write during spooling surfaces here as a
	// conflict with zero blob rows stored and the spool discarded.
	cur, side, err := loadDraftForMutationTx(shielded, tx, pluginID, workspaceExtID, draftID, expectedRevision, nil)
	if err != nil {
		return DraftWithSide{}, DraftAttachmentRef{}, err
	}
	atts, err := parseAttachments(cur)
	if err != nil {
		return DraftWithSide{}, DraftAttachmentRef{}, err
	}

	now := formatArchiveTime(s.nowUTC())
	blob, err := stageBlobTx(ctx, shielded, tx, spool, mime, nil, "", now)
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

// preflightDraftRevision is phase 1 of UploadDraftAttachment: a short
// Store.mu-held transaction that verifies the draft exists in the
// exact scope at expectedRevision and is then rolled back, releasing
// the lock before any stream byte is consumed. The commit phase
// rechecks under the same predicate, so a write racing the spool
// phase cannot slip past — it surfaces as a revision conflict there.
func (s *Store) preflightDraftRevision(ctx context.Context, pluginID, workspaceExtID, draftID string,
	expectedRevision int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrStoreClosed
	}
	var tx *sql.Tx
	if err := busyRetry(ctx, func(shielded context.Context) error {
		var beginErr error
		tx, beginErr = s.db.BeginTx(shielded, nil)
		return beginErr
	}); err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	shielded, err := shield(ctx)
	if err != nil {
		return err
	}
	_, _, err = loadDraftForMutationTx(shielded, tx, pluginID, workspaceExtID, draftID, expectedRevision, nil)
	return err
}

// spoolUploadStream copies r to w in ChunkSize pieces outside any
// lock or transaction, checking ctx before every chunk. Any non-EOF
// read error (including a reader-returned io.ErrUnexpectedEOF, via
// readChunk) aborts the spool; the caller discards the file and
// stores nothing.
func spoolUploadStream(ctx context.Context, w io.Writer, r io.Reader) error {
	buf := make([]byte, ChunkSize)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := readChunk(r, buf)
		if n > 0 {
			if _, err := w.Write(buf[:n]); err != nil {
				return fmt.Errorf("wsmailarchive: write draft upload spool: %w", err)
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return fmt.Errorf("wsmailarchive: read attachment stream: %w", readErr)
		}
	}
}
