package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconvidx"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func waitConvQueue(t *testing.T, q *convReconcileQueue) {
	t.Helper()
	wstestutil.Wait(t, "reconciliation drained", func() (bool, string) {
		q.mu.Lock()
		defer q.mu.Unlock()
		return len(q.pending) == 0, fmt.Sprint(len(q.pending))
	})
}

func TestConvReconcileGenerationAndRetry(t *testing.T) {
	var generation atomic.Int64
	var calls atomic.Int64
	var fail atomic.Bool
	q := newConvReconcileQueue(nil, func(ctx context.Context, id string) error {
		calls.Add(1)
		if fail.Load() {
			return errors.New("fixture")
		}
		return nil
	}, func(string) (string, error) { return fmt.Sprint(generation.Load()), nil })
	defer q.close()
	for i := 0; i < 10; i++ {
		q.enqueue("session")
		waitConvQueue(t, q)
	}
	if calls.Load() != 1 {
		t.Fatalf("unchanged reconciliations: %d", calls.Load())
	}
	generation.Add(1)
	fail.Store(true)
	q.enqueue("session")
	waitConvQueue(t, q)
	fail.Store(false)
	q.enqueue("session")
	waitConvQueue(t, q)
	q.enqueue("session")
	waitConvQueue(t, q)
	if calls.Load() != 3 {
		t.Fatalf("retry reconciliations: %d", calls.Load())
	}
}

func TestConvReconcileBoundedAndCancel(t *testing.T) {
	entered := make(chan struct{})
	stop := make(chan struct{})
	var calls atomic.Int64
	q := newConvReconcileQueue(stop, func(ctx context.Context, id string) error {
		calls.Add(1)
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}, func(string) (string, error) { return "generation", nil })
	defer q.close()
	q.enqueue("first")
	wstestutil.WaitSignal(t, "worker entered", entered)
	for i := 0; i < 10000; i++ {
		q.enqueue(fmt.Sprint(i))
		q.enqueue("first")
	}
	q.mu.Lock()
	pending := len(q.pending)
	q.mu.Unlock()
	if pending > convReconcileQueueCap+1 {
		t.Fatalf("pending: %d", pending)
	}
	if calls.Load() != 1 {
		t.Fatalf("concurrent calls: %d", calls.Load())
	}
	close(stop)
	wstestutil.WaitSignal(t, "worker canceled", q.done)
}

func TestConvReconcileRingRemovalGeneration(t *testing.T) {
	dir := t.TempDir()
	store, err := wsconvidx.Open(t.TempDir(), wsconvidx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var reads atomic.Int64
	q := newConvReconcileQueue(nil, func(ctx context.Context, id string) error {
		reads.Add(1)
		records, err := wslive.ReadRingRecordsForReconcile(dir)
		if err != nil {
			return err
		}
		return store.ReconcileSession(ctx, id, "", records)
	}, func(string) (string, error) { return wslive.RingWatermarkFingerprint(dir) })
	defer q.close()
	first := "20260101T000000.000000000Z-aaaa.json"
	second := "20260101T000001.000000000Z-bbbb.json"
	for _, name := range []string{first, second} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(`{"kind":"user","text":"retained"}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	q.enqueue("session")
	waitConvQueue(t, q)
	q.enqueue("session")
	waitConvQueue(t, q)
	if reads.Load() != 1 {
		t.Fatal("unchanged ring reread")
	}
	if err := os.Remove(filepath.Join(dir, first)); err != nil {
		t.Fatal(err)
	}
	q.enqueue("session")
	waitConvQueue(t, q)
	history, err := store.History(context.Background(), wsconvidx.HistoryParams{SessionID: "session"})
	if err != nil {
		t.Fatal(err)
	}
	if reads.Load() != 2 || len(history.Items) != 1 || history.Items[0].EntryID != second {
		t.Fatalf("removal reads=%d history=%+v", reads.Load(), history)
	}
}

func TestConvReconcileTransientLegacyReadFailure(t *testing.T) {
	dir := t.TempDir()
	store, err := wsconvidx.Open(t.TempDir(), wsconvidx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	first := "20260101T000000.000000000Z-aaaa.json"
	second := "20260101T000001.000000000Z-bbbb.json"
	// A dangling symlink deterministically fails the file open without changing
	// the legacy entry filename fingerprint when its external target recovers.
	target := filepath.Join(t.TempDir(), "temporarily-unavailable")
	if err := os.Symlink(target, filepath.Join(dir, first)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, second), []byte(`{"kind":"user","text":"B"}`), 0600); err != nil {
		t.Fatal(err)
	}
	generation, err := wslive.RingWatermarkFingerprint(dir)
	if err != nil {
		t.Fatal(err)
	}
	var attempts atomic.Int64
	var reconciles atomic.Int64
	q := newConvReconcileQueue(nil, func(ctx context.Context, id string) error {
		attempts.Add(1)
		records, err := wslive.ReadRingRecordsForReconcile(dir)
		if err != nil {
			return err
		}
		reconciles.Add(1)
		return store.ReconcileSession(ctx, id, "", records)
	}, func(string) (string, error) { return wslive.RingWatermarkFingerprint(dir) })
	defer q.close()
	q.enqueue("session")
	waitConvQueue(t, q)
	if reconciles.Load() != 0 {
		t.Fatal("partial snapshot reached SQLite")
	}
	if err := os.WriteFile(target, []byte(`{"kind":"user","text":"A"}`), 0600); err != nil {
		t.Fatal(err)
	}
	recovered, err := wslive.RingWatermarkFingerprint(dir)
	if err != nil || recovered != generation {
		t.Fatalf("generation changed: %s %s %v", generation, recovered, err)
	}
	q.enqueue("session")
	waitConvQueue(t, q)
	history, err := store.History(context.Background(), wsconvidx.HistoryParams{SessionID: "session"})
	if err != nil {
		t.Fatal(err)
	}
	if attempts.Load() != 2 || reconciles.Load() != 1 || len(history.Items) != 2 || history.Items[0].EntryID != first {
		t.Fatalf("attempts=%d reconciles=%d history=%+v", attempts.Load(), reconciles.Load(), history)
	}
}
