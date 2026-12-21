package wsext

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// BlobDirName is the Type 5 blob storage directory under the daemon state dir.
	BlobDirName = "ext-blobs"
	// BlobStagingDirName holds uncommitted staging files under ext-blobs/.
	BlobStagingDirName = ".staging"
	// DefaultBlobMaxSizeBytes caps a single Type 5 blob when no smaller cap applies (25 MiB).
	DefaultBlobMaxSizeBytes int64 = 25 * 1024 * 1024
)

var (
	blobIDRe    = regexp.MustCompile(`^blob_[a-f0-9]{32}$`)
	blobTokenRe = regexp.MustCompile(`^stg_[a-f0-9]{32}$`)
	sha256HexRe = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// ValidateBlobID validates an opaque committed blob_id.
func ValidateBlobID(id string) error {
	if !blobIDRe.MatchString(id) {
		return fmt.Errorf("invalid blob_id %q", id)
	}
	return nil
}

// BlobStoreOptions configures NewBlobStore.
type BlobStoreOptions struct {
	Cache        *CacheStore
	MaxSizeBytes int64
	StagingTTL   time.Duration
	Now          func() time.Time
}

type stagedBlobSlot struct {
	token        string
	pluginID     string
	extRef       string
	mime         string
	filename     string
	purpose      string
	maxSizeBytes int64
	path         string
	createdAt    time.Time
	expiresAt    time.Time
}

// BlobStore manages out-of-band Type 5 blob staging and opaque blob_id storage
// under <daemon state dir>/ext-blobs/. Original filenames are stored strictly
// in SQLite metadata (CacheStore) and never appear in filesystem paths.
type BlobStore struct {
	root         string
	stagingDir   string
	cache        *CacheStore
	maxSizeBytes int64
	stagingTTL   time.Duration
	now          func() time.Time

	mu     sync.Mutex
	slots  map[string]*stagedBlobSlot
	memIdx map[string]BlobMeta // fallback when Cache is nil in isolated tests
	stopCh chan struct{}
	doneCh chan struct{}
}

// NewBlobStore initializes Type 5 blob storage under filepath.Join(stateDir, "ext-blobs").
func NewBlobStore(stateDir string, opts BlobStoreOptions) (*BlobStore, error) {
	if strings.TrimSpace(stateDir) == "" {
		return nil, errors.New("wsext blobs: empty state directory")
	}
	absState, err := filepath.Abs(stateDir)
	if err != nil {
		return nil, err
	}
	root := filepath.Join(absState, BlobDirName)
	staging := filepath.Join(root, BlobStagingDirName)
	if err := os.MkdirAll(staging, 0o700); err != nil {
		return nil, fmt.Errorf("wsext blobs: mkdir staging: %w", err)
	}
	maxBytes := opts.MaxSizeBytes
	if maxBytes <= 0 {
		maxBytes = DefaultBlobMaxSizeBytes
	}
	ttl := opts.StagingTTL
	if ttl <= 0 {
		ttl = DefaultBlobStagingTTL
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	s := &BlobStore{
		root:         root,
		stagingDir:   staging,
		cache:        opts.Cache,
		maxSizeBytes: maxBytes,
		stagingTTL:   ttl,
		now:          nowFn,
		slots:        map[string]*stagedBlobSlot{},
		memIdx:       map[string]BlobMeta{},
	}
	// Sweep orphaned staging files left by a prior crash whose mtime exceeds TTL.
	s.SweepExpired()
	return s, nil
}

// Root returns the absolute ext-blobs directory path.
func (s *BlobStore) Root() string { return s.root }

// StagingDir returns the absolute ext-blobs/.staging directory path.
func (s *BlobStore) StagingDir() string { return s.stagingDir }

// StartSweeper starts a background goroutine that sweeps expired staging slots
// periodically until Close is called.
func (s *BlobStore) StartSweeper(interval time.Duration) {
	if interval <= 0 {
		interval = time.Minute
	}
	s.mu.Lock()
	if s.stopCh != nil {
		s.mu.Unlock()
		return
	}
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	s.stopCh = stopCh
	s.doneCh = doneCh
	s.mu.Unlock()

	go func() {
		defer close(doneCh)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				s.SweepExpired()
			}
		}
	}()
}

// Close stops the background sweeper if running.
func (s *BlobStore) Close() {
	s.mu.Lock()
	stopCh := s.stopCh
	doneCh := s.doneCh
	s.stopCh = nil
	s.doneCh = nil
	s.mu.Unlock()
	if stopCh != nil {
		close(stopCh)
		<-doneCh
	}
}

// Prepare reserves a Type 5 staging file for pluginID, enforcing max_size_bytes
// upfront before any bytes are written.
func (s *BlobStore) Prepare(pluginID string, params BlobPrepareParams, adapterMaxBytes int64) (BlobPrepareResult, error) {
	if err := ValidatePluginID(pluginID); err != nil {
		return BlobPrepareResult{}, &RPCError{Code: JSONRPCInvalidParams, Message: err.Error()}
	}
	if !utf8.ValidString(params.ExtRef) || len(params.ExtRef) > 1024 {
		return BlobPrepareResult{}, &RPCError{Code: JSONRPCInvalidParams, Message: "invalid ext_ref"}
	}
	if strings.TrimSpace(params.Mime) == "" || len(params.Mime) > 256 || !utf8.ValidString(params.Mime) {
		return BlobPrepareResult{}, &RPCError{Code: JSONRPCInvalidParams, Message: "mime is required"}
	}
	if !utf8.ValidString(params.Filename) || len(params.Filename) > 1024 {
		return BlobPrepareResult{}, &RPCError{Code: JSONRPCInvalidParams, Message: "invalid filename"}
	}
	switch params.Purpose {
	case "", BlobPurposeThumbnail, BlobPurposeFull, BlobPurposeAvatar, BlobPurposeChallenge:
	default:
		return BlobPrepareResult{}, &RPCError{Code: JSONRPCInvalidParams, Message: fmt.Sprintf("unsupported blob purpose %q", params.Purpose)}
	}
	capBytes := s.maxSizeBytes
	if adapterMaxBytes > 0 && adapterMaxBytes < capBytes {
		capBytes = adapterMaxBytes
	}
	if params.SizeHint < 0 {
		return BlobPrepareResult{}, &RPCError{Code: JSONRPCInvalidParams, Message: "size_hint must be non-negative"}
	}
	if params.SizeHint > capBytes {
		rpcErr, _ := NewExtRPCError(ExtError{
			Code:               ErrCodeAttachmentTooLarge,
			Message:            fmt.Sprintf("blob size_hint %d exceeds max_size_bytes %d", params.SizeHint, capBytes),
			MaxAttachmentBytes: capBytes,
		})
		return BlobPrepareResult{}, rpcErr
	}

	token, err := randomHexID("stg_")
	if err != nil {
		return BlobPrepareResult{}, err
	}
	if err := os.MkdirAll(s.stagingDir, 0o700); err != nil {
		return BlobPrepareResult{}, err
	}
	stagePath := filepath.Join(s.stagingDir, token+".part")
	f, err := os.OpenFile(stagePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return BlobPrepareResult{}, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(stagePath)
		return BlobPrepareResult{}, err
	}

	now := s.now()
	exp := now.Add(s.stagingTTL)
	slot := &stagedBlobSlot{
		token:        token,
		pluginID:     pluginID,
		extRef:       params.ExtRef,
		mime:         strings.TrimSpace(params.Mime),
		filename:     params.Filename,
		purpose:      params.Purpose,
		maxSizeBytes: capBytes,
		path:         stagePath,
		createdAt:    now,
		expiresAt:    exp,
	}

	s.mu.Lock()
	s.slots[token] = slot
	s.mu.Unlock()

	return BlobPrepareResult{
		BlobToken:    token,
		Path:         stagePath,
		MaxSizeBytes: capBytes,
		ExpiresAtMs:  exp.UTC().UnixMilli(),
	}, nil
}

// Commit verifies the staged file's size and sha256 digest, atomically renames
// it to <ext-blobs>/<plugin_id>/<blob_id>, and persists metadata (including
// original filename) in SQLite.
func (s *BlobStore) Commit(ctx context.Context, pluginID string, params BlobCommitParams) (BlobCommitResult, error) {
	if err := ValidatePluginID(pluginID); err != nil {
		return BlobCommitResult{}, &RPCError{Code: JSONRPCInvalidParams, Message: err.Error()}
	}
	if !blobTokenRe.MatchString(params.BlobToken) {
		return BlobCommitResult{}, &RPCError{Code: JSONRPCInvalidParams, Message: "invalid blob_token"}
	}
	wantSHA := strings.ToLower(strings.TrimSpace(params.SHA256))
	if !sha256HexRe.MatchString(wantSHA) {
		return BlobCommitResult{}, &RPCError{Code: JSONRPCInvalidParams, Message: "sha256 must be 64 lowercase hex characters"}
	}

	s.mu.Lock()
	slot, ok := s.slots[params.BlobToken]
	if !ok || slot.pluginID != pluginID {
		s.mu.Unlock()
		return BlobCommitResult{}, &RPCError{Code: JSONRPCInvalidParams, Message: "unknown blob_token"}
	}
	delete(s.slots, params.BlobToken)
	s.mu.Unlock()

	cleanup := func() {
		_ = os.Remove(slot.path)
	}

	if !s.now().Before(slot.expiresAt) {
		cleanup()
		return BlobCommitResult{}, &RPCError{Code: JSONRPCInvalidParams, Message: ErrBlobExpired.Error()}
	}

	info, err := os.Lstat(slot.path)
	if err != nil {
		cleanup()
		return BlobCommitResult{}, &RPCError{Code: JSONRPCInvalidParams, Message: "staged blob file missing"}
	}
	if !info.Mode().IsRegular() {
		cleanup()
		return BlobCommitResult{}, &RPCError{Code: JSONRPCInvalidParams, Message: "staged blob is not a regular file"}
	}
	actualSize := info.Size()
	if actualSize > slot.maxSizeBytes {
		cleanup()
		rpcErr, _ := NewExtRPCError(ExtError{
			Code:               ErrCodeAttachmentTooLarge,
			Message:            fmt.Sprintf("staged blob size %d exceeds max_size_bytes %d", actualSize, slot.maxSizeBytes),
			MaxAttachmentBytes: slot.maxSizeBytes,
		})
		return BlobCommitResult{}, rpcErr
	}
	if params.SizeBytes >= 0 && actualSize != params.SizeBytes {
		cleanup()
		return BlobCommitResult{}, &RPCError{Code: JSONRPCInvalidParams, Message: fmt.Sprintf("staged blob size %d does not match declared size_bytes %d", actualSize, params.SizeBytes)}
	}

	actualSHA, hashedSize, err := hashFileBounded(slot.path, slot.maxSizeBytes)
	if err != nil {
		cleanup()
		if errors.Is(err, ErrBlobTooLarge) {
			rpcErr, _ := NewExtRPCError(ExtError{
				Code:               ErrCodeAttachmentTooLarge,
				Message:            err.Error(),
				MaxAttachmentBytes: slot.maxSizeBytes,
			})
			return BlobCommitResult{}, rpcErr
		}
		return BlobCommitResult{}, err
	}
	if hashedSize != actualSize || actualSHA != wantSHA {
		cleanup()
		return BlobCommitResult{}, &RPCError{Code: JSONRPCInvalidParams, Message: ErrBlobHashMismatch.Error()}
	}

	blobID, err := randomHexID("blob_")
	if err != nil {
		cleanup()
		return BlobCommitResult{}, err
	}
	pluginDir := filepath.Join(s.root, pluginID)
	if err := os.MkdirAll(pluginDir, 0o700); err != nil {
		cleanup()
		return BlobCommitResult{}, err
	}
	finalPath := filepath.Join(pluginDir, blobID)
	if err := os.Rename(slot.path, finalPath); err != nil {
		cleanup()
		return BlobCommitResult{}, fmt.Errorf("commit blob rename: %w", err)
	}

	meta := BlobMeta{
		BlobID:    blobID,
		PluginID:  pluginID,
		ExtRef:    slot.extRef,
		Mime:      slot.mime,
		Filename:  slot.filename,
		Purpose:   slot.purpose,
		SHA256:    actualSHA,
		SizeBytes: hashedSize,
		CreatedAt: s.now().UTC().UnixMilli(),
	}
	if err := s.storeMeta(ctx, meta); err != nil {
		_ = os.Remove(finalPath)
		return BlobCommitResult{}, err
	}
	return BlobCommitResult{BlobID: blobID}, nil
}

// Abort discards a staged blob early and removes its .part file.
func (s *BlobStore) Abort(pluginID string, params BlobAbortParams) error {
	if err := ValidatePluginID(pluginID); err != nil {
		return &RPCError{Code: JSONRPCInvalidParams, Message: err.Error()}
	}
	if !blobTokenRe.MatchString(params.BlobToken) {
		return &RPCError{Code: JSONRPCInvalidParams, Message: "invalid blob_token"}
	}
	s.mu.Lock()
	slot, ok := s.slots[params.BlobToken]
	if ok && slot.pluginID == pluginID {
		delete(s.slots, params.BlobToken)
	} else {
		slot = nil
	}
	s.mu.Unlock()

	if slot != nil {
		_ = os.Remove(slot.path)
	}
	return nil
}

// StageDirect writes raw host-owned bytes (for example a binary webhook body)
// in one write + atomic rename to <ext-blobs>/<plugin_id>/<blob_id>.
func (s *BlobStore) StageDirect(ctx context.Context, pluginID, extRef, mime, filename, purpose string, data []byte) (BlobMeta, error) {
	if err := ValidatePluginID(pluginID); err != nil {
		return BlobMeta{}, err
	}
	if int64(len(data)) > s.maxSizeBytes {
		return BlobMeta{}, ErrBlobTooLarge
	}
	if strings.TrimSpace(mime) == "" {
		mime = "application/octet-stream"
	}
	token, err := randomHexID("stg_")
	if err != nil {
		return BlobMeta{}, err
	}
	if err := os.MkdirAll(s.stagingDir, 0o700); err != nil {
		return BlobMeta{}, err
	}
	stagePath := filepath.Join(s.stagingDir, token+".part")
	if err := os.WriteFile(stagePath, data, 0o600); err != nil {
		return BlobMeta{}, err
	}
	sum := sha256.Sum256(data)
	shaHex := hex.EncodeToString(sum[:])

	blobID, err := randomHexID("blob_")
	if err != nil {
		_ = os.Remove(stagePath)
		return BlobMeta{}, err
	}
	pluginDir := filepath.Join(s.root, pluginID)
	if err := os.MkdirAll(pluginDir, 0o700); err != nil {
		_ = os.Remove(stagePath)
		return BlobMeta{}, err
	}
	finalPath := filepath.Join(pluginDir, blobID)
	if err := os.Rename(stagePath, finalPath); err != nil {
		_ = os.Remove(stagePath)
		return BlobMeta{}, err
	}
	meta := BlobMeta{
		BlobID:    blobID,
		PluginID:  pluginID,
		ExtRef:    extRef,
		Mime:      strings.TrimSpace(mime),
		Filename:  filename,
		Purpose:   purpose,
		SHA256:    shaHex,
		SizeBytes: int64(len(data)),
		CreatedAt: s.now().UTC().UnixMilli(),
	}
	if err := s.storeMeta(ctx, meta); err != nil {
		_ = os.Remove(finalPath)
		return BlobMeta{}, err
	}
	return meta, nil
}

// OpenBlob validates pluginID and blobID, checks ownership metadata, and
// returns the blob metadata and its opaque committed file path.
func (s *BlobStore) OpenBlob(ctx context.Context, pluginID, blobID string) (BlobMeta, string, error) {
	if err := ValidatePluginID(pluginID); err != nil {
		return BlobMeta{}, "", err
	}
	if err := ValidateBlobID(blobID); err != nil {
		return BlobMeta{}, "", err
	}
	meta, ok, err := s.loadMeta(ctx, pluginID, blobID)
	if err != nil {
		return BlobMeta{}, "", err
	}
	if !ok {
		return BlobMeta{}, "", ErrBlobNotFound
	}
	path := filepath.Join(s.root, pluginID, blobID)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return BlobMeta{}, "", ErrBlobNotFound
	}
	return meta, path, nil
}

// LookupByExtRef resolves the newest plugin-owned cached full-payload blob
// (purpose 'full' or the empty legacy default; thumbnails and other
// purposes never shadow the full payload) for an adapter ext_ref to its
// metadata and committed file path. Ownership is scoped to pluginID:
// another plugin's blob under the same ref is never returned. A hash alone
// is not accepted here; callers must resolve the ref through committed blob
// metadata (OpenBlob) and verify the bytes.
func (s *BlobStore) LookupByExtRef(ctx context.Context, pluginID, extRef string) (BlobMeta, string, error) {
	if err := ValidatePluginID(pluginID); err != nil {
		return BlobMeta{}, "", err
	}
	if strings.TrimSpace(extRef) == "" {
		return BlobMeta{}, "", ErrBlobNotFound
	}
	var meta BlobMeta
	var ok bool
	var err error
	if s.cache != nil {
		meta, ok, err = s.cache.GetBlobMetaByExtRef(ctx, pluginID, extRef)
		if err != nil {
			return BlobMeta{}, "", err
		}
	} else {
		s.mu.Lock()
		for _, candidate := range s.memIdx {
			if candidate.PluginID == pluginID && candidate.ExtRef == extRef && (candidate.Purpose == "" || candidate.Purpose == BlobPurposeFull) && (!ok || candidate.CreatedAt > meta.CreatedAt || (candidate.CreatedAt == meta.CreatedAt && candidate.BlobID > meta.BlobID)) {
				meta, ok = candidate, true
			}
		}
		s.mu.Unlock()
	}
	if !ok {
		return BlobMeta{}, "", ErrBlobNotFound
	}
	return s.OpenBlob(ctx, pluginID, meta.BlobID)
}

// DeleteBlob removes a single committed blob file and its metadata entry.
// Missing files or metadata rows are treated as already deleted.
func (s *BlobStore) DeleteBlob(ctx context.Context, pluginID, blobID string) error {
	if err := ValidatePluginID(pluginID); err != nil {
		return err
	}
	if err := ValidateBlobID(blobID); err != nil {
		return err
	}
	path := filepath.Join(s.root, pluginID, blobID)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	if s.cache != nil {
		if err := s.cache.DeleteBlobMeta(ctx, pluginID, blobID); err != nil && !errors.Is(err, ErrCacheClosed) {
			return err
		}
		return nil
	}
	s.mu.Lock()
	if m, ok := s.memIdx[blobID]; ok && m.PluginID == pluginID {
		delete(s.memIdx, blobID)
	}
	s.mu.Unlock()
	return nil
}

// SweepExpired removes expired staging slots from memory and deletes any
// abandoned staging files in .staging/ older than StagingTTL.
func (s *BlobStore) SweepExpired() int {
	now := s.now()
	var removePaths []string
	livePaths := map[string]struct{}{}

	s.mu.Lock()
	for tok, slot := range s.slots {
		if !now.Before(slot.expiresAt) {
			delete(s.slots, tok)
			removePaths = append(removePaths, slot.path)
		} else {
			livePaths[slot.path] = struct{}{}
		}
	}
	s.mu.Unlock()

	removed := 0
	for _, p := range removePaths {
		if os.Remove(p) == nil {
			removed++
		}
	}

	entries, err := os.ReadDir(s.stagingDir)
	if err != nil {
		return removed
	}
	cutoff := now.Add(-s.stagingTTL)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		p := filepath.Join(s.stagingDir, entry.Name())
		if _, active := livePaths[p]; active {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if !info.ModTime().After(cutoff) {
			if os.Remove(p) == nil {
				removed++
			}
		}
	}
	return removed
}

// RemovePlugin removes all committed blobs and pending staging slots for pluginID.
func (s *BlobStore) RemovePlugin(pluginID string) error {
	if err := ValidatePluginID(pluginID); err != nil {
		return err
	}
	var stagePaths []string
	s.mu.Lock()
	for tok, slot := range s.slots {
		if slot.pluginID == pluginID {
			delete(s.slots, tok)
			stagePaths = append(stagePaths, slot.path)
		}
	}
	for id, meta := range s.memIdx {
		if meta.PluginID == pluginID {
			delete(s.memIdx, id)
		}
	}
	s.mu.Unlock()

	for _, p := range stagePaths {
		_ = os.Remove(p)
	}
	return os.RemoveAll(filepath.Join(s.root, pluginID))
}

func (s *BlobStore) storeMeta(ctx context.Context, meta BlobMeta) error {
	if s.cache != nil {
		return s.cache.RecordBlobMeta(ctx, meta)
	}
	s.mu.Lock()
	s.memIdx[meta.BlobID] = meta
	s.mu.Unlock()
	return nil
}

func (s *BlobStore) loadMeta(ctx context.Context, pluginID, blobID string) (BlobMeta, bool, error) {
	if s.cache != nil {
		return s.cache.GetBlobMeta(ctx, pluginID, blobID)
	}
	s.mu.Lock()
	m, ok := s.memIdx[blobID]
	s.mu.Unlock()
	if !ok || m.PluginID != pluginID {
		return BlobMeta{}, false, nil
	}
	return m, true, nil
}

func randomHexID(prefix string) (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(raw[:]), nil
}

func hashFileBounded(path string, maxBytes int64) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, maxBytes+1))
	if err != nil {
		return "", 0, err
	}
	if n > maxBytes {
		return "", n, ErrBlobTooLarge
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}
