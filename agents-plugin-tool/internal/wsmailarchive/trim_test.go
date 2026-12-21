package wsmailarchive

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func mustPutBlob(t *testing.T, s *Store, owner Owner, payload []byte) Blob {
	t.Helper()
	blob, err := s.PutBlob(context.Background(), owner, bytes.NewReader(payload), "", nil, "")
	if err != nil {
		t.Fatalf("PutBlob %s/%s: %v", owner.PluginID, owner.ExtMsgID, err)
	}
	return blob
}

func putTrimMessage(t *testing.T, s *Store, owner Owner, folder, sentAt string, attachments []AttachmentRef, sizeBytes int64) Message {
	t.Helper()
	msg := testMessage(owner, folder, "trim subject "+owner.ExtMsgID)
	msg.SentAt = sentAt
	msg.Attachments = attachments
	msg.SizeBytes = sizeBytes
	if err := s.PutMessage(context.Background(), msg); err != nil {
		t.Fatalf("PutMessage %s: %v", owner.ExtMsgID, err)
	}
	return msg
}

func mustTrim(t *testing.T, s *Store, req MailArchiveTrimRequest) MailArchiveTrimResult {
	t.Helper()
	res, err := s.Trim(context.Background(), req)
	if err != nil {
		t.Fatalf("Trim %+v: %v", req, err)
	}
	return res
}

func mustGetMessage(t *testing.T, s *Store, pluginID, workspaceExtID, extMsgID string) (Message, bool) {
	t.Helper()
	msg, found, err := s.GetMessage(context.Background(), pluginID, workspaceExtID, extMsgID)
	if err != nil {
		t.Fatalf("GetMessage %s: %v", extMsgID, err)
	}
	return msg, found
}

func TestTrimDryRunVsRealFilters(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	scope := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m-old-inbox"}
	oldBlob := mustPutBlob(t, s, scope, makePayload(100))
	putTrimMessage(t, s, scope, "inbox", "2023-01-01T00:00:00.000000000Z",
		[]AttachmentRef{{Filename: "old.bin", SizeBytes: oldBlob.SizeBytes, SHA256: oldBlob.SHA256}}, oldBlob.SizeBytes)

	newOwner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m-new-inbox"}
	putTrimMessage(t, s, newOwner, "inbox", "2024-06-01T00:00:00.000000000Z", nil, 0)

	archOwner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m-old-archive"}
	putTrimMessage(t, s, archOwner, "archive", "2023-02-01T00:00:00.000000000Z", nil, 0)

	delOwner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m-old-deleted"}
	putTrimMessage(t, s, delOwner, "inbox", "2023-03-01T00:00:00.000000000Z", nil, 0)
	if err := s.MarkMessageServerDeleted(ctx, "p1", "w1", "m-old-deleted", "inbox", time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}

	otherWS := Owner{PluginID: "p1", WorkspaceExtID: "w2", ExtMsgID: "m-other-ws"}
	putTrimMessage(t, s, otherWS, "inbox", "2023-01-01T00:00:00.000000000Z", nil, 0)

	req := MailArchiveTrimRequest{
		PluginID: "p1", WorkspaceExtID: "w1",
		BeforeTS: "2024-01-01T00:00:00Z", DryRun: true,
	}
	dry := mustTrim(t, s, req)
	if dry.MatchedMessages != 3 || dry.DeletedMessages != 0 || dry.VacuumPages != 0 {
		t.Fatalf("dry = %+v, want matched=3 deleted=0 vacuum=0", dry)
	}
	if dry.FreedBlobs != 1 || dry.FreedBytes != 100 {
		t.Fatalf("dry freed blobs/bytes = %d/%d, want 1/100", dry.FreedBlobs, dry.FreedBytes)
	}
	if dry.DBSizeBytes <= 0 {
		t.Fatalf("dry DBSizeBytes = %d, want > 0", dry.DBSizeBytes)
	}
	// Dry run is read-only: every matched row and blob survives.
	for _, id := range []string{"m-old-inbox", "m-old-archive", "m-old-deleted"} {
		if _, found := mustGetMessage(t, s, "p1", "w1", id); !found {
			t.Fatalf("dry run deleted %s", id)
		}
	}
	if owned, err := s.BlobOwnedBy(ctx, scope, oldBlob.SHA256); err != nil || !owned {
		t.Fatalf("dry run dropped blob ownership: %v %v", owned, err)
	}

	req.DryRun = false
	real := mustTrim(t, s, req)
	if real.MatchedMessages != 3 || real.DeletedMessages != 3 {
		t.Fatalf("real = %+v, want matched=deleted=3", real)
	}
	if real.FreedBlobs != dry.FreedBlobs || real.FreedBytes != dry.FreedBytes {
		t.Fatalf("real freed %d/%d != dry preview %d/%d", real.FreedBlobs, real.FreedBytes, dry.FreedBlobs, dry.FreedBytes)
	}
	for _, id := range []string{"m-old-inbox", "m-old-archive", "m-old-deleted"} {
		if _, found := mustGetMessage(t, s, "p1", "w1", id); found {
			t.Fatalf("real trim kept %s", id)
		}
	}
	if _, found := mustGetMessage(t, s, "p1", "w1", "m-new-inbox"); !found {
		t.Fatal("real trim deleted a post-cutoff message")
	}
	if _, found := mustGetMessage(t, s, "p1", "w2", "m-other-ws"); !found {
		t.Fatal("real trim crossed into another workspace scope")
	}
	if got := countRows(t, s, `SELECT COUNT(*) FROM mail_blob_chunks WHERE sha256 = ?`, oldBlob.SHA256); got != 0 {
		t.Fatalf("freed blob chunks = %d, want 0", got)
	}
	if _, _, err := s.OpenBlob(ctx, scope, oldBlob.SHA256); !errors.Is(err, ErrBlobNotFound) {
		t.Fatalf("OpenBlob freed = %v, want ErrBlobNotFound", err)
	}
}

func TestTrimValidationRejectsUnsafeSelectors(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	cases := map[string]MailArchiveTrimRequest{
		"empty request":        {},
		"plugin only":          {PluginID: "p1"},
		"workspace only":       {WorkspaceExtID: "w1"},
		"blank plugin":         {PluginID: "  ", WorkspaceExtID: "w1", DeletedOnServerOnly: true},
		"no selector":          {PluginID: "p1", WorkspaceExtID: "w1"},
		"bad month":            {PluginID: "p1", WorkspaceExtID: "w1", BeforeTS: "2024-13-01T00:00:00Z"},
		"bad date text":        {PluginID: "p1", WorkspaceExtID: "w1", BeforeTS: "yesterday"},
		"blank folder entry":   {PluginID: "p1", WorkspaceExtID: "w1", FolderExtIDs: []string{"  "}},
		"trailing blank entry": {PluginID: "p1", WorkspaceExtID: "w1", FolderExtIDs: []string{"inbox", ""}},
		"negative threshold":   {PluginID: "p1", WorkspaceExtID: "w1", AttachmentsOverBytes: -1},
	}
	for name, req := range cases {
		if _, err := s.Trim(ctx, req); !errors.Is(err, ErrInvalidTrimRequest) {
			t.Errorf("%s: Trim err = %v, want ErrInvalidTrimRequest", name, err)
		}
		req.DryRun = true
		if _, err := s.Trim(ctx, req); !errors.Is(err, ErrInvalidTrimRequest) {
			t.Errorf("%s (dry): Trim err = %v, want ErrInvalidTrimRequest", name, err)
		}
	}
	// A scoped deleted-only selector on an empty archive is valid.
	res := mustTrim(t, s, MailArchiveTrimRequest{PluginID: "p1", WorkspaceExtID: "w1", DeletedOnServerOnly: true, DryRun: true})
	if res.MatchedMessages != 0 || res.FreedBlobs != 0 {
		t.Fatalf("valid empty trim = %+v, want zeros", res)
	}
}

func TestTrimDeletedOnServerOnlyAndDateBoundary(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	at := time.Date(2024, 2, 1, 0, 0, 0, 0, time.UTC)
	mk := func(id, sentAt string, deleted bool) {
		owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: id}
		putTrimMessage(t, s, owner, "inbox", sentAt, nil, 0)
		if deleted {
			if err := s.MarkMessageServerDeleted(ctx, "p1", "w1", id, "inbox", at); err != nil {
				t.Fatal(err)
			}
		}
	}
	mk("m-boundary", "2024-01-01T00:00:00.000000000Z", false)
	mk("m-before-live", "2023-12-31T23:59:59.000000000Z", false)
	mk("m-before-deleted", "2023-06-01T00:00:00.000000000Z", true)
	mk("m-after-deleted", "2024-06-01T00:00:00.000000000Z", true)

	dry := mustTrim(t, s, MailArchiveTrimRequest{
		PluginID: "p1", WorkspaceExtID: "w1", DeletedOnServerOnly: true, DryRun: true,
	})
	if dry.MatchedMessages != 2 {
		t.Fatalf("deleted-only dry matched = %d, want 2", dry.MatchedMessages)
	}
	// Strictly-before cutoff: the boundary message is excluded, and an
	// offset-form cutoff normalizes to the same instant.
	for _, before := range []string{"2024-01-01T00:00:00Z", "2024-01-01T09:00:00+09:00"} {
		res := mustTrim(t, s, MailArchiveTrimRequest{
			PluginID: "p1", WorkspaceExtID: "w1", BeforeTS: before, DryRun: true,
		})
		if res.MatchedMessages != 2 {
			t.Fatalf("before %q matched = %d, want 2 (strict before, boundary excluded)", before, res.MatchedMessages)
		}
	}

	real := mustTrim(t, s, MailArchiveTrimRequest{
		PluginID: "p1", WorkspaceExtID: "w1", DeletedOnServerOnly: true,
	})
	if real.DeletedMessages != 2 {
		t.Fatalf("deleted-only real deleted = %d, want 2", real.DeletedMessages)
	}
	for _, id := range []string{"m-before-deleted", "m-after-deleted"} {
		if _, found := mustGetMessage(t, s, "p1", "w1", id); found {
			t.Fatalf("deleted-only trim kept %s", id)
		}
	}
	for _, id := range []string{"m-boundary", "m-before-live"} {
		if _, found := mustGetMessage(t, s, "p1", "w1", id); !found {
			t.Fatalf("deleted-only trim removed live %s", id)
		}
	}
}

func TestTrimMoreThanBatchDeletesAllAndTerminates(t *testing.T) {
	s := openTestStore(t)
	const total = trimBatchSize + 5
	for i := 0; i < total; i++ {
		owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: fmt.Sprintf("bulk-%04d", i)}
		blob := mustPutBlob(t, s, owner, makePayload(64+i))
		putTrimMessage(t, s, owner, "bulk", "2023-01-01T00:00:00.000000000Z",
			[]AttachmentRef{{Filename: "b.bin", SizeBytes: blob.SizeBytes, SHA256: blob.SHA256}}, blob.SizeBytes)
	}
	res := mustTrim(t, s, MailArchiveTrimRequest{
		PluginID: "p1", WorkspaceExtID: "w1", FolderExtIDs: []string{"bulk"},
	})
	if res.MatchedMessages != total || res.DeletedMessages != total {
		t.Fatalf("bulk trim = %+v, want matched=deleted=%d", res, total)
	}
	if res.FreedBlobs != total {
		t.Fatalf("bulk trim freed blobs = %d, want %d (GC across batches)", res.FreedBlobs, total)
	}
	list, err := s.ListMessages(context.Background(), "p1", "w1", "bulk", 10)
	if err != nil || len(list) != 0 {
		t.Fatalf("bulk folder after trim = %d rows, %v", len(list), err)
	}
	if got := countRows(t, s, `SELECT COUNT(*) FROM mail_blobs`); got != 0 {
		t.Fatalf("blobs after bulk trim = %d, want 0", got)
	}
}

func TestTrimStripLargeAttachmentsOnlyWithMatchingMetadata(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
	bigPayload := makePayload(3000)
	bigBlob := mustPutBlob(t, s, owner, bigPayload)              // zebrablob: metadata+blob > N, shared below
	smallBlob := mustPutBlob(t, s, owner, makePayload(10))       // small kept
	fakeBigBlob := mustPutBlob(t, s, owner, makePayload(20))     // entry claims 5000, blob is 20: kept
	fakeSmallBlob := mustPutBlob(t, s, owner, makePayload(3001)) // entry claims 5, blob is 3001: kept
	otherOwner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m2"}
	_ = mustPutBlob(t, s, otherOwner, bigPayload) // same blob, unmatched message keeps ref
	putTrimMessage(t, s, otherOwner, "other", "2023-01-01T00:00:00.000000000Z",
		[]AttachmentRef{{Filename: "zebrablob.bin", SizeBytes: bigBlob.SizeBytes, SHA256: bigBlob.SHA256}}, bigBlob.SizeBytes)

	draft, err := s.CreateDraft(ctx, Draft{DraftID: "d1", PluginID: "p1", WorkspaceExtID: "w1"})
	if err != nil {
		t.Fatal(err)
	}
	_ = mustPutBlob(t, s, draft.Owner(), bigPayload) // draft ref also keeps the blob

	attachments := []AttachmentRef{
		{Filename: "zebrablob.bin", SizeBytes: 3000, SHA256: bigBlob.SHA256},
		{Filename: "small.txt", SizeBytes: 10, SHA256: smallBlob.SHA256},
		{Filename: "extlink", ExternalLink: true, URL: "https://files.example.invalid/big", SizeBytes: 99999},
		{Filename: "fakebig.bin", SizeBytes: 5000, SHA256: fakeBigBlob.SHA256},
		{Filename: "fakesmall.bin", SizeBytes: 5, SHA256: fakeSmallBlob.SHA256},
	}
	const totalSize = 3000 + 10 + 99999 + 5000 + 5
	putTrimMessage(t, s, owner, "inbox", "2023-01-01T00:00:00.000000000Z", attachments, totalSize)

	if got := countRows(t, s, `SELECT COUNT(*) FROM mail_archive_fts WHERE mail_archive_fts MATCH ?`, "zebrablob"); got != 2 {
		// Both m1 and the unmatched-folder m2 index the filename pre-strip.
		t.Fatalf("FTS zebrablob before strip = %d, want 2", got)
	}

	req := MailArchiveTrimRequest{
		PluginID: "p1", WorkspaceExtID: "w1", FolderExtIDs: []string{"inbox"},
		AttachmentsOverBytes: 1000, DryRun: true,
	}
	dry := mustTrim(t, s, req)
	if dry.MatchedMessages != 1 || dry.DeletedMessages != 0 {
		t.Fatalf("strip dry = %+v, want matched=1 deleted=0", dry)
	}
	if dry.FreedBlobs != 0 || dry.FreedBytes != 0 {
		t.Fatalf("strip dry freed %d/%d, want 0 (blob shared by draft and unmatched message)", dry.FreedBlobs, dry.FreedBytes)
	}
	before, found := mustGetMessage(t, s, "p1", "w1", "m1")
	if !found || len(before.Attachments) != 5 {
		t.Fatalf("dry strip mutated message: found=%v attachments=%d", found, len(before.Attachments))
	}

	req.DryRun = false
	real := mustTrim(t, s, req)
	if real.MatchedMessages != dry.MatchedMessages || real.FreedBlobs != dry.FreedBlobs || real.FreedBytes != dry.FreedBytes {
		t.Fatalf("real %+v != dry %+v", real, dry)
	}
	got, found := mustGetMessage(t, s, "p1", "w1", "m1")
	if !found {
		t.Fatal("strip deleted the envelope")
	}
	names := map[string]bool{}
	for _, ref := range got.Attachments {
		names[ref.Filename] = true
	}
	for _, gone := range []string{"zebrablob.bin"} {
		if names[gone] {
			t.Fatalf("stripped entry %s retained: %+v", gone, got.Attachments)
		}
	}
	for _, kept := range []string{"small.txt", "extlink", "fakebig.bin", "fakesmall.bin"} {
		if !names[kept] {
			t.Fatalf("entry %s wrongly stripped: %+v", kept, got.Attachments)
		}
	}
	if !got.HasAttachments {
		t.Fatal("HasAttachments = false with remaining entries")
	}
	if got.SizeBytes != totalSize-3000 {
		t.Fatalf("SizeBytes after strip = %d, want %d", got.SizeBytes, totalSize-3000)
	}
	if strings.Contains(got.AttachmentNames, "zebrablob") {
		t.Fatalf("AttachmentNames still names stripped file: %q", got.AttachmentNames)
	}
	if got2 := countRows(t, s, `SELECT COUNT(*) FROM mail_archive_fts WHERE mail_archive_fts MATCH ?`, "zebrablob"); got2 != 1 {
		// m2 (unmatched folder) still has zebrablob; m1 FTS entry must not.
		t.Fatalf("FTS zebrablob after strip = %d, want 1 (only unmatched m2)", got2)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM mail_archive_fts WHERE mail_archive_fts MATCH ? AND rowid = (SELECT rowid FROM mail_archive_messages WHERE ext_msg_id = 'm1')`, "zebrablob"); n != 0 {
		t.Fatalf("m1 FTS still matches stripped attachment (%d)", n)
	}
	// Shared blob survives via both unmatched message and draft.
	if _, body := readBlobAll(t, s, otherOwner, bigBlob.SHA256); !bytes.Equal(body, bigPayload) {
		t.Fatal("unmatched message blob read mismatch after strip")
	}
	if _, body := readBlobAll(t, s, draft.Owner(), bigBlob.SHA256); !bytes.Equal(body, bigPayload) {
		t.Fatal("draft blob read mismatch after strip")
	}
	if owned, err := s.BlobOwnedBy(ctx, owner, bigBlob.SHA256); err != nil || owned {
		t.Fatalf("m1 still owns stripped blob: %v %v", owned, err)
	}

	// Sole-owned big attachment: strip frees it and clears the flags.
	owner3 := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m3"}
	blob3 := mustPutBlob(t, s, owner3, makePayload(2000))
	putTrimMessage(t, s, owner3, "inbox", "2023-01-01T00:00:00.000000000Z",
		[]AttachmentRef{{Filename: "only.bin", SizeBytes: blob3.SizeBytes, SHA256: blob3.SHA256}}, blob3.SizeBytes)
	dry3 := mustTrim(t, s, MailArchiveTrimRequest{
		PluginID: "p1", WorkspaceExtID: "w1", FolderExtIDs: []string{"inbox"},
		AttachmentsOverBytes: 1000, DryRun: true,
	})
	if dry3.MatchedMessages != 1 || dry3.FreedBlobs != 1 || dry3.FreedBytes != 2000 {
		t.Fatalf("sole-owner strip dry = %+v, want matched=1 freed=1/2000", dry3)
	}
	real3 := mustTrim(t, s, MailArchiveTrimRequest{
		PluginID: "p1", WorkspaceExtID: "w1", FolderExtIDs: []string{"inbox"},
		AttachmentsOverBytes: 1000,
	})
	if real3.MatchedMessages != 1 || real3.FreedBlobs != 1 || real3.FreedBytes != 2000 || real3.DeletedMessages != 0 {
		t.Fatalf("sole-owner strip real = %+v", real3)
	}
	got3, _ := mustGetMessage(t, s, "p1", "w1", "m3")
	if got3.HasAttachments || len(got3.Attachments) != 0 || got3.SizeBytes != 0 {
		t.Fatalf("m3 after sole strip: has=%v attachments=%d size=%d", got3.HasAttachments, len(got3.Attachments), got3.SizeBytes)
	}
	if _, _, err := s.OpenBlob(ctx, owner3, blob3.SHA256); !errors.Is(err, ErrBlobNotFound) {
		t.Fatalf("OpenBlob sole stripped = %v, want ErrBlobNotFound", err)
	}
}

func TestTrimSharedDraftAndMessageRefsSurviveGC(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	payload := makePayload(500)
	ownerA := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m-a"}
	ownerB := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m-b"}
	shared := mustPutBlob(t, s, ownerA, payload)
	_ = mustPutBlob(t, s, ownerB, payload)
	sole := mustPutBlob(t, s, ownerA, makePayload(123))
	draft, err := s.CreateDraft(ctx, Draft{DraftID: "d1", PluginID: "p1", WorkspaceExtID: "w1"})
	if err != nil {
		t.Fatal(err)
	}
	_ = mustPutBlob(t, s, draft.Owner(), payload)

	putTrimMessage(t, s, ownerA, "old", "2023-01-01T00:00:00.000000000Z",
		[]AttachmentRef{
			{Filename: "shared.bin", SizeBytes: shared.SizeBytes, SHA256: shared.SHA256},
			{Filename: "sole.bin", SizeBytes: sole.SizeBytes, SHA256: sole.SHA256},
		}, shared.SizeBytes+sole.SizeBytes)
	putTrimMessage(t, s, ownerB, "keep", "2023-01-01T00:00:00.000000000Z",
		[]AttachmentRef{{Filename: "shared.bin", SizeBytes: shared.SizeBytes, SHA256: shared.SHA256}}, shared.SizeBytes)

	res := mustTrim(t, s, MailArchiveTrimRequest{
		PluginID: "p1", WorkspaceExtID: "w1", FolderExtIDs: []string{"old"},
	})
	if res.DeletedMessages != 1 || res.FreedBlobs != 1 || res.FreedBytes != sole.SizeBytes {
		t.Fatalf("trim old = %+v, want deleted=1 freed sole only (%d bytes)", res, sole.SizeBytes)
	}
	if _, body := readBlobAll(t, s, ownerB, shared.SHA256); !bytes.Equal(body, payload) {
		t.Fatal("shared blob lost after first message trim")
	}

	res = mustTrim(t, s, MailArchiveTrimRequest{
		PluginID: "p1", WorkspaceExtID: "w1", FolderExtIDs: []string{"keep"},
	})
	if res.DeletedMessages != 1 || res.FreedBlobs != 0 {
		t.Fatalf("trim keep = %+v, want deleted=1 freed=0 (draft still owns)", res)
	}
	if _, body := readBlobAll(t, s, draft.Owner(), shared.SHA256); !bytes.Equal(body, payload) {
		t.Fatal("draft blob lost after last message trim")
	}

	// Explicit draft delete releases the final reference and GCs the blob.
	if _, err := s.DeleteDraft(ctx, "p1", "w1", "d1"); err != nil {
		t.Fatal(err)
	}
	if got := countRows(t, s, `SELECT COUNT(*) FROM mail_blobs WHERE sha256 = ?`, shared.SHA256); got != 0 {
		t.Fatalf("shared blob rows after draft delete = %d, want 0", got)
	}
}

func TestTrimVacuumShrinksFile(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m-big"}
	big := mustPutBlob(t, s, owner, makePayload(2<<20))
	putTrimMessage(t, s, owner, "inbox", "2023-01-01T00:00:00.000000000Z",
		[]AttachmentRef{{Filename: "huge.bin", SizeBytes: big.SizeBytes, SHA256: big.SHA256}}, big.SizeBytes)
	if err := s.Checkpoint(ctx); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	beforeSize := info.Size()

	res := mustTrim(t, s, MailArchiveTrimRequest{
		PluginID: "p1", WorkspaceExtID: "w1", FolderExtIDs: []string{"inbox"},
	})
	if res.DeletedMessages != 1 || res.FreedBlobs != 1 {
		t.Fatalf("vacuum trim = %+v, want deleted=1 freed=1", res)
	}
	if res.VacuumPages <= vacuumPagesPerCall {
		t.Fatalf("VacuumPages = %d, want > %d (multiple drained 128-page calls)", res.VacuumPages, vacuumPagesPerCall)
	}
	info, err = os.Stat(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() >= beforeSize {
		t.Fatalf("file size after trim = %d, want < %d", info.Size(), beforeSize)
	}
	if beforeSize-info.Size() < 1<<20 {
		t.Fatalf("file shrank by only %d bytes, want >= 1MiB of the 2MiB blob", beforeSize-info.Size())
	}
	if res.DBSizeBytes <= 0 || res.DBSizeBytes >= beforeSize {
		t.Fatalf("result DBSizeBytes = %d, want 0 < size < before %d", res.DBSizeBytes, beforeSize)
	}
	stats, err := s.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stats.DBSizeBytes != res.DBSizeBytes {
		t.Fatalf("stats DBSizeBytes %d != trim result %d", stats.DBSizeBytes, res.DBSizeBytes)
	}
}

func TestStatsCountsBlobsDraftsAndBackfill(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	ownerA := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
	ownerB := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m2"}
	shared := mustPutBlob(t, s, ownerA, makePayload(100))
	_ = mustPutBlob(t, s, ownerB, makePayload(100))
	putTrimMessage(t, s, ownerA, "inbox", "2023-01-01T00:00:00.000000000Z",
		[]AttachmentRef{{Filename: "s.bin", SizeBytes: shared.SizeBytes, SHA256: shared.SHA256}}, shared.SizeBytes)
	putTrimMessage(t, s, ownerB, "inbox", "2023-01-02T00:00:00.000000000Z", nil, 0)
	if err := s.MarkMessageServerDeleted(ctx, "p1", "w1", "m2", "inbox", time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateDraft(ctx, Draft{DraftID: "d1", PluginID: "p1", WorkspaceExtID: "w1"}); err != nil {
		t.Fatal(err)
	}

	stats, err := s.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stats.DBPath != s.Path() {
		t.Fatalf("DBPath = %q, want %q", stats.DBPath, s.Path())
	}
	if stats.TotalMessages != 2 || stats.DeletedOnServerCount != 1 {
		t.Fatalf("messages = %d deleted=%d, want 2/1", stats.TotalMessages, stats.DeletedOnServerCount)
	}
	if stats.BlobCount != 1 || stats.TotalBlobBytes != 100 {
		t.Fatalf("blobs = %d/%d bytes, want deduplicated 1/100", stats.BlobCount, stats.TotalBlobBytes)
	}
	if stats.DraftCount != 1 {
		t.Fatalf("DraftCount = %d, want 1", stats.DraftCount)
	}
	if stats.DBSizeBytes <= 0 {
		t.Fatalf("DBSizeBytes = %d, want > 0", stats.DBSizeBytes)
	}
	if stats.Backfill == nil || len(stats.Backfill) != 0 {
		t.Fatalf("Backfill = %+v, want empty non-nil", stats.Backfill)
	}

	folder := Folder{PluginID: "p1", WorkspaceExtID: "w1", FolderExtID: "inbox"}
	if _, err := s.StartBackfill(ctx, folder); err != nil {
		t.Fatal(err)
	}
	stats, err = s.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(stats.Backfill) != 1 || stats.Backfill[0].Folder() != folder || stats.Backfill[0].Status != BackfillStatusRunning {
		t.Fatalf("stats backfill = %+v, want one running row for %v", stats.Backfill, folder)
	}
}

// A staged blob reference (PutBlob for a message whose envelope is not
// published yet) has a mail_message_blobs row but no
// mail_archive_messages row. The real GC counts it as a surviving owner;
// the dry-run preview must too, in both strip and delete modes.
func TestTrimDryRunStagedRefBlocksGC(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	// Strip mode: staged owner shares the matched message's big blob.
	stripPayload := makePayload(2000)
	stripOwner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m-strip"}
	stagedStrip := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m-staged-strip"}
	stripBlob := mustPutBlob(t, s, stripOwner, stripPayload)
	_ = mustPutBlob(t, s, stagedStrip, stripPayload) // staged: no PutMessage
	putTrimMessage(t, s, stripOwner, "inbox", "2023-01-01T00:00:00.000000000Z",
		[]AttachmentRef{{Filename: "big.bin", SizeBytes: stripBlob.SizeBytes, SHA256: stripBlob.SHA256}}, stripBlob.SizeBytes)

	stripReq := MailArchiveTrimRequest{
		PluginID: "p1", WorkspaceExtID: "w1", FolderExtIDs: []string{"inbox"},
		AttachmentsOverBytes: 1000, DryRun: true,
	}
	dryStrip := mustTrim(t, s, stripReq)
	if dryStrip.MatchedMessages != 1 || dryStrip.FreedBlobs != 0 || dryStrip.FreedBytes != 0 {
		t.Fatalf("strip dry with staged ref = %+v, want matched=1 freed=0/0", dryStrip)
	}
	stripReq.DryRun = false
	realStrip := mustTrim(t, s, stripReq)
	if realStrip.MatchedMessages != dryStrip.MatchedMessages || realStrip.FreedBlobs != dryStrip.FreedBlobs || realStrip.FreedBytes != dryStrip.FreedBytes {
		t.Fatalf("real strip %+v != dry %+v", realStrip, dryStrip)
	}
	if owned, err := s.BlobOwnedBy(ctx, stagedStrip, stripBlob.SHA256); err != nil || !owned {
		t.Fatalf("staged strip blob ownership after real strip: owned=%v err=%v", owned, err)
	}
	if _, body := readBlobAll(t, s, stagedStrip, stripBlob.SHA256); !bytes.Equal(body, stripPayload) {
		t.Fatal("staged strip blob content lost")
	}

	// Delete mode: staged owner shares the matched message's blob.
	deletePayload := makePayload(1500)
	deleteOwner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m-delete"}
	stagedDelete := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m-staged-delete"}
	deleteBlob := mustPutBlob(t, s, deleteOwner, deletePayload)
	_ = mustPutBlob(t, s, stagedDelete, deletePayload) // staged: no PutMessage
	putTrimMessage(t, s, deleteOwner, "old", "2023-01-01T00:00:00.000000000Z",
		[]AttachmentRef{{Filename: "gone.bin", SizeBytes: deleteBlob.SizeBytes, SHA256: deleteBlob.SHA256}}, deleteBlob.SizeBytes)

	deleteReq := MailArchiveTrimRequest{
		PluginID: "p1", WorkspaceExtID: "w1", FolderExtIDs: []string{"old"}, DryRun: true,
	}
	dryDelete := mustTrim(t, s, deleteReq)
	if dryDelete.MatchedMessages != 1 || dryDelete.FreedBlobs != 0 || dryDelete.FreedBytes != 0 {
		t.Fatalf("delete dry with staged ref = %+v, want matched=1 freed=0/0", dryDelete)
	}
	deleteReq.DryRun = false
	realDelete := mustTrim(t, s, deleteReq)
	if realDelete.MatchedMessages != dryDelete.MatchedMessages || realDelete.DeletedMessages != 1 ||
		realDelete.FreedBlobs != dryDelete.FreedBlobs || realDelete.FreedBytes != dryDelete.FreedBytes {
		t.Fatalf("real delete %+v != dry %+v", realDelete, dryDelete)
	}
	if owned, err := s.BlobOwnedBy(ctx, stagedDelete, deleteBlob.SHA256); err != nil || !owned {
		t.Fatalf("staged delete blob ownership after real delete: owned=%v err=%v", owned, err)
	}
}

// Strip rewrites only attachment metadata: a multi-hundred-KiB body/HTML
// payload on the stripped message must survive byte-for-byte (the narrow
// per-rowid strip read never loads or rewrites those columns).
func TestTrimStripPreservesLargeBody(t *testing.T) {
	s := openTestStore(t)
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
	blob := mustPutBlob(t, s, owner, makePayload(2000))
	largeText := strings.Repeat("large-body-", 1<<15)               // ~360 KiB
	largeHTML := "<p>" + strings.Repeat("htmlbody", 1<<16) + "</p>" // ~512 KiB
	msg := testMessage(owner, "inbox", "big body")
	msg.TextMD = largeText
	msg.BodyHTMLSanitized = largeHTML
	msg.Attachments = []AttachmentRef{{Filename: "big.bin", SizeBytes: blob.SizeBytes, SHA256: blob.SHA256}}
	msg.SizeBytes = blob.SizeBytes
	if err := s.PutMessage(context.Background(), msg); err != nil {
		t.Fatalf("PutMessage: %v", err)
	}

	real := mustTrim(t, s, MailArchiveTrimRequest{
		PluginID: "p1", WorkspaceExtID: "w1", FolderExtIDs: []string{"inbox"},
		AttachmentsOverBytes: 1000,
	})
	if real.MatchedMessages != 1 || real.FreedBlobs != 1 {
		t.Fatalf("strip large-body trim = %+v, want matched=1 freed=1", real)
	}
	got, found := mustGetMessage(t, s, "p1", "w1", "m1")
	if !found {
		t.Fatal("strip deleted the envelope")
	}
	if got.TextMD != largeText {
		t.Fatalf("TextMD after strip = %d bytes, want %d preserved", len(got.TextMD), len(largeText))
	}
	if got.BodyHTMLSanitized != largeHTML {
		t.Fatalf("BodyHTMLSanitized after strip = %d bytes, want %d preserved", len(got.BodyHTMLSanitized), len(largeHTML))
	}
	if len(got.Attachments) != 0 {
		t.Fatalf("attachments after strip = %+v, want none", got.Attachments)
	}
}

// The keyset batch query must seek idx_mail_arch_scope_rowid instead of
// re-sorting the remaining scope matches through a TEMP B-TREE on every
// page (EXPLAIN QUERY PLAN pin for queryTrimBatchIDsTx).
func TestTrimBatchQueryPlanUsesScopeRowidIndex(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	const seeded = trimBatchSize + 100
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		for i := 0; i < seeded; i++ {
			if _, err := tx.ExecContext(shielded,
				`INSERT INTO mail_archive_messages
				(plugin_id, workspace_ext_id, ext_msg_id, folder_ext_id, sort_key, sent_at, archived_at, updated_at)
				VALUES ('p1', 'w1', ?, 'inbox', ?, '2023-01-01T00:00:00.000000000Z', '2023-01-01T00:00:00.000000000Z', '2023-01-01T00:00:00.000000000Z')`,
				fmt.Sprintf("plan-%04d", i), i); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed plan rows: %v", err)
	}

	f := trimFilter{pluginID: "p1", workspaceExtID: "w1"}
	cond, condArgs := f.where("m")
	queries := map[string]struct {
		sql  string
		args []any
	}{
		"delete": {
			sql:  `EXPLAIN QUERY PLAN SELECT m.rowid, m.ext_msg_id FROM mail_archive_messages m WHERE (` + cond + `) AND m.rowid > ? ORDER BY m.rowid ASC LIMIT ?`,
			args: append(append([]any{}, condArgs...), int64(250), trimBatchSize),
		},
	}
	stripPred, stripArgs := strippableMessageSQL(1000)
	queries["strip"] = struct {
		sql  string
		args []any
	}{
		sql:  `EXPLAIN QUERY PLAN SELECT m.rowid, m.ext_msg_id FROM mail_archive_messages m WHERE (` + cond + `) AND m.rowid > ? AND ` + stripPred + ` ORDER BY m.rowid ASC LIMIT ?`,
		args: append(append(append([]any{}, condArgs...), int64(250)), append(stripArgs, trimBatchSize)...),
	}
	for name, q := range queries {
		err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
			rows, err := tx.QueryContext(shielded, q.sql, q.args...)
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
			if !strings.Contains(text, "idx_mail_arch_scope_rowid") {
				t.Fatalf("%s batch plan does not use idx_mail_arch_scope_rowid:\n%s", name, text)
			}
			if strings.Contains(text, "TEMP B-TREE") {
				t.Fatalf("%s batch plan re-sorts remaining matches:\n%s", name, text)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("%s EXPLAIN: %v", name, err)
		}
	}
}

// Trim scope IDs are byte-exact: a spaced folder/plugin selector must
// never retarget a trim onto the trimmed principal's messages.
func TestTrimSpacedScopeIDsExact(t *testing.T) {
	s := openTestStore(t)
	putTrimMessage(t, s, Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "spaced"}, " inbox", "2023-01-01T00:00:00.000000000Z", nil, 0)
	putTrimMessage(t, s, Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "plain"}, "inbox", "2023-01-01T00:00:00.000000000Z", nil, 0)

	// A spaced plugin selector matches nothing in the plain-p1 scope.
	res := mustTrim(t, s, MailArchiveTrimRequest{
		PluginID: " p1", WorkspaceExtID: "w1", FolderExtIDs: []string{"inbox"}, DryRun: true,
	})
	if res.MatchedMessages != 0 {
		t.Fatalf("spaced-plugin trim matched=%d, want 0", res.MatchedMessages)
	}

	// Trimming the spaced folder deletes only its own message.
	res = mustTrim(t, s, MailArchiveTrimRequest{
		PluginID: "p1", WorkspaceExtID: "w1", FolderExtIDs: []string{" inbox"},
	})
	if res.MatchedMessages != 1 || res.DeletedMessages != 1 {
		t.Fatalf("spaced-folder trim = %+v, want matched=deleted=1", res)
	}
	if _, found := mustGetMessage(t, s, "p1", "w1", "spaced"); found {
		t.Fatal("spaced-folder trim kept the spaced message")
	}
	if _, found := mustGetMessage(t, s, "p1", "w1", "plain"); !found {
		t.Fatal("spaced-folder trim deleted the plain-folder message")
	}
	// And the plain selector now matches only the plain message.
	res = mustTrim(t, s, MailArchiveTrimRequest{
		PluginID: "p1", WorkspaceExtID: "w1", FolderExtIDs: []string{"inbox"},
	})
	if res.MatchedMessages != 1 || res.DeletedMessages != 1 {
		t.Fatalf("plain-folder trim = %+v, want matched=deleted=1", res)
	}
	if _, found := mustGetMessage(t, s, "p1", "w1", "plain"); found {
		t.Fatal("plain-folder trim kept the plain message")
	}
}
