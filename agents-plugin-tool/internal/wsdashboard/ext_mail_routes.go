package wsdashboard

import (
	"errors"
	"net/http"
	"strings"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// Dashboard HTTP surface for mail folders, threads and triage actions
// (ticket 261221, Decisions 1-2, additive /api/ext/chat/mail/*). Every
// route reuses extMailArchiveRoute: loopback viewer only (404 otherwise),
// private/no-store, per-method allowlist, and TrustedWrite same-origin
// for writes. No MCP/agent tool reaches these routes, and no request
// field accepts a server filesystem path: IDs are opaque adapter/archive
// identities only.

func (d *Daemon) registerExtMailRoutes(mux *http.ServeMux) {
	d.extMailArchiveRoute(mux, "/api/ext/chat/mail/folders", map[string]http.HandlerFunc{"GET": d.handleExtMailFolders})
	d.extMailArchiveRoute(mux, "/api/ext/chat/mail/threads", map[string]http.HandlerFunc{"GET": d.handleExtMailThreads})
	d.extMailArchiveRoute(mux, "/api/ext/chat/mail/threads/{thread_id}", map[string]http.HandlerFunc{"GET": d.handleExtMailThread})
	d.extMailArchiveRoute(mux, "/api/ext/chat/mail/actions/{action}", map[string]http.HandlerFunc{"POST": d.handleExtMailAction})
}

// extMailError maps the typed wschat mail errors onto HTTP. Revision
// conflicts carry the current revision so the owner UI can refetch and
// retry against fresh state; the stream-upgrade failure is explicitly
// retryable (upgrade the adapter or shrink the attachment, then resend —
// no adapter call was made and the draft is untouched).
func (d *Daemon) extMailError(w http.ResponseWriter, err error) {
	var conflict *wschat.MailDraftRevisionConflictError
	switch {
	case errors.As(err, &conflict):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "revision_conflict", "message": "mail draft was modified; refetch and retry",
			"draft_id": conflict.DraftID, "current_revision": conflict.CurrentRevision,
			"expected_revision": conflict.ExpectedRevision, "retryable": false,
		})
	case errors.Is(err, wschat.ErrMailDraftStreamUpgradeRequired):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":     "stream_upgrade_required",
			"message":   "oversized attachment requires an adapter upgrade (mail_archive_stream); the draft was not sent",
			"retryable": true, "upgrade_required": true,
		})
	case errors.Is(err, wschat.ErrMailDraftNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error": "not_found", "message": "mail draft not found", "retryable": false,
		})
	case errors.Is(err, wschat.ErrMailDraftAccessDenied):
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "access_denied", "message": "mail draft access denied", "retryable": false,
		})
	case errors.Is(err, wsmailarchive.ErrDraftNoPendingDiff):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "no_pending_diff", "message": "draft has no pending AI diff", "retryable": false,
		})
	case errors.Is(err, wsmailarchive.ErrDraftNothingToUndo):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "nothing_to_undo", "message": "draft has nothing to undo", "retryable": false,
		})
	case errors.Is(err, wschat.ErrMailActionUnsupported):
		writeJSON(w, http.StatusNotImplemented, map[string]any{
			"error": "mail_action_unsupported", "message": "mail action unsupported by adapter", "retryable": false,
		})
	case errors.Is(err, wschat.ErrMailArchiveUnavailable):
		d.extMailArchiveUnavailable(w)
	default:
		extChatError(w, err)
	}
}

func (d *Daemon) extMailServiceReady(w http.ResponseWriter) bool {
	if d.extChat == nil {
		d.extMailError(w, wsext.ErrCacheDisabled)
		return false
	}
	return true
}

// extMailScopeQuery reads and validates the plugin_id/workspace_id query
// scope shared by the GET mail routes.
func extMailScopeQuery(w http.ResponseWriter, r *http.Request) (pluginID, workspaceID string, ok bool) {
	pluginID = r.URL.Query().Get("plugin_id")
	workspaceID = r.URL.Query().Get("workspace_id")
	if err := wsext.ValidatePluginID(pluginID); err != nil {
		extChatError(w, extChatInvalid("invalid plugin_id"))
		return "", "", false
	}
	if strings.TrimSpace(workspaceID) == "" {
		extChatError(w, extChatInvalid("workspace_id is required"))
		return "", "", false
	}
	return pluginID, workspaceID, true
}

func (d *Daemon) handleExtMailFolders(w http.ResponseWriter, r *http.Request) {
	if !d.extMailServiceReady(w) {
		return
	}
	pluginID, workspaceID, ok := extMailScopeQuery(w, r)
	if !ok {
		return
	}
	folders, err := d.extChat.MailFolders(r.Context(), pluginID, workspaceID)
	if err != nil {
		d.extMailError(w, err)
		return
	}
	if folders == nil {
		folders = []wschat.MailFolder{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"folders": folders})
}

func extMailThreadQuery(w http.ResponseWriter, r *http.Request) (wschat.MailThreadQuery, bool) {
	pluginID, workspaceID, ok := extMailScopeQuery(w, r)
	if !ok {
		return wschat.MailThreadQuery{}, false
	}
	q := r.URL.Query()
	limit, err := extChatInt(r, "limit", 50, 200)
	if err != nil {
		extChatError(w, err)
		return wschat.MailThreadQuery{}, false
	}
	parsed := wschat.MailThreadQuery{
		PluginID: pluginID, WorkspaceExtID: workspaceID, FolderExtID: q.Get("folder_ext_id"),
		Query: q.Get("query"), Sender: q.Get("sender"),
		To: q.Get("to"), Cc: q.Get("cc"), Participant: q.Get("participant"),
		Subject:     q.Get("subject"),
		ServerState: q.Get("server_state"), SortBy: q.Get("sort_by"), SortDir: q.Get("sort_dir"),
		Limit: limit, Cursor: q.Get("cursor"),
	}
	switch parsed.ServerState {
	case "", "all", wsmailarchive.ServerStateLive, wsmailarchive.ServerStateDeleted:
	default:
		extChatError(w, extChatInvalid("invalid server_state"))
		return wschat.MailThreadQuery{}, false
	}
	switch parsed.SortBy {
	case "", "date", "size":
	default:
		extChatError(w, extChatInvalid("invalid sort_by"))
		return wschat.MailThreadQuery{}, false
	}
	switch parsed.SortDir {
	case "", "asc", "desc":
	default:
		extChatError(w, extChatInvalid("invalid sort_dir"))
		return wschat.MailThreadQuery{}, false
	}
	for _, flag := range []struct {
		key string
		dst *bool
	}{
		{"unread_only", &parsed.UnreadOnly},
		{"has_attachment", &parsed.HasAttachment},
		{"starred_only", &parsed.StarredOnly},
		{"ai_allowed_only", &parsed.AIAllowedOnly},
	} {
		value, err := extChatFlag(r, flag.key)
		if err != nil {
			extChatError(w, err)
			return wschat.MailThreadQuery{}, false
		}
		*flag.dst = value
	}
	return parsed, true
}

func (d *Daemon) handleExtMailThreads(w http.ResponseWriter, r *http.Request) {
	if !d.extMailServiceReady(w) {
		return
	}
	q, ok := extMailThreadQuery(w, r)
	if !ok {
		return
	}
	page, err := d.extChat.MailThreads(r.Context(), q)
	if err != nil {
		d.extMailError(w, err)
		return
	}
	if page.Threads == nil {
		page.Threads = []wschat.MailThreadSummary{}
	}
	writeJSON(w, http.StatusOK, page)
}

func (d *Daemon) handleExtMailThread(w http.ResponseWriter, r *http.Request) {
	if !d.extMailServiceReady(w) {
		return
	}
	q, ok := extMailThreadQuery(w, r)
	if !ok {
		return
	}
	detail, err := d.extChat.MailThread(r.Context(), q, r.PathValue("thread_id"))
	if err != nil {
		d.extMailError(w, err)
		return
	}
	if detail.Messages == nil {
		detail.Messages = []wschat.MailThreadMessage{}
	}
	writeJSON(w, http.StatusOK, detail)
}

// extMailActionMethods maps the public action segment to the exact
// optional ws-ext/v1 mail RPC the Service dispatches. Soft delete is the
// service default (permanent=false unless explicitly requested): it
// moves mail to live Trash and never erases the local archive copy.
var extMailActionMethods = map[string]string{
	"mark-read":     wschat.MethodMailMarkRead,
	"star":          wschat.MethodMailStar,
	"move":          wschat.MethodMailMove,
	"delete":        wschat.MethodMailDelete,
	"spam":          wschat.MethodMailSpam,
	"folder-create": wschat.MethodMailFolderCreate,
	"folder-empty":  wschat.MethodMailFolderEmpty,
}

type extMailActionRequest struct {
	PluginID          string   `json:"plugin_id"`
	WorkspaceID       string   `json:"workspace_id"`
	FolderExtID       string   `json:"folder_ext_id,omitempty"`
	ExtMsgIDs         []string `json:"ext_msg_ids,omitempty"`
	Unread            *bool    `json:"unread,omitempty"`
	Starred           *bool    `json:"starred,omitempty"`
	TargetFolderExtID string   `json:"target_folder_ext_id,omitempty"`
	Permanent         *bool    `json:"permanent,omitempty"`
	IsSpam            *bool    `json:"is_spam,omitempty"`
	Name              string   `json:"name,omitempty"`
	ParentExtID       string   `json:"parent_ext_id,omitempty"`
}

func (d *Daemon) handleExtMailAction(w http.ResponseWriter, r *http.Request) {
	if !d.extMailServiceReady(w) {
		return
	}
	action := r.PathValue("action")
	method, known := extMailActionMethods[action]
	if !known {
		extChatError(w, extChatInvalid("unknown mail action"))
		return
	}
	var req extMailActionRequest
	if !extChatDecode(w, r, &req) {
		return
	}
	if err := wsext.ValidatePluginID(req.PluginID); err != nil {
		extChatError(w, extChatInvalid("invalid plugin_id"))
		return
	}
	// Toggle presence is part of the wire contract for the set-state
	// actions: an absent flag must never silently read as false. The
	// Service additionally rejects every stray field per method.
	switch action {
	case "mark-read":
		if req.Unread == nil {
			extChatError(w, extChatInvalid("unread is required"))
			return
		}
	case "star":
		if req.Starred == nil {
			extChatError(w, extChatInvalid("starred is required"))
			return
		}
	case "spam":
		if req.IsSpam == nil {
			extChatError(w, extChatInvalid("is_spam is required"))
			return
		}
	}
	result, err := d.extChat.MailAction(r.Context(), req.PluginID, method, wschat.MailActionParams{
		WorkspaceID: req.WorkspaceID, FolderExtID: req.FolderExtID, ExtMsgIDs: req.ExtMsgIDs,
		Unread: req.Unread, Starred: req.Starred, TargetFolderExtID: req.TargetFolderExtID,
		Permanent: req.Permanent, IsSpam: req.IsSpam, Name: req.Name, ParentExtID: req.ParentExtID,
	})
	if err != nil {
		d.extMailError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
