package wsmailarchive

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

func TestDraftCreateCASAndScope(t *testing.T) {
	s := openTestStore(t)
	created, err := s.CreateDraft(context.Background(), Draft{
		PluginID: "p1", WorkspaceExtID: "w1", Subject: "hello", Body: "draft body",
	})
	if err != nil {
		t.Fatalf("CreateDraft: %v", err)
	}
	if created.DraftID == "" || created.Revision != 1 || created.Origin != "human" ||
		created.CreatedAt == "" || created.UpdatedAt != created.CreatedAt {
		t.Fatalf("created draft = %+v", created)
	}
	if _, err := s.CreateDraft(context.Background(), Draft{
		DraftID: created.DraftID, PluginID: "p1", WorkspaceExtID: "w1",
	}); !errors.Is(err, ErrDraftExists) {
		t.Fatalf("duplicate CreateDraft = %v, want ErrDraftExists", err)
	}
	if _, err := s.CreateDraft(context.Background(), Draft{
		PluginID: "p1", WorkspaceExtID: "w1", Origin: "robot",
	}); !errors.Is(err, ErrInvalidDraft) {
		t.Fatalf("bad origin = %v, want ErrInvalidDraft", err)
	}
	if _, err := s.CreateDraft(context.Background(), Draft{Subject: "no scope"}); !errors.Is(err, ErrInvalidDraft) {
		t.Fatalf("missing scope = %v, want ErrInvalidDraft", err)
	}

	updated, err := s.UpdateDraftCAS(context.Background(), Draft{
		DraftID: created.DraftID, PluginID: "p1", WorkspaceExtID: "w1",
		Subject: "hello v2", Body: "draft body v2",
	}, 1)
	if err != nil {
		t.Fatalf("UpdateDraftCAS: %v", err)
	}
	if updated.Revision != 2 || updated.Subject != "hello v2" || updated.CreatedAt != created.CreatedAt {
		t.Fatalf("updated draft = %+v", updated)
	}

	if _, err := s.UpdateDraftCAS(context.Background(), Draft{
		DraftID: created.DraftID, PluginID: "p1", WorkspaceExtID: "w1", Subject: "stale",
	}, 1); !errors.Is(err, ErrDraftRevisionConflict) {
		t.Fatalf("stale CAS = %v, want ErrDraftRevisionConflict", err)
	}
	if _, err := s.UpdateDraftCAS(context.Background(), Draft{
		DraftID: created.DraftID, PluginID: "p1", WorkspaceExtID: "w-other", Subject: "x",
	}, 2); !errors.Is(err, ErrDraftNotFound) {
		t.Fatalf("cross-scope CAS = %v, want ErrDraftNotFound", err)
	}

	got, found, err := s.GetDraft(context.Background(), "p1", "w1", created.DraftID)
	if err != nil || !found || got.Revision != 2 || got.Subject != "hello v2" || got.BlobSHAs == nil {
		t.Fatalf("GetDraft = %+v found=%v err=%v", got, found, err)
	}
	if _, found, err := s.GetDraft(context.Background(), "p1", "w-other", created.DraftID); err != nil || found {
		t.Fatalf("cross-scope GetDraft found=%v err=%v, want false/nil", found, err)
	}
	list, err := s.ListDrafts(context.Background(), "p1", "w1")
	if err != nil || len(list) != 1 || list[0].DraftID != created.DraftID {
		t.Fatalf("ListDrafts = %v err=%v", list, err)
	}
}

func TestDraftAtomicBlobRefsRollback(t *testing.T) {
	s := openTestStore(t)
	draft, err := s.CreateDraft(context.Background(), Draft{
		DraftID: "d1", PluginID: "p1", WorkspaceExtID: "w1", Subject: "keep",
	})
	if err != nil {
		t.Fatal(err)
	}
	owner := draft.Owner()
	payload := makePayload(3000)
	blob, err := s.PutBlob(context.Background(), owner, bytes.NewReader(payload), "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	got, found, err := s.GetDraft(context.Background(), "p1", "w1", "d1")
	if err != nil || !found || len(got.BlobSHAs) != 1 || got.BlobSHAs[0] != blob.SHA256 {
		t.Fatalf("draft refs after PutBlob = %+v found=%v err=%v", got, found, err)
	}

	// Missing blob in the new ref set rolls back body, revision, and refs.
	if _, err := s.UpdateDraftCAS(context.Background(), Draft{
		DraftID: "d1", PluginID: "p1", WorkspaceExtID: "w1", Subject: "changed",
		BlobSHAs: []string{strings.Repeat("f", 64)},
	}, 1); !errors.Is(err, ErrBlobNotFound) {
		t.Fatalf("CAS with missing blob = %v, want ErrBlobNotFound", err)
	}
	got, found, err = s.GetDraft(context.Background(), "p1", "w1", "d1")
	if err != nil || !found || got.Subject != "keep" || got.Revision != 1 ||
		len(got.BlobSHAs) != 1 || got.BlobSHAs[0] != blob.SHA256 {
		t.Fatalf("draft after rolled-back CAS = %+v found=%v err=%v", got, found, err)
	}

	// Empty non-nil set clears refs atomically; the blob row remains until GC.
	updated, err := s.UpdateDraftCAS(context.Background(), Draft{
		DraftID: "d1", PluginID: "p1", WorkspaceExtID: "w1", Subject: "cleared",
		BlobSHAs: []string{},
	}, 1)
	if err != nil {
		t.Fatalf("CAS clearing refs: %v", err)
	}
	if updated.Revision != 2 || len(updated.BlobSHAs) != 0 {
		t.Fatalf("cleared draft = %+v", updated)
	}
	if _, _, err := s.OpenBlob(context.Background(), owner, blob.SHA256); !errors.Is(err, ErrBlobAccessDenied) {
		t.Fatalf("OpenBlob after ref clear = %v, want ErrBlobAccessDenied", err)
	}
	result, err := s.CollectGarbage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.DeletedBlobs != 1 || result.FreedBytes != int64(len(payload)) {
		t.Fatalf("CollectGarbage = %+v, want 1 blob / %d bytes", result, len(payload))
	}
}

func TestDraftDeleteSharedOwnershipAndGC(t *testing.T) {
	s := openTestStore(t)
	payload := makePayload(4096)
	msgOwner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
	blob, err := s.PutBlob(context.Background(), msgOwner, bytes.NewReader(payload), "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	// Draft created with the already-committed blob in its atomic ref set.
	draft, err := s.CreateDraft(context.Background(), Draft{
		DraftID: "d1", PluginID: "p1", WorkspaceExtID: "w1", Subject: "shared",
		BlobSHAs: []string{blob.SHA256},
	})
	if err != nil {
		t.Fatalf("CreateDraft with blob refs: %v", err)
	}
	if _, body := readBlobAll(t, s, draft.Owner(), blob.SHA256); !bytes.Equal(body, payload) {
		t.Fatal("draft read of shared blob mismatch")
	}

	// Wrong-scope delete is a no-op and keeps both draft and refs.
	deleted, err := s.DeleteDraft(context.Background(), "p1", "w-other", "d1")
	if err != nil || deleted {
		t.Fatalf("cross-scope DeleteDraft = %v/%v, want false/nil", deleted, err)
	}
	if _, found, err := s.GetDraft(context.Background(), "p1", "w1", "d1"); err != nil || !found {
		t.Fatalf("draft after cross-scope delete found=%v err=%v", found, err)
	}

	deleted, err = s.DeleteDraft(context.Background(), "p1", "w1", "d1")
	if err != nil || !deleted {
		t.Fatalf("DeleteDraft = %v/%v, want true/nil", deleted, err)
	}
	if _, found, _ := s.GetDraft(context.Background(), "p1", "w1", "d1"); found {
		t.Fatal("draft still present after delete")
	}
	// Message reference survives: GC shared with drafts must keep the blob.
	if _, body := readBlobAll(t, s, msgOwner, blob.SHA256); !bytes.Equal(body, payload) {
		t.Fatal("message read after draft delete mismatch")
	}
	result, err := s.CollectGarbage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.DeletedBlobs != 0 {
		t.Fatalf("CollectGarbage deleted %d blobs still owned by a message", result.DeletedBlobs)
	}

	// Removing the last (message) reference makes the blob collectable.
	if _, err := s.db.ExecContext(context.Background(),
		`DELETE FROM mail_message_blobs WHERE sha256 = ?`, blob.SHA256); err != nil {
		t.Fatal(err)
	}
	result, err = s.CollectGarbage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.DeletedBlobs != 1 {
		t.Fatalf("CollectGarbage after last ref removed = %+v, want 1 deletion", result)
	}
	if _, _, err := s.OpenBlob(context.Background(), msgOwner, blob.SHA256); !errors.Is(err, ErrBlobNotFound) {
		t.Fatalf("OpenBlob after GC = %v, want ErrBlobNotFound", err)
	}
}

func TestDraftDeleteCollectsSoleOwnedBlob(t *testing.T) {
	s := openTestStore(t)
	draft, err := s.CreateDraft(context.Background(), Draft{
		DraftID: "d1", PluginID: "p1", WorkspaceExtID: "w1",
	})
	if err != nil {
		t.Fatal(err)
	}
	blob, err := s.PutBlob(context.Background(), draft.Owner(), bytes.NewReader(makePayload(1234)), "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteDraft(context.Background(), "p1", "w1", "d1"); err != nil {
		t.Fatal(err)
	}
	if got := countRows(t, s, `SELECT COUNT(*) FROM mail_blobs WHERE sha256 = ?`, blob.SHA256); got != 0 {
		t.Fatalf("sole-owned blob rows after draft delete = %d, want GC-collected 0", got)
	}
	if got := countRows(t, s, `SELECT COUNT(*) FROM mail_blob_chunks WHERE sha256 = ?`, blob.SHA256); got != 0 {
		t.Fatalf("chunk rows after draft delete = %d, want 0", got)
	}
}
