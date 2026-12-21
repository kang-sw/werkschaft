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

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func makePayload(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte((i*31 + 7) % 251)
	}
	return b
}

// patternReader generates the makePayload byte stream from a length alone, so
// multi-chunk streams are produced and verified without materializing them.
type patternReader struct {
	remaining int64
	pos       int64
}

func (r *patternReader) Read(p []byte) (int, error) {
	if r.remaining == 0 {
		return 0, io.EOF
	}
	n := int64(len(p))
	if n > r.remaining {
		n = r.remaining
	}
	for i := int64(0); i < n; i++ {
		p[i] = byte(((r.pos+i)*31 + 7) % 251)
	}
	r.pos += n
	r.remaining -= n
	return int(n), nil
}

type errAfterReader struct {
	data []byte
	err  error
}

func (r *errAfterReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, r.err
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

func countRows(t *testing.T, s *Store, query string, args ...any) int {
	t.Helper()
	var n int
	if err := s.db.QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count %q: %v", query, err)
	}
	return n
}

func readBlobAll(t *testing.T, s *Store, owner Owner, sha string) (Blob, []byte) {
	t.Helper()
	meta, reader, err := s.OpenBlob(context.Background(), owner, sha)
	if err != nil {
		t.Fatalf("OpenBlob: %v", err)
	}
	defer reader.Close()
	body, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read blob: %v", err)
	}
	return meta, body
}

func TestBlobPutStreamDedupAndOwnership(t *testing.T) {
	s := openTestStore(t)
	payload := makePayload(ChunkSize*2 + 1000)
	h := sha256.New()
	h.Write(payload)
	wantSHA := hex.EncodeToString(h.Sum(nil))

	ownerA := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
	size := int64(len(payload))
	blob, err := s.PutBlob(context.Background(), ownerA, bytes.NewReader(payload),
		"application/pdf", &size, wantSHA)
	if err != nil {
		t.Fatalf("PutBlob: %v", err)
	}
	if blob.SHA256 != wantSHA || blob.SizeBytes != size || blob.MIME != "application/pdf" {
		t.Fatalf("blob = %+v, want sha=%s size=%d mime=application/pdf", blob, wantSHA, size)
	}
	wantChunks := (len(payload) + ChunkSize - 1) / ChunkSize
	if got := countRows(t, s, `SELECT COUNT(*) FROM mail_blob_chunks WHERE sha256 = ?`, wantSHA); got != wantChunks {
		t.Fatalf("chunk rows = %d, want %d", got, wantChunks)
	}
	// Commit precedes envelope: no mail_archive_messages row exists yet.
	if got := countRows(t, s, `SELECT COUNT(*) FROM mail_archive_messages`); got != 0 {
		t.Fatalf("envelope rows = %d, want 0 (blob committed before envelope)", got)
	}
	insertTestMessage(t, s, "p1", "w1", "m1", "with attachment", "42")

	// Metadata arrives before the body is read.
	meta, reader, err := s.OpenBlob(context.Background(), ownerA, wantSHA)
	if err != nil {
		t.Fatalf("OpenBlob: %v", err)
	}
	if meta.SHA256 != wantSHA || meta.SizeBytes != size || meta.MIME != "application/pdf" {
		reader.Close()
		t.Fatalf("metadata before body = %+v", meta)
	}
	body, err := io.ReadAll(reader)
	reader.Close()
	if err != nil || !bytes.Equal(body, payload) {
		t.Fatalf("streamed body mismatch: err=%v equal=%v", err, bytes.Equal(body, payload))
	}

	// Second owner, same content: chunks stored once, refs independent.
	ownerB := Owner{PluginID: "p2", WorkspaceExtID: "w9", ExtMsgID: "m9"}
	blob2, err := s.PutBlob(context.Background(), ownerB, bytes.NewReader(payload), "", nil, "")
	if err != nil {
		t.Fatalf("PutBlob dedup: %v", err)
	}
	if blob2.SHA256 != wantSHA {
		t.Fatalf("dedup sha = %s, want %s", blob2.SHA256, wantSHA)
	}
	if got := countRows(t, s, `SELECT COUNT(*) FROM mail_blob_chunks WHERE sha256 = ?`, wantSHA); got != wantChunks {
		t.Fatalf("chunk rows after dedup = %d, want %d (stored once)", got, wantChunks)
	}
	if _, body2 := readBlobAll(t, s, ownerB, wantSHA); !bytes.Equal(body2, payload) {
		t.Fatal("second owner read-back mismatch")
	}

	// Hash alone is not authority: a third owner is denied on every path.
	ownerC := Owner{PluginID: "p3", WorkspaceExtID: "w3", ExtMsgID: "m3"}
	if _, _, err := s.OpenBlob(context.Background(), ownerC, wantSHA); !errors.Is(err, ErrBlobAccessDenied) {
		t.Fatalf("cross-owner OpenBlob = %v, want ErrBlobAccessDenied", err)
	}
	if ok, err := s.BlobOwnedBy(context.Background(), ownerC, wantSHA); err != nil || ok {
		t.Fatalf("cross-owner BlobOwnedBy = %v/%v, want false/nil", ok, err)
	}
	if _, ok, err := s.LookupBlob(context.Background(), ownerC, wantSHA); err != nil || ok {
		t.Fatalf("cross-owner LookupBlob = %v/%v, want false/nil", ok, err)
	}
	if _, _, err := s.OpenBlob(context.Background(), Owner{}, wantSHA); !errors.Is(err, ErrInvalidOwner) {
		t.Fatalf("hash-only OpenBlob = %v, want ErrInvalidOwner", err)
	}
	if ok, err := s.BlobOwnedBy(context.Background(), ownerA, wantSHA); err != nil || !ok {
		t.Fatalf("owner BlobOwnedBy = %v/%v, want true/nil", ok, err)
	}
}

func TestBlobMismatchAndStreamErrorRollback(t *testing.T) {
	s := openTestStore(t)
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
	payload := makePayload(5000)
	payloadSum := sha256.Sum256(payload)
	actualSHA := hex.EncodeToString(payloadSum[:])

	if _, err := s.PutBlob(context.Background(), owner, bytes.NewReader(payload),
		"", nil, strings.Repeat("0", 64)); !errors.Is(err, ErrBlobHashMismatch) {
		t.Fatalf("hash mismatch = %v, want ErrBlobHashMismatch", err)
	}
	wrongSize := int64(len(payload) + 1)
	if _, err := s.PutBlob(context.Background(), owner, bytes.NewReader(payload),
		"", &wrongSize, ""); !errors.Is(err, ErrBlobSizeMismatch) {
		t.Fatalf("size mismatch = %v, want ErrBlobSizeMismatch", err)
	}
	boom := errors.New("stream boom")
	if _, err := s.PutBlob(context.Background(), owner,
		&errAfterReader{data: makePayload(1000), err: boom}, "", nil, ""); !errors.Is(err, boom) {
		t.Fatalf("stream error = %v, want wrapped boom", err)
	}
	// No partial blob or reference survived any failure.
	if got := countRows(t, s, `SELECT COUNT(*) FROM mail_blobs`); got != 0 {
		t.Fatalf("mail_blobs after rollbacks = %d, want 0", got)
	}
	if got := countRows(t, s, `SELECT COUNT(*) FROM mail_message_blobs`); got != 0 {
		t.Fatalf("message refs after rollbacks = %d, want 0", got)
	}
	if _, _, err := s.OpenBlob(context.Background(), owner, actualSHA); !errors.Is(err, ErrBlobNotFound) {
		t.Fatalf("OpenBlob rolled-back blob = %v, want ErrBlobNotFound", err)
	}
}

func TestBlobInvalidExpectationLeavesStreamUntouched(t *testing.T) {
	s := openTestStore(t)
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}

	r := bytes.NewReader(makePayload(100))
	if _, err := s.PutBlob(context.Background(), owner, r, "", nil, "not-hex"); !errors.Is(err, ErrInvalidBlobExpectation) {
		t.Fatalf("malformed expected sha = %v, want ErrInvalidBlobExpectation", err)
	}
	if r.Len() != 100 {
		t.Fatalf("stream consumed %d bytes on rejected expectation, want untouched", 100-r.Len())
	}
	negative := int64(-1)
	r2 := bytes.NewReader(makePayload(10))
	if _, err := s.PutBlob(context.Background(), owner, r2, "", &negative, ""); !errors.Is(err, ErrInvalidBlobExpectation) {
		t.Fatalf("negative expected size = %v, want ErrInvalidBlobExpectation", err)
	}
	if r2.Len() != 10 {
		t.Fatal("stream consumed on negative-size rejection")
	}
	if _, err := s.PutBlob(context.Background(), Owner{}, bytes.NewReader(makePayload(1)), "", nil, ""); !errors.Is(err, ErrInvalidOwner) {
		t.Fatalf("empty owner = %v, want ErrInvalidOwner", err)
	}
	both := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1", DraftID: "d1"}
	if _, err := s.PutBlob(context.Background(), both, bytes.NewReader(makePayload(1)), "", nil, ""); !errors.Is(err, ErrInvalidOwner) {
		t.Fatalf("dual owner = %v, want ErrInvalidOwner", err)
	}
}

func TestBlobEmptyAndStreamingPattern(t *testing.T) {
	s := openTestStore(t)
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}

	emptySum := sha256.Sum256(nil)
	emptySHA := hex.EncodeToString(emptySum[:])
	blob, err := s.PutBlob(context.Background(), owner, bytes.NewReader(nil), "", nil, "")
	if err != nil {
		t.Fatalf("PutBlob empty: %v", err)
	}
	if blob.SHA256 != emptySHA || blob.SizeBytes != 0 || blob.MIME != "application/octet-stream" {
		t.Fatalf("empty blob = %+v, want sha=%s size=0 default mime", blob, emptySHA)
	}
	if got := countRows(t, s, `SELECT COUNT(*) FROM mail_blob_chunks WHERE sha256 = ?`, emptySHA); got != 0 {
		t.Fatalf("empty blob chunks = %d, want 0", got)
	}
	_, body := readBlobAll(t, s, owner, emptySHA)
	if len(body) != 0 {
		t.Fatalf("empty blob body = %d bytes, want 0", len(body))
	}

	// Unknown length/hash, generated chunk-by-chunk: verify by hashing the
	// read-back stream, never by materializing the payload.
	gen := int64(ChunkSize*3 + 12345)
	blob2, err := s.PutBlob(context.Background(), owner, &patternReader{remaining: gen}, "application/octet-stream", nil, "")
	if err != nil {
		t.Fatalf("PutBlob pattern: %v", err)
	}
	want := sha256.New()
	if _, err := io.Copy(want, &patternReader{remaining: gen}); err != nil {
		t.Fatal(err)
	}
	if blob2.SHA256 != hex.EncodeToString(want.Sum(nil)) || blob2.SizeBytes != gen {
		t.Fatalf("pattern blob = %+v, want size %d", blob2, gen)
	}
	meta, reader, err := s.OpenBlob(context.Background(), owner, blob2.SHA256)
	if err != nil {
		t.Fatalf("OpenBlob pattern: %v", err)
	}
	if meta.SizeBytes != gen {
		reader.Close()
		t.Fatalf("pattern metadata size = %d, want %d", meta.SizeBytes, gen)
	}
	gotHash := sha256.New()
	if _, err := io.Copy(gotHash, reader); err != nil {
		reader.Close()
		t.Fatalf("copy pattern blob: %v", err)
	}
	reader.Close()
	if hex.EncodeToString(gotHash.Sum(nil)) != blob2.SHA256 {
		t.Fatal("pattern read-back hash mismatch")
	}
	if got := countRows(t, s, `SELECT COUNT(*) FROM mail_blob_chunks WHERE sha256 = ?`, blob2.SHA256); got != 4 {
		t.Fatalf("pattern chunks = %d, want 4", got)
	}
}

func TestBlobDraftOwnerRequiresExistingDraftInScope(t *testing.T) {
	s := openTestStore(t)
	payload := makePayload(2048)
	draftOwner := Owner{PluginID: "p1", WorkspaceExtID: "w1", DraftID: "draft-missing"}
	if _, err := s.PutBlob(context.Background(), draftOwner, bytes.NewReader(payload), "", nil, ""); !errors.Is(err, ErrDraftNotFound) {
		t.Fatalf("PutBlob for missing draft = %v, want ErrDraftNotFound", err)
	}
	if got := countRows(t, s, `SELECT COUNT(*) FROM mail_blobs`); got != 0 {
		t.Fatalf("blob rows after draft rejection = %d, want 0", got)
	}

	if _, err := s.CreateDraft(context.Background(), Draft{
		DraftID: "draft-1", PluginID: "p1", WorkspaceExtID: "w1", Origin: "human",
	}); err != nil {
		t.Fatalf("CreateDraft: %v", err)
	}
	scoped := Owner{PluginID: "p1", WorkspaceExtID: "w1", DraftID: "draft-1"}
	blob, err := s.PutBlob(context.Background(), scoped, bytes.NewReader(payload), "", nil, "")
	if err != nil {
		t.Fatalf("PutBlob for existing draft: %v", err)
	}
	wrongScope := Owner{PluginID: "p1", WorkspaceExtID: "w2", DraftID: "draft-1"}
	if _, err := s.PutBlob(context.Background(), wrongScope, bytes.NewReader(makePayload(10)), "", nil, ""); !errors.Is(err, ErrDraftNotFound) {
		t.Fatalf("PutBlob cross-scope draft = %v, want ErrDraftNotFound", err)
	}
	if _, body := readBlobAll(t, s, scoped, blob.SHA256); !bytes.Equal(body, payload) {
		t.Fatal("draft-owned read-back mismatch")
	}
	if _, _, err := s.OpenBlob(context.Background(),
		Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}, blob.SHA256); !errors.Is(err, ErrBlobAccessDenied) {
		t.Fatalf("message owner reading draft blob = %v, want ErrBlobAccessDenied", err)
	}
}

// unexpectedEOFReader returns its final bytes together with
// io.ErrUnexpectedEOF in a single Read - a truncated stream, not a clean EOF.
type unexpectedEOFReader struct{ data []byte }

func (r *unexpectedEOFReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	if len(r.data) == 0 {
		return n, io.ErrUnexpectedEOF
	}
	return n, nil
}

// eofWithDataReader returns its final bytes together with a clean io.EOF.
type eofWithDataReader struct{ data []byte }

func (r *eofWithDataReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	if len(r.data) == 0 {
		return n, io.EOF
	}
	return n, nil
}

func TestBlobPutRejectsUnexpectedEOFStream(t *testing.T) {
	s := openTestStore(t)
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
	payload := makePayload(1000)
	if _, err := s.PutBlob(context.Background(), owner, &unexpectedEOFReader{data: payload}, "", nil, ""); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("PutBlob unexpected-EOF stream = %v, want io.ErrUnexpectedEOF", err)
	}
	if got := countRows(t, s, `SELECT COUNT(*) FROM mail_blobs`); got != 0 {
		t.Fatalf("mail_blobs after unexpected-EOF rollback = %d, want 0", got)
	}
	if got := countRows(t, s, `SELECT COUNT(*) FROM mail_message_blobs`); got != 0 {
		t.Fatalf("message refs after unexpected-EOF rollback = %d, want 0", got)
	}
	// The same bytes ending in a clean EOF are accepted.
	blob, err := s.PutBlob(context.Background(), owner, &eofWithDataReader{data: payload}, "", nil, "")
	if err != nil {
		t.Fatalf("PutBlob clean-EOF-with-data stream: %v", err)
	}
	if _, body := readBlobAll(t, s, owner, blob.SHA256); !bytes.Equal(body, payload) {
		t.Fatal("clean-EOF read-back mismatch")
	}
}

func TestBlobReaderReleasesLockBetweenChunks(t *testing.T) {
	s := openTestStore(t)
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
	payload := makePayload(ChunkSize + 5000)
	blob, err := s.PutBlob(context.Background(), owner, bytes.NewReader(payload), "", nil, "")
	if err != nil {
		t.Fatalf("PutBlob: %v", err)
	}
	_, reader, err := s.OpenBlob(context.Background(), owner, blob.SHA256)
	if err != nil {
		t.Fatalf("OpenBlob: %v", err)
	}
	one := make([]byte, 1)
	if n, err := reader.Read(one); n != 1 || err != nil {
		t.Fatalf("first Read = %d/%v, want 1/nil", n, err)
	}
	// Paused mid-stream (consumer busy elsewhere), a store operation must
	// complete without waiting for the reader to close.
	type lookupResult struct {
		ok  bool
		err error
	}
	result := make(chan lookupResult, 1)
	done := make(chan struct{})
	go func() {
		_, ok, err := s.LookupBlob(context.Background(), owner, blob.SHA256)
		result <- lookupResult{ok, err}
		close(done)
	}()
	wstestutil.WaitSignal(t, "store operation completes while blob reader paused between chunks", done)
	if res := <-result; res.err != nil || !res.ok {
		t.Fatalf("LookupBlob while reader paused = ok=%v err=%v", res.ok, res.err)
	}
	rest, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read rest: %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("reader Close: %v", err)
	}
	if got := append(one, rest...); !bytes.Equal(got, payload) {
		t.Fatal("reader payload mismatch after interleaved store operation")
	}
}

func TestBlobReaderMidStreamGuards(t *testing.T) {
	setup := func(t *testing.T) (*Store, Owner, Blob) {
		t.Helper()
		s := openTestStore(t)
		owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
		blob, err := s.PutBlob(context.Background(), owner, bytes.NewReader(makePayload(ChunkSize+100)), "", nil, "")
		if err != nil {
			t.Fatalf("PutBlob: %v", err)
		}
		return s, owner, blob
	}
	readFirstChunk := func(t *testing.T, reader io.Reader) {
		t.Helper()
		if _, err := io.ReadFull(reader, make([]byte, ChunkSize)); err != nil {
			t.Fatalf("read first chunk: %v", err)
		}
	}

	t.Run("revoked reference", func(t *testing.T) {
		s, owner, blob := setup(t)
		_, reader, err := s.OpenBlob(context.Background(), owner, blob.SHA256)
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		readFirstChunk(t, reader)
		if _, err := s.db.ExecContext(context.Background(),
			`DELETE FROM mail_message_blobs WHERE sha256 = ?`, blob.SHA256); err != nil {
			t.Fatal(err)
		}
		if _, err := reader.Read(make([]byte, 1)); !errors.Is(err, ErrBlobAccessDenied) {
			t.Fatalf("Read after reference revoked = %v, want ErrBlobAccessDenied", err)
		}
	})

	t.Run("cancelled context", func(t *testing.T) {
		s, owner, blob := setup(t)
		ctx, cancel := context.WithCancel(context.Background())
		_, reader, err := s.OpenBlob(ctx, owner, blob.SHA256)
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		readFirstChunk(t, reader)
		cancel()
		if _, err := reader.Read(make([]byte, 1)); !errors.Is(err, context.Canceled) {
			t.Fatalf("Read after context cancel = %v, want context.Canceled", err)
		}
	})

	t.Run("closed store", func(t *testing.T) {
		s, owner, blob := setup(t)
		_, reader, err := s.OpenBlob(context.Background(), owner, blob.SHA256)
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		readFirstChunk(t, reader)
		if err := s.Close(); err != nil {
			t.Fatalf("Close store mid-stream: %v", err)
		}
		if _, err := reader.Read(make([]byte, 1)); !errors.Is(err, ErrStoreClosed) {
			t.Fatalf("Read after store Close = %v, want ErrStoreClosed", err)
		}
	})
}
