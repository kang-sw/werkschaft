package wsmailarchive

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

var (
	// ErrInvalidDraft rejects a draft without scope/id or with a bad origin.
	ErrInvalidDraft = errors.New("wsmailarchive: invalid draft")
	// ErrDraftNotFound reports a draft absent in the named scope (including
	// present only in a different scope, which is indistinguishable).
	ErrDraftNotFound = errors.New("wsmailarchive: draft not found")
	// ErrDraftRevisionConflict reports a stale optimistic-concurrency CAS.
	ErrDraftRevisionConflict = errors.New("wsmailarchive: draft revision conflict")
	// ErrDraftExists reports a create colliding with an existing draft_id.
	ErrDraftExists = errors.New("wsmailarchive: draft already exists")
	// ErrDraftAccessDenied reports a draft the caller may not touch in the
	// requested capacity (for AI operations: the stored session link is not
	// exactly the caller's). It carries no revision or content, so an AI
	// caller cannot use it as an oracle across sessions.
	ErrDraftAccessDenied = errors.New("wsmailarchive: draft access denied")
)

// DraftRevisionConflict is a stale optimistic-concurrency CAS. It is only
// returned to a caller already proven entitled to the draft (the owner, or
// the exactly linked AI session whose link check passed in the same
// transaction), so carrying the current revision is safe there.
type DraftRevisionConflict struct {
	DraftID          string
	CurrentRevision  int64
	ExpectedRevision int64
}

func (e *DraftRevisionConflict) Error() string {
	return fmt.Sprintf("%s: draft %q at revision %d, expected %d",
		ErrDraftRevisionConflict, e.DraftID, e.CurrentRevision, e.ExpectedRevision)
}

func (e *DraftRevisionConflict) Unwrap() error { return ErrDraftRevisionConflict }

// Draft is one mail_drafts row plus its blob references.
//
// BlobSHAs is the atomic reference set: CreateDraft and UpdateDraftCAS apply
// it in the same transaction as the row when non-nil. Every hash must name a
// committed blob already owned within the draft's exact plugin/workspace
// scope (a message or draft reference there), else the whole write rolls
// back - a hash known from another account never grants reuse. On update,
// nil leaves references untouched; an empty non-nil slice clears them.
// GetDraft and ListDrafts populate it (sorted, non-nil). PutBlob with a
// draft Owner is the usual way attachments enter the set; this field covers
// draft-service saves that rearrange already-stored attachments.
type Draft struct {
	DraftID            string   `json:"draft_id"`
	PluginID           string   `json:"plugin_id"`
	WorkspaceExtID     string   `json:"workspace_ext_id"`
	Revision           int64    `json:"revision"`
	Origin             string   `json:"origin"` // "human" | "ai"
	AILinkedSessionKey string   `json:"ai_linked_session_key,omitempty"`
	TabOpen            bool     `json:"tab_open"`
	HasNoticeDot       bool     `json:"has_notice_dot"`
	ReplyThreadID      string   `json:"reply_thread_id,omitempty"`
	InReplyTo          string   `json:"in_reply_to,omitempty"`
	ToJSON             string   `json:"to_json,omitempty"`
	CcJSON             string   `json:"cc_json,omitempty"`
	BccJSON            string   `json:"bcc_json,omitempty"`
	Subject            string   `json:"subject,omitempty"`
	Body               string   `json:"body,omitempty"`
	AttachmentsJSON    string   `json:"attachments_json,omitempty"`
	PendingAIDiffJSON  string   `json:"pending_ai_diff_json,omitempty"`
	UndoStackJSON      string   `json:"undo_stack_json,omitempty"`
	CreatedAt          string   `json:"created_at"`
	UpdatedAt          string   `json:"updated_at"`
	BlobSHAs           []string `json:"blob_shas,omitempty"`
}

// Owner projects the draft into a blob Owner (same scope).
func (d Draft) Owner() Owner {
	return Owner{PluginID: d.PluginID, WorkspaceExtID: d.WorkspaceExtID, DraftID: d.DraftID}
}

const draftColumns = `draft_id, plugin_id, workspace_ext_id, revision, origin, ai_linked_session_key,
	tab_open, has_notice_dot, reply_thread_id, in_reply_to, to_json, cc_json, bcc_json,
	subject, body, attachments_json, pending_ai_diff_json, undo_stack_json, created_at, updated_at`

func scanDraftRow(row interface {
	Scan(dest ...any) error
}) (Draft, error) {
	var d Draft
	var tabOpen, notice int64
	err := row.Scan(&d.DraftID, &d.PluginID, &d.WorkspaceExtID, &d.Revision, &d.Origin,
		&d.AILinkedSessionKey, &tabOpen, &notice, &d.ReplyThreadID, &d.InReplyTo,
		&d.ToJSON, &d.CcJSON, &d.BccJSON, &d.Subject, &d.Body, &d.AttachmentsJSON,
		&d.PendingAIDiffJSON, &d.UndoStackJSON, &d.CreatedAt, &d.UpdatedAt)
	if err != nil {
		return d, err
	}
	d.TabOpen = tabOpen != 0
	d.HasNoticeDot = notice != 0
	d.BlobSHAs = []string{}
	return d, nil
}

func normalizeDraft(d Draft) (Draft, error) {
	// Plugin/workspace/draft IDs are opaque and preserved byte-exact;
	// Origin is a non-ID enum and keeps its canonicalisation.
	d.Origin = strings.TrimSpace(d.Origin)
	if !validID(d.PluginID) || !validID(d.WorkspaceExtID) {
		return d, fmt.Errorf("%w: plugin_id and workspace_ext_id are required", ErrInvalidDraft)
	}
	if d.Origin == "" {
		d.Origin = "human"
	}
	if d.Origin != "human" && d.Origin != "ai" {
		return d, fmt.Errorf("%w: origin %q must be human or ai", ErrInvalidDraft, d.Origin)
	}
	return d, nil
}

func normalizeBlobs(shas []string) ([]string, error) {
	if shas == nil {
		return nil, nil
	}
	out := make([]string, 0, len(shas))
	seen := make(map[string]struct{}, len(shas))
	for _, raw := range shas {
		sha, ok := normalizeSHA(raw)
		if !ok {
			return nil, fmt.Errorf("%w: malformed blob sha256 %q", ErrBlobNotFound, raw)
		}
		if _, dup := seen[sha]; dup {
			continue
		}
		seen[sha] = struct{}{}
		out = append(out, sha)
	}
	return out, nil
}

// requireScopeOwnedBlobsTx admits a draft reference set only when every hash
// names a committed blob that an existing message or draft already owns in
// this exact plugin/workspace scope. A blob owned only elsewhere (or by
// nobody) is denied even though its hash is known, so a new draft can never
// launder another account's payload into a readable reference.
func requireScopeOwnedBlobsTx(ctx context.Context, tx *sql.Tx, pluginID, workspaceExtID string, shas []string) error {
	for _, sha := range shas {
		var exists int64
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM mail_blobs WHERE sha256 = ?)`, sha).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return fmt.Errorf("%w: %s", ErrBlobNotFound, sha)
		}
		var owned int64
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM mail_message_blobs
				WHERE plugin_id = ? AND workspace_ext_id = ? AND sha256 = ?)
			OR EXISTS(
				SELECT 1 FROM mail_draft_blobs db
				JOIN mail_drafts d ON d.draft_id = db.draft_id
				WHERE db.sha256 = ? AND d.plugin_id = ? AND d.workspace_ext_id = ?)`,
			pluginID, workspaceExtID, sha, sha, pluginID, workspaceExtID).Scan(&owned); err != nil {
			return err
		}
		if owned == 0 {
			return fmt.Errorf("%w: %s", ErrBlobAccessDenied, sha)
		}
	}
	return nil
}

func replaceDraftBlobsTx(ctx context.Context, tx *sql.Tx, draftID string, shas []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM mail_draft_blobs WHERE draft_id = ?`, draftID); err != nil {
		return err
	}
	for _, sha := range shas {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO mail_draft_blobs(draft_id, sha256) VALUES (?, ?)`, draftID, sha); err != nil {
			return err
		}
	}
	return nil
}

func draftBlobsTx(ctx context.Context, tx *sql.Tx, draftID string) ([]string, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT sha256 FROM mail_draft_blobs WHERE draft_id = ? ORDER BY sha256`, draftID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var sha string
		if err := rows.Scan(&sha); err != nil {
			return nil, err
		}
		out = append(out, sha)
	}
	return out, rows.Err()
}

// insertDraftRowTx inserts out (revision/timestamps already set by the
// caller) and applies refSet atomically when non-nil.
func insertDraftRowTx(ctx context.Context, tx *sql.Tx, out Draft, refSet []string) error {
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO mail_drafts(`+draftColumns+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		out.DraftID, out.PluginID, out.WorkspaceExtID, out.Revision, out.Origin,
		out.AILinkedSessionKey, boolToInt(out.TabOpen), boolToInt(out.HasNoticeDot),
		out.ReplyThreadID, out.InReplyTo, emptyDefault(out.ToJSON, "[]"), emptyDefault(out.CcJSON, "[]"),
		emptyDefault(out.BccJSON, "[]"), out.Subject, out.Body, emptyDefault(out.AttachmentsJSON, "[]"),
		out.PendingAIDiffJSON, emptyDefault(out.UndoStackJSON, "[]"), out.CreatedAt, out.UpdatedAt); err != nil {
		return err
	}
	if refSet != nil {
		return replaceDraftBlobsTx(ctx, tx, out.DraftID, refSet)
	}
	return nil
}

// CreateDraft inserts a draft in its scope at revision 1 and applies
// BlobSHAs (when non-nil) atomically. An empty DraftID is generated. The
// stored row (with generated ID/revision/timestamps) is returned.
func (s *Store) CreateDraft(ctx context.Context, d Draft) (Draft, error) {
	var err error
	d, err = normalizeDraft(d)
	if err != nil {
		return Draft{}, err
	}
	if !validID(d.DraftID) {
		d.DraftID = uuid.NewString()
	}
	shas, err := normalizeBlobs(d.BlobSHAs)
	if err != nil {
		return Draft{}, err
	}
	now := formatArchiveTime(s.nowUTC())
	out := d
	err = s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		var exists int64
		if err := tx.QueryRowContext(shielded,
			`SELECT EXISTS(SELECT 1 FROM mail_drafts WHERE draft_id = ?)`, d.DraftID).Scan(&exists); err != nil {
			return err
		}
		if exists != 0 {
			return fmt.Errorf("%w: %q", ErrDraftExists, d.DraftID)
		}
		if err := requireScopeOwnedBlobsTx(shielded, tx, d.PluginID, d.WorkspaceExtID, shas); err != nil {
			return err
		}
		out = d
		out.Revision = 1
		out.CreatedAt = now
		out.UpdatedAt = now
		out.BlobSHAs = []string{}
		if err := insertDraftRowTx(shielded, tx, out, shas); err != nil {
			return err
		}
		if shas != nil {
			out.BlobSHAs = append(out.BlobSHAs, shas...)
		}
		return nil
	})
	if err != nil {
		return Draft{}, err
	}
	return out, nil
}

// GetDraft returns the draft in the named scope, with its blob references.
// A draft that exists only in another scope reports found=false.
func (s *Store) GetDraft(ctx context.Context, pluginID, workspaceExtID, draftID string) (Draft, bool, error) {
	var out Draft
	found := false
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		found = false
		d, err := scanDraftRow(tx.QueryRowContext(shielded,
			`SELECT `+draftColumns+` FROM mail_drafts WHERE draft_id = ? AND plugin_id = ? AND workspace_ext_id = ?`,
			draftID, pluginID, workspaceExtID))
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		shas, err := draftBlobsTx(shielded, tx, d.DraftID)
		if err != nil {
			return err
		}
		d.BlobSHAs = shas
		out, found = d, true
		return nil
	})
	return out, found, err
}

// ListDrafts returns every draft in the scope, newest first, with blob
// references populated per draft.
func (s *Store) ListDrafts(ctx context.Context, pluginID, workspaceExtID string) ([]Draft, error) {
	out := []Draft{}
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		out = out[:0]
		rows, err := tx.QueryContext(shielded,
			`SELECT `+draftColumns+` FROM mail_drafts
			 WHERE plugin_id = ? AND workspace_ext_id = ?
			 ORDER BY updated_at DESC, draft_id ASC`, pluginID, workspaceExtID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			d, err := scanDraftRow(rows)
			if err != nil {
				return err
			}
			out = append(out, d)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for i := range out {
			shas, err := draftBlobsTx(shielded, tx, out[i].DraftID)
			if err != nil {
				return err
			}
			out[i].BlobSHAs = shas
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Bounded draft-list limits. Lists never hydrate unrelated content: they
// run under an SQL LIMIT and do not load per-draft blob references.
const (
	DefaultDraftListLimit = 50
	MaxDraftListLimit     = 200
)

func normalizeDraftListLimit(limit int) int {
	if limit <= 0 {
		return DefaultDraftListLimit
	}
	if limit > MaxDraftListLimit {
		return MaxDraftListLimit
	}
	return limit
}

func scanDraftList(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]Draft, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Draft{}
	for rows.Next() {
		d, err := scanDraftRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ListDraftsBounded returns at most limit drafts in the scope, newest
// first. BlobSHAs is NOT populated (always empty): callers needing
// references use GetDraft, so listing never hydrates blob rows for drafts
// nobody asked to open.
func (s *Store) ListDraftsBounded(ctx context.Context, pluginID, workspaceExtID string, limit int) ([]Draft, error) {
	limit = normalizeDraftListLimit(limit)
	out := []Draft{}
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		var err error
		out, err = scanDraftList(shielded, tx,
			`SELECT `+draftColumns+` FROM mail_drafts
			 WHERE plugin_id = ? AND workspace_ext_id = ?
			 ORDER BY updated_at DESC, draft_id ASC LIMIT ?`, pluginID, workspaceExtID, limit)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ListLinkedDrafts returns at most limit drafts linked to exactly
// sessionKey (nonblank, byte-exact) in the scope, newest first, with no
// blob hydration. The session filter runs in SQL, so another session's
// drafts (linked or private) are never even read into memory. A blank
// session key matches nothing.
func (s *Store) ListLinkedDrafts(ctx context.Context, pluginID, workspaceExtID, sessionKey string, limit int) ([]Draft, error) {
	if strings.TrimSpace(sessionKey) == "" {
		return []Draft{}, nil
	}
	limit = normalizeDraftListLimit(limit)
	out := []Draft{}
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		var err error
		out, err = scanDraftList(shielded, tx,
			`SELECT `+draftColumns+` FROM mail_drafts
			 WHERE plugin_id = ? AND workspace_ext_id = ? AND ai_linked_session_key = ?
			 ORDER BY updated_at DESC, draft_id ASC LIMIT ?`, pluginID, workspaceExtID, sessionKey, limit)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// UpdateDraftCAS saves d only when the stored revision still equals
// expectedRevision, bumping it by one in the same transaction. Scope is
// part of the predicate: a draft from another scope reads as not found, a
// same-scope revision mismatch as ErrDraftRevisionConflict. When
// d.BlobSHAs is non-nil the reference set is replaced atomically in the
// same transaction (missing or unowned blobs roll back the whole save); nil leaves
// references untouched. CreatedAt is preserved from the stored row.
func (s *Store) UpdateDraftCAS(ctx context.Context, d Draft, expectedRevision int64) (Draft, error) {
	var err error
	d, err = normalizeDraft(d)
	if err != nil {
		return Draft{}, err
	}
	if strings.TrimSpace(d.DraftID) == "" {
		return Draft{}, fmt.Errorf("%w: draft_id is required", ErrInvalidDraft)
	}
	if expectedRevision < 1 {
		return Draft{}, fmt.Errorf("%w: expected revision must be >= 1", ErrInvalidDraft)
	}
	shas, err := normalizeBlobs(d.BlobSHAs)
	if err != nil {
		return Draft{}, err
	}
	now := formatArchiveTime(s.nowUTC())
	var out Draft
	err = s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		var currentRevision int64
		var createdAt string
		err := tx.QueryRowContext(shielded,
			`SELECT revision, created_at FROM mail_drafts WHERE draft_id = ? AND plugin_id = ? AND workspace_ext_id = ?`,
			d.DraftID, d.PluginID, d.WorkspaceExtID).Scan(&currentRevision, &createdAt)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: draft %q in scope %s/%s", ErrDraftNotFound, d.DraftID, d.PluginID, d.WorkspaceExtID)
		}
		if err != nil {
			return err
		}
		if currentRevision != expectedRevision {
			return fmt.Errorf("%w: draft %q at revision %d, expected %d",
				ErrDraftRevisionConflict, d.DraftID, currentRevision, expectedRevision)
		}
		if shas != nil {
			if err := requireScopeOwnedBlobsTx(shielded, tx, d.PluginID, d.WorkspaceExtID, shas); err != nil {
				return err
			}
		}
		res, err := tx.ExecContext(shielded, `
			UPDATE mail_drafts SET origin = ?, ai_linked_session_key = ?, tab_open = ?, has_notice_dot = ?,
				reply_thread_id = ?, in_reply_to = ?, to_json = ?, cc_json = ?, bcc_json = ?,
				subject = ?, body = ?, attachments_json = ?, pending_ai_diff_json = ?, undo_stack_json = ?,
				revision = revision + 1, updated_at = ?
			WHERE draft_id = ? AND plugin_id = ? AND workspace_ext_id = ? AND revision = ?`,
			d.Origin, d.AILinkedSessionKey, boolToInt(d.TabOpen), boolToInt(d.HasNoticeDot),
			d.ReplyThreadID, d.InReplyTo, emptyDefault(d.ToJSON, "[]"), emptyDefault(d.CcJSON, "[]"),
			emptyDefault(d.BccJSON, "[]"), d.Subject, d.Body, emptyDefault(d.AttachmentsJSON, "[]"),
			d.PendingAIDiffJSON, emptyDefault(d.UndoStackJSON, "[]"), now,
			d.DraftID, d.PluginID, d.WorkspaceExtID, expectedRevision)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return fmt.Errorf("%w: draft %q at revision %d, expected %d",
				ErrDraftRevisionConflict, d.DraftID, currentRevision, expectedRevision)
		}
		out = d
		out.Revision = expectedRevision + 1
		out.CreatedAt = createdAt
		out.UpdatedAt = now
		if shas != nil {
			if err := replaceDraftBlobsTx(shielded, tx, d.DraftID, shas); err != nil {
				return err
			}
			out.BlobSHAs = append([]string{}, shas...)
		} else {
			refs, err := draftBlobsTx(shielded, tx, d.DraftID)
			if err != nil {
				return err
			}
			out.BlobSHAs = refs
		}
		return nil
	})
	if err != nil {
		return Draft{}, err
	}
	return out, nil
}

// deleteDraftTx removes the draft row (and garbage-collects blobs whose
// last reference it held) inside tx. expectedRevision > 0 makes the delete
// a CAS: a mismatch fails with *DraftRevisionConflict and deletes nothing.
// A draft absent in the named scope reports deleted=false; cas=true turns
// that absence into ErrDraftNotFound so CAS callers can tell "already gone"
// from "deleted".
func deleteDraftTx(ctx context.Context, tx *sql.Tx, pluginID, workspaceExtID, draftID string, expectedRevision int64, cas bool) (bool, error) {
	shas, err := draftBlobsTx(ctx, tx, draftID)
	if err != nil {
		return false, err
	}
	// Scope check first: refs are keyed by draft_id alone, so confirm
	// the draft belongs to the named scope before touching anything.
	var currentRevision int64
	err = tx.QueryRowContext(ctx,
		`SELECT revision FROM mail_drafts WHERE draft_id = ? AND plugin_id = ? AND workspace_ext_id = ?`,
		draftID, pluginID, workspaceExtID).Scan(&currentRevision)
	if errors.Is(err, sql.ErrNoRows) {
		if cas {
			return false, fmt.Errorf("%w: draft %q in scope %s/%s", ErrDraftNotFound, draftID, pluginID, workspaceExtID)
		}
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if cas && currentRevision != expectedRevision {
		return false, &DraftRevisionConflict{DraftID: draftID, CurrentRevision: currentRevision, ExpectedRevision: expectedRevision}
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM mail_drafts WHERE draft_id = ? AND plugin_id = ? AND workspace_ext_id = ?`,
		draftID, pluginID, workspaceExtID); err != nil {
		return false, err
	}
	for _, sha := range shas {
		if err := deleteBlobIfOrphanedTx(ctx, tx, sha); err != nil {
			return false, err
		}
	}
	return true, nil
}

// DeleteDraft removes the draft in the named scope and, in the same
// transaction, garbage-collects blobs whose last reference (message or
// draft) it held. Tab closing is not deletion: only this explicit delete
// releases draft ownership. Reports whether a draft was removed.
func (s *Store) DeleteDraft(ctx context.Context, pluginID, workspaceExtID, draftID string) (bool, error) {
	deleted := false
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		var err error
		deleted, err = deleteDraftTx(shielded, tx, pluginID, workspaceExtID, draftID, 0, false)
		return err
	})
	return deleted, err
}

// DeleteDraftCAS is DeleteDraft guarded by an expected revision: the
// explicit-delete counterpart of UpdateDraftCAS. Closing a tab must use a
// revision-checked update instead; only this CAS delete is permanent.
func (s *Store) DeleteDraftCAS(ctx context.Context, pluginID, workspaceExtID, draftID string, expectedRevision int64) (bool, error) {
	if expectedRevision < 1 {
		return false, fmt.Errorf("%w: expected revision must be >= 1", ErrInvalidDraft)
	}
	deleted := false
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		var err error
		deleted, err = deleteDraftTx(shielded, tx, pluginID, workspaceExtID, draftID, expectedRevision, true)
		return err
	})
	return deleted, err
}

func boolToInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

func emptyDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
