package wsdashboard

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsext"
)

const extChatJSONLimit = 4 << 20

func extChatInvalid(message string) error {
	return &wsext.RPCError{Code: wsext.JSONRPCInvalidParams, Message: message}
}
func extChatError(w http.ResponseWriter, err error, extra ...map[string]any) {
	status, code, message := http.StatusServiceUnavailable, "unavailable", "chat service unavailable"
	body := map[string]any{}
	if ext, ok := wsext.ParseExtError(err); ok {
		code, message = ext.Code, ext.Message
		switch code {
		case wsext.ErrCodeAuthExpired:
			status = 401
		case wsext.ErrCodePermissionDenied:
			status = 403
		case wsext.ErrCodeConversationNotFound:
			status = 404
		case wsext.ErrCodeMessageTooLong, wsext.ErrCodeAttachmentTooLarge:
			status = 413
		case wsext.ErrCodeRateLimited:
			status = 429
		case wsext.ErrCodeNetworkTransient:
			status = 503
		}
		if ext.RetryAfterMs > 0 {
			body["retry_after_ms"] = ext.RetryAfterMs
			seconds := ext.RetryAfterMs / 1000
			if ext.RetryAfterMs%1000 != 0 {
				seconds++
			}
			w.Header().Set("Retry-After", strconv.FormatInt(seconds, 10))
		}
		if ext.MaxTextBytes > 0 {
			body["max_text_bytes"] = ext.MaxTextBytes
		}
		if ext.MaxAttachmentBytes > 0 {
			body["max_attachment_bytes"] = ext.MaxAttachmentBytes
		}
	} else {
		var rpc *wsext.RPCError
		switch {
		case errors.As(err, &rpc):
			switch rpc.Code {
			case wsext.JSONRPCInvalidParams:
				status, code, message = 400, "invalid_params", rpc.Message
			case wsext.JSONRPCMethodNotFound:
				status, code, message = 501, "method_not_found", rpc.Message
			}
		case errors.Is(err, sql.ErrNoRows), errors.Is(err, wsext.ErrBlobNotFound):
			status, code, message = 404, "not_found", "chat resource not found"
		case errors.Is(err, wsext.ErrBlobTooLarge):
			status, code, message = 413, wsext.ErrCodeAttachmentTooLarge, "attachment too large"
		}
	}
	body["error"], body["message"] = code, message
	for _, values := range extra {
		for key, value := range values {
			body[key] = value
		}
	}
	writeJSON(w, status, body)
}
func extChatDecode(w http.ResponseWriter, r *http.Request, dst any) bool {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, extChatJSONLimit))
	if err != nil || len(bytes.TrimSpace(raw)) == 0 || bytes.TrimSpace(raw)[0] != '{' {
		extChatError(w, extChatInvalid("request must be a bounded JSON object"))
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		extChatError(w, extChatInvalid("invalid request JSON"))
		return false
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		extChatError(w, extChatInvalid("expected one JSON object"))
		return false
	}
	return true
}
func extChatInt(r *http.Request, key string, def, maximum int) (int, error) {
	value := r.URL.Query().Get(key)
	if value == "" {
		return def, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return 0, extChatInvalid("invalid " + key)
	}
	return max(1, min(n, maximum)), nil
}
func extChatFlag(r *http.Request, key string) (bool, error) {
	value := r.URL.Query().Get(key)
	if value == "" {
		return false, nil
	}
	flag, err := strconv.ParseBool(value)
	if err != nil {
		return false, extChatInvalid("invalid " + key)
	}
	return flag, nil
}
func extChatWorkspace(r *http.Request) (string, error) {
	ws := r.URL.Query().Get("workspace_id")
	if strings.TrimSpace(ws) == "" {
		return "", extChatInvalid("workspace_id is required")
	}
	return ws, nil
}

// Gate every method at the registered path before decoding, looking up state,
// staging blobs or subscribing. Even method errors stay private/local-only.
func (d *Daemon) extChatRoute(mux *http.ServeMux, path string, methods map[string]http.HandlerFunc) {
	mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if !localViewer(r) {
			http.NotFound(w, r)
			return
		}
		handler, ok := methods[r.Method]
		if !ok {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.Method == "POST" || r.Method == "PATCH" || r.Method == "DELETE" {
			local, own := TrustedWrite(r)
			if !local {
				http.NotFound(w, r)
				return
			}
			if !own {
				extChatError(w, &wsext.ExtError{Code: wsext.ErrCodePermissionDenied, Message: "same-origin request required"})
				return
			}
		}
		if d.extChat == nil {
			extChatError(w, wsext.ErrCacheDisabled)
			return
		}
		if id := r.PathValue("plugin_id"); id != "" && wsext.ValidatePluginID(id) != nil {
			extChatError(w, extChatInvalid("invalid plugin_id"))
			return
		}
		handler(w, r)
	})
}
func (d *Daemon) registerExtChatAPI(mux *http.ServeMux) {
	// The plugin picker reads RAM even while the chat cache is unavailable.
	mux.HandleFunc("/api/ext/chat/plugins", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if !localViewer(r) {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		plugins := []map[string]string{}
		if d.extChat != nil {
			d.extChatNamesMu.RLock()
			ids := make([]string, 0, len(d.extChatNames))
			for id := range d.extChatNames {
				ids = append(ids, id)
			}
			d.extChatNamesMu.RUnlock()
			for _, plugin := range d.ExtChatPlugins(ids) {
				plugins = append(plugins, map[string]string{"plugin_id": plugin.PluginID, "display_name": plugin.DisplayName, "status": plugin.Status})
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"plugins": plugins})
	})
	p := "/api/ext/chat"
	d.extChatRoute(mux, p+"/drawers", map[string]http.HandlerFunc{"GET": d.handleExtChatDrawers, "POST": d.handleExtChatDrawers})
	d.extChatRoute(mux, p+"/drawers/{drawer_id}", map[string]http.HandlerFunc{"PATCH": d.handleExtChatDrawer, "DELETE": d.handleExtChatDrawer})
	d.extChatRoute(mux, p+"/events", map[string]http.HandlerFunc{"GET": d.handleExtChatEvents})
	d.extChatRoute(mux, p+"/search", map[string]http.HandlerFunc{"GET": d.handleExtChatSearch})
	d.extChatRoute(mux, p+"/proposals", map[string]http.HandlerFunc{"GET": d.handleExtChatProposals})
	d.extChatRoute(mux, p+"/proposals/{proposal_id}", map[string]http.HandlerFunc{"PATCH": d.handleExtChatProposal})
	d.extChatRoute(mux, p+"/proposals/{proposal_id}/approve", map[string]http.HandlerFunc{"POST": d.handleExtChatProposal})
	d.extChatRoute(mux, p+"/proposals/{proposal_id}/dismiss", map[string]http.HandlerFunc{"POST": d.handleExtChatProposal})
	p += "/plugins/{plugin_id}"
	d.extChatRoute(mux, p+"/workspaces", map[string]http.HandlerFunc{"GET": d.handleExtChatWorkspaces})
	d.extChatRoute(mux, p+"/conversations", map[string]http.HandlerFunc{"GET": d.handleExtChatConversations})
	d.extChatRoute(mux, p+"/conversations/open-dm", map[string]http.HandlerFunc{"POST": d.handleExtChatOpenDM})
	d.extChatRoute(mux, p+"/sync-now", map[string]http.HandlerFunc{"POST": d.handleExtChatSync})
	d.extChatRoute(mux, p+"/users", map[string]http.HandlerFunc{"GET": d.handleExtChatUsers})
	d.extChatRoute(mux, p+"/org-tree", map[string]http.HandlerFunc{"GET": d.handleExtChatOrg})
	p += "/conversations/{conv_id}"
	d.extChatRoute(mux, p+"/prefs", map[string]http.HandlerFunc{"PATCH": d.handleExtChatPrefs})
	d.extChatRoute(mux, p+"/members", map[string]http.HandlerFunc{"GET": d.handleExtChatMembers})
	d.extChatRoute(mux, p+"/messages", map[string]http.HandlerFunc{"GET": d.handleExtChatMessages, "POST": d.handleExtChatSend})
	d.extChatRoute(mux, p+"/messages/{ext_msg_id}", map[string]http.HandlerFunc{"PATCH": d.handleExtChatMutation, "DELETE": d.handleExtChatMutation})
	d.extChatRoute(mux, p+"/messages/{ext_msg_id}/reactions", map[string]http.HandlerFunc{"POST": d.handleExtChatMutation})
	d.extChatRoute(mux, p+"/mark-read", map[string]http.HandlerFunc{"POST": d.handleExtChatRead})
	d.extChatRoute(mux, p+"/backfill", map[string]http.HandlerFunc{"POST": d.handleExtChatBackfill})
}
func (d *Daemon) handleExtChatWorkspaces(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("plugin_id")
	workspaces, err := d.extChat.Workspaces(r.Context(), id)
	if err != nil {
		extChatError(w, err)
		return
	}
	snap, _ := d.extChat.RuntimeSnapshot(id)
	caps, limits := extChatKnownMetadata(snap)
	writeJSON(w, 200, map[string]any{"workspaces": workspaces, "status": snap.Status, "auth_state": snap.AuthState, "active_challenge": snap.ActiveChallenge, "capabilities": caps, "limits": limits})
}
func (d *Daemon) handleExtChatConversations(w http.ResponseWriter, r *http.Request) {
	ws, err := extChatWorkspace(r)
	if err != nil {
		extChatError(w, err)
		return
	}
	archived, err := extChatFlag(r, "include_archived")
	if err != nil {
		extChatError(w, err)
		return
	}
	kind := r.URL.Query().Get("kind")
	if kind != "" && !strings.Contains("|channel_public|channel_private|dm|mpim|mail_folder|feed|", "|"+kind+"|") {
		extChatError(w, extChatInvalid("invalid kind"))
		return
	}
	conversations, err := d.extChat.Conversations(r.Context(), wschat.ConversationQuery{PluginID: r.PathValue("plugin_id"), WorkspaceID: ws, Kind: kind, IncludeArchived: archived})
	if err != nil {
		extChatError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"conversations": conversations})
}
func (d *Daemon) handleExtChatMessages(w http.ResponseWriter, r *http.Request) {
	ws, err := extChatWorkspace(r)
	if err != nil {
		extChatError(w, err)
		return
	}
	limit, err := extChatInt(r, "limit", 50, 200)
	if err != nil {
		extChatError(w, err)
		return
	}
	q := r.URL.Query()
	if q.Get("before_sort_key") != "" && q.Get("after_sort_key") != "" {
		extChatError(w, extChatInvalid("before_sort_key and after_sort_key are mutually exclusive"))
		return
	}
	page, err := d.extChat.Messages(r.Context(), wschat.MessageQuery{PluginID: r.PathValue("plugin_id"), WorkspaceID: ws, ConversationExtID: r.PathValue("conv_id"), ThreadRootID: q.Get("thread_root_id"), BeforeSortKey: q.Get("before_sort_key"), AfterSortKey: q.Get("after_sort_key"), BeforeExtMsgID: q.Get("before_ext_msg_id"), AfterExtMsgID: q.Get("after_ext_msg_id"), Limit: limit})
	if err != nil {
		extChatError(w, err)
		return
	}
	writeJSON(w, 200, page)
}
func (d *Daemon) handleExtChatPrefs(w http.ResponseWriter, r *http.Request) {
	var req struct {
		WorkspaceID string `json:"workspace_id"`
		wschat.PrefsPatch
	}
	if !extChatDecode(w, r, &req) {
		return
	}
	target := wschat.ConversationTarget{WorkspaceID: req.WorkspaceID, ConversationExtID: r.PathValue("conv_id")}
	if err := d.extChat.UpdatePrefs(r.Context(), r.PathValue("plugin_id"), target, req.PrefsPatch); err != nil {
		extChatError(w, err)
		return
	}
	prefs, err := d.extChat.Prefs(r.Context(), r.PathValue("plugin_id"), target)
	if err != nil {
		extChatError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"prefs": prefs})
}
func (d *Daemon) handleExtChatOpenDM(w http.ResponseWriter, r *http.Request) {
	var req wschat.OpenDMParams
	if !extChatDecode(w, r, &req) {
		return
	}
	result, err := d.extChat.OpenDM(r.Context(), r.PathValue("plugin_id"), req)
	if err != nil {
		extChatError(w, err)
		return
	}
	writeJSON(w, 200, result)
}
func (d *Daemon) handleExtChatMembers(w http.ResponseWriter, r *http.Request) {
	ws, err := extChatWorkspace(r)
	if err != nil {
		extChatError(w, err)
		return
	}
	limit, err := extChatInt(r, "limit", 100, 500)
	if err != nil {
		extChatError(w, err)
		return
	}
	result, err := d.extChat.Members(r.Context(), r.PathValue("plugin_id"), wschat.MembersParams{ConversationTarget: wschat.ConversationTarget{WorkspaceID: ws, ConversationExtID: r.PathValue("conv_id")}, Limit: limit, Cursor: r.URL.Query().Get("cursor")})
	if err != nil {
		extChatError(w, err)
		return
	}
	writeJSON(w, 200, result)
}
func (d *Daemon) handleExtChatSync(w http.ResponseWriter, r *http.Request) {
	var req wsext.SyncNowParams
	if !extChatDecode(w, r, &req) {
		return
	}
	if err := d.extChat.SyncNow(r.Context(), r.PathValue("plugin_id"), req); err != nil {
		extChatError(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
func (d *Daemon) handleExtChatBackfill(w http.ResponseWriter, r *http.Request) {
	var req wsext.HistoryFetchParams
	if !extChatDecode(w, r, &req) {
		return
	}
	req.ConversationExtID = r.PathValue("conv_id")
	result, err := d.extChat.HistoryFetch(r.Context(), r.PathValue("plugin_id"), req)
	if err != nil {
		extChatError(w, err)
		return
	}
	writeJSON(w, 200, result)
}
func (d *Daemon) handleExtChatRead(w http.ResponseWriter, r *http.Request) {
	var req wschat.MarkReadParams
	if !extChatDecode(w, r, &req) {
		return
	}
	req.ConversationExtID = r.PathValue("conv_id")
	result, err := d.extChat.MarkRead(r.Context(), r.PathValue("plugin_id"), req)
	if err != nil {
		extChatError(w, err)
		return
	}
	writeJSON(w, 200, result)
}
func (d *Daemon) handleExtChatMutation(w http.ResponseWriter, r *http.Request) {
	target := wschat.MessageTarget{ConversationTarget: wschat.ConversationTarget{ConversationExtID: r.PathValue("conv_id")}, ExtMsgID: r.PathValue("ext_msg_id")}
	var result any
	var err error
	switch r.Method {
	case "DELETE":
		target.WorkspaceID, err = extChatWorkspace(r)
		if err == nil {
			result, err = d.extChat.Delete(r.Context(), r.PathValue("plugin_id"), target)
		}
	case "PATCH":
		var req wschat.EditParams
		if !extChatDecode(w, r, &req) {
			return
		}
		target.WorkspaceID = req.WorkspaceID
		req.MessageTarget = target
		result, err = d.extChat.Edit(r.Context(), r.PathValue("plugin_id"), req)
	case "POST":
		var req wschat.ReactParams
		if !extChatDecode(w, r, &req) {
			return
		}
		target.WorkspaceID = req.WorkspaceID
		req.MessageTarget = target
		result, err = d.extChat.React(r.Context(), r.PathValue("plugin_id"), req)
	}
	if err != nil {
		extChatError(w, err)
		return
	}
	writeJSON(w, 200, result)
}
func (d *Daemon) handleExtChatProposals(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	proposals, err := d.extChat.Proposals(r.Context(), wschat.ProposalQuery{PluginID: q.Get("plugin_id"), WorkspaceID: q.Get("workspace_id"), ConversationExtID: q.Get("conv_id"), Status: q.Get("status")})
	if err != nil {
		extChatError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"proposals": proposals})
}
func (d *Daemon) handleExtChatProposal(w http.ResponseWriter, r *http.Request) {
	var result wschat.Proposal
	var err error
	id := r.PathValue("proposal_id")
	switch {
	case r.Method == "PATCH":
		var req struct {
			Payload json.RawMessage `json:"payload"`
		}
		if !extChatDecode(w, r, &req) {
			return
		}
		result, err = d.extChat.EditProposal(r.Context(), id, req.Payload)
	case strings.HasSuffix(r.URL.Path, "/approve"):
		result, err = d.extChat.ApproveProposal(r.Context(), id)
	default:
		result, err = d.extChat.DismissProposal(r.Context(), id)
	}
	if err != nil {
		extChatError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"proposal": result})
}
