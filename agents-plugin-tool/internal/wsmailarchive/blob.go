package wsmailarchive

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
)

var (
	// ErrInvalidOwner rejects an Owner that does not name exactly one
	// message or draft within a plugin/workspace scope.
	ErrInvalidOwner = errors.New("wsmailarchive: invalid blob owner")
	// ErrBlobNotFound reports a hash with no committed blob (also used for
	// malformed hashes on read paths, so they reveal nothing).
	ErrBlobNotFound = errors.New("wsmailarchive: blob not found")
	// ErrBlobAccessDenied reports a committed blob the named owner does not
	// hold a reference to. Knowledge of the hash alone never grants access.
	ErrBlobAccessDenied = errors.New("wsmailarchive: blob access denied for owner")
	// ErrBlobHashMismatch reports a stream whose computed SHA-256 differs
	// from the caller's expectation; nothing is published.
	ErrBlobHashMismatch = errors.New("wsmailarchive: blob sha256 mismatch")
	// ErrBlobSizeMismatch reports a stream whose length differs from the
	// caller's expectation; nothing is published.
	ErrBlobSizeMismatch = errors.New("wsmailarchive: blob size mismatch")
	// ErrInvalidBlobExpectation rejects malformed expectations before the
	// stream is touched (bad/negative size, non-hex expected hash).
	ErrInvalidBlobExpectation = errors.New("wsmailarchive: invalid blob expectation")
	// ErrBlobReaderClosed is returned by a blobReader used after Close.
	ErrBlobReaderClosed = errors.New("wsmailarchive: blob reader is closed")
)

const defaultMIME = "application/octet-stream"

// PutBlob streams r exactly once in ChunkSize pieces, computing the
// authoritative SHA-256/size while streaming, and publishes the chunked blob
// plus the owner's reference atomically. expectedSize/expectedSHA are
// optional (nil/""); when supplied they are validated at end-of-stream and a
// mismatch rolls everything back leaving no visible partial blob. Malformed
// expectations are rejected before r is read. The stream is never retried:
// on any error after reading began the caller must supply a fresh reader.
//
// owner must be valid. A message owner may commit before its envelope row
// exists (the reference is the ownership record; ingest fills the envelope
// later). A draft owner must already exist in the same plugin/workspace
// scope, else ErrDraftNotFound and nothing is stored. Identical content is
// deduplicated: chunks are stored once, each owner holds its own reference,
// and the first writer's MIME wins.
func (s *Store) PutBlob(ctx context.Context, owner Owner, r io.Reader, mime string,
	expectedSize *int64, expectedSHA string) (Blob, error) {
	if !owner.Valid() {
		return Blob{}, ErrInvalidOwner
	}
	if r == nil {
		return Blob{}, fmt.Errorf("%w: nil reader", ErrInvalidBlobExpectation)
	}
	mime = strings.TrimSpace(mime)
	if mime == "" {
		mime = defaultMIME
	}
	if strings.ContainsAny(mime, "\r\n") {
		return Blob{}, fmt.Errorf("%w: invalid mime %q", ErrInvalidBlobExpectation, mime)
	}
	if expectedSize != nil && *expectedSize < 0 {
		return Blob{}, fmt.Errorf("%w: negative expected size %d", ErrInvalidBlobExpectation, *expectedSize)
	}
	wantSHA := strings.ToLower(strings.TrimSpace(expectedSHA))
	if wantSHA != "" && !isSHA256Hex(wantSHA) {
		return Blob{}, fmt.Errorf("%w: malformed expected sha256 %q", ErrInvalidBlobExpectation, expectedSHA)
	}
	if err := ctx.Err(); err != nil {
		return Blob{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Blob{}, ErrStoreClosed
	}

	// Begin under retry before touching the stream; after this point the
	// transaction is never replayed (the stream cannot be rewound).
	var tx *sql.Tx
	if err := busyRetry(ctx, func(shielded context.Context) error {
		var beginErr error
		tx, beginErr = s.db.BeginTx(shielded, nil)
		return beginErr
	}); err != nil {
		return Blob{}, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	shielded, err := shield(ctx)
	if err != nil {
		return Blob{}, err
	}

	if owner.DraftID != "" {
		var draftPlugin, draftWS string
		err := tx.QueryRowContext(shielded,
			`SELECT plugin_id, workspace_ext_id FROM mail_drafts WHERE draft_id = ?`,
			owner.DraftID).Scan(&draftPlugin, &draftWS)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && (draftPlugin != owner.PluginID || draftWS != owner.WorkspaceExtID)) {
			return Blob{}, fmt.Errorf("%w: draft %q in scope %s/%s", ErrDraftNotFound, owner.DraftID, owner.PluginID, owner.WorkspaceExtID)
		}
		if err != nil {
			return Blob{}, err
		}
	}

	createdAt := formatArchiveTime(s.nowUTC())
	blob, err := stageBlobTx(ctx, shielded, tx, r, mime, expectedSize, wantSHA, createdAt)
	if err != nil {
		return Blob{}, err
	}

	if err := insertBlobRefTx(shielded, tx, owner, blob.SHA256); err != nil {
		return Blob{}, err
	}
	if err := tx.Commit(); err != nil {
		return Blob{}, err
	}
	committed = true
	return blob, nil
}

// stageBlobTx streams r exactly once in ChunkSize pieces into tx under a
// provisional staging key, computing the authoritative SHA-256/size while
// streaming, and publishes the chunked blob row inside tx (renaming the
// staging row to its final SHA-256, or discarding it when identical
// content is already committed — the first writer's MIME wins). It
// inserts no owner reference: PutBlob adds one before committing, and the
// draft-attachment upload replaces the draft's whole reference set in
// the same transaction. Cancellation is checked against the caller's ctx
// before every chunk; any error leaves the caller to roll tx back, which
// discards the staged chunks with it. Chunk staging has no size cap:
// the stream is bounded only by the caller's reader and the archive's
// storage, matching PutBlob.
func stageBlobTx(ctx context.Context, shielded context.Context, tx *sql.Tx, r io.Reader, mime string,
	expectedSize *int64, wantSHA string, createdAt string) (Blob, error) {
	placeholder, err := stagingKey()
	if err != nil {
		return Blob{}, err
	}
	if _, err := tx.ExecContext(shielded,
		`INSERT INTO mail_blobs(sha256, size_bytes, chunk_count, mime, created_at) VALUES (?, 0, 0, ?, ?)`,
		placeholder, mime, createdAt); err != nil {
		return Blob{}, err
	}

	hash := sha256.New()
	buf := make([]byte, ChunkSize)
	var size, chunkNo int64
	for {
		if err := ctx.Err(); err != nil {
			return Blob{}, err
		}
		n, readErr := readChunk(r, buf)
		if n > 0 {
			hash.Write(buf[:n])
			if _, err := tx.ExecContext(shielded,
				`INSERT INTO mail_blob_chunks(sha256, chunk_no, data) VALUES (?, ?, ?)`,
				placeholder, chunkNo, buf[:n]); err != nil {
				return Blob{}, err
			}
			size += int64(n)
			chunkNo++
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return Blob{}, fmt.Errorf("wsmailarchive: read blob stream: %w", readErr)
		}
	}
	finalSHA := hex.EncodeToString(hash.Sum(nil))
	if expectedSize != nil && size != *expectedSize {
		return Blob{}, fmt.Errorf("%w: got %d bytes, expected %d", ErrBlobSizeMismatch, size, *expectedSize)
	}
	if wantSHA != "" && finalSHA != wantSHA {
		return Blob{}, fmt.Errorf("%w: got %s, expected %s", ErrBlobHashMismatch, finalSHA, wantSHA)
	}

	storedMIME := mime
	var existingSize int64
	existingMIME := ""
	existingErr := tx.QueryRowContext(shielded,
		`SELECT size_bytes, mime FROM mail_blobs WHERE sha256 = ?`, finalSHA).Scan(&existingSize, &existingMIME)
	switch {
	case existingErr == nil:
		if existingSize != size {
			return Blob{}, fmt.Errorf("%w: committed blob %s has size %d, stream has %d",
				ErrCorruptArchive, finalSHA, existingSize, size)
		}
		storedMIME = existingMIME
		if _, err := tx.ExecContext(shielded, `DELETE FROM mail_blobs WHERE sha256 = ?`, placeholder); err != nil {
			return Blob{}, err
		}
	case errors.Is(existingErr, sql.ErrNoRows):
		if _, err := tx.ExecContext(shielded,
			`UPDATE mail_blobs SET sha256 = ?, size_bytes = ?, chunk_count = ? WHERE sha256 = ?`,
			finalSHA, size, chunkNo, placeholder); err != nil {
			return Blob{}, err
		}
	default:
		return Blob{}, existingErr
	}
	return Blob{SHA256: finalSHA, SizeBytes: size, MIME: storedMIME}, nil
}

// readChunk fills buf once and reports a clean EOF only when the underlying
// reader itself returns io.EOF (with or without a partial final chunk).
// io.ReadFull is deliberately not used: it reports a reader's own
// io.ErrUnexpectedEOF identically to a clean EOF after a partial fill,
// which would let a truncated stream publish as a complete blob. Here any
// non-EOF error - including a reader-returned io.ErrUnexpectedEOF alongside
// n>0 - is returned as an error so PutBlob rolls the whole stream back.
func readChunk(r io.Reader, buf []byte) (int, error) {
	total := 0
	emptyReads := 0
	for total < len(buf) {
		n, err := r.Read(buf[total:])
		total += n
		if err != nil {
			if errors.Is(err, io.EOF) {
				return total, io.EOF
			}
			return total, err
		}
		if n == 0 {
			emptyReads++
			if emptyReads > 100 {
				return total, io.ErrNoProgress
			}
		} else {
			emptyReads = 0
		}
	}
	return total, nil
}

func stagingKey() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "stage:" + hex.EncodeToString(b[:]), nil
}

func insertBlobRefTx(ctx context.Context, tx *sql.Tx, owner Owner, sha string) error {
	if owner.DraftID != "" {
		_, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO mail_draft_blobs(draft_id, sha256) VALUES (?, ?)`,
			owner.DraftID, sha)
		return err
	}
	_, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO mail_message_blobs(plugin_id, workspace_ext_id, ext_msg_id, sha256) VALUES (?, ?, ?, ?)`,
		owner.PluginID, owner.WorkspaceExtID, owner.ExtMsgID, sha)
	return err
}

// BlobOwnedBy reports whether owner holds a reference to sha. A missing blob
// or a malformed hash reports (false, nil); cross-owner knowledge of the
// hash alone never reports true.
func (s *Store) BlobOwnedBy(ctx context.Context, owner Owner, sha string) (bool, error) {
	_, ok, err := s.LookupBlob(ctx, owner, sha)
	return ok, err
}

// LookupBlob returns the committed metadata for sha only when owner holds a
// reference to it. It never selects chunk data.
func (s *Store) LookupBlob(ctx context.Context, owner Owner, sha string) (Blob, bool, error) {
	if !owner.Valid() {
		return Blob{}, false, ErrInvalidOwner
	}
	normalized, ok := normalizeSHA(sha)
	if !ok {
		return Blob{}, false, nil
	}
	var blob Blob
	var found bool
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		meta, metaOK, err := blobMetaTx(shielded, tx, normalized)
		if err != nil || !metaOK {
			return err
		}
		owned, err := blobOwnedTx(shielded, tx, owner, normalized)
		if err != nil || !owned {
			return err
		}
		blob, found = meta, true
		return nil
	})
	return blob, found, err
}

// OpenBlob returns the blob's metadata before any chunk is read, plus a
// streaming reader that yields ChunkSize-bounded pieces. Access requires
// owner to hold a message or draft reference to sha; hash-only and
// cross-owner reads fail with ErrBlobAccessDenied. The reader does not hold
// the store lock between Read calls - the caller's own IO (for example a
// slow network write) never blocks store operations or shutdown. Before
// each chunk fetch the reader re-admits the original context and rechecks
// that the store is open, the reader is unclosed, and the owner still holds
// its reference. Callers should still defer Close to release the reader.
func (s *Store) OpenBlob(ctx context.Context, owner Owner, sha string) (Blob, io.ReadCloser, error) {
	if !owner.Valid() {
		return Blob{}, nil, ErrInvalidOwner
	}
	normalized, ok := normalizeSHA(sha)
	if !ok {
		return Blob{}, nil, fmt.Errorf("%w: malformed sha256", ErrBlobNotFound)
	}
	shielded, err := shield(ctx)
	if err != nil {
		return Blob{}, nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Blob{}, nil, ErrStoreClosed
	}
	var meta Blob
	var chunkCount int64
	err = s.db.QueryRowContext(shielded,
		`SELECT size_bytes, chunk_count, mime FROM mail_blobs WHERE sha256 = ?`, normalized).
		Scan(&meta.SizeBytes, &chunkCount, &meta.MIME)
	if errors.Is(err, sql.ErrNoRows) {
		return Blob{}, nil, fmt.Errorf("%w: %s", ErrBlobNotFound, normalized)
	}
	if err != nil {
		return Blob{}, nil, err
	}
	meta.SHA256 = normalized
	owned, err := blobOwnedDB(shielded, s.db, owner, normalized)
	if err != nil {
		return Blob{}, nil, err
	}
	if !owned {
		return Blob{}, nil, fmt.Errorf("%w: %s", ErrBlobAccessDenied, normalized)
	}
	// The store lock is released on return; the reader re-acquires it only
	// briefly per chunk fetch (see blobReader.fetchChunk).
	return meta, &blobReader{store: s, ctx: ctx, owner: owner, sha: normalized, size: meta.SizeBytes, chunks: chunkCount}, nil
}

func blobMetaTx(ctx context.Context, tx *sql.Tx, sha string) (Blob, bool, error) {
	var b Blob
	err := tx.QueryRowContext(ctx,
		`SELECT size_bytes, mime FROM mail_blobs WHERE sha256 = ?`, sha).Scan(&b.SizeBytes, &b.MIME)
	if errors.Is(err, sql.ErrNoRows) {
		return Blob{}, false, nil
	}
	if err != nil {
		return Blob{}, false, err
	}
	b.SHA256 = sha
	return b, true, nil
}

type blobQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func blobOwnedTx(ctx context.Context, tx *sql.Tx, owner Owner, sha string) (bool, error) {
	return blobOwnedDB(ctx, tx, owner, sha)
}

func blobOwnedDB(ctx context.Context, q blobQuerier, owner Owner, sha string) (bool, error) {
	query, args := ownedQuery(owner, sha)
	var owned int64
	if err := q.QueryRowContext(ctx, query, args...).Scan(&owned); err != nil {
		return false, err
	}
	return owned != 0, nil
}

func ownedQuery(owner Owner, sha string) (string, []any) {
	if owner.DraftID != "" {
		return `SELECT EXISTS(
			SELECT 1 FROM mail_draft_blobs db
			JOIN mail_drafts d ON d.draft_id = db.draft_id
			WHERE db.sha256 = ? AND db.draft_id = ? AND d.plugin_id = ? AND d.workspace_ext_id = ?)`,
			[]any{sha, owner.DraftID, owner.PluginID, owner.WorkspaceExtID}
	}
	return `SELECT EXISTS(
		SELECT 1 FROM mail_message_blobs
		WHERE plugin_id = ? AND workspace_ext_id = ? AND ext_msg_id = ? AND sha256 = ?)`,
		[]any{owner.PluginID, owner.WorkspaceExtID, owner.ExtMsgID, sha}
}

// GarbageCollectResult reports blobs removed by CollectGarbage.
type GarbageCollectResult struct {
	DeletedBlobs int64 `json:"deleted_blobs"`
	FreedBytes   int64 `json:"freed_bytes"`
}

const garbageBatch = 500

// CollectGarbage deletes committed blobs owned by neither a message nor a
// draft reference (shared ownership: one surviving reference keeps the
// blob). Deletion runs in bounded batches; freed bytes are payload bytes.
func (s *Store) CollectGarbage(ctx context.Context) (GarbageCollectResult, error) {
	var result GarbageCollectResult
	for {
		var batch int
		var batchDeleted, batchFreed int64
		err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
			batch, batchDeleted, batchFreed = 0, 0, 0
			rows, err := tx.QueryContext(shielded, `
				SELECT b.sha256, b.size_bytes FROM mail_blobs b
				WHERE NOT EXISTS (SELECT 1 FROM mail_message_blobs r WHERE r.sha256 = b.sha256)
				  AND NOT EXISTS (SELECT 1 FROM mail_draft_blobs r WHERE r.sha256 = b.sha256)
				LIMIT ?`, garbageBatch)
			if err != nil {
				return err
			}
			type orphan struct {
				sha  string
				size int64
			}
			var orphans []orphan
			for rows.Next() {
				var o orphan
				if err := rows.Scan(&o.sha, &o.size); err != nil {
					rows.Close()
					return err
				}
				orphans = append(orphans, o)
			}
			if err := rows.Err(); err != nil {
				rows.Close()
				return err
			}
			if err := rows.Close(); err != nil {
				return err
			}
			batch = len(orphans)
			for _, o := range orphans {
				if _, err := tx.ExecContext(shielded, `DELETE FROM mail_blobs WHERE sha256 = ?`, o.sha); err != nil {
					return err
				}
				batchDeleted++
				batchFreed += o.size
			}
			return nil
		})
		if err != nil {
			return result, err
		}
		result.DeletedBlobs += batchDeleted
		result.FreedBytes += batchFreed
		if batch < garbageBatch {
			return result, nil
		}
	}
}

// deleteBlobIfOrphanedTx removes sha's blob (cascading chunks) when no
// message or draft reference remains. Caller holds the transaction.
func deleteBlobIfOrphanedTx(ctx context.Context, tx *sql.Tx, sha string) error {
	var refs int64
	if err := tx.QueryRowContext(ctx, `
		SELECT (SELECT COUNT(*) FROM mail_message_blobs WHERE sha256 = ?)
		     + (SELECT COUNT(*) FROM mail_draft_blobs WHERE sha256 = ?)`, sha, sha).Scan(&refs); err != nil {
		return err
	}
	if refs > 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM mail_blobs WHERE sha256 = ?`, sha)
	return err
}

// blobReader streams chunks one at a time. Its own mutex guards the read
// state and is held only inside Read (a short SQL fetch plus a copy); the
// store lock is taken briefly per chunk fetch and released before Read
// returns, so pauses between Read calls - the consumer writing to a slow
// destination - hold no lock at all.
type blobReader struct {
	store  *Store
	ctx    context.Context // caller's original ctx, re-admitted before each chunk SQL
	owner  Owner
	sha    string
	size   int64
	chunks int64

	mu        sync.Mutex
	nextChunk int64
	buf       []byte
	off       int
	readTotal int64
	closed    bool
}

func (r *blobReader) Read(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return 0, ErrBlobReaderClosed
	}
	if len(p) == 0 {
		return 0, nil
	}
	for r.off >= len(r.buf) {
		if r.nextChunk >= r.chunks {
			if r.readTotal != r.size {
				return 0, fmt.Errorf("%w: blob %s streamed %d of %d bytes",
					ErrCorruptArchive, r.sha, r.readTotal, r.size)
			}
			return 0, io.EOF
		}
		data, err := r.fetchChunk()
		if err != nil {
			return 0, err
		}
		r.buf = data
		r.off = 0
		r.nextChunk++
		if len(data) == 0 {
			continue
		}
	}
	n := copy(p, r.buf[r.off:])
	r.off += n
	r.readTotal += int64(n)
	return n, nil
}

// fetchChunk loads the next chunk under a short store-lock hold. The
// original context is re-admitted before any SQL, then closed state and
// ownership are rechecked: a store closed, context cancelled, or reference
// revoked mid-stream stops the read instead of serving later chunks.
func (r *blobReader) fetchChunk() ([]byte, error) {
	shielded, err := shield(r.ctx)
	if err != nil {
		return nil, err
	}
	s := r.store
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.closed {
		return nil, ErrBlobReaderClosed
	}
	if s.closed {
		return nil, ErrStoreClosed
	}
	owned, err := blobOwnedDB(shielded, s.db, r.owner, r.sha)
	if err != nil {
		return nil, err
	}
	if !owned {
		return nil, fmt.Errorf("%w: %s", ErrBlobAccessDenied, r.sha)
	}
	var data []byte
	err = s.db.QueryRowContext(shielded,
		`SELECT data FROM mail_blob_chunks WHERE sha256 = ? AND chunk_no = ?`,
		r.sha, r.nextChunk).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: blob %s missing chunk %d", ErrCorruptArchive, r.sha, r.nextChunk)
	}
	if err != nil {
		return nil, err
	}
	return data, nil
}

func (r *blobReader) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	return nil
}

func normalizeSHA(sha string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(sha))
	if !isSHA256Hex(s) {
		return "", false
	}
	return s, true
}

func isSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}
