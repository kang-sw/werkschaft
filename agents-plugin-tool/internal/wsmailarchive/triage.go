package wsmailarchive

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Bulk mail triage persistence over the local archive (Decision 1 of the
// mail-protocol ticket, mirrored from the wschat mail_protocol.go action
// shapes without importing wschat). Every operation runs in one
// transaction, touches only live (server_state='live') rows inside the
// exact plugin/workspace scope (optionally restricted to the rows'
// current folder), and rewrites only identity-adjacent columns —
// payload columns (bodies, mail_meta, attachments) are never modified,
// message identity (plugin/workspace/ext_msg_id) never changes, and no
// row is ever physically deleted here: permanent-delete confirmation
// and folder-empty only mark live rows deleted_on_server with their
// payloads retained, per the archive retention contract. No schema
// change is involved.

var (
	// ErrInvalidTriageRequest rejects a bulk action without scope or
	// message IDs, with an ambiguous or incomplete action payload, a
	// destination folder/role combination the action does not allow, or
	// a permanent/empty operation that was not explicitly confirmed.
	ErrInvalidTriageRequest = errors.New("wsmailarchive: invalid triage request")
	// ErrFolderNotTrashOrJunk refuses to empty a folder whose live rows
	// carry any folder_role other than trash or junk.
	ErrFolderNotTrashOrJunk = errors.New("wsmailarchive: folder role is not trash or junk")
)

// Folder roles a triage move may never assign directly: trash is reached
// only through soft delete and junk only through spam (see the stored
// folder_role vocabulary inbox|sent|drafts|trash|archive|junk|”).
const (
	folderRoleTrash = "trash"
	folderRoleJunk  = "junk"
)

// TriageAction selects the single bulk operation of a TriageRequest.
type TriageAction string

const (
	TriageMarkRead TriageAction = "mark_read" // Unread *bool: true marks unread, false marks read
	TriageStar     TriageAction = "star"      // Starred *bool (explicit false un-stars)
	TriageMove     TriageAction = "move"      // TargetFolderExtID + TargetFolderRole
	TriageDelete   TriageAction = "delete"    // Permanent *bool: false soft-deletes to TrashFolderExtID, true marks deleted_on_server (Confirmed required)
	TriageSpam     TriageAction = "spam"      // IsSpam *bool: true moves to JunkFolderExtID, false moves to TargetFolderExtID/TargetFolderRole
)

// TriageRequest is one bulk triage mutation. PluginID/WorkspaceExtID are
// required exact scope. FolderExtID, when non-blank, additionally
// requires each row's current folder to equal it byte-exact (the folder
// the user acted from); blank means any folder in the workspace scope.
// ExtMsgIDs are required, de-duplicated byte-exact, and applied in
// batches inside one transaction.
//
// Exactly the fields of the selected action may be set; the others must
// be zero (destination fields blank, action pointers nil), so a caller
// bug cannot silently turn one operation into another. Destination
// roles are authoritative stored values: trash is assigned only by soft
// delete (to TrashFolderExtID) and junk only by spam (to
// JunkFolderExtID); move/un-spam destinations must not claim either
// role. Confirmed must be true for permanent delete.
//
// ReviveDeleted widens folder-changing actions (move, soft delete,
// spam in either direction) to rows currently marked
// deleted_on_server: such a row is returned to live in the destination
// folder (server_state cleared). It exists for the post-RPC archive
// mirror, where a server tombstone for the SOURCE folder can land
// (via sync) before the destination echo, marking the row deleted
// while it still sits in the old folder; the successful remote move
// is authoritative, so the mirror must be able to claim the row back
// live into its destination instead of leaving a stale
// deleted-on-server badge. It is rejected for mark_read/star and
// permanent delete, which never revive a row.
type TriageRequest struct {
	Action            TriageAction `json:"action"`
	PluginID          string       `json:"plugin_id"`
	WorkspaceExtID    string       `json:"workspace_ext_id"`
	FolderExtID       string       `json:"folder_ext_id,omitempty"`
	ExtMsgIDs         []string     `json:"ext_msg_ids,omitempty"`
	Unread            *bool        `json:"unread,omitempty"`
	Starred           *bool        `json:"starred,omitempty"`
	TargetFolderExtID string       `json:"target_folder_ext_id,omitempty"`
	TargetFolderRole  string       `json:"target_folder_role,omitempty"`
	TrashFolderExtID  string       `json:"trash_folder_ext_id,omitempty"`
	JunkFolderExtID   string       `json:"junk_folder_ext_id,omitempty"`
	Permanent         *bool        `json:"permanent,omitempty"`
	IsSpam            *bool        `json:"is_spam,omitempty"`
	Confirmed         bool         `json:"confirmed,omitempty"`
	ReviveDeleted     bool         `json:"revive_deleted,omitempty"`
}

// TriageResult reports distinct requested IDs and rows actually changed
// (rows already in the target state are matched but not rewritten, so
// they do not count as affected).
type TriageResult struct {
	Affected  int64 `json:"affected"`
	Requested int64 `json:"requested"`
}

// EmptyFolderRequest empties one folder: every live row in the exact
// folder is marked deleted_on_server (payloads retained). Confirmed
// must be true, and the folder's live rows must all carry role trash or
// junk, otherwise nothing changes.
//
// LimitToIDs restricts the emptying to LimitIDs (deduplicated
// byte-exact; an empty list limits to nothing and succeeds as a
// no-op). Callers that empty as the mirror of a remote folder_empty
// RPC snapshot the folder's live IDs BEFORE the RPC/sync and pass them
// here, so rows that merely arrived in the folder after the remote
// action (brought in by the post-action sync) stay live instead of
// being marked deleted solely because they were synced in time.
type EmptyFolderRequest struct {
	PluginID       string   `json:"plugin_id"`
	WorkspaceExtID string   `json:"workspace_ext_id"`
	FolderExtID    string   `json:"folder_ext_id"`
	Confirmed      bool     `json:"confirmed,omitempty"`
	LimitToIDs     bool     `json:"limit_to_ids,omitempty"`
	LimitIDs       []string `json:"limit_ids,omitempty"`
}

const triageBatchSize = 500

func invalidTriage(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidTriageRequest, fmt.Sprintf(format, args...))
}

func destBlank(s string) bool { return !validID(s) }

func requireDest(name, value string) error {
	if !validID(value) {
		return invalidTriage("%s is required for this action", name)
	}
	return nil
}

func requireNoStray(req TriageRequest, allowedPointers map[string]bool, allowedDests map[string]bool) error {
	pointers := map[string]*bool{
		"unread": req.Unread, "starred": req.Starred,
		"permanent": req.Permanent, "is_spam": req.IsSpam,
	}
	for name, ptr := range pointers {
		if ptr != nil && !allowedPointers[name] {
			return invalidTriage("%s must not be set for action %s", name, req.Action)
		}
	}
	dests := map[string]string{
		"target_folder_ext_id": req.TargetFolderExtID,
		"target_folder_role":   req.TargetFolderRole,
		"trash_folder_ext_id":  req.TrashFolderExtID,
		"junk_folder_ext_id":   req.JunkFolderExtID,
	}
	for name, value := range dests {
		if !destBlank(value) && !allowedDests[name] {
			return invalidTriage("%s must not be set for action %s", name, req.Action)
		}
	}
	return nil
}

func rejectTrashJunkRole(role string) error {
	if role == folderRoleTrash || role == folderRoleJunk {
		return invalidTriage("target_folder_role %q is assigned only by delete/spam actions", role)
	}
	return nil
}

// reviveUpdate rewrites a folder-changing update so it also claims
// deleted_on_server rows back to live in the destination: the SET
// clause clears the server-deletion state and the predicate treats a
// not-yet-live row as changed even when folder/role already match.
func reviveUpdate(setClause string, setArgs []any, predicate string, predicateArgs []any) (string, []any, string, []any) {
	setClause += ", server_state = ?, server_deleted_at = ?"
	setArgs = append(slices.Clone(setArgs), ServerStateLive, "")
	if predicate == "" {
		predicate = "server_state <> ? OR server_deleted_at <> ''"
	} else {
		predicate = "(" + predicate + " OR server_state <> ? OR server_deleted_at <> '')"
	}
	predicateArgs = append(slices.Clone(predicateArgs), ServerStateLive)
	return setClause, setArgs, predicate, predicateArgs
}

// triageUpdate builds the SET clause, its args, and the
// only-rewrite-on-change predicate (plus its args) for one validated
// action. updated_at is part of every SET clause; rows already in the
// target state fail the predicate and are left completely untouched.
// triageUpdate is triageUpdateBase plus the ReviveDeleted widening:
// validated folder-changing requests claiming deleted rows back get
// the revival SET/predicate; every other request is unchanged.
func triageUpdate(req TriageRequest, now string) (string, []any, string, []any, error) {
	setClause, setArgs, predicate, predicateArgs, err := triageUpdateBase(req, now)
	if err != nil || !req.ReviveDeleted {
		return setClause, setArgs, predicate, predicateArgs, err
	}
	setClause, setArgs, predicate, predicateArgs = reviveUpdate(setClause, setArgs, predicate, predicateArgs)
	return setClause, setArgs, predicate, predicateArgs, nil
}

func triageUpdateBase(req TriageRequest, now string) (setClause string, setArgs []any, predicate string, predicateArgs []any, err error) {
	switch req.Action {
	case TriageMarkRead:
		value := boolToInt(*req.Unread)
		return "is_unread = ?, updated_at = ?", []any{value, now}, "is_unread <> ?", []any{value}, nil
	case TriageStar:
		value := boolToInt(*req.Starred)
		return "is_starred = ?, updated_at = ?", []any{value, now}, "is_starred <> ?", []any{value}, nil
	case TriageMove:
		return "folder_ext_id = ?, folder_role = ?, updated_at = ?",
			[]any{req.TargetFolderExtID, req.TargetFolderRole, now},
			"(folder_ext_id <> ? OR folder_role <> ?)",
			[]any{req.TargetFolderExtID, req.TargetFolderRole}, nil
	case TriageDelete:
		if *req.Permanent {
			return "server_state = ?, server_deleted_at = ?, updated_at = ?",
				[]any{ServerStateDeleted, now, now}, "", nil, nil
		}
		return "folder_ext_id = ?, folder_role = ?, updated_at = ?",
			[]any{req.TrashFolderExtID, folderRoleTrash, now},
			"(folder_ext_id <> ? OR folder_role <> ?)",
			[]any{req.TrashFolderExtID, folderRoleTrash}, nil
	case TriageSpam:
		if *req.IsSpam {
			return "folder_ext_id = ?, folder_role = ?, updated_at = ?",
				[]any{req.JunkFolderExtID, folderRoleJunk, now},
				"(folder_ext_id <> ? OR folder_role <> ?)",
				[]any{req.JunkFolderExtID, folderRoleJunk}, nil
		}
		return "folder_ext_id = ?, folder_role = ?, updated_at = ?",
			[]any{req.TargetFolderExtID, req.TargetFolderRole, now},
			"(folder_ext_id <> ? OR folder_role <> ?)",
			[]any{req.TargetFolderExtID, req.TargetFolderRole}, nil
	default:
		return "", nil, "", nil, invalidTriage("unknown action %q", req.Action)
	}
}

func validateTriageRequest(req TriageRequest) ([]string, error) {
	if !validID(req.PluginID) || !validID(req.WorkspaceExtID) {
		return nil, invalidTriage("plugin_id and workspace_ext_id are required")
	}
	if len(req.ExtMsgIDs) == 0 {
		return nil, invalidTriage("ext_msg_ids must not be empty")
	}
	seen := map[string]struct{}{}
	ids := make([]string, 0, len(req.ExtMsgIDs))
	for _, id := range req.ExtMsgIDs {
		if !validID(id) {
			return nil, invalidTriage("ext_msg_ids contains a blank message id")
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	switch req.Action {
	case TriageMarkRead:
		if req.Unread == nil {
			return nil, invalidTriage("unread is required for mark_read")
		}
		if err := requireNoStray(req, map[string]bool{"unread": true}, nil); err != nil {
			return nil, err
		}
	case TriageStar:
		if req.Starred == nil {
			return nil, invalidTriage("starred is required for star")
		}
		if err := requireNoStray(req, map[string]bool{"starred": true}, nil); err != nil {
			return nil, err
		}
	case TriageMove:
		if err := requireDest("target_folder_ext_id", req.TargetFolderExtID); err != nil {
			return nil, err
		}
		if err := validateNotConfirmedDestination(req); err != nil {
			return nil, err
		}
		if err := rejectTrashJunkRole(req.TargetFolderRole); err != nil {
			return nil, err
		}
	case TriageDelete:
		if req.Permanent == nil {
			return nil, invalidTriage("permanent is required for delete")
		}
		if *req.Permanent {
			if !req.Confirmed {
				return nil, invalidTriage("permanent delete requires confirmed=true")
			}
			if err := requireNoStray(req, map[string]bool{"permanent": true}, nil); err != nil {
				return nil, err
			}
		} else {
			if err := requireDest("trash_folder_ext_id", req.TrashFolderExtID); err != nil {
				return nil, err
			}
			if err := requireNoStray(req, map[string]bool{"permanent": true}, map[string]bool{"trash_folder_ext_id": true}); err != nil {
				return nil, err
			}
		}
	case TriageSpam:
		if req.IsSpam == nil {
			return nil, invalidTriage("is_spam is required for spam")
		}
		if *req.IsSpam {
			if err := requireDest("junk_folder_ext_id", req.JunkFolderExtID); err != nil {
				return nil, err
			}
			if err := requireNoStray(req, map[string]bool{"is_spam": true}, map[string]bool{"junk_folder_ext_id": true}); err != nil {
				return nil, err
			}
		} else {
			if err := requireDest("target_folder_ext_id", req.TargetFolderExtID); err != nil {
				return nil, err
			}
			if err := requireNoStray(req, map[string]bool{"is_spam": true}, map[string]bool{"target_folder_ext_id": true, "target_folder_role": true}); err != nil {
				return nil, err
			}
			if err := rejectTrashJunkRole(req.TargetFolderRole); err != nil {
				return nil, err
			}
		}
	default:
		return nil, invalidTriage("unknown action %q", req.Action)
	}
	// ReviveDeleted is meaningful only where a destination folder
	// claims the row live again: move, soft delete, and spam either
	// way. Mark-read/star never change ownership, and permanent
	// delete marks deleted by definition.
	if req.ReviveDeleted {
		reviveOK := req.Action == TriageMove || req.Action == TriageSpam ||
			(req.Action == TriageDelete && req.Permanent != nil && !*req.Permanent)
		if !reviveOK {
			return nil, invalidTriage("revive_deleted is only allowed for move, soft delete and spam actions")
		}
	}
	return ids, nil
}

// validateNotConfirmedDestination is the shared move-action stray-field
// gate (kept separate so the move case reads top-to-bottom).
func validateNotConfirmedDestination(req TriageRequest) error {
	return requireNoStray(req, nil, map[string]bool{
		"target_folder_ext_id": true, "target_folder_role": true,
	})
}

// BulkTriage applies one triage action to the named messages in a
// single transaction. Rows outside the exact scope, rows no longer in
// FolderExtID (when given), and — unless ReviveDeleted widens a
// folder-changing action — deleted-on-server rows are never
// touched; payloads and identity are preserved (see the file
// contract).
func (s *Store) BulkTriage(ctx context.Context, req TriageRequest) (TriageResult, error) {
	ids, err := validateTriageRequest(req)
	if err != nil {
		return TriageResult{}, err
	}
	result := TriageResult{Requested: int64(len(ids))}
	now := formatArchiveTime(s.nowUTC())
	setClause, setArgs, predicate, predicateArgs, err := triageUpdate(req, now)
	if err != nil {
		return TriageResult{}, err
	}
	scopeFolder := ""
	if validID(req.FolderExtID) {
		scopeFolder = req.FolderExtID
	}
	err = s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		result.Affected = 0
		for start := 0; start < len(ids); start += triageBatchSize {
			end := min(start+triageBatchSize, len(ids))
			batch := ids[start:end]
			args := make([]any, 0, len(setArgs)+len(batch)+4)
			args = append(args, setArgs...)
			args = append(args, req.PluginID, req.WorkspaceExtID)
			stateCond := "server_state = ?"
			if req.ReviveDeleted {
				stateCond = "server_state IN (?, ?)"
				args = append(args, ServerStateLive, ServerStateDeleted)
			} else {
				args = append(args, ServerStateLive)
			}
			var sb strings.Builder
			sb.WriteString("UPDATE mail_archive_messages SET " + setClause +
				" WHERE plugin_id = ? AND workspace_ext_id = ? AND " + stateCond + "")
			if scopeFolder != "" {
				sb.WriteString(" AND folder_ext_id = ?")
				args = append(args, scopeFolder)
			}
			sb.WriteString(" AND ext_msg_id IN (" + placeholders(len(batch)) + ")")
			args = append(args, predArgsAsAny(batch)...)
			if predicate != "" {
				sb.WriteString(" AND " + predicate)
				args = append(args, predicateArgs...)
			}
			res, err := tx.ExecContext(shielded, sb.String(), args...)
			if err != nil {
				return err
			}
			affected, err := res.RowsAffected()
			if err != nil {
				return err
			}
			result.Affected += affected
		}
		return nil
	})
	if err != nil {
		return TriageResult{}, err
	}
	return result, nil
}

func predArgsAsAny(ids []string) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}

// EmptyFolder marks every live row of one trash/junk folder
// deleted_on_server in a single transaction (payloads retained, nothing
// physically deleted). The role gate reads the folder's live rows
// first: any live row whose role is not trash/junk aborts the whole
// operation before anything changes. A folder with no live rows is an
// idempotent no-op success.
func (s *Store) EmptyFolder(ctx context.Context, req EmptyFolderRequest) (TriageResult, error) {
	if !validID(req.PluginID) || !validID(req.WorkspaceExtID) || !validID(req.FolderExtID) {
		return TriageResult{}, invalidTriage("plugin_id, workspace_ext_id and folder_ext_id are required")
	}
	if !req.Confirmed {
		return TriageResult{}, invalidTriage("empty folder requires confirmed=true")
	}
	limitIDs, err := emptyLimitIDs(req)
	if err != nil {
		return TriageResult{}, err
	}
	result := TriageResult{}
	now := formatArchiveTime(s.nowUTC())
	err = s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		result = TriageResult{}
		if req.LimitToIDs {
			return emptyFolderLimited(shielded, tx, req, limitIDs, now, &result)
		}
		rows, err := tx.QueryContext(shielded,
			`SELECT folder_role, COUNT(*) FROM mail_archive_messages
			WHERE plugin_id = ? AND workspace_ext_id = ? AND folder_ext_id = ? AND server_state = ?
			GROUP BY folder_role`,
			req.PluginID, req.WorkspaceExtID, req.FolderExtID, ServerStateLive)
		if err != nil {
			return err
		}
		type roleCount struct {
			role  string
			count int64
		}
		var groups []roleCount
		for rows.Next() {
			var group roleCount
			if err := rows.Scan(&group.role, &group.count); err != nil {
				rows.Close()
				return err
			}
			groups = append(groups, group)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, group := range groups {
			if group.role != folderRoleTrash && group.role != folderRoleJunk {
				return fmt.Errorf("%w: folder %s/%s/%s has live rows with role %q",
					ErrFolderNotTrashOrJunk, req.PluginID, req.WorkspaceExtID, req.FolderExtID, group.role)
			}
			result.Requested += group.count
		}
		// Batch by rowid keyset: each UPDATE takes the next live rows in
		// rowid order; marked rows leave the live set, so the loop
		// drains the folder without ever holding it whole.
		for {
			batchRows, err := tx.QueryContext(shielded,
				`SELECT rowid FROM mail_archive_messages
				WHERE plugin_id = ? AND workspace_ext_id = ? AND folder_ext_id = ? AND server_state = ?
				ORDER BY rowid ASC LIMIT ?`,
				req.PluginID, req.WorkspaceExtID, req.FolderExtID, ServerStateLive, triageBatchSize)
			if err != nil {
				return err
			}
			var batch []int64
			for batchRows.Next() {
				var rowID int64
				if err := batchRows.Scan(&rowID); err != nil {
					batchRows.Close()
					return err
				}
				batch = append(batch, rowID)
			}
			if err := batchRows.Err(); err != nil {
				batchRows.Close()
				return err
			}
			batchRows.Close()
			if len(batch) == 0 {
				break
			}
			args := make([]any, 0, len(batch)+2)
			args = append(args, ServerStateDeleted, now, now)
			for _, rowID := range batch {
				args = append(args, rowID)
			}
			res, err := tx.ExecContext(shielded,
				`UPDATE mail_archive_messages
				SET server_state = ?, server_deleted_at = ?, updated_at = ?
				WHERE rowid IN (`+placeholders(len(batch))+`)`,
				args...)
			if err != nil {
				return err
			}
			affected, err := res.RowsAffected()
			if err != nil {
				return err
			}
			result.Affected += affected
			if len(batch) < triageBatchSize {
				break
			}
		}
		return nil
	})
	if err != nil {
		return TriageResult{}, err
	}
	return result, nil
}

// emptyLimitIDs validates and deduplicates the LimitIDs snapshot
// (byte-exact, like every identity here). It returns nil for an
// unlimited request.
func emptyLimitIDs(req EmptyFolderRequest) ([]string, error) {
	if !req.LimitToIDs {
		return nil, nil
	}
	seen := map[string]struct{}{}
	out := make([]string, 0, len(req.LimitIDs))
	for _, id := range req.LimitIDs {
		if !validID(id) {
			return nil, invalidTriage("limit_ids contains a blank message id")
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out, nil
}

// emptyFolderLimited is the LimitToIDs form of EmptyFolder: only the
// snapshotted live rows can be emptied, under the same trash/junk
// role gate as the unlimited form (evaluated over the limited live
// rows only). Rows that arrived in the folder after the snapshot —
// e.g. brought in by a post-action sync — are not in the limit set
// and stay live. An empty limit set is an idempotent no-op.
func emptyFolderLimited(ctx context.Context, tx *sql.Tx, req EmptyFolderRequest, limitIDs []string, now string, result *TriageResult) error {
	for start := 0; start < len(limitIDs); start += triageBatchSize {
		end := min(start+triageBatchSize, len(limitIDs))
		batch := limitIDs[start:end]
		args := make([]any, 0, len(batch)+4)
		args = append(args, req.PluginID, req.WorkspaceExtID, req.FolderExtID, ServerStateLive)
		args = append(args, predArgsAsAny(batch)...)
		rows, err := tx.QueryContext(ctx,
			`SELECT folder_role, COUNT(*) FROM mail_archive_messages
			WHERE plugin_id = ? AND workspace_ext_id = ? AND folder_ext_id = ? AND server_state = ?
				AND ext_msg_id IN (`+placeholders(len(batch))+`)
			GROUP BY folder_role`, args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var role string
			var count int64
			if err := rows.Scan(&role, &count); err != nil {
				rows.Close()
				return err
			}
			if role != folderRoleTrash && role != folderRoleJunk {
				rows.Close()
				return fmt.Errorf("%w: folder %s/%s/%s has live rows with role %q",
					ErrFolderNotTrashOrJunk, req.PluginID, req.WorkspaceExtID, req.FolderExtID, role)
			}
			result.Requested += count
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
	}
	for start := 0; start < len(limitIDs); start += triageBatchSize {
		end := min(start+triageBatchSize, len(limitIDs))
		batch := limitIDs[start:end]
		ordered := make([]any, 0, len(batch)+7)
		ordered = append(ordered, ServerStateDeleted, now, now, req.PluginID, req.WorkspaceExtID, ServerStateLive, req.FolderExtID)
		ordered = append(ordered, predArgsAsAny(batch)...)
		res, err := tx.ExecContext(ctx,
			`UPDATE mail_archive_messages
			SET server_state = ?, server_deleted_at = ?, updated_at = ?
			WHERE plugin_id = ? AND workspace_ext_id = ? AND server_state = ? AND folder_ext_id = ?
				AND ext_msg_id IN (`+placeholders(len(batch))+`)`, ordered...)
		if err != nil {
			return err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		result.Affected += affected
	}
	return nil
}
