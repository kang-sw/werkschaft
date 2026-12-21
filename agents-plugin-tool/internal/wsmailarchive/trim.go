package wsmailarchive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrInvalidTrimRequest rejects a trim whose scope is missing, whose date
// selector is not RFC3339, whose folder selector carries an empty entry,
// whose attachment threshold is negative, or which carries no selector at
// all (an empty request must never become a whole-scope wipe).
var ErrInvalidTrimRequest = errors.New("wsmailarchive: invalid trim request")

// MailArchiveTrimRequest is the explicit Local Trim selector (ticket
// contract).
//
// PluginID and WorkspaceExtID are required: trim is always scoped to one
// plugin/workspace, never the whole archive. At least one further selector
// is required (BeforeTS, FolderExtIDs, DeletedOnServerOnly, or
// AttachmentsOverBytes) so an empty request cannot wipe a scope.
//
// The modes combine as AND filters:
//
//   - Message-delete mode (AttachmentsOverBytes == 0): matching messages
//     are deleted outright; their blob references are dropped and blobs
//     left owned by neither a surviving message nor a draft are freed.
//   - Attachment-strip mode (AttachmentsOverBytes > 0): matching messages
//     keep envelope and body; only attachment entries whose metadata size
//     AND committed blob size both exceed the threshold, that are not
//     external links, and that the message holds a physical reference for
//     are stripped. attachments_json, attachment_names (hence the FTS
//     entry), has_attachments, and size_bytes are rewritten consistently;
//     freed references go through the same orphan GC.
//
// BeforeTS (RFC3339) matches messages with sent_at strictly before it
// (compared in the archive's fixed-width UTC format). DeletedOnServerOnly
// restricts to server_state='deleted_on_server' rows.
type MailArchiveTrimRequest struct {
	PluginID             string   `json:"plugin_id,omitempty"`
	WorkspaceExtID       string   `json:"workspace_ext_id,omitempty"`
	BeforeTS             string   `json:"before_ts,omitempty"` // RFC3339
	FolderExtIDs         []string `json:"folder_ext_ids,omitempty"`
	DeletedOnServerOnly  bool     `json:"deleted_on_server_only,omitempty"`
	AttachmentsOverBytes int64    `json:"attachments_over_bytes,omitempty"` // strip >N byte blobs only, keep envelope+body
	DryRun               bool     `json:"dry_run,omitempty"`
}

// MailArchiveTrimResult reports what a trim matched, deleted, and freed.
//
// DryRun reports the exact preview a real run would produce at the same
// instant (MatchedMessages, FreedBlobs, FreedBytes computed including
// deduplication and shared message/draft ownership) with DeletedMessages
// and VacuumPages zero, and mutates nothing. In strip mode
// DeletedMessages is always zero and MatchedMessages counts messages that
// had at least one attachment stripped. DBSizeBytes is the logical
// database size (page_count*page_size) after the operation; after a real
// trim it reflects the incremental vacuum + checkpoint.
type MailArchiveTrimResult struct {
	MatchedMessages int64 `json:"matched_messages"`
	DeletedMessages int64 `json:"deleted_messages"`
	FreedBlobs      int64 `json:"freed_blobs"`
	FreedBytes      int64 `json:"freed_bytes"`
	VacuumPages     int64 `json:"vacuum_pages"`
	DBSizeBytes     int64 `json:"db_size_bytes"`
}

// trimBatchSize bounds every delete/strip/GC batch inside one transaction.
// Batches advance by rowid keyset (ORDER BY rowid, rowid > cursor), never
// by loading the matched set into memory, so RAM stays bounded by one
// batch however large the archive is.
const trimBatchSize = 500

// vacuumPagesPerCall is the incremental_vacuum page quantum per PRAGMA
// call, drained to completion each time (this driver stops a plain Exec
// after the first yielded row, so Query + drain is mandatory).
const vacuumPagesPerCall = 128

// maxVacuumIterations bounds the vacuum loop (128 pages per iteration).
// Reaching the bound leaves remaining freelist pages for a later trim to
// reclaim; VacuumPages always reports what was actually reclaimed.
const maxVacuumIterations = 4096

type trimFilter struct {
	pluginID        string
	workspaceExtID  string
	beforeTS        string // normalized fixed-width UTC, "" = unset
	folderExtIDs    []string
	deletedOnly     bool
	attachmentsOver int64
}

func normalizeTrimRequest(req MailArchiveTrimRequest) (trimFilter, error) {
	f := trimFilter{
		// Scope IDs are opaque and matched byte-exact (see identity.go):
		// a spaced plugin/workspace/folder selector must never retarget
		// a trim onto the trimmed principal's messages.
		pluginID:        req.PluginID,
		workspaceExtID:  req.WorkspaceExtID,
		deletedOnly:     req.DeletedOnServerOnly,
		attachmentsOver: req.AttachmentsOverBytes,
	}
	if !validID(f.pluginID) || !validID(f.workspaceExtID) {
		return trimFilter{}, fmt.Errorf("%w: plugin_id and workspace_ext_id are required", ErrInvalidTrimRequest)
	}
	if f.attachmentsOver < 0 {
		return trimFilter{}, fmt.Errorf("%w: attachments_over_bytes %d is negative", ErrInvalidTrimRequest, f.attachmentsOver)
	}
	seen := make(map[string]struct{}, len(req.FolderExtIDs))
	for _, folder := range req.FolderExtIDs {
		if !validID(folder) {
			return trimFilter{}, fmt.Errorf("%w: folder_ext_ids contains an empty entry", ErrInvalidTrimRequest)
		}
		if _, dup := seen[folder]; dup {
			continue
		}
		seen[folder] = struct{}{}
		f.folderExtIDs = append(f.folderExtIDs, folder)
	}
	if before := strings.TrimSpace(req.BeforeTS); before != "" {
		ts, err := time.Parse(time.RFC3339Nano, before)
		if err != nil {
			return trimFilter{}, fmt.Errorf("%w: before_ts %q is not RFC3339", ErrInvalidTrimRequest, req.BeforeTS)
		}
		f.beforeTS = formatArchiveTime(ts)
	}
	if f.beforeTS == "" && len(f.folderExtIDs) == 0 && !f.deletedOnly && f.attachmentsOver == 0 {
		return trimFilter{}, fmt.Errorf("%w: at least one selector (before_ts, folder_ext_ids, deleted_on_server_only, attachments_over_bytes) is required", ErrInvalidTrimRequest)
	}
	return f, nil
}

// where builds the AND-combined selector predicate for alias (a
// mail_archive_messages alias such as "m") plus its arguments in textual
// order.
func (f trimFilter) where(alias string) (string, []any) {
	conds := []string{alias + ".plugin_id = ?", alias + ".workspace_ext_id = ?"}
	args := []any{f.pluginID, f.workspaceExtID}
	if len(f.folderExtIDs) > 0 {
		conds = append(conds, alias+".folder_ext_id IN ("+placeholders(len(f.folderExtIDs))+")")
		for _, folder := range f.folderExtIDs {
			args = append(args, folder)
		}
	}
	if f.deletedOnly {
		conds = append(conds, alias+".server_state = ?")
		args = append(args, ServerStateDeleted)
	}
	if f.beforeTS != "" {
		conds = append(conds, alias+".sent_at < ?")
		args = append(args, f.beforeTS)
	}
	return strings.Join(conds, " AND "), args
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// entryQualifiesSQL is the attachments_json entry predicate over a
// json_each alias e: the entry names shaExpr, is not an external link, and
// its metadata size exceeds attachmentsOver. The caller also requires the
// committed blob's size to exceed the threshold and a physical
// mail_message_blobs reference for the message.
func entryQualifiesSQL(shaExpr string, attachmentsOver int64) (string, []any) {
	return "COALESCE(json_extract(e.value,'$.sha256'),'') = " + shaExpr +
			" AND COALESCE(json_extract(e.value,'$.external_link'),0) = 0" +
			" AND COALESCE(CAST(json_extract(e.value,'$.size_bytes') AS INTEGER),0) > ?",
		[]any{attachmentsOver}
}

// strippableMessageSQL is the EXISTS predicate (alias m) for "this message
// has at least one strippable attachment entry". Args are textual:
// blob-size threshold, then entry-size threshold.
func strippableMessageSQL(attachmentsOver int64) (string, []any) {
	pred, predArgs := entryQualifiesSQL("r.sha256", attachmentsOver)
	sql := "EXISTS (SELECT 1 FROM json_each(m.attachments_json) e" +
		" JOIN mail_message_blobs r ON r.plugin_id = m.plugin_id AND r.workspace_ext_id = m.workspace_ext_id AND r.ext_msg_id = m.ext_msg_id AND r.sha256 = json_extract(e.value,'$.sha256')" +
		" JOIN mail_blobs b ON b.sha256 = r.sha256" +
		" WHERE b.size_bytes > ? AND (" + pred + "))"
	return sql, append([]any{attachmentsOver}, predArgs...)
}

// Trim executes an explicit Local Trim. DryRun previews exactly;
// otherwise deletion/stripping runs in committed rowid-keyset batches of
// at most trimBatchSize (a cancelled context leaves those batches durable
// and reports partial progress with the error), orphaned blobs among the
// affected references are freed in the same batches, and a bounded
// incremental_vacuum(128) drain loop plus WAL checkpoint then actually
// shrinks the database file.
func (s *Store) Trim(ctx context.Context, req MailArchiveTrimRequest) (MailArchiveTrimResult, error) {
	f, err := normalizeTrimRequest(req)
	if err != nil {
		return MailArchiveTrimResult{}, err
	}
	if req.DryRun {
		if f.attachmentsOver > 0 {
			return s.trimDryRunStrip(ctx, f)
		}
		return s.trimDryRunDelete(ctx, f)
	}
	var result MailArchiveTrimResult
	changed := false
	if f.attachmentsOver > 0 {
		result, changed, err = s.trimStrip(ctx, f)
	} else {
		result, changed, err = s.trimDelete(ctx, f)
	}
	if err != nil {
		return result, err
	}
	pages, size, ferr := s.trimFinalize(ctx, changed)
	result.VacuumPages = pages
	if size > 0 {
		result.DBSizeBytes = size
	}
	if ferr != nil {
		return result, ferr
	}
	return result, nil
}

// --- dry runs (read-only, single snapshot transaction) -------------------

func (s *Store) trimDryRunDelete(ctx context.Context, f trimFilter) (MailArchiveTrimResult, error) {
	var result MailArchiveTrimResult
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		cond, condArgs := f.where("m")
		if err := tx.QueryRowContext(shielded,
			`SELECT COUNT(*) FROM mail_archive_messages m WHERE `+cond, condArgs...).Scan(&result.MatchedMessages); err != nil {
			return err
		}
		// Freed = blobs referenced by a matched message with no surviving
		// reference: no draft ref, no message ref outside the matched
		// set (shared/deduped blobs survive), and no staged message ref
		// whose envelope is not published yet (PutBlob before PutMessage
		// leaves a mail_message_blobs row with no mail_archive_messages
		// row; the real GC counts it, so the preview must too). One
		// aggregate; no rows are materialized in Go.
		query := `SELECT COUNT(*), COALESCE(SUM(b.size_bytes), 0) FROM mail_blobs b
			WHERE EXISTS (SELECT 1 FROM mail_message_blobs r
				JOIN mail_archive_messages m ON m.plugin_id = r.plugin_id AND m.workspace_ext_id = r.workspace_ext_id AND m.ext_msg_id = r.ext_msg_id
				WHERE r.sha256 = b.sha256 AND (` + cond + `))
			AND NOT EXISTS (SELECT 1 FROM mail_draft_blobs d WHERE d.sha256 = b.sha256)
			AND NOT EXISTS (SELECT 1 FROM mail_message_blobs r
				WHERE r.sha256 = b.sha256 AND NOT EXISTS (SELECT 1 FROM mail_archive_messages m
				WHERE m.plugin_id = r.plugin_id AND m.workspace_ext_id = r.workspace_ext_id AND m.ext_msg_id = r.ext_msg_id))
			AND NOT EXISTS (SELECT 1 FROM mail_message_blobs r
				JOIN mail_archive_messages m ON m.plugin_id = r.plugin_id AND m.workspace_ext_id = r.workspace_ext_id AND m.ext_msg_id = r.ext_msg_id
				WHERE r.sha256 = b.sha256 AND NOT (` + cond + `))`
		args := append(append([]any{}, condArgs...), condArgs...)
		if err := tx.QueryRowContext(shielded, query, args...).Scan(&result.FreedBlobs, &result.FreedBytes); err != nil {
			return err
		}
		var err error
		result.DBSizeBytes, err = logicalDBSize(shielded, tx)
		return err
	})
	if err != nil {
		return MailArchiveTrimResult{}, err
	}
	return result, nil
}

func (s *Store) trimDryRunStrip(ctx context.Context, f trimFilter) (MailArchiveTrimResult, error) {
	var result MailArchiveTrimResult
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		cond, condArgs := f.where("m")
		stripPred, stripArgs := strippableMessageSQL(f.attachmentsOver)
		args := append(append([]any{}, condArgs...), stripArgs...)
		if err := tx.QueryRowContext(shielded,
			`SELECT COUNT(*) FROM mail_archive_messages m WHERE `+cond+` AND `+stripPred,
			args...).Scan(&result.MatchedMessages); err != nil {
			return err
		}
		// Freed = over-threshold blobs stripped from at least one matched
		// message, with no draft ref, no staged (unpublished-envelope)
		// message ref, and no surviving message ref. A ref
		// survives when its message is outside the filter, has no entry
		// qualifying for stripping, or keeps a non-qualifying entry naming
		// the same blob — mirroring the real strip's reference removal.
		var query strings.Builder
		queryArgs := []any{f.attachmentsOver}
		query.WriteString(`SELECT COUNT(*), COALESCE(SUM(b.size_bytes), 0) FROM mail_blobs b WHERE b.size_bytes > ?
			AND EXISTS (SELECT 1 FROM mail_message_blobs r
				JOIN mail_archive_messages m ON m.plugin_id = r.plugin_id AND m.workspace_ext_id = r.workspace_ext_id AND m.ext_msg_id = r.ext_msg_id
				JOIN json_each(m.attachments_json) e ON COALESCE(json_extract(e.value,'$.sha256'),'') = r.sha256
				WHERE r.sha256 = b.sha256 AND (` + cond + `) AND (`)
		pred, predArgs := entryQualifiesSQL("r.sha256", f.attachmentsOver)
		query.WriteString(pred + `))`)
		queryArgs = append(queryArgs, condArgs...)
		queryArgs = append(queryArgs, predArgs...)
		query.WriteString(`
			AND NOT EXISTS (SELECT 1 FROM mail_draft_blobs d WHERE d.sha256 = b.sha256)
			AND NOT EXISTS (SELECT 1 FROM mail_message_blobs r
				WHERE r.sha256 = b.sha256 AND NOT EXISTS (SELECT 1 FROM mail_archive_messages m
				WHERE m.plugin_id = r.plugin_id AND m.workspace_ext_id = r.workspace_ext_id AND m.ext_msg_id = r.ext_msg_id))
			AND NOT EXISTS (SELECT 1 FROM mail_message_blobs r
				JOIN mail_archive_messages m ON m.plugin_id = r.plugin_id AND m.workspace_ext_id = r.workspace_ext_id AND m.ext_msg_id = r.ext_msg_id
				WHERE r.sha256 = b.sha256 AND (
					NOT (` + cond + `)`)
		queryArgs = append(queryArgs, condArgs...)
		predB, predBArgs := entryQualifiesSQL("b.sha256", f.attachmentsOver)
		query.WriteString(`
					OR NOT EXISTS (SELECT 1 FROM json_each(m.attachments_json) e WHERE ` + predB + `)`)
		queryArgs = append(queryArgs, predBArgs...)
		query.WriteString(`
					OR EXISTS (SELECT 1 FROM json_each(m.attachments_json) e WHERE COALESCE(json_extract(e.value,'$.sha256'),'') = b.sha256 AND NOT (` + predB + `))
				))`)
		queryArgs = append(queryArgs, predBArgs...)
		if err := tx.QueryRowContext(shielded, query.String(), queryArgs...).
			Scan(&result.FreedBlobs, &result.FreedBytes); err != nil {
			return err
		}
		var err error
		result.DBSizeBytes, err = logicalDBSize(shielded, tx)
		return err
	})
	if err != nil {
		return MailArchiveTrimResult{}, err
	}
	return result, nil
}

// --- real runs (batched, committed per batch) ----------------------------

type trimBatchID struct {
	rowID    int64
	extMsgID string
}

// queryTrimBatchIDsTx returns the next keyset page of messages matching
// the filter (plus an optional extra predicate over alias m) strictly
// after afterRowID. At most trimBatchSize rows are materialized.
// idx_mail_arch_scope_rowid (plugin_id, workspace_ext_id, rowid, ...)
// serves the scope prefix and rowid keyset in index order, so each page
// seeks instead of re-sorting the remaining matches (no TEMP B-TREE;
// pinned by TestTrimBatchQueryPlanUsesScopeRowidIndex).
func queryTrimBatchIDsTx(ctx context.Context, tx *sql.Tx, f trimFilter, afterRowID int64, extra string, extraArgs []any) ([]trimBatchID, error) {
	cond, condArgs := f.where("m")
	args := append(append([]any{}, condArgs...), afterRowID)
	args = append(args, extraArgs...)
	args = append(args, trimBatchSize)
	rows, err := tx.QueryContext(ctx,
		`SELECT m.rowid, m.ext_msg_id FROM mail_archive_messages m
		WHERE (`+cond+`) AND m.rowid > ?`+extra+`
		ORDER BY m.rowid ASC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []trimBatchID{}
	for rows.Next() {
		var id trimBatchID
		if err := rows.Scan(&id.rowID, &id.extMsgID); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// gcCandidateBlobsTx frees each candidate blob that no surviving message
// or draft reference owns (shared ownership keeps the blob), returning
// counts. Candidate lists come from one bounded batch, so this stays
// indexed per-blob probes.
func gcCandidateBlobsTx(ctx context.Context, tx *sql.Tx, shas []string) (freedBlobs, freedBytes int64, err error) {
	for _, sha := range shas {
		var size int64
		err := tx.QueryRowContext(ctx, `SELECT size_bytes FROM mail_blobs WHERE sha256 = ?`, sha).Scan(&size)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return freedBlobs, freedBytes, err
		}
		var refs int64
		if err := tx.QueryRowContext(ctx, `
			SELECT (SELECT COUNT(*) FROM mail_message_blobs WHERE sha256 = ?)
			     + (SELECT COUNT(*) FROM mail_draft_blobs WHERE sha256 = ?)`, sha, sha).Scan(&refs); err != nil {
			return freedBlobs, freedBytes, err
		}
		if refs > 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM mail_blobs WHERE sha256 = ?`, sha); err != nil {
			return freedBlobs, freedBytes, err
		}
		freedBlobs++
		freedBytes += size
	}
	return freedBlobs, freedBytes, nil
}

func (s *Store) trimDelete(ctx context.Context, f trimFilter) (MailArchiveTrimResult, bool, error) {
	var result MailArchiveTrimResult
	var afterRowID int64
	for {
		var batch []trimBatchID
		var batchFreedBlobs, batchFreedBytes int64
		err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
			batch, batchFreedBlobs, batchFreedBytes = nil, 0, 0
			var err error
			batch, err = queryTrimBatchIDsTx(shielded, tx, f, afterRowID, "", nil)
			if err != nil || len(batch) == 0 {
				return err
			}
			ids := make([]string, len(batch))
			for i, id := range batch {
				ids[i] = id.extMsgID
			}
			in := placeholders(len(ids))
			rows, err := tx.QueryContext(shielded,
				`SELECT DISTINCT sha256 FROM mail_message_blobs
				WHERE plugin_id = ? AND workspace_ext_id = ? AND ext_msg_id IN (`+in+`)`,
				append([]any{f.pluginID, f.workspaceExtID}, stringsToAny(ids)...)...)
			if err != nil {
				return err
			}
			var shas []string
			for rows.Next() {
				var sha string
				if err := rows.Scan(&sha); err != nil {
					rows.Close()
					return err
				}
				shas = append(shas, sha)
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return err
			}
			if err := rows.Close(); err != nil {
				return err
			}
			args := append([]any{f.pluginID, f.workspaceExtID}, stringsToAny(ids)...)
			if _, err := tx.ExecContext(shielded,
				`DELETE FROM mail_message_blobs WHERE plugin_id = ? AND workspace_ext_id = ? AND ext_msg_id IN (`+in+`)`, args...); err != nil {
				return err
			}
			if _, err := tx.ExecContext(shielded,
				`DELETE FROM mail_archive_messages WHERE plugin_id = ? AND workspace_ext_id = ? AND ext_msg_id IN (`+in+`)`, args...); err != nil {
				return err
			}
			batchFreedBlobs, batchFreedBytes, err = gcCandidateBlobsTx(shielded, tx, shas)
			return err
		})
		if err != nil {
			result.MatchedMessages = result.DeletedMessages
			return result, result.DeletedMessages > 0, err
		}
		if len(batch) == 0 {
			break
		}
		result.DeletedMessages += int64(len(batch))
		result.FreedBlobs += batchFreedBlobs
		result.FreedBytes += batchFreedBytes
		afterRowID = batch[len(batch)-1].rowID
		if len(batch) < trimBatchSize {
			break
		}
	}
	result.MatchedMessages = result.DeletedMessages
	return result, result.DeletedMessages > 0, nil
}

func stringsToAny(strs []string) []any {
	out := make([]any, len(strs))
	for i, str := range strs {
		out[i] = str
	}
	return out
}

func (s *Store) trimStrip(ctx context.Context, f trimFilter) (MailArchiveTrimResult, bool, error) {
	var result MailArchiveTrimResult
	stripPred, stripArgs := strippableMessageSQL(f.attachmentsOver)
	var afterRowID int64
	for {
		var batch []trimBatchID
		var batchAltered, batchFreedBlobs, batchFreedBytes int64
		err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
			batch, batchAltered, batchFreedBlobs, batchFreedBytes = nil, 0, 0, 0
			var err error
			batch, err = queryTrimBatchIDsTx(shielded, tx, f, afterRowID, " AND "+stripPred, stripArgs)
			if err != nil || len(batch) == 0 {
				return err
			}
			// Narrow per-message read by rowid: only the ownership
			// identity, attachments_json, and size_bytes the strip needs.
			// Loading messageColumns for the whole batch would pull every
			// body/HTML payload (potentially 500 near-4MiB rows) into a
			// map just to rewrite attachment metadata; each row is read,
			// stripped, and discarded before the next is touched.
			now := formatArchiveTime(s.nowUTC())
			candidates := map[string]struct{}{}
			for _, id := range batch {
				var msg trimStripMessage
				var attachmentsJSON string
				err := tx.QueryRowContext(shielded,
					`SELECT plugin_id, workspace_ext_id, ext_msg_id, attachments_json, size_bytes
					FROM mail_archive_messages WHERE rowid = ?`, id.rowID).
					Scan(&msg.pluginID, &msg.workspaceExtID, &msg.extMsgID, &attachmentsJSON, &msg.sizeBytes)
				if errors.Is(err, sql.ErrNoRows) {
					continue
				}
				if err != nil {
					return err
				}
				msg.attachments = []AttachmentRef{}
				if strings.TrimSpace(attachmentsJSON) != "" {
					if err := json.Unmarshal([]byte(attachmentsJSON), &msg.attachments); err != nil {
						return fmt.Errorf("wsmailarchive: decode attachments_json for %s/%s: %w", msg.pluginID, msg.extMsgID, err)
					}
					if msg.attachments == nil {
						msg.attachments = []AttachmentRef{}
					}
				}
				altered, shaCandidates, err := stripMessageAttachmentsTx(shielded, tx, msg, f.attachmentsOver, now)
				if err != nil {
					return err
				}
				if altered {
					batchAltered++
					for _, sha := range shaCandidates {
						candidates[sha] = struct{}{}
					}
				}
			}
			shas := make([]string, 0, len(candidates))
			for sha := range candidates {
				shas = append(shas, sha)
			}
			batchFreedBlobs, batchFreedBytes, err = gcCandidateBlobsTx(shielded, tx, shas)
			return err
		})
		if err != nil {
			return result, result.MatchedMessages > 0, err
		}
		if len(batch) == 0 {
			break
		}
		result.MatchedMessages += batchAltered
		result.FreedBlobs += batchFreedBlobs
		result.FreedBytes += batchFreedBytes
		afterRowID = batch[len(batch)-1].rowID
		if len(batch) < trimBatchSize {
			break
		}
	}
	return result, result.MatchedMessages > 0, nil
}

// trimStripMessage is the narrow per-message projection the strip path
// reads by rowid (ownership, attachments_json decoded, size_bytes). It
// deliberately carries no body/HTML/subject columns.
type trimStripMessage struct {
	pluginID       string
	workspaceExtID string
	extMsgID       string
	attachments    []AttachmentRef
	sizeBytes      int64
}

// stripMessageAttachmentsTx strips one message's qualifying attachment
// entries (metadata size AND blob size over threshold, not external, with
// a held physical reference), rewrites attachments_json / attachment_names
// (driving the FTS update trigger), has_attachments, and size_bytes, drops
// physical references no remaining entry names, and reports the blob
// candidates whose last reference may have gone.
func stripMessageAttachmentsTx(ctx context.Context, tx *sql.Tx, msg trimStripMessage, attachmentsOver int64, now string) (bool, []string, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT r.sha256, b.size_bytes FROM mail_message_blobs r
		JOIN mail_blobs b ON b.sha256 = r.sha256
		WHERE r.plugin_id = ? AND r.workspace_ext_id = ? AND r.ext_msg_id = ?`,
		msg.pluginID, msg.workspaceExtID, msg.extMsgID)
	if err != nil {
		return false, nil, err
	}
	blobSizes := map[string]int64{}
	for rows.Next() {
		var sha string
		var size int64
		if err := rows.Scan(&sha, &size); err != nil {
			rows.Close()
			return false, nil, err
		}
		blobSizes[sha] = size
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return false, nil, err
	}
	if err := rows.Close(); err != nil {
		return false, nil, err
	}
	remaining := make([]AttachmentRef, 0, len(msg.attachments))
	strippedSize := int64(0)
	strippedShas := map[string]struct{}{}
	remainingShas := map[string]struct{}{}
	for _, ref := range msg.attachments {
		blobSize, held := blobSizes[ref.SHA256]
		strippable := ref.SHA256 != "" && !ref.ExternalLink && held &&
			ref.SizeBytes > attachmentsOver && blobSize > attachmentsOver
		if !strippable {
			remaining = append(remaining, ref)
			if ref.SHA256 != "" {
				remainingShas[ref.SHA256] = struct{}{}
			}
			continue
		}
		strippedSize += ref.SizeBytes
		strippedShas[ref.SHA256] = struct{}{}
	}
	if len(strippedShas) == 0 {
		return false, nil, nil
	}
	attachmentsJSON, err := json.Marshal(remaining)
	if err != nil {
		return false, nil, fmt.Errorf("wsmailarchive: marshal stripped attachments for %s/%s: %w", msg.pluginID, msg.extMsgID, err)
	}
	names := make([]string, 0, len(remaining))
	for _, ref := range remaining {
		if ref.Filename != "" {
			names = append(names, ref.Filename)
		}
	}
	newSize := msg.sizeBytes - strippedSize
	if newSize < 0 {
		newSize = 0
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE mail_archive_messages
		SET attachments_json = ?, attachment_names = ?, has_attachments = ?, size_bytes = ?, updated_at = ?
		WHERE plugin_id = ? AND workspace_ext_id = ? AND ext_msg_id = ?`,
		string(attachmentsJSON), strings.Join(names, "\n"), boolToInt(len(remaining) > 0), newSize, now,
		msg.pluginID, msg.workspaceExtID, msg.extMsgID); err != nil {
		return false, nil, err
	}
	var candidates []string
	for sha := range strippedShas {
		if _, kept := remainingShas[sha]; kept {
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM mail_message_blobs WHERE plugin_id = ? AND workspace_ext_id = ? AND ext_msg_id = ? AND sha256 = ?`,
			msg.pluginID, msg.workspaceExtID, msg.extMsgID, sha); err != nil {
			return false, nil, err
		}
		candidates = append(candidates, sha)
	}
	return true, candidates, nil
}

// --- vacuum finalize -----------------------------------------------------

// trimFinalize runs the bounded incremental_vacuum(128) drain loop and a
// TRUNCATE checkpoint when a real trim changed anything (actually
// shrinking the main file), then reports the logical DB size. With no
// changes it only reports the size — it must not reclaim unrelated
// freelist pages or claim them in VacuumPages.
func (s *Store) trimFinalize(ctx context.Context, changed bool) (pages int64, size int64, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, 0, ErrStoreClosed
	}
	shielded, err := shield(ctx)
	if err != nil {
		return 0, 0, err
	}
	if changed {
		for range maxVacuumIterations {
			if err := ctx.Err(); err != nil {
				return pages, 0, err
			}
			rows, err := s.db.QueryContext(shielded,
				fmt.Sprintf("PRAGMA incremental_vacuum(%d)", vacuumPagesPerCall))
			if err != nil {
				return pages, 0, err
			}
			var count int64
			for rows.Next() {
				count++
			}
			iterErr := rows.Err()
			closeErr := rows.Close()
			if iterErr != nil {
				return pages, 0, iterErr
			}
			if closeErr != nil {
				return pages, 0, closeErr
			}
			pages += count
			if count == 0 {
				break
			}
		}
		if err := s.checkpointFn(ctx); err != nil {
			return pages, 0, err
		}
	}
	size, err = logicalDBSize(shielded, s.db)
	return pages, size, err
}
