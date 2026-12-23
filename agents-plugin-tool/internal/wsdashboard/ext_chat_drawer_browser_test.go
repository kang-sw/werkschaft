//go:build browser

package wsdashboard

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// This fixture uses the real daemon, projection, HTTP, SSE and blob stores. Only
// the adapter side is deterministic; no Phase 4 adapter or intercepted API data.
type extChatBrowserFixture struct {
	d           *Daemon
	runtime     *extChatTestRuntime
	tracker     *fakeTracker
	mu          sync.Mutex
	sends       []map[string]any
	files       [][]string
	retryCount  int
	release     chan struct{}
	releaseOnce sync.Once
}

func extChatBrowserRecord(kind, workspace, id string, data map[string]any) wsext.CacheUpsertRecord {
	key := map[string]any{"workspace_id": workspace}
	switch kind {
	case "conversation":
		key["conv_id"] = id
	case "user":
		key["ext_user_id"] = id
	case "org_node":
		key["org_node_ext_id"] = id
	}
	return wsext.CacheUpsertRecord{Type: "chat." + kind, Key: key, Data: data}
}
func extChatBrowserMessage(workspace, room, id string, ts int64, text string) wsext.CacheUpsertRecord {
	return wsext.CacheUpsertRecord{Type: "chat.message", Key: map[string]any{"workspace_id": workspace, "conv_id": room, "ext_msg_id": id}, Data: map[string]any{"ts_ms": ts, "text_md": text, "sender_ext_id": "u1"}}
}
func (f *extChatBrowserFixture) upsert(plugin string, records ...wsext.CacheUpsertRecord) error {
	result, err := f.d.extCache.Upsert(context.Background(), plugin, wsext.CacheUpsertParams{Mode: wsext.CacheUpsertModeDelta, Records: records})
	if err == nil && len(result.Rejected) > 0 {
		return fmt.Errorf("cache rejected records: %+v", result.Rejected)
	}
	return err
}
func extChatBrowserResult(out, value any) error {
	if out == nil {
		return nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}
func (f *extChatBrowserFixture) rpc(method string, p map[string]any, out any) error {
	ws, _ := p["workspace_id"].(string)
	result := map[string]any{"ok": true}
	switch method {
	case wschat.MethodMsgMarkRead:
		// Optional remote mark-read is absent: the daemon still persists local state
		// monotonically and must leave the server's unread/mention counts alone.
		return &wsext.RPCError{Code: wsext.JSONRPCMethodNotFound, Message: "local read only"}
	case wschat.MethodMsgSend:
		var contents []string
		for _, raw := range asBrowserArray(p["attachments"]) {
			a := raw.(map[string]any)
			bytes, err := os.ReadFile(a["path"].(string))
			if err != nil {
				return err
			}
			contents = append(contents, string(bytes))
		}
		f.mu.Lock()
		f.sends = append(f.sends, p)
		f.files = append(f.files, contents)
		retry := p["text_md"] == "retry snapshot"
		if retry {
			f.retryCount++
		}
		count := f.retryCount
		f.mu.Unlock()
		if retry && count == 1 {
			return &wsext.ExtError{Code: wsext.ErrCodeRateLimited, Message: "fixture rate limit", RetryAfterMs: 1800}
		}
		if p["text_md"] == "held mail" {
			<-f.release
		}
		id := "sent-" + p["client_msg_id"].(string)
		rec := extChatBrowserMessage(ws, p["conversation_ext_id"].(string), id, 1800000000000, p["text_md"].(string))
		rec.Data["client_msg_id"] = p["client_msg_id"]
		if meta, ok := p["mail_meta"]; ok {
			rec.Data["mail_meta"] = meta
			// This echo is the committed mail, so it names the files it was sent with.
			files := []map[string]any{}
			for _, raw := range asBrowserArray(p["attachments"]) {
				a := raw.(map[string]any)
				files = append(files, map[string]any{"ext_ref": "blob:" + a["blob_id"].(string), "blob_id": a["blob_id"], "filename": a["filename"], "mime": a["mime"], "size_bytes": a["size_bytes"]})
			}
			rec.Data["attachments"] = files
		}
		// An authoritative adapter echo commits before the RPC answers, exercising
		// the real client_msg_id reconciliation and committed projector SSE path.
		if err := f.upsert(ws, rec); err != nil {
			return err
		}
		result = map[string]any{"ext_msg_id": id, "ts_ms": 1800000000000, "client_msg_id": p["client_msg_id"]}
	case wschat.MethodMsgEdit:
		result = map[string]any{"ext_msg_id": p["ext_msg_id"], "edited_ts_ms": 101}
	case wschat.MethodMsgDelete:
		result = map[string]any{"ext_msg_id": p["ext_msg_id"], "deleted_at_ms": 102}
	case wschat.MethodMsgReact:
		result = map[string]any{"ext_msg_id": p["ext_msg_id"], "reactions": []map[string]any{{"emoji": p["emoji"], "count": 1, "reacted_by_self": true}}}
	case wschat.MethodUsersGet:
		users := []map[string]any{}
		for _, id := range asBrowserArray(p["ext_user_ids"]) {
			users = append(users, map[string]any{"workspace_id": ws, "ext_user_id": id, "display_name": "Hydrated Contact"})
		}
		result = map[string]any{"users": users, "missing_ids": []string{}}
	case wschat.MethodConversationMembers:
		result = map[string]any{"members": []map[string]any{{"ext_user_id": "u1", "role": "member", "joined_at_ms": 1}}, "total_count": 1}
	case wschat.MethodConversationOpenDM:
		result = map[string]any{"conversation": map[string]any{"workspace_id": ws, "conv_id": "new-dm", "kind": "dm", "display_name": "Direct Alice"}}
	case wschat.MethodUsersSearch:
		result = map[string]any{"users": []map[string]any{{"workspace_id": ws, "ext_user_id": "remote-user", "display_name": "Remote Contact", "department": "QA"}}}
	case wschat.MethodOrgTree:
		result = map[string]any{"nodes": []map[string]any{{"workspace_id": ws, "org_node_ext_id": "org", "display_name": "Engineering", "member_count": 1}, {"workspace_id": ws, "org_node_ext_id": "qa", "parent_org_node_ext_id": "org", "display_name": "Quality", "member_count": 0}}, "snapshot": true}
	case wschat.MethodSearchRemote:
		result = map[string]any{"hits": []map[string]any{{"workspace_id": ws, "conv_id": "c", "ext_msg_id": "remote-message", "ts_ms": 99, "snippet": "remote searchable", "message": map[string]any{"ts_ms": 99, "text_md": "remote searchable"}}}}
	case wsext.MethodHistoryFetch:
		if p["conversation_ext_id"] != "history" {
			return extChatBrowserResult(out, map[string]any{"fetched": 0, "next_cursor": ""})
		}
		if err := f.upsert(ws, extChatBrowserMessage(ws, "history", "backfilled", 0, "Backfilled from deterministic RPC")); err != nil {
			return err
		}
		result = map[string]any{"fetched": 1, "next_cursor": ""}
	}
	return extChatBrowserResult(out, result)
}
func asBrowserArray(v any) []any { a, _ := v.([]any); return a }

func (f *extChatBrowserFixture) control(w http.ResponseWriter, r *http.Request) {
	var err error
	switch r.URL.Path {
	case "/stats":
		f.mu.Lock()
		defer f.mu.Unlock()
		writeJSON(w, 200, map[string]any{"sends": f.sends, "files": f.files, "retry_count": f.retryCount, "tracker_calls": f.tracker.recorded()})
		return
	case "/live":
		err = f.upsert("lv4", extChatBrowserMessage("lv4", "c", "live", 100, "Live committed SSE row"), extChatBrowserMessage("lv4", "c", "quote", 30, "Updated quote via SSE"))
	case "/release":
		f.releaseOnce.Do(func() { close(f.release) })
	case "/approval":
		_, err = f.d.extChat.CreateProposal(r.Context(), wschat.CreateProposalInput{PluginID: "lv4", WorkspaceID: "lv4", ConversationExtID: "c", Kind: "message", Mode: "approval", Payload: json.RawMessage(`{"text_md":"Approval pending"}`), ProposerLabel: "Owner approval"})
	case "/fallback":
		err = f.upsert("lv4", extChatBrowserRecord("conversation", "lv4", "a-sent", map[string]any{"folder_role": ""}), extChatBrowserRecord("conversation", "lv4", "z-sent", map[string]any{"folder_role": ""}))
	case "/unsupported":
		snap, _ := f.runtime.Snapshot("unknown")
		snap.Enabled = true
		snap.Running = true
		snap.Status = "ready"
		snap.Capabilities = []string{"chat", "send"}
		f.runtime.set("unknown", snap)
		f.d.extChatEvents.publish("unknown", []wsext.ProjectionEvent{{Kind: "plugin.status", Payload: snap}})
	case "/remove-workspace":
		rec := extChatBrowserRecord("workspace", "gone", "", nil)
		rec.Tombstone = true
		err = f.upsert("gone", rec)
	case "/message":
		q := r.URL.Query()
		var ts int64
		if ts, err = strconv.ParseInt(q.Get("ts"), 10, 64); err == nil {
			rec := extChatBrowserMessage(q.Get("plugin"), q.Get("room"), q.Get("id"), ts, q.Get("text"))
			if q.Has("subject") {
				// New mail arrives unread. Without this mark nothing would be left to read.
				rec.Data["mail_meta"] = map[string]any{"subject": q.Get("subject"), "to": []string{"team@example.dev"}, "is_unread": true}
			}
			err = f.upsert(q.Get("plugin"), rec)
		}
	case "/availability":
		// A service that stops and returns keeps its drawers and its cache.
		id, status := r.URL.Query().Get("plugin"), r.URL.Query().Get("status")
		snap, ok := f.runtime.Snapshot(id)
		if !ok || (status != "stopped" && status != "ready") {
			http.Error(w, "unknown plugin or status", http.StatusBadRequest)
			return
		}
		snap.Status, snap.Running = status, status == "ready"
		f.runtime.set(id, snap)
		f.d.extChatEvents.publish(id, []wsext.ProjectionEvent{{Kind: "plugin.status", Payload: snap}})
	case "/tracker-change":
		f.tracker.mu.Lock()
		f.tracker.stores = append(f.tracker.stores, TrackerStore{ID: "second", Label: "Second", Member: "ada"})
		f.tracker.mu.Unlock()
		f.d.TrackerChanged()
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// startExtChatBrowserFixture seeds a fresh daemon, so each browser test owns
// its state. The returned control server changes only adapter-side state.
func startExtChatBrowserFixture(t *testing.T) (f *extChatBrowserFixture, base, cookie, controlURL string) {
	t.Helper()
	if testing.Short() {
		t.Skip("live daemon and Chromium")
	}
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()
	tracker := newFakeTracker()
	page := startPageFixture(t, withTracker(extChatBrowserTracker{tracker}), func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.Config = extensionSettingsBackend(t)
	})
	f = &extChatBrowserFixture{d: page.d, tracker: tracker, runtime: &extChatTestRuntime{snapshots: map[string]wsext.PluginSnapshot{}}, release: make(chan struct{})}
	t.Cleanup(func() { f.releaseOnce.Do(func() { close(f.release) }) })
	// No browser/request can observe the replacement until setup finishes. The
	// daemon retains its original held CacheStore, projector, BlobStore and mail
	// archive. The archive's ingest hook is already on that CacheStore, so the
	// seeded mail below is archived the way an adapter's would be.
	if f.d.extMailArchive == nil || f.d.extMailBackfill == nil || f.d.extMailStreamErr != "" {
		t.Fatalf("daemon has no mail runtime: archive=%v backfill=%v stream=%q", f.d.extMailArchive != nil, f.d.extMailBackfill != nil, f.d.extMailStreamErr)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if err := f.d.extMailBackfill.Close(ctx); err != nil {
		t.Fatal(err)
	}
	f.d.extChat = wschat.NewService(f.d.extCache, f.runtime, f.d.extBlobs, wschat.Options{Publish: f.d.extChatEvents.publish, MailArchive: f.d.extMailArchive})
	f.d.extMailBackfill = wschat.NewMailBackfillRunner(f.d.extChat, f.d.extMailArchive, wschat.MailBackfillOptions{})
	f.runtime.hook = f.rpc
	lv1 := []string{"chat", "channels", "dm", "send"}
	lv2 := append(append([]string{}, lv1...), "user_directory", "open_dm", "member_roster", "threads", "quoted_replies", "reactions", "edit", "delete", "attachments_in", "attachments_out", "rich_ext_tags", "presence", "typing")
	lv3 := append(append([]string{}, lv2...), "org_tree", "search_remote", "pin", "read_receipts", "sync_backfill", "thread_broadcast")
	lv4 := append(append([]string{}, lv3...), "mail")
	for _, preset := range []struct {
		id   string
		caps []string
	}{{"lv1", lv1}, {"lv2", lv2}, {"lv3", lv3}, {"lv4", lv4}, {"group", []string{"chat", "dm", "mpim", "send"}}, {"gone", lv1}, {"unknown", nil}} {
		snap := wsext.PluginSnapshot{PluginID: preset.id, Enabled: true, Running: preset.caps != nil, Status: "ready", AuthState: "ready", Capabilities: preset.caps, Limits: wsext.AdapterLimits{MaxTextBytes: 8192, MaxAttachmentsPerMsg: 4, MaxAttachmentBytes: 1048576, SupportedReactions: []string{"👍"}}}
		f.runtime.set(preset.id, snap)
		f.d.rememberExtChatPlugin(preset.id, strings.ToUpper(preset.id))
		extChatSeed(t, f.d, preset.id,
			extChatBrowserRecord("workspace", preset.id, "", map[string]any{"display_name": "Team Workspace"}),
			extChatBrowserRecord("conversation", preset.id, "c", map[string]any{"kind": "channel_public", "display_name": "release-ops", "topic": "Release checks", "unread_count": 3, "unread_mention_count": 1, "last_activity_ts_ms": 100}),
			extChatBrowserRecord("conversation", preset.id, "dm", map[string]any{"kind": "dm", "display_name": "Alice DM"}),
			extChatBrowserRecord("conversation", preset.id, "mpim", map[string]any{"kind": "mpim", "display_name": "Release group"}),
			extChatBrowserMessage(preset.id, "c", "root", 10, "Release searchable summary"),
			extChatBrowserRecord("user", preset.id, "u1", map[string]any{"display_name": "Alice", "department": "Engineering", "org_node_ext_id": "org", "email": "alice@example.dev"}),
			extChatBrowserRecord("org_node", preset.id, "org", map[string]any{"display_name": "Engineering", "member_count": 1}),
			extChatBrowserRecord("org_node", preset.id, "qa", map[string]any{"parent_org_node_ext_id": "org", "display_name": "Quality", "member_count": 0}),
		)
	}
	// Cached Type 5 data is resolved lazily by actual browser HTTP, never upstream.
	png, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVQIHWP4z8DwHwAFgAI/ScLbtAAAAABJRU5ErkJggg==")
	if _, err := f.d.extBlobs.StageDirect(context.Background(), "lv4", "preview", "image/png", "coverage.png", wsext.BlobPurposeFull, png); err != nil {
		t.Fatal(err)
	}
	if _, err := f.d.extBlobs.StageDirect(context.Background(), "lv4", "notes", "text/plain", "notes.txt", wsext.BlobPurposeFull, []byte("release notes")); err != nil {
		t.Fatal(err)
	}
	rich := extChatBrowserMessage("lv4", "c", "rich", 20, `**Build summary** <wsext:mention user="u1" label="Alice"/> <wsext:channel id="c" label="release-ops"/> <wsext:file ref="notes" name="notes.txt" size="13"/> <wsext:quote msg="root" author="Alice"/> <wsext:card title="Release ready" subtitle="All checks passed" url="https://example.dev/release">Ready to tag.</wsext:card><wsext:image ref="preview" alt="Coverage" width="160" height="64"/>`)
	quote := extChatBrowserMessage("lv4", "c", "quote", 30, "Quoted reply body")
	quote.Data["reply_to_ext_msg_id"] = "root"
	quote.Data["reply_preview"] = map[string]any{"sender_name": "Alice", "snippet": "Release searchable summary"}
	thread := extChatBrowserMessage("lv4", "c", "thread", 35, "Thread-only reply")
	thread.Data["thread_root_id"] = "root"
	unsafe := extChatBrowserMessage("lv4", "c", "unsafe", 40, `<img src=x onerror="window.__xss=1"><script>window.__xss=2</script><svg onload="window.__xss=3"></svg> [evil](javascript:alert(1)) <wsext:card title="Unsafe card" url="javascript:alert(1)"/> <wsext:card title="Data card" url="data:text/html,boom"/>`)
	mail := extChatBrowserMessage("lv4", "inbox", "mail", 50, "Mail searchable body")
	mail.Data["mail_meta"] = map[string]any{"subject": "Release review", "to": []string{"team@example.dev"}, "cc": []string{"qa@example.dev"}, "bcc": []string{"audit@example.dev"}, "is_starred": true}
	mail.Data["attachments"] = []map[string]any{{"ext_ref": "notes", "filename": "notes.txt", "mime": "text/plain", "size_bytes": 13}}
	extChatSeed(t, f.d, "lv4", rich, quote, thread, unsafe, mail,
		extChatBrowserRecord("workspace", "lv4-alt", "", map[string]any{"display_name": "Other Workspace"}),
		extChatBrowserRecord("conversation", "lv4-alt", "alt", map[string]any{"kind": "dm", "display_name": "Other room", "unread_count": 2}),
		extChatBrowserRecord("conversation", "lv4", "inbox", map[string]any{"kind": "mail_folder", "display_name": "Inbox", "folder_role": "inbox", "unread_count": 7}),
		extChatBrowserRecord("conversation", "lv4", "a-sent", map[string]any{"kind": "mail_folder", "display_name": "Sent", "folder_role": "sent"}),
		extChatBrowserRecord("conversation", "lv4", "z-sent", map[string]any{"kind": "mail_folder", "display_name": "Other Sent", "folder_role": "sent"}),
		extChatBrowserRecord("conversation", "lv4", "child", map[string]any{"kind": "mail_folder", "display_name": "Release archive", "parent_ext_id": "inbox"}),
		extChatBrowserRecord("conversation", "lv4", "history", map[string]any{"kind": "channel_public", "display_name": "history"}),
	)
	for n := 1; n <= 65; n++ {
		extChatSeed(t, f.d, "lv4", extChatBrowserMessage("lv4", "history", fmt.Sprintf("history-%02d", n), int64(n), fmt.Sprintf("History row %02d", n)))
	}
	// Start the rich room at a nonzero local cursor, keeping unread badge inputs.
	if _, err := f.d.extChat.MarkRead(context.Background(), "lv4", wschat.MarkReadParams{ConversationTarget: wschat.ConversationTarget{WorkspaceID: "lv4", ConversationExtID: "c"}, UpToExtMsgID: "root", UpToTsMs: 10}); err != nil {
		t.Fatal(err)
	}
	for _, label := range []string{"Saved draft", "Dismiss me"} {
		if _, err := f.d.extChat.CreateProposal(context.Background(), wschat.CreateProposalInput{PluginID: "lv4", WorkspaceID: "lv4", ConversationExtID: "c", Kind: "message", Mode: "draft", Payload: json.RawMessage(`{"text_md":"` + label + `"}`), ProposerLabel: label}); err != nil {
			t.Fatal(err)
		}
	}
	control := httptest.NewServer(http.HandlerFunc(f.control))
	t.Cleanup(func() { f.releaseOnce.Do(func() { close(f.release) }); control.Close() })
	cookie, err := f.d.localhostCookieValue()
	if err != nil {
		t.Fatal(err)
	}
	return f, page.base, cookie, control.URL
}

// TestExtChatDockingBrowser covers the docked cards, Dock/Float moves, read
// gating, container widths and the draft leave guard in the assembled shell.
// Set WS_EXT_CHAT_CAPTURES to a directory under the system temp directory to
// save PNGs, with WS_TEST_WAIT_TIMEOUT raised for the extra pages.
func TestExtChatDockingBrowser(t *testing.T) {
	_, base, cookie, control := startExtChatBrowserFixture(t)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/ext-chat-docking.browser.cjs", base, cookie, control).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium Chat/Mail docking: %v", err)
	}
}

func TestExtChatDrawerBrowser(t *testing.T) {
	f, base, cookie, control := startExtChatBrowserFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/ext-chat-drawer.browser.cjs", base, cookie, control).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium Chat/Mail drawer: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var retry []map[string]any
	var files [][]string
	for i, p := range f.sends {
		if p["text_md"] == "retry snapshot" {
			copy := map[string]any{}
			for k, v := range p {
				if k != "attachments" {
					copy[k] = v
				}
			}
			retry = append(retry, copy)
			files = append(files, f.files[i])
		}
	}
	if len(retry) != 2 || !reflect.DeepEqual(retry[0], retry[1]) || !reflect.DeepEqual(files, [][]string{{"first file", "second file"}, {"first file", "second file"}}) {
		t.Fatalf("retry did not preserve ID/payload/files: %v %v", retry, files)
	}
	prefs, err := f.d.extChat.Prefs(context.Background(), "lv4", wschat.ConversationTarget{WorkspaceID: "lv4", ConversationExtID: "c"})
	if err != nil || !prefs.AgentReadOptIn || !prefs.AllowApprovalMode || prefs.LocalLastReadTSMS < 40 {
		t.Fatalf("persisted prefs: %+v %v", prefs, err)
	}
	proposals, err := f.d.extChat.Proposals(context.Background(), wschat.ProposalQuery{PluginID: "lv4"})
	if err != nil {
		t.Fatal(err)
	}
	statuses := map[string]string{}
	for _, p := range proposals {
		statuses[p.ProposerLabel] = p.Status
	}
	if statuses["Saved draft"] != "sent" || statuses["Dismiss me"] != "dismissed" || statuses["Owner approval"] != "sent" {
		t.Fatalf("proposal statuses: %v", statuses)
	}
}

// Give the shared Tracker renderer its normal complete view shape while reusing
// the existing host's registration, store mutation and call-recording behavior.
type extChatBrowserTracker struct{ *fakeTracker }

func (f extChatBrowserTracker) View(_ context.Context, id string) (TrackerView, error) {
	f.record("view " + id)
	raw := map[string]any{
		"store": map[string]any{"name": id}, "viewer": map[string]any{"member": "ada", "isMember": true, "admin": true},
		"sync":    map[string]any{"online": true, "unpushed": []string{}, "wikiWarnings": []string{}},
		"members": map[string]any{}, "items": map[string]any{}, "assignments": map[string]any{}, "requests": map[string]any{}, "rules": map[string]any{}, "comments": map[string]any{}, "notices": []any{},
		"priority": map[string]any{"names": []string{"Normal"}, "default": 0}, "attachments": map[string]any{"max_bytes": 1048576},
		"labels": []any{}, "clones": []any{}, "admins": []string{"ada"}, "rolesProblems": []any{}, "heads": map[string]any{}, "stats": map[string]int{"events": 0, "commits": 0}, "itemOrder": []string{}, "events": []any{}, "html": map[string]any{"items": map[string]any{}, "comments": map[string]any{}},
		"my": map[string]any{"badge": []string{}, "assignments": []string{}, "given": []string{}, "team": []any{}, "created": []string{}, "received": map[string]any{"pending": []any{}, "answered": []any{}, "sent": []any{}}, "today": map[string]any{"work": []any{}, "pending": []any{}, "confirms": []any{}}, "requests": map[string]any{"incoming": []any{}, "outgoing": []any{}}, "related": map[string]any{"cc": []any{}, "mentioned": []any{}, "closed": []any{}}, "ccNotices": []any{}},
	}
	body, err := json.Marshal(raw)
	return TrackerView{View: body}, err
}
