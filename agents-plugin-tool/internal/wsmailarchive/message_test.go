package wsmailarchive

import (
	"context"
	"errors"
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
