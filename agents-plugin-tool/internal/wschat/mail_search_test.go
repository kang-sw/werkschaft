package wschat

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

func mailSearchArchive(t *testing.T) *wsmailarchive.Store {
	t.Helper()
	archive, err := wsmailarchive.Open(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = archive.Close() })
	return archive
}

func mailSearchFolder(t *testing.T, cache *wsext.CacheStore, plugin, workspace, conv, role string) {
	t.Helper()
	chatUpsert(t, cache, plugin, authorizedTestRecord("chat.conversation", workspace, "", conv, map[string]any{
		"kind": "mail_folder", "folder_role": role, "display_name": conv,
	}))
}

func mailSearchLegacy(t *testing.T, cache *wsext.CacheStore, plugin, workspace, conv, id string, tsMS, seq int64, text string) {
	t.Helper()
	chatUpsert(t, cache, plugin, authorizedTestRecord("chat.message", workspace, conv, id, map[string]any{
		"ts_ms": tsMS, "seq": seq, "text_md": text, "sender_ext_id": "u1",
		"mail_meta": map[string]any{"subject": "legacy subject", "to": []any{"reader@example.invalid"}},
	}))
}

func mailSearchArchiveMessage(plugin, workspace, folder, role, id string, tsMS, seq int64, plain string) wsmailarchive.Message {
	return wsmailarchive.Message{
		PluginID: plugin, WorkspaceExtID: workspace, ExtMsgID: id,
		FolderExtID: folder, FolderRole: role,
		SortKey: tsMS, SortKeyText: fmt.Sprintf("%020d:%020d", tsMS, seq),
		SentAt:      time.UnixMilli(tsMS).UTC().Format("2006-01-02T15:04:05.000000000Z"),
		SenderExtID: "u1", SenderName: "Archive Sender", SenderEmail: "sender@example.invalid",
		Subject:           "archive subject",
		RecipientsText:    "reader@example.invalid",
		PlainFallback:     plain,
		TextMD:            plain,
		MailMetaJSON:      `{"subject":"archive subject","to":["reader@example.invalid"]}`,
		BlockedImagesJSON: "[]",
		Attachments:       []wsmailarchive.AttachmentRef{{Filename: "archive-attachment.txt", MIME: "text/plain", SizeBytes: 4, BlobID: "archive-blob"}},
	}
}

func putArchiveMail(t *testing.T, archive *wsmailarchive.Store, m wsmailarchive.Message) {
	t.Helper()
	if err := archive.PutMessage(context.Background(), m); err != nil {
		t.Fatalf("archive PutMessage %s: %v", m.ExtMsgID, err)
	}
}

func hitIDs(hits []SearchHit) []string {
	ids := []string{}
	for _, h := range hits {
		ids = append(ids, h.PluginID+"/"+h.WorkspaceExtID+"/"+h.ConversationExtID+"/"+h.ExtMsgID)
	}
	return ids
}

func authorizedHitIDs(hits []AuthorizedSearchHit) []string {
	ids := []string{}
	for _, h := range hits {
		ids = append(ids, h.PluginID+"/"+h.WorkspaceExtID+"/"+h.ConversationExtID+"/"+h.ExtMsgID)
	}
	return ids
}

func TestMailArchiveFederatedHumanSearchPrefersArchiveAndRetainsDeleted(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	archive := mailSearchArchive(t)
	mailSearchFolder(t, cache, "plugin-a", "w", "inbox", "inbox")
	chatUpsert(t, cache, "plugin-a", authorizedTestRecord("chat.user", "w", "", "u1", map[string]any{"display_name": "Legacy Sender"}))
	// Active duplicate: live legacy row and archive copy of the same mail.
	mailSearchLegacy(t, cache, "plugin-a", "w", "inbox", "dup", 200, 1, "needle legacyplain")
	dup := mailSearchArchiveMessage("plugin-a", "w", "inbox", "inbox", "dup", 200, 1, "needle archiveplain")
	putArchiveMail(t, archive, dup)
	// Archive-only mail the server has since deleted (no live row at all).
	gone := mailSearchArchiveMessage("plugin-a", "w", "inbox", "inbox", "gone", 300, 1, "needle retainedonly")
	gone.ServerDeletedAt = "2023-11-15T00:00:00.000000000Z"
	putArchiveMail(t, archive, gone)
	// Archive-only mail of a plugin with no ext-cache rows (uninstalled):
	// the human owner still finds its retained copy.
	uninstalled := mailSearchArchiveMessage("gone-plugin", "w9", "inbox", "inbox", "kept", 400, 1, "needle uninstalledkept")
	putArchiveMail(t, archive, uninstalled)

	store := NewStoreWithMailArchive(cache, archive)
	page, err := store.Search(ctx, SearchQuery{PluginID: "plugin-a", Domain: "mail", Query: "needle", Limit: 10})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if got, want := hitIDs(page.Hits), []string{"plugin-a/w/inbox/gone", "plugin-a/w/inbox/dup"}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("hits=%v want=%v", got, want)
	}
	dupHit := page.Hits[1]
	if !dupHit.Archived || dupHit.Snippet != "needle archiveplain" || len(dupHit.Attachments) != 1 || dupHit.Attachments[0].BlobID != "archive-blob" {
		t.Fatalf("duplicate must prefer the archive copy (attachment refs work): %+v snippet=%q", dupHit.Message, dupHit.Snippet)
	}
	if !page.Hits[0].Archived || page.Hits[0].DeletedAtMS == 0 || page.Hits[0].Tombstone {
		t.Fatalf("retained deleted-on-server hit must stay readable: %+v", page.Hits[0].Message)
	}

	// Uninstalled plugin: scoped by plugin filter, no ext-cache rows needed.
	page, err = store.Search(ctx, SearchQuery{PluginID: "gone-plugin", Domain: "mail", Query: "needle", Limit: 10})
	if err != nil || len(page.Hits) != 1 || page.Hits[0].ExtMsgID != "kept" || !page.Hits[0].Archived {
		t.Fatalf("uninstalled archive search hits=%+v err=%v", page.Hits, err)
	}
	// Domain chat never sees mail archive rows.
	page, err = store.Search(ctx, SearchQuery{PluginID: "plugin-a", Domain: "chat", Query: "needle", Limit: 10})
	if err != nil || len(page.Hits) != 0 {
		t.Fatalf("chat domain hits=%+v err=%v, want none", page.Hits, err)
	}
	// Without an archive attached, NewStore keeps the legacy-only behaviour.
	page, err = NewStore(cache).Search(ctx, SearchQuery{PluginID: "plugin-a", Domain: "mail", Query: "needle", Limit: 10})
	if err != nil || len(page.Hits) != 1 || page.Hits[0].ExtMsgID != "dup" || page.Hits[0].Archived {
		t.Fatalf("legacy-only hits=%+v err=%v", page.Hits, err)
	}
}

func TestMailArchiveFederatedSearchCursorPaginationAcrossPlugins(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	archive := mailSearchArchive(t)
	for _, tc := range []struct {
		plugin, id string
		seq        int64
	}{
		{"plugin-b", "bbb", 1},
		{"plugin-a", "aaa", 1},
		{"plugin-a", "ccc", 2},
	} {
		mailSearchFolder(t, cache, tc.plugin, "w", "inbox", "inbox")
		putArchiveMail(t, archive, mailSearchArchiveMessage(tc.plugin, "w", "inbox", "inbox", tc.id, 100, tc.seq, "needle paged"))
	}
	store := NewStoreWithMailArchive(cache, archive)
	want := []string{"plugin-a/w/inbox/ccc", "plugin-b/w/inbox/bbb", "plugin-a/w/inbox/aaa"}
	got := []string{}
	cursor := ""
	for i := 0; i < 5; i++ {
		page, err := store.Search(ctx, SearchQuery{Domain: "mail", Query: "needle", Limit: 1, Cursor: cursor})
		if err != nil {
			t.Fatalf("page %d: %v", i, err)
		}
		if len(page.Hits) != 1 {
			t.Fatalf("page %d hits=%+v cursor=%q", i, page.Hits, page.NextCursor)
		}
		hit := page.Hits[0]
		got = append(got, hit.PluginID+"/"+hit.WorkspaceExtID+"/"+hit.ConversationExtID+"/"+hit.ExtMsgID)
		if page.NextCursor == "" {
			break
		}
		var tuple []string
		if err := json.Unmarshal([]byte(page.NextCursor), &tuple); err != nil {
			t.Fatalf("cursor %q: %v", page.NextCursor, err)
		}
		// First component is the exact sort text including seq (ccc has seq 2).
		if tuple[0] != hit.SortKey || tuple[1] != hit.ExtMsgID || tuple[2] != hit.PluginID {
			t.Fatalf("cursor tuple=%v hit sort=%q id=%q plugin=%q", tuple, hit.SortKey, hit.ExtMsgID, hit.PluginID)
		}
		cursor = page.NextCursor
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("paged order=%v want=%v", got, want)
	}
	if _, err := store.Search(ctx, SearchQuery{Domain: "mail", Query: "needle", Cursor: "malformed"}); err == nil {
		t.Fatal("malformed cursor must error on the federated path")
	}
}

func TestMailArchiveAuthorizedSearchGrantsRevocationAndDeniedDuplicates(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	archive := mailSearchArchive(t)
	mailSearchFolder(t, cache, "plugin-a", "w", "inbox", "inbox")
	mailSearchFolder(t, cache, "plugin-a", "w", "secret", "inbox")
	chatUpsert(t, cache, "plugin-a", authorizedTestRecord("chat.user", "w", "", "u1", map[string]any{"display_name": "Legacy Sender"}))
	authorizedTestPrefs(t, cache, "plugin-a", "w", "inbox", true, false)
	// secret folder: no opt-in row. plugin-b folder: opted in but not in the
	// session allowlist below.
	mailSearchFolder(t, cache, "plugin-b", "w", "inbox", "inbox")
	authorizedTestPrefs(t, cache, "plugin-b", "w", "inbox", true, false)

	mailSearchLegacy(t, cache, "plugin-a", "w", "inbox", "allowed", 100, 1, "needle allowedtext")
	// Denied archive-only hit, newer than the allowed one: it must be
	// filtered before LIMIT so it neither appears nor consumes the slot.
	denied := mailSearchArchiveMessage("plugin-a", "w", "secret", "inbox", "denied", 900, 1, "needle deniedtext")
	putArchiveMail(t, archive, denied)
	other := mailSearchArchiveMessage("plugin-b", "w", "inbox", "inbox", "other", 800, 1, "needle othertext")
	putArchiveMail(t, archive, other)
	putArchiveMail(t, archive, mailSearchArchiveMessage("plugin-a", "w", "inbox", "inbox", "allowed", 100, 1, "needle allowedtext"))

	store := NewStoreWithMailArchive(cache, archive)
	q := AuthorizedSearchQuery{AllowedPlugins: []string{"plugin-a"}, Query: "needle", Limit: 1}
	page, err := store.AuthorizedSearch(ctx, q)
	if err != nil {
		t.Fatalf("AuthorizedSearch: %v", err)
	}
	if len(page.Hits) != 1 || page.Hits[0].ExtMsgID != "allowed" || page.NextCursor != "" {
		t.Fatalf("filters-before-limit page=%+v cursor=%q, want only the allowed hit", page.Hits, page.NextCursor)
	}
	// Denied-only term: nothing, and no cursor a denied hit could move.
	page, err = store.AuthorizedSearch(ctx, AuthorizedSearchQuery{AllowedPlugins: []string{"plugin-a"}, Query: "deniedtext", Limit: 10})
	if err != nil || len(page.Hits) != 0 || page.NextCursor != "" {
		t.Fatalf("denied-only search hits=%+v cursor=%q err=%v", page.Hits, page.NextCursor, err)
	}
	// Empty grants (no opt-in prefs anywhere for plugin-a's secret folder,
	// and an empty session allowlist) deny the archive side entirely.
	page, err = store.AuthorizedSearch(ctx, AuthorizedSearchQuery{AllowedPlugins: []string{"plugin-a"}, ConversationExtID: "secret", Query: "needle", Limit: 10})
	if err != nil || len(page.Hits) != 0 {
		t.Fatalf("ungranted folder search hits=%+v err=%v", page.Hits, err)
	}

	// Pagination then revocation: page 1 mints a cursor, revoking the
	// opt-in must empty page 2 (grants are re-queried every call).
	mailSearchLegacy(t, cache, "plugin-a", "w", "inbox", "second", 50, 1, "needle secondtext")
	putArchiveMail(t, archive, mailSearchArchiveMessage("plugin-a", "w", "inbox", "inbox", "second", 50, 1, "needle secondtext"))
	page, err = store.AuthorizedSearch(ctx, q)
	if err != nil || page.NextCursor == "" {
		t.Fatalf("first page=%+v cursor=%q err=%v, want a cursor", page.Hits, page.NextCursor, err)
	}
	authorizedTestPrefs(t, cache, "plugin-a", "w", "inbox", false, false)
	page2, err := store.AuthorizedSearch(ctx, AuthorizedSearchQuery{AllowedPlugins: []string{"plugin-a"}, Query: "needle", Limit: 1, Cursor: page.NextCursor})
	if err != nil || len(page2.Hits) != 0 || page2.NextCursor != "" {
		t.Fatalf("post-revocation page hits=%+v cursor=%q err=%v, want empty", page2.Hits, page2.NextCursor, err)
	}
}

func TestMailArchiveAuthorizedSearchDeniedDuplicateNeverLeaks(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	archive := mailSearchArchive(t)
	mailSearchFolder(t, cache, "plugin-a", "w", "inbox", "inbox")
	mailSearchFolder(t, cache, "plugin-a", "w", "secret", "inbox")
	authorizedTestPrefs(t, cache, "plugin-a", "w", "inbox", true, false)
	// Same message identity exists as an allowed live row and as a stale
	// archive copy parked in the denied folder carrying a unique term.
	mailSearchLegacy(t, cache, "plugin-a", "w", "inbox", "dup", 100, 1, "needle allowedtext")
	stale := mailSearchArchiveMessage("plugin-a", "w", "secret", "inbox", "dup", 100, 1, "deniedterm stale body")
	putArchiveMail(t, archive, stale)

	store := NewStoreWithMailArchive(cache, archive)
	page, err := store.AuthorizedSearch(ctx, AuthorizedSearchQuery{AllowedPlugins: []string{"plugin-a"}, Query: "deniedterm", Limit: 10})
	if err != nil || len(page.Hits) != 0 {
		t.Fatalf("denied duplicate term hits=%+v err=%v, want none", page.Hits, err)
	}
	page, err = store.AuthorizedSearch(ctx, AuthorizedSearchQuery{AllowedPlugins: []string{"plugin-a"}, Query: "allowedtext", Limit: 10})
	if err != nil || len(page.Hits) != 1 {
		t.Fatalf("allowed search hits=%+v err=%v", page.Hits, err)
	}
	hit := page.Hits[0]
	if hit.ConversationExtID != "inbox" || hit.Archived {
		t.Fatalf("hit must be the allowed live copy, got conv=%q archived=%v", hit.ConversationExtID, hit.Archived)
	}
}

func TestMailArchiveAuthorizedSearchArchiveFTSFields(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	archive := mailSearchArchive(t)
	mailSearchFolder(t, cache, "plugin-a", "w", "inbox", "inbox")
	chatUpsert(t, cache, "plugin-a", authorizedTestRecord("chat.user", "w", "", "u1", map[string]any{"display_name": "Legacy Sender"}))
	authorizedTestPrefs(t, cache, "plugin-a", "w", "inbox", true, false)
	// Live row whose own text carries none of the archive-only tokens; only
	// the archive copy's sender/recipients/attachment-name/subject FTS can
	// match them.
	mailSearchLegacy(t, cache, "plugin-a", "w", "inbox", "m1", 100, 1, "ordinary greeting")
	m := mailSearchArchiveMessage("plugin-a", "w", "inbox", "inbox", "m1", 100, 1, "ordinary greeting")
	m.SenderName = "Zelda Sendername"
	m.SenderEmail = "zelda@corp.invalid"
	m.RecipientsText = "yusuf@corp.invalid"
	m.Subject = "walnut subject"
	m.Attachments = []wsmailarchive.AttachmentRef{{Filename: "violet-attachment.bin", MIME: "application/octet-stream", SizeBytes: 2, BlobID: "b1"}}
	putArchiveMail(t, archive, m)

	store := NewStoreWithMailArchive(cache, archive)
	for _, term := range []string{"Zelda", "zelda@corp", "yusuf@corp", "walnut", "violet"} {
		page, err := store.AuthorizedSearch(ctx, AuthorizedSearchQuery{AllowedPlugins: []string{"plugin-a"}, Query: term, Limit: 10})
		if err != nil {
			t.Fatalf("term %q: %v", term, err)
		}
		if len(page.Hits) != 1 || page.Hits[0].ExtMsgID != "m1" {
			t.Fatalf("term %q hits=%+v, want m1 via archive FTS", term, authorizedHitIDs(page.Hits))
		}
		if !page.Hits[0].Archived || page.Hits[0].SenderDisplayName != "Zelda Sendername" {
			t.Fatalf("term %q hit must prefer archive copy: %+v", term, page.Hits[0])
		}
	}
}

func TestMailArchiveSearchNoDraftExposure(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	archive := mailSearchArchive(t)
	mailSearchFolder(t, cache, "plugin-a", "w", "inbox", "inbox")
	mailSearchFolder(t, cache, "plugin-a", "w", "drafts", "drafts")
	authorizedTestPrefs(t, cache, "plugin-a", "w", "inbox", true, false)
	authorizedTestPrefs(t, cache, "plugin-a", "w", "drafts", true, false)
	mailSearchLegacy(t, cache, "plugin-a", "w", "inbox", "real", 100, 1, "needle realmail")
	putArchiveMail(t, archive, mailSearchArchiveMessage("plugin-a", "w", "inbox", "inbox", "real", 100, 1, "needle realmail"))
	putArchiveMail(t, archive, mailSearchArchiveMessage("plugin-a", "w", "drafts", "drafts", "folderdraft", 200, 1, "needle folderdraft"))
	mailSearchLegacy(t, cache, "plugin-a", "w", "drafts", "legacydraft", 300, 1, "needle legacydraft")
	if _, err := archive.CreateDraft(ctx, wsmailarchive.Draft{
		PluginID: "plugin-a", WorkspaceExtID: "w", Subject: "needle draftsubject", Body: "needle draftbody",
	}); err != nil {
		t.Fatalf("CreateDraft: %v", err)
	}

	store := NewStoreWithMailArchive(cache, archive)
	page, err := store.AuthorizedSearch(ctx, AuthorizedSearchQuery{AllowedPlugins: []string{"plugin-a"}, Query: "needle", Limit: 10})
	if err != nil || len(page.Hits) != 1 || page.Hits[0].ExtMsgID != "real" {
		t.Fatalf("authorized hits=%+v err=%v, want only real mail", authorizedHitIDs(page.Hits), err)
	}
	human, err := store.Search(ctx, SearchQuery{Domain: "mail", Query: "needle", Limit: 10})
	if err != nil || len(human.Hits) != 1 || human.Hits[0].ExtMsgID != "real" {
		t.Fatalf("human hits=%+v err=%v, want only real mail", hitIDs(human.Hits), err)
	}
	for _, query := range []string{"draftsubject", "draftbody", "folderdraft", "legacydraft"} {
		page, err = store.AuthorizedSearch(ctx, AuthorizedSearchQuery{AllowedPlugins: []string{"plugin-a"}, Query: query, Limit: 10})
		if err != nil || len(page.Hits) != 0 {
			t.Fatalf("draft term %q hits=%+v err=%v, want none", query, page.Hits, err)
		}
	}
}

func TestMailArchiveOptionsWiringAndEmptyAllowlist(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	archive := mailSearchArchive(t)
	mailSearchFolder(t, cache, "plugin-a", "w", "inbox", "inbox")
	authorizedTestPrefs(t, cache, "plugin-a", "w", "inbox", true, false)
	putArchiveMail(t, archive, mailSearchArchiveMessage("plugin-a", "w", "inbox", "inbox", "kept", 100, 1, "needle wired"))

	service := NewService(cache, nil, nil, Options{MailArchive: archive})
	page, err := service.AuthorizedSearch(ctx, AuthorizedSearchQuery{AllowedPlugins: []string{"plugin-a"}, Query: "needle", Limit: 10})
	if err != nil || len(page.Hits) != 1 || page.Hits[0].ExtMsgID != "kept" {
		t.Fatalf("Options.MailArchive wired search hits=%+v err=%v", page.Hits, err)
	}
	// A service without the option stays legacy-only (archive hit absent).
	plain := NewService(cache, nil, nil, Options{})
	page, err = plain.AuthorizedSearch(ctx, AuthorizedSearchQuery{AllowedPlugins: []string{"plugin-a"}, Query: "needle", Limit: 10})
	if err != nil || len(page.Hits) != 0 {
		t.Fatalf("unwired search hits=%+v err=%v, want none", page.Hits, err)
	}
	// Empty session allowlist denies before any store access, archive included.
	bare := &Store{mailArchive: archive}
	page, err = bare.AuthorizedSearch(ctx, AuthorizedSearchQuery{Query: "needle", Cursor: "malformed"})
	if err != nil || len(page.Hits) != 0 || page.NextCursor != "" {
		t.Fatalf("empty-allowlist search hits=%+v err=%v", page.Hits, err)
	}
}

// The same (plugin, workspace, ext_msg_id) in two chat conversations is two
// distinct messages: chat identity is unique only with conversation_ext_id.
// The archive copy shares the exact canonical five-tuple with the conv-a
// legacy row (equal ts/seq), so only that pair de-duplicates — preferring
// the archive copy and borrowing its empty snippet/sender name from the
// conv-a row alone, never from conv-b. Both Search and AuthorizedSearch
// must return both hits in full and one-by-one without losing the cursor.
func TestMailArchiveFederatedSearchSameExtMsgIDAcrossConversations(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	archive := mailSearchArchive(t)
	mailSearchFolder(t, cache, "plugin-a", "w", "conv-a", "inbox")
	mailSearchFolder(t, cache, "plugin-a", "w", "conv-b", "inbox")
	chatUpsert(t, cache, "plugin-a", authorizedTestRecord("chat.user", "w", "", "u-a", map[string]any{"display_name": "Sender Alpha"}))
	chatUpsert(t, cache, "plugin-a", authorizedTestRecord("chat.user", "w", "", "u-b", map[string]any{"display_name": "Sender Beta"}))
	authorizedTestPrefs(t, cache, "plugin-a", "w", "conv-a", true, false)
	authorizedTestPrefs(t, cache, "plugin-a", "w", "conv-b", true, false)
	legacyShared := func(conv, sender, text string) {
		chatUpsert(t, cache, "plugin-a", authorizedTestRecord("chat.message", "w", conv, "shared", map[string]any{
			"ts_ms": 100, "seq": 1, "text_md": text, "sender_ext_id": sender,
			"mail_meta": map[string]any{"subject": "legacy subject", "to": []any{"reader@example.invalid"}},
		}))
	}
	legacyShared("conv-a", "u-a", "needle legacyalpha")
	legacyShared("conv-b", "u-b", "needle legacybeta")
	archived := mailSearchArchiveMessage("plugin-a", "w", "conv-a", "inbox", "shared", 100, 1, "needle archiveplain")
	archived.PlainFallback = ""
	archived.TextMD = ""
	archived.Subject = "needle archivedsubject"
	archived.SenderName = ""
	archived.SenderExtID = "u-a"
	putArchiveMail(t, archive, archived)

	store := NewStoreWithMailArchive(cache, archive)
	wantIDs := []string{"plugin-a/w/conv-b/shared", "plugin-a/w/conv-a/shared"}

	page, err := store.Search(ctx, SearchQuery{Domain: "mail", Query: "needle", Limit: 10})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if got := hitIDs(page.Hits); strings.Join(got, ",") != strings.Join(wantIDs, ",") {
		t.Fatalf("Search hits=%v want=%v", got, wantIDs)
	}
	if page.Hits[0].Archived || page.Hits[0].Snippet != "needle legacybeta" {
		t.Fatalf("conv-b hit must stay the legacy copy: archived=%v snippet=%q", page.Hits[0].Archived, page.Hits[0].Snippet)
	}
	if !page.Hits[1].Archived || len(page.Hits[1].Attachments) != 1 || page.Hits[1].Attachments[0].BlobID != "archive-blob" {
		t.Fatalf("conv-a duplicate must prefer the archive copy: %+v", page.Hits[1].Message)
	}
	if page.Hits[1].Snippet != "needle legacyalpha" {
		t.Fatalf("conv-a snippet=%q, want same-conversation legacyalpha (no borrowing from conv-b)", page.Hits[1].Snippet)
	}

	// Human pagination at limit=1 across the tied five-tuples before
	// conversation_ext_id: a missing cursor here would lose conv-a.
	gotIDs := []string{}
	cursor := ""
	for i := 0; i < 4; i++ {
		paged, err := store.Search(ctx, SearchQuery{Domain: "mail", Query: "needle", Limit: 1, Cursor: cursor})
		if err != nil {
			t.Fatalf("Search page %d: %v", i, err)
		}
		if len(paged.Hits) != 1 {
			t.Fatalf("Search page %d hits=%+v cursor=%q", i, paged.Hits, paged.NextCursor)
		}
		gotIDs = append(gotIDs, hitIDs(paged.Hits)...)
		if paged.NextCursor == "" {
			if i != len(wantIDs)-1 {
				t.Fatalf("Search cursor ended early at page %d, got=%v want=%v", i, gotIDs, wantIDs)
			}
			break
		}
		cursor = paged.NextCursor
	}
	if strings.Join(gotIDs, ",") != strings.Join(wantIDs, ",") {
		t.Fatalf("Search paged ids=%v want=%v", gotIDs, wantIDs)
	}

	apage, err := store.AuthorizedSearch(ctx, AuthorizedSearchQuery{AllowedPlugins: []string{"plugin-a"}, Query: "needle", Limit: 10})
	if err != nil {
		t.Fatalf("AuthorizedSearch: %v", err)
	}
	if got := authorizedHitIDs(apage.Hits); strings.Join(got, ",") != strings.Join(wantIDs, ",") {
		t.Fatalf("AuthorizedSearch hits=%v want=%v", got, wantIDs)
	}
	if apage.Hits[0].Archived || apage.Hits[0].SenderDisplayName != "Sender Beta" || apage.Hits[0].Snippet != "needle legacybeta" {
		t.Fatalf("conv-b authorized hit must stay legacy: %+v snippet=%q", apage.Hits[0].AuthorizedMessage, apage.Hits[0].Snippet)
	}
	if !apage.Hits[1].Archived || apage.Hits[1].SenderDisplayName != "Sender Alpha" {
		t.Fatalf("conv-a authorized sender=%q archived=%v, want Sender Alpha borrowed from the same conversation only", apage.Hits[1].SenderDisplayName, apage.Hits[1].Archived)
	}
	if apage.Hits[1].Snippet != "needle legacyalpha" {
		t.Fatalf("conv-a authorized snippet=%q, want needle legacyalpha", apage.Hits[1].Snippet)
	}

	gotIDs = gotIDs[:0]
	cursor = ""
	for i := 0; i < 4; i++ {
		paged, err := store.AuthorizedSearch(ctx, AuthorizedSearchQuery{AllowedPlugins: []string{"plugin-a"}, Query: "needle", Limit: 1, Cursor: cursor})
		if err != nil {
			t.Fatalf("AuthorizedSearch page %d: %v", i, err)
		}
		if len(paged.Hits) != 1 {
			t.Fatalf("AuthorizedSearch page %d hits=%+v cursor=%q", i, paged.Hits, paged.NextCursor)
		}
		gotIDs = append(gotIDs, authorizedHitIDs(paged.Hits)...)
		if paged.NextCursor == "" {
			if i != len(wantIDs)-1 {
				t.Fatalf("AuthorizedSearch cursor ended early at page %d, got=%v want=%v", i, gotIDs, wantIDs)
			}
			break
		}
		cursor = paged.NextCursor
	}
	if strings.Join(gotIDs, ",") != strings.Join(wantIDs, ",") {
		t.Fatalf("AuthorizedSearch paged ids=%v want=%v", gotIDs, wantIDs)
	}
}

// Both stores preserve adapter IDs byte-exact (valid IDs are never
// trimmed), so a leading-space conversation ID must still dedupe to the
// archive copy and pass the authorized grant re-check under its exact
// original ID — without widening the grant to any other folder.
func TestMailArchiveFederatedSearchLeadingSpaceIDs(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	archive := mailSearchArchive(t)
	mailSearchFolder(t, cache, "plugin-a", "w", " inbox", "inbox")
	chatUpsert(t, cache, "plugin-a", authorizedTestRecord("chat.user", "w", "", "u1", map[string]any{"display_name": "Legacy Sender"}))
	authorizedTestPrefs(t, cache, "plugin-a", "w", " inbox", true, false)
	mailSearchLegacy(t, cache, "plugin-a", "w", " inbox", "sharedspace", 100, 1, "needle spacedlegacy")
	putArchiveMail(t, archive, mailSearchArchiveMessage("plugin-a", "w", " inbox", "inbox", "sharedspace", 100, 1, "needle spacedarchive"))

	store := NewStoreWithMailArchive(cache, archive)
	page, err := store.Search(ctx, SearchQuery{Domain: "mail", Query: "needle", Limit: 10})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(page.Hits) != 1 || !page.Hits[0].Archived || page.Hits[0].ConversationExtID != " inbox" || page.Hits[0].Snippet != "needle spacedarchive" {
		t.Fatalf("leading-space Search hits=%+v, want the single archive copy under its exact original ID %q", page.Hits, " inbox")
	}
	apage, err := store.AuthorizedSearch(ctx, AuthorizedSearchQuery{AllowedPlugins: []string{"plugin-a"}, Query: "needle", Limit: 10})
	if err != nil {
		t.Fatalf("AuthorizedSearch: %v", err)
	}
	if len(apage.Hits) != 1 || !apage.Hits[0].Archived || apage.Hits[0].ConversationExtID != " inbox" || apage.Hits[0].Snippet != "needle spacedarchive" {
		t.Fatalf("leading-space AuthorizedSearch hits=%+v, want the single archive copy under its exact original ID (grant re-check must not drop it)", apage.Hits)
	}
}

// A grant for one folder must never widen to a folder whose ID differs
// only by surrounding spaces, on either side of the federation: the
// legacy (chat) side joins prefs by exact ID, and the archive side
// matches grant tuples byte-exact. Each folder below carries one legacy
// live hit and one retained archive-only (deleted-on-server) hit, so
// both sides are exercised in both opt-in directions.
func TestMailArchiveFederatedAuthorizedSearchSpacedFolderGrantsExact(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	archive := mailSearchArchive(t)
	mailSearchFolder(t, cache, "plugin-a", "w", " inbox", "inbox")
	mailSearchFolder(t, cache, "plugin-a", "w", "inbox", "inbox")
	chatUpsert(t, cache, "plugin-a", authorizedTestRecord("chat.user", "w", "", "u1", map[string]any{"display_name": "Legacy Sender"}))
	mailSearchLegacy(t, cache, "plugin-a", "w", " inbox", "space-legacy", 100, 1, "needle spacelegacy")
	mailSearchLegacy(t, cache, "plugin-a", "w", "inbox", "plain-legacy", 200, 1, "needle plainlegacy")
	spaceRetained := mailSearchArchiveMessage("plugin-a", "w", " inbox", "inbox", "space-retained", 300, 1, "needle spaceretained")
	spaceRetained.ServerDeletedAt = "2023-11-15T00:00:00.000000000Z"
	putArchiveMail(t, archive, spaceRetained)
	plainRetained := mailSearchArchiveMessage("plugin-a", "w", "inbox", "inbox", "plain-retained", 400, 1, "needle plainretained")
	plainRetained.ServerDeletedAt = "2023-11-15T00:00:00.000000000Z"
	putArchiveMail(t, archive, plainRetained)

	store := NewStoreWithMailArchive(cache, archive)
	for _, tc := range []struct {
		opted, denied string
		want          []string
	}{
		{" inbox", "inbox", []string{"plugin-a/w/ inbox/space-retained", "plugin-a/w/ inbox/space-legacy"}},
		{"inbox", " inbox", []string{"plugin-a/w/inbox/plain-retained", "plugin-a/w/inbox/plain-legacy"}},
	} {
		authorizedTestPrefs(t, cache, "plugin-a", "w", tc.opted, true, false)
		authorizedTestPrefs(t, cache, "plugin-a", "w", tc.denied, false, false)
		page, err := store.AuthorizedSearch(ctx, AuthorizedSearchQuery{AllowedPlugins: []string{"plugin-a"}, Query: "needle", Limit: 10})
		if err != nil {
			t.Fatalf("AuthorizedSearch opted=%q: %v", tc.opted, err)
		}
		if got := authorizedHitIDs(page.Hits); strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Fatalf("AuthorizedSearch opted=%q hits=%v, want only the opted-in folder's legacy+retained hits %v", tc.opted, got, tc.want)
		}
		for _, hit := range page.Hits {
			if hit.ConversationExtID != tc.opted {
				t.Fatalf("AuthorizedSearch opted=%q leaked folder %q: %+v", tc.opted, hit.ConversationExtID, hit)
			}
		}
		// Retained archive copy first (newer sort key), legacy copy second.
		if !page.Hits[0].Archived || page.Hits[1].Archived {
			t.Fatalf("AuthorizedSearch opted=%q archived flags = %v/%v, want retained archive hit then legacy hit", tc.opted, page.Hits[0].Archived, page.Hits[1].Archived)
		}
	}
}

func TestArchiveMailMetaAuthoritativeFlagsAndRawHTMLStripped(t *testing.T) {
	base := wsmailarchive.Message{Subject: "s", RecipientsText: "r@example.invalid"}
	stale := base
	// Payload claims starred+unread and carries raw HTML; columns say neither.
	stale.MailMetaJSON = `{"subject":"s","is_starred":true,"is_unread":true,"body_html":"<script>alert(1)</script>"}`
	meta := archiveMailMeta(stale)
	if meta == nil {
		t.Fatal("meta=nil, want projected meta")
	}
	if meta.IsStarred || meta.IsUnread {
		t.Fatalf("stale payload flags survived: %+v", meta)
	}
	if meta.BodyHTML != "" {
		t.Fatalf("raw body_html leaked into search meta: %q", meta.BodyHTML)
	}

	// Reverse: columns true, payload false.
	fresh := base
	fresh.MailMetaJSON = `{"subject":"s","is_starred":false,"is_unread":false}`
	fresh.IsStarred, fresh.IsUnread = true, true
	meta = archiveMailMeta(fresh)
	if meta == nil || !meta.IsStarred || !meta.IsUnread {
		t.Fatalf("column flags not authoritative: %+v", meta)
	}

	// BodyHTML-only retained payload: dropping the raw HTML must still
	// leave a mail signal (non-nil meta), without loading/exposing HTML.
	only := wsmailarchive.Message{MailMetaJSON: `{"body_html":"<p>hi</p>"}`}
	meta = archiveMailMeta(only)
	if meta == nil {
		t.Fatal("BodyHTML-only meta=nil, want mail signal")
	}
	if meta.BodyHTML != "" {
		t.Fatalf("BodyHTML-only raw HTML leaked: %q", meta.BodyHTML)
	}

	if got := archiveMailMeta(wsmailarchive.Message{}); got != nil {
		t.Fatalf("empty message meta=%+v, want nil", got)
	}
}

// The flat recipients text joins To, Cc and Bcc, so it may name the To field
// only for rows that store no recipients by role.
func TestArchiveMailMetaKeepsCcAndBccOutOfTo(t *testing.T) {
	for _, tc := range []struct {
		name, meta string
		want       []string
	}{
		{"legacy", `{}`, []string{"a@corp.invalid", "b@corp.invalid"}},
		{"null to", `{"to":null}`, []string{"a@corp.invalid", "b@corp.invalid"}},
		{"to", `{"to":["a@corp.invalid"],"bcc":["b@corp.invalid"]}`, []string{"a@corp.invalid"}},
		{"bcc only", `{"bcc":["a@corp.invalid","b@corp.invalid"]}`, []string{}},
		{"empty to with cc and bcc", `{"to":[],"cc":["a@corp.invalid"],"bcc":["b@corp.invalid"]}`, []string{}},
		{"mistyped to with bcc", `{"to":"x","bcc":["b@corp.invalid"]}`, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := wsmailarchive.Message{Subject: "s", RecipientsText: "a@corp.invalid, b@corp.invalid", MailMetaJSON: tc.meta}
			if meta := archiveMailMeta(m); meta == nil || !slices.Equal(meta.To, tc.want) {
				t.Fatalf("meta=%+v, want to %v", meta, tc.want)
			}
		})
	}
}

func TestMailSearchArchiveFlagsReflectTogglesNotStalePayload(t *testing.T) {
	ctx := context.Background()
	cache := chatTestCache(t, NewProjector(nil, nil, nil))
	archive := mailSearchArchive(t)
	mailSearchFolder(t, cache, "plugin-a", "w", "inbox", "inbox")

	msg := mailSearchArchiveMessage("plugin-a", "w", "inbox", "inbox", "flagged", 100, 1, "needle flagged")
	// Ingest-time payload says starred+unread; columns (authoritative after
	// triage toggles) say neither.
	msg.MailMetaJSON = `{"subject":"archive subject","to":["reader@example.invalid"],"is_starred":true,"is_unread":true,"body_html":"<script>alert(1)</script>"}`
	putArchiveMail(t, archive, msg)

	store := NewStoreWithMailArchive(cache, archive)
	page, err := store.Search(ctx, SearchQuery{PluginID: "plugin-a", WorkspaceID: "w", Query: "needle", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Hits) != 1 {
		t.Fatalf("hits=%+v", page.Hits)
	}
	hit := page.Hits[0]
	if hit.MailMeta == nil {
		t.Fatal("hit MailMeta=nil")
	}
	if hit.MailMeta.IsStarred || hit.MailMeta.IsUnread {
		t.Fatalf("search reported stale flags: %+v", hit.MailMeta)
	}
	// Assert the field directly: json.Marshal escapes "<" as \u003c, so a
	// substring scan of the marshaled hit cannot detect a leaked "<script>".
	if hit.MailMeta.BodyHTML != "" {
		t.Fatalf("search hit leaked raw body_html: %q", hit.MailMeta.BodyHTML)
	}
}
