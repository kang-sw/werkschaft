package wschat

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// Capability-gated mail triage/folder actions over the ws-ext/v1 optional
// RPCs (Decision 1 of the mail-protocol ticket) plus the folder listing the
// dashboard consumes. The adapter RPC is the only remote effect: a
// successful call is then mirrored into the local mail archive
// (wsmailarchive.BulkTriage / EmptyFolder) inside the same serialized
// Service operation, after a best-effort SyncNow so adapter-pushed deltas
// land first and the archive update deterministically applies the
// requested state on top of (or equal to) them. Failures before or during
// the RPC write nothing locally; failures during archive sync are returned
// with the RPC result because the remote effect already happened and every
// action here is set-state (idempotent) on retry. No Chat mutation path
// (msg/*) is ever used for mail triage.
//
// Folder authorization for a remote action is exact and current only:
// the folder must exist as a visible, non-tombstoned mail_folder
// conversation in the ext-cache right now. Archived folder roles are
// never consulted to authorize a destructive action — an archive-only
// or tombstoned folder fails closed pre-RPC (the archive keeps rows
// for folders the server has since removed, and their retained roles
// must not resurrect authority).
//
// Folder-changing mirrors (move/soft delete/spam) claim rows back to
// live in the destination even when the post-RPC sync delivered the
// source-folder tombstone before the destination echo
// (TriageRequest.ReviveDeleted), and afterwards retire any stale
// ext-cache source projection so search/get cannot expose the moved
// mail under the old folder's authorization. A folder_empty mirror
// only empties the live IDs snapshotted before the RPC, so
// post-action arrivals synced in afterwards stay live. An adapter
// -32601 for a method that advertises its token is remembered
// per-action for the current plugin instance (mail_action_sync.go)
// and surfaced on folder listings, hiding only that control.

// ErrMailActionUnsupported reports an adapter that lacks the mail
// capability for the method, or answered -32601 (method not found) despite
// advertising it. Dashboards should disable only the affected action;
// other actions on the same adapter may still work.
var ErrMailActionUnsupported = errors.New("wschat: mail action unsupported by adapter")

// Known stored folder roles (chat_conversations.folder_role vocabulary).
// "" is the legitimate role of a custom folder, distinct from "unknown".
func knownMailFolderRole(role string) bool {
	switch role {
	case "", "inbox", "sent", "drafts", "trash", "archive", "junk":
		return true
	}
	return false
}

// validMailID mirrors the archive identity contract: an opaque ID is any
// non-blank value, preserved byte-exact (never trimmed).
func validMailID(id string) bool { return strings.TrimSpace(id) != "" }

// MailFolder is one dashboard folder row: live conversation metadata joined
// with archive counts and the adapter capability flags for this plugin.
// DraftCount is surfaced only for the drafts-role folder (it is a
// workspace-wide mail_drafts count, not a message count).
type MailFolder struct {
	PluginID       string `json:"plugin_id"`
	WorkspaceExtID string `json:"workspace_ext_id"`
	FolderExtID    string `json:"folder_ext_id"`
	FolderRole     string `json:"folder_role"`
	Name           string `json:"name"`
	ParentExtID    string `json:"parent_ext_id,omitempty"`
	TotalCount     int64  `json:"total_count"`
	UnreadCount    int64  `json:"unread_count"`
	DraftCount     int64  `json:"draft_count"`
	AgentReadOptIn bool   `json:"agent_read_opt_in"`
	// Capability flags require mail plus the token; a flag is false when
	// the adapter is stopped/unknown so the UI disables only those
	// controls instead of hiding the mailbox.
	Mail         bool `json:"mail"`
	MailTriage   bool `json:"mail_triage"`
	MailFolders  bool `json:"mail_folders"`
	MailHTML     bool `json:"mail_html"`
	SyncBackfill bool `json:"sync_backfill"`
	// UnsupportedActions is the per-action degraded set for the
	// current adapter instance: RPC methods (mail/mark_read, …)
	// the adapter answered -32601 for despite advertising its token.
	// The UI hides only those controls; every other action on the
	// same adapter stays available. Omitted when nothing degraded.
	UnsupportedActions map[string]bool `json:"unsupported_actions,omitempty"`
}

func mailFolderRoleRank(role string) int {
	switch role {
	case "inbox":
		return 0
	case "sent":
		return 1
	case "drafts":
		return 2
	case "archive":
		return 3
	case "junk":
		return 4
	case "trash":
		return 5
	}
	return 6
}

// mailCapabilityFlags reads the supervisor snapshot only (no ping): folder
// listing is a read path and must not issue RPCs.
func (s *Service) mailCapabilityFlags(plugin string) Capabilities {
	if s.runtime == nil {
		return Capabilities{}
	}
	snap, ok := s.runtime.Snapshot(plugin)
	if !ok || !snap.Enabled {
		return Capabilities{}
	}
	caps, err := ParseCapabilities(snap.Capabilities, snap.Limits)
	if err != nil {
		return Capabilities{}
	}
	return caps
}

// MailFolders lists the visible mail folders of one plugin/workspace with
// archive total/unread counts (plus the local draft count on the drafts
// folder) and per-action capability flags. Without an attached archive the
// counts degrade to the conversation unread counter and zero totals.
func (s *Service) MailFolders(ctx context.Context, plugin, workspace string) ([]MailFolder, error) {
	if err := wsext.ValidatePluginID(plugin); err != nil {
		return nil, invalid(err.Error())
	}
	if !validMailID(workspace) {
		return nil, invalid("workspace_id is required")
	}
	convs, err := s.Conversations(ctx, ConversationQuery{
		PluginID: plugin, WorkspaceID: workspace, Kind: "mail_folder", IncludeArchived: false,
	})
	if err != nil {
		return nil, err
	}
	caps := s.mailCapabilityFlags(plugin)
	mailCap := caps["mail"]
	unsupported := s.unsupportedMailActions(plugin)
	out := make([]MailFolder, 0, len(convs))
	for _, conv := range convs {
		folder := MailFolder{
			PluginID:           plugin,
			WorkspaceExtID:     workspace,
			FolderExtID:        conv.ConversationExtID,
			FolderRole:         conv.FolderRole,
			Name:               conv.DisplayName,
			ParentExtID:        conv.ParentExtID,
			AgentReadOptIn:     conv.AgentReadOptIn,
			Mail:               mailCap,
			MailTriage:         mailCap && caps["mail_triage"],
			MailFolders:        mailCap && caps["mail_folders"],
			MailHTML:           mailCap && caps["mail_html"],
			SyncBackfill:       mailCap && caps["sync_backfill"],
			UnsupportedActions: unsupported,
		}
		if s.mailArchive != nil {
			counts, err := s.mailArchive.FolderCounts(ctx, wsmailarchive.Folder{
				PluginID: plugin, WorkspaceExtID: workspace, FolderExtID: conv.ConversationExtID,
			})
			if err != nil {
				return nil, err
			}
			folder.TotalCount = counts.TotalCount
			folder.UnreadCount = counts.UnreadCount
			if conv.FolderRole == "drafts" {
				folder.DraftCount = counts.DraftCount
			}
		} else {
			folder.UnreadCount = conv.UnreadCount
		}
		out = append(out, folder)
	}
	slices.SortFunc(out, func(a, b MailFolder) int {
		if d := mailFolderRoleRank(a.FolderRole) - mailFolderRoleRank(b.FolderRole); d != 0 {
			return d
		}
		if d := strings.Compare(a.Name, b.Name); d != 0 {
			return d
		}
		return strings.Compare(a.FolderExtID, b.FolderExtID)
	})
	return out, nil
}

// mailFolderRole resolves the stored role of one exact folder in owner
// scope. ONLY the live conversation row authorizes: the folder must
// currently exist as a visible (non-tombstoned workspace), non-
// tombstoned mail_folder in the ext-cache. There is deliberately no
// archive fallback: archived rows outlive their folder (a folder the
// server removed keeps its role in retained archive rows, including
// for tombstoned folders), and that stale role must never authorize a
// remote folder action. found=false means the folder is unknown/not
// visible in this plugin/workspace, distinct from a found custom
// folder whose role is "". A nil cache fails closed.
func (s *Service) mailFolderRole(ctx context.Context, plugin, workspace, folder string) (string, bool, error) {
	if s.cache == nil {
		return "", false, nil
	}
	var role string
	found := false
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT r.folder_role FROM chat_conversations r WHERE r.plugin_id=? AND r.workspace_ext_id=? AND r.conversation_ext_id=? AND r.kind='mail_folder' AND r.tombstone=0 AND `+workspaceVisible,
			plugin, workspace, folder).Scan(&role)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err == nil {
			found = true
		}
		return err
	})
	return role, found, err
}

// mailFolderByRole finds the deterministic (smallest ext id) visible
// current folder carrying a standard role in owner scope. Cache-only
// like mailFolderRole: no archive scan (the previous newest-1000
// envelope fallback loaded full unrelated bodies and could resurrect
// a tombstoned folder's role).
func (s *Service) mailFolderByRole(ctx context.Context, plugin, workspace, role string) (string, bool, error) {
	if s.cache == nil {
		return "", false, nil
	}
	var id string
	found := false
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `SELECT r.conversation_ext_id FROM chat_conversations r WHERE r.plugin_id=? AND r.workspace_ext_id=? AND r.kind='mail_folder' AND r.folder_role=? AND r.tombstone=0 AND `+workspaceVisible+` ORDER BY r.conversation_ext_id LIMIT 1`,
			plugin, workspace, role).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err == nil {
			found = true
		}
		return err
	})
	return id, found, err
}

func (s *Service) mailFolderIDs(ctx context.Context, plugin, workspace string) (map[string]bool, error) {
	ids := map[string]bool{}
	if s.cache == nil {
		return ids, nil
	}
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT conversation_ext_id FROM chat_conversations WHERE plugin_id=? AND workspace_ext_id=? AND kind='mail_folder' AND tombstone=0`, plugin, workspace)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids[id] = true
		}
		return rows.Err()
	})
	return ids, err
}

// findCreatedMailFolder locates the single folder that appeared for a
// folder_create reply carrying no folder_ext_id: name+parent must match and
// the id must not have existed before the RPC.
func (s *Service) findCreatedMailFolder(ctx context.Context, plugin, workspace, name, parent string, before map[string]bool) (string, bool, error) {
	if s.cache == nil {
		return "", false, nil
	}
	var matches []string
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT conversation_ext_id FROM chat_conversations WHERE plugin_id=? AND workspace_ext_id=? AND kind='mail_folder' AND display_name=? AND parent_ext_id=? AND tombstone=0 ORDER BY conversation_ext_id`,
			plugin, workspace, name, parent)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			if !before[id] {
				matches = append(matches, id)
			}
		}
		return rows.Err()
	})
	if err != nil || len(matches) != 1 {
		return "", false, err
	}
	return matches[0], true, nil
}

// mailActionPlan is the fully validated local half of one MailAction: the
// capability token, the archive mutation to apply after a successful RPC
// (nil for folder_create, whose archive effect arrives via pushed folder
// records), and the deduplicated message IDs sent on the wire.
type mailActionPlan struct {
	token    string
	ids      []string
	triage   *wsmailarchive.TriageRequest
	empty    *wsmailarchive.EmptyFolderRequest
	create   bool
	moveRole string // requested destination role for mail/move plans
}

func boolPtr(v bool) *bool { return &v }

func dedupeMailIDs(ids []string) ([]string, error) {
	if len(ids) == 0 {
		return nil, invalid("ext_msg_ids must not be empty")
	}
	out := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		if !validMailID(id) {
			return nil, invalid("ext_msg_ids contains a blank message id")
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

// planMailAction validates every parameter, ID, scope and destination role
// locally — before any capability ping or adapter RPC — and resolves the
// archive destination. Unknown folders/roles are rejected here so the
// adapter is never asked to act on a folder this host cannot own-scope.
func (s *Service) planMailAction(ctx context.Context, plugin, method string, p MailActionParams) (mailActionPlan, error) {
	if !validMailID(p.WorkspaceID) {
		return mailActionPlan{}, invalid("workspace_id is required")
	}
	rejectStray := func(pointers map[string]bool, stringsAllowed map[string]bool, idsAllowed bool) error {
		sets := map[string]*bool{
			"unread": p.Unread, "starred": p.Starred, "permanent": p.Permanent, "is_spam": p.IsSpam,
		}
		for name, ptr := range sets {
			if ptr != nil && !pointers[name] {
				return invalid(fmt.Sprintf("%s must not be set for %s", name, method))
			}
		}
		strs := map[string]string{
			"target_folder_ext_id": p.TargetFolderExtID, "name": p.Name, "parent_ext_id": p.ParentExtID,
		}
		for name, v := range strs {
			if v != "" && !stringsAllowed[name] {
				return invalid(fmt.Sprintf("%s must not be set for %s", name, method))
			}
		}
		if !idsAllowed && len(p.ExtMsgIDs) > 0 {
			return invalid(fmt.Sprintf("ext_msg_ids must not be set for %s", method))
		}
		return nil
	}
	// Optional source folder: when named it must be a known folder of this
	// owner scope (byte-exact), and BulkTriage re-checks row ownership.
	sourceFolder := func() error {
		if p.FolderExtID == "" {
			return nil
		}
		if !validMailID(p.FolderExtID) {
			return invalid("folder_ext_id is blank")
		}
		_, found, err := s.mailFolderRole(ctx, plugin, p.WorkspaceID, p.FolderExtID)
		if err != nil {
			return err
		}
		if !found {
			return invalid("unknown folder_ext_id")
		}
		return nil
	}
	resolveRole := func(folder string) (string, error) {
		if !validMailID(folder) {
			return "", invalid("folder ext id is required")
		}
		role, found, err := s.mailFolderRole(ctx, plugin, p.WorkspaceID, folder)
		if err != nil {
			return "", err
		}
		if !found {
			return "", invalid(fmt.Sprintf("unknown target folder %q", folder))
		}
		if !knownMailFolderRole(role) {
			return "", invalid(fmt.Sprintf("unknown role %q for target folder", role))
		}
		return role, nil
	}
	byRole := func(role string) (string, error) {
		id, found, err := s.mailFolderByRole(ctx, plugin, p.WorkspaceID, role)
		if err != nil {
			return "", err
		}
		if !found {
			return "", invalid(fmt.Sprintf("no %s folder in scope", role))
		}
		return id, nil
	}
	base := func(action wsmailarchive.TriageAction, ids []string) wsmailarchive.TriageRequest {
		return wsmailarchive.TriageRequest{
			Action: action, PluginID: plugin, WorkspaceExtID: p.WorkspaceID,
			FolderExtID: p.FolderExtID, ExtMsgIDs: ids,
		}
	}
	// moveTriage maps a destination folder onto the archive action that may
	// assign its role: trash only via soft delete, junk only via spam,
	// everything else via plain move. The wire RPC stays mail/move.
	moveTriage := func(ids []string, target, role string) wsmailarchive.TriageRequest {
		req := base(wsmailarchive.TriageMove, ids)
		// A successful remote move is authoritative even if the
		// post-RPC sync tombstones the source folder before the
		// destination echo arrives: claim the row back live.
		req.ReviveDeleted = true
		switch role {
		case "trash":
			req.Action = wsmailarchive.TriageDelete
			req.Permanent = boolPtr(false)
			req.TrashFolderExtID = target
		case "junk":
			req.Action = wsmailarchive.TriageSpam
			req.IsSpam = boolPtr(true)
			req.JunkFolderExtID = target
		default:
			req.TargetFolderExtID = target
			req.TargetFolderRole = role
		}
		return req
	}

	switch method {
	case MethodMailMarkRead, MethodMailStar, MethodMailMove, MethodMailDelete, MethodMailSpam:
		ids, err := dedupeMailIDs(p.ExtMsgIDs)
		if err != nil {
			return mailActionPlan{}, err
		}
		if err := sourceFolder(); err != nil {
			return mailActionPlan{}, err
		}
		plan := mailActionPlan{token: "mail_triage", ids: ids}
		switch method {
		case MethodMailMarkRead:
			if p.Unread == nil {
				return mailActionPlan{}, invalid("unread is required for mail/mark_read")
			}
			if err := rejectStray(map[string]bool{"unread": true}, nil, true); err != nil {
				return mailActionPlan{}, err
			}
			req := base(wsmailarchive.TriageMarkRead, ids)
			req.Unread = p.Unread
			plan.triage = &req
		case MethodMailStar:
			if p.Starred == nil {
				return mailActionPlan{}, invalid("starred is required for mail/star")
			}
			if err := rejectStray(map[string]bool{"starred": true}, nil, true); err != nil {
				return mailActionPlan{}, err
			}
			req := base(wsmailarchive.TriageStar, ids)
			req.Starred = p.Starred
			plan.triage = &req
		case MethodMailMove:
			if err := rejectStray(nil, map[string]bool{"target_folder_ext_id": true}, true); err != nil {
				return mailActionPlan{}, err
			}
			role, err := resolveRole(p.TargetFolderExtID)
			if err != nil {
				return mailActionPlan{}, err
			}
			req := moveTriage(ids, p.TargetFolderExtID, role)
			plan.triage = &req
			plan.moveRole = role
		case MethodMailDelete:
			if p.Permanent == nil {
				return mailActionPlan{}, invalid("permanent is required for mail/delete")
			}
			if *p.Permanent {
				if err := rejectStray(map[string]bool{"permanent": true}, nil, true); err != nil {
					return mailActionPlan{}, err
				}
				req := base(wsmailarchive.TriageDelete, ids)
				req.Permanent = p.Permanent
				// The explicit typed toggle from the dashboard is the
				// confirmation; archive rows are retained, only marked
				// deleted_on_server.
				req.Confirmed = true
				plan.triage = &req
			} else {
				if err := rejectStray(map[string]bool{"permanent": true}, map[string]bool{"target_folder_ext_id": true}, true); err != nil {
					return mailActionPlan{}, err
				}
				trash := p.TargetFolderExtID
				if trash != "" {
					role, err := resolveRole(trash)
					if err != nil {
						return mailActionPlan{}, err
					}
					if role != "trash" {
						return mailActionPlan{}, invalid("soft delete target must be a trash folder")
					}
				} else {
					trash, err = byRole("trash")
					if err != nil {
						return mailActionPlan{}, err
					}
				}
				req := base(wsmailarchive.TriageDelete, ids)
				req.Permanent = p.Permanent
				req.ReviveDeleted = true
				req.TrashFolderExtID = trash
				plan.triage = &req
			}
		case MethodMailSpam:
			if p.IsSpam == nil {
				return mailActionPlan{}, invalid("is_spam is required for mail/spam")
			}
			if err := rejectStray(map[string]bool{"is_spam": true}, map[string]bool{"target_folder_ext_id": true}, true); err != nil {
				return mailActionPlan{}, err
			}
			req := base(wsmailarchive.TriageSpam, ids)
			req.IsSpam = p.IsSpam
			req.ReviveDeleted = true
			if *p.IsSpam {
				junk := p.TargetFolderExtID
				if junk != "" {
					role, err := resolveRole(junk)
					if err != nil {
						return mailActionPlan{}, err
					}
					if role != "junk" {
						return mailActionPlan{}, invalid("spam target must be a junk folder")
					}
				} else {
					junk, err = byRole("junk")
					if err != nil {
						return mailActionPlan{}, err
					}
				}
				req.JunkFolderExtID = junk
			} else {
				// Reverse of spam: ordinary (non-trash/junk) destination,
				// defaulting to this scope's inbox-role folder.
				if p.TargetFolderExtID != "" {
					role, err := resolveRole(p.TargetFolderExtID)
					if err != nil {
						return mailActionPlan{}, err
					}
					if role == "trash" || role == "junk" {
						return mailActionPlan{}, invalid("un-spam target must not be a trash or junk folder")
					}
					req.TargetFolderExtID = p.TargetFolderExtID
					req.TargetFolderRole = role
				} else {
					inbox, err := byRole("inbox")
					if err != nil {
						return mailActionPlan{}, err
					}
					req.TargetFolderExtID = inbox
					req.TargetFolderRole = "inbox"
				}
			}
			plan.triage = &req
		}
		return plan, nil
	case MethodMailFolderCreate:
		if strings.TrimSpace(p.Name) == "" {
			return mailActionPlan{}, invalid("name is required for mail/folder_create")
		}
		if p.FolderExtID != "" {
			return mailActionPlan{}, invalid("folder_ext_id must not be set for mail/folder_create")
		}
		if err := rejectStray(nil, map[string]bool{"name": true, "parent_ext_id": true}, false); err != nil {
			return mailActionPlan{}, err
		}
		if p.ParentExtID != "" {
			if !validMailID(p.ParentExtID) {
				return mailActionPlan{}, invalid("parent_ext_id is blank")
			}
			_, found, err := s.mailFolderRole(ctx, plugin, p.WorkspaceID, p.ParentExtID)
			if err != nil {
				return mailActionPlan{}, err
			}
			if !found {
				return mailActionPlan{}, invalid("unknown parent_ext_id")
			}
		}
		return mailActionPlan{token: "mail_folders", create: true}, nil
	case MethodMailFolderEmpty:
		if !validMailID(p.FolderExtID) {
			return mailActionPlan{}, invalid("folder_ext_id is required for mail/folder_empty")
		}
		if err := rejectStray(nil, nil, false); err != nil {
			return mailActionPlan{}, err
		}
		role, found, err := s.mailFolderRole(ctx, plugin, p.WorkspaceID, p.FolderExtID)
		if err != nil {
			return mailActionPlan{}, err
		}
		if !found || (role != "trash" && role != "junk") {
			return mailActionPlan{}, invalid("mail/folder_empty is restricted to trash or junk folders")
		}
		return mailActionPlan{token: "mail_folders", empty: &wsmailarchive.EmptyFolderRequest{
			PluginID: plugin, WorkspaceExtID: p.WorkspaceID, FolderExtID: p.FolderExtID, Confirmed: true,
		}}, nil
	}
	return mailActionPlan{}, invalid(fmt.Sprintf("unknown mail action method %q", method))
}

// syncMailActionFolders best-effort pulls adapter-pushed deltas for the
// folders this action touched. Errors are ignored on purpose: the archive
// update below applies the requested state deterministically regardless,
// and a later push overwrites with the same authoritative state.
// alsoFolder, when non-empty, is an additional folder to sync: the
// server-assigned destination from the RPC reply when it differs
// from the requested target, so its authoritative echo is pulled in
// on this sync instead of waiting for a later push.
func (s *Service) syncMailActionFolders(ctx context.Context, plugin string, p MailActionParams, alsoFolder ...string) {
	if s.runtime == nil {
		return
	}
	convs := []string{}
	seen := map[string]bool{}
	for _, conv := range append([]string{p.FolderExtID, p.TargetFolderExtID, p.ParentExtID}, alsoFolder...) {
		if conv != "" && !seen[conv] {
			seen[conv] = true
			convs = append(convs, conv)
		}
	}
	if len(convs) == 0 {
		_ = s.runtime.SyncNow(ctx, plugin, "", p.WorkspaceID)
		return
	}
	for _, conv := range convs {
		_ = s.runtime.SyncNow(ctx, plugin, conv, p.WorkspaceID)
	}
}

// MailAction executes one exact, known mail RPC (mail/mark_read, mail/star,
// mail/move, mail/delete, mail/spam, mail/folder_create, mail/folder_empty)
// gated by mail + mail_triage/mail_folders. Validation, folder-role
// resolution and capability checks all happen before the RPC; -32601 (local
// capability gate or adapter reply) degrades to ErrMailActionUnsupported
// with no local writes. On RPC success the pushed deltas are synced
// best-effort and the archive mirror (BulkTriage/EmptyFolder) applies the
// requested state with a cancellation-detached context, so a caller
// disconnect after the remote effect cannot leave the archive stale.
// folder_create returns the new folder_ext_id (from the reply, or the
// single newly-pushed folder matching name+parent); every folder-changing
// action returns and mirrors the server's actual destination folder when
// the reply reports one, else the requested target. Archive copies are
// never erased: soft delete moves live rows to Trash, permanent delete
// and folder-empty only mark deleted_on_server. See the file header and
// mail_action_sync.go for the degraded-flag, revive, snapshot and
// cache-retirement guarantees.
func (s *Service) MailAction(ctx context.Context, plugin, method string, p MailActionParams) (MailActionResult, error) {
	if err := wsext.ValidatePluginID(plugin); err != nil {
		return MailActionResult{}, invalid(err.Error())
	}
	s.mailActionMu.Lock()
	defer s.mailActionMu.Unlock()

	plan, err := s.planMailAction(ctx, plugin, method, p)
	if err != nil {
		return MailActionResult{}, err
	}
	caps, _, err := s.capabilities(ctx, plugin)
	if err != nil {
		return MailActionResult{}, err
	}
	if err := caps.Require("mail", plan.token); err != nil {
		return MailActionResult{}, fmt.Errorf("%w: %w", ErrMailActionUnsupported, err)
	}
	if s.mailActionUnsupportedFor(plugin, method) {
		// This adapter instance already answered -32601 for exactly
		// this method; folder listings hide the control, and the
		// service refuses to re-dispatch it until the adapter
		// restarts (new instance) or the host restarts.
		return MailActionResult{}, fmt.Errorf("%w: adapter method not found (-32601)", ErrMailActionUnsupported)
	}
	var beforeFolders map[string]bool
	if plan.create {
		beforeFolders, err = s.mailFolderIDs(ctx, plugin, p.WorkspaceID)
		if err != nil {
			return MailActionResult{}, err
		}
	}
	// Snapshot the folder's live IDs BEFORE the folder_empty RPC (and
	// therefore before the post-RPC sync): the archive mirror may only
	// empty rows the remote action actually targeted, never
	// post-action arrivals the sync merely brought in afterwards.
	var emptyIDs []string
	if plan.empty != nil && s.mailArchive != nil {
		emptyIDs, err = s.snapshotLiveFolderIDs(ctx, plugin, p.WorkspaceID, plan.empty.FolderExtID)
		if err != nil {
			return MailActionResult{}, err
		}
		plan.empty.LimitToIDs = true
		plan.empty.LimitIDs = emptyIDs
	}
	if err := ctx.Err(); err != nil {
		return MailActionResult{}, err
	}
	rpcParams := p
	if plan.ids != nil {
		rpcParams.ExtMsgIDs = plan.ids
	}
	var result MailActionResult
	if err := s.runtime.Call(ctx, plugin, method, rpcParams, &result); err != nil {
		var rpcErr *wsext.RPCError
		if errors.As(err, &rpcErr) && rpcErr.Code == wsext.JSONRPCMethodNotFound {
			s.recordMailActionUnsupported(plugin, method)
			return MailActionResult{}, fmt.Errorf("%w: %w", ErrMailActionUnsupported, err)
		}
		return MailActionResult{}, err
	}
	// The remote effect happened; local synchronization must not be
	// abandoned just because the caller went away.
	syncCtx := context.WithoutCancel(ctx)
	s.syncMailActionFolders(syncCtx, plugin, p, result.FolderExtID)

	if plan.create {
		if !validMailID(result.FolderExtID) {
			id, found, ferr := s.findCreatedMailFolder(syncCtx, plugin, p.WorkspaceID, p.Name, p.ParentExtID, beforeFolders)
			if ferr != nil {
				return result, ferr
			}
			if !found {
				return result, invalid("mail/folder_create reply missing folder_ext_id")
			}
			result.FolderExtID = id
		}
	}
	// Honor the server's actual destination for every folder-changing
	// action (move, soft delete, spam either way): when the reply
	// names a different folder than requested, retarget the mirror
	// onto it, resolving its role from the now-current folder row,
	// else from the just-synced archive row, else the planned role.
	if plan.triage != nil {
		if planned := plannedMailDest(plan.triage); planned != "" {
			effective := result.FolderExtID
			if !validMailID(effective) {
				effective = planned
			}
			result.FolderExtID = effective
			if effective != planned {
				role := plannedMailDestRole(plan)
				if r, found, rerr := s.mailFolderRole(syncCtx, plugin, p.WorkspaceID, effective); rerr == nil && found && knownMailFolderRole(r) {
					role = r
				} else if r, ok := s.syncedMailFolderRole(syncCtx, plugin, p.WorkspaceID, plan.ids, effective); ok {
					role = r
				}
				plan.triage = retargetMailTriage(*plan.triage, effective, role)
			}
		}
	}

	affected := int64(0)
	if s.mailArchive != nil {
		if plan.empty != nil {
			res, err := s.mailArchive.EmptyFolder(syncCtx, *plan.empty)
			if err != nil {
				return result, fmt.Errorf("wschat: mail folder_empty archive sync: %w", err)
			}
			affected = res.Affected
		} else if plan.triage != nil {
			res, err := s.mailArchive.BulkTriage(syncCtx, *plan.triage)
			if err != nil {
				return result, fmt.Errorf("wschat: mail action archive sync: %w", err)
			}
			affected = res.Affected
		}
	}
	// Retire stale ext-cache source projections now that the archive
	// owns the new state: moved mail must not remain gettable/searchable
	// under its old folder (which may be agent-opted-in while the
	// destination is denied). The archive copy is untouched. Runs in
	// one short cache transaction, after the RPC, so no cache lock is
	// ever held across the adapter call. Permanent delete and
	// folder-empty retire in every mail folder (keepFolder ""); folder
	// changes keep the effective destination's projection.
	if plan.empty != nil {
		if err := s.retireStaleMailCacheProjections(syncCtx, plugin, p.WorkspaceID, emptyIDs, ""); err != nil {
			return result, fmt.Errorf("wschat: mail folder_empty cache retire: %w", err)
		}
	} else if plan.triage != nil && plan.triage.Action != wsmailarchive.TriageMarkRead && plan.triage.Action != wsmailarchive.TriageStar {
		keep := plannedMailDest(plan.triage)
		if err := s.retireStaleMailCacheProjections(syncCtx, plugin, p.WorkspaceID, plan.ids, keep); err != nil {
			return result, fmt.Errorf("wschat: mail action cache retire: %w", err)
		}
	}
	s.publish(plugin, "mail.action", map[string]any{
		"method": method, "workspace_id": p.WorkspaceID,
		"folder_ext_id": result.FolderExtID, "affected": affected,
	})
	return result, nil
}

// plannedMailDestRole returns the role a triage plan already resolved
// for its destination, used only when a server-assigned destination
// folder cannot be resolved after sync.
func plannedMailDestRole(plan mailActionPlan) string {
	if plan.triage == nil {
		return plan.moveRole
	}
	switch plan.triage.Action {
	case wsmailarchive.TriageMove:
		return plan.moveRole
	case wsmailarchive.TriageDelete:
		return "trash"
	case wsmailarchive.TriageSpam:
		if plan.triage.IsSpam != nil && *plan.triage.IsSpam {
			return "junk"
		}
		return plan.triage.TargetFolderRole
	}
	return plan.moveRole
}

// syncedMailFolderRole reports the folder role of a just-synced
// archive row that the authoritative delta already placed in folder.
// It is consulted only after the post-RPC sync, for a single named
// message (never a scan), and only to label a server-assigned
// destination the cache does not know yet.
func (s *Service) syncedMailFolderRole(ctx context.Context, plugin, workspace string, ids []string, folder string) (string, bool) {
	if s.mailArchive == nil {
		return "", false
	}
	for _, id := range ids {
		m, found, err := s.mailArchive.GetMessage(ctx, plugin, workspace, id)
		if err != nil || !found {
			continue
		}
		if m.FolderExtID == folder && knownMailFolderRole(m.FolderRole) {
			return m.FolderRole, true
		}
	}
	return "", false
}

// mailMoveTriage rewrites a validated move plan onto an effective
// destination, re-applying the trash/junk internal mapping.
func mailMoveTriage(req wsmailarchive.TriageRequest, target, role string) *wsmailarchive.TriageRequest {
	// Reset every destination field, then set only the mapped one.
	req.Action = wsmailarchive.TriageMove
	req.Unread, req.Starred, req.Permanent, req.IsSpam = nil, nil, nil, nil
	req.TargetFolderExtID, req.TargetFolderRole = "", ""
	req.TrashFolderExtID, req.JunkFolderExtID = "", ""
	req.Confirmed = false
	switch role {
	case "trash":
		req.Action = wsmailarchive.TriageDelete
		req.Permanent = boolPtr(false)
		req.TrashFolderExtID = target
	case "junk":
		req.Action = wsmailarchive.TriageSpam
		req.IsSpam = boolPtr(true)
		req.JunkFolderExtID = target
	default:
		req.TargetFolderExtID = target
		req.TargetFolderRole = role
	}
	out := req
	return &out
}
