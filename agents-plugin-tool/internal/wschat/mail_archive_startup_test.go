//go:build timing

package wschat

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// TestRegisterWithMailArchiveStartupAfterBackfillHistory is the empirical
// startup guard for the bounded Projector.Migrate backfill (Category C,
// //go:build timing): it seeds 2,100 realistic already-projected mail
// messages (~16 KiB of retained body each, tens of MiB total) through the
// real RegisterWithMailArchive + cache/upsert path (the same path the
// history backfill feeds), simulates a daemon restart (all stores closed
// and reopened on the same directories), then measures the real
// RegisterWithMailArchive registration. "Cold" here means fresh
// connections with a warm OS page cache; no cold-disk latency is claimed.
//
// Before the bounded migration, Migrate buffered every ext_records
// data_json into one unbounded slice, so re-registering after a large
// backfill allocated at least the full retained payload size. The bound
// asserted here is payload-independent: total Go allocations during
// reopen+register must stay below half the seeded payload bytes (one
// 256-row narrow page plus a single payload at a time, versus the whole
// history), while elapsed time and heap gauges are reported for the
// record. Correctness (every message still projected) is asserted too.
//
// Run: go test -tags timing -count=1 -v ./internal/wschat -run '^TestRegisterWithMailArchiveStartupAfterBackfillHistory$'
func TestRegisterWithMailArchiveStartupAfterBackfillHistory(t *testing.T) {
	ctx := context.Background()
	cacheDir := t.TempDir()
	archiveDir := t.TempDir()

	var cache *wsext.CacheStore
	var archive *wsmailarchive.Store
	var blobs *wsext.BlobStore
	closeAll := func() {
		if blobs != nil {
			blobs.Close()
			blobs = nil
		}
		if archive != nil {
			_ = archive.Close()
			archive = nil
		}
		if cache != nil {
			_ = cache.Close()
			cache = nil
		}
	}
	t.Cleanup(closeAll)
	openAll := func() {
		t.Helper()
		var err error
		cache, err = wsext.OpenCache(cacheDir, wsext.CacheOptions{CheckpointIdle: -1})
		if err != nil {
			t.Fatal(err)
		}
		archive, err = wsmailarchive.Open(archiveDir, "")
		if err != nil {
			t.Fatal(err)
		}
		blobs, err = wsext.NewBlobStore(cacheDir, wsext.BlobStoreOptions{Cache: cache})
		if err != nil {
			t.Fatal(err)
		}
	}

	const messageCount = 2100
	filler := strings.Repeat("archived quarterly report body with recipients and amounts. ", 280)
	openAll()
	if err := RegisterWithMailArchive(ctx, cache, []string{mailTestPlugin}, nil, nil, archive, blobs); err != nil {
		t.Fatal(err)
	}
	chatUpsert(t, cache, mailTestPlugin, mailConvRecord("inbox", "inbox"))
	payloadBytes := 0
	for start := 0; start < messageCount; start += 100 {
		records := make([]wsext.CacheUpsertRecord, 0, 100)
		for i := start; i < start+100 && i < messageCount; i++ {
			body := fmt.Sprintf("message %04d ", i) + filler
			payloadBytes += len(body)
			records = append(records, mailMessageRecord("inbox", fmt.Sprintf("bulk-%04d", i), map[string]any{
				"text_md":   body,
				"mail_meta": map[string]any{"subject": fmt.Sprintf("Bulk %04d", i), "to": []any{"reader@example.invalid"}},
			}))
		}
		upsertBatch(ctx, t, cache, mailTestPlugin, records...)
	}
	closeAll() // simulate daemon restart: fresh connections, same on-disk history

	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	openAll()
	if err := RegisterWithMailArchive(ctx, cache, []string{mailTestPlugin}, nil, nil, archive, blobs); err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(start)
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	allocDelta := after.TotalAlloc - before.TotalAlloc
	heapDelta := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	t.Logf("reopen+RegisterWithMailArchive elapsed=%s messages=%d payload_bytes=%d total_alloc_delta=%d heap_alloc_before=%d heap_alloc_after=%d heap_delta=%d",
		elapsed, messageCount, payloadBytes, allocDelta, before.HeapAlloc, after.HeapAlloc, heapDelta)
	if allocDelta >= uint64(payloadBytes/2) {
		t.Fatalf("re-register allocated %d bytes against %d seeded payload bytes; want < half (bounded paging, not full-history payloads)", allocDelta, payloadBytes)
	}
	if got := testCount(t, cache, "chat_messages", mailTestPlugin); got != messageCount {
		t.Fatalf("projected messages=%d, want %d", got, messageCount)
	}
	msg, found, err := NewStore(cache).Message(ctx, mailTestPlugin, "w", "inbox", fmt.Sprintf("bulk-%04d", messageCount-1))
	if err != nil || !found {
		t.Fatalf("last message found=%v err=%v", found, err)
	}
	if len(msg.TextMD) < len(filler) {
		t.Fatalf("last message text shrank: %d bytes, want >= %d", len(msg.TextMD), len(filler))
	}
}
