package mockadapter

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsext"
)

func startMailFixture(t *testing.T, stream bool) *fixtureHost {
	t.Helper()
	h := startFixture(t, Options{Scenario: "lv4-chat-mail", Seed: 42})
	params := object{"protocol": wsext.ProtocolV1}
	if stream {
		params["host_capabilities"] = []string{wsext.CapabilityMailArchiveStream}
	}
	frame := h.ok("ext/initialize", params)
	var result wsext.InitializeResult
	if err := json.Unmarshal(frame.Result, &result); err != nil {
		t.Fatal(err)
	}
	for _, cap := range []string{"mail", "mail_triage", "mail_folders", "mail_html", "mail_archive_stream", "sync_backfill"} {
		found := false
		for _, got := range result.Capabilities {
			if got == cap {
				found = true
			}
		}
		if !found {
			t.Fatalf("lv4 capabilities %v missing %s", result.Capabilities, cap)
		}
	}
	return h
}

func mailInitializeFrame(t *testing.T, h *fixtureHost, params object) wsext.InitializeResult {
	t.Helper()
	frame := h.ok("ext/initialize", params)
	var result wsext.InitializeResult
	if err := json.Unmarshal(frame.Result, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func (h *fixtureHost) mailParams(extra object) object {
	params := object{"workspace_id": WorkspaceID}
	for k, v := range extra {
		params[k] = v
	}
	return params
}

func latestMailRecord(records []wsext.CacheUpsertRecord, conv, id string) (map[string]any, bool, bool) {
	var data map[string]any
	tombstone := false
	found := false
	for _, r := range records {
		if r.Type != "chat.message" {
			continue
		}
		if r.Key["conv_id"] != conv || r.Key["ext_msg_id"] != id {
			continue
		}
		data, tombstone, found = r.Data, r.Tombstone, true
	}
	return data, tombstone, found
}

func mailAttachments(t *testing.T, data map[string]any) []map[string]any {
	t.Helper()
	raw, ok := data["attachments"].([]any)
	if !ok {
		t.Fatalf("attachments missing in %v", data)
	}
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		obj, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("attachment is not an object: %v", item)
		}
		out = append(out, obj)
	}
	return out
}

func mailMeta(t *testing.T, data map[string]any) map[string]any {
	t.Helper()
	meta, ok := data["mail_meta"].(map[string]any)
	if !ok {
		t.Fatalf("mail_meta missing in %v", data)
	}
	return meta
}

func wantSmallBlobID(data []byte) string {
	sum := sha256.Sum256(data)
	return "fixtureblob" + hex.EncodeToString(sum[:])[:16]
}

func orderIndexFrom(h *fixtureHost, event string, from int) int {
	for i := from; i < len(h.order); i++ {
		if h.order[i] == event {
			return i
		}
	}
	return -1
}

func assertOrderBefore(t *testing.T, h *fixtureHost, first, second string) {
	t.Helper()
	i := orderIndexFrom(h, first, 0)
	j := orderIndexFrom(h, second, 0)
	if i < 0 || j < 0 || i >= j {
		t.Fatalf("order: %q at %d, %q at %d (order=%v)", first, i, second, j, h.order)
	}
}

func assertNoStagingLeak(t *testing.T, h *fixtureHost, extra ...string) {
	t.Helper()
	encoded, err := json.Marshal(h.records)
	if err != nil {
		t.Fatal(err)
	}
	text := string(encoded)
	if strings.Contains(text, ".part") {
		t.Fatalf("staging path leaked into records: %.200s", text)
	}
	for _, p := range append(append([]string{}, h.mailPreparePth...), extra...) {
		if p != "" && strings.Contains(text, p) {
			t.Fatalf("staging path %q leaked into records", p)
		}
	}
}

func TestMailSeedLegacyHostFoldersThreadsAndBlockedHTML(t *testing.T) {
	h := startFixture(t, Options{Scenario: "lv4-chat-mail", Seed: 42})
	// Legacy initialize: no host_capabilities at all.
	result := mailInitializeFrame(t, h, object{"protocol": wsext.ProtocolV1})
	_ = result
	h.ok("sync/now", object{})

	roles := map[string]string{}
	for _, r := range h.records {
		if r.Type == "chat.conversation" && r.Data["kind"] == "mail_folder" {
			conv, _ := r.Key["conv_id"].(string)
			role, _ := r.Data["folder_role"].(string)
			roles[conv] = role
		}
	}
	for conv, role := range map[string]string{
		"mock-inbox": "inbox", "mock-sent": "sent", "mock-drafts": "drafts", "mock-trash": "trash",
		"mock-other": "", "mock-archive": "archive", "mock-junk": "junk", "mock-proj-atlas": "",
	} {
		if roles[conv] != role {
			t.Fatalf("folder %s role = %q, want %q (all %v)", conv, roles[conv], role, roles)
		}
	}
	if roles["mock-proj-atlas-briefs"] != "" {
		t.Fatalf("custom subfolder missing: %v", roles)
	}

	// mock-mail-1 seed record is unchanged for old clients.
	data, tombstone, found := latestMailRecord(h.records, "mock-inbox", "mock-mail-1")
	if !found || tombstone {
		t.Fatal("mock-mail-1 missing or tombstoned at seed")
	}
	if data["text_md"] != "Mock mail body" {
		t.Fatalf("mock-mail-1 text = %v", data["text_md"])
	}
	meta := mailMeta(t, data)
	if meta["subject"] != "Mock mail subject" {
		t.Fatalf("mock-mail-1 subject = %v", meta["subject"])
	}
	if _, hasAttachments := data["attachments"]; hasAttachments {
		t.Fatalf("mock-mail-1 gained attachments: %v", data)
	}

	// Atlas thread: three messages rooted at the first, HTML carrying a
	// blocked remote image for the host sanitizer to rewrite.
	for _, id := range []string{"mock-mail-atlas-1", "mock-mail-atlas-2", "mock-mail-atlas-3"} {
		d, _, ok := latestMailRecord(h.records, "mock-inbox", id)
		if !ok {
			t.Fatalf("thread message %s missing", id)
		}
		if d["thread_root_id"] != "mock-mail-atlas-1" {
			t.Fatalf("%s thread_root_id = %v", id, d["thread_root_id"])
		}
	}
	atlas1, _, _ := latestMailRecord(h.records, "mock-inbox", "mock-mail-atlas-1")
	html, _ := mailMeta(t, atlas1)["body_html"].(string)
	if !strings.Contains(html, `https://cdn.example.invalid/atlas/launch-chart.png`) || !strings.Contains(html, "<script>") {
		t.Fatalf("blocked-image HTML fixture missing: %q", html)
	}
	atlas2, _, _ := latestMailRecord(h.records, "mock-inbox", "mock-mail-atlas-2")
	if mailMeta(t, atlas2)["in_reply_to"] != "mock-mail-atlas-1" {
		t.Fatalf("atlas-2 in_reply_to = %v", mailMeta(t, atlas2)["in_reply_to"])
	}

	// Representable small regular attachment stays a lazy legacy ref.
	report, _, found := latestMailRecord(h.records, "mock-inbox", "mock-mail-report")
	if !found {
		t.Fatal("small attachment message missing")
	}
	atts := mailAttachments(t, report)
	if len(atts) != 1 || atts[0]["ext_ref"] != "mock:mail-report" {
		t.Fatalf("small attachment = %v", atts)
	}
	if atts[0]["size_bytes"] != float64(len(mockSmallMailAttachmentBytes(42))) {
		t.Fatalf("small attachment size = %v", atts[0]["size_bytes"])
	}
	if _, hasSHA := atts[0]["sha256"]; hasSHA {
		t.Fatalf("legacy attachment claims a streamed sha: %v", atts[0])
	}

	// External large-file link is metadata only.
	link, _, found := latestMailRecord(h.records, "mock-inbox", "mock-mail-sharelink")
	if !found {
		t.Fatal("external link message missing")
	}
	latts := mailAttachments(t, link)
	if len(latts) != 1 || latts[0]["external_link"] != true || latts[0]["url"] != "https://files.example.invalid/atlas/launch-recording.mp4" {
		t.Fatalf("external attachment = %v", latts)
	}

	// The oversized regular fixture is withheld on a legacy host and no
	// staging RPC of either flavour reached this host during seed.
	if _, _, found := latestMailRecord(h.records, "mock-inbox", "mock-mail-large"); found {
		t.Fatal("large mail fixture seeded on a legacy host")
	}
	if len(h.mailPrepares) != 0 || len(h.mailCommits) != 0 || h.legacyPrepares != 0 {
		t.Fatalf("legacy host received staging calls: mail=%d legacy=%d", len(h.mailPrepares), h.legacyPrepares)
	}
	assertNoStagingLeak(t, h)

	// Second sync is a no-op (delta barrier, no stale replay).
	n := len(h.records)
	h.ok("sync/now", object{})
	if len(h.records) != n {
		t.Fatal("second sync rewrote cache")
	}
}

func TestMailStreamLargeAttachmentSeedUnknownLengthAndHash(t *testing.T) {
	h := startMailFixture(t, true)
	h.ok("sync/now", object{})

	if len(h.mailPrepares) != 1 || len(h.mailCommits) != 1 {
		t.Fatalf("mail staging calls prepare=%d commit=%d, want 1/1", len(h.mailPrepares), len(h.mailCommits))
	}
	prep := h.mailPrepares[0]
	if prep.ExpectedSizeBytes != nil || prep.ExpectedSHA256 != "" {
		t.Fatalf("prepare supplied upfront expectations: %+v", prep)
	}
	if prep.WorkspaceExtID != WorkspaceID || prep.ExtMsgID != "mock-mail-large" {
		t.Fatalf("prepare scope = %+v", prep)
	}
	commit := h.mailCommits[0]
	if commit.SizeBytes != largeMailAttachmentSize || commit.SizeBytes <= 25<<20 {
		t.Fatalf("committed size = %d, want >25MiB (%d)", commit.SizeBytes, largeMailAttachmentSize)
	}
	if commit.ExtMsgID != "mock-mail-large" {
		t.Fatalf("commit scope = %+v", commit)
	}

	data, _, found := latestMailRecord(h.records, "mock-inbox", "mock-mail-large")
	if !found {
		t.Fatal("large mail message missing after streamed seed")
	}
	atts := mailAttachments(t, data)
	if len(atts) != 1 {
		t.Fatalf("large attachments = %v", atts)
	}
	att := atts[0]
	if att["ext_ref"] != "mailarchive:"+commit.SHA256 || att["sha256"] != commit.SHA256 {
		t.Fatalf("large attachment identity = %v, commit sha %s", att, commit.SHA256)
	}
	if att["size_bytes"] != float64(commit.SizeBytes) {
		t.Fatalf("large attachment size = %v, want %d", att["size_bytes"], commit.SizeBytes)
	}
	if _, hasBlob := att["blob_id"]; hasBlob {
		t.Fatalf("streamed attachment carries blob_id: %v", att)
	}
	// The regular small payload is staged through the legacy blob path
	// before its seed upsert on this archive-enabled host, and the
	// record exposes the staged BlobID rather than the lazy ext_ref
	// (the archive import rejects uncached ext_ref-only attachments).
	if h.legacyPrepares != 1 {
		t.Fatalf("legacy prepares after stream seed = %d, want 1", h.legacyPrepares)
	}
	report, _, found := latestMailRecord(h.records, "mock-inbox", "mock-mail-report")
	if !found {
		t.Fatal("small mail message missing after streamed seed")
	}
	ratts := mailAttachments(t, report)
	wantBlob := wantSmallBlobID(mockSmallMailAttachmentBytes(42))
	if len(ratts) != 1 || ratts[0]["blob_id"] != wantBlob || ratts[0]["ext_ref"] != "blob:"+wantBlob {
		t.Fatalf("small attachment after stream seed = %v, want blob %s", ratts, wantBlob)
	}
	if ratts[0]["size_bytes"] != float64(len(mockSmallMailAttachmentBytes(42))) {
		t.Fatalf("small attachment size = %v", ratts[0]["size_bytes"])
	}
	if _, hasSHA := ratts[0]["sha256"]; hasSHA {
		t.Fatalf("legacy-staged attachment claims a streamed sha: %v", ratts[0])
	}
	assertOrderBefore(t, h, "blob/prepare:"+smallReportRef, "upsert:chat.message:mock-inbox:mock-mail-report")
	assertOrderBefore(t, h, "mail/prepare:mock-mail-large", "upsert:chat.message:mock-inbox:mock-mail-large")
	assertNoStagingLeak(t, h)

	nRecords := len(h.records)
	h.ok("sync/now", object{})
	if len(h.records) != nRecords || len(h.mailPrepares) != 1 || len(h.mailCommits) != 1 || h.legacyPrepares != 1 {
		t.Fatal("second sync re-staged or rewrote the large fixture")
	}
}

func TestMailTriageRPCsPushAuthoritativeDeltas(t *testing.T) {
	h := startMailFixture(t, true)
	h.ok("sync/now", object{})
	largeSHA := h.mailCommits[0].SHA256
	prepares, commits := len(h.mailPrepares), len(h.mailCommits)
	legacyPrepares := h.legacyPrepares
	wantReportBlob := wantSmallBlobID(mockSmallMailAttachmentBytes(42))

	// mark_read + star keep attachment descriptors intact.
	h.ok("mail/mark_read", h.mailParams(object{"ext_msg_ids": []string{"mock-mail-report", "mock-mail-atlas-1"}, "unread": false}))
	report, _, _ := latestMailRecord(h.records, "mock-inbox", "mock-mail-report")
	if mailMeta(t, report)["is_unread"] != false {
		t.Fatalf("report is_unread after mark_read = %v", mailMeta(t, report)["is_unread"])
	}
	if got := mailAttachments(t, report); len(got) != 1 || got[0]["ext_ref"] != "blob:"+wantReportBlob || got[0]["blob_id"] != wantReportBlob {
		t.Fatalf("report attachment after mark_read = %v, want staged blob %s", got, wantReportBlob)
	}
	if h.legacyPrepares != legacyPrepares {
		t.Fatal("mark_read re-staged the small payload")
	}
	h.ok("mail/star", h.mailParams(object{"ext_msg_ids": []string{"mock-mail-report"}, "starred": true}))
	report, _, _ = latestMailRecord(h.records, "mock-inbox", "mock-mail-report")
	if mailMeta(t, report)["is_starred"] != true {
		t.Fatalf("report is_starred = %v", mailMeta(t, report)["is_starred"])
	}
	if got := mailAttachments(t, report); len(got) != 1 || got[0]["filename"] != "q3-operations-report.txt" {
		t.Fatalf("report attachment after star = %v", got)
	}

	// Move: destination upsert + source tombstone, attachments remain
	// owned by their scoped descriptors and nothing is re-staged.
	frame := h.ok("mail/move", h.mailParams(object{
		"ext_msg_ids": []string{"mock-mail-large", "mock-mail-report"}, "target_folder_ext_id": "mock-proj-atlas",
	}))
	var moveResult struct {
		FolderExtID string `json:"folder_ext_id"`
	}
	if err := json.Unmarshal(frame.Result, &moveResult); err != nil {
		t.Fatal(err)
	}
	if moveResult.FolderExtID != "mock-proj-atlas" {
		t.Fatalf("move result = %+v", moveResult)
	}
	large, tomb, found := latestMailRecord(h.records, "mock-proj-atlas", "mock-mail-large")
	if !found || tomb {
		t.Fatal("large message missing in destination after move")
	}
	if got := mailAttachments(t, large); len(got) != 1 || got[0]["ext_ref"] != "mailarchive:"+largeSHA || got[0]["sha256"] != largeSHA {
		t.Fatalf("large attachment after move = %v", got)
	}
	if _, _, found := latestMailRecord(h.records, "mock-proj-atlas", "mock-mail-report"); !found {
		t.Fatal("report missing in destination after move")
	}
	for _, id := range []string{"mock-mail-large", "mock-mail-report"} {
		_, tomb, found := latestMailRecord(h.records, "mock-inbox", id)
		if !found || !tomb {
			t.Fatalf("%s source tombstone missing after move", id)
		}
	}
	if len(h.mailPrepares) != prepares || len(h.mailCommits) != commits {
		t.Fatal("move re-staged the large blob")
	}
	if h.legacyPrepares != legacyPrepares {
		t.Fatal("triage re-staged the small payload")
	}

	// A following sync replays nothing (no resurrection in the source).
	n := len(h.records)
	h.ok("sync/now", object{})
	h.ok("sync/now", h.mailParams(object{"conversation_ext_id": "mock-inbox"}))
	if len(h.records) != n {
		t.Fatal("sync after move replayed stale records")
	}

	// spam -> junk, soft delete -> trash, both destination + tombstone.
	h.ok("mail/spam", h.mailParams(object{"ext_msg_ids": []string{"mock-mail-atlas-2"}, "is_spam": true}))
	if _, _, found := latestMailRecord(h.records, "mock-junk", "mock-mail-atlas-2"); !found {
		t.Fatal("spam destination record missing")
	}
	if _, tomb, _ := latestMailRecord(h.records, "mock-inbox", "mock-mail-atlas-2"); !tomb {
		t.Fatal("spam source tombstone missing")
	}
	h.ok("mail/delete", h.mailParams(object{"ext_msg_ids": []string{"mock-mail-atlas-3"}, "permanent": false}))
	trashMsg, tomb, found := latestMailRecord(h.records, "mock-trash", "mock-mail-atlas-3")
	if !found || tomb {
		t.Fatal("soft-delete destination (trash) record missing")
	}
	_ = trashMsg
	if _, tomb, _ := latestMailRecord(h.records, "mock-inbox", "mock-mail-atlas-3"); !tomb {
		t.Fatal("soft-delete source tombstone missing")
	}

	// folder_create returns and pushes the new folder.
	frame = h.ok("mail/folder_create", h.mailParams(object{"name": "Q4 Review"}))
	var createResult struct {
		FolderExtID string `json:"folder_ext_id"`
	}
	if err := json.Unmarshal(frame.Result, &createResult); err != nil {
		t.Fatal(err)
	}
	if createResult.FolderExtID != "mock-custom-1" {
		t.Fatalf("created folder = %+v", createResult)
	}
	createdFound := false
	for _, r := range h.records {
		if r.Type == "chat.conversation" && r.Key["conv_id"] == "mock-custom-1" && r.Data["display_name"] == "Q4 Review" {
			createdFound = true
		}
	}
	if !createdFound {
		t.Fatal("created folder record was not pushed")
	}

	// Permanent delete tombstones in place; folder_empty is trash/junk only.
	h.ok("mail/delete", h.mailParams(object{"ext_msg_ids": []string{"mock-mail-trash-1"}, "permanent": true}))
	if _, tomb, _ := latestMailRecord(h.records, "mock-trash", "mock-mail-trash-1"); !tomb {
		t.Fatal("permanent delete tombstone missing")
	}
	h.ok("mail/folder_empty", h.mailParams(object{"folder_ext_id": "mock-junk"}))
	for _, id := range []string{"mock-mail-junk-1", "mock-mail-atlas-2"} {
		if _, tomb, found := latestMailRecord(h.records, "mock-junk", id); !found || !tomb {
			t.Fatalf("folder_empty tombstone for %s missing", id)
		}
	}
	before := len(h.records)
	f := h.request("mail/folder_empty", h.mailParams(object{"folder_ext_id": "mock-inbox"}))
	if f.Error == nil || f.Error.Code != -32602 {
		t.Fatalf("folder_empty(inbox) = %+v, want -32602", f)
	}
	if len(h.records) != before {
		t.Fatal("rejected folder_empty pushed records")
	}
	assertNoStagingLeak(t, h)
}

func TestMailHistoryBackfillIsStatefulAndChatHistoryPreserved(t *testing.T) {
	h := startMailFixture(t, false)
	h.ok("sync/now", object{})

	fetch := func(conv, cursor string, limit int) frame {
		return h.ok("history/fetch", object{
			"workspace_id": WorkspaceID, "conversation_ext_id": conv,
			"cursor": cursor, "limit": limit, "direction": "older",
		})
	}
	decodePage := func(f frame) (string, int) {
		var page struct {
			NextCursor *string `json:"next_cursor"`
			Fetched    int     `json:"fetched"`
		}
		if err := json.Unmarshal(f.Result, &page); err != nil {
			t.Fatal(err)
		}
		next := ""
		if page.NextCursor != nil {
			next = *page.NextCursor
		}
		return next, page.Fetched
	}

	// Inbox older pool: two messages, one per page, then exhausted.
	before := len(h.records)
	next, fetched := decodePage(fetch("mock-inbox", "", 1))
	if fetched != 1 || next == "" {
		t.Fatalf("history page1 next=%q fetched=%d", next, fetched)
	}
	if len(h.records) != before+1 {
		t.Fatalf("history page1 pushed %d records", len(h.records)-before)
	}
	if _, _, found := latestMailRecord(h.records, "mock-inbox", "mock-mail-old-1"); !found {
		t.Fatal("history page1 did not deliver mock-mail-old-1")
	}
	next, fetched = decodePage(fetch("mock-inbox", next, 1))
	if fetched != 1 || next != "" {
		t.Fatalf("history page2 next=%q fetched=%d", next, fetched)
	}
	if _, _, found := latestMailRecord(h.records, "mock-inbox", "mock-mail-old-2"); !found {
		t.Fatal("history page2 did not deliver mock-mail-old-2")
	}
	// Exhausted: a fresh fetch replays nothing.
	before = len(h.records)
	_, fetched = decodePage(fetch("mock-inbox", "", 10))
	if fetched != 0 || len(h.records) != before {
		t.Fatalf("history replay fetched=%d records +%d", fetched, len(h.records)-before)
	}

	// Moving a backfilled message tombstones its source; history + sync
	// afterwards do not resurrect it.
	h.ok("mail/move", h.mailParams(object{"ext_msg_ids": []string{"mock-mail-old-1"}, "target_folder_ext_id": "mock-archive"}))
	before = len(h.records)
	_, fetched = decodePage(fetch("mock-inbox", "", 10))
	h.ok("sync/now", object{})
	if fetched != 0 || len(h.records) != before {
		t.Fatal("moved history message resurrected")
	}
	if _, tomb, _ := latestMailRecord(h.records, "mock-inbox", "mock-mail-old-1"); !tomb {
		t.Fatal("moved history source tombstone missing")
	}

	// Chat history keeps its original one-shot behaviour.
	next, fetched = decodePage(fetch(ConversationID, "", 50))
	if fetched != 1 || next != "mock-end" {
		t.Fatalf("chat history page next=%q fetched=%d", next, fetched)
	}
	if _, _, found := latestMailRecord(h.records, ConversationID, "mock-history-1"); !found {
		t.Fatal("chat history message missing")
	}
	next, fetched = decodePage(fetch(ConversationID, "mock-end", 50))
	if fetched != 0 || next != "" {
		t.Fatalf("chat history end next=%q fetched=%d", next, fetched)
	}
}

func TestMailLegacySmallBlobFetchAndLargeUpgradeRequired(t *testing.T) {
	h := startMailFixture(t, false)
	h.ok("sync/now", object{})

	frame := h.ok("blob/fetch", object{"ext_ref": "mock:mail-report", "purpose": "full"})
	var fetched struct {
		BlobID string `json:"blob_id"`
	}
	if err := json.Unmarshal(frame.Result, &fetched); err != nil {
		t.Fatal(err)
	}
	wantSum := sha256.Sum256(mockSmallMailAttachmentBytes(42))
	if fetched.BlobID != "fixtureblob"+hex.EncodeToString(wantSum[:])[:16] {
		t.Fatalf("small blob_id = %q", fetched.BlobID)
	}
	if h.legacyPrepares != 1 {
		t.Fatalf("legacy prepares = %d, want 1", h.legacyPrepares)
	}
	if len(h.mailPrepares) != 0 {
		t.Fatal("legacy blob fetch used mail staging")
	}

	f := h.request("blob/fetch", object{"ext_ref": "mock:mail-large", "purpose": "full"})
	if f.Error == nil || !strings.Contains(f.Error.Message, "mail_archive_stream") {
		t.Fatalf("large blob/fetch on legacy host = %+v, want upgrade-required", f)
	}
}

func TestMailActionsUnsupportedWithoutCapability(t *testing.T) {
	h := startFixture(t, Options{Scenario: "lv2-standard", Seed: 7})
	h.ok("ext/initialize", object{"protocol": wsext.ProtocolV1})
	h.ok("sync/now", object{})
	for method, params := range map[string]object{
		"mail/star":          {"workspace_id": WorkspaceID, "ext_msg_ids": []string{"x"}, "starred": true},
		"mail/folder_create": {"workspace_id": WorkspaceID, "name": "Nope"},
		"mail/move":          {"workspace_id": WorkspaceID, "ext_msg_ids": []string{"x"}, "target_folder_ext_id": "mock-inbox"},
	} {
		f := h.request(method, params)
		if f.Error == nil || f.Error.Code != wsext.JSONRPCMethodNotFound {
			t.Fatalf("%s on lv2 = %+v, want -32601", method, f)
		}
	}
}

func TestMailStreamedSendDefersEchoUntilHistory(t *testing.T) {
	h := startMailFixture(t, false)
	h.ok("sync/now", object{})

	// Chat echo is unchanged: a legacy blob attachment upserts immediately.
	chatBefore := len(h.records)
	h.ok("msg/send", object{
		"workspace_id": WorkspaceID, "conversation_ext_id": ConversationID,
		"client_msg_id": "chat-client-1", "text_md": "hello chat",
		"attachments": []any{object{"blob_id": "blobchat1", "filename": "note.txt", "mime": "text/plain", "size_bytes": 3}},
	})
	if len(h.records) != chatBefore+1 {
		t.Fatalf("chat send echo records +%d, want 1", len(h.records)-chatBefore)
	}

	// Streamed outbound attachment: host-staged file, SHA-256 + Path, no BlobID.
	stagedPath := filepath.Join(t.TempDir(), "staged-upload.bin")
	file, err := os.Create(stagedPath)
	if err != nil {
		t.Fatal(err)
	}
	wantSHA, written, err := writeLargeMailPattern(file, 42, largeMailAttachmentSize)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if written != largeMailAttachmentSize {
		t.Fatalf("staged pattern wrote %d", written)
	}

	send := object{
		"workspace_id": WorkspaceID, "conversation_ext_id": mailFolderSent,
		"client_msg_id": "stream-client-1", "text_md": "board pack attached",
		"mail_meta": object{"subject": "Board pack sent", "to": []string{"reader@example.invalid"}},
		"attachments": []any{object{
			"blob_id": "", "path": stagedPath, "sha256": wantSHA,
			"filename": "board-pack-scan.bin", "mime": "application/octet-stream",
			"size_bytes": largeMailAttachmentSize,
		}},
	}
	before := len(h.records)
	frame := h.ok("msg/send", send)
	if len(h.records) != before {
		t.Fatal("streamed send echoed immediately; host Send owns the upsert")
	}
	var result struct {
		ExtMsgID    string `json:"ext_msg_id"`
		ClientMsgID string `json:"client_msg_id"`
	}
	if err := json.Unmarshal(frame.Result, &result); err != nil {
		t.Fatal(err)
	}
	if result.ExtMsgID == "" || strings.Contains(string(frame.Result), stagedPath) {
		t.Fatalf("streamed send result = %s", frame.Result)
	}
	// Idempotent retry returns the committed result without re-reading.
	frame2 := h.ok("msg/send", send)
	if string(frame.Result) != string(frame2.Result) || len(h.records) != before {
		t.Fatal("streamed retry changed result or pushed records")
	}
	assertNoStagingLeak(t, h, stagedPath)

	// Later history echo uses the scoped owner SHA, never blob: with an
	// empty ID and never the staging path.
	h.ok("history/fetch", object{
		"workspace_id": WorkspaceID, "conversation_ext_id": mailFolderSent,
		"direction": "newer", "limit": 10,
	})
	data, _, found := latestMailRecord(h.records, mailFolderSent, result.ExtMsgID)
	if !found {
		t.Fatal("streamed send missing from history echo")
	}
	atts := mailAttachments(t, data)
	if len(atts) != 1 || atts[0]["ext_ref"] != "mailarchive:"+wantSHA || atts[0]["sha256"] != wantSHA {
		t.Fatalf("history echo attachment = %v", atts)
	}
	if _, hasBlob := atts[0]["blob_id"]; hasBlob {
		t.Fatalf("history echo carries blob_id: %v", atts[0])
	}
	assertNoStagingLeak(t, h, stagedPath)

	// A later move keeps the same scoped descriptor and tombstones source.
	h.ok("mail/move", h.mailParams(object{"ext_msg_ids": []string{result.ExtMsgID}, "target_folder_ext_id": "mock-archive"}))
	moved, _, found := latestMailRecord(h.records, "mock-archive", result.ExtMsgID)
	if !found {
		t.Fatal("streamed send missing after move")
	}
	if got := mailAttachments(t, moved); len(got) != 1 || got[0]["ext_ref"] != "mailarchive:"+wantSHA {
		t.Fatalf("moved streamed attachment = %v", got)
	}
	if _, tomb, _ := latestMailRecord(h.records, mailFolderSent, result.ExtMsgID); !tomb {
		t.Fatal("streamed send source tombstone missing after move")
	}
	assertNoStagingLeak(t, h, stagedPath)

	// Hash mismatch fails closed: no result committed, nothing echoed.
	badPath := filepath.Join(t.TempDir(), "bad-upload.bin")
	if err := os.WriteFile(badPath, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	otherSHA := sha256.Sum256([]byte("xyz"))
	before = len(h.records)
	f := h.request("msg/send", object{
		"workspace_id": WorkspaceID, "conversation_ext_id": mailFolderSent,
		"client_msg_id": "stream-client-bad", "text_md": "bad pack",
		"attachments": []any{object{
			"path": badPath, "sha256": hex.EncodeToString(otherSHA[:]),
			"filename": "bad.bin", "mime": "application/octet-stream", "size_bytes": 3,
		}},
	})
	if f.Error == nil || f.Error.Code != -32602 {
		t.Fatalf("hash mismatch send = %+v, want -32602", f)
	}
	if len(h.records) != before {
		t.Fatal("hash mismatch send pushed records")
	}
	assertNoStagingLeak(t, h, stagedPath, badPath)
}

func TestMailStreamSeedSmallPrepareFailureRetriesWithoutAdvancement(t *testing.T) {
	h := startMailFixture(t, true)
	h.failLegacyPrepares = 1

	f := h.request("sync/now", object{})
	if f.Error == nil {
		t.Fatal("sync/now succeeded despite injected legacy prepare failure")
	}
	if len(h.records) != 0 {
		t.Fatalf("failed seed pushed %d records before staging completed", len(h.records))
	}
	if h.legacyPrepares != 1 {
		t.Fatalf("legacy prepares = %d, want the one failed attempt", h.legacyPrepares)
	}
	if len(h.mailPrepares) != 1 || len(h.mailCommits) != 1 {
		t.Fatalf("large staging on failed attempt = %d/%d, want 1/1", len(h.mailPrepares), len(h.mailCommits))
	}

	// Retry re-runs the whole seed: the large payload stays committed
	// (not re-staged) and the small payload stages successfully.
	h.ok("sync/now", object{})
	if len(h.mailPrepares) != 1 || len(h.mailCommits) != 1 {
		t.Fatal("retry re-staged the large payload")
	}
	if h.legacyPrepares != 2 {
		t.Fatalf("legacy prepares after retry = %d, want failed+successful", h.legacyPrepares)
	}
	report, _, found := latestMailRecord(h.records, "mock-inbox", "mock-mail-report")
	if !found {
		t.Fatal("report missing after seed retry")
	}
	wantBlob := wantSmallBlobID(mockSmallMailAttachmentBytes(42))
	if got := mailAttachments(t, report); len(got) != 1 || got[0]["blob_id"] != wantBlob || got[0]["ext_ref"] != "blob:"+wantBlob {
		t.Fatalf("report attachment after retry = %v, want blob %s", got, wantBlob)
	}
	// The successful (second) prepare, not just the failed attempt,
	// precedes the upsert that first references the payload.
	first := orderIndexFrom(h, "blob/prepare:"+smallReportRef, 0)
	second := orderIndexFrom(h, "blob/prepare:"+smallReportRef, first+1)
	upsertAt := orderIndexFrom(h, "upsert:chat.message:mock-inbox:mock-mail-report", 0)
	if first < 0 || second < 0 || upsertAt < 0 || !(first < second && second < upsertAt) {
		t.Fatalf("prepare/upsert order first=%d second=%d upsert=%d order=%v", first, second, upsertAt, h.order)
	}
	assertNoStagingLeak(t, h)
}

func TestMailStreamHistorySmallStagedBeforeUpsertAndRetry(t *testing.T) {
	h := startMailFixture(t, true)
	h.ok("sync/now", object{})
	if h.legacyPrepares != 1 {
		t.Fatalf("legacy prepares after seed = %d, want 1 (report)", h.legacyPrepares)
	}
	fetch := func(cursor string, limit int) frame {
		return h.ok("history/fetch", object{
			"workspace_id": WorkspaceID, "conversation_ext_id": "mock-inbox",
			"cursor": cursor, "limit": limit, "direction": "older",
		})
	}
	decode := func(f frame) (string, int) {
		var page struct {
			NextCursor *string `json:"next_cursor"`
			Fetched    int     `json:"fetched"`
		}
		if err := json.Unmarshal(f.Result, &page); err != nil {
			t.Fatal(err)
		}
		next := ""
		if page.NextCursor != nil {
			next = *page.NextCursor
		}
		return next, page.Fetched
	}

	next, fetched := decode(fetch("", 1))
	if fetched != 1 || next == "" {
		t.Fatalf("history page1 next=%q fetched=%d", next, fetched)
	}
	if _, _, found := latestMailRecord(h.records, "mock-inbox", "mock-mail-old-1"); !found {
		t.Fatal("history page1 did not deliver mock-mail-old-1")
	}

	// Page 2 carries the older small payload: a failed legacy prepare
	// aborts the fetch with no records pushed and no delivery
	// advancement, so the same cursor retries the same page.
	h.failLegacyPrepares = 1
	before := len(h.records)
	legacyBefore := h.legacyPrepares
	f := h.request("history/fetch", object{
		"workspace_id": WorkspaceID, "conversation_ext_id": "mock-inbox",
		"cursor": next, "limit": 1, "direction": "older",
	})
	if f.Error == nil {
		t.Fatal("history page2 succeeded despite injected legacy prepare failure")
	}
	if len(h.records) != before {
		t.Fatalf("failed history prepare pushed %d records", len(h.records)-before)
	}
	if h.legacyPrepares != legacyBefore+1 {
		t.Fatalf("legacy prepares = %d, want one failed attempt", h.legacyPrepares)
	}

	next, fetched = decode(fetch(next, 1))
	if fetched != 1 || next != "" {
		t.Fatalf("history page2 retry next=%q fetched=%d", next, fetched)
	}
	old2, _, found := latestMailRecord(h.records, "mock-inbox", "mock-mail-old-2")
	if !found {
		t.Fatal("history page2 retry did not deliver mock-mail-old-2")
	}
	wantBlob := wantSmallBlobID(mockOlderMailAttachmentBytes(42))
	if got := mailAttachments(t, old2); len(got) != 1 || got[0]["blob_id"] != wantBlob || got[0]["ext_ref"] != "blob:"+wantBlob || got[0]["filename"] != "prior-week-notes.txt" {
		t.Fatalf("older attachment after history = %v, want blob %s", got, wantBlob)
	}
	if h.legacyPrepares != 3 {
		t.Fatalf("legacy prepares = %d, want seed+failed+successful", h.legacyPrepares)
	}
	// The successful prepare for the older payload precedes its upsert.
	failedAt := orderIndexFrom(h, "blob/prepare:"+smallOlderRef, 0)
	successAt := orderIndexFrom(h, "blob/prepare:"+smallOlderRef, failedAt+1)
	upsertAt := orderIndexFrom(h, "upsert:chat.message:mock-inbox:mock-mail-old-2", 0)
	if failedAt < 0 || successAt < 0 || upsertAt < 0 || !(failedAt < successAt && successAt < upsertAt) {
		t.Fatalf("history prepare/upsert order failed=%d success=%d upsert=%d order=%v", failedAt, successAt, upsertAt, h.order)
	}
	assertNoStagingLeak(t, h)
}

func TestMailHistoryNewerCursorMultiplePendingEchoes(t *testing.T) {
	h := startMailFixture(t, false)
	h.ok("sync/now", object{})

	var wantIDs []string
	for i, body := range []string{"one", "two", "three"} {
		path := filepath.Join(t.TempDir(), fmt.Sprintf("pending-%d.bin", i))
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(body))
		frame := h.ok("msg/send", object{
			"workspace_id": WorkspaceID, "conversation_ext_id": mailFolderSent,
			"client_msg_id": fmt.Sprintf("pending-client-%d", i), "text_md": "pending pack",
			"mail_meta": object{"subject": "Pending pack", "to": []string{"reader@example.invalid"}},
			"attachments": []any{object{
				"path": path, "sha256": hex.EncodeToString(sum[:]),
				"filename": "pack.bin", "mime": "application/octet-stream", "size_bytes": len(body),
			}},
		})
		var result struct {
			ExtMsgID string `json:"ext_msg_id"`
		}
		if err := json.Unmarshal(frame.Result, &result); err != nil {
			t.Fatal(err)
		}
		if result.ExtMsgID == "" {
			t.Fatalf("pending send %d result = %s", i, frame.Result)
		}
		wantIDs = append(wantIDs, result.ExtMsgID)
	}

	fetch := func(cursor string) (string, int, []string) {
		before := len(h.records)
		frame := h.ok("history/fetch", object{
			"workspace_id": WorkspaceID, "conversation_ext_id": mailFolderSent,
			"cursor": cursor, "limit": 1, "direction": "newer",
		})
		var page struct {
			NextCursor *string `json:"next_cursor"`
			Fetched    int     `json:"fetched"`
		}
		if err := json.Unmarshal(frame.Result, &page); err != nil {
			t.Fatal(err)
		}
		next := ""
		if page.NextCursor != nil {
			next = *page.NextCursor
		}
		var pushed []string
		for _, r := range h.records[before:] {
			if r.Type == "chat.message" && !r.Tombstone {
				if id, ok := r.Key["ext_msg_id"].(string); ok {
					pushed = append(pushed, id)
				}
			}
		}
		return next, page.Fetched, pushed
	}

	// One page per pending echo, in send order: the keyset cursor must
	// not skip the second message after the first page shrinks the
	// PendingEcho set (the old offset cursor delivered 1st, 3rd, none).
	cursor := ""
	for i, wantID := range wantIDs {
		next, fetched, pushed := fetch(cursor)
		if fetched != 1 || len(pushed) != 1 || pushed[0] != wantID {
			t.Fatalf("newer page %d fetched=%d pushed=%v, want [%s]", i, fetched, pushed, wantID)
		}
		if i < len(wantIDs)-1 && next == "" {
			t.Fatalf("newer page %d next_cursor empty with echoes remaining", i)
		}
		if i == len(wantIDs)-1 && next != "" {
			t.Fatalf("newer last page next=%q, want empty", next)
		}
		cursor = next
	}
	before := len(h.records)
	_, fetched, pushed := fetch("")
	if fetched != 0 || len(pushed) != 0 || len(h.records) != before {
		t.Fatalf("newer replay fetched=%d pushed=%v records +%d", fetched, pushed, len(h.records)-before)
	}
}

func TestMailOrdinarySendTriageableAndHistoryState(t *testing.T) {
	h := startMailFixture(t, true)
	h.ok("sync/now", object{})
	legacyBefore := h.legacyPrepares
	mailBefore := len(h.mailPrepares)

	frame := h.ok("msg/send", object{
		"workspace_id": WorkspaceID, "conversation_ext_id": mailFolderSent,
		"client_msg_id": "ordinary-client-1", "text_md": "ordinary mail body",
		"mail_meta":   object{"subject": "Ordinary subject", "to": []string{"reader@example.invalid"}},
		"attachments": []any{object{"blob_id": "blobordinary1", "filename": "note.txt", "mime": "text/plain", "size_bytes": 5}},
	})
	var result struct {
		ExtMsgID string `json:"ext_msg_id"`
	}
	if err := json.Unmarshal(frame.Result, &result); err != nil {
		t.Fatal(err)
	}
	if result.ExtMsgID == "" {
		t.Fatalf("ordinary send result = %s", frame.Result)
	}
	// Immediate echo carries the mail headers and legacy blob descriptor.
	data, _, found := latestMailRecord(h.records, mailFolderSent, result.ExtMsgID)
	if !found {
		t.Fatal("ordinary mail send missing from immediate echo")
	}
	if mailMeta(t, data)["subject"] != "Ordinary subject" {
		t.Fatalf("ordinary send subject = %v", mailMeta(t, data)["subject"])
	}
	if got := mailAttachments(t, data); len(got) != 1 || got[0]["blob_id"] != "blobordinary1" || got[0]["ext_ref"] != "blob:blobordinary1" {
		t.Fatalf("ordinary send attachment = %v", got)
	}

	// History reflects the committed state without re-delivering it:
	// newer echoes nothing (already delivered by the immediate upsert)
	// and older delivers only the seeded history-only Sent message.
	before := len(h.records)
	h.ok("history/fetch", object{
		"workspace_id": WorkspaceID, "conversation_ext_id": mailFolderSent,
		"direction": "newer", "limit": 10,
	})
	if len(h.records) != before {
		t.Fatalf("newer history re-delivered ordinary send (+%d records)", len(h.records)-before)
	}
	h.ok("history/fetch", object{
		"workspace_id": WorkspaceID, "conversation_ext_id": mailFolderSent,
		"direction": "older", "limit": 10,
	})
	for _, r := range h.records[before:] {
		if r.Type == "chat.message" && r.Key["ext_msg_id"] == result.ExtMsgID {
			t.Fatal("older history re-delivered the ordinary send")
		}
	}
	if _, _, found := latestMailRecord(h.records[before:], mailFolderSent, "mock-mail-old-sent-1"); !found {
		t.Fatal("older history did not deliver the seeded history-only Sent message")
	}

	// Triage reaches the ordinary send like any seeded record, keeping
	// its blob descriptor and staging nothing new.
	h.ok("mail/star", h.mailParams(object{"ext_msg_ids": []string{result.ExtMsgID}, "starred": true}))
	starred, _, found := latestMailRecord(h.records, mailFolderSent, result.ExtMsgID)
	if !found || mailMeta(t, starred)["is_starred"] != true {
		t.Fatalf("ordinary send after star = %v found=%v", starred, found)
	}
	if got := mailAttachments(t, starred); len(got) != 1 || got[0]["blob_id"] != "blobordinary1" {
		t.Fatalf("ordinary send attachment after star = %v", got)
	}
	h.ok("mail/move", h.mailParams(object{"ext_msg_ids": []string{result.ExtMsgID}, "target_folder_ext_id": "mock-archive"}))
	moved, tomb, found := latestMailRecord(h.records, "mock-archive", result.ExtMsgID)
	if !found || tomb {
		t.Fatal("ordinary send missing in destination after move")
	}
	if mailMeta(t, moved)["subject"] != "Ordinary subject" || mailMeta(t, moved)["is_starred"] != true {
		t.Fatalf("ordinary send headers after move = %v", mailMeta(t, moved))
	}
	if _, tomb, _ := latestMailRecord(h.records, mailFolderSent, result.ExtMsgID); !tomb {
		t.Fatal("ordinary send source tombstone missing after move")
	}
	if h.legacyPrepares != legacyBefore || len(h.mailPrepares) != mailBefore {
		t.Fatal("ordinary send/triage staged a payload")
	}
	assertNoStagingLeak(t, h)
}
