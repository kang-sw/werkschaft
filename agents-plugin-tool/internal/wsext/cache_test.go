package wsext

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

type pendingReceiptHook struct {
	fail    bool
	batches []Batch
}

func (h *pendingReceiptHook) AfterUpsertBatch(_ context.Context, _ string, batch Batch) error {
	h.batches = append(h.batches, batch)
	if h.fail {
		return errors.New("archive boom")
	}
	return nil
}

func (h *pendingReceiptHook) lastData(t *testing.T) map[string]any {
	t.Helper()
	if len(h.batches) == 0 || len(h.batches[len(h.batches)-1].Records) == 0 {
		t.Fatalf("hook batches = %+v, want one record", h.batches)
	}
	return h.batches[len(h.batches)-1].Records[0].Data
}

var pendingNoteKey = map[string]string{"bucket": "b1", "note_id": "n1"}

func TestPendingBatchHookReceiptReplayUsesCurrentData(t *testing.T) {
	ctx := context.Background()
	cache, err := OpenCache(t.TempDir(), CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close() })
	registerTestNoteType(t, cache)
	hook := &pendingReceiptHook{fail: true}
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

	hook.fail = false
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
	hook.fail = true
	if _, err := cache.Upsert(ctx, "demo-ext", mailUpsertParams("n1")); err == nil {
		t.Fatal("upsert with failing hook acknowledged")
	}
	hook.fail = false
	if _, err := cache.Upsert(ctx, "demo-ext", mailUpsertParams("n1")); err != nil {
		t.Fatalf("successful upsert: %v", err)
	}
	pending, err = cache.HasPendingBatchHook(ctx, "demo-ext", "test_note", pendingNoteKey)
	if err != nil || pending {
		t.Fatalf("pending after successful upsert = %v err=%v, want false", pending, err)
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
	hook := &pendingReceiptHook{fail: true}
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
