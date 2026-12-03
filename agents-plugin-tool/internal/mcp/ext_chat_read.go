package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsext"
)

// extChatMessageCursor separates local SQLite tuple pagination from opaque
// adapter history/fetch continuation state across get_messages calls.
type extChatMessageCursor struct {
	Cache       string `json:"cache,omitempty"`
	History     string `json:"history,omitempty"`
	HistoryDone bool   `json:"history_done,omitempty"`
}

func validExtChatCacheCursor(raw string) bool {
	var values []any
	if err := json.Unmarshal([]byte(raw), &values); err != nil || len(values) != 2 {
		return false
	}
	_, ok0 := values[0].(string)
	_, ok1 := values[1].(string)
	return ok0 && ok1
}

func parseExtChatMessageCursor(raw string) (extChatMessageCursor, error) {
	if raw == "" {
		return extChatMessageCursor{}, nil
	}
	if strings.HasPrefix(raw, "[") {
		if !validExtChatCacheCursor(raw) {
			return extChatMessageCursor{}, errors.New("invalid cursor")
		}
		return extChatMessageCursor{Cache: raw}, nil
	}
	if !strings.HasPrefix(raw, "{") {
		return extChatMessageCursor{}, errors.New("invalid cursor")
	}
	var cur extChatMessageCursor
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cur); err != nil {
		return extChatMessageCursor{}, errors.New("invalid cursor")
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return extChatMessageCursor{}, errors.New("invalid cursor")
	}
	if cur.History != "" && cur.HistoryDone {
		return extChatMessageCursor{}, errors.New("invalid cursor")
	}
	if cur.Cache == "" && cur.History == "" && !cur.HistoryDone {
		return extChatMessageCursor{}, errors.New("invalid cursor")
	}
	if cur.Cache != "" && !validExtChatCacheCursor(cur.Cache) {
		return extChatMessageCursor{}, errors.New("invalid cursor")
	}
	return cur, nil
}

func formatExtChatMessageCursor(cache, history string, historyDone bool) string {
	if cache == "" && history == "" {
		return ""
	}
	if history == "" && !historyDone {
		return cache
	}
	raw, err := json.Marshal(extChatMessageCursor{
		Cache:       cache,
		History:     history,
		HistoryDone: historyDone,
	})
	if err != nil {
		return cache
	}
	return string(raw)
}

func extChatReadLimit(args map[string]any) int {
	n := 50
	switch v := args["limit"].(type) {
	case int:
		n = min(v, 200)
	case float64:
		if v < 200 {
			n = int(v)
		} else {
			n = 200
		}
	}
	return n
}

// A stopped adapter must not be started implicitly by an agent read.
func extChatAdapterReady(svc *wschat.Service, plugin string) bool {
	snap, ok := svc.RuntimeSnapshot(plugin)
	return ok && snap.Enabled && snap.Running
}

func (s *Server) extChatReadAccess(name, plugin string) ([]string, string) {
	if refusal := s.extChatAccessRefusal(name); refusal != "" {
		return nil, refusal
	}
	allowed := s.extChat.ExtChatAccess(s.conversation)
	if plugin != "" {
		if !slices.Contains(allowed, plugin) {
			return nil, name + ": conversation is inaccessible"
		}
		allowed = []string{plugin}
	}
	slices.Sort(allowed)
	return slices.Compact(allowed), ""
}

func (s *Server) handleExtChatRead(ctx context.Context, id json.RawMessage, name string, args map[string]any, svc *wschat.Service) response {
	plugin, _ := args["plugin_id"].(string)
	workspace, _ := args["workspace_id"].(string)
	conversation, _ := args["conv_id"].(string)
	allowed, refusal := s.extChatReadAccess(name, plugin)
	if refusal != "" {
		return toolErrorTextResponse(id, refusal)
	}
	denied := func() response { return toolErrorTextResponse(id, name+": conversation is inaccessible") }
	if conversation != "" {
		ok, err := svc.AuthorizedConversationAllowed(ctx, allowed, plugin, workspace, conversation)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		if !ok {
			return denied()
		}
	}
	result := extChatXMLResult{}
	switch name {
	case extChatListTool:
		kind, _ := args["kind"].(string)
		rows, err := svc.AuthorizedConversations(ctx, wschat.AuthorizedConversationQuery{AllowedPlugins: allowed, PluginID: plugin, WorkspaceID: workspace, Kind: kind})
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		live, refusal := s.extChatReadAccess(name, plugin)
		if refusal != "" {
			return toolErrorTextResponse(id, refusal)
		}
		for _, row := range rows {
			if slices.Contains(live, row.PluginID) {
				result.Conversations = append(result.Conversations, row)
			}
		}
		result.Plugins = s.extChat.ExtChatPlugins(live)
	case extChatGetTool:
		rawCursor, _ := args["cursor"].(string)
		thread, _ := args["thread_root_id"].(string)
		limit := extChatReadLimit(args)
		parsedCursor, err := parseExtChatMessageCursor(rawCursor)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		nextHistory := parsedCursor.History
		historyDone := parsedCursor.HistoryDone
		backfill, _ := args["backfill"].(bool)
		if backfill && !historyDone {
			if !extChatAdapterReady(svc, plugin) {
				return toolErrorTextResponse(id, name+": chat adapter unavailable for backfill (sync_backfill)")
			}
			fetchRes, err := svc.HistoryFetch(ctx, plugin, wsext.HistoryFetchParams{WorkspaceID: workspace, ConversationExtID: conversation, Cursor: parsedCursor.History, Limit: limit, Direction: "older"})
			// Authorization takes precedence over adapter errors after asynchronous work.
			if _, refusal := s.extChatReadAccess(name, plugin); refusal != "" {
				return toolErrorTextResponse(id, refusal)
			}
			if err != nil {
				return toolErrorTextResponse(id, name+": backfill unavailable or unsupported (sync_backfill)")
			}
			if fetchRes.NextCursor != nil && *fetchRes.NextCursor != "" {
				nextHistory = *fetchRes.NextCursor
				historyDone = false
			} else {
				nextHistory = ""
				historyDone = true
			}
		}
		page, err := svc.AuthorizedMessages(ctx, wschat.AuthorizedMessageQuery{AllowedPlugins: allowed, PluginID: plugin, WorkspaceID: workspace, ConversationExtID: conversation, ThreadRootID: thread, Cursor: parsedCursor.Cache, Limit: limit})
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		if !page.Allowed {
			return denied()
		}
		for _, msg := range page.Messages {
			result.Messages = append(result.Messages, wschat.AuthorizedSearchHit{AuthorizedMessage: msg})
		}
		nextCache := page.NextCursor
		if backfill {
			if nextCache == "" && nextHistory != "" {
				if len(page.Messages) > 0 {
					oldest := page.Messages[0]
					if raw, err := json.Marshal([]string{oldest.SortKey, oldest.ExtMsgID}); err == nil {
						nextCache = string(raw)
					}
				} else {
					nextCache = parsedCursor.Cache
				}
			}
			result.NextCursor = formatExtChatMessageCursor(nextCache, nextHistory, historyDone)
		} else if nextCache != "" {
			result.NextCursor = formatExtChatMessageCursor(nextCache, nextHistory, historyDone)
		}
	case extChatSearchTool:
		query, _ := args["query"].(string)
		if remote, _ := args["remote"].(bool); remote {
			var remoteRefusal string
			var err error
			result.Messages, remoteRefusal, err = s.extChatRemoteSearch(ctx, name, svc, allowed, plugin, workspace, conversation, query, extChatReadLimit(args))
			if remoteRefusal != "" {
				return toolErrorTextResponse(id, remoteRefusal)
			}
			if err != nil {
				return toolTextResponse(id, "", err)
			}
		} else {
			page, err := svc.AuthorizedSearch(ctx, wschat.AuthorizedSearchQuery{AllowedPlugins: allowed, PluginID: plugin, WorkspaceID: workspace, ConversationExtID: conversation, Query: query, Limit: extChatReadLimit(args)})
			if err != nil {
				return toolTextResponse(id, "", err)
			}
			result.Messages, result.NextCursor = page.Hits, page.NextCursor
		}
	}
	// Recheck after all asynchronous work, including cached sender resolution.
	live, refusal := s.extChatReadAccess(name, plugin)
	if refusal != "" {
		return toolErrorTextResponse(id, refusal)
	}
	set, err := svc.AuthorizedConversationSet(ctx, live, workspace, conversation)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	if name == extChatGetTool && !set[wschat.AuthorizedConversationKey{PluginID: plugin, WorkspaceID: workspace, ConversationExtID: conversation}] {
		return denied()
	}
	result.Conversations = slices.DeleteFunc(result.Conversations, func(row wschat.Conversation) bool {
		return !set[wschat.AuthorizedConversationKey{PluginID: row.PluginID, WorkspaceID: row.WorkspaceExtID, ConversationExtID: row.ConversationExtID}]
	})
	before := len(result.Messages)
	result.Messages = slices.DeleteFunc(result.Messages, func(hit wschat.AuthorizedSearchHit) bool {
		return !set[wschat.AuthorizedConversationKey{PluginID: hit.PluginID, WorkspaceID: hit.WorkspaceExtID, ConversationExtID: hit.ConversationExtID}]
	})
	if len(result.Messages) != before {
		result.NextCursor = ""
	}
	// A host metadata projection must also remain confined to live grants.
	result.Plugins = slices.DeleteFunc(result.Plugins, func(p wsdashboard.ExtChatPluginInfo) bool { return !slices.Contains(live, p.PluginID) })
	live, refusal = s.extChatReadAccess(name, plugin)
	if refusal != "" {
		return toolErrorTextResponse(id, refusal)
	}
	before = len(result.Messages)
	result.Messages = slices.DeleteFunc(result.Messages, func(hit wschat.AuthorizedSearchHit) bool { return !slices.Contains(live, hit.PluginID) })
	if before != len(result.Messages) {
		result.NextCursor = ""
	}
	result.Conversations = slices.DeleteFunc(result.Conversations, func(row wschat.Conversation) bool { return !slices.Contains(live, row.PluginID) })
	result.Plugins = slices.DeleteFunc(result.Plugins, func(p wsdashboard.ExtChatPluginInfo) bool { return !slices.Contains(live, p.PluginID) })
	return toolTextResponse(id, renderExtChatXML(result), nil)
}

func (s *Server) extChatRemoteSearch(ctx context.Context, name string, svc *wschat.Service, allowed []string, plugin, workspace, conversation, query string, limit int) ([]wschat.AuthorizedSearchHit, string, error) {
	set, err := svc.AuthorizedConversationSet(ctx, allowed, workspace, conversation)
	if err != nil {
		return nil, "", err
	}
	type candidate struct {
		plugin string
		hit    wschat.RemoteHit
	}
	candidates := []candidate{}
	succeeded, failed := false, false
	for index, target := range allowed {
		live, refusal := s.extChatReadAccess(name, plugin)
		if refusal != "" {
			return nil, refusal, nil
		}
		if !slices.Contains(live, target) {
			continue
		}
		// Earlier adapter calls can outlive a later plugin's conversation grant.
		if index > 0 {
			set, err = svc.AuthorizedConversationSet(ctx, live, workspace, conversation)
			if err != nil {
				return nil, "", err
			}
		}
		hasConversation := false
		for key := range set {
			if key.PluginID == target {
				hasConversation = true
				break
			}
		}
		if !hasConversation {
			continue
		}
		if !extChatAdapterReady(svc, target) {
			failed = true
			continue
		}
		page, err := svc.SearchRemote(ctx, target, wschat.RemoteSearchParams{WorkspaceID: workspace, ConversationExtID: conversation, Query: query, Limit: limit})
		if err != nil {
			failed = true
			continue
		}
		succeeded = true
		for _, hit := range page.Hits {
			candidates = append(candidates, candidate{target, hit})
		}
	}
	live, refusal := s.extChatReadAccess(name, plugin)
	if refusal != "" {
		return nil, refusal, nil
	}
	set, err = svc.AuthorizedConversationSet(ctx, live, workspace, conversation)
	if err != nil {
		return nil, "", err
	}
	if !succeeded && failed {
		return nil, name + ": remote search unavailable or unsupported (search_remote)", nil
	}
	result := []wschat.AuthorizedSearchHit{}
	for _, candidate := range candidates {
		hit := candidate.hit
		key := wschat.AuthorizedConversationKey{PluginID: candidate.plugin, WorkspaceID: hit.WorkspaceID, ConversationExtID: hit.ConvID}
		if !set[key] {
			continue
		}
		msg := extChatRemoteMessage(candidate.plugin, hit)
		if msg.SenderDisplayName == "" && msg.SenderExtID != "" {
			names, err := svc.UserDisplayNames(ctx, candidate.plugin, hit.WorkspaceID, []string{msg.SenderExtID})
			if err != nil {
				return nil, "", err
			}
			msg.SenderDisplayName = names[msg.SenderExtID]
		}
		result = append(result, msg)
		if len(result) == limit {
			break
		}
	}
	// Remote cursor and hit counts include private candidates and never leave here.
	return result, "", nil
}

// Copy only supported fields; adapter maps cannot override the hit identity.
func extChatRemoteMessage(plugin string, hit wschat.RemoteHit) wschat.AuthorizedSearchHit {
	m := wschat.Message{RecordIdentity: wschat.RecordIdentity{PluginID: plugin, WorkspaceExtID: hit.WorkspaceID}, ConversationExtID: hit.ConvID, ExtMsgID: hit.ExtMsgID, SenderExtID: hit.SenderExtID, TSMS: hit.TsMs}
	stringField := func(key string) string { value, _ := hit.Message[key].(string); return value }
	m.TextMD, m.MailSubject = stringField("text_md"), stringField("mail_subject")
	m.ThreadRootID, m.ReplyToExtMsgID = stringField("thread_root_id"), stringField("reply_to_ext_msg_id")
	decode := func(key string, out any) {
		if value, ok := hit.Message[key]; ok {
			if raw, err := json.Marshal(value); err == nil {
				_ = json.Unmarshal(raw, out)
			}
		}
	}
	decode("mail_meta", &m.MailMeta)
	decode("reply_preview", &m.ReplyPreview)
	decode("attachments", &m.Attachments)
	if m.TSMS <= 0 {
		decode("ts_ms", &m.TSMS)
	}
	snippet := hit.Snippet
	if snippet == "" {
		snippet = stringField("snippet")
	}
	return wschat.AuthorizedSearchHit{AuthorizedMessage: wschat.AuthorizedMessage{Message: m, SenderDisplayName: stringField("sender_display_name")}, Snippet: snippet}
}
