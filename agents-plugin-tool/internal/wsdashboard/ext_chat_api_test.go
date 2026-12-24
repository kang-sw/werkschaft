package wsdashboard

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsext"
)

type extChatTestRuntime struct {
	mu        sync.Mutex
	snapshots map[string]wsext.PluginSnapshot
	calls     []string
	requests  []map[string]any
	failure   error
	hook      func(string, map[string]any, any) error
}

func (f *extChatTestRuntime) Snapshot(id string) (wsext.PluginSnapshot, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	snap, ok := f.snapshots[id]
	snap.Capabilities = append([]string(nil), snap.Capabilities...)
	return snap, ok
}
func (f *extChatTestRuntime) set(id string, snap wsext.PluginSnapshot) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snapshots[id] = snap
}
func (f *extChatTestRuntime) Call(ctx context.Context, id, method string, params, out any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	raw, _ := json.Marshal(params)
	var p map[string]any
	_ = json.Unmarshal(raw, &p)
	f.mu.Lock()
	f.calls = append(f.calls, method)
	f.requests = append(f.requests, p)
	failure, hook := f.failure, f.hook
	f.mu.Unlock()
	if failure != nil {
		return failure
	}
	if hook != nil {
		return hook(method, p, out)
	}
	var result any
	switch method {
	case wschat.MethodMsgSend:
		result = map[string]any{"ext_msg_id": "sent-" + p["client_msg_id"].(string), "ts_ms": 100, "seq": 1, "client_msg_id": p["client_msg_id"]}
	case wschat.MethodMsgEdit:
		result = map[string]any{"ext_msg_id": p["ext_msg_id"], "edited_ts_ms": 101}
	case wschat.MethodMsgDelete:
		result = map[string]any{"ext_msg_id": p["ext_msg_id"], "deleted_at_ms": 102}
	case wschat.MethodMsgReact:
		result = map[string]any{"ext_msg_id": p["ext_msg_id"], "reactions": []map[string]any{{"emoji": p["emoji"], "count": 1, "reacted_by_self": true}}}
	case wschat.MethodMsgMarkRead:
		result = map[string]any{"last_read_ext_msg_id": p["up_to_ext_msg_id"], "last_read_ts_ms": p["up_to_ts_ms"], "unread_count": 0, "unread_mention_count": 0}
	case wschat.MethodUsersGet:
		users := []map[string]any{}
		for _, id := range p["ext_user_ids"].([]any) {
			users = append(users, map[string]any{"workspace_id": "w", "ext_user_id": id, "display_name": "Hydrated"})
		}
		result = map[string]any{"users": users, "missing_ids": []string{}}
	case wschat.MethodUsersSearch:
		result = map[string]any{"users": []map[string]any{{"workspace_id": "w", "ext_user_id": "remote-user", "display_name": "Remote", "department": "QA"}}, "next_cursor": "user-page-2"}
	case wschat.MethodOrgTree:
		result = map[string]any{"nodes": []map[string]any{{"workspace_id": "w", "org_node_ext_id": "org", "display_name": "Engineering", "member_count": 2}}, "snapshot": true}
	case wschat.MethodConversationMembers:
		result = map[string]any{"members": []map[string]any{{"ext_user_id": "u1", "role": "member", "joined_at_ms": 1}}, "total_count": 1}
	case wschat.MethodConversationOpenDM:
		result = map[string]any{"conversation": map[string]any{"workspace_id": "w", "conv_id": "new-dm", "kind": "dm", "display_name": "Direct"}}
	case wschat.MethodSearchRemote:
		result = map[string]any{"hits": []map[string]any{{"workspace_id": "w", "conv_id": "c", "ext_msg_id": "m1", "ts_ms": 1, "snippet": "duplicate"}, {"workspace_id": "w", "conv_id": "c", "ext_msg_id": "remote-message", "ts_ms": 3, "snippet": "remote searchable"}}, "next_cursor": nil}
	case wsext.MethodHistoryFetch:
		result = map[string]any{"next_cursor": "older-2", "fetched": 2}
	default:
		result = map[string]any{"ok": true}
	}
	if out == nil {
		return nil
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}
func (f *extChatTestRuntime) SyncNow(ctx context.Context, id, conv string, ws ...string) error {
	return f.Call(ctx, id, wsext.MethodSyncNow, wsext.SyncNowParams{WorkspaceID: ws[0], ConversationExtID: conv}, nil)
}
func (f *extChatTestRuntime) HistoryFetch(ctx context.Context, id string, p wsext.HistoryFetchParams) (wsext.HistoryFetchResult, error) {
	var out wsext.HistoryFetchResult
	err := f.Call(ctx, id, wsext.MethodHistoryFetch, p, &out)
	return out, err
}
func (f *extChatTestRuntime) BlobFetch(ctx context.Context, id, ref, purpose string) (wsext.BlobFetchResult, error) {
	return wsext.BlobFetchResult{}, wsext.ErrBlobNotFound
}
func extChatAPIFixture(t *testing.T) (*Daemon, *http.ServeMux, *extChatTestRuntime) {
	t.Helper()
	cache, err := wsext.OpenCache(t.TempDir(), wsext.CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := cache.Close(); err != nil {
			t.Error(err)
		}
	})
	blobs, err := wsext.NewBlobStore(cache.Dir(), wsext.BlobStoreOptions{Cache: cache})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(blobs.Close)
	d := &Daemon{extCache: cache, extBlobs: blobs, extEphemeral: wsext.NewEphemeralBus(nil)}
	runtime := &extChatTestRuntime{snapshots: map[string]wsext.PluginSnapshot{}}
	snap := wsext.PluginSnapshot{PluginID: "chat-test", Enabled: true, Running: true, Status: "ready", AuthState: "ready", Capabilities: wschat.CapabilityNames(), Limits: wsext.AdapterLimits{MaxTextBytes: 8192, MaxAttachmentsPerMsg: 2, MaxAttachmentBytes: 8, SupportedReactions: []string{":ok:"}}}
	runtime.set("chat-test", snap)
	d.rememberExtChatPlugin("chat-test", "Chat Test")
	if err := wschat.Register(context.Background(), cache, nil, nil, d.extChatEvents.publish); err != nil {
		t.Fatal(err)
	}
	d.extChat = wschat.NewService(cache, runtime, blobs, wschat.Options{Publish: d.extChatEvents.publish})
	extChatSeed(t, d, "chat-test",
		wsext.CacheUpsertRecord{Type: "chat.workspace", Key: map[string]any{"workspace_id": "w"}, Data: map[string]any{"display_name": "Workspace"}},
		wsext.CacheUpsertRecord{Type: "chat.conversation", Key: map[string]any{"workspace_id": "w", "conv_id": "c"}, Data: map[string]any{"kind": "channel_public", "display_name": "Channel", "unread_count": 3, "unread_mention_count": 1}},
		wsext.CacheUpsertRecord{Type: "chat.conversation", Key: map[string]any{"workspace_id": "w", "conv_id": "inbox"}, Data: map[string]any{"kind": "mail_folder", "display_name": "Inbox", "folder_role": "inbox", "unread_count": 7, "unread_mention_count": 2}},
		wsext.CacheUpsertRecord{Type: "chat.conversation", Key: map[string]any{"workspace_id": "w", "conv_id": "sent"}, Data: map[string]any{"kind": "mail_folder", "display_name": "Sent", "folder_role": "sent"}},
		wsext.CacheUpsertRecord{Type: "chat.message", Key: map[string]any{"workspace_id": "w", "conv_id": "c", "ext_msg_id": "m1"}, Data: map[string]any{"ts_ms": 1, "text_md": "searchable hello"}},
		wsext.CacheUpsertRecord{Type: "chat.message", Key: map[string]any{"workspace_id": "w", "conv_id": "c", "ext_msg_id": "reply"}, Data: map[string]any{"ts_ms": 2, "text_md": "thread reply", "thread_root_id": "m1"}},
		wsext.CacheUpsertRecord{Type: "chat.user", Key: map[string]any{"workspace_id": "w", "ext_user_id": "u1"}, Data: map[string]any{"display_name": "Alice", "department": "Engineering"}},
		wsext.CacheUpsertRecord{Type: "chat.user", Key: map[string]any{"workspace_id": "w", "ext_user_id": "u2"}, Data: map[string]any{"display_name": "Bob", "department": "Engineering"}},
	)
	mux := http.NewServeMux()
	d.registerExtChatRoutes(mux)
	return d, mux, runtime
}
func extChatSeed(t *testing.T, d *Daemon, plugin string, records ...wsext.CacheUpsertRecord) {
	t.Helper()
	result, err := d.extCache.Upsert(context.Background(), plugin, wsext.CacheUpsertParams{Mode: wsext.CacheUpsertModeDelta, Records: records})
	if err != nil || len(result.Rejected) > 0 {
		t.Fatalf("seed=%+v err=%v", result, err)
	}
}
func extChatAPIRequest(mux http.Handler, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:12345"
	r.Header.Set("Origin", "http://127.0.0.1")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}
func extChatWant(t *testing.T, w *httptest.ResponseRecorder, status int) map[string]json.RawMessage {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status=%d want=%d body=%s", w.Code, status, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal(w.Header())
	}
	var body map[string]json.RawMessage
	if status != 204 {
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
	}
	return body
}

const extChatRoom = "/api/ext/chat/plugins/chat-test/conversations/c"

func TestExtChatAPIGatesEveryRoute(t *testing.T) {
	_, mux, runtime := extChatAPIFixture(t)
	writes := []struct{ method, path string }{
		{"POST", "/api/ext/chat/drawers"}, {"PATCH", "/api/ext/chat/drawers/x"}, {"DELETE", "/api/ext/chat/drawers/x"},
		{"POST", "/api/ext/chat/plugins/chat-test/conversations/open-dm"}, {"PATCH", extChatRoom + "/prefs"},
		{"POST", extChatRoom + "/messages"}, {"PATCH", extChatRoom + "/messages/m1"}, {"DELETE", extChatRoom + "/messages/m1?workspace_id=w"},
		{"POST", extChatRoom + "/messages/m1/reactions"}, {"POST", extChatRoom + "/mark-read"},
		{"POST", "/api/ext/chat/plugins/chat-test/sync-now"}, {"POST", extChatRoom + "/backfill"},
		{"PATCH", "/api/ext/chat/proposals/p"}, {"POST", "/api/ext/chat/proposals/p/approve"}, {"POST", "/api/ext/chat/proposals/p/dismiss"},
	}
	for _, route := range writes {
		t.Run(route.method+route.path, func(t *testing.T) {
			for _, gate := range []struct {
				host, remote, origin, site string
				want                       int
			}{
				{"127.0.0.1", "127.0.0.1:42", "", "", 403},
				{"127.0.0.1", "127.0.0.1:42", "https://evil.invalid", "", 403},
				{"127.0.0.1", "127.0.0.1:42", "null", "cross-site", 403},
				{"127.0.0.1", "127.0.0.1:42", "http://127.0.0.1:9876", "", 403},
				{"192.168.1.2", "127.0.0.1:42", "http://192.168.1.2", "", 404},
				{"127.0.0.1", "192.168.1.2:42", "http://127.0.0.1", "", 404},
			} {
				r := httptest.NewRequest(route.method, "http://"+gate.host+route.path, strings.NewReader("{}"))
				r.RemoteAddr = gate.remote
				r.Header.Set("Origin", gate.origin)
				r.Header.Set("Sec-Fetch-Site", gate.site)
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, r)
				if w.Code != gate.want || w.Header().Get("Cache-Control") != "private, no-store" {
					t.Fatalf("gate %+v: %d %s", gate, w.Code, w.Body.String())
				}
			}
		})
	}
	reads := []string{"/api/ext/chat/drawers", "/api/ext/chat/plugins/chat-test/workspaces", "/api/ext/chat/plugins/chat-test/conversations", extChatRoom + "/messages", extChatRoom + "/members", "/api/ext/chat/plugins/chat-test/users", "/api/ext/chat/plugins/chat-test/org-tree", "/api/ext/chat/search", "/api/ext/chat/proposals", "/api/ext/chat/events", "/api/ext/chat/plugins/chat-test/blobs/resolve"}
	for _, path := range reads {
		r := httptest.NewRequest("GET", "http://127.0.0.1"+path, nil)
		r.RemoteAddr = "10.0.0.1:23"
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 404 || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	if len(runtime.calls) != 0 {
		t.Fatal("refused request called runtime")
	}
}
func TestExtChatAPIErrorMapping(t *testing.T) {
	for _, tt := range []struct {
		code   string
		status int
	}{
		{"AUTH_EXPIRED", 401}, {"PERMISSION_DENIED", 403}, {"CONVERSATION_NOT_FOUND", 404}, {"MESSAGE_TOO_LONG", 413}, {"ATTACHMENT_TOO_LARGE", 413}, {"RATE_LIMITED", 429}, {"NETWORK_TRANSIENT", 503},
	} {
		t.Run(tt.code, func(t *testing.T) {
			d, mux, runtime := extChatAPIFixture(t)
			ext := wsext.ExtError{Code: tt.code, Message: "adapter failure", RetryAfterMs: 1001, MaxTextBytes: 50, MaxAttachmentBytes: 80}
			rpc, err := wsext.NewExtRPCError(ext)
			if err != nil {
				t.Fatal(err)
			}
			runtime.failure = fmt.Errorf("wrapped: %w", rpc)
			body := extChatWant(t, extChatAPIRequest(mux, "POST", extChatRoom+"/messages", `{"workspace_id":"w","text_md":"hello"}`), tt.status)
			if string(body["error"]) != fmt.Sprintf("%q", tt.code) || string(body["retry_after_ms"]) != "1001" || string(body["max_text_bytes"]) != "50" || len(body["client_msg_id"]) == 0 {
				t.Fatal(body)
			}
			failed, err := d.extChat.Messages(context.Background(), wschat.MessageQuery{PluginID: "chat-test", WorkspaceID: "w", ConversationExtID: "c"})
			if err != nil || len(failed.Messages) != 2 || failed.Messages[1].DeliveryState != "failed" {
				t.Fatalf("failed %+v %v", failed, err)
			}
		})
	}
	for _, tt := range []struct {
		err  error
		want int
	}{
		{&wsext.RPCError{Code: -32602, Message: "bad"}, 400}, {&wsext.RPCError{Code: -32601, Message: "missing"}, 501}, {wsext.ErrPluginDisabled, 503}, {wsext.ErrTransportClosed, 503}, {sql.ErrNoRows, 404}, {errors.New("internal detail must stay private"), 503},
	} {
		w := httptest.NewRecorder()
		extChatError(w, tt.err)
		if w.Code != tt.want {
			t.Fatalf("%v: %d", tt.err, w.Code)
		}
	}
	w := httptest.NewRecorder()
	extChatError(w, &wsext.ExtError{Code: "RATE_LIMITED", RetryAfterMs: 1001})
	if w.Header().Get("Retry-After") != "2" {
		t.Fatal(w.Header())
	}
}
func TestExtChatAPIDrawersAndRuntimeMetadata(t *testing.T) {
	d, mux, runtime := extChatAPIFixture(t)
	var chat, mail wschat.DrawerView
	for _, domain := range []string{"chat", "mail"} {
		body := extChatWant(t, extChatAPIRequest(mux, "POST", "/api/ext/chat/drawers", fmt.Sprintf(`{"plugin_id":"chat-test","domain":%q,"label":"Custom","accent":"teal"}`, domain)), 201)
		var view wschat.DrawerView
		if err := json.Unmarshal(body["drawer"], &view); err != nil {
			t.Fatal(err)
		}
		if domain == "chat" {
			chat = view
		} else {
			mail = view
		}
	}
	if chat.UnreadCount != 3 || chat.UnreadMentionCount != 1 || mail.UnreadCount != 7 || mail.UnreadMentionCount != 2 {
		t.Fatalf("chat=%+v mail=%+v", chat, mail)
	}
	body := extChatWant(t, extChatAPIRequest(mux, "PATCH", "/api/ext/chat/drawers/"+chat.DrawerID, `{"label":"Renamed","hidden":true,"sort_order":3}`), 200)
	if !bytes.Contains(body["drawer"], []byte(`"label":"Renamed"`)) {
		t.Fatal(body)
	}
	snap, _ := runtime.Snapshot("chat-test")
	snap.Capabilities = []string{"chat", "send"}
	runtime.set("chat-test", snap)
	extChatWant(t, extChatAPIRequest(mux, "POST", "/api/ext/chat/drawers", `{"plugin_id":"chat-test","domain":"mail","label":"No"}`), 400)
	snap.Running = false
	runtime.set("chat-test", snap)
	extChatWant(t, extChatAPIRequest(mux, "POST", "/api/ext/chat/drawers", `{"plugin_id":"chat-test","domain":"mail","label":"Unknown"}`), 201)
	d.rememberExtChatPlugin("never-started", "Never Started")
	d.rememberExtChatPlugin("disabled", "Disabled")
	disabled := snap
	disabled.Enabled = false
	disabled.Running = true
	runtime.set("disabled", disabled)
	body = extChatWant(t, extChatAPIRequest(mux, "GET", "/api/ext/chat/drawers", ""), 200)
	var plugins []extChatAvailablePlugin
	_ = json.Unmarshal(body["available_plugins"], &plugins)
	if len(plugins) != 3 {
		t.Fatalf("%s", body["available_plugins"])
	}
	for _, plugin := range plugins {
		if plugin.CapabilitiesKnown || len(plugin.Domains) != 0 || len(plugin.Capabilities) != 0 || plugin.Limits.MaxTextBytes != 0 {
			t.Fatalf("%+v", plugin)
		}
	}
	d.rememberExtChatPlugin("never-started", "Upgraded Name")
	d.forgetExtChatPlugin("disabled")
	if plugins := d.extChatAvailable(); len(plugins) != 2 || plugins[1].Name != "Upgraded Name" {
		t.Fatal(plugins)
	}
	extChatSeed(t, d, "chat-test", wsext.CacheUpsertRecord{Type: "chat.workspace", Key: map[string]any{"workspace_id": "w"}, Tombstone: true})
	body = extChatWant(t, extChatAPIRequest(mux, "POST", "/api/ext/chat/drawers", `{"plugin_id":"chat-test","domain":"chat","workspace_ext_id":"w","label":"Removed"}`), 201)
	if !bytes.Contains(body["drawer"], []byte(`"workspace_removed":true`)) {
		t.Fatal(body)
	}
	body = extChatWant(t, extChatAPIRequest(mux, "POST", "/api/ext/chat/drawers", `{"plugin_id":"chat-test","domain":"chat","workspace_ext_id":"absent","label":"Absent"}`), 201)
	if !bytes.Contains(body["drawer"], []byte(`"workspace_removed":false`)) {
		t.Fatal(body)
	}
	extChatWant(t, extChatAPIRequest(mux, "DELETE", "/api/ext/chat/drawers/"+mail.DrawerID, ""), 204)
	if _, ok, err := d.extChat.Message(context.Background(), "chat-test", "w", "c", "m1"); err != nil || ok {
		t.Fatalf("removed workspace should hide message: %t %v", ok, err)
	}
}
func TestExtChatAPIQueriesMutationsAndDirectory(t *testing.T) {
	_, mux, runtime := extChatAPIFixture(t)
	for _, path := range []string{"/api/ext/chat/plugins/chat-test/workspaces", "/api/ext/chat/plugins/chat-test/conversations?workspace_id=w", extChatRoom + "/messages?workspace_id=w", extChatRoom + "/members?workspace_id=w"} {
		extChatWant(t, extChatAPIRequest(mux, "GET", path, ""), 200)
	}
	page := extChatWant(t, extChatAPIRequest(mux, "GET", extChatRoom+"/messages?workspace_id=w&thread_root_id=m1", ""), 200)
	var messages []wschat.Message
	_ = json.Unmarshal(page["messages"], &messages)
	if len(messages) != 2 {
		t.Fatalf("%s", page["messages"])
	}
	extChatWant(t, extChatAPIRequest(mux, "PATCH", extChatRoom+"/prefs", `{"workspace_id":"w","agent_read_opt_in":true,"allow_approval_mode":true,"pinned_local":true}`), 200)
	extChatWant(t, extChatAPIRequest(mux, "POST", "/api/ext/chat/plugins/chat-test/conversations/open-dm", `{"workspace_id":"w","ext_user_ids":["u1"]}`), 200)
	extChatWant(t, extChatAPIRequest(mux, "POST", "/api/ext/chat/plugins/chat-test/sync-now", `{"workspace_id":"w","conversation_ext_id":"c"}`), 200)
	extChatWant(t, extChatAPIRequest(mux, "POST", extChatRoom+"/backfill", `{"workspace_id":"w","limit":50,"direction":"older"}`), 200)
	extChatWant(t, extChatAPIRequest(mux, "PATCH", extChatRoom+"/messages/m1", `{"workspace_id":"w","text_md":"edited searchable"}`), 200)
	extChatWant(t, extChatAPIRequest(mux, "POST", extChatRoom+"/messages/m1/reactions", `{"workspace_id":"w","emoji":":ok:","action":"toggle"}`), 200)
	extChatWant(t, extChatAPIRequest(mux, "POST", extChatRoom+"/mark-read", `{"workspace_id":"w","up_to_ext_msg_id":"m1"}`), 200)
	extChatWant(t, extChatAPIRequest(mux, "GET", "/api/ext/chat/plugins/chat-test/users?workspace_id=w&ids=missing", ""), 200)
	body := extChatWant(t, extChatAPIRequest(mux, "GET", "/api/ext/chat/plugins/chat-test/users?workspace_id=w&remote=true&q=Remote", ""), 200)
	if string(body["next_cursor"]) != `"user-page-2"` {
		t.Fatal(body)
	}
	body = extChatWant(t, extChatAPIRequest(mux, "GET", "/api/ext/chat/plugins/chat-test/users?workspace_id=w&limit=1", ""), 200)
	var cursor string
	_ = json.Unmarshal(body["next_cursor"], &cursor)
	if cursor == "" {
		t.Fatal("missing local user cursor")
	}
	extChatWant(t, extChatAPIRequest(mux, "GET", "/api/ext/chat/plugins/chat-test/users?workspace_id=w&limit=1&cursor="+url.QueryEscape(cursor), ""), 200)
	body = extChatWant(t, extChatAPIRequest(mux, "GET", "/api/ext/chat/plugins/chat-test/org-tree?workspace_id=w&refresh=true", ""), 200)
	if string(body["fallback_mode"]) != `"native"` {
		t.Fatal(body)
	}
	snap, _ := runtime.Snapshot("chat-test")
	snap.Capabilities = []string{"chat", "send", "user_directory", "search_remote"}
	runtime.set("chat-test", snap)
	body = extChatWant(t, extChatAPIRequest(mux, "GET", "/api/ext/chat/plugins/chat-test/org-tree?workspace_id=w", ""), 200)
	if string(body["fallback_mode"]) != `"department_group"` {
		t.Fatal(body)
	}
	body = extChatWant(t, extChatAPIRequest(mux, "GET", "/api/ext/chat/search?q=searchable&plugin_id=chat-test&remote=true", ""), 200)
	var hits []wschat.SearchHit
	_ = json.Unmarshal(body["hits"], &hits)
	if len(hits) != 2 || string(body["remote_supported"]) != "true" {
		t.Fatalf("%s", body["hits"])
	}
	snap.Capabilities = wschat.CapabilityNames()
	runtime.set("chat-test", snap)
	extChatWant(t, extChatAPIRequest(mux, "DELETE", extChatRoom+"/messages/m1?workspace_id=w", ""), 200)
	body = extChatWant(t, extChatAPIRequest(mux, "GET", "/api/ext/chat/search?q=edited", ""), 200)
	if string(body["hits"]) != "[]" {
		t.Fatal(body)
	}
	for _, tt := range []struct{ method, path, body string }{
		{"GET", extChatRoom + "/messages", ""}, {"GET", extChatRoom + "/messages?workspace_id=w&before_sort_key=a&after_sort_key=b", ""},
		{"GET", "/api/ext/chat/plugins/chat-test/conversations?workspace_id=w&kind=bogus", ""},
		{"GET", "/api/ext/chat/plugins/chat-test/users?workspace_id=w&cursor=bad", ""},
		{"GET", "/api/ext/chat/search?q=x&domain=bogus", ""},
		{"POST", "/api/ext/chat/plugins/chat-test/sync-now", `{"conversation_ext_id":"c"}`},
		{"POST", extChatRoom + "/backfill", `{"workspace_id":"w","direction":"sideways"}`},
		{"POST", extChatRoom + "/messages/m1/reactions", `{"workspace_id":"w","emoji":":unsupported:","action":"add"}`},
		{"POST", extChatRoom + "/messages", `{"workspace_id":"w","text_md":"hello","config_secrets":{}}`},
	} {
		extChatWant(t, extChatAPIRequest(mux, tt.method, tt.path, tt.body), 400)
	}
}
func extChatMultipart(t *testing.T, mux http.Handler, payload string, files ...string) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("payload", payload); err != nil {
		t.Fatal(err)
	}
	for _, data := range files {
		part, err := writer.CreateFormFile("files", "../../ignored-name.txt")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(part, data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "http://127.0.0.1"+extChatRoom+"/messages", &body)
	r.RemoteAddr = "127.0.0.1:42"
	r.Header.Set("Origin", "http://127.0.0.1")
	r.Header.Set("Content-Type", writer.FormDataContentType())
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}
func TestExtChatAPISendUploadsAndMailTarget(t *testing.T) {
	d, mux, runtime := extChatAPIFixture(t)
	body := extChatWant(t, extChatMultipart(t, mux, `{"workspace_id":"w","client_msg_id":"upload"}`, "one", "two"), 200)
	var message wschat.Message
	_ = json.Unmarshal(body["message"], &message)
	if len(message.Attachments) != 2 || message.ClientMsgID != "upload" {
		t.Fatalf("%+v", message)
	}
	for _, a := range message.Attachments {
		if a.Filename != "ignored-name.txt" || a.SizeBytes != 3 {
			t.Fatal(a)
		}
		if !strings.HasPrefix(a.ExtRef, "blob:") {
			t.Fatal(a)
		}
	}
	runtime.mu.Lock()
	sent := runtime.requests[len(runtime.requests)-1]
	runtime.mu.Unlock()
	for _, raw := range sent["attachments"].([]any) {
		a := raw.(map[string]any)
		want := filepath.Join(d.extCache.Dir(), "ext-blobs", "chat-test", a["blob_id"].(string))
		if a["path"] != want {
			t.Fatalf("path=%v want=%v", a["path"], want)
		}
	}
	// Adapter limits reject before staging, so no new Type 5 metadata is committed.
	var before int
	_ = d.extCache.WithReadTx(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT count(*) FROM ext_blobs").Scan(&before)
	})
	extChatWant(t, extChatMultipart(t, mux, `{"workspace_id":"w","text_md":"x"}`, "123456789"), 400)
	extChatWant(t, extChatMultipart(t, mux, `{"workspace_id":"w","text_md":"x"}`, "1", "2", "3"), 400)
	extChatWant(t, extChatMultipart(t, mux, `{"workspace_id":"w","text_md":"x","thread_broadcast":true}`, "1"), 400)
	var after int
	_ = d.extCache.WithReadTx(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT count(*) FROM ext_blobs").Scan(&after)
	})
	if before != after {
		t.Fatalf("invalid upload wrote metadata %d -> %d", before, after)
	}
	extChatWant(t, extChatAPIRequest(mux, "POST", extChatRoom+"/messages", `{"workspace_id":"w","text_md":"unsafe","attachments":[{"blob_id":"blob_00000000000000000000000000000000","path":"/etc/passwd"}]}`), 400)
	foreign, err := d.extBlobs.StageDirect(context.Background(), "another-plugin", "", "text/plain", "secret", wsext.BlobPurposeFull, []byte("private"))
	if err != nil {
		t.Fatal(err)
	}
	extChatWant(t, extChatAPIRequest(mux, "POST", extChatRoom+"/messages", fmt.Sprintf(`{"workspace_id":"w","attachments":[{"blob_id":%q}]}`, foreign.BlobID)), 404)
	body = extChatWant(t, extChatAPIRequest(mux, "POST", extChatRoom+"/messages", `{"workspace_id":"w","text_md":"mail","mail_meta":{"subject":"subject","to":["a@example.invalid"]}}`), 200)
	_ = json.Unmarshal(body["message"], &message)
	if message.ConversationExtID != "sent" {
		t.Fatalf("mail target=%s", message.ConversationExtID)
	}
	extChatSeed(t, d, "chat-test", wsext.CacheUpsertRecord{Type: "chat.conversation", Key: map[string]any{"workspace_id": "w", "conv_id": "sent"}, Data: map[string]any{"is_archived": true}})
	body = extChatWant(t, extChatAPIRequest(mux, "POST", extChatRoom+"/messages", `{"workspace_id":"w","text_md":"fallback mail","mail_meta":{"subject":"","to":["a@example.invalid"]}}`), 200)
	_ = json.Unmarshal(body["message"], &message)
	if message.ConversationExtID != "c" {
		t.Fatalf("fallback target=%s", message.ConversationExtID)
	}
}
func TestExtChatAPIProposalLifecycle(t *testing.T) {
	d, mux, runtime := extChatAPIFixture(t)
	create := func(kind, mode, payload string) wschat.Proposal {
		t.Helper()
		p, err := d.extChat.CreateProposal(context.Background(), wschat.CreateProposalInput{PluginID: "chat-test", WorkspaceID: "w", ConversationExtID: "c", Kind: kind, Mode: mode, Payload: json.RawMessage(payload)})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	draft := create("message", "draft", `{"text_md":"draft"}`)
	extChatWant(t, extChatAPIRequest(mux, "GET", "/api/ext/chat/proposals?plugin_id=chat-test&workspace_id=w&conv_id=c&status=draft_saved", ""), 200)
	extChatWant(t, extChatAPIRequest(mux, "PATCH", "/api/ext/chat/proposals/"+draft.ProposalID, `{"payload":{"text_md":"owner edit"}}`), 200)
	extChatWant(t, extChatAPIRequest(mux, "POST", "/api/ext/chat/proposals/"+draft.ProposalID+"/approve", ""), 200)
	calls := len(runtime.calls)
	body := extChatWant(t, extChatAPIRequest(mux, "POST", "/api/ext/chat/proposals/"+draft.ProposalID+"/approve", ""), 200)
	if len(runtime.calls) != calls || !bytes.Contains(body["proposal"], []byte(`"status":"sent"`)) {
		t.Fatal(body)
	}
	extChatWant(t, extChatAPIRequest(mux, "POST", "/api/ext/chat/proposals/"+draft.ProposalID+"/dismiss", ""), 400)
	extChatWant(t, extChatAPIRequest(mux, "PATCH", extChatRoom+"/prefs", `{"workspace_id":"w","allow_approval_mode":true}`), 200)
	reaction := create("reaction", "approval", `{"ext_msg_id":"m1","emoji":":ok:","action":"add"}`)
	extChatWant(t, extChatAPIRequest(mux, "POST", "/api/ext/chat/proposals/"+reaction.ProposalID+"/approve", ""), 200)
	dismissed := create("message", "approval", `{"text_md":"dismiss"}`)
	body = extChatWant(t, extChatAPIRequest(mux, "POST", "/api/ext/chat/proposals/"+dismissed.ProposalID+"/dismiss", ""), 200)
	if !bytes.Contains(body["proposal"], []byte(`"status":"dismissed"`)) {
		t.Fatal(body)
	}
	failed := create("message", "draft", `{"text_md":"failure"}`)
	runtime.failure = &wsext.ExtError{Code: "NETWORK_TRANSIENT"}
	extChatWant(t, extChatAPIRequest(mux, "POST", "/api/ext/chat/proposals/"+failed.ProposalID+"/approve", ""), 503)
	p, err := d.extChat.Proposal(context.Background(), failed.ProposalID)
	if err != nil || p.Status != "failed" {
		t.Fatalf("%+v %v", p, err)
	}
}

func TestExtChatAPIInstallUninstallNameIndex(t *testing.T) {
	// This existing marketplace fixture is installed disabled. No adapter process
	// is started; runtime/capabilities stay unknown until the user's enable action.
	archive := makePhase3MarketplaceZip(t)
	source := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(archive)
	}))
	defer source.Close()
	d, base, cookie := startExtensionTestDaemon(t, false, "")
	d.extFetch.http = &companionFetcher{refuse: func(netip.Addr) bool { return false }, tls: source.Client().Transport.(*http.Transport).TLSClientConfig}
	sourceURL := source.URL + "/market.zip"
	writeGlobalExtensionSources(t, d.companionOptions(), sourceURL)
	resp, raw := doAuthJSON(t, "POST", base+"/api/extensions/sources/install", base, cookie, map[string]any{"source": sourceURL, "ids": []string{"hook-ext"}, "trust_consent": true})
	if resp.StatusCode != 200 {
		t.Fatalf("install %d %s", resp.StatusCode, raw)
	}
	resp, raw = doAuthJSON(t, "GET", base+"/api/ext/chat/drawers", "", cookie, nil)
	var listed struct {
		Plugins []extChatAvailablePlugin `json:"available_plugins"`
	}
	if resp.StatusCode != 200 || json.Unmarshal(raw, &listed) != nil || len(listed.Plugins) != 1 || listed.Plugins[0].Name != "Hook Extension" || listed.Plugins[0].CapabilitiesKnown {
		t.Fatalf("installed metadata: %d %s", resp.StatusCode, raw)
	}
	resp, raw = doAuthJSON(t, "POST", base+"/api/extensions/hook-ext/uninstall", base, cookie, map[string]any{})
	if resp.StatusCode != 200 {
		t.Fatalf("uninstall %d %s", resp.StatusCode, raw)
	}
	resp, raw = doAuthJSON(t, "GET", base+"/api/ext/chat/drawers", "", cookie, nil)
	if resp.StatusCode != 200 || json.Unmarshal(raw, &listed) != nil || len(listed.Plugins) != 0 {
		t.Fatalf("removed metadata: %d %s", resp.StatusCode, raw)
	}
}

func TestExtChatAPIRemoteSearchKeepsCachedRemoteOnlyMatch(t *testing.T) {
	_, mux, runtime := extChatAPIFixture(t)
	runtime.hook = func(method string, _ map[string]any, out any) error {
		if method != wschat.MethodSearchRemote {
			return fmt.Errorf("unexpected method %s", method)
		}
		raw := []byte(`{"hits":[{"workspace_id":"w","conv_id":"c","ext_msg_id":"m1","ts_ms":1,"snippet":"server-only index match"}]}`)
		return json.Unmarshal(raw, out)
	}
	body := extChatWant(t, extChatAPIRequest(mux, "GET", "/api/ext/chat/search?q=server-only&plugin_id=chat-test&remote=true", ""), 200)
	var hits []wschat.SearchHit
	if err := json.Unmarshal(body["hits"], &hits); err != nil || len(hits) != 1 || hits[0].ExtMsgID != "m1" || hits[0].TextMD != "searchable hello" {
		t.Fatalf("%s %v", body["hits"], err)
	}
}

func TestExtChatAPIRemoteSearchProjectsAllowlistedFieldsAndStripsBodyHTML(t *testing.T) {
	_, mux, runtime := extChatAPIFixture(t)
	runtime.hook = func(method string, _ map[string]any, out any) error {
		if method != wschat.MethodSearchRemote {
			return fmt.Errorf("unexpected method %s", method)
		}
		raw := []byte(`{"hits":[
			{
				"workspace_id":"w","conv_id":"c","ext_msg_id":"r-rich","ts_ms":777,"sender_ext_id":"u-real","snippet":"snippet-rich",
				"message":{
					"plugin_id":"evil-plugin","workspace_id":"evil-ws","workspace_ext_id":"evil-ws","conv_id":"evil-conv","conversation_ext_id":"evil-conv","ext_msg_id":"evil-msg","sender_ext_id":"evil-sender","ts_ms":999999,
					"plain_fallback":"evil-plain","delivery_state":"failed","raw_meta_json":"{\"secret\":1}","deleted_at_ms":12345,"body_html_sanitized":"<p>fake</p>","archived":true,
					"text_md":"projected markdown","mail_subject":"Projected Subject","thread_root_id":"tr-1","reply_to_ext_msg_id":"parent-1","sender_display_name":"Alice Remote",
					"mail_meta":{"subject":"Meta Subject","to":["alice@example.invalid"],"cc":["carol@example.invalid"],"bcc":["bcc@example.invalid"],"in_reply_to":"in-1","is_starred":true,"is_unread":true,"references":["ref-1"],"reply_thread_id":"rt-1","body_html":"<script>alert('raw-html-secret')</script>"},
					"reply_preview":{"sender_name":"Bob","snippet":"prev"},
					"attachments":[{"ext_ref":"att-1","filename":"a.pdf","mime":"application/pdf","size_bytes":42}]
				}
			},
			{
				"workspace_id":"w","conv_id":"c","ext_msg_id":"r-fallback-ts","ts_ms":0,"sender_ext_id":"u-two","snippet":"snippet-ts",
				"message":{"ts_ms":4567,"mail_meta":null,"sender_display_name":"Two"}
			},
			{
				"workspace_id":"w","conv_id":"c","ext_msg_id":"r-malformed","ts_ms":888,"sender_ext_id":"u-bad","snippet":"snippet-bad",
				"message":{
					"text_md":123,
					"mail_meta":{"body_html":"<img onerror=malformed-secret>","to":42},
					"reply_preview":"not-an-object",
					"attachments":[{"external_link":999}],
					"ts_ms":"not-a-number"
				}
			},
			{
				"workspace_id":"w","conv_id":"c","ext_msg_id":"m1","ts_ms":1,"sender_ext_id":"u-override","snippet":"cached-hit",
				"message":{"text_md":"must-not-override-cached","mail_meta":{"subject":"override","body_html":"<p>cached-secret</p>"}}
			}
		]}`)
		return json.Unmarshal(raw, out)
	}
	w := extChatAPIRequest(mux, "GET", "/api/ext/chat/search?q=proj&plugin_id=chat-test&remote=true", "")
	body := extChatWant(t, w, 200)
	rawBytes := w.Body.String()
	for _, forbidden := range []string{"raw-html-secret", "malformed-secret", "cached-secret", `"body_html"`} {
		if strings.Contains(rawBytes, forbidden) {
			t.Fatalf("response leaked %q: %s", forbidden, rawBytes)
		}
	}

	var hits []wschat.SearchHit
	if err := json.Unmarshal(body["hits"], &hits); err != nil {
		t.Fatal(err)
	}
	byID := map[string]wschat.SearchHit{}
	for _, h := range hits {
		byID[h.ExtMsgID] = h
	}
	if len(byID) != 4 {
		t.Fatalf("hits=%s, want 4", body["hits"])
	}

	rich := byID["r-rich"]
	if rich.PluginID != "chat-test" || rich.WorkspaceExtID != "w" || rich.ConversationExtID != "c" || rich.ExtMsgID != "r-rich" || rich.SenderExtID != "u-real" || rich.TSMS != 777 {
		t.Fatalf("identity overridden: %+v", rich.Message)
	}
	if rich.PlainFallback != "snippet-rich" || rich.DeliveryState != "committed" {
		t.Fatalf("PlainFallback/DeliveryState clobbered: %+v", rich.Message)
	}
	if rich.RawMetaJSON != "" || rich.DeletedAtMS != 0 || rich.Archived {
		t.Fatalf("non-allowlisted fields leaked: %+v", rich.Message)
	}
	if rich.TextMD != "projected markdown" || rich.MailSubject != "Projected Subject" || rich.ThreadRootID != "tr-1" || rich.ReplyToExtMsgID != "parent-1" || rich.SenderDisplayName != "Alice Remote" {
		t.Fatalf("allowlisted scalars missing: %+v", rich.Message)
	}
	if rich.MailMeta == nil || rich.MailMeta.Subject != "Meta Subject" || len(rich.MailMeta.To) != 1 || rich.MailMeta.To[0] != "alice@example.invalid" || len(rich.MailMeta.CC) != 1 || rich.MailMeta.CC[0] != "carol@example.invalid" || rich.MailMeta.BodyHTML != "" || !rich.MailMeta.IsStarred || !rich.MailMeta.IsUnread {
		t.Fatalf("mail_meta projection wrong: %+v", rich.MailMeta)
	}
	if rich.ReplyPreview == nil || rich.ReplyPreview.SenderName != "Bob" || rich.ReplyPreview.Snippet != "prev" {
		t.Fatalf("reply_preview wrong: %+v", rich.ReplyPreview)
	}
	if len(rich.Attachments) != 1 || rich.Attachments[0].Filename != "a.pdf" || rich.Attachments[0].SizeBytes != 42 {
		t.Fatalf("attachments wrong: %+v", rich.Attachments)
	}

	tsHit := byID["r-fallback-ts"]
	if tsHit.TSMS != 4567 || tsHit.MailMeta != nil || tsHit.SenderDisplayName != "Two" || tsHit.PlainFallback != "snippet-ts" || tsHit.DeliveryState != "committed" {
		t.Fatalf("fallback ts hit wrong: %+v", tsHit.Message)
	}

	bad := byID["r-malformed"]
	if bad.TextMD != "" || bad.MailMeta != nil || bad.ReplyPreview != nil || bad.Attachments != nil || bad.TSMS != 888 || bad.PlainFallback != "snippet-bad" || bad.DeliveryState != "committed" {
		t.Fatalf("malformed hit wrong: %+v", bad.Message)
	}

	cached := byID["m1"]
	if cached.TextMD != "searchable hello" || cached.MailMeta != nil {
		t.Fatalf("cached hit was mutated: %+v", cached.Message)
	}
}
