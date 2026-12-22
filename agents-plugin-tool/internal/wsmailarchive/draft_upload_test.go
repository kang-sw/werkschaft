package wsmailarchive

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"testing"
)

// countingReader records how many bytes were pulled from the stream so
// tests can prove a rejected upload consumed nothing.
type countingReader struct {
	r     io.Reader
	bytes int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.bytes += int64(n)
	return n, err
}

func uploadTestDraft(t *testing.T, s *Store) Draft {
	t.Helper()
	d, err := s.CreateDraft(context.Background(), Draft{
		PluginID: "p1", WorkspaceExtID: "w1", Origin: "human", Subject: "upload me",
	})
	if err != nil {
		t.Fatalf("CreateDraft: %v", err)
	}
	return d
}

func draftBlobCounts(t *testing.T, s *Store, draftID string) (blobs, chunks, refs int) {
	t.Helper()
	return countRows(t, s, `SELECT COUNT(*) FROM mail_blobs`),
		countRows(t, s, `SELECT COUNT(*) FROM mail_blob_chunks`),
		countRows(t, s, `SELECT COUNT(*) FROM mail_draft_blobs WHERE draft_id = ?`, draftID)
}

func TestDraftUploadMultiChunkAppendAndUndo(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	d := uploadTestDraft(t, s)

	payload := makePayload(ChunkSize*2 + 12345)
	summary := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(summary[:])
	out, ref, err := s.UploadDraftAttachment(ctx, "p1", "w1", d.DraftID, 1, "big file.bin", "application/x-test", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("UploadDraftAttachment: %v", err)
	}
	if out.Draft.Revision != 2 || len(out.Draft.AttachmentsJSON) == 0 {
		t.Fatalf("uploaded draft = %+v, want revision 2 with attachments", out.Draft)
	}
	if ref.SHA256 != wantSHA || ref.Filename != "big file.bin" || ref.MIME != "application/x-test" || ref.SizeBytes != int64(len(payload)) {
		t.Fatalf("ref = %+v, want sha %s size %d", ref, wantSHA, len(payload))
	}
	atts, err := parseAttachments(out.Draft)
	if err != nil || len(atts) != 1 || atts[0] != ref {
		t.Fatalf("attachments = %+v err=%v, want the uploaded ref", atts, err)
	}
	if !out.Side.HumanEdited || out.Side.LastEditedBy != "human" {
		t.Fatalf("side = %+v, want human-edited patch semantics", out.Side)
	}
	// The multi-chunk payload round-trips through chunk staging.
	_, body := readBlobAll(t, s, d.Owner(), wantSHA)
	if !bytes.Equal(body, payload) {
		t.Fatalf("blob round-trip = %d bytes, want %d identical", len(body), len(payload))
	}
	if blobs, chunks, refs := draftBlobCounts(t, s, d.DraftID); blobs != 1 || chunks != 3 || refs != 1 {
		t.Fatalf("counts blobs=%d chunks=%d refs=%d, want 1/3/1", blobs, chunks, refs)
	}

	// Identical bytes under a second name append a second reference
	// onto the same deduplicated blob.
	out, ref2, err := s.UploadDraftAttachment(ctx, "p1", "w1", d.DraftID, 2, "copy.bin", "", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("second UploadDraftAttachment: %v", err)
	}
	if out.Draft.Revision != 3 || ref2.SHA256 != wantSHA || ref2.MIME != "application/x-test" {
		t.Fatalf("second ref = %+v rev=%d, want same sha and first writer MIME", ref2, out.Draft.Revision)
	}
	if blobs, _, refs := draftBlobCounts(t, s, d.DraftID); blobs != 1 || refs != 1 {
		t.Fatalf("after dedup blobs=%d refs=%d, want 1/1 (one blob, one ref row)", blobs, refs)
	}

	// Undo removes the newest attachment (normal patch semantics).
	undone, err := s.UndoDraft(ctx, "p1", "w1", d.DraftID, 3)
	if err != nil {
		t.Fatalf("UndoDraft: %v", err)
	}
	atts, err = parseAttachments(undone.Draft)
	if err != nil || len(atts) != 1 || atts[0].Filename != "big file.bin" {
		t.Fatalf("after undo attachments = %+v err=%v, want only the first upload", atts, err)
	}
}

func TestDraftUploadEmptyBodyAndOctetStreamFallback(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	d := uploadTestDraft(t, s)

	out, ref, err := s.UploadDraftAttachment(ctx, "p1", "w1", d.DraftID, 1, "empty", "", strings.NewReader(""))
	if err != nil {
		t.Fatalf("UploadDraftAttachment empty: %v", err)
	}
	emptySHA := sha256.Sum256(nil)
	if ref.SHA256 != hex.EncodeToString(emptySHA[:]) || ref.SizeBytes != 0 || ref.MIME != defaultMIME {
		t.Fatalf("ref = %+v, want empty-stream sha, size 0, octet-stream fallback", ref)
	}
	if out.Draft.Revision != 2 {
		t.Fatalf("revision = %d, want 2", out.Draft.Revision)
	}
}

func TestDraftUploadStaleRevisionConsumesNothingAndLeaksNothing(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	d := uploadTestDraft(t, s)
	payload := makePayload(ChunkSize + 10)

	reader := &countingReader{r: bytes.NewReader(payload)}
	_, _, err := s.UploadDraftAttachment(ctx, "p1", "w1", d.DraftID, 7, "a.bin", "text/plain", reader)
	var conflict *DraftRevisionConflict
	if !errors.As(err, &conflict) || conflict.CurrentRevision != 1 || conflict.ExpectedRevision != 7 {
		t.Fatalf("stale upload err = %v, want DraftRevisionConflict at 1", err)
	}
	if reader.bytes != 0 {
		t.Fatalf("stale upload consumed %d bytes, want 0 (revision checked before streaming)", reader.bytes)
	}
	// Wrong scope is indistinguishable from absent, also without reads.
	reader2 := &countingReader{r: bytes.NewReader(payload)}
	if _, _, err := s.UploadDraftAttachment(ctx, "p1", "w-other", d.DraftID, 1, "a.bin", "text/plain", reader2); !errors.Is(err, ErrDraftNotFound) {
		t.Fatalf("foreign-scope upload err = %v, want ErrDraftNotFound", err)
	}
	if reader2.bytes != 0 {
		t.Fatalf("foreign-scope upload consumed %d bytes, want 0", reader2.bytes)
	}
	if blobs, chunks, refs := draftBlobCounts(t, s, d.DraftID); blobs != 0 || chunks != 0 || refs != 0 {
		t.Fatalf("leaked blobs=%d chunks=%d refs=%d, want all zero", blobs, chunks, refs)
	}
	got, found, err := s.GetDraftWithSide(ctx, "p1", "w1", d.DraftID)
	if err != nil || !found || got.Draft.Revision != 1 || len(got.Draft.BlobSHAs) != 0 {
		t.Fatalf("draft after stale uploads = %+v found=%v err=%v, want untouched rev1", got.Draft, found, err)
	}
}

func TestDraftUploadStreamErrorAndCancellationRollback(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	d := uploadTestDraft(t, s)

	boom := errors.New("stream boom")
	_, _, err := s.UploadDraftAttachment(ctx, "p1", "w1", d.DraftID, 1, "a.bin", "text/plain",
		&errAfterReader{data: makePayload(ChunkSize + 5), err: boom})
	if !errors.Is(err, boom) {
		t.Fatalf("failing stream err = %v, want wrapped boom", err)
	}
	if blobs, chunks, refs := draftBlobCounts(t, s, d.DraftID); blobs != 0 || chunks != 0 || refs != 0 {
		t.Fatalf("after stream error blobs=%d chunks=%d refs=%d, want all zero", blobs, chunks, refs)
	}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	reader := &countingReader{r: bytes.NewReader(makePayload(10))}
	if _, _, err := s.UploadDraftAttachment(cancelled, "p1", "w1", d.DraftID, 1, "a.bin", "text/plain", reader); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled upload err = %v, want context.Canceled", err)
	}
	if reader.bytes != 0 {
		t.Fatalf("cancelled upload consumed %d bytes, want 0", reader.bytes)
	}
	got, found, err := s.GetDraftWithSide(ctx, "p1", "w1", d.DraftID)
	if err != nil || !found || got.Draft.Revision != 1 {
		t.Fatalf("draft after failures = %+v found=%v err=%v, want untouched rev1", got.Draft, found, err)
	}
	// A failed upload leaves the draft fully usable at its old revision.
	if _, _, err := s.UploadDraftAttachment(ctx, "p1", "w1", d.DraftID, 1, "ok.bin", "", strings.NewReader("ok")); err != nil {
		t.Fatalf("upload after failures: %v", err)
	}
}

func TestDraftUploadRejectsInvalidFilenamesBeforeReading(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	d := uploadTestDraft(t, s)

	invalid := []string{"", " ", " a.txt", "a.txt ", ".", "..", "a/b.txt", `a\b.txt`, "/abs.txt", `C:\x.txt`, "a\x00b", "a\nb", "a\rb", "a\tb", "a\x7fb"}
	for _, name := range invalid {
		if err := ValidateDraftAttachmentFilename(name); !errors.Is(err, ErrInvalidDraft) {
			t.Fatalf("filename %q: err=%v, want ErrInvalidDraft", name, err)
		}
		reader := &countingReader{r: strings.NewReader("data")}
		if _, _, err := s.UploadDraftAttachment(ctx, "p1", "w1", d.DraftID, 1, name, "", reader); !errors.Is(err, ErrInvalidDraft) {
			t.Fatalf("upload filename %q: err=%v, want ErrInvalidDraft", name, err)
		}
		if reader.bytes != 0 {
			t.Fatalf("upload filename %q consumed %d bytes, want 0", name, reader.bytes)
		}
	}
	for _, name := range []string{"report.pdf", "a b.txt", "ünïcode-文件.txt", ".hidden", "archive.tar.gz"} {
		if err := ValidateDraftAttachmentFilename(name); err != nil {
			t.Fatalf("valid filename %q rejected: %v", name, err)
		}
	}
	if blobs, chunks, refs := draftBlobCounts(t, s, d.DraftID); blobs != 0 || chunks != 0 || refs != 0 {
		t.Fatalf("invalid filenames leaked blobs=%d chunks=%d refs=%d, want all zero", blobs, chunks, refs)
	}
}
