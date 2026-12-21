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
