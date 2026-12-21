package wsext

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmailarchive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const mailTestPlugin = "mail-ext"

func mailTestStore(t *testing.T) *wsmailarchive.Store {
	t.Helper()
	store, err := wsmailarchive.Open(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func mailTestSupervisor(t *testing.T, store *wsmailarchive.Store, stagingDir string, mutate func(*SupervisorOptions)) *Supervisor {
	t.Helper()
	opts := SupervisorOptions{
		StateStore:            NewStateStore(filepath.Join(t.TempDir(), StateFileName)),
		MailArchive:           store,
		MailArchiveStagingDir: stagingDir,
	}
	if mutate != nil {
		mutate(&opts)
	}
	sup, err := NewSupervisor(opts)
	if err != nil {
		t.Fatal(err)
	}
	return sup
}

func mailTestRunner(sup *Supervisor, pluginID string, caps ...string) *pluginRunner {
	r := newPluginRunner(sup, PluginSpec{ID: pluginID}, PluginState{InstanceID: "inst-" + pluginID, Enabled: true})
	r.capabilities = caps
	sup.plugins[pluginID] = r
	return r
}

func mailCall(t *testing.T, r *pluginRunner, method string, params any) (any, error) {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > MaxFrameBytes {
		t.Fatalf("%s params frame %d bytes exceeds %d", method, len(raw), MaxFrameBytes)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	return r.handleInboundRequest(ctx, method, raw)
}

func mailPrepareResult(t *testing.T, r *pluginRunner, params MailArchiveBlobPrepareParams) MailArchiveBlobPrepareResult {
	t.Helper()
	res, err := mailCall(t, r, MethodMailArchiveBlobPrepare, params)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	prep, ok := res.(MailArchiveBlobPrepareResult)
	if !ok {
		t.Fatalf("prepare result type %T", res)
	}
	raw, _ := json.Marshal(prep)
	if len(raw) > MaxFrameBytes {
		t.Fatalf("prepare result frame %d bytes exceeds limit", len(raw))
	}
	return prep
}

// writePatternStages writes n pattern bytes to path in bounded chunks and
// returns the SHA-256 hex of exactly what was written.
func writePatternStages(t *testing.T, path string, n int64) string {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	hash := sha256.New()
	buf := make([]byte, 256*1024)
	var pos int64
	for pos < n {
		chunk := int64(len(buf))
		if rem := n - pos; rem < chunk {
			chunk = rem
		}
		for i := int64(0); i < chunk; i++ {
			buf[i] = byte(((pos+i)*31 + 7) % 251)
		}
		if _, err := f.Write(buf[:chunk]); err != nil {
			t.Fatal(err)
		}
		hash.Write(buf[:chunk])
		pos += chunk
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func mailOwner(pluginID, workspace, msg string) wsmailarchive.Owner {
	return wsmailarchive.Owner{PluginID: pluginID, WorkspaceExtID: workspace, ExtMsgID: msg}
}

func TestMailArchiveBlobUnknownLengthOverLegacyCap(t *testing.T) {
	store := mailTestStore(t)
	sup := mailTestSupervisor(t, store, filepath.Join(t.TempDir(), "staging"), nil)
	r := mailTestRunner(sup, mailTestPlugin, CapabilityMail, CapabilityMailArchiveStream)

	const size = DefaultBlobMaxSizeBytes + 12345 // >25 MiB legacy cap
	prep := mailPrepareResult(t, r, MailArchiveBlobPrepareParams{
		WorkspaceExtID: "ws1", ExtMsgID: "msg-1", MIME: "application/pdf", Filename: "big.pdf",
		// No expected size/hash: unknown up front (5494).
	})
	wantSHA := writePatternStages(t, prep.Path, size)

	raw, _ := json.Marshal(MailArchiveBlobCommitParams{BlobToken: prep.BlobToken})
	if len(raw) > MaxFrameBytes {
		t.Fatalf("commit frame %d bytes exceeds limit", len(raw))
	}
	res, err := mailCall(t, r, MethodMailArchiveBlobCommit, MailArchiveBlobCommitParams{BlobToken: prep.BlobToken})
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	got := res.(MailArchiveBlobCommitResult)
	if got.SHA256 != wantSHA || got.SizeBytes != size || got.MIME != "application/pdf" {
		t.Fatalf("commit result = %+v, want sha=%s size=%d", got, wantSHA, size)
	}
	if _, err := os.Lstat(prep.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staging file remains after commit (lstat err=%v)", err)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	blob, found, err := store.LookupBlob(ctx, mailOwner(mailTestPlugin, "ws1", "msg-1"), wantSHA)
	if err != nil || !found || blob.SizeBytes != size {
		t.Fatalf("lookup = %+v found=%v err=%v", blob, found, err)
	}
	// Token is single-use.
	if _, err := mailCall(t, r, MethodMailArchiveBlobCommit, MailArchiveBlobCommitParams{BlobToken: prep.BlobToken}); err == nil {
		t.Fatal("second commit with consumed token succeeded")
	}
}

func TestMailArchiveBlobExpectationsAndRetry(t *testing.T) {
	store := mailTestStore(t)
	sup := mailTestSupervisor(t, store, filepath.Join(t.TempDir(), "staging"), nil)
	r := mailTestRunner(sup, mailTestPlugin, CapabilityMail, CapabilityMailArchiveStream)
	payload := []byte("declared payload bytes for expectations")
	sum := sha256.Sum256(payload)
	goodSHA := hex.EncodeToString(sum[:])
	owner := mailOwner(mailTestPlugin, "ws1", "msg-2")
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()

	assertUnpublished := func(sha string) {
		t.Helper()
		if _, found, err := store.LookupBlob(ctx, owner, sha); err != nil || found {
			t.Fatalf("blob %s published on failure (found=%v err=%v)", sha, found, err)
		}
	}
	writePayload := func(path string, data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Begin expectations preserved: a conflicting commit expectation rejects
	// even though the staged bytes match the begin expectation.
	size := int64(len(payload))
	prep := mailPrepareResult(t, r, MailArchiveBlobPrepareParams{
		WorkspaceExtID: "ws1", ExtMsgID: "msg-2", MIME: "text/plain",
		ExpectedSizeBytes: &size, ExpectedSHA256: goodSHA,
	})
	writePayload(prep.Path, payload)
	badSHA := strings.Repeat("0", 64)
	if _, err := mailCall(t, r, MethodMailArchiveBlobCommit, MailArchiveBlobCommitParams{BlobToken: prep.BlobToken, ExpectedSHA256: badSHA}); err == nil {
		t.Fatal("commit with conflicting sha expectation succeeded")
	}
	assertUnpublished(goodSHA)
	if _, err := os.Lstat(prep.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("staging file remains after conflicting commit")
	}
	// Retry: fresh prepare, same expectations, commit echoes them.
	prep = mailPrepareResult(t, r, MailArchiveBlobPrepareParams{
		WorkspaceExtID: "ws1", ExtMsgID: "msg-2", MIME: "text/plain",
		ExpectedSizeBytes: &size, ExpectedSHA256: goodSHA,
	})
	writePayload(prep.Path, payload)
	res, err := mailCall(t, r, MethodMailArchiveBlobCommit, MailArchiveBlobCommitParams{
		BlobToken: prep.BlobToken, ExpectedSizeBytes: &size, ExpectedSHA256: goodSHA,
	})
	if err != nil {
		t.Fatalf("retry commit: %v", err)
	}
	if got := res.(MailArchiveBlobCommitResult); got.SHA256 != goodSHA || got.SizeBytes != size {
		t.Fatalf("retry result = %+v", got)
	}

	// Partial write against a begin size expectation: reject + cleanup.
	partial := payload[:len(payload)/2]
	prep = mailPrepareResult(t, r, MailArchiveBlobPrepareParams{
		WorkspaceExtID: "ws1", ExtMsgID: "msg-3", MIME: "text/plain", ExpectedSizeBytes: &size,
	})
	writePayload(prep.Path, partial)
	if _, err := mailCall(t, r, MethodMailArchiveBlobCommit, MailArchiveBlobCommitParams{BlobToken: prep.BlobToken}); err == nil {
		t.Fatal("partial write commit succeeded")
	}
	if _, err := os.Lstat(prep.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("staging file remains after partial commit")
	}
	if _, found, err := store.LookupBlob(ctx, mailOwner(mailTestPlugin, "ws1", "msg-3"), goodSHA); err != nil || found {
		t.Fatalf("partial blob published (found=%v err=%v)", found, err)
	}

	// Commit-only expectation mismatch also rejects before publication.
	prep = mailPrepareResult(t, r, MailArchiveBlobPrepareParams{WorkspaceExtID: "ws1", ExtMsgID: "msg-4", MIME: "text/plain"})
	writePayload(prep.Path, payload)
	if _, err := mailCall(t, r, MethodMailArchiveBlobCommit, MailArchiveBlobCommitParams{BlobToken: prep.BlobToken, ExpectedSHA256: badSHA}); err == nil {
		t.Fatal("commit-only hash mismatch succeeded")
	}
	if _, found, err := store.LookupBlob(ctx, mailOwner(mailTestPlugin, "ws1", "msg-4"), goodSHA); err != nil || found {
		t.Fatalf("mismatched blob published (found=%v err=%v)", found, err)
	}
}

func TestMailArchiveBlobScopeBinding(t *testing.T) {
	store := mailTestStore(t)
	sup := mailTestSupervisor(t, store, filepath.Join(t.TempDir(), "staging"), nil)
	alice := mailTestRunner(sup, "mail-a", CapabilityMail, CapabilityMailArchiveStream)
	bob := mailTestRunner(sup, "mail-b", CapabilityMail, CapabilityMailArchiveStream)
	prep := mailPrepareResult(t, alice, MailArchiveBlobPrepareParams{WorkspaceExtID: "ws1", ExtMsgID: "msg-1", MIME: "text/plain"})
	if err := os.WriteFile(prep.Path, []byte("scoped"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Cross-runner token use rejects without consuming the slot or file.
	if _, err := mailCall(t, bob, MethodMailArchiveBlobCommit, MailArchiveBlobCommitParams{BlobToken: prep.BlobToken}); err == nil {
		t.Fatal("cross-runner commit succeeded")
	}
	// Scope echo mismatch rejects without consuming.
	if _, err := mailCall(t, alice, MethodMailArchiveBlobCommit, MailArchiveBlobCommitParams{BlobToken: prep.BlobToken, WorkspaceExtID: "other"}); err == nil {
		t.Fatal("scope-mismatched commit succeeded")
	}
	if _, err := mailCall(t, alice, MethodMailArchiveBlobCommit, MailArchiveBlobCommitParams{BlobToken: prep.BlobToken, ExtMsgID: "msg-9"}); err == nil {
		t.Fatal("owner-mismatched commit succeeded")
	}
	// Rightful owner can still commit.
	res, err := mailCall(t, alice, MethodMailArchiveBlobCommit, MailArchiveBlobCommitParams{BlobToken: prep.BlobToken, WorkspaceExtID: "ws1", ExtMsgID: "msg-1"})
	if err != nil {
		t.Fatalf("rightful commit after rejected attempts: %v", err)
	}
	if got := res.(MailArchiveBlobCommitResult); got.SizeBytes != 6 {
		t.Fatalf("result = %+v", got)
	}
	// Cross-token abort attempt by another runner must not delete the file.
	prep2 := mailPrepareResult(t, alice, MailArchiveBlobPrepareParams{WorkspaceExtID: "ws1", ExtMsgID: "msg-2", MIME: "text/plain"})
	if _, err := mailCall(t, bob, MethodMailArchiveBlobAbort, MailArchiveBlobAbortParams{BlobToken: prep2.BlobToken}); err == nil {
		t.Fatal("cross-runner abort succeeded")
	}
	if _, err := os.Lstat(prep2.Path); err != nil {
		t.Fatalf("cross-runner abort removed staging file: %v", err)
	}
	if _, err := mailCall(t, alice, MethodMailArchiveBlobAbort, MailArchiveBlobAbortParams{BlobToken: prep2.BlobToken}); err != nil {
		t.Fatalf("owner abort: %v", err)
	}
	if _, err := os.Lstat(prep2.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("staging file remains after abort")
	}

	// Owner shape: exactly one of ext_msg_id/draft_id.
	for i, p := range []MailArchiveBlobPrepareParams{
		{WorkspaceExtID: "ws1", MIME: "text/plain"},
		{WorkspaceExtID: "ws1", ExtMsgID: "m", DraftID: "d", MIME: "text/plain"},
		{ExtMsgID: "m", MIME: "text/plain"},
	} {
		raw, _ := json.Marshal(p)
		ctx, cancel := wstestutil.WaitContext(t)
		_, err := alice.handleInboundRequest(ctx, MethodMailArchiveBlobPrepare, raw)
		cancel()
		if err == nil {
			t.Fatalf("bad owner shape %d accepted", i)
		}
	}
	// Draft owner without an existing draft row in scope: commit rejects
	// (PutBlob draft-scope rule) and cleans up.
	prepD := mailPrepareResult(t, alice, MailArchiveBlobPrepareParams{WorkspaceExtID: "ws1", DraftID: "draft-x", MIME: "text/plain"})
	if err := os.WriteFile(prepD.Path, []byte("draft bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := mailCall(t, alice, MethodMailArchiveBlobCommit, MailArchiveBlobCommitParams{BlobToken: prepD.BlobToken}); err == nil {
		t.Fatal("commit for unknown draft succeeded")
	}
	if _, err := os.Lstat(prepD.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("draft-reject staging file remains")
	}
}

func TestMailArchiveNegotiationDirections(t *testing.T) {
	store := mailTestStore(t)
	stagingDir := filepath.Join(t.TempDir(), "staging")
	sup := mailTestSupervisor(t, store, stagingDir, nil)

	// Legacy adapter (mail only) on a new host: streaming refused, legacy
	// capped blob/prepare stays available and rejects oversize explicitly.
	legacy := mailTestRunner(sup, "mail-legacy", CapabilityMail)
	if _, err := mailCall(t, legacy, MethodMailArchiveBlobPrepare, MailArchiveBlobPrepareParams{WorkspaceExtID: "ws", ExtMsgID: "m", MIME: "text/plain"}); err == nil {
		t.Fatal("streaming prepare accepted from mail-only adapter")
	} else {
		var rpcErr *RPCError
		if !errors.As(err, &rpcErr) || rpcErr.Code != JSONRPCMethodNotFound {
			t.Fatalf("legacy prepare err = %v, want -32601", err)
		}
	}
	blobs, err := NewBlobStore(t.TempDir(), BlobStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer blobs.Close()
	sup.opts.Blobs = blobs
	_, err = mailCall(t, legacy, MethodBlobPrepare, BlobPrepareParams{
		ExtRef: "att-1", Mime: "application/pdf", SizeHint: DefaultBlobMaxSizeBytes + 1, Purpose: BlobPurposeFull,
	})
	if err == nil {
		t.Fatal("oversize legacy prepare succeeded")
	}
	if ext, ok := ParseExtError(err); !ok || ext.Code != ErrCodeAttachmentTooLarge {
		t.Fatalf("oversize legacy err = %v (ext=%+v ok=%v), want ATTACHMENT_TOO_LARGE upgrade signal", err, ext, ok)
	}

	// New adapter on a host without a mail store: refused like an old host.
	oldSup := mailTestSupervisor(t, nil, "", nil)
	newAdapter := mailTestRunner(oldSup, "mail-new", CapabilityMail, CapabilityMailArchiveStream)
	if _, err := mailCall(t, newAdapter, MethodMailArchiveBlobPrepare, MailArchiveBlobPrepareParams{WorkspaceExtID: "ws", ExtMsgID: "m", MIME: "text/plain"}); err == nil {
		t.Fatal("streaming prepare accepted without host store")
	} else {
		var rpcErr *RPCError
		if !errors.As(err, &rpcErr) || rpcErr.Code != JSONRPCMethodNotFound {
			t.Fatalf("store-less prepare err = %v, want -32601", err)
		}
	}

	// Host capability in ext/initialize only when the store is wired.
	params, err := mailTestRunner(sup, "mail-init", CapabilityMail).buildInitializeParams(
		PluginSpec{ID: "mail-init"}, PluginState{InstanceID: "i1", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(params.HostCapabilities) != 1 || params.HostCapabilities[0] != CapabilityMailArchiveStream {
		t.Fatalf("host capabilities = %v, want [mail_archive_stream]", params.HostCapabilities)
	}
	paramsOld, err := newAdapter.buildInitializeParams(PluginSpec{ID: "mail-new"}, PluginState{InstanceID: "i2", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(paramsOld.HostCapabilities) != 0 {
		t.Fatalf("store-less host capabilities = %v, want none", paramsOld.HostCapabilities)
	}
}

func TestMailArchiveStagingSymlinkSubstitution(t *testing.T) {
	store := mailTestStore(t)
	sup := mailTestSupervisor(t, store, filepath.Join(t.TempDir(), "staging"), nil)
	r := mailTestRunner(sup, mailTestPlugin, CapabilityMail, CapabilityMailArchiveStream)
	prep := mailPrepareResult(t, r, MailArchiveBlobPrepareParams{WorkspaceExtID: "ws1", ExtMsgID: "msg-1", MIME: "text/plain"})
	victim := filepath.Join(t.TempDir(), "victim.txt")
	if err := os.WriteFile(victim, []byte("victim"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(prep.Path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, prep.Path); err != nil {
		t.Skipf("symlink unavailable on this platform: %v", err)
	}
	if _, err := mailCall(t, r, MethodMailArchiveBlobCommit, MailArchiveBlobCommitParams{BlobToken: prep.BlobToken}); err == nil {
		t.Fatal("commit followed symlinked staging file")
	}
	data, err := os.ReadFile(victim)
	if err != nil || string(data) != "victim" {
		t.Fatalf("victim altered: %q err=%v", data, err)
	}
	if _, err := os.Lstat(prep.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("symlink staging entry remains after refused commit")
	}

	// A symlinked staging *directory* is refused at supervisor construction.
	realDir := t.TempDir()
	linkDir := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Skipf("symlink unavailable on this platform: %v", err)
	}
	if _, err := NewSupervisor(SupervisorOptions{
		StateStore:            NewStateStore(filepath.Join(t.TempDir(), StateFileName)),
		MailArchive:           store,
		MailArchiveStagingDir: linkDir,
	}); err == nil {
		t.Fatal("supervisor accepted symlinked staging directory")
	}
}

func TestMailArchiveStagingRestartCleanup(t *testing.T) {
	store := mailTestStore(t)
	stagingDir := filepath.Join(t.TempDir(), "staging")
	sup1 := mailTestSupervisor(t, store, stagingDir, nil)
	r1 := mailTestRunner(sup1, mailTestPlugin, CapabilityMail, CapabilityMailArchiveStream)
	prep := mailPrepareResult(t, r1, MailArchiveBlobPrepareParams{WorkspaceExtID: "ws1", ExtMsgID: "m", MIME: "text/plain"})
	if err := os.WriteFile(prep.Path, []byte("stale upload"), 0o600); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(stagingDir, "keep.txt")
	if err := os.WriteFile(keep, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(victim, []byte("v"), 0o600); err != nil {
		t.Fatal(err)
	}
	staleLink := filepath.Join(stagingDir, "mstg_"+strings.Repeat("a", 32)+".part")
	if err := os.Symlink(victim, staleLink); err != nil {
		t.Logf("symlink unavailable (%v); regular stale sweep still covered", err)
	}

	sup2 := mailTestSupervisor(t, store, stagingDir, nil)
	if _, err := os.Lstat(prep.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stale upload survived restart sweep")
	}
	if _, err := os.Lstat(staleLink); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale symlink entry survived sweep (lstat err=%v)", err)
	}
	if data, err := os.ReadFile(victim); err != nil || string(data) != "v" {
		t.Fatalf("sweep harmed symlink target: %q %v", data, err)
	}
	if _, err := os.Lstat(keep); err != nil {
		t.Fatalf("unrelated staging file removed: %v", err)
	}
	r2 := mailTestRunner(sup2, mailTestPlugin, CapabilityMail, CapabilityMailArchiveStream)
	if _, err := mailCall(t, r2, MethodMailArchiveBlobCommit, MailArchiveBlobCommitParams{BlobToken: prep.BlobToken}); err == nil {
		t.Fatal("pre-restart token accepted after restart")
	}
}

func TestMailArchiveStagingExpiredSlot(t *testing.T) {
	store := mailTestStore(t)
	sup := mailTestSupervisor(t, store, filepath.Join(t.TempDir(), "staging"), nil)
	r := mailTestRunner(sup, mailTestPlugin, CapabilityMail, CapabilityMailArchiveStream)
	prep := mailPrepareResult(t, r, MailArchiveBlobPrepareParams{WorkspaceExtID: "ws1", ExtMsgID: "m", MIME: "text/plain"})
	sup.mailArchive.mu.Lock()
	sup.mailArchive.slots[prep.BlobToken].expiresAt = sup.mailArchive.now().Add(-1)
	sup.mailArchive.mu.Unlock()
	if _, err := mailCall(t, r, MethodMailArchiveBlobCommit, MailArchiveBlobCommitParams{BlobToken: prep.BlobToken}); err == nil {
		t.Fatal("expired slot commit succeeded")
	}
	if _, err := os.Lstat(prep.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("expired staging file remains")
	}
}

// --- Cursor fence -----------------------------------------------------------

type mailFenceHook struct {
	fail    atomic.Bool
	entered chan struct{}
	release chan struct{}
	once    atomic.Bool
}

func (h *mailFenceHook) AfterUpsertBatch(_ context.Context, _ string, _ Batch) error {
	if h.entered != nil && h.once.CompareAndSwap(false, true) {
		close(h.entered)
	}
	if h.release != nil {
		<-h.release
	}
	if h.fail.Load() {
		return errors.New("mail attachment payload unavailable: oversize regular attachment requires an adapter mail_archive_stream upgrade")
	}
	return nil
}

func mailFenceSetup(t *testing.T, hook *mailFenceHook) (*Supervisor, *pluginRunner, *CacheStore) {
	t.Helper()
	cache, err := OpenCache(t.TempDir(), CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close() })
	registerTestNoteType(t, cache)
	if hook != nil {
		cache.RegisterBatchHook(hook)
	}
	sup := mailTestSupervisor(t, nil, "", func(o *SupervisorOptions) { o.Cache = cache })
	r := mailTestRunner(sup, mailTestPlugin, CapabilityMail)
	return sup, r, cache
}

func mailUpsertParams(noteID string) CacheUpsertParams {
	return CacheUpsertParams{Mode: CacheUpsertModeDelta, Records: []CacheUpsertRecord{{
		Type: "test_note",
		Key:  map[string]any{"bucket": "b1", "note_id": noteID},
		Data: map[string]any{"title": "T", "body": "body"},
	}}}
}

func mailCursorSave(t *testing.T, r *pluginRunner) error {
	t.Helper()
	_, err := mailCall(t, r, MethodSyncCursorSave, SyncCursorSaveParams{Scope: "inbox", Cursor: "tok-1"})
	return err
}

func TestMailArchiveCursorFenceHookFailureReplay(t *testing.T) {
	hook := &mailFenceHook{}
	hook.fail.Store(true)
	sup, r, cache := mailFenceSetup(t, hook)

	if _, err := mailCall(t, r, MethodCacheUpsert, mailUpsertParams("n1")); err == nil {
		t.Fatal("upsert with failing archive hook acknowledged")
	}
	if pending, err := sup.MailPendingIngest(mailTestPlugin); err != nil || pending != 1 {
		t.Fatalf("pending = %d err=%v, want 1", pending, err)
	}
	if snap := r.snapshot(); snap.MailPendingIngest != 1 {
		t.Fatalf("snapshot pending = %d, want 1", snap.MailPendingIngest)
	}
	err := mailCursorSave(t, r)
	if err == nil || !strings.Contains(err.Error(), "replay") || !strings.Contains(err.Error(), "mail_archive_stream upgrade") {
		t.Fatalf("cursor_save across pending ingestion err = %v", err)
	}
	if loaded, err := cache.LoadCursor(mailTestPlugin, SyncCursorLoadParams{Scope: "inbox"}); err != nil || loaded.Cursor != nil {
		t.Fatalf("cursor advanced across pending ingestion: %+v err=%v", loaded, err)
	}
	// history/fetch success is likewise withheld across the pending batch.
	// This runner has no live transport, so the fetch cannot reach an
	// adapter to replay through and reports the pending fence directly;
	// with a live transport the adapter is called first and the fence
	// applies to its result (see TestMailArchiveHistoryFetchReplayViaAdapter).
	_, err = sup.HistoryFetch(context.Background(), mailTestPlugin, HistoryFetchParams{
		WorkspaceID: "ws", ConversationExtID: "inbox", Limit: 10, Direction: "older",
	})
	if !errors.Is(err, ErrMailArchivePending) {
		t.Fatalf("history/fetch across pending ingestion err = %v, want ErrMailArchivePending", err)
	}

	// Replay the same batch after the failure clears (adapter streamed the
	// oversize payload / archive recovered): fence lifts, cursor saves.
	hook.fail.Store(false)
	if _, err := mailCall(t, r, MethodCacheUpsert, mailUpsertParams("n1")); err != nil {
		t.Fatalf("replay upsert: %v", err)
	}
	if pending, _ := sup.MailPendingIngest(mailTestPlugin); pending != 0 {
		t.Fatalf("pending after replay = %d, want 0", pending)
	}
	if err := mailCursorSave(t, r); err != nil {
		t.Fatalf("cursor_save after replay: %v", err)
	}
	if loaded, err := cache.LoadCursor(mailTestPlugin, SyncCursorLoadParams{Scope: "inbox"}); err != nil || loaded.Cursor == nil || *loaded.Cursor != "tok-1" {
		t.Fatalf("loaded cursor = %+v err=%v", loaded, err)
	}
}

func TestMailArchiveCursorFenceRejectedRecord(t *testing.T) {
	_, r, _ := mailFenceSetup(t, nil)
	params := CacheUpsertParams{Mode: CacheUpsertModeDelta, Records: []CacheUpsertRecord{
		{Type: "test_note", Key: map[string]any{"bucket": "b1", "note_id": "good"}, Data: map[string]any{"title": "ok"}},
		{Type: "test_note", Key: map[string]any{"bucket": "b1"}, Data: map[string]any{"title": "bad"}}, // missing note_id → rejected
	}}
	res, err := mailCall(t, r, MethodCacheUpsert, params)
	if err != nil {
		t.Fatalf("mixed upsert: %v", err)
	}
	if rej := res.(CacheUpsertResult).Rejected; len(rej) != 1 {
		t.Fatalf("rejected = %v, want 1", rej)
	}
	if err := mailCursorSave(t, r); err == nil {
		t.Fatal("cursor_save succeeded across rejected mail record")
	}
	// Corrected replay of the rejected record clears the fence.
	if _, err := mailCall(t, r, MethodCacheUpsert, CacheUpsertParams{Mode: CacheUpsertModeDelta, Records: []CacheUpsertRecord{
		{Type: "test_note", Key: map[string]any{"bucket": "b1", "note_id": "fixed"}, Data: map[string]any{"title": "bad"}},
	}}); err != nil {
		t.Fatalf("corrected replay: %v", err)
	}
	if err := mailCursorSave(t, r); err != nil {
		t.Fatalf("cursor_save after corrected replay: %v", err)
	}
}

func TestMailArchiveCursorFenceNonMailUnaffected(t *testing.T) {
	hook := &mailFenceHook{}
	hook.fail.Store(true)
	_, r, _ := mailFenceSetup(t, hook)
	r.capabilities = []string{"chat", "send"}
	if _, err := mailCall(t, r, MethodCacheUpsert, mailUpsertParams("n1")); err == nil {
		t.Fatal("upsert with failing hook acknowledged") // hook failure itself still surfaces
	}
	if err := mailCursorSave(t, r); err != nil {
		t.Fatalf("non-mail cursor_save blocked by mail fence: %v", err)
	}
}

func TestMailArchiveCursorFenceInFlightUpsert(t *testing.T) {
	hook := &mailFenceHook{entered: make(chan struct{}), release: make(chan struct{})}
	hook.fail.Store(true)
	_, r, cache := mailFenceSetup(t, hook)

	upsertDone := make(chan error, 1)
	go func() {
		_, err := mailCall(t, r, MethodCacheUpsert, mailUpsertParams("n1"))
		upsertDone <- err
	}()
	wstestutil.WaitSignal(t, "archive hook entered", hook.entered)

	cursorDone := make(chan error, 1)
	go func() { cursorDone <- mailCursorSave(t, r) }()
	close(hook.release)

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case err := <-upsertDone:
		if err == nil {
			t.Fatal("in-flight upsert acknowledged despite hook failure")
		}
	case <-ctx.Done():
		t.Fatalf("upsert did not settle: %v", ctx.Err())
	}
	select {
	case err := <-cursorDone:
		if err == nil || !strings.Contains(err.Error(), "pending") {
			t.Fatalf("concurrent cursor_save err = %v, want pending fence rejection", err)
		}
	case <-ctx.Done():
		t.Fatalf("cursor_save did not settle: %v", ctx.Err())
	}
	if loaded, err := cache.LoadCursor(mailTestPlugin, SyncCursorLoadParams{Scope: "inbox"}); err != nil || loaded.Cursor != nil {
		t.Fatalf("cursor advanced across in-flight failed ingestion: %+v err=%v", loaded, err)
	}
}

// TestMailArchiveTransportDispatchRegistersUpsertBeforeCursorSave drives
// raw frames over a real Transport: the preRequest barrier holds the read
// loop inside dispatch of the cache/upsert frame, and the upsert admission
// must already be visible (in-flight) at that point — before the handler
// goroutine spawns and before the following cursor_save frame is read.
// When the gated hook then fails, the cursor_save that follows the upsert
// frame must be fenced (pending), never succeed across it.
func TestMailArchiveTransportDispatchRegistersUpsertBeforeCursorSave(t *testing.T) {
	hook := &mailFenceHook{entered: make(chan struct{}), release: make(chan struct{})}
	hook.fail.Store(true)
	_, r, cache := mailFenceSetup(t, hook)

	hostToAdapterR, hostToAdapterW := io.Pipe()
	adapterToHostR, adapterToHostW := io.Pipe()
	defer func() { _ = hostToAdapterR.Close() }()
	defer func() { _ = adapterToHostW.Close() }()

	admitted := make(chan struct{})
	gate := make(chan struct{})
	var admittedOnce atomic.Bool
	hostTr := NewTransport(hostToAdapterW, adapterToHostR, TransportOptions{
		HandleRequest: func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			return r.handleInboundRequest(ctx, method, params)
		},
		preRequest: func(ctx context.Context, method string, params json.RawMessage) (context.Context, func()) {
			ctx, release := r.admitInboundRequest(ctx, method, params)
			if method == MethodCacheUpsert && admittedOnce.CompareAndSwap(false, true) {
				close(admitted)
				<-gate
			}
			return ctx, release
		},
	})
	defer func() { _ = hostTr.Close() }()

	responses := make(chan rpcEnvelope, 4)
	go func() {
		br := bufio.NewReader(hostToAdapterR)
		for {
			line, err := br.ReadBytes('\n')
			if len(line) > 0 {
				var env rpcEnvelope
				if json.Unmarshal(line, &env) == nil {
					responses <- env
				}
			}
			if err != nil {
				return
			}
		}
	}()

	writeFrame := func(id, method string, params any) {
		t.Helper()
		raw, err := json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
		frame, err := json.Marshal(rpcEnvelope{JSONRPC: "2.0", ID: json.RawMessage(id), Method: method, Params: raw})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintf(adapterToHostW, "%s\n", frame); err != nil {
			t.Fatalf("write %s frame: %v", method, err)
		}
	}

	writeFrame("1", MethodCacheUpsert, mailUpsertParams("n1"))
	wstestutil.WaitSignal(t, "upsert admission registered at dispatch", admitted)
	// Causal barrier: while dispatch of frame 1 is still held at the gate
	// (handler not spawned), its admission is already registered.
	r.mailMu.Lock()
	inFlight := r.mailInFlight
	r.mailMu.Unlock()
	if inFlight != 1 {
		t.Fatalf("mail in-flight at dispatch barrier = %d, want 1 registered before handler spawns", inFlight)
	}
	close(gate)
	writeFrame("2", MethodSyncCursorSave, SyncCursorSaveParams{Scope: "inbox", Cursor: "tok-1"})
	wstestutil.WaitSignal(t, "archive hook entered", hook.entered)
	close(hook.release)

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	byID := map[string]rpcEnvelope{}
	for len(byID) < 2 {
		select {
		case env := <-responses:
			byID[string(env.ID)] = env
		case <-ctx.Done():
			t.Fatalf("responses incomplete (have %v): %v", byID, ctx.Err())
		}
	}
	if byID["1"].Error == nil {
		t.Fatal("cache/upsert frame acknowledged despite failing archive hook")
	}
	if byID["2"].Error == nil || !strings.Contains(byID["2"].Error.Message, "pending") {
		t.Fatalf("cursor_save frame after failed upsert = %+v, want pending fence rejection", byID["2"].Error)
	}
	if loaded, err := cache.LoadCursor(mailTestPlugin, SyncCursorLoadParams{Scope: "inbox"}); err != nil || loaded.Cursor != nil {
		t.Fatalf("cursor advanced across dispatched failed upsert: %+v err=%v", loaded, err)
	}
	wstestutil.Wait(t, "upsert admission settled", func() (bool, string) {
		r.mailMu.Lock()
		defer r.mailMu.Unlock()
		return r.mailInFlight == 0 && len(r.mailPending) == 1,
			fmt.Sprintf("inFlight=%d pending=%d, want 0/1", r.mailInFlight, len(r.mailPending))
	})
}

func TestMailArchiveCursorFenceInvalidUpsertBalanced(t *testing.T) {
	_, r, _ := mailFenceSetup(t, nil)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if _, err := r.handleInboundRequest(ctx, MethodCacheUpsert, json.RawMessage(`{"mode":`)); err == nil {
		t.Fatal("invalid cache/upsert params acknowledged")
	}
	r.mailMu.Lock()
	inFlight, pending := r.mailInFlight, len(r.mailPending)
	r.mailMu.Unlock()
	if inFlight != 0 || pending != 0 {
		t.Fatalf("invalid upsert left fence state inFlight=%d pending=%d, want 0/0 (admission balanced)", inFlight, pending)
	}
}

func TestMailArchivePendingBoundedFailClosed(t *testing.T) {
	_, r, _ := mailFenceSetup(t, nil)
	records := make([]CacheUpsertRecord, 0, maxMailPendingRecords+16)
	for i := 0; i < maxMailPendingRecords+16; i++ {
		records = append(records, CacheUpsertRecord{
			Type: "test_note",
			Key:  map[string]any{"bucket": "b1", "note_id": fmt.Sprintf("n%d", i)},
			Data: map[string]any{"title": "T"},
		})
	}
	params := CacheUpsertParams{Mode: CacheUpsertModeDelta, Records: records}
	// Settle synthetic whole-batch failures directly: the bound lives in
	// finishMailIngest, and ingesting 4k+ records through the cache thrice
	// would only re-test the DB. The fence is then exercised for real via
	// cursor_save below.
	settle := func(err error, applied int) {
		adm := r.newMailAdmission()
		defer adm.release()
		r.finishMailIngest(adm.tracked, params, CacheUpsertResult{Applied: applied}, err)
	}
	boom := errors.New("synthetic archive hook failure")
	settle(boom, 0)
	if pending, err := r.sup.MailPendingIngest(mailTestPlugin); err != nil || pending != maxMailPendingRecords {
		t.Fatalf("pending = %d err=%v, want capped %d", pending, err, maxMailPendingRecords)
	}
	// Repeated failures must not grow tracking past the bound.
	settle(boom, 0)
	if pending, _ := r.sup.MailPendingIngest(mailTestPlugin); pending != maxMailPendingRecords {
		t.Fatalf("pending after repeat = %d, want capped %d", pending, maxMailPendingRecords)
	}
	if err := mailCursorSave(t, r); err == nil || !strings.Contains(err.Error(), "overflow") || !strings.Contains(err.Error(), "restart") {
		t.Fatalf("cursor_save across overflowed pending err = %v, want overflow restart diagnostic", err)
	}
	// A clean full replay clears every tracked pending, but the overflow
	// diagnostic fail-closes until a fresh adapter process clears it.
	settle(nil, len(records))
	if pending, _ := r.sup.MailPendingIngest(mailTestPlugin); pending != 0 {
		t.Fatalf("pending after clean replay = %d, want 0", pending)
	}
	if err := mailCursorSave(t, r); err == nil || !strings.Contains(err.Error(), "overflow") {
		t.Fatalf("cursor_save with overflow diagnostic err = %v, want overflow fence", err)
	}
	r.clearMailPendingOverflow()
	if err := mailCursorSave(t, r); err != nil {
		t.Fatalf("cursor_save after overflow cleared (adapter restart): %v", err)
	}
}

// TestMailArchiveHistoryFetchReplayViaAdapter is the history-only replay
// regression: the adapter can only replay a failed backfill upsert from
// inside its history/fetch handler. HistoryFetch must reach the adapter,
// let that replay settle the fence, and return the result only when no
// pendings remain; while pendings remain it withholds the result.
func TestMailArchiveHistoryFetchReplayViaAdapter(t *testing.T) {
	pyExe, pyPrefix, err := ResolvePython(runtime.GOOS, os.Getenv, nil)
	if err != nil {
		t.Skipf("python3 unavailable in test environment: %v", err)
	}
	stateDir := t.TempDir()
	cache, err := OpenCache(stateDir, CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cache.Close() }()
	registerTestNoteType(t, cache)
	hook := &mailFenceHook{}
	hook.fail.Store(true)
	cache.RegisterBatchHook(hook)

	pluginDir := t.TempDir()
	adapterScript := `
import json, sys, threading
write_lock = threading.Lock()
pending = {}
next_id = 1
def send(obj):
    with write_lock:
        sys.stdout.write(json.dumps(obj) + "\n")
        sys.stdout.flush()
def call_host(method, params):
    global next_id
    with write_lock:
        rid = next_id
        next_id += 1
        ev = threading.Event()
        pending[rid] = [ev, None]
        sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": rid, "method": method, "params": params}) + "\n")
        sys.stdout.flush()
    ev.wait(10)
    return pending.pop(rid)[1]
def handle(msg):
    mid = msg.get("id")
    method = msg.get("method")
    if method == "ext/initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {"protocol": "ws-ext/v1", "capabilities": ["mail", "sync_backfill"], "limits": {}, "auth_state": "authenticated"}})
    elif method == "ext/ping":
        send({"jsonrpc": "2.0", "id": mid, "result": {}})
    elif method == "history/fetch":
        call_host("cache/upsert", {"mode": "delta", "records": [{"type": "test_note", "key": {"bucket": "b1", "note_id": "n1"}, "data": {"title": "T", "body": "replay"}}]})
        send({"jsonrpc": "2.0", "id": mid, "result": {"next_cursor": "page-2", "fetched": 1}})
    elif method == "ext/shutdown":
        send({"jsonrpc": "2.0", "id": mid, "result": {}})
    else:
        send({"jsonrpc": "2.0", "id": mid, "error": {"code": -32601, "message": "Method not found"}})
for raw in sys.stdin:
    raw = raw.strip()
    if not raw:
        continue
    msg = json.loads(raw)
    if "method" not in msg and "id" in msg and msg["id"] in pending:
        pending[msg["id"]][1] = msg
        pending[msg["id"]][0].set()
        continue
    threading.Thread(target=handle, args=(msg,), daemon=True).start()
`
	if err := os.WriteFile(filepath.Join(pluginDir, "adapter.py"), []byte(adapterScript), 0o600); err != nil {
		t.Fatal(err)
	}
	sup, err := NewSupervisor(SupervisorOptions{
		StateStore: NewStateStore(filepath.Join(stateDir, StateFileName)),
		Cache:      cache,
		PythonResolver: func() (string, []string, error) {
			return pyExe, pyPrefix, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sup.Close(context.Background()) }()
	const pluginID = "mail-hist-ext"
	if _, err := sup.Register(PluginSpec{
		ID:                pluginID,
		Dir:               pluginDir,
		Runtime:           RuntimePython,
		Entrypoint:        "adapter.py",
		RunMode:           RunModeOnDemand,
		TrustConsentValid: true,
	}, true); err != nil {
		t.Fatal(err)
	}
	runner, err := sup.runner(pluginID)
	if err != nil {
		t.Fatal(err)
	}
	// Direct pending creation before first start: advertise mail capability
	// as ext/initialize will (the coming start overwrites it with the same).
	runner.capabilities = []string{CapabilityMail}

	fetchParams := HistoryFetchParams{WorkspaceID: "ws1", ConversationExtID: "inbox", Limit: 10, Direction: "older"}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()

	// Phase A: failed backfill upsert pends; the history/fetch handler
	// replays it (hook recovered) and the fetch now succeeds.
	if _, err := mailCall(t, runner, MethodCacheUpsert, mailUpsertParams("n1")); err == nil {
		t.Fatal("upsert with failing archive hook acknowledged")
	}
	if pending, _ := sup.MailPendingIngest(pluginID); pending != 1 {
		t.Fatalf("pending before history replay = %d, want 1", pending)
	}
	hook.fail.Store(false)
	res, err := sup.HistoryFetch(ctx, pluginID, fetchParams)
	if err != nil {
		t.Fatalf("history/fetch with in-handler replay: %v", err)
	}
	if res.Fetched != 1 || res.NextCursor == nil || *res.NextCursor != "page-2" {
		t.Fatalf("history/fetch result = %+v, want fetched=1 next_cursor=page-2", res)
	}
	if pending, _ := sup.MailPendingIngest(pluginID); pending != 0 {
		t.Fatalf("pending after history replay = %d, want 0", pending)
	}

	// Phase B: replay inside the fetch fails to settle a different pending
	// record (n2); the fetch result is withheld, never returned.
	hook.fail.Store(true)
	if _, err := mailCall(t, runner, MethodCacheUpsert, mailUpsertParams("n2")); err == nil {
		t.Fatal("n2 upsert with failing archive hook acknowledged")
	}
	res, err = sup.HistoryFetch(ctx, pluginID, fetchParams)
	if !errors.Is(err, ErrMailArchivePending) {
		t.Fatalf("history/fetch across unresolved pending err = %v, want ErrMailArchivePending", err)
	}
	if res.Fetched != 0 || res.NextCursor != nil {
		t.Fatalf("history/fetch result leaked across pending: %+v", res)
	}
	// Even with the hook recovered, the adapter only replays n1; n2 still
	// fences the fetch until it is replayed directly.
	hook.fail.Store(false)
	if _, err := sup.HistoryFetch(ctx, pluginID, fetchParams); !errors.Is(err, ErrMailArchivePending) {
		t.Fatalf("history/fetch with n2 still pending err = %v, want ErrMailArchivePending", err)
	}
	if pending, _ := sup.MailPendingIngest(pluginID); pending != 1 {
		t.Fatalf("pending = %d, want 1 (n2)", pending)
	}
	if _, err := mailCall(t, runner, MethodCacheUpsert, mailUpsertParams("n2")); err != nil {
		t.Fatalf("direct n2 replay: %v", err)
	}
	if err := mailCursorSave(t, runner); err != nil {
		t.Fatalf("cursor_save after n2 replay: %v", err)
	}
}

// TestMailArchiveTransportFramesStayMetadataOnly drives the RPCs over a real
// Transport pair: a >25 MiB payload moves only through the staging file while
// every JSON-RPC frame stays metadata-only under the 4 MiB cap.
func TestMailArchiveTransportFramesStayMetadataOnly(t *testing.T) {
	store := mailTestStore(t)
	sup := mailTestSupervisor(t, store, filepath.Join(t.TempDir(), "staging"), nil)
	r := mailTestRunner(sup, mailTestPlugin, CapabilityMail, CapabilityMailArchiveStream)

	hostToAdapterR, hostToAdapterW := io.Pipe()
	adapterToHostR, adapterToHostW := io.Pipe()
	hostTr := NewTransport(hostToAdapterW, adapterToHostR, TransportOptions{
		HandleRequest: func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			return r.handleInboundRequest(ctx, method, params)
		},
	})
	defer hostTr.Close()
	adapterTr := NewTransport(adapterToHostW, hostToAdapterR, TransportOptions{
		HandleRequest: func(_ context.Context, method string, _ json.RawMessage) (any, error) {
			return nil, &RPCError{Code: JSONRPCMethodNotFound, Message: "adapter: " + method}
		},
	})
	defer adapterTr.Close()

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	var prep MailArchiveBlobPrepareResult
	if err := adapterTr.Call(ctx, MethodMailArchiveBlobPrepare, MailArchiveBlobPrepareParams{
		WorkspaceExtID: "ws1", ExtMsgID: "msg-big", MIME: "application/octet-stream",
	}, &prep); err != nil {
		t.Fatalf("transport prepare: %v", err)
	}
	const size = DefaultBlobMaxSizeBytes + 999
	wantSHA := writePatternStages(t, prep.Path, size)
	var res MailArchiveBlobCommitResult
	if err := adapterTr.Call(ctx, MethodMailArchiveBlobCommit, MailArchiveBlobCommitParams{BlobToken: prep.BlobToken}, &res); err != nil {
		t.Fatalf("transport commit: %v", err)
	}
	if res.SHA256 != wantSHA || res.SizeBytes != size {
		t.Fatalf("transport commit = %+v, want sha=%s size=%d", res, wantSHA, size)
	}
}
