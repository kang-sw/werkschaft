package wsdashboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wschat/mockadapter"
	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Real-demo mail E2E (ticket 261221): the isolated lv4-chat-mail adapter
// runs as a supervisor subprocess against a real mail archive, wired
// exactly like production extension_host.go (RegisterWithMailArchive +
// supervisor mail_archive_stream staging). No live daemon. The fake-
// runtime route tests (ext_mail_routes_test.go) cover HTTP shape; these
// tests drive every mail RPC through the actual adapter over HTTP.

const extMailMockLargeSize = int64(25<<20 + 8191)

type extMailMockFixture struct {
	d          *Daemon
	mux        *http.ServeMux
	ctx        context.Context
	archive    *wsmailarchive.Store
	archiveDir string
}

func (fx *extMailMockFixture) scope() string {
	return "plugin_id=" + chatMockPlugin + "&workspace_id=" + mockadapter.WorkspaceID
}

func (fx *extMailMockFixture) scopeBody(extra string) string {
	return fmt.Sprintf(`{"plugin_id":%q,"workspace_id":%q%s}`, chatMockPlugin, mockadapter.WorkspaceID, extra)
}

func newExtMailMockFixture(t *testing.T) *extMailMockFixture {
	t.Helper()
	d, mux, ctx, _, archive, archiveDir := chatMockSetup(t, "lv4-chat-mail", true)
	fx := &extMailMockFixture{d: d, mux: mux, ctx: ctx, archive: archive, archiveDir: archiveDir}
	if err := d.extSupervisor.Call(ctx, chatMockPlugin, wsext.MethodExtPing, nil, nil); err != nil {
		t.Fatal(err)
	}
	syncBody := fmt.Sprintf(`{"workspace_id":%q,"conversation_ext_id":%q}`, mockadapter.WorkspaceID, mockadapter.ConversationID)
	extChatWant(t, extChatAPIRequest(mux, "POST", chatMockBase+"/sync-now", syncBody), 200)
	// Causal seed gate: the inbox folder must report the seeded mail
	// before any assertion reads threads.
	fx.wait(t, "lv4 mail seed visible", func() (bool, string) {
		f := fx.folderByRole("inbox")
		if f == nil {
			return false, "no inbox folder yet"
		}
		return f.TotalCount == 7, fmt.Sprintf("inbox total=%d", f.TotalCount)
	})
	return fx
}

func (fx *extMailMockFixture) wait(t *testing.T, label string, pred func() (bool, string)) {
	t.Helper()
	wstestutil.Wait(t, label, pred)
}

func (fx *extMailMockFixture) get(t *testing.T, path string) map[string]any {
	t.Helper()
	return mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, "GET", path, "", false), 200)
}

func (fx *extMailMockFixture) post(t *testing.T, path, body string) map[string]any {
	t.Helper()
	return mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, "POST", path, body, true), 200)
}

func (fx *extMailMockFixture) folders(t *testing.T) []wschat.MailFolder {
	t.Helper()
	body := fx.get(t, "/api/ext/chat/mail/folders?"+fx.scope())
	raw, _ := json.Marshal(body["folders"])
	var folders []wschat.MailFolder
	if err := json.Unmarshal(raw, &folders); err != nil {
		t.Fatalf("folders: %v (%s)", err, raw)
	}
	return folders
}

func (fx *extMailMockFixture) folderByID(t *testing.T, id string) *wschat.MailFolder {
	t.Helper()
	folders := fx.folders(t)
	for i := range folders {
		if folders[i].FolderExtID == id {
			return &folders[i]
		}
	}
	return nil
}

func (fx *extMailMockFixture) folderByRole(role string) *wschat.MailFolder {
	folders := fx.foldersNoFatal()
	for i := range folders {
		if folders[i].FolderRole == role {
			return &folders[i]
		}
	}
	return nil
}

func (fx *extMailMockFixture) foldersNoFatal() []wschat.MailFolder {
	w := mailArchiveRequest(fx.mux, "GET", "/api/ext/chat/mail/folders?"+fx.scope(), "", false)
	if w.Code != 200 {
		return nil
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		return nil
	}
	raw, _ := json.Marshal(body["folders"])
	var folders []wschat.MailFolder
	_ = json.Unmarshal(raw, &folders)
	return folders
}

func (fx *extMailMockFixture) threads(t *testing.T, folder, extra string) []wschat.MailThreadSummary {
	t.Helper()
	body := fx.get(t, "/api/ext/chat/mail/threads?"+fx.scope()+"&folder_ext_id="+folder+"&limit=50"+extra)
	return decodeMailSummaries(t, body)
}

func decodeMailSummaries(t *testing.T, body map[string]any) []wschat.MailThreadSummary {
	t.Helper()
	raw, _ := json.Marshal(body["threads"])
	var out []wschat.MailThreadSummary
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("threads: %v (%s)", err, raw)
	}
	return out
}

func (fx *extMailMockFixture) threadDetail(t *testing.T, threadID, folder, extra string) []wschat.MailThreadMessage {
	t.Helper()
	body := fx.get(t, "/api/ext/chat/mail/threads/"+threadID+"?"+fx.scope()+"&folder_ext_id="+folder+extra)
	raw, _ := json.Marshal(body["messages"])
	var out []wschat.MailThreadMessage
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("thread detail: %v (%s)", err, raw)
	}
	return out
}

func mailThreadIDs(threads []wschat.MailThreadSummary) map[string]bool {
	out := map[string]bool{}
	for _, th := range threads {
		out[th.ThreadID] = true
	}
	return out
}

func mailMessagesByID(msgs []wschat.MailThreadMessage) map[string]wschat.MailThreadMessage {
	out := map[string]wschat.MailThreadMessage{}
	for _, m := range msgs {
		out[m.ExtMsgID] = m
	}
	return out
}

func (fx *extMailMockFixture) action(t *testing.T, name, extra string) map[string]any {
	t.Helper()
	return fx.post(t, "/api/ext/chat/mail/actions/"+name, fx.scopeBody(extra))
}

func (fx *extMailMockFixture) blobSHAHex(t *testing.T, sha, extMsgID string) string {
	t.Helper()
	path := "/api/ext/chat/mail/archive/blobs/" + sha + "?plugin_id=" + chatMockPlugin +
		"&workspace_ext_id=" + mockadapter.WorkspaceID + "&ext_msg_id=" + extMsgID
	w := mailArchiveRequest(fx.mux, "GET", path, "", false)
	if w.Code != 200 {
		t.Fatalf("archive blob get = %d body=%s", w.Code, w.Body.String())
	}
	sum := sha256.Sum256(w.Body.Bytes())
	return hex.EncodeToString(sum[:])
}

func TestExtMailMockE2ESeedFiltersHTMLAttachmentsAndTriage(t *testing.T) {
	fx := newExtMailMockFixture(t)

	inbox := fx.folderByRole("inbox")
	if inbox == nil || inbox.TotalCount != 7 || inbox.UnreadCount != 4 {
		t.Fatalf("inbox folder=%+v want total=7 unread=4", inbox)
	}
	if !inbox.Mail || !inbox.MailTriage || !inbox.MailFolders || !inbox.MailHTML {
		t.Fatalf("inbox capability flags=%+v", inbox)
	}
	for _, role := range []string{"sent", "drafts", "archive", "junk", "trash"} {
		if fx.folderByRole(role) == nil {
			t.Fatalf("seeded folder role %q missing", role)
		}
	}

	// Seeded deterministic thread grouping: the Atlas thread groups its
	// three inbox messages under the adapter-provided root.
	threads := fx.threads(t, "mock-inbox", "")
	ids := mailThreadIDs(threads)
	for _, want := range []string{"mock-mail-atlas-1", "mock-mail-1", "mock-mail-report", "mock-mail-large", "mock-mail-sharelink"} {
		if !ids[want] {
			t.Fatalf("inbox threads=%v missing %s", ids, want)
		}
	}
	atlas := fx.threadDetail(t, "mock-mail-atlas-1", "mock-inbox", "")
	if len(atlas) != 3 {
		t.Fatalf("atlas thread messages=%d want 3", len(atlas))
	}
	byID := mailMessagesByID(atlas)
	root := byID["mock-mail-atlas-1"]
	if root.ExtMsgID == "" {
		t.Fatalf("atlas detail=%v", byID)
	}
	// HTML sanitization + blocked external images (real ingest path).
	html := root.BodyHTMLSanitized
	if !strings.Contains(html, "data-blocked-src") || strings.Contains(html, "<script") ||
		strings.Contains(html, " src=") || strings.Contains(html, "alert(") {
		t.Fatalf("unsanitized html leaked: %q", html)
	}
	if len(root.BlockedImages) != 1 || root.BlockedImages[0].OriginalURL != "https://cdn.example.invalid/atlas/launch-chart.png" {
		t.Fatalf("blocked images=%+v", root.BlockedImages)
	}
	if root.MailMeta != nil && root.MailMeta.BodyHTML != "" {
		t.Fatalf("raw body_html leaked in mail_meta")
	}

	// Filters over the seeded set.
	if got := mailThreadIDs(fx.threads(t, "mock-inbox", "&unread_only=true")); !got["mock-mail-report"] || !got["mock-mail-large"] || !got["mock-mail-atlas-1"] || got["mock-mail-sharelink"] {
		t.Fatalf("unread_only=%v", got)
	}
	if got := mailThreadIDs(fx.threads(t, "mock-inbox", "&has_attachment=true")); len(got) != 3 || !got["mock-mail-report"] || !got["mock-mail-large"] || !got["mock-mail-sharelink"] {
		t.Fatalf("has_attachment=%v want report+large+sharelink", got)
	}
	if got := mailThreadIDs(fx.threads(t, "mock-inbox", "&starred_only=true")); len(got) != 1 || !got["mock-mail-atlas-1"] {
		t.Fatalf("starred_only=%v want atlas only", got)
	}
	if got := fx.threads(t, "mock-inbox", "&subject="+"Q3%20operations%20report"); len(got) != 1 || got[0].ThreadID != "mock-mail-report" {
		t.Fatalf("subject filter=%v", got)
	}
	if got := fx.threads(t, "mock-inbox", "&query=Board%20pack"); len(got) != 1 || got[0].ThreadID != "mock-mail-large" {
		t.Fatalf("query filter=%v", got)
	}

	// Regular streamed >25MiB attachment: unknown-size/hash prepare,
	// authoritative commit; retained bytes readable over HTTP.
	large := mailMessagesByID(fx.threadDetail(t, "mock-mail-large", "mock-inbox", ""))["mock-mail-large"]
	if len(large.Attachments) != 1 {
		t.Fatalf("large attachments=%v", large.Attachments)
	}
	att := large.Attachments[0]
	if att.Filename != "board-pack-scan.bin" || att.SizeBytes != extMailMockLargeSize || att.SizeBytes <= 25<<20 {
		t.Fatalf("large attachment=%+v", att)
	}
	if len(att.SHA256) != 64 || att.ExtRef != "mailarchive:"+att.SHA256 {
		t.Fatalf("large attachment identity=%+v", att)
	}
	if got := fx.blobSHAHex(t, att.SHA256, "mock-mail-large"); got != att.SHA256 {
		t.Fatalf("retained large bytes hash=%s want %s", got, att.SHA256)
	}
	largeSHA := att.SHA256

	// External large-file link: metadata only, never fetched/stored.
	share := mailMessagesByID(fx.threadDetail(t, "mock-mail-sharelink", "mock-inbox", ""))["mock-mail-sharelink"]
	if len(share.Attachments) != 1 {
		t.Fatalf("sharelink attachments=%v", share.Attachments)
	}
	ext := share.Attachments[0]
	if !ext.ExternalLink || ext.SHA256 != "" || ext.BlobID != "" ||
		ext.URL != "https://files.example.invalid/atlas/launch-recording.mp4" ||
		ext.ExtRef != "https://files.example.invalid/atlas/launch-recording.mp4" {
		t.Fatalf("external link attachment=%+v want metadata only", ext)
	}

	// mail/mark_read + mail/star (actual RPCs through the demo adapter).
	fx.action(t, "mark-read", `,"ext_msg_ids":["mock-mail-report"],"unread":false`)
	got := mailMessagesByID(fx.threadDetail(t, "mock-mail-report", "mock-inbox", ""))["mock-mail-report"]
	if got.IsUnread {
		t.Fatalf("report still unread after mark_read: %+v", got)
	}
	fx.action(t, "star", `,"ext_msg_ids":["mock-mail-report"],"starred":true`)
	got = mailMessagesByID(fx.threadDetail(t, "mock-mail-report", "mock-inbox", ""))["mock-mail-report"]
	if !got.IsStarred {
		t.Fatalf("report not starred: %+v", got)
	}

	// mail/folder_create surfaces the adapter-assigned folder; move into it.
	created := fx.action(t, "folder-create", `,"name":"Proj X"`)
	customID, _ := created["folder_ext_id"].(string)
	if customID != "mock-custom-1" {
		t.Fatalf("folder-create=%v want mock-custom-1", created)
	}
	fx.action(t, "move", `,"ext_msg_ids":["mock-mail-report"],"target_folder_ext_id":"`+customID+`"`)
	moved := mailMessagesByID(fx.threadDetail(t, "mock-mail-report", customID, ""))["mock-mail-report"]
	if moved.ExtMsgID == "" || moved.IsUnread || !moved.IsStarred {
		t.Fatalf("moved report=%+v want present, read, starred", moved)
	}
	if got := mailThreadIDs(fx.threads(t, "mock-inbox", "&has_attachment=true")); got["mock-mail-report"] {
		t.Fatalf("report still in inbox after move: %v", got)
	}

	// mail/spam routes to the junk-role folder.
	fx.action(t, "spam", `,"ext_msg_ids":["mock-mail-sharelink"],"is_spam":true`)
	junked := mailMessagesByID(fx.threadDetail(t, "mock-mail-sharelink", "mock-junk", ""))["mock-mail-sharelink"]
	if junked.ExtMsgID == "" || junked.FolderRole != "junk" {
		t.Fatalf("spammed sharelink=%+v want live in junk", junked)
	}

	// Soft delete: live Trash, server_state stays live.
	fx.action(t, "delete", `,"ext_msg_ids":["mock-mail-atlas-2"],"permanent":false`)
	trashed := mailMessagesByID(fx.threadDetail(t, "mock-mail-atlas-1", "mock-trash", ""))["mock-mail-atlas-2"]
	if trashed.ExtMsgID == "" || trashed.ServerState != wsmailarchive.ServerStateLive || trashed.FolderRole != "trash" {
		t.Fatalf("soft-deleted atlas-2=%+v want live trash copy", trashed)
	}
	if msgs := fx.threadDetail(t, "mock-mail-atlas-1", "mock-inbox", ""); len(msgs) != 2 {
		t.Fatalf("inbox atlas after soft delete=%d want 2", len(msgs))
	}

	// Permanent delete: live row gone, retained deleted_on_server copy.
	fx.action(t, "delete", `,"ext_msg_ids":["mock-mail-archive-1"],"permanent":true`)
	if got := fx.threads(t, "mock-archive", "&server_state=live"); len(got) != 0 {
		t.Fatalf("archive live threads after permanent delete=%v want []", got)
	}
	deletedThreads := fx.threads(t, "mock-archive", "&server_state=deleted_on_server")
	if !mailThreadIDs(deletedThreads)["mock-mail-archive-1"] {
		t.Fatalf("deleted_on_server threads=%v want retained archive-1", mailThreadIDs(deletedThreads))
	}
	retained := mailMessagesByID(fx.threadDetail(t, "mock-mail-archive-1", "mock-archive", "&server_state=deleted_on_server"))["mock-mail-archive-1"]
	if retained.ServerState != wsmailarchive.ServerStateDeleted || retained.Subject != "FY24 audit confirmation" {
		t.Fatalf("retained permanent-delete copy=%+v", retained)
	}

	// mail/folder_empty is denied for non-trash/junk folders with no
	// state change.
	before := fx.folderByID(t, "mock-inbox")
	if w := mailArchiveRequest(fx.mux, "POST", "/api/ext/chat/mail/actions/folder-empty", fx.scopeBody(`,"folder_ext_id":"mock-inbox"`), true); w.Code != 400 {
		t.Fatalf("folder-empty inbox=%d body=%s want 400", w.Code, w.Body.String())
	}
	if after := fx.folderByID(t, "mock-inbox"); after.TotalCount != before.TotalCount {
		t.Fatalf("denied folder-empty changed inbox: before=%d after=%d", before.TotalCount, after.TotalCount)
	}

	// Soft-delete the large message, empty Trash, and confirm the
	// retained payload (incl. the >25MiB bytes) survives in the archive.
	fx.action(t, "delete", `,"ext_msg_ids":["mock-mail-large"],"permanent":false`)
	if got := mailThreadIDs(fx.threads(t, "mock-trash", "&server_state=live")); !got["mock-mail-large"] {
		t.Fatalf("trash threads=%v want large present before empty", got)
	}
	fx.action(t, "folder-empty", `,"folder_ext_id":"mock-junk"`)
	if got := fx.threads(t, "mock-junk", "&server_state=live"); len(got) != 0 {
		t.Fatalf("junk live after empty=%v want []", got)
	}
	if got := mailThreadIDs(fx.threads(t, "mock-junk", "&server_state=deleted_on_server")); !got["mock-mail-junk-1"] || !got["mock-mail-sharelink"] {
		t.Fatalf("junk retained=%v want junk-1+sharelink retained", got)
	}
	fx.action(t, "folder-empty", `,"folder_ext_id":"mock-trash"`)
	if got := fx.threads(t, "mock-trash", "&server_state=live"); len(got) != 0 {
		t.Fatalf("trash live after empty=%v want []", got)
	}
	retainedTrash := fx.threadDetail(t, "mock-mail-large", "mock-trash", "&server_state=deleted_on_server")
	lg := mailMessagesByID(retainedTrash)["mock-mail-large"]
	if lg.ServerState != wsmailarchive.ServerStateDeleted || len(lg.Attachments) != 1 || lg.Attachments[0].SHA256 != largeSHA {
		t.Fatalf("retained large after trash empty=%+v", lg)
	}
	if got := fx.blobSHAHex(t, largeSHA, "mock-mail-large"); got != largeSHA {
		t.Fatalf("large bytes after trash empty hash=%s want %s", got, largeSHA)
	}

	// Final folder counts reflect every action (no stale state).
	final := fx.folderByID(t, "mock-inbox")
	if final == nil || final.TotalCount != 3 || final.UnreadCount != 1 {
		t.Fatalf("final inbox=%+v want total=3 unread=1", final)
	}
}

func TestExtMailMockE2EBackfillNoStaleState(t *testing.T) {
	fx := newExtMailMockFixture(t)
	ctx := fx.ctx

	if got := fx.threads(t, "mock-inbox", "&subject=Prior%20week%20status"); len(got) != 0 {
		t.Fatalf("backfill-only message visible before backfill: %v", got)
	}
	startBody := fmt.Sprintf(`{"plugin_id":%q,"workspace_ext_id":%q,"folder_ext_id":"mock-inbox"}`, chatMockPlugin, mockadapter.WorkspaceID)
	fx.post(t, "/api/ext/chat/mail/archive/backfill/start", startBody)
	folder := wsmailarchive.Folder{PluginID: chatMockPlugin, WorkspaceExtID: mockadapter.WorkspaceID, FolderExtID: "mock-inbox"}
	fx.wait(t, "inbox backfill completed", func() (bool, string) {
		st, found, err := fx.d.extMailBackfill.Status(ctx, folder)
		if err != nil || !found {
			return false, fmt.Sprintf("found=%v err=%v", found, err)
		}
		return st.Status == wsmailarchive.BackfillStatusCompleted, fmt.Sprintf("status=%q fetched=%d", st.Status, st.FetchedCount)
	})
	if got := fx.threads(t, "mock-inbox", "&subject=Prior%20week%20status"); len(got) != 1 {
		t.Fatalf("backfilled old-1 threads=%v want 1", got)
	}
	if got := fx.threads(t, "mock-inbox", "&subject=Prior%20week%20notes"); len(got) != 1 {
		t.Fatalf("backfilled old-2 threads=%v want 1", got)
	}

	// Move a backfilled message, then re-run backfill + sync: the moved
	// message must stay moved (no stale resurrection from any source).
	fx.action(t, "move", `,"ext_msg_ids":["mock-mail-old-1"],"target_folder_ext_id":"mock-archive"`)
	syncBody := fmt.Sprintf(`{"workspace_id":%q,"conversation_ext_id":"mock-inbox"}`, mockadapter.WorkspaceID)
	extChatWant(t, extChatAPIRequest(fx.mux, "POST", chatMockBase+"/sync-now", syncBody), 200)
	// A fresh history fetch after the move delivers nothing (the
	// adapter pool is exhausted and the moved message stays moved);
	// the durable backfill state remains completed.
	fetched, err := fx.d.extChat.HistoryFetch(ctx, chatMockPlugin, wsext.HistoryFetchParams{
		WorkspaceID: mockadapter.WorkspaceID, ConversationExtID: "mock-inbox", Direction: "older", Limit: 10,
	})
	if err != nil || fetched.Fetched != 0 {
		t.Fatalf("post-move history fetch=%+v err=%v want fetched=0", fetched, err)
	}
	if st, found, err := fx.d.extMailBackfill.Status(ctx, folder); err != nil || !found || st.Status != wsmailarchive.BackfillStatusCompleted {
		t.Fatalf("backfill state after move=%+v found=%v err=%v want completed", st, found, err)
	}
	if got := fx.threads(t, "mock-inbox", "&subject=Prior%20week%20status"); len(got) != 0 {
		t.Fatalf("moved old-1 resurrected in inbox: %v", got)
	}
	if got := fx.threads(t, "mock-archive", "&subject=Prior%20week%20status"); len(got) != 1 {
		t.Fatalf("moved old-1 in archive=%v want 1", got)
	}
	final := fx.folderByID(t, "mock-inbox")
	if final == nil || final.TotalCount != 8 {
		t.Fatalf("inbox after backfill+move=%+v want total=8 (7 seed + old-2)", final)
	}
}

func TestExtMailMockE2ELinkedDraftLifecycleAndLargeSend(t *testing.T) {
	fx := newExtMailMockFixture(t)
	ctx := fx.ctx
	server := httptest.NewServer(fx.mux)
	defer server.Close()
	lines, stop := extChatOpenStream(t, server, "/api/ext/chat/events?plugin_id="+chatMockPlugin)
	defer stop()

	sentBefore := fx.folderByID(t, "mock-sent")
	if sentBefore == nil || sentBefore.TotalCount != 1 {
		t.Fatalf("sent before=%+v want total=1", sentBefore)
	}

	// AI-linked draft, focus requested: SSE carries focus_mode and the
	// draft is pending — never auto-sent.
	reqCreated, err := fx.d.extChat.CreateLinkedMailDraft(ctx, wschat.CreateLinkedMailDraftInput{
		AllowedPlugins: []string{chatMockPlugin}, PluginID: chatMockPlugin, WorkspaceID: mockadapter.WorkspaceID,
		SessionKey: "sess-e2e-mail", Subject: "Requested draft", Body: "ai requested body token",
		To: []string{"reader@example.invalid"}, FocusMode: wschat.MailDraftFocusRequested,
	})
	if err != nil {
		t.Fatalf("CreateLinkedMailDraft requested: %v", err)
	}
	reqID := reqCreated.Draft.DraftID
	event := chatMockEvent(t, lines, "mail.draft.created")
	rawEvent, _ := json.Marshal(event.Payload)
	var eventMap map[string]any
	if err := json.Unmarshal(rawEvent, &eventMap); err != nil {
		t.Fatalf("SSE payload decode: %v", err)
	}
	if eventMap["draft_id"] != reqID || eventMap["focus_mode"] != "requested" {
		t.Fatalf("requested SSE payload=%s", rawEvent)
	}
	if strings.Contains(string(rawEvent), "ai requested body token") || strings.Contains(string(rawEvent), "sess-e2e-mail") {
		t.Fatalf("SSE leaked draft content/session: %s", rawEvent)
	}
	if got := fx.folderByID(t, "mock-sent"); got.TotalCount != sentBefore.TotalCount {
		t.Fatalf("AI create auto-sent: sent total=%d want %d", got.TotalCount, sentBefore.TotalCount)
	}

	// Background focus: quiet tab posture over SSE.
	bgCreated, err := fx.d.extChat.CreateLinkedMailDraft(ctx, wschat.CreateLinkedMailDraftInput{
		AllowedPlugins: []string{chatMockPlugin}, PluginID: chatMockPlugin, WorkspaceID: mockadapter.WorkspaceID,
		SessionKey: "sess-e2e-mail", Subject: "Background draft", Body: "ai background body",
		To: []string{"reader@example.invalid"}, FocusMode: wschat.MailDraftFocusBackground,
	})
	if err != nil {
		t.Fatalf("CreateLinkedMailDraft background: %v", err)
	}
	event = chatMockEvent(t, lines, "mail.draft.created")
	rawEvent, _ = json.Marshal(event.Payload)
	eventMap = nil
	if err := json.Unmarshal(rawEvent, &eventMap); err != nil {
		t.Fatalf("SSE payload decode: %v", err)
	}
	if eventMap["draft_id"] != bgCreated.Draft.DraftID || eventMap["focus_mode"] != "background" || eventMap["has_notice_dot"] != true {
		t.Fatalf("background SSE payload=%s", rawEvent)
	}

	// Conflict cases on the requested draft: human edit wins the
	// revision; stale AI edit and stale apply conflict; human content
	// is never overwritten.
	scope := fmt.Sprintf(`{"plugin_id":%q,"workspace_id":%q,"expected_revision":%d`, chatMockPlugin, mockadapter.WorkspaceID, 1)
	patchW := mailArchiveRequest(fx.mux, "PATCH", "/api/ext/chat/mail/drafts/"+reqID, scope+`,"body":"human owner rewrite"}`, true)
	if patchW.Code != 200 {
		t.Fatalf("human patch=%d body=%s", patchW.Code, patchW.Body.String())
	}
	humanView := decodeDraftView(t, mailArchiveWantJSON(t, patchW, 200))
	if humanView.Revision != 2 || humanView.Body != "human owner rewrite" {
		t.Fatalf("human view=%+v want rev2 rewrite", humanView)
	}
	if _, err := fx.d.extChat.ProposeMailDraftEdit(ctx, wschat.ProposeMailDraftEditInput{
		AllowedPlugins: []string{chatMockPlugin}, PluginID: chatMockPlugin, WorkspaceID: mockadapter.WorkspaceID,
		SessionKey: "sess-e2e-mail", DraftID: reqID, ExpectedRevision: 1, Body: strPtr("stale ai overwrite"),
	}); err == nil {
		t.Fatal("stale AI edit unexpectedly succeeded")
	}
	proposed, err := fx.d.extChat.ProposeMailDraftEdit(ctx, wschat.ProposeMailDraftEditInput{
		AllowedPlugins: []string{chatMockPlugin}, PluginID: chatMockPlugin, WorkspaceID: mockadapter.WorkspaceID,
		SessionKey: "sess-e2e-mail", DraftID: reqID, ExpectedRevision: 2, Body: strPtr("ai rewrite"),
	})
	if err != nil || proposed.DirectFill || !proposed.Draft.HasPendingAI {
		t.Fatalf("pending propose=%+v err=%v want pending diff", proposed, err)
	}
	staleApply := mailArchiveRequest(fx.mux, "POST", "/api/ext/chat/mail/drafts/"+reqID+"/apply-diff",
		fmt.Sprintf(`{"plugin_id":%q,"workspace_id":%q,"expected_revision":2}`, chatMockPlugin, mockadapter.WorkspaceID), true)
	if staleApply.Code != 409 {
		t.Fatalf("stale apply=%d body=%s want 409", staleApply.Code, staleApply.Body.String())
	}
	current, err := fx.d.extChat.GetMailDraft(ctx, chatMockPlugin, mockadapter.WorkspaceID, reqID)
	if err != nil || current.Body != "human owner rewrite" || current.PendingAI == nil {
		t.Fatalf("current after conflicts=%+v err=%v want human intact + pending", current, err)
	}

	// Human-owner send of a draft carrying the seeded >25MiB payload:
	// exact archive ref in the sent record, no host staging path leak.
	large := mailMessagesByID(fx.threadDetail(t, "mock-mail-large", "mock-inbox", ""))["mock-mail-large"]
	if len(large.Attachments) != 1 || large.Attachments[0].SHA256 == "" {
		t.Fatalf("large seed attachment=%v", large.Attachments)
	}
	largeSHA := large.Attachments[0].SHA256
	sendDraft := mailArchiveWantJSON(t, mailArchiveRequest(fx.mux, "POST", "/api/ext/chat/mail/drafts",
		fx.scopeBody(fmt.Sprintf(`,"subject":"Board pack resend","body":"resending the board pack","to":["reader@example.invalid"],"attachments":[{"sha256":%q,"filename":"board-pack-scan.bin","mime":"application/octet-stream","size_bytes":%d}]`, largeSHA, extMailMockLargeSize)), true), 201)
	// scopeBody lacks expected_revision (create needs none); decode draft.
	sendView := decodeDraftView(t, sendDraft)
	sendBody := fmt.Sprintf(`{"plugin_id":%q,"workspace_id":%q,"expected_revision":%d}`, chatMockPlugin, mockadapter.WorkspaceID, sendView.Revision)
	sendW := mailArchiveRequest(fx.mux, "POST", "/api/ext/chat/mail/drafts/"+sendView.DraftID+"/send", sendBody, true)
	if sendW.Code != 200 {
		t.Fatalf("human send=%d body=%s", sendW.Code, sendW.Body.String())
	}
	sendRaw := sendW.Body.String()
	for _, leaked := range []string{fx.archiveDir, fx.d.extCache.Dir(), "mail-archive-staging"} {
		if strings.Contains(sendRaw, leaked) {
			t.Fatalf("send response leaked host path %q: %s", leaked, sendRaw)
		}
	}
	var sendResult struct {
		ExtMsgID string `json:"ext_msg_id"`
	}
	if err := json.Unmarshal(sendW.Body.Bytes(), &sendResult); err != nil || sendResult.ExtMsgID == "" {
		t.Fatalf("send result=%s err=%v", sendRaw, err)
	}
	// The streamed send echoes on the next sync of the sent folder.
	syncSent := fmt.Sprintf(`{"workspace_id":%q,"conversation_ext_id":"mock-sent"}`, mockadapter.WorkspaceID)
	extChatWant(t, extChatAPIRequest(fx.mux, "POST", chatMockBase+"/sync-now", syncSent), 200)
	var sentMsg *wschat.MailThreadMessage
	fx.wait(t, "sent large echo visible", func() (bool, string) {
		threads := fx.threadsNoFatal2("mock-sent", "&subject=Board%20pack%20resend")
		if len(threads) != 1 {
			return false, fmt.Sprintf("sent threads=%v", threads)
		}
		msgs := fx.threadDetailNoFatal(threads[0].ThreadID, "mock-sent")
		for i := range msgs {
			if msgs[i].ExtMsgID == sendResult.ExtMsgID {
				sentMsg = &msgs[i]
				return true, ""
			}
		}
		return false, fmt.Sprintf("sent detail ids=%v want %s", mailMessagesByID(msgs), sendResult.ExtMsgID)
	})
	if sentMsg == nil || len(sentMsg.Attachments) != 1 ||
		sentMsg.Attachments[0].SHA256 != largeSHA || sentMsg.Attachments[0].ExtRef != "mailarchive:"+largeSHA ||
		sentMsg.Attachments[0].SizeBytes != extMailMockLargeSize {
		t.Fatalf("sent large message=%+v want exact archive ref %s", sentMsg, largeSHA)
	}
	// The background AI draft was never auto-sent.
	if _, err := fx.d.extChat.GetMailDraft(ctx, chatMockPlugin, mockadapter.WorkspaceID, bgCreated.Draft.DraftID); err != nil {
		t.Fatalf("background draft missing after sends: %v", err)
	}
}

func decodeDraftView(t *testing.T, body map[string]any) wschat.MailDraftView {
	t.Helper()
	raw, _ := json.Marshal(body["draft"])
	var view wschat.MailDraftView
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatalf("draft view: %v (%s)", err, raw)
	}
	return view
}

func (fx *extMailMockFixture) threadsNoFatal2(folder, extra string) []wschat.MailThreadSummary {
	w := mailArchiveRequest(fx.mux, "GET", "/api/ext/chat/mail/threads?"+fx.scope()+"&folder_ext_id="+folder+"&limit=50"+extra, "", false)
	if w.Code != 200 {
		return nil
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		return nil
	}
	raw, _ := json.Marshal(body["threads"])
	var out []wschat.MailThreadSummary
	_ = json.Unmarshal(raw, &out)
	return out
}

func (fx *extMailMockFixture) threadDetailNoFatal(threadID, folder string) []wschat.MailThreadMessage {
	w := mailArchiveRequest(fx.mux, "GET", "/api/ext/chat/mail/threads/"+threadID+"?"+fx.scope()+"&folder_ext_id="+folder, "", false)
	if w.Code != 200 {
		return nil
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		return nil
	}
	raw, _ := json.Marshal(body["messages"])
	var out []wschat.MailThreadMessage
	_ = json.Unmarshal(raw, &out)
	return out
}
