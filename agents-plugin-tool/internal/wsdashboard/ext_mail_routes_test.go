package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

const extMailTestPlugin = "mail-http-test"

type extMailFixture struct {
	d          *Daemon
	mux        *http.ServeMux
	archive    *wsmailarchive.Store
	archiveDir string
	rt         *extChatTestRuntime
}

func newExtMailFixture(t *testing.T) *extMailFixture {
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
	archiveDir := t.TempDir()
	archive, err := wsmailarchive.Open(archiveDir, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = archive.Close() })

	d := &Daemon{
		extCache: cache, extBlobs: blobs, extMailArchive: archive,
		extEphemeral: wsext.NewEphemeralBus(nil), log: io.Discard,
	}
	rt := &extChatTestRuntime{snapshots: map[string]wsext.PluginSnapshot{}}
	rt.set(extMailTestPlugin, wsext.PluginSnapshot{
		PluginID: extMailTestPlugin, Enabled: true, Running: true, Status: "ready", AuthState: "ready",
		Capabilities: wschat.CapabilityNames(),
		Limits: wsext.AdapterLimits{
			MaxTextBytes: 1048576, MaxAttachmentsPerMsg: 10, MaxAttachmentBytes: 1 << 40,
			SupportedReactions: []string{":ok:"},
		},
	})
	d.rememberExtChatPlugin(extMailTestPlugin, "Mail HTTP Test")
	if err := wschat.RegisterWithMailArchive(context.Background(), cache, []string{extMailTestPlugin},
		func(string, ...any) {}, d.extChatEvents.publish, archive, blobs); err != nil {
		t.Fatal(err)
	}
	d.extChat = wschat.NewService(cache, rt, blobs, wschat.Options{
		Publish: d.extChatEvents.publish, MailArchive: archive,
	})
	extChatSeed(t, d, extMailTestPlugin,
		wsext.CacheUpsertRecord{Type: "chat.workspace", Key: map[string]any{"workspace_id": "w"}, Data: map[string]any{"display_name": "Workspace"}},
		wsext.CacheUpsertRecord{Type: "chat.conversation", Key: map[string]any{"workspace_id": "w", "conv_id": "inbox"}, Data: map[string]any{"kind": "mail_folder", "display_name": "Inbox", "folder_role": "inbox", "unread_count": 7}},
		wsext.CacheUpsertRecord{Type: "chat.conversation", Key: map[string]any{"workspace_id": "w", "conv_id": "sent"}, Data: map[string]any{"kind": "mail_folder", "display_name": "Sent", "folder_role": "sent"}},
		wsext.CacheUpsertRecord{Type: "chat.conversation", Key: map[string]any{"workspace_id": "w", "conv_id": "drafts"}, Data: map[string]any{"kind": "mail_folder", "display_name": "Drafts", "folder_role": "drafts"}},
		wsext.CacheUpsertRecord{Type: "chat.conversation", Key: map[string]any{"workspace_id": "w", "conv_id": "trash"}, Data: map[string]any{"kind": "mail_folder", "display_name": "Trash", "folder_role": "trash"}},
		wsext.CacheUpsertRecord{Type: "chat.conversation", Key: map[string]any{"workspace_id": "w", "conv_id": "junk"}, Data: map[string]any{"kind": "mail_folder", "display_name": "Junk", "folder_role": "junk"}},
	)
	mux := http.NewServeMux()
	d.registerExtChatRoutes(mux)
	return &extMailFixture{d: d, mux: mux, archive: archive, archiveDir: archiveDir, rt: rt}
}

func (fx *extMailFixture) setHook(hook func(string, map[string]any, any) error) {
	fx.rt.mu.Lock()
	defer fx.rt.mu.Unlock()
	fx.rt.hook = hook
}

func (fx *extMailFixture) calls() []string {
	fx.rt.mu.Lock()
	defer fx.rt.mu.Unlock()
	return append([]string(nil), fx.rt.calls...)
}

func (fx *extMailFixture) seedMessage(t *testing.T, m wsmailarchive.Message) {
	t.Helper()
	if m.PluginID == "" {
		m.PluginID = extMailTestPlugin
	}
	if m.WorkspaceExtID == "" {
		m.WorkspaceExtID = "w"
	}
	if m.SortKeyText == "" {
		m.SortKeyText = fmt.Sprintf("%020d:%020d", m.SortKey, 0)
	}
	if m.SentAt == "" {
		m.SentAt = "2026-01-01T00:00:00.000000000Z"
	}
	if m.ServerState == "" {
		m.ServerState = wsmailarchive.ServerStateLive
	}
	if err := fx.archive.PutMessage(context.Background(), m); err != nil {
		t.Fatal(err)
	}
}

func extMailScope() string {
	return "plugin_id=" + extMailTestPlugin + "&workspace_id=w"
}

func extMailDecodeDraft(t *testing.T, body map[string]any) wschat.MailDraftView {
	t.Helper()
	raw, err := json.Marshal(body["draft"])
	if err != nil {
		t.Fatal(err)
	}
	var view wschat.MailDraftView
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	return view
}

func TestExtMailFoldersThreadsAndBlockedImages(t *testing.T) {
	fx := newExtMailFixture(t)
	ctx := context.Background()
	// One live thread whose retained raw HTML carries a script and an
	// external tracking image; the thread projection must sanitize on
	// read and report the blocked image as metadata only.
	fx.seedMessage(t, wsmailarchive.Message{
		ExtMsgID: "m1", FolderExtID: "inbox", FolderRole: "inbox", ThreadRootID: "rt-1",
		SortKey: 1000, SenderName: "Sender", SenderEmail: "sender@example.invalid",
		Subject: "Quarterly", RecipientsText: "reader@example.invalid",
		TextMD: "hello", PlainFallback: "hello", SizeBytes: 10, IsUnread: true,
		MailMetaJSON: `{"subject":"Quarterly","to":["reader@example.invalid"],"body_html":"<p>hi</p><script>alert(1)</script><img src=\"https://tracker.example.invalid/p.gif\" alt=\"px\">"}`,
	})
	fx.seedMessage(t, wsmailarchive.Message{
		ExtMsgID: "m2", FolderExtID: "inbox", FolderRole: "inbox", ThreadRootID: "rt-1", InReplyTo: "m1",
		SortKey: 2000, SenderName: "Sender", Subject: "Re: Quarterly",
		TextMD: "reply", PlainFallback: "reply", SizeBytes: 10,
	})
	fx.seedMessage(t, wsmailarchive.Message{
		ExtMsgID: "m3", FolderExtID: "inbox", FolderRole: "inbox", ThreadRootID: "rt-2",
		SortKey: 3000, SenderName: "Other", Subject: "Solo",
		TextMD: "solo", PlainFallback: "solo", SizeBytes: 10, IsUnread: true, IsStarred: true,
	})
	if _, err := fx.d.extChat.CreateMailDraft(ctx, wschat.CreateMailDraftInput{
		PluginID: extMailTestPlugin, WorkspaceID: "w", Subject: "drafty", Body: "x",
	}); err != nil {
		t.Fatal(err)
	}

	body := mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, "GET", "/api/ext/chat/mail/folders?"+extMailScope(), "", false), 200)
	foldersRaw, _ := json.Marshal(body["folders"])
	var folders []wschat.MailFolder
	if err := json.Unmarshal(foldersRaw, &folders); err != nil {
		t.Fatal(err)
	}
	var inbox *wschat.MailFolder
	draftsFolder := false
	for i := range folders {
		if folders[i].FolderExtID == "inbox" {
			inbox = &folders[i]
		}
		if folders[i].FolderRole == "drafts" {
			draftsFolder = true
			if folders[i].DraftCount != 1 {
				t.Fatalf("drafts folder draft_count=%d want 1", folders[i].DraftCount)
			}
		}
	}
	if inbox == nil || !draftsFolder {
		t.Fatalf("folders=%s", foldersRaw)
	}
	if inbox.TotalCount != 3 || inbox.UnreadCount != 2 {
		t.Fatalf("inbox counts total=%d unread=%d want 3/2", inbox.TotalCount, inbox.UnreadCount)
	}
	if !inbox.Mail || !inbox.MailTriage || !inbox.MailFolders || !inbox.MailHTML {
		t.Fatalf("inbox capability flags=%+v", inbox)
	}

	list := mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, "GET",
		"/api/ext/chat/mail/threads?"+extMailScope()+"&folder_ext_id=inbox&limit=10", "", false), 200)
	listRaw, _ := json.Marshal(list["threads"])
	var summaries []wschat.MailThreadSummary
	if err := json.Unmarshal(listRaw, &summaries); err != nil {
		t.Fatal(err)
	}
	if len(summaries) != 2 {
		t.Fatalf("threads=%s want 2", listRaw)
	}
	// Advanced filters are honored by the service query.
	filtered := mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, "GET",
		"/api/ext/chat/mail/threads?"+extMailScope()+"&folder_ext_id=inbox&starred_only=true", "", false), 200)
	filteredRaw, _ := json.Marshal(filtered["threads"])
	if !strings.Contains(string(filteredRaw), "rt-2") || strings.Contains(string(filteredRaw), "rt-1") {
		t.Fatalf("starred filter=%s want only rt-2", filteredRaw)
	}
	if w := mailArchiveRequest(fx.mux, "GET", "/api/ext/chat/mail/threads?"+extMailScope()+"&folder_ext_id=inbox&server_state=bogus", "", false); w.Code != 400 {
		t.Fatalf("bogus server_state=%d body=%s", w.Code, w.Body.String())
	}
	if w := mailArchiveRequest(fx.mux, "GET", "/api/ext/chat/mail/folders?plugin_id="+extMailTestPlugin, "", false); w.Code != 400 {
		t.Fatalf("missing workspace=%d", w.Code)
	}

	detail := mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, "GET",
		"/api/ext/chat/mail/threads/rt-1?"+extMailScope()+"&folder_ext_id=inbox", "", false), 200)
	detailRaw, _ := json.Marshal(detail["messages"])
	var messages []wschat.MailThreadMessage
	if err := json.Unmarshal(detailRaw, &messages); err != nil {
		t.Fatal(err)
	}
	if len(messages) != 2 || messages[0].ExtMsgID != "m1" {
		t.Fatalf("thread messages=%s", detailRaw)
	}
	html := messages[0].BodyHTMLSanitized
	if !strings.Contains(html, "data-blocked-src") || strings.Contains(html, "<script") ||
		strings.Contains(html, " src=\"http") || strings.Contains(html, "alert(1)") {
		t.Fatalf("unsanitized html leaked: %q", html)
	}
	if len(messages[0].BlockedImages) != 1 || messages[0].BlockedImages[0].OriginalURL != "https://tracker.example.invalid/p.gif" {
		t.Fatalf("blocked images=%+v", messages[0].BlockedImages)
	}
	if messages[0].ServerState != wsmailarchive.ServerStateLive {
		t.Fatalf("server_state=%q", messages[0].ServerState)
	}
}

func TestExtMailActionsTriageSoftDeleteAndUnsupported(t *testing.T) {
	fx := newExtMailFixture(t)
	fx.seedMessage(t, wsmailarchive.Message{
		ExtMsgID: "m1", FolderExtID: "inbox", FolderRole: "inbox", ThreadRootID: "rt-1",
		SortKey: 1000, Subject: "Quarterly", TextMD: "hello", IsUnread: true,
	})
	post := func(action, payload string) *httptest.ResponseRecorder {
		return mailArchiveRequest(fx.mux, "POST", "/api/ext/chat/mail/actions/"+action, payload, true)
	}
	scope := `"plugin_id":"` + extMailTestPlugin + `","workspace_id":"w"`

	// Mark-read dispatches the capability-gated RPC and mirrors locally.
	body := mailArchiveWantJSON(t, post("mark-read", `{`+scope+`,"ext_msg_ids":["m1"],"unread":false}`), 200)
	_ = body
	found := false
	for _, call := range fx.calls() {
		if call == wschat.MethodMailMarkRead {
			found = true
		}
	}
	if !found {
		t.Fatalf("runtime calls=%v want mail/mark_read", fx.calls())
	}
	unread := mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, "GET",
		"/api/ext/chat/mail/threads?"+extMailScope()+"&folder_ext_id=inbox&unread_only=true", "", false), 200)
	if threads, _ := json.Marshal(unread["threads"]); string(threads) != "[]" {
		t.Fatalf("unread_only after mark-read=%s want []", threads)
	}
	// Absent toggle presence and stray fields are rejected before any RPC.
	callsBefore := len(fx.calls())
	if w := post("mark-read", `{`+scope+`,"ext_msg_ids":["m1"]}`); w.Code != 400 {
		t.Fatalf("missing unread=%d body=%s", w.Code, w.Body.String())
	}
	if w := post("mark-read", `{`+scope+`,"ext_msg_ids":["m1"],"unread":false,"starred":true}`); w.Code != 400 {
		t.Fatalf("stray starred=%d body=%s", w.Code, w.Body.String())
	}
	if w := post("bogus", `{`+scope+`}`); w.Code != 400 {
		t.Fatalf("unknown action=%d", w.Code)
	}
	if w := post("mark-read", `{`+scope+`,"ext_msg_ids":["m1"],"unread":false,"path":"/etc/passwd"}`); w.Code != 400 {
		t.Fatalf("path field=%d body=%s", w.Code, w.Body.String())
	}
	if len(fx.calls()) != callsBefore {
		t.Fatal("rejected actions dispatched RPCs")
	}

	// Folder-empty refuses non-trash/spam roles before any RPC (Decision 9).
	if w := post("folder-empty", `{`+scope+`,"folder_ext_id":"inbox"}`); w.Code != 400 {
		t.Fatalf("folder-empty inbox=%d body=%s", w.Code, w.Body.String())
	}
	for _, call := range fx.calls() {
		if call == wschat.MethodMailFolderEmpty {
			t.Fatal("folder_empty dispatched for inbox")
		}
	}

	// Ordinary delete is a soft move to live Trash, never a marked
	// server deletion and never an archive erasure.
	mailArchiveWantJSON(t, post("delete", `{`+scope+`,"ext_msg_ids":["m1"],"permanent":false}`), 200)
	detail := mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, "GET",
		"/api/ext/chat/mail/threads/rt-1?"+extMailScope()+"&folder_ext_id=trash", "", false), 200)
	raw, _ := json.Marshal(detail["messages"])
	var messages []wschat.MailThreadMessage
	if err := json.Unmarshal(raw, &messages); err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 || messages[0].ServerState != wsmailarchive.ServerStateLive {
		t.Fatalf("trash messages=%s want one live", raw)
	}

	// Folder-create surfaces the server-assigned folder id.
	fx.setHook(func(method string, _ map[string]any, out any) error {
		if method == wschat.MethodMailFolderCreate {
			*(out.(*wschat.MailActionResult)) = wschat.MailActionResult{FolderExtID: "proj-x"}
		}
		return nil
	})
	created := mailArchiveWantJSON(t, post("folder-create", `{`+scope+`,"name":"Proj X"}`), 200)
	if created["folder_ext_id"] != "proj-x" {
		t.Fatalf("folder-create=%v", created)
	}

	// An adapter -32601 degrades to a typed 501 and hides only that
	// control on subsequent folder listings (T1).
	fx.setHook(func(method string, _ map[string]any, _ any) error {
		if method == wschat.MethodMailStar {
			return &wsext.RPCError{Code: wsext.JSONRPCMethodNotFound, Message: "no such method"}
		}
		return nil
	})
	w := post("star", `{`+scope+`,"ext_msg_ids":["m1"],"starred":true}`)
	unsupported := mailArchiveWantJSON(t, w, http.StatusNotImplemented)
	if unsupported["error"] != "mail_action_unsupported" {
		t.Fatalf("unsupported body=%v", unsupported)
	}
	fx.setHook(nil)
	folders := mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, "GET", "/api/ext/chat/mail/folders?"+extMailScope(), "", false), 200)
	foldersRaw, _ := json.Marshal(folders["folders"])
	if !strings.Contains(string(foldersRaw), wschat.MethodMailStar) {
		t.Fatalf("folders missing unsupported star degradation: %s", foldersRaw)
	}
}

func TestExtMailRoutesGatesAndUnavailableArchive(t *testing.T) {
	fx := newExtMailFixture(t)
	// Non-loopback viewers get a plain 404 on every new route family.
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/ext/chat/mail/folders?" + extMailScope()},
		{http.MethodGet, "/api/ext/chat/mail/threads?" + extMailScope() + "&folder_ext_id=inbox"},
		{http.MethodGet, "/api/ext/chat/mail/drafts?" + extMailScope()},
		{http.MethodPost, "/api/ext/chat/mail/drafts"},
		{http.MethodPost, "/api/ext/chat/mail/actions/mark-read"},
	} {
		r := httptest.NewRequest(route.method, "http://127.0.0.1"+route.path, strings.NewReader("{}"))
		r.RemoteAddr = "192.168.0.2:1234"
		r.Header.Set("Origin", "http://127.0.0.1")
		w := httptest.NewRecorder()
		fx.mux.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("non-loopback %s %s: %d %v", route.method, route.path, w.Code, w.Header())
		}
	}
	// Writes without a same-origin Origin are refused before handlers.
	if w := mailArchiveRequest(fx.mux, "POST", "/api/ext/chat/mail/drafts", `{}`, false); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin draft create=%d", w.Code)
	}
	if w := mailArchiveRequest(fx.mux, "DELETE", "/api/ext/chat/mail/drafts/x?"+extMailScope()+"&expected_revision=1", "", false); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin draft delete=%d", w.Code)
	}
	// Per-method allowlists.
	if w := mailArchiveRequest(fx.mux, "POST", "/api/ext/chat/mail/folders?"+extMailScope(), `{}`, true); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST folders=%d want 405", w.Code)
	}
	if w := mailArchiveRequest(fx.mux, "PUT", "/api/ext/chat/mail/drafts/x", `{}`, true); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT draft=%d want 405", w.Code)
	}

	// Without a mail archive on the service, draft reads answer the safe
	// 503 diagnostic while folder listing (chat-backed) keeps working.
	noArchive := wschat.NewService(fx.d.extCache, fx.rt, fx.d.extBlobs, wschat.Options{})
	broken := &Daemon{extChat: noArchive, extMailArchiveErr: "corrupt fixture", log: io.Discard}
	mux := http.NewServeMux()
	broken.registerExtChatRoutes(mux)
	body := mailArchiveWantJSON(t, mailArchiveRequest(mux, "GET", "/api/ext/chat/mail/drafts?"+extMailScope(), "", false), http.StatusServiceUnavailable)
	if body["reason"] != "corrupt fixture" || body["error"] != "unavailable" {
		t.Fatalf("unavailable drafts=%v", body)
	}
	mailArchiveWantJSON(t, mailArchiveRequest(mux, "GET", "/api/ext/chat/mail/folders?"+extMailScope(), "", false), 200)
}
