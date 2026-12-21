package wsmailarchive

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// --- reads ---------------------------------------------------------------

func draftWithSideTx(ctx context.Context, tx *sql.Tx, d Draft) (DraftWithSide, error) {
	side, ok, err := readSideTx(ctx, tx, d.DraftID)
	if err != nil {
		return DraftWithSide{}, err
	}
	if !ok {
		side = synthSide(d)
	}
	return DraftWithSide{Draft: d, Side: side}, nil
}

func getDraftRowTx(ctx context.Context, tx *sql.Tx, pluginID, workspaceExtID, draftID string, linkedSession *string) (Draft, bool, error) {
	query := `SELECT ` + draftColumns + ` FROM mail_drafts WHERE draft_id = ? AND plugin_id = ? AND workspace_ext_id = ?`
	args := []any{draftID, pluginID, workspaceExtID}
	if linkedSession != nil {
		query += ` AND ai_linked_session_key = ?`
		args = append(args, *linkedSession)
	}
	d, err := scanDraftRow(tx.QueryRowContext(ctx, query, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return Draft{}, false, nil
	}
	if err != nil {
		return Draft{}, false, err
	}
	return d, true, nil
}

// GetDraftWithSide returns the draft and its side metadata in scope, with
// blob references populated. A draft created outside this service reads
// back with synthesized side defaults.
func (s *Store) GetDraftWithSide(ctx context.Context, pluginID, workspaceExtID, draftID string) (DraftWithSide, bool, error) {
	return s.getDraftWithSide(ctx, pluginID, workspaceExtID, draftID, nil)
}

// GetLinkedDraftWithSide is GetDraftWithSide filtered in SQL by the exact
// session link: a draft linked to another session (or unlinked) is
// indistinguishable from an absent one, and its content is never read.
func (s *Store) GetLinkedDraftWithSide(ctx context.Context, pluginID, workspaceExtID, draftID, sessionKey string) (DraftWithSide, bool, error) {
	if strings.TrimSpace(sessionKey) == "" {
		return DraftWithSide{}, false, nil
	}
	return s.getDraftWithSide(ctx, pluginID, workspaceExtID, draftID, &sessionKey)
}

func (s *Store) getDraftWithSide(ctx context.Context, pluginID, workspaceExtID, draftID string, linkedSession *string) (DraftWithSide, bool, error) {
	var out DraftWithSide
	found := false
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		if err := ensureDraftSideTx(shielded, tx); err != nil {
			return err
		}
		found = false
		d, ok, err := getDraftRowTx(shielded, tx, pluginID, workspaceExtID, draftID, linkedSession)
		if err != nil || !ok {
			return err
		}
		shas, err := draftBlobsTx(shielded, tx, d.DraftID)
		if err != nil {
			return err
		}
		d.BlobSHAs = shas
		out, err = draftWithSideTx(shielded, tx, d)
		if err != nil {
			return err
		}
		found = true
		return nil
	})
	return out, found, err
}

// ListDraftsWithSideBounded lists drafts newest-first under an SQL LIMIT
// with side metadata joined in the same query. Blob references are not
// hydrated. With linkedOnly set, only drafts linked to exactly
// sessionKey are read (the filter is in SQL).
func (s *Store) ListDraftsWithSideBounded(ctx context.Context, pluginID, workspaceExtID, sessionKey string, linkedOnly bool, limit int) ([]DraftWithSide, error) {
	limit = normalizeDraftListLimit(limit)
	if linkedOnly && strings.TrimSpace(sessionKey) == "" {
		return []DraftWithSide{}, nil
	}
	where := `d.plugin_id = ? AND d.workspace_ext_id = ?`
	args := []any{pluginID, workspaceExtID}
	if linkedOnly {
		where += ` AND d.ai_linked_session_key = ?`
		args = append(args, sessionKey)
	}
	args = append(args, limit)
	out := []DraftWithSide{}
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		if err := ensureDraftSideTx(shielded, tx); err != nil {
			return err
		}
		out = out[:0]
		rows, err := tx.QueryContext(shielded, `
			SELECT `+prefixedColumns(draftColumns, "d")+`, `+prefixedSideColumns("s")+`
			FROM mail_drafts d
			LEFT JOIN mail_draft_side s ON s.draft_id = d.draft_id
			WHERE `+where+`
			ORDER BY d.updated_at DESC, d.draft_id ASC LIMIT ?`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			combined, err := scanDraftWithSideRow(rows)
			if err != nil {
				return err
			}
			out = append(out, combined)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func prefixedColumns(columns, prefix string) string {
	normalized := strings.NewReplacer("\n", " ", "\t", " ").Replace(columns)
	parts := strings.Split(normalized, ", ")
	for i := range parts {
		parts[i] = prefix + "." + strings.TrimSpace(parts[i])
	}
	return strings.Join(parts, ", ")
}

func prefixedSideColumns(prefix string) string {
	return prefixedColumns(draftSideColumns, prefix)
}

func scanDraftWithSideRow(row interface{ Scan(dest ...any) error }) (DraftWithSide, error) {
	var d Draft
	var tabOpen, notice int64
	var sideID, sidePlugin, sideWS, sideCreated, sideUpdated sql.NullString
	var sideSource, sideAlias, sideLast, sideClient, sideResult sql.NullString
	var sideHuman, sideAI sql.NullInt64
	err := row.Scan(
		&d.DraftID, &d.PluginID, &d.WorkspaceExtID, &d.Revision, &d.Origin,
		&d.AILinkedSessionKey, &tabOpen, &notice, &d.ReplyThreadID, &d.InReplyTo,
		&d.ToJSON, &d.CcJSON, &d.BccJSON, &d.Subject, &d.Body, &d.AttachmentsJSON,
		&d.PendingAIDiffJSON, &d.UndoStackJSON, &d.CreatedAt, &d.UpdatedAt,
		&sideID, &sidePlugin, &sideWS, &sideSource, &sideAlias, &sideHuman, &sideAI,
		&sideLast, &sideClient, &sideResult, &sideCreated, &sideUpdated)
	if err != nil {
		return DraftWithSide{}, err
	}
	d.TabOpen = tabOpen != 0
	d.HasNoticeDot = notice != 0
	d.BlobSHAs = []string{}
	out := DraftWithSide{Draft: d}
	if !sideID.Valid {
		out.Side = synthSide(d)
		return out, nil
	}
	out.Side = DraftSideMeta{
		DraftID: sideID.String, PluginID: sidePlugin.String, WorkspaceExtID: sideWS.String,
		SourceConversationExtID: sideSource.String, AliasState: sideAlias.String,
		HumanEdited: sideHuman.Int64 != 0, AIEdited: sideAI.Int64 != 0,
		LastEditedBy: sideLast.String, ClientMsgID: sideClient.String, ResultExtMsgID: sideResult.String,
		CreatedAt: sideCreated.String, UpdatedAt: sideUpdated.String,
	}
	return out, nil
}

// LookupDraftSide resolves a draft_id alone (the legacy proposal alias is
// keyed by draft_id globally) to its side metadata plus whether the draft
// row still exists. No scope is taken: the side row itself carries scope.
func (s *Store) LookupDraftSide(ctx context.Context, draftID string) (DraftSideMeta, bool, error) {
	var side DraftSideMeta
	found := false
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		if err := ensureDraftSideTx(shielded, tx); err != nil {
			return err
		}
		row, ok, err := readSideTx(shielded, tx, draftID)
		if err != nil || !ok {
			return err
		}
		side, found = row, true
		return nil
	})
	return side, found, err
}

// DraftExists reports whether a draft row with this ID exists in any scope.
func (s *Store) DraftExists(ctx context.Context, draftID string) (bool, error) {
	var exists bool
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		var n int64
		if err := tx.QueryRowContext(shielded,
			`SELECT EXISTS(SELECT 1 FROM mail_drafts WHERE draft_id = ?)`, draftID).Scan(&n); err != nil {
			return err
		}
		exists = n != 0
		return nil
	})
	return exists, err
}

// GetLinkedDraftByIDWithSide resolves a draft by draft_id alone,
// restricted in SQL to drafts linked to exactly sessionKey. The row's
// own plugin/workspace scope comes back with it; a draft linked to
// another session (or unlinked, or absent) is indistinguishable from
// absent, and a blank session key matches nothing.
func (s *Store) GetLinkedDraftByIDWithSide(ctx context.Context, draftID, sessionKey string) (DraftWithSide, bool, error) {
	if strings.TrimSpace(sessionKey) == "" {
		return DraftWithSide{}, false, nil
	}
	var out DraftWithSide
	found := false
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		if err := ensureDraftSideTx(shielded, tx); err != nil {
			return err
		}
		found = false
		d, err := scanDraftRow(tx.QueryRowContext(shielded,
			`SELECT `+draftColumns+` FROM mail_drafts
			 WHERE draft_id = ? AND ai_linked_session_key = ?`, draftID, sessionKey))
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
		out, err = draftWithSideTx(shielded, tx, d)
		if err != nil {
			return err
		}
		found = true
		return nil
	})
	return out, found, err
}

// LinkedDraftRevisions returns the current revision of each named draft
// still linked to exactly sessionKey, in one query. Drafts that are
// absent or no longer linked to the session are missing from the map.
// Callers use it to re-verify, at return time, that drafts read earlier
// in the same operation are still linked (and unmodified) — a draft
// unlinked or edited between the read and the return must not leak.
func (s *Store) LinkedDraftRevisions(ctx context.Context, sessionKey string, draftIDs []string) (map[string]int64, error) {
	out := map[string]int64{}
	if strings.TrimSpace(sessionKey) == "" || len(draftIDs) == 0 {
		return out, nil
	}
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		args := []any{sessionKey}
		for _, id := range draftIDs {
			args = append(args, id)
		}
		rows, err := tx.QueryContext(shielded,
			`SELECT draft_id, revision FROM mail_drafts
			 WHERE ai_linked_session_key = ? AND draft_id IN (`+placeholders(len(draftIDs))+`)`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			var rev int64
			if err := rows.Scan(&id, &rev); err != nil {
				return err
			}
			out[id] = rev
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DraftSummary is the lean list projection of a draft: metadata and
// counts only. Body, undo stack, pending-diff text and recipient /
// attachment JSON are never selected — counts and pending flags are
// computed in SQL — so listing many drafts hydrates none of their
// content. Side carries the metadata summary views need (source
// conversation, edit marks).
type DraftSummary struct {
	DraftID          string        `json:"draft_id"`
	PluginID         string        `json:"plugin_id"`
	WorkspaceExtID   string        `json:"workspace_ext_id"`
	Revision         int64         `json:"revision"`
	Origin           string        `json:"origin"`
	TabOpen          bool          `json:"tab_open"`
	HasNoticeDot     bool          `json:"has_notice_dot"`
	ReplyThreadID    string        `json:"reply_thread_id,omitempty"`
	InReplyTo        string        `json:"in_reply_to,omitempty"`
	Subject          string        `json:"subject"`
	ToCount          int           `json:"to_count"`
	CCCount          int           `json:"cc_count"`
	BCCCount         int           `json:"bcc_count"`
	AttachmentCount  int           `json:"attachment_count"`
	HasPendingAI     bool          `json:"has_pending_ai"`
	RecipientChanged bool          `json:"recipient_changed,omitempty"`
	CreatedAt        string        `json:"created_at"`
	UpdatedAt        string        `json:"updated_at"`
	Side             DraftSideMeta `json:"side"`
}

const draftSummaryColumns = `d.draft_id, d.plugin_id, d.workspace_ext_id, d.revision, d.origin,
	d.tab_open, d.has_notice_dot, d.reply_thread_id, d.in_reply_to, d.subject,
	COALESCE(CAST(json_array_length(CASE WHEN json_valid(d.to_json) THEN d.to_json ELSE '[]' END) AS INTEGER), 0),
	COALESCE(CAST(json_array_length(CASE WHEN json_valid(d.cc_json) THEN d.cc_json ELSE '[]' END) AS INTEGER), 0),
	COALESCE(CAST(json_array_length(CASE WHEN json_valid(d.bcc_json) THEN d.bcc_json ELSE '[]' END) AS INTEGER), 0),
	COALESCE(CAST(json_array_length(CASE WHEN json_valid(d.attachments_json) THEN d.attachments_json ELSE '[]' END) AS INTEGER), 0),
	CASE WHEN trim(d.pending_ai_diff_json) <> '' THEN 1 ELSE 0 END,
	COALESCE(CAST(json_extract(CASE WHEN json_valid(d.pending_ai_diff_json) THEN d.pending_ai_diff_json ELSE '{}' END, '$.recipient_changed') AS INTEGER), 0),
	d.created_at, d.updated_at`

func scanDraftSummaryRow(row interface{ Scan(dest ...any) error }) (DraftSummary, error) {
	var sum DraftSummary
	var tabOpen, notice, hasPending, recipientChanged int64
	var sideID, sidePlugin, sideWS, sideSource, sideAlias, sideLast, sideClient, sideResult sql.NullString
	var sideHuman, sideAI sql.NullInt64
	var sideCreated, sideUpdated sql.NullString
	err := row.Scan(
		&sum.DraftID, &sum.PluginID, &sum.WorkspaceExtID, &sum.Revision, &sum.Origin,
		&tabOpen, &notice, &sum.ReplyThreadID, &sum.InReplyTo, &sum.Subject,
		&sum.ToCount, &sum.CCCount, &sum.BCCCount, &sum.AttachmentCount,
		&hasPending, &recipientChanged, &sum.CreatedAt, &sum.UpdatedAt,
		&sideID, &sidePlugin, &sideWS, &sideSource, &sideAlias, &sideHuman, &sideAI,
		&sideLast, &sideClient, &sideResult, &sideCreated, &sideUpdated)
	if err != nil {
		return DraftSummary{}, err
	}
	sum.TabOpen = tabOpen != 0
	sum.HasNoticeDot = notice != 0
	sum.HasPendingAI = hasPending != 0
	sum.RecipientChanged = recipientChanged != 0
	if !sideID.Valid {
		sum.Side = synthSide(Draft{DraftID: sum.DraftID, PluginID: sum.PluginID,
			WorkspaceExtID: sum.WorkspaceExtID, CreatedAt: sum.CreatedAt, UpdatedAt: sum.UpdatedAt})
		return sum, nil
	}
	sum.Side = DraftSideMeta{
		DraftID: sideID.String, PluginID: sidePlugin.String, WorkspaceExtID: sideWS.String,
		SourceConversationExtID: sideSource.String, AliasState: sideAlias.String,
		HumanEdited: sideHuman.Int64 != 0, AIEdited: sideAI.Int64 != 0,
		LastEditedBy: sideLast.String, ClientMsgID: sideClient.String, ResultExtMsgID: sideResult.String,
		CreatedAt: sideCreated.String, UpdatedAt: sideUpdated.String,
	}
	return sum, nil
}

// ListDraftSummariesBounded lists metadata summaries in one exact
// plugin/workspace scope, newest first under an SQL LIMIT. No draft
// body, undo stack, pending-diff text or blob references are read.
func (s *Store) ListDraftSummariesBounded(ctx context.Context, pluginID, workspaceExtID string, limit int) ([]DraftSummary, error) {
	return s.listDraftSummaries(ctx, pluginID, workspaceExtID, "", false, limit)
}

// ListLinkedDraftSummaries lists metadata summaries for drafts linked
// to exactly sessionKey (nonblank, byte-exact; the filter runs in SQL).
// pluginID and/or workspaceExtID may be empty to widen the listing
// across that dimension; drafts still come back only for the named
// session. A blank session key matches nothing.
func (s *Store) ListLinkedDraftSummaries(ctx context.Context, sessionKey, pluginID, workspaceExtID string, limit int) ([]DraftSummary, error) {
	if strings.TrimSpace(sessionKey) == "" {
		return []DraftSummary{}, nil
	}
	return s.listDraftSummaries(ctx, pluginID, workspaceExtID, sessionKey, true, limit)
}

func (s *Store) listDraftSummaries(ctx context.Context, pluginID, workspaceExtID, sessionKey string, linkedOnly bool, limit int) ([]DraftSummary, error) {
	limit = normalizeDraftListLimit(limit)
	where := `1 = 1`
	args := []any{}
	if pluginID != "" {
		where += ` AND d.plugin_id = ?`
		args = append(args, pluginID)
	}
	if workspaceExtID != "" {
		where += ` AND d.workspace_ext_id = ?`
		args = append(args, workspaceExtID)
	}
	if linkedOnly {
		where += ` AND d.ai_linked_session_key = ?`
		args = append(args, sessionKey)
	}
	args = append(args, limit)
	out := []DraftSummary{}
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		if err := ensureDraftSideTx(shielded, tx); err != nil {
			return err
		}
		out = out[:0]
		rows, err := tx.QueryContext(shielded, `
			SELECT `+draftSummaryColumns+`, `+prefixedSideColumns("s")+`
			FROM mail_drafts d
			LEFT JOIN mail_draft_side s ON s.draft_id = d.draft_id
			WHERE `+where+`
			ORDER BY d.updated_at DESC, d.draft_id ASC LIMIT ?`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			sum, err := scanDraftSummaryRow(rows)
			if err != nil {
				return err
			}
			out = append(out, sum)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
