package wsext

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// pendingReceiptHook is a BatchHook test double. classify (when set) opts
// records into durable pre-commit pending receipts via
// BatchHookNeedsPendingReceipt; nil means no record is opted in. fail makes
// every entry fail unless failFirst limits the failure to the first entry.
// entered/release optionally block only the first entry so tests can
// observe state while the hook phase is in flight; secondEntered/
// secondRelease likewise block only the second entry, giving a replay
// its own causal barrier inside the hook (no production test seam: the
// barriers are plain channels on this test double).
type pendingReceiptHook struct {
	fail      atomic.Bool
	failFirst atomic.Bool
	classify  func(BatchRecord) bool

	entered   chan struct{}
	release   chan struct{}
	enterOnce atomic.Bool

	secondEntered   chan struct{}
	secondRelease   chan struct{}
	secondEnterOnce atomic.Bool

	entries     atomic.Int32
	inFlight    atomic.Int32
	maxInFlight atomic.Int32

	mu      sync.Mutex
	batches []Batch
}

func (h *pendingReceiptHook) AfterUpsertBatch(_ context.Context, _ string, batch Batch) error {
	entry := h.entries.Add(1)
	cur := h.inFlight.Add(1)
	for {
		old := h.maxInFlight.Load()
		if cur <= old || h.maxInFlight.CompareAndSwap(old, cur) {
			break
		}
	}
	defer h.inFlight.Add(-1)
	h.mu.Lock()
	h.batches = append(h.batches, batch)
	h.mu.Unlock()
	if h.entered != nil && h.enterOnce.CompareAndSwap(false, true) {
		close(h.entered)
	}
	if h.release != nil && entry == 1 {
		<-h.release
	}
	if entry == 2 {
		if h.secondEntered != nil && h.secondEnterOnce.CompareAndSwap(false, true) {
			close(h.secondEntered)
		}
		if h.secondRelease != nil {
			<-h.secondRelease
		}
	}
	if h.fail.Load() && (!h.failFirst.Load() || entry == 1) {
		return errors.New("archive boom")
	}
	return nil
}

func (h *pendingReceiptHook) BatchHookNeedsPendingReceipt(_ context.Context, _ *sql.Tx, _ string, rec BatchRecord) bool {
	return h.classify != nil && h.classify(rec)
}

func (h *pendingReceiptHook) lastData(t *testing.T) map[string]any {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.batches) == 0 || len(h.batches[len(h.batches)-1].Records) == 0 {
		t.Fatalf("hook batches = %+v, want one record", h.batches)
	}
	return h.batches[len(h.batches)-1].Records[0].Data
}

var pendingNoteKey = map[string]string{"bucket": "b1", "note_id": "n1"}

func classifyAll(BatchRecord) bool { return true }

// countPendingReceipts counts durable intent receipts in the meta table.
func countPendingReceipts(t *testing.T, cache *CacheStore) int {
	t.Helper()
	ctx := context.Background()
	var n int
	err := cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT count(*) FROM meta WHERE key LIKE ? ESCAPE '\'`, escapeLikeLiteral(pendingBatchHookMetaPrefix)+"%").Scan(&n)
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPendingBatchHookReceiptReplayUsesCurrentData(t *testing.T) {
	ctx := context.Background()
	cache, err := OpenCache(t.TempDir(), CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close() })
	registerTestNoteType(t, cache)
	hook := &pendingReceiptHook{classify: classifyAll}
	hook.fail.Store(true)
	cache.RegisterBatchHook(hook)

	if _, err := cache.Upsert(ctx, "demo-ext", mailUpsertParams("n1")); err == nil {
		t.Fatal("upsert with failing hook acknowledged")
	}
	pending, err := cache.HasPendingBatchHook(ctx, "demo-ext", "test_note", pendingNoteKey)
	if err != nil || !pending {
		t.Fatalf("pending after hook failure = %v err=%v, want true", pending, err)
	}

	// Mutate the authoritative shared row directly; replay must archive
	// the current contents, not the data from the failed batch.
	err = cache.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE ext_records SET data_json = ? WHERE plugin_id = ? AND record_type = ? AND tombstone = 0 AND key_json LIKE ?`, `{"title":"T2","body":"updated-current"}`, "demo-ext", "test_note", `%"n1"%`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	hook.fail.Store(false)
	replayed, err := cache.ReplayBatchHooksForRecord(ctx, "demo-ext", "test_note", pendingNoteKey)
	if err != nil || !replayed {
		t.Fatalf("replay = %v err=%v, want true/nil", replayed, err)
	}
	if body := hook.lastData(t)["body"]; body != "updated-current" {
		t.Fatalf("replayed body = %v, want authoritative current data", body)
	}
	pending, err = cache.HasPendingBatchHook(ctx, "demo-ext", "test_note", pendingNoteKey)
	if err != nil || pending {
		t.Fatalf("pending after replay = %v err=%v, want false", pending, err)
	}
	replayed, err = cache.ReplayBatchHooksForRecord(ctx, "demo-ext", "test_note", pendingNoteKey)
	if err != nil || replayed {
		t.Fatalf("second replay = %v err=%v, want false/nil", replayed, err)
	}

	// A fresh failure followed by a successful upsert clears the receipt
	// through the normal hook phase.
	hook.fail.Store(true)
	if _, err := cache.Upsert(ctx, "demo-ext", mailUpsertParams("n1")); err == nil {
		t.Fatal("upsert with failing hook acknowledged")
	}
	hook.fail.Store(false)
	if _, err := cache.Upsert(ctx, "demo-ext", mailUpsertParams("n1")); err != nil {
		t.Fatalf("successful upsert: %v", err)
	}
	pending, err = cache.HasPendingBatchHook(ctx, "demo-ext", "test_note", pendingNoteKey)
	if err != nil || pending {
		t.Fatalf("pending after successful upsert = %v err=%v, want false", pending, err)
	}
	if got := countPendingReceipts(t, cache); got != 0 {
		t.Fatalf("pending receipts after successful upsert = %d, want 0", got)
	}
}

func TestPendingBatchHookReplayStillFailingKeepsReceipt(t *testing.T) {
	ctx := context.Background()
	cache, err := OpenCache(t.TempDir(), CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close() })
	registerTestNoteType(t, cache)
	hook := &pendingReceiptHook{classify: classifyAll}
	hook.fail.Store(true)
	cache.RegisterBatchHook(hook)

	if _, err := cache.Upsert(ctx, "demo-ext", mailUpsertParams("n1")); err == nil {
		t.Fatal("upsert with failing hook acknowledged")
	}
	replayed, err := cache.ReplayBatchHooksForRecord(ctx, "demo-ext", "test_note", pendingNoteKey)
	if err == nil || !replayed {
		t.Fatalf("failing replay = %v err=%v, want true/error", replayed, err)
	}
	pending, err := cache.HasPendingBatchHook(ctx, "demo-ext", "test_note", pendingNoteKey)
	if err != nil || !pending {
		t.Fatalf("pending after failing replay = %v err=%v, want true", pending, err)
	}
}

// The intent receipt is written inside the shared transaction before
// commit: while the (blocked) hook is still running — i.e. at the exact
// point a process crash would otherwise lose the debt — the marker is
// already durable and visible. A concurrent replay is serialized behind
// the in-flight hook on the per-plugin batch lock: it cannot bypass or
// run the hook concurrently, and after the first hook fails it re-drives
// the hook exactly once, clearing the receipt only on success.
func TestPendingBatchHookReceiptDurableBeforeHookRunsSerializedReplay(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	cache, err := OpenCache(dir, CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close() })
	registerTestNoteType(t, cache)
	hook := &pendingReceiptHook{
		classify:      classifyAll,
		entered:       make(chan struct{}),
		release:       make(chan struct{}),
		secondEntered: make(chan struct{}),
		secondRelease: make(chan struct{}),
	}
	hook.fail.Store(true)
	hook.failFirst.Store(true)
	cache.RegisterBatchHook(hook)

	upsertDone := make(chan error, 1)
	go func() {
		_, err := cache.Upsert(ctx, "demo-ext", mailUpsertParams("n1"))
		upsertDone <- err
	}()
	wstestutil.WaitSignal(t, "hook entered (record already committed)", hook.entered)

	// Marker visible while the hook is blocked, before any error: the
	// pre-commit intent survived to this exact crash point.
	pending, err := cache.HasPendingBatchHook(ctx, "demo-ext", "test_note", pendingNoteKey)
	if err != nil || !pending {
		t.Fatalf("pending while hook blocked = %v err=%v, want true (pre-commit intent)", pending, err)
	}
	if got := countPendingReceipts(t, cache); got != 1 {
		t.Fatalf("pending receipts while hook blocked = %d, want 1", got)
	}

	// Concurrent replay attempt: it must serialize behind the in-flight
	// hook rather than bypass it. Overlap at the replay serialization
	// boundary is proven with causal barriers, not goroutine launches:
	// the per-plugin batch lock must be held while the original hook is
	// blocked (entry 1) AND while the replay hook is blocked (entry 2,
	// after upsertDone confirms the original hook returned). A replay
	// that entered the hook without the lock — even if a scheduler
	// delayed it until after the original returned — leaves the lock
	// free at the second barrier and fails here.
	pluginLock, _ := cache.batchHookLock("demo-ext")
	if pluginLock == nil {
		t.Fatal("no per-plugin batch lock for demo-ext")
	}
	assertLockHeld := func(where string) {
		if pluginLock.TryLock() {
			pluginLock.Unlock()
			t.Errorf("%s: batch hook lock unexpectedly free, want held by the in-flight hook phase", where)
		}
	}
	assertLockHeld("original hook blocked")

	released := false
	secondReleased := false
	defer func() {
		if !released {
			close(hook.release)
		}
		if !secondReleased {
			close(hook.secondRelease)
		}
	}()

	type replayResult struct {
		replayed bool
		err      error
	}
	replayDone := make(chan replayResult, 1)
	go func() {
		replayed, err := cache.ReplayBatchHooksForRecord(ctx, "demo-ext", "test_note", pendingNoteKey)
		replayDone <- replayResult{replayed, err}
	}()

	close(hook.release)
	released = true
	waitCtx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case err := <-upsertDone:
		if err == nil {
			t.Fatal("upsert acknowledged despite hook failure")
		}
	case <-waitCtx.Done():
		t.Fatalf("upsert did not settle: %v", waitCtx.Err())
	}
	wstestutil.WaitSignal(t, "replay hook entered (entry 2)", hook.secondEntered)
	assertLockHeld("replay hook blocked")
	close(hook.secondRelease)
	secondReleased = true
	select {
	case res := <-replayDone:
		if res.err != nil || !res.replayed {
			t.Fatalf("serialized replay = %v err=%v, want true/nil (re-drives hook after first failure)", res.replayed, res.err)
		}
	case <-waitCtx.Done():
		t.Fatalf("replay did not settle: %v", waitCtx.Err())
	}
	if got := hook.maxInFlight.Load(); got != 1 {
		t.Fatalf("hook max concurrency = %d, want 1 (replay must not bypass the in-flight hook)", got)
	}
	if got := hook.entries.Load(); got != 2 {
		t.Fatalf("hook entries = %d, want 2 (original + one serialized replay)", got)
	}
	pending, err = cache.HasPendingBatchHook(ctx, "demo-ext", "test_note", pendingNoteKey)
	if err != nil || pending {
		t.Fatalf("pending after serialized replay = %v err=%v, want false", pending, err)
	}
	if got := countPendingReceipts(t, cache); got != 0 {
		t.Fatalf("pending receipts after replay = %d, want 0", got)
	}
}

// Records no hook opts in (including hooks with no classifier at all)
// never create receipts — success or failure — so ordinary chat and sync
// batches pay no receipt cost and keep relying on supervisor replay.
func TestPendingBatchHookNoReceiptForOrdinaryRecords(t *testing.T) {
	ctx := context.Background()
	cache, err := OpenCache(t.TempDir(), CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close() })
	registerTestNoteType(t, cache)
	// Opt in only n-opted-in; the plain hook below has no classifier.
	hook := &pendingReceiptHook{classify: func(rec BatchRecord) bool {
		return rec.Key["note_id"] == "n-opted-in"
	}}
	cache.RegisterBatchHook(hook)

	// Ordinary successful batch: no receipts.
	if _, err := cache.Upsert(ctx, "demo-ext", mailUpsertParams("n-ordinary")); err != nil {
		t.Fatalf("ordinary upsert: %v", err)
	}
	if got := countPendingReceipts(t, cache); got != 0 {
		t.Fatalf("pending receipts after ordinary success = %d, want 0", got)
	}

	// Ordinary failing batch: hook failure still surfaces, but no receipt
	// is created for the non-opted-in record.
	hook.fail.Store(true)
	if _, err := cache.Upsert(ctx, "demo-ext", mailUpsertParams("n-ordinary")); err == nil {
		t.Fatal("upsert with failing hook acknowledged")
	}
	if got := countPendingReceipts(t, cache); got != 0 {
		t.Fatalf("pending receipts after ordinary failure = %d, want 0", got)
	}
	ordinaryKey := map[string]string{"bucket": "b1", "note_id": "n-ordinary"}
	replayed, err := cache.ReplayBatchHooksForRecord(ctx, "demo-ext", "test_note", ordinaryKey)
	if err != nil || replayed {
		t.Fatalf("replay for ordinary record = %v err=%v, want false/nil", replayed, err)
	}

	// Opted-in record succeeds: its pre-commit receipt is cleared, leaving
	// no residue.
	hook.fail.Store(false)
	if _, err := cache.Upsert(ctx, "demo-ext", mailUpsertParams("n-opted-in")); err != nil {
		t.Fatalf("opted-in upsert: %v", err)
	}
	if got := countPendingReceipts(t, cache); got != 0 {
		t.Fatalf("pending receipts after opted-in success = %d, want 0", got)
	}
}

// Uninstall purges only the deleted plugin's receipts; other plugins'
// pending intents survive.
func TestPendingBatchHookReceiptsCleanedOnDeletePluginData(t *testing.T) {
	ctx := context.Background()
	cache, err := OpenCache(t.TempDir(), CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close() })
	registerTestNoteType(t, cache)
	hook := &pendingReceiptHook{classify: classifyAll}
	hook.fail.Store(true)
	cache.RegisterBatchHook(hook)

	for _, plugin := range []string{"demo-ext", "other-ext"} {
		if _, err := cache.Upsert(ctx, plugin, mailUpsertParams("n1")); err == nil {
			t.Fatalf("%s: upsert with failing hook acknowledged", plugin)
		}
	}
	if got := countPendingReceipts(t, cache); got != 2 {
		t.Fatalf("pending receipts before uninstall = %d, want 2", got)
	}

	if err := cache.DeletePluginData(ctx, "demo-ext"); err != nil {
		t.Fatal(err)
	}
	pending, err := cache.HasPendingBatchHook(ctx, "demo-ext", "test_note", pendingNoteKey)
	if err != nil || pending {
		t.Fatalf("demo-ext pending after uninstall = %v err=%v, want false (no orphan receipt)", pending, err)
	}
	pending, err = cache.HasPendingBatchHook(ctx, "other-ext", "test_note", pendingNoteKey)
	if err != nil || !pending {
		t.Fatalf("other-ext pending after demo-ext uninstall = %v err=%v, want true", pending, err)
	}
	if got := countPendingReceipts(t, cache); got != 1 {
		t.Fatalf("pending receipts after uninstall = %d, want 1", got)
	}
}
