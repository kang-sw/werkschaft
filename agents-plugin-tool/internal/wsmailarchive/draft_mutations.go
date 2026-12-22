package wsmailarchive

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// --- transactional mutation core -----------------------------------------

// loadDraftForMutationTx is the read half of the mutation core: ensure
// the side table, scope-exact row read, optional exact-link check
// (before the revision, so a foreign session learns nothing), revision
// CAS, side read/synthesis and human-authored normalization. It runs
// inside the caller's transaction; the draft-attachment upload calls it
// before consuming any stream bytes so a stale or foreign-scope upload
// fails without touching the reader.
func loadDraftForMutationTx(ctx context.Context, tx *sql.Tx, pluginID, workspaceExtID, draftID string,
	expectedRevision int64, expectedLink *string) (Draft, DraftSideMeta, error) {
	if err := ensureDraftSideTx(ctx, tx); err != nil {
		return Draft{}, DraftSideMeta{}, err
	}
	cur, ok, err := getDraftRowTx(ctx, tx, pluginID, workspaceExtID, draftID, nil)
	if err != nil {
		return Draft{}, DraftSideMeta{}, err
	}
	if !ok {
		return Draft{}, DraftSideMeta{}, fmt.Errorf("%w: draft %q in scope %s/%s", ErrDraftNotFound, draftID, pluginID, workspaceExtID)
	}
	if expectedLink != nil && cur.AILinkedSessionKey != *expectedLink {
		return Draft{}, DraftSideMeta{}, fmt.Errorf("%w: draft %q in scope %s/%s", ErrDraftAccessDenied, draftID, pluginID, workspaceExtID)
	}
	if cur.Revision != expectedRevision {
		return Draft{}, DraftSideMeta{}, &DraftRevisionConflict{DraftID: draftID, CurrentRevision: cur.Revision, ExpectedRevision: expectedRevision}
	}
	side, hasSide, err := readSideTx(ctx, tx, cur.DraftID)
	if err != nil {
		return Draft{}, DraftSideMeta{}, err
	}
	if !hasSide {
		side = synthSide(cur)
	}
	// Legacy/raw human rows may carry nonempty creation-time content
	// without the HumanEdited marker (written before creation set it,
	// or through the raw API with no side row at all). Normalize
	// before apply so this mutation — link, tab change, or the AI
	// proposal below — sees and persists the accurate marker instead
	// of overwriting human content. AI-authored content
	// (LastEditedBy="ai", e.g. a direct fill of an empty human draft)
	// is not marked.
	side = normalizeHumanAuthoredSide(cur, side)
	return cur, side, nil
}

// writeDraftMutationTx is the write half of the mutation core: scope/link
// preservation checks, normalization, blob-ownership validation, the
// beforeCommit hook, the UPDATE whose predicate repeats revision (and
// link, for AI commits), blob reference replacement, and the side
// upsert. It runs inside the caller's transaction.
func writeDraftMutationTx(ctx context.Context, tx *sql.Tx, cur Draft, side DraftSideMeta,
	next Draft, nextSide DraftSideMeta, expectedRevision int64, expectedLink *string,
	beforeCommit func(ctx context.Context, tx *sql.Tx) error, now string) (DraftWithSide, error) {
	if next.DraftID != cur.DraftID || next.PluginID != cur.PluginID || next.WorkspaceExtID != cur.WorkspaceExtID {
		return DraftWithSide{}, fmt.Errorf("%w: mutation must not move a draft across scope", ErrInvalidDraft)
	}
	if expectedLink != nil && next.AILinkedSessionKey != *expectedLink {
		return DraftWithSide{}, fmt.Errorf("%w: AI mutation must not change the session link", ErrInvalidDraft)
	}
	next, err := normalizeDraft(next)
	if err != nil {
		return DraftWithSide{}, err
	}
	var shas []string
	if next.BlobSHAs != nil {
		shas, err = normalizeBlobs(next.BlobSHAs)
		if err != nil {
			return DraftWithSide{}, err
		}
		if err := requireScopeOwnedBlobsTx(ctx, tx, cur.PluginID, cur.WorkspaceExtID, shas); err != nil {
			return DraftWithSide{}, err
		}
	}
	if beforeCommit != nil {
		if err := beforeCommit(ctx, tx); err != nil {
			return DraftWithSide{}, err
		}
	}
	query := `
		UPDATE mail_drafts SET origin = ?, ai_linked_session_key = ?, tab_open = ?, has_notice_dot = ?,
			reply_thread_id = ?, in_reply_to = ?, to_json = ?, cc_json = ?, bcc_json = ?,
			subject = ?, body = ?, attachments_json = ?, pending_ai_diff_json = ?, undo_stack_json = ?,
			revision = revision + 1, updated_at = ?
		WHERE draft_id = ? AND plugin_id = ? AND workspace_ext_id = ? AND revision = ?`
	args := []any{
		next.Origin, next.AILinkedSessionKey, boolToInt(next.TabOpen), boolToInt(next.HasNoticeDot),
		next.ReplyThreadID, next.InReplyTo, emptyDefault(next.ToJSON, "[]"), emptyDefault(next.CcJSON, "[]"),
		emptyDefault(next.BccJSON, "[]"), next.Subject, next.Body, emptyDefault(next.AttachmentsJSON, "[]"),
		next.PendingAIDiffJSON, emptyDefault(next.UndoStackJSON, "[]"), now,
		cur.DraftID, cur.PluginID, cur.WorkspaceExtID, expectedRevision,
	}
	if expectedLink != nil {
		query += ` AND ai_linked_session_key = ?`
		args = append(args, *expectedLink)
	}
	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return DraftWithSide{}, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return DraftWithSide{}, err
	}
	if n != 1 {
		return DraftWithSide{}, &DraftRevisionConflict{DraftID: cur.DraftID, CurrentRevision: cur.Revision, ExpectedRevision: expectedRevision}
	}
	if shas != nil {
		if err := replaceDraftBlobsTx(ctx, tx, cur.DraftID, shas); err != nil {
			return DraftWithSide{}, err
		}
		next.BlobSHAs = append([]string{}, shas...)
	} else {
		refs, err := draftBlobsTx(ctx, tx, cur.DraftID)
		if err != nil {
			return DraftWithSide{}, err
		}
		next.BlobSHAs = refs
	}
	next.Revision = expectedRevision + 1
	next.CreatedAt = cur.CreatedAt
	next.UpdatedAt = now
	nextSide.UpdatedAt = now
	if nextSide.CreatedAt == "" {
		nextSide.CreatedAt = side.CreatedAt
	}
	if err := upsertSideTx(ctx, tx, nextSide); err != nil {
		return DraftWithSide{}, err
	}
	return DraftWithSide{Draft: next, Side: nextSide}, nil
}

// mutateDraft runs one revision-checked mutation in a single transaction:
// scope-exact read, optional exact-link check, revision CAS, apply, blob
// validation, the beforeCommit hook, then the UPDATE whose predicate
// repeats revision (and link, for AI commits). expectedLink non-nil means
// "the stored ai_linked_session_key must equal this value" — checked
// BEFORE the revision so a foreign session learns nothing (no conflict
// revision, no not-found distinction). beforeCommit runs inside the
// transaction after apply: it must be replay-safe (the store replays on
// SQLITE_BUSY), fast, and must never call back into this Store (the store
// mutex is held). Reading other stores boundedly (the host's folder-grant
// prefs) is the intended use, mirroring CreateProposal's BeforeCommit.
func (s *Store) mutateDraft(
	ctx context.Context,
	pluginID, workspaceExtID, draftID string,
	expectedRevision int64,
	expectedLink *string,
	beforeCommit func(ctx context.Context, tx *sql.Tx) error,
	apply func(cur Draft, side DraftSideMeta) (Draft, DraftSideMeta, error),
) (DraftWithSide, error) {
	if expectedRevision < 1 {
		return DraftWithSide{}, fmt.Errorf("%w: expected revision must be >= 1", ErrInvalidDraft)
	}
	now := formatArchiveTime(s.nowUTC())
	var out DraftWithSide
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		cur, side, err := loadDraftForMutationTx(shielded, tx, pluginID, workspaceExtID, draftID, expectedRevision, expectedLink)
		if err != nil {
			return err
		}
		next, nextSide, err := apply(cur, side)
		if err != nil {
			return err
		}
		written, err := writeDraftMutationTx(shielded, tx, cur, side, next, nextSide, expectedRevision, expectedLink, beforeCommit, now)
		if err != nil {
			return err
		}
		out = written
		return nil
	})
	if err != nil {
		return DraftWithSide{}, err
	}
	return out, nil
}

func applyContent(next *Draft, to, cc, bcc []string, subject, body string, atts []DraftAttachmentRef, replyThreadID, inReplyTo string) error {
	attsJSON, err := marshalAttachments(atts)
	if err != nil {
		return err
	}
	next.ToJSON = marshalRecipients(to)
	next.CcJSON = marshalRecipients(cc)
	next.BccJSON = marshalRecipients(bcc)
	next.Subject = subject
	next.Body = body
	next.AttachmentsJSON = attsJSON
	next.ReplyThreadID = replyThreadID
	next.InReplyTo = inReplyTo
	return nil
}

// DraftContentEdit is a human content patch: nil fields keep the current
// value, non-nil fields replace it (an explicit empty recipient list or
// attachment set clears that field — removals are never mishandled as
// "unspecified").
type DraftContentEdit struct {
	Subject       *string
	Body          *string
	To            *[]string
	CC            *[]string
	BCC           *[]string
	ReplyThreadID *string
	InReplyTo     *string
	Attachments   *[]DraftAttachmentRef
}

// EditDraft applies a human content edit at expectedRevision: pushes an
// undo snapshot of the prior content, marks the draft human-edited, and
// preserves the session link, tab state and any pending AI diff (whose
// base revision now simply no longer matches, so a stale apply fails).
func (s *Store) EditDraft(ctx context.Context, pluginID, workspaceExtID, draftID string, expectedRevision int64, edit DraftContentEdit) (DraftWithSide, error) {
	return s.mutateDraft(ctx, pluginID, workspaceExtID, draftID, expectedRevision, nil, nil,
		func(cur Draft, side DraftSideMeta) (Draft, DraftSideMeta, error) {
			to, cc, bcc, err := draftRecipients(cur)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			atts, err := parseAttachments(cur)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			if edit.To != nil {
				to = normalizeRecipients(*edit.To)
			}
			if edit.CC != nil {
				cc = normalizeRecipients(*edit.CC)
			}
			if edit.BCC != nil {
				bcc = normalizeRecipients(*edit.BCC)
			}
			subject, body := cur.Subject, cur.Body
			if edit.Subject != nil {
				subject = *edit.Subject
			}
			if edit.Body != nil {
				body = *edit.Body
			}
			replyThreadID, inReplyTo := cur.ReplyThreadID, cur.InReplyTo
			if edit.ReplyThreadID != nil {
				replyThreadID = *edit.ReplyThreadID
			}
			if edit.InReplyTo != nil {
				inReplyTo = *edit.InReplyTo
			}
			if edit.Attachments != nil {
				atts, err = validateAttachmentRefs(*edit.Attachments)
				if err != nil {
					return Draft{}, DraftSideMeta{}, err
				}
			}
			stack, err := parseUndoStack(cur)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			snap, err := snapshotOf(cur, expectedRevision+1)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			stack = pushUndo(stack, snap)
			next := cur
			if err := applyContent(&next, to, cc, bcc, subject, body, atts, replyThreadID, inReplyTo); err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			undoJSON, err := marshalUndoStack(stack)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			next.UndoStackJSON = undoJSON
			next.BlobSHAs = retainedSHAs(atts, stack)
			side.HumanEdited = true
			side.LastEditedBy = "human"
			return next, side, nil
		})
}

// SetDraftTabOpen is the close/open-tab mutation: revision-checked, but
// never a delete and never linked to undo. Opening clears the notice dot;
// closing preserves it (the drafts list still signals the unread AI tab).
func (s *Store) SetDraftTabOpen(ctx context.Context, pluginID, workspaceExtID, draftID string, expectedRevision int64, open bool) (DraftWithSide, error) {
	return s.mutateDraft(ctx, pluginID, workspaceExtID, draftID, expectedRevision, nil, nil,
		func(cur Draft, side DraftSideMeta) (Draft, DraftSideMeta, error) {
			next := cur
			next.TabOpen = open
			if open {
				next.HasNoticeDot = false
			}
			next.BlobSHAs = nil
			return next, side, nil
		})
}

func validSessionKey(key string) bool {
	return strings.TrimSpace(key) != "" && key == strings.TrimSpace(key)
}

// LinkDraft attaches the draft to exactly sessionKey (human action).
// A privacy transition invalidates any pending AI diff: the pending
// proposal was made under the old link and must never become applyable
// under a different one. Link changes are not undoable.
func (s *Store) LinkDraft(ctx context.Context, pluginID, workspaceExtID, draftID string, expectedRevision int64, sessionKey string) (DraftWithSide, error) {
	if !validSessionKey(sessionKey) {
		return DraftWithSide{}, fmt.Errorf("%w: session key must be nonblank without surrounding whitespace", ErrInvalidDraft)
	}
	return s.mutateDraft(ctx, pluginID, workspaceExtID, draftID, expectedRevision, nil, nil,
		func(cur Draft, side DraftSideMeta) (Draft, DraftSideMeta, error) {
			next := cur
			next.AILinkedSessionKey = sessionKey
			next.PendingAIDiffJSON = ""
			next.BlobSHAs = nil
			return next, side, nil
		})
}

// UnlinkDraft detaches the draft from its AI session (human action),
// making it private. Like LinkDraft it clears any pending AI diff and is
// not undoable.
func (s *Store) UnlinkDraft(ctx context.Context, pluginID, workspaceExtID, draftID string, expectedRevision int64) (DraftWithSide, error) {
	return s.mutateDraft(ctx, pluginID, workspaceExtID, draftID, expectedRevision, nil, nil,
		func(cur Draft, side DraftSideMeta) (Draft, DraftSideMeta, error) {
			next := cur
			next.AILinkedSessionKey = ""
			next.PendingAIDiffJSON = ""
			next.BlobSHAs = nil
			return next, side, nil
		})
}

// ApplyPendingDraftDiff lands the pending AI proposal on the draft. The
// caller's expected revision must be current, and the pending diff's
// base revision must be exactly one behind it (the proposal commit's own
// revision): any later mutation makes the diff stale and the apply fails
// with a revision conflict (the draft and the pending diff are left
// untouched; a fresh proposal is required).
// Landing pushes an undo snapshot (so the apply itself is undoable) and
// marks the content AI-edited.
func (s *Store) ApplyPendingDraftDiff(ctx context.Context, pluginID, workspaceExtID, draftID string, expectedRevision int64) (DraftWithSide, error) {
	return s.mutateDraft(ctx, pluginID, workspaceExtID, draftID, expectedRevision, nil, nil,
		func(cur Draft, side DraftSideMeta) (Draft, DraftSideMeta, error) {
			pending, err := parsePending(cur)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			if pending == nil {
				return Draft{}, DraftSideMeta{}, fmt.Errorf("%w: draft %q", ErrDraftNoPendingDiff, draftID)
			}
			// The pending diff was attached at BaseRevision and its own
			// commit produced BaseRevision+1. Any later mutation (human
			// edit, tab change, another proposal) moves past that, making
			// the diff stale: apply then conflicts and changes nothing.
			if pending.BaseRevision != cur.Revision-1 {
				return Draft{}, DraftSideMeta{}, &DraftRevisionConflict{DraftID: draftID, CurrentRevision: cur.Revision, ExpectedRevision: pending.BaseRevision + 1}
			}
			atts, err := parseAttachments(cur)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			stack, err := parseUndoStack(cur)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			snap, err := snapshotOf(cur, expectedRevision+1)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			stack = pushUndo(stack, snap)
			next := cur
			if err := applyContent(&next, pending.ProposedTo, pending.ProposedCC, pending.ProposedBCC,
				pending.ProposedSubject, pending.ProposedBody, atts, cur.ReplyThreadID, cur.InReplyTo); err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			undoJSON, err := marshalUndoStack(stack)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			next.UndoStackJSON = undoJSON
			next.PendingAIDiffJSON = ""
			next.BlobSHAs = retainedSHAs(atts, stack)
			side.AIEdited = true
			side.LastEditedBy = "human"
			return next, side, nil
		})
}

// DiscardPendingDraftDiff drops the pending AI proposal without touching
// content. It is revision-checked, pushes no undo snapshot and does not
// settle the alias.
func (s *Store) DiscardPendingDraftDiff(ctx context.Context, pluginID, workspaceExtID, draftID string, expectedRevision int64) (DraftWithSide, error) {
	return s.mutateDraft(ctx, pluginID, workspaceExtID, draftID, expectedRevision, nil, nil,
		func(cur Draft, side DraftSideMeta) (Draft, DraftSideMeta, error) {
			pending, err := parsePending(cur)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			if pending == nil {
				return Draft{}, DraftSideMeta{}, fmt.Errorf("%w: draft %q", ErrDraftNoPendingDiff, draftID)
			}
			next := cur
			next.PendingAIDiffJSON = ""
			next.BlobSHAs = nil
			return next, side, nil
		})
}

// UndoDraft restores the newest undo snapshot's content at
// expectedRevision. The snapshot's ResultRevision must equal the current
// revision (matching-revision undo); undo restores content only — never
// the session link, tab state or a pending diff (any pending diff is
// cleared, since its base no longer describes the content) — and it can
// never un-send a settled draft because settled drafts no longer exist.
func (s *Store) UndoDraft(ctx context.Context, pluginID, workspaceExtID, draftID string, expectedRevision int64) (DraftWithSide, error) {
	return s.mutateDraft(ctx, pluginID, workspaceExtID, draftID, expectedRevision, nil, nil,
		func(cur Draft, side DraftSideMeta) (Draft, DraftSideMeta, error) {
			stack, err := parseUndoStack(cur)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			if len(stack) == 0 {
				return Draft{}, DraftSideMeta{}, fmt.Errorf("%w: draft %q", ErrDraftNothingToUndo, draftID)
			}
			top := stack[len(stack)-1]
			if top.ResultRevision != cur.Revision {
				return Draft{}, DraftSideMeta{}, &DraftRevisionConflict{DraftID: draftID, CurrentRevision: cur.Revision, ExpectedRevision: cur.Revision}
			}
			stack = stack[:len(stack)-1]
			next := cur
			if err := applyContent(&next, top.To, top.CC, top.BCC, top.Subject, top.Body,
				top.Attachments, top.ReplyThreadID, top.InReplyTo); err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			undoJSON, err := marshalUndoStack(stack)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			next.UndoStackJSON = undoJSON
			next.PendingAIDiffJSON = ""
			next.BlobSHAs = retainedSHAs(top.Attachments, stack)
			side.HumanEdited = true
			side.LastEditedBy = "human"
			return next, side, nil
		})
}

// settleDraftTx deletes the draft row (CAS) and settles its side row in
// the same transaction, so the legacy alias resolves to the settled state
// immediately and atomically with the draft's disappearance.
func (s *Store) settleDraft(ctx context.Context, pluginID, workspaceExtID, draftID string, expectedRevision int64, settle func(side DraftSideMeta) DraftSideMeta) (DraftSideMeta, error) {
	if expectedRevision < 1 {
		return DraftSideMeta{}, fmt.Errorf("%w: expected revision must be >= 1", ErrInvalidDraft)
	}
	now := formatArchiveTime(s.nowUTC())
	var out DraftSideMeta
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		if err := ensureDraftSideTx(shielded, tx); err != nil {
			return err
		}
		cur, ok, err := getDraftRowTx(shielded, tx, pluginID, workspaceExtID, draftID, nil)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("%w: draft %q in scope %s/%s", ErrDraftNotFound, draftID, pluginID, workspaceExtID)
		}
		if cur.Revision != expectedRevision {
			return &DraftRevisionConflict{DraftID: draftID, CurrentRevision: cur.Revision, ExpectedRevision: expectedRevision}
		}
		side, hasSide, err := readSideTx(shielded, tx, cur.DraftID)
		if err != nil {
			return err
		}
		if !hasSide {
			side = synthSide(cur)
		}
		if _, err := deleteDraftTx(shielded, tx, pluginID, workspaceExtID, draftID, expectedRevision, true); err != nil {
			return err
		}
		side = settle(side)
		side.UpdatedAt = now
		if err := upsertSideTx(shielded, tx, side); err != nil {
			return err
		}
		out = side
		return nil
	})
	if err != nil {
		return DraftSideMeta{}, err
	}
	return out, nil
}

// DeleteDraftWithSide is the explicit, CAS-guarded permanent delete: the
// draft row and its blob references go away (orphaned blobs collected),
// and the side row settles the alias as dismissed.
func (s *Store) DeleteDraftWithSide(ctx context.Context, pluginID, workspaceExtID, draftID string, expectedRevision int64) (DraftSideMeta, error) {
	return s.settleDraft(ctx, pluginID, workspaceExtID, draftID, expectedRevision, func(side DraftSideMeta) DraftSideMeta {
		side.AliasState = DraftAliasDismissed
		return side
	})
}

// SettleDraftSent records a completed human send against a draft and
// removes the draft row in the same CAS transaction. Send retries are
// idempotent because the host derives the adapter client_msg_id
// deterministically from the draft ID; a retry after a crash between the
// adapter send and this settle re-derives the same client_msg_id, gets
// the committed result back without a second adapter send, and settles.
func (s *Store) SettleDraftSent(ctx context.Context, pluginID, workspaceExtID, draftID string, expectedRevision int64, clientMsgID, resultExtMsgID string) (DraftSideMeta, error) {
	return s.settleDraft(ctx, pluginID, workspaceExtID, draftID, expectedRevision, func(side DraftSideMeta) DraftSideMeta {
		side.AliasState = DraftAliasSent
		side.ClientMsgID = clientMsgID
		side.ResultExtMsgID = resultExtMsgID
		return side
	})
}

// ReuseDraftBlobForMessage adds a message-owner reference to an
// already-archived blob that one precise draft owns, returning its
// authoritative metadata. This is the host-side transfer for a streamed
// draft send: the bytes were committed under the draft owner, and the
// sent message (a different owner) inherits the same SHA-256 content
// without re-streaming.
//
// The grant is exact, never ambient: draftOwner must name the one
// originating draft in the same plugin/workspace scope as newOwner, the
// blob must be a current attachment of that draft (a hash any other
// draft in scope owns — including one retained only by an undo snapshot
// — grants nothing), and expectedSize must equal the archived blob size.
// Every check runs inside the transaction BEFORE the message-owner
// reference is inserted, so a wrong draft, an undo-only hash, or a false
// expected size leaves no grant behind (false, nil). Scope mismatches
// and malformed owners are caller errors (ErrInvalidOwner).
func (s *Store) ReuseDraftBlobForMessage(ctx context.Context, newOwner Owner, draftOwner Owner, sha string, expectedSize int64) (Blob, bool, error) {
	if !newOwner.Valid() || newOwner.DraftID != "" || !draftOwner.Valid() ||
		draftOwner.DraftID == "" || draftOwner.ExtMsgID != "" ||
		draftOwner.PluginID != newOwner.PluginID ||
		draftOwner.WorkspaceExtID != newOwner.WorkspaceExtID || expectedSize < 0 {
		return Blob{}, false, ErrInvalidOwner
	}
	normalized, ok := normalizeSHA(sha)
	if !ok {
		return Blob{}, false, nil
	}
	var blob Blob
	var found bool
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(shielded,
			`SELECT size_bytes, mime FROM mail_blobs WHERE sha256 = ?`, normalized).Scan(&blob.SizeBytes, &blob.MIME); err != nil {
			if err == sql.ErrNoRows {
				return nil
			}
			return err
		}
		// Size is validated before any grant: a false declared size
		// must not leave a message-owner reference behind.
		if blob.SizeBytes != expectedSize {
			return nil
		}
		// Precise ownership: the blob must be held by the named draft
		// AND listed among its current attachments. Undo-retained
		// hashes live in mail_draft_blobs too, but are not current
		// attachments and grant nothing here.
		var attachmentsJSON string
		err := tx.QueryRowContext(shielded,
			`SELECT d.attachments_json FROM mail_drafts d JOIN mail_draft_blobs db ON db.draft_id = d.draft_id
			 WHERE d.draft_id = ? AND d.plugin_id = ? AND d.workspace_ext_id = ? AND db.sha256 = ?`,
			draftOwner.DraftID, draftOwner.PluginID, draftOwner.WorkspaceExtID, normalized).Scan(&attachmentsJSON)
		if err != nil {
			if err == sql.ErrNoRows {
				return nil
			}
			return err
		}
		atts, err := parseAttachments(Draft{AttachmentsJSON: attachmentsJSON})
		if err != nil {
			return err
		}
		current := false
		for _, att := range atts {
			if !att.ExternalLink && att.SHA256 == normalized {
				current = true
				break
			}
		}
		if !current {
			return nil
		}
		if err := insertBlobRefTx(shielded, tx, newOwner, normalized); err != nil {
			return err
		}
		blob.SHA256 = normalized
		found = true
		return nil
	})
	if err != nil {
		return Blob{}, false, err
	}
	return blob, found, nil
}

// --- AI proposals ----------------------------------------------------------

// DraftAIProposal is one AI edit proposal against a linked draft. Nil
// fields keep the draft's current values; non-nil recipient slices are
// the full proposed vectors (explicit removals included).
type DraftAIProposal struct {
	Summary string
	Subject *string
	Body    *string
	To      *[]string
	CC      *[]string
	BCC     *[]string
}

// DraftCommitCheck is invoked inside the propose transaction, after the
// link+revision checks and immediately before the write, with the source
// folder IDs resolved from the draft's reply references — plus its
// source-conversation folder, when set — inside that same transaction
// (sorted, de-duplicated). It mirrors CreateProposal's BeforeCommit:
// replay-safe, fast, and must not call back into the archive Store.
// Returning an error aborts the proposal with no write.
type DraftCommitCheck func(sourceFolderIDs []string) error

// commitSourceFoldersTx resolves the folder IDs an AI create/edit
// commit must re-check grants for, inside the caller's transaction:
// every folder holding a member of the referenced threads, plus the
// source-conversation folder when set. A supplied-but-blank reference
// (reply refs or source conversation) or a reference that no longer
// resolves fails closed with ErrDraftAccessDenied.
func commitSourceFoldersTx(ctx context.Context, tx *sql.Tx, pluginID, workspaceExtID, inReplyTo, replyThreadID, sourceConversationExtID string) ([]string, error) {
	denied := fmt.Errorf("%w: source folders in scope %s/%s", ErrDraftAccessDenied, pluginID, workspaceExtID)
	if sourceConversationExtID != "" && !validID(sourceConversationExtID) {
		return nil, denied
	}
	folders := []string{}
	if inReplyTo != "" || replyThreadID != "" {
		lookups, err := sourceFoldersTx(ctx, tx, pluginID, workspaceExtID,
			[]ReplyRef{{InReplyTo: inReplyTo, ReplyThreadID: replyThreadID}})
		if err != nil || len(lookups) != 1 || !lookups[0].Resolved {
			return nil, denied
		}
		folders = append(folders, lookups[0].folderIDs()...)
	}
	if sourceConversationExtID != "" {
		folders = append(folders, sourceConversationExtID)
	}
	sort.Strings(folders)
	out := folders[:0]
	for i, id := range folders {
		if i == 0 || id != folders[i-1] {
			out = append(out, id)
		}
	}
	return out, nil
}

// ProposeDraftEdit records one AI edit against the draft linked to exactly
// sessionKey at expectedRevision. If the draft is empty or untouched by
// the human, the proposal fills it immediately (pushing an undo snapshot)
// and directFill reports true. Otherwise it attaches a pending diff whose
// base_revision is the current revision; RecipientChanged compares the
// full proposed recipient vectors against the current ones.
//
// The commit-time source folders are re-resolved inside the mutation
// transaction (so a thread moved or revoked after the caller's pre-check
// is seen in its current folders) and handed to check for the host's
// per-folder grant re-check.
func (s *Store) ProposeDraftEdit(ctx context.Context, pluginID, workspaceExtID, draftID, sessionKey string, expectedRevision int64, proposal DraftAIProposal, check DraftCommitCheck) (DraftWithSide, bool, error) {
	if !validSessionKey(sessionKey) {
		return DraftWithSide{}, false, fmt.Errorf("%w: draft %q in scope %s/%s", ErrDraftAccessDenied, draftID, pluginID, workspaceExtID)
	}
	directFill := false
	out, err := s.mutateDraft(ctx, pluginID, workspaceExtID, draftID, expectedRevision, &sessionKey,
		func(txCtx context.Context, tx *sql.Tx) error {
			if check == nil {
				return nil
			}
			// Re-resolve inside this transaction from the stored refs
			// and side row: the row was just read in this tx, and
			// re-reading keeps this hook independent of apply ordering
			// and of any pre-check the caller ran before the tx.
			var inReplyTo, replyThreadID string
			if err := tx.QueryRowContext(txCtx,
				`SELECT in_reply_to, reply_thread_id FROM mail_drafts WHERE draft_id = ? AND plugin_id = ? AND workspace_ext_id = ?`,
				draftID, pluginID, workspaceExtID).Scan(&inReplyTo, &replyThreadID); err != nil {
				return err
			}
			side, hasSide, err := readSideTx(txCtx, tx, draftID)
			if err != nil {
				return err
			}
			sourceConversation := ""
			if hasSide {
				sourceConversation = side.SourceConversationExtID
			}
			folders, err := commitSourceFoldersTx(txCtx, tx, pluginID, workspaceExtID, inReplyTo, replyThreadID, sourceConversation)
			if err != nil {
				return err
			}
			return check(folders)
		},
		func(cur Draft, side DraftSideMeta) (Draft, DraftSideMeta, error) {
			to, cc, bcc, err := draftRecipients(cur)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			proposedTo, proposedCC, proposedBCC := to, cc, bcc
			if proposal.To != nil {
				proposedTo = normalizeRecipients(*proposal.To)
			}
			if proposal.CC != nil {
				proposedCC = normalizeRecipients(*proposal.CC)
			}
			if proposal.BCC != nil {
				proposedBCC = normalizeRecipients(*proposal.BCC)
			}
			subject, body := cur.Subject, cur.Body
			if proposal.Subject != nil {
				subject = *proposal.Subject
			}
			if proposal.Body != nil {
				body = *proposal.Body
			}
			atts, err := parseAttachments(cur)
			if err != nil {
				return Draft{}, DraftSideMeta{}, err
			}
			next := cur
			if draftContentEmpty(cur) || !humanAuthoredContent(cur, side) {
				stack, err := parseUndoStack(cur)
				if err != nil {
					return Draft{}, DraftSideMeta{}, err
				}
				snap, err := snapshotOf(cur, expectedRevision+1)
				if err != nil {
					return Draft{}, DraftSideMeta{}, err
				}
				stack = pushUndo(stack, snap)
				if err := applyContent(&next, proposedTo, proposedCC, proposedBCC, subject, body, atts, cur.ReplyThreadID, cur.InReplyTo); err != nil {
					return Draft{}, DraftSideMeta{}, err
				}
				undoJSON, err := marshalUndoStack(stack)
				if err != nil {
					return Draft{}, DraftSideMeta{}, err
				}
				next.UndoStackJSON = undoJSON
				next.PendingAIDiffJSON = ""
				next.BlobSHAs = retainedSHAs(atts, stack)
				side.AIEdited = true
				side.LastEditedBy = "ai"
				directFill = true
				return next, side, nil
			}
			pending := DraftPendingDiff{
				BaseRevision: cur.Revision, SessionKey: sessionKey, Summary: proposal.Summary,
				ProposedTo: proposedTo, ProposedCC: proposedCC, ProposedBCC: proposedBCC,
				ProposedSubject: subject, ProposedBody: body,
				RecipientChanged: recipientsChanged(proposedTo, to) || recipientsChanged(proposedCC, cc) || recipientsChanged(proposedBCC, bcc),
				CreatedAt:        formatArchiveTime(s.nowUTC()),
			}
			raw, err := json.Marshal(pending)
			if err != nil {
				return Draft{}, DraftSideMeta{}, fmt.Errorf("%w: pending diff: %v", ErrInvalidDraft, err)
			}
			next.PendingAIDiffJSON = string(raw)
			next.BlobSHAs = nil
			directFill = false
			return next, side, nil
		})
	if err != nil {
		return DraftWithSide{}, false, err
	}
	return out, directFill, nil
}
