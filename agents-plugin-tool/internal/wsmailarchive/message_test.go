package wsmailarchive

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func testMessage(owner Owner, folder, subject string) Message {
	return Message{
		PluginID: owner.PluginID, WorkspaceExtID: owner.WorkspaceExtID, ExtMsgID: owner.ExtMsgID,
		FolderExtID: folder, FolderRole: folder,
		SortKey: 1700000000000, SortKeyText: "00001700000000000:00000000000000001",
		SentAt:      "2023-11-14T22:13:20.000000000Z",
		SenderExtID: "u1", SenderName: "Sender One", SenderEmail: "sender@example.invalid",
		Subject: subject, RecipientsText: "reader@example.invalid",
		PlainFallback: "body text", TextMD: "body text",
	}
}

func TestPutGetMessageAndFolderMove(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}

	// A referenced blob must be committed first; the envelope write then
	// retains the scoped reference atomically.
	blob, err := s.PutBlob(ctx, owner, strings.NewReader("payload-bytes"), "text/plain", nil, "")
	if err != nil {
		t.Fatalf("PutBlob: %v", err)
	}
	msg := testMessage(owner, "inbox", "Hello")
	msg.Attachments = []AttachmentRef{{Filename: "note.txt", MIME: "text/plain", SizeBytes: blob.SizeBytes, SHA256: blob.SHA256}}
	msg.MailMetaJSON = `{"subject":"Hello","to":["reader@example.invalid"]}`
	if err := s.PutMessage(ctx, msg); err != nil {
		t.Fatalf("PutMessage: %v", err)
	}
	got, found, err := s.GetMessage(ctx, "p1", "w1", "m1")
	if err != nil || !found {
		t.Fatalf("GetMessage found=%v err=%v", found, err)
	}
	if got.Subject != "Hello" || got.FolderExtID != "inbox" || got.ServerState != ServerStateLive {
		t.Fatalf("unexpected envelope: %+v", got)
	}
	if len(got.Attachments) != 1 || got.Attachments[0].SHA256 != blob.SHA256 || got.Attachments[0].SizeBytes != blob.SizeBytes {
		t.Fatalf("unexpected attachments: %+v", got.Attachments)
	}
	if owned, err := s.BlobOwnedBy(ctx, owner, blob.SHA256); err != nil || !owned {
		t.Fatalf("BlobOwnedBy = %v, %v", owned, err)
	}

	// Folder move: identity is plugin+workspace+message, folder changes.
	moved := testMessage(owner, "archive", "Hello")
	moved.ArchivedAt = got.ArchivedAt
	if err := s.PutMessage(ctx, moved); err != nil {
		t.Fatalf("PutMessage move: %v", err)
	}
	inboxList, err := s.ListMessages(ctx, "p1", "w1", "inbox", 10)
	if err != nil || len(inboxList) != 0 {
		t.Fatalf("old folder list = %+v, %v", inboxList, err)
	}
	archiveList, err := s.ListMessages(ctx, "p1", "w1", "archive", 10)
	if err != nil || len(archiveList) != 1 || archiveList[0].ExtMsgID != "m1" {
		t.Fatalf("new folder list = %+v, %v", archiveList, err)
	}
	// Replacing attachments clears the old scoped reference.
	if err := s.PutMessage(ctx, testMessage(owner, "archive", "Hello")); err != nil {
		t.Fatalf("PutMessage clear refs: %v", err)
	}
	if owned, err := s.BlobOwnedBy(ctx, owner, blob.SHA256); err != nil || owned {
		t.Fatalf("BlobOwnedBy after clear = %v, %v", owned, err)
	}
}

func TestPutMessageRefusesMissingBlobReference(t *testing.T) {
	s := openTestStore(t)
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
	msg := testMessage(owner, "inbox", "Missing blob")
	msg.Attachments = []AttachmentRef{{
		Filename: "ghost.bin", MIME: "application/octet-stream", SizeBytes: 3,
		SHA256: strings.Repeat("ab", 32),
	}}
	err := s.PutMessage(context.Background(), msg)
	if !errors.Is(err, ErrMessageBlobMissing) {
		t.Fatalf("PutMessage err = %v, want ErrMessageBlobMissing", err)
	}
	if _, found, err := s.GetMessage(context.Background(), "p1", "w1", "m1"); err != nil || found {
		t.Fatalf("no envelope may be retained: found=%v err=%v", found, err)
	}
}

func TestMarkServerDeletedRetainsEnvelopeAndArchivesOnlyRows(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
	if err := s.PutMessage(ctx, testMessage(owner, "inbox", "Keep me")); err != nil {
		t.Fatalf("PutMessage: %v", err)
	}
	at := time.Date(2026, 12, 21, 1, 0, 0, 0, time.UTC)
	if err := s.MarkMessageServerDeleted(ctx, "p1", "w1", "m1", "inbox", at); err != nil {
		t.Fatalf("MarkMessageServerDeleted: %v", err)
	}
	got, found, err := s.GetMessage(ctx, "p1", "w1", "m1")
	if err != nil || !found {
		t.Fatalf("GetMessage found=%v err=%v", found, err)
	}
	if got.ServerState != ServerStateDeleted || got.Subject != "Keep me" || got.PlainFallback != "body text" {
		t.Fatalf("deleted envelope must retain payload: %+v", got)
	}
	if got.ServerDeletedAt == "" {
		t.Fatalf("server_deleted_at must be recorded")
	}

	// Archive-only tombstone: placeholder created, later live upsert revives.
	if err := s.MarkMessageServerDeleted(ctx, "p1", "w1", "ghost", "inbox", at); err != nil {
		t.Fatalf("MarkMessageServerDeleted ghost: %v", err)
	}
	ghost, found, err := s.GetMessage(ctx, "p1", "w1", "ghost")
	if err != nil || !found || ghost.ServerState != ServerStateDeleted {
		t.Fatalf("ghost envelope = %+v found=%v err=%v", ghost, found, err)
	}
	ghostOwner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "ghost"}
	if err := s.PutMessage(ctx, testMessage(ghostOwner, "inbox", "Revived")); err != nil {
		t.Fatalf("PutMessage revive: %v", err)
	}
	revived, _, _ := s.GetMessage(ctx, "p1", "w1", "ghost")
	if revived.ServerState != ServerStateLive || revived.ServerDeletedAt != "" || revived.Subject != "Revived" {
		t.Fatalf("revived envelope = %+v", revived)
	}

	// PutMessage with ServerDeletedAt records deleted state directly.
	deleted := testMessage(Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m2"}, "inbox", "Gone")
	deleted.ServerDeletedAt = "2026-12-21T01:00:00.000000000Z"
	if err := s.PutMessage(ctx, deleted); err != nil {
		t.Fatalf("PutMessage deleted: %v", err)
	}
	gotDeleted, found, _ := s.GetMessage(ctx, "p1", "w1", "m2")
	if !found || gotDeleted.ServerState != ServerStateDeleted {
		t.Fatalf("deleted PutMessage = %+v found=%v", gotDeleted, found)
	}
}

func TestListMessagesBoundedAndOrdered(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	for i, id := range []string{"m1", "m2", "m3"} {
		owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: id}
		msg := testMessage(owner, "inbox", "subject "+id)
		msg.SortKeyText = string(rune('a' + i)) // a < b < c
		if err := s.PutMessage(ctx, msg); err != nil {
			t.Fatalf("PutMessage %s: %v", id, err)
		}
	}
	list, err := s.ListMessages(ctx, "p1", "w1", "inbox", 2)
	if err != nil || len(list) != 2 {
		t.Fatalf("bounded list = %+v err=%v", list, err)
	}
	if list[0].ExtMsgID != "m3" || list[1].ExtMsgID != "m2" {
		t.Fatalf("order = %s,%s want m3,m2", list[0].ExtMsgID, list[1].ExtMsgID)
	}
	def, err := s.ListMessages(ctx, "p1", "w1", "inbox", 0)
	if err != nil || len(def) != 3 {
		t.Fatalf("default list = %+v err=%v", def, err)
	}
	over, err := s.ListMessages(ctx, "p1", "w1", "inbox", 100000)
	if err != nil || len(over) != 3 {
		t.Fatalf("capped list = %+v err=%v", over, err)
	}
}

func TestPutMessageValidation(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	noFolder := testMessage(Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}, "", "x")
	if err := s.PutMessage(ctx, noFolder); !errors.Is(err, ErrInvalidMessage) {
		t.Fatalf("empty folder err = %v", err)
	}
	badJSON := testMessage(Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}, "inbox", "x")
	badJSON.MailMetaJSON = "{not-json"
	if err := s.PutMessage(ctx, badJSON); !errors.Is(err, ErrInvalidMessage) {
		t.Fatalf("bad mail_meta_json err = %v", err)
	}
	SetFolderRoleScope := testMessage(Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}, "inbox", "x")
	if err := s.PutMessage(ctx, SetFolderRoleScope); err != nil {
		t.Fatalf("PutMessage: %v", err)
	}
	if err := s.SetFolderRole(ctx, "p1", "w1", "inbox", "junk"); err != nil {
		t.Fatalf("SetFolderRole: %v", err)
	}
	got, found, _ := s.GetMessage(ctx, "p1", "w1", "m1")
	if !found || got.FolderRole != "junk" {
		t.Fatalf("folder role = %+v found=%v", got, found)
	}
}

func TestPutMessageRefusesForeignOwnerBlobReference(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	ownerA := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
	blob, err := s.PutBlob(ctx, ownerA, strings.NewReader("secret-bytes"), "text/plain", nil, "")
	if err != nil {
		t.Fatalf("PutBlob: %v", err)
	}
	// Another account/message that merely knows the hash gains nothing:
	// PutMessage requires an exact-owner reference in its transaction.
	ownerB := Owner{PluginID: "p2", WorkspaceExtID: "w1", ExtMsgID: "m2"}
	msgB := testMessage(ownerB, "inbox", "Foreign")
	msgB.Attachments = []AttachmentRef{{Filename: "note.txt", MIME: "text/plain", SizeBytes: blob.SizeBytes, SHA256: blob.SHA256}}
	if err := s.PutMessage(ctx, msgB); !errors.Is(err, ErrMessageBlobMissing) {
		t.Fatalf("foreign-owner PutMessage err = %v, want ErrMessageBlobMissing", err)
	}
	if _, found, err := s.GetMessage(ctx, "p2", "w1", "m2"); err != nil || found {
		t.Fatalf("foreign envelope must not be retained: found=%v err=%v", found, err)
	}
	if owned, err := s.BlobOwnedBy(ctx, ownerB, blob.SHA256); err != nil || owned {
		t.Fatalf("foreign owner must not hold reference: owned=%v err=%v", owned, err)
	}
	// Same plugin/workspace, different message: still not the exact owner.
	ownerC := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "other"}
	msgC := testMessage(ownerC, "inbox", "Sibling")
	msgC.Attachments = []AttachmentRef{{Filename: "note.txt", MIME: "text/plain", SizeBytes: blob.SizeBytes, SHA256: blob.SHA256}}
	if err := s.PutMessage(ctx, msgC); !errors.Is(err, ErrMessageBlobMissing) {
		t.Fatalf("sibling-owner PutMessage err = %v, want ErrMessageBlobMissing", err)
	}
}

func TestPutMessageRetainsDuplicateSHAAttachmentEntries(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
	blob, err := s.PutBlob(ctx, owner, strings.NewReader("shared-bytes"), "text/plain", nil, "")
	if err != nil {
		t.Fatalf("PutBlob: %v", err)
	}
	msg := testMessage(owner, "inbox", "Shared")
	msg.Attachments = []AttachmentRef{
		{Filename: "a.txt", MIME: "text/plain", SizeBytes: blob.SizeBytes, SHA256: blob.SHA256},
		{Filename: "b.txt", MIME: "text/plain", SizeBytes: blob.SizeBytes, SHA256: blob.SHA256},
	}
	if err := s.PutMessage(ctx, msg); err != nil {
		t.Fatalf("PutMessage: %v", err)
	}
	got, found, _ := s.GetMessage(ctx, "p1", "w1", "m1")
	if !found || len(got.Attachments) != 2 || got.Attachments[0].Filename != "a.txt" || got.Attachments[1].Filename != "b.txt" {
		t.Fatalf("both filenames sharing bytes must be retained: %+v", got.Attachments)
	}
	// Physical dedup only: exactly one mail_message_blobs reference row.
	var refs int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM mail_message_blobs WHERE plugin_id='p1' AND workspace_ext_id='w1' AND ext_msg_id='m1'`).Scan(&refs); err != nil {
		t.Fatalf("count refs: %v", err)
	}
	if refs != 1 {
		t.Fatalf("physical refs = %d, want 1", refs)
	}
}

func TestPutMessageDeletedPreservesArchivedContent(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
	blob, err := s.PutBlob(ctx, owner, strings.NewReader("keep-me"), "text/plain", nil, "")
	if err != nil {
		t.Fatalf("PutBlob: %v", err)
	}
	live := testMessage(owner, "inbox", "Keep subject")
	live.Attachments = []AttachmentRef{{Filename: "keep.txt", MIME: "text/plain", SizeBytes: blob.SizeBytes, SHA256: blob.SHA256}}
	live.MailMetaJSON = `{"subject":"Keep subject"}`
	if err := s.PutMessage(ctx, live); err != nil {
		t.Fatalf("PutMessage live: %v", err)
	}
	// Deleted-on-server payload that omits body/subject/attachments (the
	// server delete notice carries no payload) must not wipe the archive.
	deleted := Message{
		PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1", FolderExtID: "inbox",
		SortKey: live.SortKey, SortKeyText: live.SortKeyText,
		ServerDeletedAt: "2026-12-21T02:00:00.000000000Z",
	}
	if err := s.PutMessage(ctx, deleted); err != nil {
		t.Fatalf("PutMessage deleted: %v", err)
	}
	got, found, _ := s.GetMessage(ctx, "p1", "w1", "m1")
	if !found || got.ServerState != ServerStateDeleted {
		t.Fatalf("deleted envelope = %+v found=%v", got, found)
	}
	if got.Subject != "Keep subject" || got.TextMD != "body text" || got.PlainFallback != "body text" {
		t.Fatalf("deleted payload wiped archived content: %+v", got)
	}
	if len(got.Attachments) != 1 || got.Attachments[0].SHA256 != blob.SHA256 {
		t.Fatalf("deleted payload wiped attachments: %+v", got.Attachments)
	}
	if got.MailMetaJSON != `{"subject":"Keep subject"}` {
		t.Fatalf("deleted payload wiped mail_meta: %q", got.MailMetaJSON)
	}
}

func TestMarkServerDeletedFolderGuardAndSetFolderRoleNoRewrite(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
	if err := s.PutMessage(ctx, testMessage(owner, "new-folder", "Moved")); err != nil {
		t.Fatalf("PutMessage: %v", err)
	}
	at := time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)
	// Late tombstone addressed to the prior folder must not delete the
	// live row in its new folder.
	if err := s.MarkMessageServerDeleted(ctx, "p1", "w1", "m1", "old-folder", at); err != nil {
		t.Fatalf("Mark prior folder: %v", err)
	}
	got, _, _ := s.GetMessage(ctx, "p1", "w1", "m1")
	if got.ServerState != ServerStateLive {
		t.Fatalf("prior-folder tombstone marked moved message deleted: %+v", got)
	}
	// Tombstone for the current folder applies; replaying it rewrites
	// nothing (deleted_at preserved).
	if err := s.MarkMessageServerDeleted(ctx, "p1", "w1", "m1", "new-folder", at); err != nil {
		t.Fatalf("Mark current folder: %v", err)
	}
	first, _, _ := s.GetMessage(ctx, "p1", "w1", "m1")
	later := at.Add(time.Hour)
	if err := s.MarkMessageServerDeleted(ctx, "p1", "w1", "m1", "new-folder", later); err != nil {
		t.Fatalf("Mark replay: %v", err)
	}
	replayed, _, _ := s.GetMessage(ctx, "p1", "w1", "m1")
	if replayed.ServerState != ServerStateDeleted || replayed.ServerDeletedAt != first.ServerDeletedAt || replayed.UpdatedAt != first.UpdatedAt {
		t.Fatalf("replayed tombstone rewrote row: first=%+v replayed=%+v", first, replayed)
	}
	// Unchanged folder role rewrites nothing; a changed role updates.
	owner2 := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m2"}
	msg2 := testMessage(owner2, "inbox", "Role")
	msg2.FolderRole = "inbox"
	if err := s.PutMessage(ctx, msg2); err != nil {
		t.Fatalf("PutMessage m2: %v", err)
	}
	before, _, _ := s.GetMessage(ctx, "p1", "w1", "m2")
	if err := s.SetFolderRole(ctx, "p1", "w1", "inbox", "inbox"); err != nil {
		t.Fatalf("SetFolderRole unchanged: %v", err)
	}
	after, _, _ := s.GetMessage(ctx, "p1", "w1", "m2")
	if after.UpdatedAt != before.UpdatedAt || after.FolderRole != "inbox" {
		t.Fatalf("unchanged role rewrote row: before=%+v after=%+v", before, after)
	}
	if err := s.SetFolderRole(ctx, "p1", "w1", "inbox", "archive-role"); err != nil {
		t.Fatalf("SetFolderRole changed: %v", err)
	}
	changed, _, _ := s.GetMessage(ctx, "p1", "w1", "m2")
	if changed.FolderRole != "archive-role" {
		t.Fatalf("changed role not applied: %+v", changed)
	}
}

// TestSetFolderRoleBatchesBeyondOneBatchAndScopeExact seeds more differing
// rows than one batch on both sides of the target role and proves the
// batched range seeks still reconcile the whole folder, while rows that
// already carry the target role, other folders (including drafts), and
// other scopes keep their role and updated_at untouched.
func TestSetFolderRoleBatchesBeyondOneBatchAndScopeExact(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	const sentinel = "2000-01-01T00:00:00.000000000Z"
	const belowBatch = folderRoleBatchSize + 100 // role "aaa" < target "inbox"
	const aboveBatch = folderRoleBatchSize + 100 // role "zzz" > target "inbox"
	const atTarget = 3                           // role "inbox" == target
	const otherRows = 2 + 2 + 2 + 1              // drafts folder, other folder, other plugin, spaced plugin
	seeded := belowBatch + aboveBatch + atTarget + otherRows

	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		insert := func(pluginID, workspaceID, folderID, msgID, role string) error {
			_, err := tx.ExecContext(shielded, `
				INSERT INTO mail_archive_messages
				(plugin_id, workspace_ext_id, ext_msg_id, folder_ext_id, folder_role, sort_key, sent_at, subject, archived_at, updated_at)
				VALUES (?, ?, ?, ?, ?, 1, ?, 'folderrole token', ?, ?)`,
				pluginID, workspaceID, msgID, folderID, role, sentinel, sentinel, sentinel)
			return err
		}
		for i := 0; i < belowBatch; i++ {
			if err := insert("p1", "w1", "inbox", fmt.Sprintf("lt-%04d", i), "aaa"); err != nil {
				return err
			}
		}
		for i := 0; i < aboveBatch; i++ {
			if err := insert("p1", "w1", "inbox", fmt.Sprintf("gt-%04d", i), "zzz"); err != nil {
				return err
			}
		}
		for i := 0; i < atTarget; i++ {
			if err := insert("p1", "w1", "inbox", fmt.Sprintf("eq-%d", i), "inbox"); err != nil {
				return err
			}
		}
		for i := 0; i < 2; i++ {
			if err := insert("p1", "w1", "drafts-conv", fmt.Sprintf("draft-%d", i), "drafts"); err != nil {
				return err
			}
			if err := insert("p1", "w1", "other-folder", fmt.Sprintf("other-%d", i), "aaa"); err != nil {
				return err
			}
			if err := insert("p2", "w1", "inbox", fmt.Sprintf("foreign-%d", i), "aaa"); err != nil {
				return err
			}
		}
		return insert(" p1", "w1", "inbox", "spaced-0", "aaa")
	})
	if err != nil {
		t.Fatalf("seed folder-role rows: %v", err)
	}

	count := func(query string, args ...any) int {
		t.Helper()
		var n int
		err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
			return tx.QueryRowContext(shielded, query, args...).Scan(&n)
		})
		if err != nil {
			t.Fatalf("count %q: %v", query, err)
		}
		return n
	}
	updatedAt := func(msgID string) string {
		t.Helper()
		var out string
		err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
			return tx.QueryRowContext(shielded,
				`SELECT updated_at FROM mail_archive_messages WHERE ext_msg_id = ?`, msgID).Scan(&out)
		})
		if err != nil {
			t.Fatalf("updated_at %s: %v", msgID, err)
		}
		return out
	}

	if err := s.SetFolderRole(ctx, "p1", "w1", "inbox", "inbox"); err != nil {
		t.Fatalf("SetFolderRole: %v", err)
	}
	// Both ranges drained across batches: no differing role remains in the
	// target folder, and only the at-target rows kept the sentinel.
	if n := count(`SELECT COUNT(*) FROM mail_archive_messages WHERE plugin_id = 'p1' AND workspace_ext_id = 'w1' AND folder_ext_id = 'inbox' AND folder_role != 'inbox'`); n != 0 {
		t.Fatalf("differing roles remain in folder after batched update: %d", n)
	}
	if n := count(`SELECT COUNT(*) FROM mail_archive_messages WHERE plugin_id = 'p1' AND workspace_ext_id = 'w1' AND folder_ext_id = 'inbox' AND updated_at = ?`, sentinel); n != atTarget {
		t.Fatalf("at-target rows rewritten: sentinel count = %d, want %d", n, atTarget)
	}
	// Other folders/scopes are byte-exact untouched (drafts stays drafts).
	for _, tc := range []struct{ name, where string }{
		{"drafts folder", `plugin_id = 'p1' AND workspace_ext_id = 'w1' AND folder_ext_id = 'drafts-conv'`},
		{"other folder", `plugin_id = 'p1' AND workspace_ext_id = 'w1' AND folder_ext_id = 'other-folder'`},
		{"other plugin", `plugin_id = 'p2' AND workspace_ext_id = 'w1' AND folder_ext_id = 'inbox'`},
		{"spaced plugin", `plugin_id = ' p1' AND workspace_ext_id = 'w1' AND folder_ext_id = 'inbox'`},
	} {
		if n := count(`SELECT COUNT(*) FROM mail_archive_messages WHERE `+tc.where+` AND updated_at = ?`, sentinel); n == 0 {
			t.Fatalf("%s rows rewritten by SetFolderRole", tc.name)
		}
	}
	if n := count(`SELECT COUNT(*) FROM mail_archive_messages WHERE plugin_id = 'p1' AND workspace_ext_id = 'w1' AND folder_ext_id = 'drafts-conv' AND folder_role = 'drafts'`); n != 2 {
		t.Fatalf("drafts folder roles changed: %d, want 2 drafts rows", n)
	}
	// FTS content survives the role move untouched.
	if n := count(`SELECT COUNT(*) FROM mail_archive_fts WHERE mail_archive_fts MATCH 'folderrole'`); n != seeded {
		t.Fatalf("FTS rows after role change = %d, want seeded %d", n, seeded)
	}
	// A repeat with the now-current role rewrites nothing at all.
	before := updatedAt("lt-0000")
	if err := s.SetFolderRole(ctx, "p1", "w1", "inbox", "inbox"); err != nil {
		t.Fatalf("SetFolderRole unchanged repeat: %v", err)
	}
	if after := updatedAt("lt-0000"); after != before {
		t.Fatalf("unchanged repeat rewrote row: updated_at %q -> %q", before, after)
	}
	if n := count(`SELECT COUNT(*) FROM mail_archive_messages WHERE plugin_id = 'p1' AND workspace_ext_id = 'w1' AND folder_ext_id = 'inbox' AND updated_at = ?`, sentinel); n != atTarget {
		t.Fatalf("unchanged repeat touched sentinel rows: %d, want %d", n, atTarget)
	}
}

// TestSetFolderRoleRangeQueryPlanUsesCoveringIndex pins the deterministic
// plan for both range seeks: SEARCH via the covering folder-role index, no
// table scan and no re-sort. The literals mirror queryFolderRoleBatchTx.
func TestSetFolderRoleRangeQueryPlanUsesCoveringIndex(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	for _, tc := range []struct{ id, role string }{
		{"m1", "aaa"}, {"m2", "inbox"}, {"m3", "zzz"},
	} {
		msg := testMessage(Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: tc.id}, "inbox", "plan")
		msg.FolderRole = tc.role
		if err := s.PutMessage(ctx, msg); err != nil {
			t.Fatalf("PutMessage %s: %v", tc.id, err)
		}
	}
	for _, op := range []string{"<", ">"} {
		err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
			rows, err := tx.QueryContext(shielded,
				`EXPLAIN QUERY PLAN SELECT rowid FROM mail_archive_messages
				WHERE plugin_id = ? AND workspace_ext_id = ? AND folder_ext_id = ? AND folder_role `+op+` ?
				ORDER BY folder_role ASC, rowid ASC LIMIT ?`,
				"p1", "w1", "inbox", "inbox", folderRoleBatchSize)
			if err != nil {
				return err
			}
			defer rows.Close()
			var plan strings.Builder
			for rows.Next() {
				var id, parent, notUsed int
				var detail string
				if err := rows.Scan(&id, &parent, &notUsed, &detail); err != nil {
					return err
				}
				plan.WriteString(detail)
				plan.WriteString("\n")
			}
			if err := rows.Err(); err != nil {
				return err
			}
			text := plan.String()
			if !strings.Contains(text, "USING COVERING INDEX idx_mail_arch_folder_role") {
				t.Fatalf("folder_role %s plan does not use covering idx_mail_arch_folder_role:\n%s", op, text)
			}
			if strings.Contains(text, "TEMP B-TREE") {
				t.Fatalf("folder_role %s plan re-sorts:\n%s", op, text)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("EXPLAIN folder_role %s: %v", op, err)
		}
	}
}

func TestMessageFolderRetroScanMarkerAndLiveIDPaging(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	done, err := s.HasFolderRetroScan(ctx, "p1", "w1", "inbox")
	if err != nil || done {
		t.Fatalf("marker before scan = %v, %v", done, err)
	}
	for _, id := range []string{"b", "a", "c"} {
		owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: id}
		if err := s.PutMessage(ctx, testMessage(owner, "inbox", "s-"+id)); err != nil {
			t.Fatalf("PutMessage %s: %v", id, err)
		}
	}
	page1, err := s.ListLiveMessageIDsInFolder(ctx, "p1", "w1", "inbox", "", 2)
	if err != nil || len(page1) != 2 || page1[0] != "a" || page1[1] != "b" {
		t.Fatalf("page1 = %v, %v", page1, err)
	}
	page2, err := s.ListLiveMessageIDsInFolder(ctx, "p1", "w1", "inbox", page1[1], 2)
	if err != nil || len(page2) != 1 || page2[0] != "c" {
		t.Fatalf("page2 = %v, %v", page2, err)
	}
	if err := s.MarkFolderRetroScan(ctx, "p1", "w1", "inbox"); err != nil {
		t.Fatalf("MarkFolderRetroScan: %v", err)
	}
	done, err = s.HasFolderRetroScan(ctx, "p1", "w1", "inbox")
	if err != nil || !done {
		t.Fatalf("marker after scan = %v, %v", done, err)
	}
	// Deleted rows leave the live paging set.
	if err := s.MarkMessageServerDeleted(ctx, "p1", "w1", "a", "inbox", time.Now().UTC()); err != nil {
		t.Fatalf("Mark a: %v", err)
	}
	live, err := s.ListLiveMessageIDsInFolder(ctx, "p1", "w1", "inbox", "", 10)
	if err != nil || len(live) != 2 || live[0] != "b" || live[1] != "c" {
		t.Fatalf("live after delete = %v, %v", live, err)
	}
}

// Message IDs are stored byte-exact: a spaced identity is a distinct
// principal from its trimmed counterpart, and a server-delete addressed
// to the plain folder must not touch the spaced-folder row.
func TestMessageSpacedIDsExact(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	spacedOwner := Owner{PluginID: " p1", WorkspaceExtID: " w1", ExtMsgID: " m1"}
	spaced := testMessage(spacedOwner, " inbox", "Spaced")
	if err := s.PutMessage(ctx, spaced); err != nil {
		t.Fatalf("PutMessage spaced: %v", err)
	}
	got, found, err := s.GetMessage(ctx, " p1", " w1", " m1")
	if err != nil || !found || got.PluginID != " p1" || got.WorkspaceExtID != " w1" || got.ExtMsgID != " m1" || got.FolderExtID != " inbox" {
		t.Fatalf("GetMessage spaced = %+v found=%v err=%v, want byte-exact IDs", got, found, err)
	}
	if _, found, err := s.GetMessage(ctx, "p1", "w1", "m1"); err != nil || found {
		t.Fatalf("GetMessage trimmed found=%v err=%v, want false/nil", found, err)
	}
	// Folder guard differs by one leading space: no-op, row stays live.
	at := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)
	if err := s.MarkMessageServerDeleted(ctx, " p1", " w1", " m1", "inbox", at); err != nil {
		t.Fatalf("MarkMessageServerDeleted plain guard: %v", err)
	}
	got, found, err = s.GetMessage(ctx, " p1", " w1", " m1")
	if err != nil || !found || got.ServerState != ServerStateLive {
		t.Fatalf("plain-guard tombstone touched spaced row: %+v found=%v err=%v", got, found, err)
	}
	if err := s.MarkMessageServerDeleted(ctx, " p1", " w1", " m1", " inbox", at); err != nil {
		t.Fatalf("MarkMessageServerDeleted spaced guard: %v", err)
	}
	got, found, err = s.GetMessage(ctx, " p1", " w1", " m1")
	if err != nil || !found || got.ServerState != ServerStateDeleted {
		t.Fatalf("spaced-guard tombstone = %+v found=%v err=%v, want deleted_on_server", got, found, err)
	}
}

// TestPutMessageDeletedHTMLPairRetainAndReplace pins the sanitized-body /
// blocked-images pair semantics: a deleted-on-server payload that omits
// the body retains both archived fields together, while a deleted payload
// carrying a replacement body replaces the pair — an empty blocked list
// clears the previous one instead of resurrecting stale entries.
func TestPutMessageDeletedHTMLPairRetainAndReplace(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
	live := testMessage(owner, "inbox", "HTML subject")
	live.BodyHTMLSanitized = `<p>old</p><img data-blocked-src="https://tracker.example.invalid/p.gif" data-blocked-image-id="img-1" alt="p">`
	live.BlockedImagesJSON = `[{"id":"img-1","original_url":"https://tracker.example.invalid/p.gif","alt":"p"}]`
	if err := s.PutMessage(ctx, live); err != nil {
		t.Fatalf("PutMessage live: %v", err)
	}
	// Deleted-on-server notice that omits the body pair retains both.
	deleted := Message{
		PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1", FolderExtID: "inbox",
		SortKey: live.SortKey, SortKeyText: live.SortKeyText,
		ServerDeletedAt: "2026-12-21T02:00:00.000000000Z",
	}
	if err := s.PutMessage(ctx, deleted); err != nil {
		t.Fatalf("PutMessage deleted omit: %v", err)
	}
	got, found, _ := s.GetMessage(ctx, "p1", "w1", "m1")
	if !found || got.ServerState != ServerStateDeleted {
		t.Fatalf("deleted envelope = %+v found=%v", got, found)
	}
	if got.BodyHTMLSanitized != live.BodyHTMLSanitized || got.BlockedImagesJSON != live.BlockedImagesJSON {
		t.Fatalf("deleted omit did not retain HTML pair: sanitized=%q blocked=%q", got.BodyHTMLSanitized, got.BlockedImagesJSON)
	}
	// A deleted payload carrying a replacement body replaces the pair:
	// the new empty blocked list clears the old one.
	replacement := deleted
	replacement.BodyHTMLSanitized = "<p>new</p>"
	replacement.BlockedImagesJSON = "[]"
	replacement.ServerDeletedAt = "2026-12-21T03:00:00.000000000Z"
	if err := s.PutMessage(ctx, replacement); err != nil {
		t.Fatalf("PutMessage deleted replacement: %v", err)
	}
	got, found, _ = s.GetMessage(ctx, "p1", "w1", "m1")
	if !found || got.BodyHTMLSanitized != "<p>new</p>" {
		t.Fatalf("replacement body = %q found=%v, want <p>new</p>", got.BodyHTMLSanitized, found)
	}
	if got.BlockedImagesJSON != "[]" {
		t.Fatalf("blocked list after replacement = %q, want [] cleared", got.BlockedImagesJSON)
	}
	// A live replacement with blocked images stores the new pair.
	revived := testMessage(owner, "inbox", "HTML subject")
	revived.BodyHTMLSanitized = `<img data-blocked-src="https://other.example.invalid/q.gif" data-blocked-image-id="img-1" alt="q">`
	revived.BlockedImagesJSON = `[{"id":"img-1","original_url":"https://other.example.invalid/q.gif","alt":"q"}]`
	if err := s.PutMessage(ctx, revived); err != nil {
		t.Fatalf("PutMessage live replacement: %v", err)
	}
	got, _, _ = s.GetMessage(ctx, "p1", "w1", "m1")
	if got.ServerState != ServerStateLive || got.BlockedImagesJSON != revived.BlockedImagesJSON {
		t.Fatalf("live replacement = %+v", got)
	}
}
