package wschat

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

type uploadCountingReader struct {
	r     io.Reader
	bytes int64
}

func (c *uploadCountingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.bytes += int64(n)
	return n, err
}

type uploadErrAfterReader struct {
	data []byte
	err  error
}

func (r *uploadErrAfterReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, r.err
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

func TestMailDraftUploadAppendsWithLockEventAndPatchSemantics(t *testing.T) {
	svc, _, _, archive, capture := mailDraftFixture(t)
	ctx := context.Background()
	created, err := svc.CreateMailDraft(ctx, CreateMailDraftInput{
		PluginID: mailTestPlugin, WorkspaceID: "w", Subject: "upload", Body: "b",
	})
	if err != nil {
		t.Fatalf("CreateMailDraft: %v", err)
	}
	payload := bytes.Repeat([]byte("chunk-data-"), wsmailarchive.ChunkSize/11+100)
	sum := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(sum[:])

	before := len(capture.kinds)
	view, err := svc.UploadMailDraftAttachment(ctx, mailTestPlugin, "w", created.DraftID, 1, "report.bin", "application/x-bin", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("UploadMailDraftAttachment: %v", err)
	}
	if view.Revision != 2 || len(view.Attachments) != 1 {
		t.Fatalf("view = %+v, want revision 2 with one attachment", view)
	}
	att := view.Attachments[0]
	if att.SHA256 != wantSHA || att.Filename != "report.bin" || att.MIME != "application/x-bin" || att.SizeBytes != int64(len(payload)) {
		t.Fatalf("attachment = %+v, want sha %s size %d", att, wantSHA, len(payload))
	}
	// Normal patch event semantics: exactly one mail.draft.updated.
	if got := capture.kinds[before:]; len(got) != 1 || got[0] != "mail.draft.updated" {
		t.Fatalf("events after upload = %v, want [mail.draft.updated]", got)
	}
	// The payload is owned by the draft and round-trips.
	owner := wsmailarchive.Owner{PluginID: mailTestPlugin, WorkspaceExtID: "w", DraftID: created.DraftID}
	meta, rc, err := archive.OpenBlob(ctx, owner, wantSHA)
	if err != nil || meta.SizeBytes != int64(len(payload)) {
		t.Fatalf("OpenBlob meta=%+v err=%v", meta, err)
	}
	body, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil || !bytes.Equal(body, payload) {
		t.Fatalf("blob round-trip err=%v identical=%v", err, bytes.Equal(body, payload))
	}
	// Undo removes the uploaded attachment (patch semantics).
	undone, err := svc.UndoMailDraft(ctx, mailTestPlugin, "w", created.DraftID, 2)
	if err != nil || len(undone.Attachments) != 0 {
		t.Fatalf("undo = %+v err=%v, want no attachments", undone, err)
	}
}

func TestMailDraftUploadStaleAndInvalidConsumeNothing(t *testing.T) {
	svc, _, _, archive, capture := mailDraftFixture(t)
	ctx := context.Background()
	created, err := svc.CreateMailDraft(ctx, CreateMailDraftInput{PluginID: mailTestPlugin, WorkspaceID: "w"})
	if err != nil {
		t.Fatalf("CreateMailDraft: %v", err)
	}
	payload := []byte("never stored")

	eventsBefore := len(capture.kinds)
	reader := &uploadCountingReader{r: bytes.NewReader(payload)}
	_, err = svc.UploadMailDraftAttachment(ctx, mailTestPlugin, "w", created.DraftID, 99, "a.bin", "", reader)
	var conflict *MailDraftRevisionConflictError
	if !errors.As(err, &conflict) || conflict.CurrentRevision != 1 {
		t.Fatalf("stale upload err = %v, want typed conflict at 1", err)
	}
	if reader.bytes != 0 {
		t.Fatalf("stale upload consumed %d bytes, want 0", reader.bytes)
	}

	for _, name := range []string{"", "../evil", "a/b", `a\b`, "a\x01b"} {
		reader := &uploadCountingReader{r: bytes.NewReader(payload)}
		if _, err := svc.UploadMailDraftAttachment(ctx, mailTestPlugin, "w", created.DraftID, 1, name, "", reader); err == nil {
			t.Fatalf("filename %q accepted", name)
		} else if reader.bytes != 0 {
			t.Fatalf("filename %q consumed %d bytes, want 0", name, reader.bytes)
		}
	}

	if _, err := svc.UploadMailDraftAttachment(ctx, mailTestPlugin, "w", "no-such-draft", 1, "a.bin", "", bytes.NewReader(payload)); !errors.Is(err, ErrMailDraftNotFound) {
		t.Fatalf("missing draft err = %v, want ErrMailDraftNotFound", err)
	}
	if len(capture.kinds) != eventsBefore {
		t.Fatalf("failed uploads published events: %v", capture.kinds[eventsBefore:])
	}
	sum := sha256.Sum256(payload)
	owner := wsmailarchive.Owner{PluginID: mailTestPlugin, WorkspaceExtID: "w", DraftID: created.DraftID}
	if _, owned, err := archive.LookupBlob(ctx, owner, hex.EncodeToString(sum[:])); err != nil || owned {
		t.Fatalf("stale payload leaked a draft-owned blob: owned=%v err=%v", owned, err)
	}
	view, err := svc.GetMailDraft(ctx, mailTestPlugin, "w", created.DraftID)
	if err != nil || view.Revision != 1 || len(view.Attachments) != 0 {
		t.Fatalf("draft after failures = %+v err=%v, want untouched rev1", view, err)
	}
}

func TestMailDraftUploadStreamErrorLeavesDraftUntouched(t *testing.T) {
	svc, _, _, archive, _ := mailDraftFixture(t)
	ctx := context.Background()
	created, err := svc.CreateMailDraft(ctx, CreateMailDraftInput{PluginID: mailTestPlugin, WorkspaceID: "w"})
	if err != nil {
		t.Fatalf("CreateMailDraft: %v", err)
	}
	boom := errors.New("upload boom")
	partial := bytes.Repeat([]byte("x"), wsmailarchive.ChunkSize+1)
	_, err = svc.UploadMailDraftAttachment(ctx, mailTestPlugin, "w", created.DraftID, 1, "a.bin", "", &uploadErrAfterReader{data: partial, err: boom})
	if !errors.Is(err, boom) {
		t.Fatalf("failing upload err = %v, want wrapped boom", err)
	}
	view, err := svc.GetMailDraft(ctx, mailTestPlugin, "w", created.DraftID)
	if err != nil || view.Revision != 1 || len(view.Attachments) != 0 {
		t.Fatalf("draft after stream error = %+v err=%v, want untouched rev1", view, err)
	}
	// Garbage collection finds nothing leaked by the rolled-back stream.
	result, err := archive.CollectGarbage(ctx)
	if err != nil {
		t.Fatalf("CollectGarbage: %v", err)
	}
	if result.DeletedBlobs != 0 {
		t.Fatalf("CollectGarbage deleted %d blobs, want 0 (rollback left none)", result.DeletedBlobs)
	}
}
