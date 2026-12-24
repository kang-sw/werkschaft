package wsdashboard

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsext"
)

func (d *Daemon) handleExtChatUsers(w http.ResponseWriter, r *http.Request) {
	ws, err := extChatWorkspace(r)
	if err != nil {
		extChatError(w, err)
		return
	}
	limit, err := extChatInt(r, "limit", 25, 100)
	if err != nil {
		extChatError(w, err)
		return
	}
	remote, err := extChatFlag(r, "remote")
	if err != nil {
		extChatError(w, err)
		return
	}
	q := r.URL.Query()
	plugin := r.PathValue("plugin_id")
	query := wschat.UserQuery{PluginID: plugin, WorkspaceID: ws, Query: q.Get("q"), Department: q.Get("department"), Limit: limit + 1, Cursor: q.Get("cursor")}
	if raw := q.Get("ids"); raw != "" {
		query.IDs = strings.Split(raw, ",")
		if len(query.IDs) > 100 {
			extChatError(w, extChatInvalid("at most 100 IDs are allowed"))
			return
		}
		for _, id := range query.IDs {
			if strings.TrimSpace(id) == "" {
				extChatError(w, extChatInvalid("invalid user ID"))
				return
			}
		}
	}
	if remote && len(query.IDs) == 0 {
		result, err := d.extChat.UsersSearch(r.Context(), plugin, wschat.UsersSearchParams{WorkspaceID: ws, Query: query.Query, Department: query.Department, Limit: limit, Cursor: query.Cursor})
		if err != nil {
			extChatError(w, err)
			return
		}
		users := result.Users
		if users == nil {
			users = []wschat.UserProfile{}
		}
		writeJSON(w, 200, map[string]any{"users": users, "next_cursor": result.NextCursor})
		return
	}
	if len(query.IDs) > 0 {
		query.Query, query.Department = "", ""
		hydrate := query
		hydrate.Cursor = ""
		hydrate.Limit = 100
		cached, err := d.extChat.Users(r.Context(), hydrate)
		if err != nil {
			extChatError(w, err)
			return
		}
		found := map[string]bool{}
		for _, user := range cached {
			found[user.ExtUserID] = true
		}
		missing := []string{}
		for _, id := range query.IDs {
			if !found[id] {
				missing = append(missing, id)
			}
		}
		if len(missing) > 0 {
			if _, err := d.extChat.UsersGet(r.Context(), plugin, wschat.UsersGetParams{WorkspaceID: ws, ExtUserIDs: missing}); err != nil {
				extChatError(w, err)
				return
			}
		}
	}
	users, err := d.extChat.Users(r.Context(), query)
	if err != nil {
		extChatError(w, err)
		return
	}
	next := ""
	if len(users) > limit {
		users = users[:limit]
		last := users[len(users)-1]
		raw, _ := json.Marshal([]string{last.Department, last.DisplayName, last.ExtUserID})
		next = string(raw)
	}
	writeJSON(w, 200, map[string]any{"users": users, "next_cursor": next})
}
func (d *Daemon) handleExtChatOrg(w http.ResponseWriter, r *http.Request) {
	ws, err := extChatWorkspace(r)
	if err != nil {
		extChatError(w, err)
		return
	}
	refresh, err := extChatFlag(r, "refresh")
	if err != nil {
		extChatError(w, err)
		return
	}
	plugin := r.PathValue("plugin_id")
	snap, _ := d.extChat.RuntimeSnapshot(plugin)
	caps := map[string]bool{}
	for _, cap := range snap.Capabilities {
		caps[cap] = true
	}
	if !caps["org_tree"] && !caps["user_directory"] {
		extChatError(w, &methodExtChatUnsupported)
		return
	}
	var result wschat.OrgTreeView
	if refresh {
		result, err = d.extChat.FetchOrgTree(r.Context(), plugin, wschat.OrgTreeParams{WorkspaceID: ws, IncludeMembers: true})
	} else {
		result, err = d.extChat.OrgTree(r.Context(), plugin, ws, caps["org_tree"])
	}
	if err != nil {
		extChatError(w, err)
		return
	}
	writeJSON(w, 200, result)
}

// Limits apply independently to each source; no fetched hit is silently lost.
type extChatSearchCursor struct {
	Local      string            `json:"local"`
	LocalDone  bool              `json:"local_done"`
	Remote     map[string]string `json:"remote"`
	RemoteDone map[string]bool   `json:"remote_done"`
}

func (d *Daemon) handleExtChatSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	query := wschat.SearchQuery{PluginID: q.Get("plugin_id"), WorkspaceID: q.Get("workspace_id"), ConversationExtID: q.Get("conv_id"), Domain: q.Get("domain"), Query: q.Get("q"), Cursor: q.Get("cursor")}
	if strings.TrimSpace(query.Query) == "" {
		extChatError(w, extChatInvalid("q is required"))
		return
	}
	if query.Domain != "" && query.Domain != "chat" && query.Domain != "mail" {
		extChatError(w, extChatInvalid("invalid domain"))
		return
	}
	if query.ConversationExtID != "" && query.WorkspaceID == "" {
		extChatError(w, extChatInvalid("workspace_id required with conv_id"))
		return
	}
	limit, err := extChatInt(r, "limit", 25, 100)
	if err != nil {
		extChatError(w, err)
		return
	}
	query.Limit = limit
	remote, err := extChatFlag(r, "remote")
	if err != nil {
		extChatError(w, err)
		return
	}
	plugins := d.extChatAvailable()
	supported := []string{}
	for _, plugin := range plugins {
		if query.PluginID != "" && query.PluginID != plugin.PluginID {
			continue
		}
		for _, cap := range plugin.Capabilities {
			if cap == "search_remote" {
				supported = append(supported, plugin.PluginID)
				break
			}
		}
	}
	cursor := extChatSearchCursor{Remote: map[string]string{}, RemoteDone: map[string]bool{}}
	if remote && query.Cursor != "" {
		if len(query.Cursor) > 64<<10 || json.Unmarshal([]byte(query.Cursor), &cursor) != nil {
			extChatError(w, extChatInvalid("invalid search cursor"))
			return
		}
		if cursor.Remote == nil {
			cursor.Remote = map[string]string{}
		}
		if cursor.RemoteDone == nil {
			cursor.RemoteDone = map[string]bool{}
		}
		query.Cursor = cursor.Local
	}
	page := wschat.SearchPage{Hits: []wschat.SearchHit{}, RemoteSupported: len(supported) > 0}
	if !remote || !cursor.LocalDone {
		page, err = d.extChat.Search(r.Context(), query)
		if err != nil {
			extChatError(w, err)
			return
		}
		page.RemoteSupported = len(supported) > 0
		cursor.Local = page.NextCursor
		cursor.LocalDone = page.NextCursor == ""
	}
	if !remote {
		writeJSON(w, 200, page)
		return
	}
	seen := map[[4]string]bool{}
	for _, hit := range page.Hits {
		seen[[4]string{hit.PluginID, hit.WorkspaceExtID, hit.ConversationExtID, hit.ExtMsgID}] = true
	}
	more := !cursor.LocalDone
	for _, plugin := range supported {
		if cursor.RemoteDone[plugin] {
			continue
		}
		result, err := d.extChat.SearchRemote(r.Context(), plugin, wschat.RemoteSearchParams{WorkspaceID: query.WorkspaceID, ConversationExtID: query.ConversationExtID, Query: query.Query, Domain: query.Domain, Limit: limit, Cursor: cursor.Remote[plugin]})
		if err != nil {
			extChatError(w, err)
			return
		}
		cursor.RemoteDone[plugin] = result.NextCursor == nil || *result.NextCursor == ""
		if !cursor.RemoteDone[plugin] {
			cursor.Remote[plugin] = *result.NextCursor
			more = true
		} else {
			delete(cursor.Remote, plugin)
		}
		for _, hit := range result.Hits {
			if hit.WorkspaceID == "" || hit.ConvID == "" || hit.ExtMsgID == "" {
				continue
			}
			if query.WorkspaceID != "" && query.WorkspaceID != hit.WorkspaceID || query.ConversationExtID != "" && query.ConversationExtID != hit.ConvID {
				continue
			}
			key := [4]string{plugin, hit.WorkspaceID, hit.ConvID, hit.ExtMsgID}
			if seen[key] {
				continue
			}
			seen[key] = true
			removed, err := d.extChat.WorkspaceRemoved(r.Context(), plugin, hit.WorkspaceID)
			if err != nil {
				extChatError(w, err)
				return
			}
			if removed {
				continue
			}
			// A remote-only match may already have a cached projection whose text
			// did not match local FTS. Keep that hit and use the sanitized row.
			cachedMessage, cached, err := d.extChat.Message(r.Context(), plugin, hit.WorkspaceID, hit.ConvID, hit.ExtMsgID)
			if err != nil {
				extChatError(w, err)
				return
			}
			if cached && cachedMessage.DeletedAtMS > 0 {
				continue
			}
			var message wschat.Message
			if cached {
				message = cachedMessage
			} else {
				message = extChatRemoteSearchMessage(plugin, hit)
			}
			page.Hits = append(page.Hits, wschat.SearchHit{Message: message, Snippet: hit.Snippet})
		}
	}
	page.NextCursor = ""
	if more {
		raw, _ := json.Marshal(cursor)
		page.NextCursor = string(raw)
	}
	writeJSON(w, 200, page)
}

// extChatRemoteSearchMessage extends an uncached remote-only hit with
// allowlisted fields from hit.Message. Hit identity, PlainFallback, and
// DeliveryState remain authoritative, and raw MailMeta.BodyHTML is always
// cleared after decoding. Malformed or wrongly typed adapter values are
// ignored without failing the request.
func extChatRemoteSearchMessage(plugin string, hit wschat.RemoteHit) wschat.Message {
	m := wschat.Message{
		RecordIdentity:    wschat.RecordIdentity{PluginID: plugin, WorkspaceExtID: hit.WorkspaceID},
		ConversationExtID: hit.ConvID,
		ExtMsgID:          hit.ExtMsgID,
		TSMS:              hit.TsMs,
		SenderExtID:       hit.SenderExtID,
		PlainFallback:     hit.Snippet,
		DeliveryState:     "committed",
	}
	if len(hit.Message) == 0 {
		return m
	}
	stringField := func(key string) string {
		value, _ := hit.Message[key].(string)
		return value
	}
	m.TextMD = stringField("text_md")
	m.MailSubject = stringField("mail_subject")
	m.ThreadRootID = stringField("thread_root_id")
	m.ReplyToExtMsgID = stringField("reply_to_ext_msg_id")
	m.SenderDisplayName = stringField("sender_display_name")

	decode := func(key string, out any) bool {
		value, ok := hit.Message[key]
		if !ok || value == nil {
			return false
		}
		raw, err := json.Marshal(value)
		if err != nil {
			return false
		}
		return json.Unmarshal(raw, out) == nil
	}

	var meta wschat.MailMeta
	if decode("mail_meta", &meta) {
		meta.BodyHTML = ""
		m.MailMeta = &meta
	}
	if m.MailMeta != nil {
		m.MailMeta.BodyHTML = ""
	}
	var preview wschat.ReplyPreview
	if decode("reply_preview", &preview) {
		m.ReplyPreview = &preview
	}
	var attachments []wschat.Attachment
	if decode("attachments", &attachments) {
		m.Attachments = attachments
	}
	if m.TSMS <= 0 {
		var ts int64
		if decode("ts_ms", &ts) && ts > 0 {
			m.TSMS = ts
		}
	}
	return m
}

var methodExtChatUnsupported = wsext.RPCError{Code: wsext.JSONRPCMethodNotFound, Message: "capability is not supported"}
