package wsmailarchive

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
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
	assertNoUploadSpool(t, s)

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

// heldUploadReader serves payload up to holdAt bytes, then signals
// entered (once) and blocks until release is closed or ctx is done,
// letting a test hold an upload deterministically mid-stream: the
// signal proves the first chunk reached the spool phase, so any
// archive work completing after it ran without the upload holding
// Store.mu or a transaction.
type heldUploadReader struct {
	payload     []byte
	off         int
	holdAt      int
	ctx         context.Context // optional; nil blocks on release only
	release     <-chan struct{}
	entered     chan struct{}
	enteredOnce sync.Once
	passed      bool
}

func (r *heldUploadReader) Read(p []byte) (int, error) {
	if r.off >= r.holdAt && !r.passed {
		r.enteredOnce.Do(func() { close(r.entered) })
		if r.ctx != nil {
			select {
			case <-r.release:
			case <-r.ctx.Done():
				return 0, r.ctx.Err()
			}
		} else {
			<-r.release
		}
		r.passed = true
	}
	limit := len(r.payload)
	if !r.passed && r.holdAt < limit {
		limit = r.holdAt
	}
	if r.off >= limit {
		return 0, io.EOF
	}
	n := copy(p, r.payload[r.off:limit])
	r.off += n
	return n, nil
}

// uploadSpoolFiles lists leftover .draft-upload-*.spool files beside
// the archive database; every upload exit path must leave none.
func uploadSpoolFiles(t *testing.T, s *Store) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(s.path))
	if err != nil {
		t.Fatalf("ReadDir spool dir: %v", err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".draft-upload-") && strings.HasSuffix(e.Name(), ".spool") {
			out = append(out, e.Name())
		}
	}
	return out
}

func assertNoUploadSpool(t *testing.T, s *Store) {
	t.Helper()
	if left := uploadSpoolFiles(t, s); len(left) != 0 {
		t.Fatalf("leaked upload spool files %v, want none (close-before-remove on every path)", left)
	}
}

func TestDraftUploadHeldBodyDoesNotBlockUnrelatedDraft(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	d := uploadTestDraft(t, s)
	other := uploadTestDraft(t, s)

	payload := makePayload(ChunkSize + 5000)
	payloadSum := sha256.Sum256(payload)
	wantSHA := hex.EncodeToString(payloadSum[:])

	release := make(chan struct{})
	var releaseOnce sync.Once
	doRelease := func() { releaseOnce.Do(func() { close(release) }) }
	reader := &heldUploadReader{payload: payload, holdAt: ChunkSize, release: release, entered: make(chan struct{})}
	uploadDone := make(chan struct{})
	var upOut DraftWithSide
	var upRef DraftAttachmentRef
	var upErr error
	// Join the upload goroutine (releasing the held body first) before
	// the store cleanup closes the archive, even on a failed wait.
	t.Cleanup(func() { doRelease(); <-uploadDone })
	go func() {
		defer close(uploadDone)
		upOut, upRef, upErr = s.UploadDraftAttachment(ctx, "p1", "w1", d.DraftID, 1, "held.bin", "text/plain", reader)
	}()
	wstestutil.WaitSignal(t, "upload held mid-stream after first chunk", reader.entered)
	if left := uploadSpoolFiles(t, s); len(left) != 1 {
		t.Fatalf("spool files while held = %v, want exactly the one in-flight spool", left)
	}

	// Unrelated archive read+write completes while the upload body is
	// held mid-stream: the spool phase holds neither Store.mu nor a tx.
	unrelatedDone := make(chan struct{})
	var unrelatedErr error
	go func() {
		defer close(unrelatedDone)
		body := "edited while upload held"
		if _, err := s.EditDraft(ctx, "p1", "w1", other.DraftID, 1, DraftContentEdit{Body: &body}); err != nil {
			unrelatedErr = err
			return
		}
		_, _, unrelatedErr = s.GetDraftWithSide(ctx, "p1", "w1", d.DraftID)
	}()
	wstestutil.WaitSignal(t, "unrelated draft edit+read completes while upload held", unrelatedDone)
	if unrelatedErr != nil {
		t.Fatalf("unrelated work while held: %v", unrelatedErr)
	}

	doRelease()
	wstestutil.WaitSignal(t, "held upload completes after release", uploadDone)
	if upErr != nil {
		t.Fatalf("held UploadDraftAttachment: %v", upErr)
	}
	if upOut.Draft.Revision != 2 || upRef.SHA256 != wantSHA || upRef.SizeBytes != int64(len(payload)) {
		t.Fatalf("held upload out=%+v ref=%+v, want rev2 sha %s size %d", upOut.Draft.Revision, upRef, wantSHA, len(payload))
	}
	_, body := readBlobAll(t, s, d.Owner(), wantSHA)
	if !bytes.Equal(body, payload) {
		t.Fatalf("held blob round-trip = %d bytes, want %d identical", len(body), len(payload))
	}
	assertNoUploadSpool(t, s)
}

func TestDraftUploadConcurrentRevisionConflictLeavesNoOrphans(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	d := uploadTestDraft(t, s)

	payload := makePayload(ChunkSize + 5000)
	release := make(chan struct{})
	var releaseOnce sync.Once
	doRelease := func() { releaseOnce.Do(func() { close(release) }) }
	reader := &heldUploadReader{payload: payload, holdAt: ChunkSize, release: release, entered: make(chan struct{})}
	uploadDone := make(chan struct{})
	var upErr error
	t.Cleanup(func() { doRelease(); <-uploadDone })
	go func() {
		defer close(uploadDone)
		_, _, upErr = s.UploadDraftAttachment(ctx, "p1", "w1", d.DraftID, 1, "raced.bin", "text/plain", reader)
	}()
	wstestutil.WaitSignal(t, "upload held mid-stream before racing edit", reader.entered)

	// A direct archive edit of the SAME draft during spooling bumps
	// the revision; the commit-phase CAS recheck must then reject the
	// upload with a conflict instead of appending onto rev2.
	editDone := make(chan struct{})
	var editErr error
	go func() {
		defer close(editDone)
		body := "racing edit"
		_, editErr = s.EditDraft(ctx, "p1", "w1", d.DraftID, 1, DraftContentEdit{Body: &body})
	}()
	wstestutil.WaitSignal(t, "racing same-draft edit completes while upload held", editDone)
	if editErr != nil {
		t.Fatalf("racing edit: %v", editErr)
	}

	doRelease()
	wstestutil.WaitSignal(t, "raced upload finishes after release", uploadDone)
	var conflict *DraftRevisionConflict
	if !errors.As(upErr, &conflict) || conflict.CurrentRevision != 2 || conflict.ExpectedRevision != 1 {
		t.Fatalf("raced upload err = %v, want DraftRevisionConflict at 2", upErr)
	}
	if blobs, chunks, refs := draftBlobCounts(t, s, d.DraftID); blobs != 0 || chunks != 0 || refs != 0 {
		t.Fatalf("conflict leaked blobs=%d chunks=%d refs=%d, want all zero", blobs, chunks, refs)
	}
	assertNoUploadSpool(t, s)
	got, found, err := s.GetDraftWithSide(ctx, "p1", "w1", d.DraftID)
	if err != nil || !found || got.Draft.Revision != 2 || got.Draft.Body != "racing edit" || len(got.Draft.BlobSHAs) != 0 {
		t.Fatalf("draft after conflict = %+v found=%v err=%v, want untouched racing rev2", got.Draft, found, err)
	}
	if atts, err := parseAttachments(got.Draft); err != nil || len(atts) != 0 {
		t.Fatalf("attachments after conflict = %+v err=%v, want none", atts, err)
	}
}

func TestDraftUploadCancelAfterFirstChunkLeavesNoOrphans(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	d := uploadTestDraft(t, s)

	payload := makePayload(ChunkSize + 5000)
	uploadCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	release := make(chan struct{})
	var releaseOnce sync.Once
	doRelease := func() { releaseOnce.Do(func() { close(release) }) }
	reader := &heldUploadReader{payload: payload, holdAt: ChunkSize, ctx: uploadCtx, release: release, entered: make(chan struct{})}
	uploadDone := make(chan struct{})
	var upErr error
	t.Cleanup(func() { cancel(); doRelease(); <-uploadDone })
	go func() {
		defer close(uploadDone)
		_, _, upErr = s.UploadDraftAttachment(uploadCtx, "p1", "w1", d.DraftID, 1, "cancelled.bin", "text/plain", reader)
	}()
	wstestutil.WaitSignal(t, "upload held mid-stream before cancel", reader.entered)

	cancel()
	wstestutil.WaitSignal(t, "cancelled upload finishes", uploadDone)
	if !errors.Is(upErr, context.Canceled) {
		t.Fatalf("cancelled upload err = %v, want context.Canceled", upErr)
	}
	if blobs, chunks, refs := draftBlobCounts(t, s, d.DraftID); blobs != 0 || chunks != 0 || refs != 0 {
		t.Fatalf("cancel leaked blobs=%d chunks=%d refs=%d, want all zero", blobs, chunks, refs)
	}
	assertNoUploadSpool(t, s)
	got, found, err := s.GetDraftWithSide(ctx, "p1", "w1", d.DraftID)
	if err != nil || !found || got.Draft.Revision != 1 {
		t.Fatalf("draft after cancel = %+v found=%v err=%v, want untouched rev1", got.Draft, found, err)
	}
}

// cancelAfterFullChunkReader is context-oblivious: it never observes
// ctx and never returns a reader error. After delivering one successful
// full chunk it cancels ctx as a side effect, so only spoolUploadStream's
// own ctx check before the next read can stop the copy.
type cancelAfterFullChunkReader struct {
	payload []byte
	off     int
	reads   int
	cancel  context.CancelFunc
}

func (r *cancelAfterFullChunkReader) Read(p []byte) (int, error) {
	r.reads++
	if r.off >= len(r.payload) {
		return 0, io.EOF
	}
	n := copy(p, r.payload[r.off:])
	r.off += n
	if n == len(p) && r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	return n, nil
}

func TestSpoolUploadStreamCancelAfterFullChunkStopsBeforeNextRead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	payload := makePayload(ChunkSize * 2)
	reader := &cancelAfterFullChunkReader{payload: payload, cancel: cancel}

	var spooled bytes.Buffer
	err := spoolUploadStream(ctx, &spooled, reader)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("spoolUploadStream err = %v, want context.Canceled", err)
	}
	if reader.reads != 1 {
		t.Fatalf("reader reads = %d, want 1 (cancellation checked before any further read)", reader.reads)
	}
	if !bytes.Equal(spooled.Bytes(), payload[:ChunkSize]) {
		t.Fatalf("spooled = %d bytes, want exactly the one full chunk (%d bytes)", spooled.Len(), ChunkSize)
	}
}
