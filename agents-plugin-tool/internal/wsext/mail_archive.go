package wsext

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// Mail archive staging transfer (decisions 5488/5494): a capability-gated,
// metadata-only RPC pair over a private staging file. Adapters that negotiate
// mail + mail_archive_stream write decoded regular payload bytes to the
// staging path incrementally (no size cap, no bytes in JSON-RPC frames), then
// commit. Commit streams the file once into the mail archive store, which
// computes the authoritative SHA-256/size in the same pass and validates any
// begin/commit expectations before publishing. Tokens bind plugin runner +
// instance + workspace + exactly one message/draft owner; a SHA-256 alone
// never grants anything (commit requires the scoped token, and later reads
// resolve ownership through the stored reference).

// MailArchiveStagingDirName is the default staging directory under the daemon
// state directory when SupervisorOptions.MailArchiveStagingDir is empty.
const MailArchiveStagingDirName = "mail-archive-staging"

// DefaultMailArchiveStagingTTL bounds how long an uncommitted upload survives.
// Committed, aborted, failed and expired uploads are removed immediately;
// anything left by a crash is swept at supervisor startup.
const DefaultMailArchiveStagingTTL = 24 * time.Hour

var (
	mailArchiveTokenRe = regexp.MustCompile(`^mstg_[a-f0-9]{32}$`)
	mailStagingNameRe  = regexp.MustCompile(`^mstg_[a-f0-9]{32}\.part$`)
	mailSHA256Re       = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// ErrMailArchivePending reports a sync cursor or history fetch that cannot
// succeed yet because mail ingestion for this plugin has pending/failed
// records. Replay the failed cache/upsert batch (same records) to clear it.
var ErrMailArchivePending = errors.New("mail archive ingestion pending")

// MailArchiveBlobPrepareParams is the Ext -> Host mail/archive_blob_prepare
// request payload. ExpectedSizeBytes/ExpectedSHA256 are optional (unknown
// length/hash is allowed, decision 5494); when supplied at prepare time they
// are preserved and still enforced at commit even if commit supplies its own.
type MailArchiveBlobPrepareParams struct {
	PluginID          string `json:"plugin_id,omitempty"`
	WorkspaceExtID    string `json:"workspace_ext_id"`
	ExtMsgID          string `json:"ext_msg_id,omitempty"`
	DraftID           string `json:"draft_id,omitempty"`
	MIME              string `json:"mime"`
	Filename          string `json:"filename,omitempty"`
	ExpectedSizeBytes *int64 `json:"expected_size_bytes,omitempty"`
	ExpectedSHA256    string `json:"expected_sha256,omitempty"`
}

// MailArchiveBlobPrepareResult is the Host -> Ext prepare response. Path is a
// private staging file the adapter appends decoded payload bytes to; it never
// contains the filename or any client-supplied path segment.
type MailArchiveBlobPrepareResult struct {
	BlobToken      string `json:"blob_token"`
	Path           string `json:"path"`
	ExpiresAtMs    int64  `json:"expires_at_ms"`
	ChunkSizeBytes int    `json:"chunk_size_bytes"`
}

// MailArchiveBlobCommitParams is the Ext -> Host mail/archive_blob_commit
// request payload. Scope fields are optional echoes: when present they must
// equal the scope bound at prepare time (they can never widen or move it).
type MailArchiveBlobCommitParams struct {
	BlobToken         string `json:"blob_token"`
	PluginID          string `json:"plugin_id,omitempty"`
	WorkspaceExtID    string `json:"workspace_ext_id,omitempty"`
	ExtMsgID          string `json:"ext_msg_id,omitempty"`
	DraftID           string `json:"draft_id,omitempty"`
	ExpectedSizeBytes *int64 `json:"expected_size_bytes,omitempty"`
	ExpectedSHA256    string `json:"expected_sha256,omitempty"`
}

// MailArchiveBlobCommitResult is the Host -> Ext commit response, carrying the
// authoritative values computed from the streamed bytes.
type MailArchiveBlobCommitResult struct {
	SHA256    string `json:"sha256"`
	SizeBytes int64  `json:"size_bytes"`
	MIME      string `json:"mime"`
}

// MailArchiveBlobAbortParams is the Ext -> Host mail/archive_blob_abort
// request payload.
type MailArchiveBlobAbortParams struct {
	BlobToken string `json:"blob_token"`
}

type mailArchiveSlot struct {
	token        string
	runner       *pluginRunner
	pluginID     string
	instanceID   string
	owner        wsmailarchive.Owner
	mime         string
	filename     string
	expectedSize *int64
	expectedSHA  string
	path         string
	expiresAt    time.Time
}

// mailArchiveStaging owns scoped mail upload tokens and their staging files.
type mailArchiveStaging struct {
	store *wsmailarchive.Store
	dir   string
	ttl   time.Duration
	now   func() time.Time

	mu    sync.Mutex
	slots map[string]*mailArchiveSlot
}

func newMailArchiveStaging(store *wsmailarchive.Store, dir string, now func() time.Time) (*mailArchiveStaging, error) {
	if store == nil {
		return nil, errors.New("wsext mail archive: nil store")
	}
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("wsext mail archive: empty staging directory")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := ensurePrivateStagingDir(abs); err != nil {
		return nil, err
	}
	if now == nil {
		now = time.Now
	}
	s := &mailArchiveStaging{store: store, dir: abs, ttl: DefaultMailArchiveStagingTTL, now: now, slots: map[string]*mailArchiveSlot{}}
	// Restart cleanup: slots are memory-only, so every file from a previous
	// process is stale by definition. Sweep without following symlinks.
	s.sweepStaleFiles()
	return s, nil
}

func ensurePrivateStagingDir(dir string) error {
	if info, err := os.Lstat(dir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("wsext mail archive: staging path %s is not a directory", dir)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("wsext mail archive: staging dir: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("wsext mail archive: mkdir staging: %w", err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("wsext mail archive: staging dir: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("wsext mail archive: staging path %s is not a directory", dir)
	}
	return nil
}

func (s *mailArchiveStaging) sweepStaleFiles() {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !mailStagingNameRe.MatchString(e.Name()) {
			continue
		}
		p := filepath.Join(s.dir, e.Name())
		info, err := os.Lstat(p)
		if err != nil || info.IsDir() {
			continue
		}
		// os.Remove on a symlink removes the link, never its target.
		_ = os.Remove(p)
	}
}

func (s *mailArchiveStaging) sweepExpired(now time.Time) {
	s.mu.Lock()
	var stale []string
	for token, slot := range s.slots {
		if !now.Before(slot.expiresAt) {
			delete(s.slots, token)
			stale = append(stale, slot.path)
		}
	}
	s.mu.Unlock()
	for _, p := range stale {
		_ = os.Remove(p)
	}
}

// dropRunner discards every staging slot bound to runner (process stop).
func (s *mailArchiveStaging) dropRunner(r *pluginRunner) {
	s.mu.Lock()
	var paths []string
	for token, slot := range s.slots {
		if slot.runner == r {
			delete(s.slots, token)
			paths = append(paths, slot.path)
		}
	}
	s.mu.Unlock()
	for _, p := range paths {
		_ = os.Remove(p)
	}
}

func mailArchiveInvalid(message string) *RPCError {
	return &RPCError{Code: JSONRPCInvalidParams, Message: message}
}

func mailArchiveNotNegotiated(reason string) *RPCError {
	return &RPCError{Code: JSONRPCMethodNotFound, Message: "mail_archive_stream unavailable: " + reason}
}

func normalizeMailExpectedSHA(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s != "" && !mailSHA256Re.MatchString(s) {
		return "", mailArchiveInvalid("expected_sha256 must be 64 lowercase hex characters")
	}
	return s, nil
}

func (r *pluginRunner) hasCapability(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.capabilities {
		if c == name {
			return true
		}
	}
	return false
}

// mailArchiveNegotiated reports whether this runner may use the streaming
// mail methods: the adapter must advertise both mail and mail_archive_stream,
// and the host must have a mail archive store wired (when available).
func (r *pluginRunner) mailArchiveNegotiated() (*mailArchiveStaging, error) {
	if r.sup == nil || r.sup.mailArchive == nil {
		return nil, mailArchiveNotNegotiated("host has no mail archive store configured")
	}
	if !r.hasCapability(CapabilityMail) || !r.hasCapability(CapabilityMailArchiveStream) {
		return nil, mailArchiveNotNegotiated("adapter must advertise mail and mail_archive_stream")
	}
	return r.sup.mailArchive, nil
}

func (r *pluginRunner) instanceID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state.InstanceID
}

func mailOwnerFromScope(pluginID, workspace, extMsgID, draftID string) (wsmailarchive.Owner, error) {
	owner := wsmailarchive.Owner{PluginID: pluginID, WorkspaceExtID: workspace, ExtMsgID: extMsgID, DraftID: draftID}
	if !owner.Valid() {
		return wsmailarchive.Owner{}, mailArchiveInvalid("workspace_ext_id and exactly one of ext_msg_id or draft_id are required")
	}
	return owner, nil
}

func (s *mailArchiveStaging) prepare(r *pluginRunner, req MailArchiveBlobPrepareParams) (MailArchiveBlobPrepareResult, error) {
	if err := ValidatePluginID(r.pluginID); err != nil {
		return MailArchiveBlobPrepareResult{}, mailArchiveInvalid(err.Error())
	}
	if req.PluginID != "" && req.PluginID != r.pluginID {
		return MailArchiveBlobPrepareResult{}, mailArchiveInvalid("plugin_id does not match the calling plugin")
	}
	owner, err := mailOwnerFromScope(r.pluginID, req.WorkspaceExtID, req.ExtMsgID, req.DraftID)
	if err != nil {
		return MailArchiveBlobPrepareResult{}, err
	}
	mime := strings.TrimSpace(req.MIME)
	if mime == "" || len(mime) > 256 || !utf8.ValidString(mime) || strings.ContainsAny(mime, "\r\n") {
		return MailArchiveBlobPrepareResult{}, mailArchiveInvalid("mime is required")
	}
	if !utf8.ValidString(req.Filename) || len(req.Filename) > 1024 {
		return MailArchiveBlobPrepareResult{}, mailArchiveInvalid("invalid filename")
	}
	if req.ExpectedSizeBytes != nil && *req.ExpectedSizeBytes < 0 {
		return MailArchiveBlobPrepareResult{}, mailArchiveInvalid("expected_size_bytes must be non-negative")
	}
	expectedSHA, err := normalizeMailExpectedSHA(req.ExpectedSHA256)
	if err != nil {
		return MailArchiveBlobPrepareResult{}, err
	}
	if err := ensurePrivateStagingDir(s.dir); err != nil {
		return MailArchiveBlobPrepareResult{}, &RPCError{Code: JSONRPCInternalError, Message: err.Error()}
	}
	now := s.now()
	s.sweepExpired(now)

	token, err := randomHexID("mstg_")
	if err != nil {
		return MailArchiveBlobPrepareResult{}, err
	}
	stagePath := filepath.Join(s.dir, token+".part")
	f, err := os.OpenFile(stagePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return MailArchiveBlobPrepareResult{}, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(stagePath)
		return MailArchiveBlobPrepareResult{}, err
	}
	var expectedSize *int64
	if req.ExpectedSizeBytes != nil {
		v := *req.ExpectedSizeBytes
		expectedSize = &v
	}
	slot := &mailArchiveSlot{
		token: token, runner: r, pluginID: r.pluginID, instanceID: r.instanceID(),
		owner: owner, mime: mime, filename: req.Filename,
		expectedSize: expectedSize, expectedSHA: expectedSHA,
		path: stagePath, expiresAt: now.Add(s.ttl),
	}
	s.mu.Lock()
	s.slots[token] = slot
	s.mu.Unlock()
	return MailArchiveBlobPrepareResult{
		BlobToken:      token,
		Path:           stagePath,
		ExpiresAtMs:    slot.expiresAt.UTC().UnixMilli(),
		ChunkSizeBytes: wsmailarchive.ChunkSize,
	}, nil
}

// lookupSlot resolves a token for runner without consuming it. Wrong-runner or
// wrong-instance tokens are indistinguishable from unknown tokens, and the
// rightful owner's slot is left untouched.
func (s *mailArchiveStaging) lookupSlot(r *pluginRunner, token string) (*mailArchiveSlot, error) {
	if !mailArchiveTokenRe.MatchString(token) {
		return nil, mailArchiveInvalid("invalid blob_token")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	slot, ok := s.slots[token]
	if !ok || slot.runner != r || slot.pluginID != r.pluginID || slot.instanceID != r.instanceID() {
		return nil, mailArchiveInvalid("unknown blob_token")
	}
	return slot, nil
}

func (s *mailArchiveStaging) takeSlot(r *pluginRunner, token string) (*mailArchiveSlot, error) {
	slot, err := s.lookupSlot(r, token)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	delete(s.slots, token)
	s.mu.Unlock()
	return slot, nil
}

func (s *mailArchiveStaging) consumeSlot(slot *mailArchiveSlot) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.slots[slot.token]; !ok {
		return false
	}
	delete(s.slots, slot.token)
	return true
}

func (s *mailArchiveStaging) commit(ctx context.Context, r *pluginRunner, req MailArchiveBlobCommitParams) (MailArchiveBlobCommitResult, error) {
	if req.PluginID != "" && req.PluginID != r.pluginID {
		return MailArchiveBlobCommitResult{}, mailArchiveInvalid("plugin_id does not match the calling plugin")
	}
	slot, err := s.lookupSlot(r, req.BlobToken)
	if err != nil {
		return MailArchiveBlobCommitResult{}, err
	}
	// Scope echoes can only confirm the bound scope, never move it. A
	// mismatch rejects before the slot is consumed or the file touched.
	if (req.WorkspaceExtID != "" && req.WorkspaceExtID != slot.owner.WorkspaceExtID) ||
		(req.ExtMsgID != "" && req.ExtMsgID != slot.owner.ExtMsgID) ||
		(req.DraftID != "" && req.DraftID != slot.owner.DraftID) {
		return MailArchiveBlobCommitResult{}, mailArchiveInvalid("commit scope does not match the scope bound at prepare time")
	}
	commitSHA, err := normalizeMailExpectedSHA(req.ExpectedSHA256)
	if err != nil {
		return MailArchiveBlobCommitResult{}, err
	}
	if req.ExpectedSizeBytes != nil && *req.ExpectedSizeBytes < 0 {
		return MailArchiveBlobCommitResult{}, mailArchiveInvalid("expected_size_bytes must be non-negative")
	}

	// Merge expectations: prepare-time expectations are preserved and win;
	// commit-time values only fill gaps. A conflict in either field rejects.
	effSize := slot.expectedSize
	if effSize == nil {
		effSize = req.ExpectedSizeBytes
	} else if req.ExpectedSizeBytes != nil && *req.ExpectedSizeBytes != *effSize {
		s.discard(slot)
		return MailArchiveBlobCommitResult{}, mailArchiveInvalid("expected_size_bytes in commit conflicts with prepare-time expectation")
	}
	effSHA := slot.expectedSHA
	if effSHA == "" {
		effSHA = commitSHA
	} else if commitSHA != "" && commitSHA != effSHA {
		s.discard(slot)
		return MailArchiveBlobCommitResult{}, mailArchiveInvalid("expected_sha256 in commit conflicts with prepare-time expectation")
	}

	// Identity is settled: the slot is consumed exactly once from here, and
	// every failure path removes the staging file (retry requires a fresh
	// prepare, matching the single-pass stream contract).
	if !s.forceConsumeSlot(slot) {
		return MailArchiveBlobCommitResult{}, mailArchiveInvalid("unknown blob_token")
	}
	cleanup := func() { _ = os.Remove(slot.path) }

	if !s.now().Before(slot.expiresAt) {
		cleanup()
		return MailArchiveBlobCommitResult{}, mailArchiveInvalid("mail archive staging slot expired")
	}
	info, err := os.Lstat(slot.path)
	if err != nil {
		cleanup()
		return MailArchiveBlobCommitResult{}, mailArchiveInvalid("staged file missing")
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		// Symlink substitution (or a non-regular replacement) is never
		// followed: Remove deletes the link itself, not its target.
		cleanup()
		return MailArchiveBlobCommitResult{}, mailArchiveInvalid("staged file is not a regular file")
	}
	f, err := openStagingReadOnly(slot.path)
	if err != nil {
		cleanup()
		return MailArchiveBlobCommitResult{}, &RPCError{Code: JSONRPCInternalError, Message: err.Error()}
	}
	if opened, statErr := f.Stat(); statErr != nil || !opened.Mode().IsRegular() {
		_ = f.Close()
		cleanup()
		return MailArchiveBlobCommitResult{}, mailArchiveInvalid("staged file is not a regular file")
	}
	blob, putErr := s.store.PutBlob(ctx, slot.owner, f, slot.mime, effSize, effSHA)
	_ = f.Close()
	cleanup()
	if putErr != nil {
		return MailArchiveBlobCommitResult{}, mailCommitRPCError(putErr)
	}
	return MailArchiveBlobCommitResult{SHA256: blob.SHA256, SizeBytes: blob.SizeBytes, MIME: blob.MIME}, nil
}

func (s *mailArchiveStaging) forceConsumeSlot(slot *mailArchiveSlot) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.slots[slot.token]; !ok {
		return false
	}
	delete(s.slots, slot.token)
	return true
}

func (s *mailArchiveStaging) discard(slot *mailArchiveSlot) {
	if s.consumeSlot(slot) {
		_ = os.Remove(slot.path)
	}
}

func mailCommitRPCError(err error) error {
	for _, target := range []error{wsmailarchive.ErrBlobSizeMismatch, wsmailarchive.ErrBlobHashMismatch, wsmailarchive.ErrInvalidBlobExpectation, wsmailarchive.ErrInvalidOwner, wsmailarchive.ErrDraftNotFound} {
		if errors.Is(err, target) {
			return mailArchiveInvalid(err.Error())
		}
	}
	return &RPCError{Code: JSONRPCInternalError, Message: err.Error()}
}

func (s *mailArchiveStaging) abort(r *pluginRunner, req MailArchiveBlobAbortParams) error {
	slot, err := s.takeSlot(r, req.BlobToken)
	if err != nil {
		return err
	}
	_ = os.Remove(slot.path)
	return nil
}

// --- Mail ingestion cursor fence -------------------------------------------
//
// Ext -> Host requests are dispatched concurrently (Transport allows 32), so
// ordering between cache/upsert, sync/cursor_save and history/fetch is never
// assumed. While a mail-capable plugin has an upsert in flight, cursor saves
// and history fetches wait for quiescence; when a mail batch fails its
// post-commit archive hook or returns rejected records, the affected record
// keys stay pending and both operations refuse success until a replayed
// upsert applies them. Non-mail plugins are never tracked.

type mailPendingEntry struct {
	cause   string
	recType string
	key     map[string]any
}

// maxMailPendingRecords bounds per-runner pending-ingest tracking. Repeated
// failures of the same records cannot grow the map (keyed by record), so
// only distinct failed records count; past the bound the fence stays
// engaged via mailPendingOverflow (fail closed) instead of tracking more.
const maxMailPendingRecords = 4096

func (r *pluginRunner) mailStateLocked() {
	if r.mailChanged == nil {
		r.mailChanged = make(chan struct{})
	}
	if r.mailPending == nil {
		r.mailPending = map[string]mailPendingEntry{}
	}
}

func (r *pluginRunner) mailBroadcastLocked() {
	r.mailStateLocked()
	close(r.mailChanged)
	r.mailChanged = make(chan struct{})
}

func (r *pluginRunner) mailPendingCount() int {
	r.mailMu.Lock()
	defer r.mailMu.Unlock()
	return len(r.mailPending)
}

// mailTracked reports whether this runner's upserts feed the fence.
func (r *pluginRunner) mailTracked() bool {
	r.mailMu.Lock()
	overflow := r.mailPendingOverflow != ""
	r.mailMu.Unlock()
	return r.hasCapability(CapabilityMail) || overflow || r.mailPendingCount() > 0
}

// liveTransport reports whether the runner currently has a transport whose
// read loop is still running (a fetch could reach the adapter now).
func (r *pluginRunner) liveTransport() bool {
	r.mu.Lock()
	tr := r.transport
	r.mu.Unlock()
	if tr == nil {
		return false
	}
	select {
	case <-tr.Done():
		return false
	default:
		return true
	}
}

func canonicalRecordKey(key map[string]any) string {
	fields := make([]string, 0, len(key))
	for f := range key {
		fields = append(fields, f)
	}
	sort.Strings(fields)
	var b strings.Builder
	for _, f := range fields {
		fmt.Fprintf(&b, "%s=%#v;", f, key[f])
	}
	return b.String()
}

func mailRecordID(recType string, key map[string]any) string {
	return recType + "\x00" + canonicalRecordKey(key)
}

func keySubset(pending, applied map[string]any) bool {
	for f, v := range pending {
		av, ok := applied[f]
		if !ok || fmt.Sprintf("%#v", av) != fmt.Sprintf("%#v", v) {
			return false
		}
	}
	return true
}

// mailIngestAdmission is one cache/upsert's fence registration. Registration
// (newMailAdmission) happens synchronously on the transport read loop via
// admitInboundRequest, before the handler goroutine spawns, so a later
// cursor_save/history frame always observes the in-flight upsert. Release
// owns the in-flight decrement and runs after finishMailIngest has recorded
// pending state, so the fence never observes a gap between settlement and
// pending. Release is idempotent: the transport defers it after the handler
// settles and the handler also defers it for direct (non-transport) calls;
// exactly one decrement happens.
type mailIngestAdmission struct {
	runner  *pluginRunner
	tracked bool
	once    sync.Once
}

type mailAdmissionContextKey struct{}

func (a *mailIngestAdmission) release() {
	if a == nil || !a.tracked {
		return
	}
	a.once.Do(func() {
		r := a.runner
		r.mailMu.Lock()
		defer r.mailMu.Unlock()
		r.mailStateLocked()
		if r.mailInFlight > 0 {
			r.mailInFlight--
		}
		r.mailBroadcastLocked()
	})
}

// newMailAdmission registers one upsert. Capability is probed before taking
// mailMu (it takes r.mu), so mailMu is taken exactly once here.
func (r *pluginRunner) newMailAdmission() *mailIngestAdmission {
	isMail := r.hasCapability(CapabilityMail)
	adm := &mailIngestAdmission{runner: r}
	r.mailMu.Lock()
	defer r.mailMu.Unlock()
	r.mailStateLocked()
	if !isMail && len(r.mailPending) == 0 && r.mailPendingOverflow == "" {
		return adm
	}
	adm.tracked = true
	r.mailInFlight++
	r.mailBroadcastLocked()
	return adm
}

// admitInboundRequest is the transport preRequest hook for this runner: it
// registers mail cache/upsert admissions on the read loop and carries the
// admission to the handler via ctx. Other methods pass through untouched.
func (r *pluginRunner) admitInboundRequest(ctx context.Context, method string, params json.RawMessage) (context.Context, func()) {
	if method != MethodCacheUpsert {
		return ctx, nil
	}
	adm := r.newMailAdmission()
	return context.WithValue(ctx, mailAdmissionContextKey{}, adm), adm.release
}

// mailAdmissionFor returns the transport-registered admission carried by ctx,
// or registers a fresh one for direct handleInboundRequest calls (whose
// caller owns release via the handler's defer).
func (r *pluginRunner) mailAdmissionFor(ctx context.Context) *mailIngestAdmission {
	if adm, ok := ctx.Value(mailAdmissionContextKey{}).(*mailIngestAdmission); ok && adm != nil && adm.runner == r {
		return adm
	}
	return r.newMailAdmission()
}

// clearMailPendingOverflow lifts the fail-closed overflow diagnostic. Called
// when a fresh adapter process starts: the cursor never advanced across the
// overflow, so the restarted adapter resyncs and replays; still-tracked
// pendings keep fencing until replayed.
func (r *pluginRunner) clearMailPendingOverflow() {
	r.mailMu.Lock()
	defer r.mailMu.Unlock()
	if r.mailPendingOverflow == "" {
		return
	}
	r.mailPendingOverflow = ""
	r.mailBroadcastLocked()
}

// finishMailIngest settles fence pending state for one completed
// cache/upsert. It deliberately does not decrement mailInFlight: the
// admission release (deferred by the handler/transport after this returns)
// owns that, so pendings recorded here are always visible before the gate
// opens. Whole-batch errors (including post-commit archive-hook failures
// such as oversized legacy attachments) pend every record in the batch;
// per-record rejections pend just those records; a clean apply clears
// pendings its records cover (exact key, or a superset when the failed
// record's key was itself incomplete and has since been corrected).
func (r *pluginRunner) finishMailIngest(tracked bool, req CacheUpsertParams, res CacheUpsertResult, err error) {
	if !tracked {
		return
	}
	r.mailMu.Lock()
	defer r.mailMu.Unlock()
	r.mailStateLocked()
	addedPending := map[string]bool{}
	addPending := func(recType string, key map[string]any, cause string) {
		cp := make(map[string]any, len(key))
		for k, v := range key {
			cp[k] = v
		}
		id := mailRecordID(recType, cp)
		addedPending[id] = true
		if _, exists := r.mailPending[id]; exists {
			r.mailPending[id] = mailPendingEntry{cause: cause, recType: recType, key: cp}
			return
		}
		if len(r.mailPending) >= maxMailPendingRecords {
			// Fail closed: stop tracking new distinct records but keep the
			// fence engaged with a restart/replay diagnostic (cleared when a
			// fresh adapter process starts and resyncs from the unadvanced
			// cursor).
			r.mailPendingOverflow = fmt.Sprintf("pending mail ingest tracking overflowed the %d-record bound; restart the adapter and replay the failed cache/upsert batch(es) before advancing the sync cursor", maxMailPendingRecords)
			return
		}
		r.mailPending[id] = mailPendingEntry{cause: cause, recType: recType, key: cp}
	}
	switch {
	case err != nil:
		if len(req.Records) > 0 {
			for _, rec := range req.Records {
				addPending(rec.Type, rec.Key, err.Error())
			}
		} else {
			key := map[string]any{"mode": req.Mode}
			for k, v := range req.Scope {
				key["scope."+k] = v
			}
			addPending("cache/upsert", key, err.Error())
		}
	default:
		rejected := map[int]bool{}
		for _, rej := range res.Rejected {
			if rej.Index < 0 || rej.Index >= len(req.Records) {
				continue
			}
			rejected[rej.Index] = true
			rec := req.Records[rej.Index]
			addPending(rec.Type, rec.Key, rej.Message)
		}
		// Index applied records once: exact-ID clearing is O(1) per pending
		// (the full-record replay case), and the subset scan below runs only
		// for pendings no applied record matches exactly (corrected
		// incomplete keys), against same-type records only.
		appliedExact := make(map[string]struct{}, len(req.Records))
		appliedByType := make(map[string][]map[string]any)
		for i, rec := range req.Records {
			if rejected[i] {
				continue
			}
			appliedExact[mailRecordID(rec.Type, rec.Key)] = struct{}{}
			appliedByType[rec.Type] = append(appliedByType[rec.Type], rec.Key)
		}
		for id, entry := range r.mailPending {
			// Entries added by this same batch (a rejected sibling whose
			// incomplete key is a subset of this record's key) must not
			// be cleared by it; only a later replay settles them.
			if addedPending[id] {
				continue
			}
			if _, ok := appliedExact[id]; ok {
				delete(r.mailPending, id)
				continue
			}
			for _, key := range appliedByType[entry.recType] {
				if keySubset(entry.key, key) {
					delete(r.mailPending, id)
					break
				}
			}
		}
		if res.Applied > 0 || len(req.Records) == 0 {
			// A clean record-less (snapshot) replay settles its sentinel.
			key := map[string]any{"mode": req.Mode}
			for k, v := range req.Scope {
				key["scope."+k] = v
			}
			delete(r.mailPending, mailRecordID("cache/upsert", key))
		}
	}
	r.mailBroadcastLocked()
}

// waitMailQuiescent blocks until no mail upsert is in flight for this runner.
func (r *pluginRunner) waitMailQuiescent(ctx context.Context) error {
	for {
		r.mailMu.Lock()
		r.mailStateLocked()
		if r.mailInFlight == 0 {
			r.mailMu.Unlock()
			return nil
		}
		ch := r.mailChanged
		r.mailMu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
		}
	}
}

func (r *pluginRunner) mailPendingMessage() string {
	r.mailMu.Lock()
	defer r.mailMu.Unlock()
	if len(r.mailPending) == 0 && r.mailPendingOverflow == "" {
		return ""
	}
	cause := r.mailPendingOverflow
	if len(r.mailPending) > 0 {
		ids := make([]string, 0, len(r.mailPending))
		for id := range r.mailPending {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		cause = r.mailPending[ids[0]].cause
		if r.mailPendingOverflow != "" {
			cause += "; " + r.mailPendingOverflow
		}
	}
	return fmt.Sprintf("%s: %d record(s) pending mail archive ingestion; replay the failed cache/upsert batch before advancing the sync cursor or fetching history (retryable): %s",
		ErrMailArchivePending.Error(), len(r.mailPending), cause)
}

func (r *pluginRunner) mailPendingError() error {
	if msg := r.mailPendingMessage(); msg != "" {
		return fmt.Errorf("%w: %s", ErrMailArchivePending, strings.TrimPrefix(msg, ErrMailArchivePending.Error()+": "))
	}
	return nil
}

func (r *pluginRunner) mailPendingRPCError() error {
	if msg := r.mailPendingMessage(); msg != "" {
		return &RPCError{Code: JSONRPCInternalError, Message: msg}
	}
	return nil
}

// fenceMailCursor enforces quiescence + no pending mail ingestion before a
// sync/cursor_save may succeed on this runner. Non-mail runners pass through.
func (r *pluginRunner) fenceMailCursor(ctx context.Context) error {
	if !r.mailTracked() {
		return nil
	}
	if err := r.waitMailQuiescent(ctx); err != nil {
		return &RPCError{Code: JSONRPCInternalError, Message: err.Error()}
	}
	return r.mailPendingRPCError()
}

// MailPendingIngest is a small supervisor-level accessor for dashboards and
// backfill runners: the number of mail records whose archive ingestion is
// still pending replay for pluginID.
func (s *Supervisor) MailPendingIngest(pluginID string) (int, error) {
	runner, err := s.runner(pluginID)
	if err != nil {
		return 0, err
	}
	return runner.mailPendingCount(), nil
}

// MailArchiveStagingDir returns the configured mail staging directory, or ""
// when no mail archive store is wired.
func (s *Supervisor) MailArchiveStagingDir() string {
	if s.mailArchive == nil {
		return ""
	}
	return s.mailArchive.dir
}
