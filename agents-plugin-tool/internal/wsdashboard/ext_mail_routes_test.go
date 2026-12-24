package wsdashboard

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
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

// TestExtMailThreadSummaryMixedOverHTTP pins the thread-summary
// derivation across real HTTP: latest_ext_msg_id names the
// representative message, is_starred is thread-any (starred middle
// a2, unstarred latest a3), and server_state is deleted_on_server
// only when every matching message is deleted (mixed deleted+live
// and all-live threads read live).
func TestExtMailThreadSummaryMixedOverHTTP(t *testing.T) {
	fx := newExtMailFixture(t)
	deletedAt := "2026-01-01T00:00:00.000000000Z"
	seed := func(id, root string, sortKey int64, starred bool, deleted bool) {
		m := wsmailarchive.Message{
			ExtMsgID: id, FolderExtID: "inbox", FolderRole: "inbox", ThreadRootID: root,
			SortKey: sortKey, Subject: "Subject " + id, TextMD: "body " + id, SizeBytes: 10,
			IsStarred: starred,
		}
		if deleted {
			m.ServerDeletedAt = deletedAt
		}
		fx.seedMessage(t, m)
	}
	seed("a1", "star-thread", 1000, false, false)
	seed("a2", "star-thread", 2000, true, false)
	seed("a3", "star-thread", 3000, false, false)
	seed("d1", "gone-thread", 4000, false, true)
	seed("d2", "gone-thread", 5000, true, true)
	seed("m1", "mixed-thread", 6000, false, true)
	seed("m2", "mixed-thread", 7000, false, false)

	w := mailArchiveRequest(fx.mux, "GET", "/api/ext/chat/mail/threads?"+extMailScope()+"&folder_ext_id=inbox&limit=10", "", false)
	body := mailArchiveWantJSON(t, w, 200)
	raw, _ := json.Marshal(body["threads"])
	var summaries []wschat.MailThreadSummary
	if err := json.Unmarshal(raw, &summaries); err != nil {
		t.Fatal(err)
	}
	byID := map[string]wschat.MailThreadSummary{}
	for _, summary := range summaries {
		byID[summary.ThreadID] = summary
	}
	if len(byID) != 3 {
		t.Fatalf("threads=%s, want star/gone/mixed", raw)
	}
	if got := byID["star-thread"]; got.LatestExtMsgID != "a3" || !got.IsStarred || got.ServerState != wsmailarchive.ServerStateLive {
		t.Fatalf("star-thread=%+v, want latest a3, thread-any starred, live", got)
	}
	if got := byID["gone-thread"]; got.LatestExtMsgID != "d2" || !got.IsStarred || got.ServerState != wsmailarchive.ServerStateDeleted {
		t.Fatalf("gone-thread=%+v, want latest d2, starred, deleted_on_server", got)
	}
	if got := byID["mixed-thread"]; got.LatestExtMsgID != "m2" || got.IsStarred || got.ServerState != wsmailarchive.ServerStateLive {
		t.Fatalf("mixed-thread=%+v, want latest m2, unstarred, live", got)
	}
	for _, want := range []string{`"latest_ext_msg_id":"a3"`, `"is_starred":true`, `"server_state":"deleted_on_server"`, `"server_state":"live"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Fatalf("raw threads body missing %s: %s", want, w.Body.String())
		}
	}
}

type extMailUploadCountingReader struct {
	r     io.Reader
	bytes int64
}

func (c *extMailUploadCountingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.bytes += int64(n)
	return n, err
}

// assertNoExtMailUploadSpool fails if any draft-upload spool file is
// left beside the fixture archive DB (close-before-remove on every
// upload exit path, success and rejection alike).
func assertNoExtMailUploadSpool(t *testing.T, fx *extMailFixture) {
	t.Helper()
	entries, err := os.ReadDir(fx.archiveDir)
	if err != nil {
		t.Fatalf("ReadDir archive dir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".draft-upload-") && strings.HasSuffix(e.Name(), ".spool") {
			t.Fatalf("leaked upload spool %s in %s, want none", filepath.Join(fx.archiveDir, e.Name()), fx.archiveDir)
		}
	}
}

// extMailUploadRequest issues one raw-body upload POST against the
// fixture mux. Empty mime leaves the Content-Type header unset.
func extMailUploadRequest(fx *extMailFixture, draftID, filename string, expectedRevision int64, mime string, body io.Reader, sameOrigin bool) *httptest.ResponseRecorder {
	q := extMailScope() + "&expected_revision=" + fmt.Sprint(expectedRevision)
	if filename != "" {
		q += "&filename=" + url.QueryEscape(filename)
	}
	r := httptest.NewRequest("POST", "http://127.0.0.1/api/ext/chat/mail/drafts/"+draftID+"/attachments?"+q, body)
	r.RemoteAddr = "127.0.0.1:12345"
	if sameOrigin {
		r.Header.Set("Origin", "http://127.0.0.1")
	}
	if mime != "" {
		r.Header.Set("Content-Type", mime)
	}
	w := httptest.NewRecorder()
	fx.mux.ServeHTTP(w, r)
	return w
}

func TestExtMailDraftUploadOverHTTP(t *testing.T) {
	fx := newExtMailFixture(t)
	ctx := context.Background()
	created, err := fx.d.extChat.CreateMailDraft(ctx, wschat.CreateMailDraftInput{
		PluginID: extMailTestPlugin, WorkspaceID: "w", Subject: "upload", Body: "b",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Multi-chunk payload beyond the extChatJSONLimit (4 MiB) JSON cap:
	// raw upload bodies are uncapped, so this must round-trip whole.
	payload := bytes.Repeat([]byte("0123456789abcdef"), (extChatJSONLimit+(1<<20))/16)
	if int64(len(payload)) <= extChatJSONLimit {
		t.Fatalf("payload = %d bytes, want beyond extChatJSONLimit %d", len(payload), extChatJSONLimit)
	}
	sum := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(sum[:])

	body := mailArchiveWantJSON(t, extMailUploadRequest(fx, created.DraftID, "a b.txt", 1, "text/plain", bytes.NewReader(payload), true), 200)
	view := extMailDecodeDraft(t, body)
	if view.Revision != 2 || len(view.Attachments) != 1 {
		t.Fatalf("upload view=%+v, want revision 2 with one attachment", view)
	}
	att := view.Attachments[0]
	if att.SHA256 != wantSHA || att.Filename != "a b.txt" || att.MIME != "text/plain" || att.SizeBytes != int64(len(payload)) {
		t.Fatalf("attachment=%+v, want sha %s text/plain size %d", att, wantSHA, len(payload))
	}
	owner := wsmailarchive.Owner{PluginID: extMailTestPlugin, WorkspaceExtID: "w", DraftID: created.DraftID}
	meta, rc, err := fx.archive.OpenBlob(ctx, owner, wantSHA)
	if err != nil || meta.SizeBytes != int64(len(payload)) {
		t.Fatalf("OpenBlob meta=%+v err=%v", meta, err)
	}
	roundTrip, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil || !bytes.Equal(roundTrip, payload) {
		t.Fatalf("blob round-trip err=%v identical=%v", err, bytes.Equal(roundTrip, payload))
	}
	assertNoExtMailUploadSpool(t, fx)

	// No Content-Type header falls back to application/octet-stream.
	body = mailArchiveWantJSON(t, extMailUploadRequest(fx, created.DraftID, "second.bin", 2, "", strings.NewReader("small"), true), 200)
	view = extMailDecodeDraft(t, body)
	if view.Revision != 3 || len(view.Attachments) != 2 || view.Attachments[1].MIME != "application/octet-stream" {
		t.Fatalf("fallback upload view=%+v, want revision 3 with octet-stream second attachment", view)
	}

	// Stale revision: 409 with current_revision, body never consumed,
	// and no blob reference leaked for the rejected payload.
	stalePayload := []byte("stale-bytes-that-must-not-land")
	tracking := &extMailUploadCountingReader{r: bytes.NewReader(stalePayload)}
	w := extMailUploadRequest(fx, created.DraftID, "stale.bin", 1, "text/plain", tracking, true)
	conflict := mailArchiveWantJSON(t, w, http.StatusConflict)
	if conflict["error"] != "revision_conflict" || conflict["current_revision"] != float64(3) {
		t.Fatalf("stale upload body=%v, want revision_conflict at 3", conflict)
	}
	if tracking.bytes != 0 {
		t.Fatalf("stale upload consumed %d bytes, want 0", tracking.bytes)
	}
	staleSum := sha256.Sum256(stalePayload)
	if _, owned, err := fx.archive.LookupBlob(ctx, owner, hex.EncodeToString(staleSum[:])); err != nil || owned {
		t.Fatalf("stale payload leaked a draft-owned blob: owned=%v err=%v", owned, err)
	}
	assertNoExtMailUploadSpool(t, fx)

	// Invalid filenames are rejected before any byte is consumed.
	for _, name := range []string{"../evil.txt", "a/b.txt", `a\b.txt`, "a\x01b.txt", ".."} {
		tracking := &extMailUploadCountingReader{r: strings.NewReader("data")}
		w := extMailUploadRequest(fx, created.DraftID, name, 3, "text/plain", tracking, true)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("filename %q: status=%d body=%s, want 400", name, w.Code, w.Body.String())
		}
		if tracking.bytes != 0 {
			t.Fatalf("filename %q consumed %d bytes, want 0", name, tracking.bytes)
		}
	}
	if w := extMailUploadRequest(fx, created.DraftID, "", 3, "text/plain", strings.NewReader("data"), true); w.Code != http.StatusBadRequest {
		t.Fatalf("missing filename: status=%d, want 400", w.Code)
	}
	// The draft is untouched by every rejection above.
	current, err := fx.d.extChat.GetMailDraft(ctx, extMailTestPlugin, "w", created.DraftID)
	if err != nil || current.Revision != 3 || len(current.Attachments) != 2 {
		t.Fatalf("draft after rejections=%+v err=%v, want revision 3 with 2 attachments", current, err)
	}
	// Unknown draft and wrong scope both read as not found.
	if w := extMailUploadRequest(fx, "no-such-draft", "a.bin", 1, "", strings.NewReader("x"), true); w.Code != http.StatusNotFound {
		t.Fatalf("unknown draft: status=%d body=%s, want 404", w.Code, w.Body.String())
	}
}

func TestExtMailDraftUploadGatesOverHTTP(t *testing.T) {
	fx := newExtMailFixture(t)
	created, err := fx.d.extChat.CreateMailDraft(context.Background(), wschat.CreateMailDraftInput{
		PluginID: extMailTestPlugin, WorkspaceID: "w",
	})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/ext/chat/mail/drafts/" + created.DraftID + "/attachments?" + extMailScope() + "&expected_revision=1&filename=a.bin"
	// Non-loopback viewers get a plain 404 as if the route did not exist.
	r := httptest.NewRequest("POST", "http://127.0.0.1"+path, strings.NewReader("x"))
	r.RemoteAddr = "192.168.0.2:1234"
	r.Header.Set("Origin", "http://127.0.0.1")
	w := httptest.NewRecorder()
	fx.mux.ServeHTTP(w, r)
	if w.Code != http.StatusNotFound || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("non-loopback upload=%d cache=%q, want 404 private", w.Code, w.Header().Get("Cache-Control"))
	}
	// Loopback without a same-origin Origin fails TrustedWrite.
	if w := extMailUploadRequest(fx, created.DraftID, "a.bin", 1, "", strings.NewReader("x"), false); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin upload=%d body=%s, want 403", w.Code, w.Body.String())
	}
	// Only POST is allowed on the attachments route.
	get := mailArchiveRequest(fx.mux, "GET", path, "", true)
	if get.Code != http.StatusMethodNotAllowed || !strings.Contains(get.Header().Get("Allow"), "POST") {
		t.Fatalf("GET upload=%d Allow=%q, want 405 with POST", get.Code, get.Header().Get("Allow"))
	}
}

func TestExtMailThreadPersonQueryParams(t *testing.T) {
	fx := newExtMailFixture(t)
	fx.seedMessage(t, wsmailarchive.Message{
		ExtMsgID: "m-to", FolderExtID: "inbox", FolderRole: "inbox", ThreadRootID: "t-to",
		SortKey: 1000, SenderName: "Bob", SenderEmail: "bob@example.invalid",
		Subject: "To message", RecipientsText: "alice@example.invalid, carol@example.invalid, secret@example.invalid",
		TextMD: "body", PlainFallback: "body", SizeBytes: 10,
		MailMetaJSON: `{"to":["alice@example.invalid"],"cc":["carol@example.invalid"],"bcc":["secret@example.invalid"]}`,
	})
	fx.seedMessage(t, wsmailarchive.Message{
		ExtMsgID: "m-other", FolderExtID: "inbox", FolderRole: "inbox", ThreadRootID: "t-other",
		SortKey: 2000, SenderName: "Heidi", SenderEmail: "heidi@example.invalid",
		Subject: "Other message", RecipientsText: "zoe@example.invalid",
		TextMD: "body", PlainFallback: "body", SizeBytes: 10,
		MailMetaJSON: `{"to":["zoe@example.invalid"]}`,
	})

	// folder_ext_id stays required.
	if w := mailArchiveRequest(fx.mux, "GET", "/api/ext/chat/mail/threads?"+extMailScope()+"&to=alice", "", false); w.Code != http.StatusBadRequest {
		t.Fatalf("missing folder_ext_id=%d body=%s, want 400", w.Code, w.Body.String())
	}

	cases := []struct {
		param string
		want  string
		miss  string
	}{
		{"to=ALICE", "t-to", "t-other"},
		{"cc=CAROL", "t-to", "t-other"},
		{"participant=HEIDI", "t-other", "t-to"},
		{"participant=secret", "", "t-to"},
	}
	for _, tc := range cases {
		list := mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, "GET",
			"/api/ext/chat/mail/threads?"+extMailScope()+"&folder_ext_id=inbox&"+tc.param, "", false), 200)
		raw, _ := json.Marshal(list["threads"])
		if tc.want != "" && !strings.Contains(string(raw), tc.want) {
			t.Fatalf("%s list=%s missing %s", tc.param, raw, tc.want)
		}
		if tc.miss != "" && strings.Contains(string(raw), tc.miss) {
			t.Fatalf("%s list=%s unexpectedly contained %s", tc.param, raw, tc.miss)
		}
		if tc.want == "" && string(raw) != "[]" {
			t.Fatalf("%s list=%s want []", tc.param, raw)
		}
	}

	// Shared extMailThreadQuery applies to thread detail as well.
	detail := mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, "GET",
		"/api/ext/chat/mail/threads/t-to?"+extMailScope()+"&folder_ext_id=inbox&to=alice", "", false), 200)
	if raw, _ := json.Marshal(detail["messages"]); !strings.Contains(string(raw), "m-to") {
		t.Fatalf("detail to=alice=%s want m-to", raw)
	}
	empty := mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, "GET",
		"/api/ext/chat/mail/threads/t-to?"+extMailScope()+"&folder_ext_id=inbox&cc=nobody", "", false), 200)
	if raw, _ := json.Marshal(empty["messages"]); string(raw) != "[]" {
		t.Fatalf("detail cc=nobody=%s want []", raw)
	}
}
