package wsext

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wssqlite"
)

func registerTestNoteType(t *testing.T, cache *CacheStore) {
	t.Helper()
	err := cache.RegisterRecordType(RecordTypeSpec{
		Name:                "test_note",
		KeyFields:           []string{"bucket", "note_id"},
		Columns:             []string{"title", "body", "reactions", "pinned"},
		IndexedFields:       []string{"title", "body"},
		SnapshotScopeFields: []string{"bucket"},
	})
	if err != nil {
		t.Fatalf("RegisterRecordType: %v", err)
	}
}

func TestCacheOpenWALNewerSchemaAndCursorRestart(t *testing.T) {
	stateDir := t.TempDir()
	cache, err := OpenCache(stateDir, CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatalf("OpenCache: %v", err)
	}
	if cache.Path() != filepath.Join(stateDir, CacheDBName) {
		t.Fatalf("cache path = %q, want %q", cache.Path(), filepath.Join(stateDir, CacheDBName))
	}

	// Single held connection + WAL + EXCLUSIVE locking.
	if got := cache.db.Stats().MaxOpenConnections; got != 1 {
		t.Fatalf("MaxOpenConnections = %d, want 1", got)
	}
	var journalMode, lockingMode string
	if err := cache.db.QueryRow(`PRAGMA journal_mode`).Scan(&journalMode); err != nil {
		t.Fatal(err)
	}
	if strings.ToLower(journalMode) != "wal" {
		t.Fatalf("journal_mode = %q, want wal", journalMode)
	}
	if err := cache.db.QueryRow(`PRAGMA locking_mode`).Scan(&lockingMode); err != nil {
		t.Fatal(err)
	}
	if strings.ToLower(lockingMode) != "exclusive" {
		t.Fatalf("locking_mode = %q, want exclusive", lockingMode)
	}

	// Save sync cursor, verify in-memory read, close (simulate daemon restart), reopen, load cursor.
	ctx := context.Background()
	if err := cache.SaveCursor(ctx, "demo-ext", SyncCursorSaveParams{Scope: "inbox", Cursor: "tok-v1"}); err != nil {
		t.Fatalf("SaveCursor: %v", err)
	}
	// Repeat identical save is a no-op.
	if err := cache.SaveCursor(ctx, "demo-ext", SyncCursorSaveParams{Scope: "inbox", Cursor: "tok-v1"}); err != nil {
		t.Fatalf("repeat SaveCursor: %v", err)
	}
	loaded, err := cache.LoadCursor("demo-ext", SyncCursorLoadParams{Scope: "inbox"})
	if err != nil || loaded.Cursor == nil || *loaded.Cursor != "tok-v1" {
		t.Fatalf("LoadCursor before restart = (%+v, %v), want tok-v1", loaded, err)
	}
	absent, err := cache.LoadCursor("demo-ext", SyncCursorLoadParams{Scope: "missing"})
	if err != nil || absent.Cursor != nil {
		t.Fatalf("LoadCursor missing = (%+v, %v), want nil", absent, err)
	}
	if err := cache.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := OpenCache(stateDir, CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatalf("reopen OpenCache: %v", err)
	}
	loaded2, err := reopened.LoadCursor("demo-ext", SyncCursorLoadParams{Scope: "inbox"})
	if err != nil || loaded2.Cursor == nil || *loaded2.Cursor != "tok-v1" {
		t.Fatalf("LoadCursor after restart = (%+v, %v), want tok-v1", loaded2, err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatalf("Close reopened: %v", err)
	}

	// Bump meta.schema_version to 99 and verify OpenCache refuses with ErrCacheNewerSchema.
	rawDB, err := sql.Open("sqlite", wssqlite.FileURI(filepath.Join(stateDir, CacheDBName)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.Exec(`UPDATE meta SET value = '99' WHERE key = 'schema_version'`); err != nil {
		_ = rawDB.Close()
		t.Fatal(err)
	}
	_ = rawDB.Close()

	if _, err := OpenCache(stateDir, CacheOptions{CheckpointIdle: -1}); !errors.Is(err, ErrCacheNewerSchema) {
		t.Fatalf("OpenCache on newer schema = %v, want ErrCacheNewerSchema", err)
	}
}

func TestCacheRegistryUpsertSnapshotTombstoneAndFTS5Search(t *testing.T) {
	stateDir := t.TempDir()
	cache, err := OpenCache(stateDir, CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatalf("OpenCache: %v", err)
	}
	defer cache.Close()
	registerTestNoteType(t, cache)

	ctx := context.Background()

	// Mixed batch: valid records + unregistered type + missing key field + unknown column.
	// Invalid records reject only themselves; valid records apply.
	res, err := cache.Upsert(ctx, "notes-ext", CacheUpsertParams{
		Mode: CacheUpsertModeDelta,
		Records: []CacheUpsertRecord{
			{
				Type: "test_note",
				Key:  map[string]any{"bucket": "b1", "note_id": "n1"},
				Data: map[string]any{"title": "Alpha launch", "body": "quarterly roadmap review", "reactions": []any{"+1", "eyes"}, "pinned": true},
			},
			{
				Type: "unregistered_kind",
				Key:  map[string]any{"id": "x"},
				Data: map[string]any{"text": "nope"},
			},
			{
				Type: "test_note",
				Key:  map[string]any{"bucket": "b1"}, // missing note_id
				Data: map[string]any{"title": "bad"},
			},
			{
				Type: "test_note",
				Key:  map[string]any{"bucket": "b1", "note_id": "n2"},
				Data: map[string]any{"title": "Beta sync", "body": "offline cache compaction", "reactions": []any{"heart"}},
			},
			{
				Type: "test_note",
				Key:  map[string]any{"bucket": "b2", "note_id": "n3"},
				Data: map[string]any{"title": "Other bucket", "body": "quarterly budget"},
			},
			{
				Type: "test_note",
				Key:  map[string]any{"bucket": "b1", "note_id": "n4"},
				Data: map[string]any{"unknown_col": "nope"},
			},
		},
	})
	if err != nil {
		t.Fatalf("Upsert mixed: %v", err)
	}
	if res.Applied != 3 {
		t.Fatalf("Applied = %d, want 3", res.Applied)
	}
	if len(res.Rejected) != 3 {
		t.Fatalf("Rejected = %+v, want 3 rejections", res.Rejected)
	}
	wantIdx := []int{1, 2, 5}
	for i, rej := range res.Rejected {
		if rej.Index != wantIdx[i] || rej.Code != JSONRPCInvalidParams {
			t.Fatalf("Rejected[%d] = %+v, want index %d code %d", i, rej, wantIdx[i], JSONRPCInvalidParams)
		}
	}

	// Whole-field replacement for reactions[] in delta mode while preserving untouched fields.
	_, err = cache.Upsert(ctx, "notes-ext", CacheUpsertParams{
		Mode: CacheUpsertModeDelta,
		Records: []CacheUpsertRecord{
			{
				Type: "test_note",
				Key:  map[string]any{"bucket": "b1", "note_id": "n1"},
				Data: map[string]any{"reactions": []any{"rocket"}},
			},
		},
	})
	if err != nil {
		t.Fatalf("delta reaction replace: %v", err)
	}
	rec, ok, err := cache.GetRecord(ctx, "notes-ext", "test_note", map[string]any{"bucket": "b1", "note_id": "n1"})
	if err != nil || !ok {
		t.Fatalf("GetRecord n1 = (%v, %v)", ok, err)
	}
	if rec.Data["title"] != "Alpha launch" {
		t.Fatalf("delta lost untouched title: %#v", rec.Data)
	}
	rx, _ := rec.Data["reactions"].([]any)
	if len(rx) != 1 || rx[0] != "rocket" {
		t.Fatalf("reactions not replaced whole: %#v", rec.Data["reactions"])
	}

	// FTS5 Search finds records by registered indexed fields and supports filters.
	sr, err := cache.Search(ctx, SearchRequest{
		PluginID:   "notes-ext",
		RecordType: "test_note",
		Query:      "quarterly",
	})
	if err != nil {
		t.Fatalf("Search quarterly: %v", err)
	}
	if len(sr.Records) != 2 {
		t.Fatalf("Search quarterly got %d records, want 2: %+v", len(sr.Records), sr.Records)
	}
	srFiltered, err := cache.Search(ctx, SearchRequest{
		PluginID:   "notes-ext",
		RecordType: "test_note",
		Query:      "quarterly",
		Filters:    map[string]any{"bucket": "b1"},
	})
	if err != nil || len(srFiltered.Records) != 1 || srFiltered.Records[0].Key["note_id"] != "n1" {
		t.Fatalf("Search filtered = (%+v, %v), want only n1", srFiltered, err)
	}

	// replace_snapshot with scope={"type":"test_note","bucket":"b1"} listing only n1:
	// n2 (under b1) must be tombstoned, while n3 (under b2) must stay live!
	snapRes, err := cache.Upsert(ctx, "notes-ext", CacheUpsertParams{
		Mode:  CacheUpsertModeReplaceSnapshot,
		Scope: map[string]any{"type": "test_note", "bucket": "b1"},
		Records: []CacheUpsertRecord{
			{
				Type: "test_note",
				Key:  map[string]any{"bucket": "b1", "note_id": "n1"},
				Data: map[string]any{"title": "Alpha launch v2", "body": "quarterly roadmap review"},
			},
		},
	})
	if err != nil || snapRes.Applied != 1 {
		t.Fatalf("replace_snapshot = (%+v, %v)", snapRes, err)
	}

	n2, ok, err := cache.GetRecord(ctx, "notes-ext", "test_note", map[string]any{"bucket": "b1", "note_id": "n2"})
	if err != nil || !ok || !n2.Tombstone {
		t.Fatalf("n2 after replace_snapshot = (ok=%v, tomb=%v, err=%v), want tombstoned", ok, n2.Tombstone, err)
	}
	n3, ok, err := cache.GetRecord(ctx, "notes-ext", "test_note", map[string]any{"bucket": "b2", "note_id": "n3"})
	if err != nil || !ok || n3.Tombstone {
		t.Fatalf("n3 (other bucket) after replace_snapshot = (ok=%v, tomb=%v, err=%v), want live", ok, n3.Tombstone, err)
	}
	// Tombstoned n2 must not show up in FTS5 search.
	srCompaction, err := cache.Search(ctx, SearchRequest{
		PluginID:   "notes-ext",
		RecordType: "test_note",
		Query:      "compaction",
	})
	if err != nil || len(srCompaction.Records) != 0 {
		t.Fatalf("tombstoned record still matched FTS5: %+v, err=%v", srCompaction.Records, err)
	}

	// Concurrent Upsert + Search stress test on the single held connection.
	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				_, uErr := cache.Upsert(ctx, "notes-ext", CacheUpsertParams{
					Mode: CacheUpsertModeDelta,
					Records: []CacheUpsertRecord{{
						Type: "test_note",
						Key:  map[string]any{"bucket": "conc", "note_id": fmt.Sprintf("g%d-%d", id, i)},
						Data: map[string]any{"title": "Concurrent", "body": fmt.Sprintf("worker-%d-item-%d", id, i)},
					}},
				})
				if uErr != nil {
					t.Errorf("concurrent upsert: %v", uErr)
				}
				if _, sErr := cache.Search(ctx, SearchRequest{
					PluginID:   "notes-ext",
					RecordType: "test_note",
					Query:      "Concurrent",
					Limit:      5,
				}); sErr != nil {
					t.Errorf("concurrent search: %v", sErr)
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestEphemeralBusTTLClampingExpiryAndZeroWALGrowth(t *testing.T) {
	stateDir := t.TempDir()
	cache, err := OpenCache(stateDir, CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatalf("OpenCache: %v", err)
	}
	defer cache.Close()
	if err := cache.Checkpoint(context.Background()); err != nil {
		t.Fatalf("initial Checkpoint: %v", err)
	}

	walPath := cache.Path() + "-wal"
	walSize := func() int64 {
		info, err := os.Stat(walPath)
		if err != nil {
			return 0
		}
		return info.Size()
	}
	beforeWAL := walSize()

	now := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	bus := NewEphemeralBus(func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	})

	var received atomic.Int32
	unsub := bus.Subscribe(func(ev EphemeralEvent) {
		received.Add(1)
	})
	defer unsub()

	// Burst of 200 ephemeral events with extreme TTLs (0, 50ms -> 1s, 999999ms -> 5m).
	for i := 0; i < 200; i++ {
		kind := EphemeralKindTyping
		ttl := int64(50) // clamps to 1s
		if i%3 == 1 {
			kind = EphemeralKindPresence
			ttl = 0 // defaults to 30s
		} else if i%3 == 2 {
			kind = EphemeralKindReadCursorLive
			ttl = 600_000 // clamps to 5m
		}
		ev, err := bus.Publish("chat-ext", EphemeralEventParams{
			Kind:      kind,
			ConvID:    fmt.Sprintf("c-%d", i%5),
			ExtUserID: fmt.Sprintf("u-%d", i%3),
			TTLMs:     ttl,
			Data:      map[string]any{"seq": i},
		})
		if err != nil {
			t.Fatalf("Publish %d: %v", i, err)
		}
		if kind == EphemeralKindTyping && ev.TTLMs != MinEphemeralTTL.Milliseconds() {
			t.Fatalf("typing TTL = %d, want clamped %d", ev.TTLMs, MinEphemeralTTL.Milliseconds())
		}
		if kind == EphemeralKindPresence && ev.TTLMs != DefaultEphemeralTTL.Milliseconds() {
			t.Fatalf("presence TTL = %d, want default %d", ev.TTLMs, DefaultEphemeralTTL.Milliseconds())
		}
		if kind == EphemeralKindReadCursorLive && ev.TTLMs != MaxEphemeralTTL.Milliseconds() {
			t.Fatalf("read_cursor_live TTL = %d, want clamped %d", ev.TTLMs, MaxEphemeralTTL.Milliseconds())
		}
	}
	if received.Load() != 200 {
		t.Fatalf("subscriber received %d events, want 200", received.Load())
	}

	// Strictly zero -wal growth!
	if afterWAL := walSize(); afterWAL != beforeWAL {
		t.Fatalf("event/ephemeral burst grew -wal from %d to %d bytes", beforeWAL, afterWAL)
	}

	// Advance clock by 2s -> typing (1s) expired, presence (30s) and read_cursor_live (5m) still live.
	mu.Lock()
	now = now.Add(2 * time.Second)
	mu.Unlock()
	active := bus.Active("chat-ext")
	for _, ev := range active {
		if ev.Kind == EphemeralKindTyping {
			t.Fatalf("typing event should have expired after 2s: %+v", ev)
		}
	}
	if len(active) == 0 {
		t.Fatal("expected presence and read_cursor_live events to still be active")
	}

	// Advance past 5m -> all expired.
	mu.Lock()
	now = now.Add(5 * time.Minute)
	mu.Unlock()
	if rem := bus.Active("chat-ext"); len(rem) != 0 {
		t.Fatalf("expected all ephemeral events expired after 5m, got %d", len(rem))
	}
}

func TestBlobStorePrepareCommitVerifyAbortAndTTLSweep(t *testing.T) {
	stateDir := t.TempDir()
	cache, err := OpenCache(stateDir, CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatalf("OpenCache: %v", err)
	}
	defer cache.Close()

	now := time.Date(2026, 12, 1, 16, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	clock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	blobs, err := NewBlobStore(stateDir, BlobStoreOptions{
		Cache:        cache,
		MaxSizeBytes: 1024,
		StagingTTL:   15 * time.Minute,
		Now:          clock,
	})
	if err != nil {
		t.Fatalf("NewBlobStore: %v", err)
	}
	ctx := context.Background()

	// 1. Oversize size_hint refused upfront with ATTACHMENT_TOO_LARGE.
	if _, err := blobs.Prepare("media-ext", BlobPrepareParams{
		ExtRef:   "att-big",
		Mime:     "image/png",
		SizeHint: 2048,
		Purpose:  BlobPurposeFull,
	}, 0); err == nil {
		t.Fatal("expected oversize size_hint refusal")
	} else if extErr, ok := ParseExtError(err); !ok || extErr.Code != ErrCodeAttachmentTooLarge || extErr.MaxAttachmentBytes != 1024 {
		t.Fatalf("oversize prepare err = %v (ext=%+v), want ATTACHMENT_TOO_LARGE max=1024", err, extErr)
	}

	// 2. Valid prepare + write + commit with hostile original filename (never touches disk path!).
	hostileName := `../../CON:evil*name?"<>|.png`
	prep, err := blobs.Prepare("media-ext", BlobPrepareParams{
		ExtRef:   "att-1",
		Mime:     "image/png",
		SizeHint: 12,
		Filename: hostileName,
		Purpose:  BlobPurposeChallenge,
	}, 0)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	payload := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 1, 2, 3, 4}
	if err := os.WriteFile(prep.Path, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	commitRes, err := blobs.Commit(ctx, "media-ext", BlobCommitParams{
		BlobToken: prep.BlobToken,
		SHA256:    hex.EncodeToString(sum[:]),
		SizeBytes: int64(len(payload)),
	})
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if err := ValidateBlobID(commitRes.BlobID); err != nil {
		t.Fatalf("invalid committed blob_id %q: %v", commitRes.BlobID, err)
	}
	meta, committedPath, err := blobs.OpenBlob(ctx, "media-ext", commitRes.BlobID)
	if err != nil {
		t.Fatalf("OpenBlob: %v", err)
	}
	if meta.Filename != hostileName || meta.Mime != "image/png" || meta.SizeBytes != int64(len(payload)) {
		t.Fatalf("committed meta = %+v, want original filename in SQLite", meta)
	}
	wantDir := filepath.Join(stateDir, BlobDirName, "media-ext")
	if filepath.Dir(committedPath) != wantDir || filepath.Base(committedPath) != commitRes.BlobID {
		t.Fatalf("committed path = %q, want %q/<opaque blob_id>", committedPath, wantDir)
	}
	// Staging file was renamed away.
	if _, err := os.Stat(prep.Path); !os.IsNotExist(err) {
		t.Fatalf("staging file still exists after commit: %v", err)
	}

	// 3. Wrong sha256 refused and staging file deleted.
	prepBadHash, err := blobs.Prepare("media-ext", BlobPrepareParams{ExtRef: "att-bad", Mime: "application/octet-stream", SizeHint: 5}, 0)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(prepBadHash.Path, []byte("hello"), 0o600)
	if _, err := blobs.Commit(ctx, "media-ext", BlobCommitParams{
		BlobToken: prepBadHash.BlobToken,
		SHA256:    strings.Repeat("0", 64),
		SizeBytes: 5,
	}); err == nil {
		t.Fatal("expected sha256 mismatch refusal")
	}
	if _, err := os.Stat(prepBadHash.Path); !os.IsNotExist(err) {
		t.Fatalf("bad-hash staging file not cleaned up: %v", err)
	}

	// 4. Oversize write past max_size_bytes refused on commit and cleaned up.
	prepOver, err := blobs.Prepare("media-ext", BlobPrepareParams{ExtRef: "att-over", Mime: "application/octet-stream", SizeHint: 10}, 0)
	if err != nil {
		t.Fatal(err)
	}
	overBytes := make([]byte, 2000)
	_ = os.WriteFile(prepOver.Path, overBytes, 0o600)
	overSum := sha256.Sum256(overBytes)
	if _, err := blobs.Commit(ctx, "media-ext", BlobCommitParams{
		BlobToken: prepOver.BlobToken,
		SHA256:    hex.EncodeToString(overSum[:]),
		SizeBytes: int64(len(overBytes)),
	}); err == nil {
		t.Fatal("expected oversize commit refusal")
	} else if extErr, ok := ParseExtError(err); !ok || extErr.Code != ErrCodeAttachmentTooLarge {
		t.Fatalf("oversize commit err = %v, want ATTACHMENT_TOO_LARGE", err)
	}
	if _, err := os.Stat(prepOver.Path); !os.IsNotExist(err) {
		t.Fatalf("oversize staging file not cleaned up: %v", err)
	}

	// 5. Abort removes staging file immediately.
	prepAbort, err := blobs.Prepare("media-ext", BlobPrepareParams{ExtRef: "att-abort", Mime: "text/plain", SizeHint: 3}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := blobs.Abort("media-ext", BlobAbortParams{BlobToken: prepAbort.BlobToken}); err != nil {
		t.Fatalf("Abort: %v", err)
	}
	if _, err := os.Stat(prepAbort.Path); !os.IsNotExist(err) {
		t.Fatalf("aborted staging file still exists: %v", err)
	}

	// 6. Abandoned staging slot is swept after staging TTL (15m).
	prepStale, err := blobs.Prepare("media-ext", BlobPrepareParams{ExtRef: "att-stale", Mime: "text/plain", SizeHint: 3}, 0)
	if err != nil {
		t.Fatal(err)
	}
	clockMu.Lock()
	now = now.Add(16 * time.Minute)
	clockMu.Unlock()
	if swept := blobs.SweepExpired(); swept < 1 {
		t.Fatalf("SweepExpired = %d, want >= 1", swept)
	}
	if _, err := os.Stat(prepStale.Path); !os.IsNotExist(err) {
		t.Fatalf("stale staging file survived SweepExpired: %v", err)
	}
}

func TestSupervisorPhase3EndToEndSyncCacheEphemeralAndBlobFetchDedup(t *testing.T) {
	pyExe, pyPrefix, err := ResolvePython(runtime.GOOS, os.Getenv, exec.LookPath)
	if err != nil {
		t.Skipf("python3 unavailable in test environment: %v", err)
	}
	_ = pyExe
	_ = pyPrefix

	stateDir := t.TempDir()
	cache, err := OpenCache(stateDir, CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatalf("OpenCache: %v", err)
	}
	defer cache.Close()
	registerTestNoteType(t, cache)

	blobs, err := NewBlobStore(stateDir, BlobStoreOptions{Cache: cache})
	if err != nil {
		t.Fatalf("NewBlobStore: %v", err)
	}
	bus := NewEphemeralBus(nil)

	stateStore := NewStateStore(filepath.Join(stateDir, StateFileName))
	pluginDir := t.TempDir()
	adapterScript := `
import hashlib, json, os, sys, threading, time

write_lock = threading.Lock()
pending = {}
next_id = 1
fetch_count = 0
sync_started = False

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
    global fetch_count, sync_started
    mid = msg.get("id")
    method = msg.get("method")
    params = msg.get("params") or {}
    if method == "ext/initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {
            "protocol": "ws-ext/v1",
            "capabilities": ["sync_push", "sync_backfill"],
            "limits": {"max_attachment_bytes": 1048576},
            "auth_state": "authenticated",
        }})
    elif method == "ext/ping":
        send({"jsonrpc": "2.0", "id": mid, "result": {}})
    elif method == "ext/shutdown":
        send({"jsonrpc": "2.0", "id": mid, "result": {}})
    elif method == "sync/start":
        sync_started = True
        kinds = ["typing", "presence", "read_cursor_live"]
        for i in range(50):
            send({"jsonrpc": "2.0", "method": "event/ephemeral", "params": {
                "kind": kinds[i % 3],
                "conv_id": f"c{i % 5}",
                "ext_user_id": f"u{i}",
                "ttl_ms": 5000,
                "data": {"seq": i},
            }})
        send({"jsonrpc": "2.0", "id": mid, "result": {}})
    elif method == "sync/stop":
        sync_started = False
        send({"jsonrpc": "2.0", "id": mid, "result": {}})
    elif method == "sync/now":
        call_host("sync/cursor_save", {"scope": "main", "cursor": "cur-42"})
        loaded = call_host("sync/cursor_load", {"scope": "main"})
        call_host("cache/upsert", {
            "mode": "delta",
            "records": [{
                "type": "test_note",
                "key": {"bucket": "sync", "note_id": "m1"},
                "data": {"title": params.get("workspace_id", "omitted"), "body": "cursor=" + str((loaded or {}).get("result", {}).get("cursor"))}
            }]
        })
        send({"jsonrpc": "2.0", "id": mid, "result": {}})
    elif method == "history/fetch":
        call_host("cache/upsert", {
            "mode": "delta",
            "records": [{
                "type": "test_note",
                "key": {"bucket": params.get("conversation_ext_id", "c1"), "note_id": "hist-1"},
                "data": {"title": params.get("workspace_id", "omitted"), "body": "older history item"}
            }]
        })
        send({"jsonrpc": "2.0", "id": mid, "result": {"next_cursor": "page-2", "fetched": 1}})
    elif method == "blob/fetch":
        fetch_count += 1
        time.sleep(0.15)
        data = b"\x89PNG\r\n\x1a\npayload-" + params.get("ext_ref", "").encode("utf-8")
        prep = call_host("blob/prepare", {
            "ext_ref": params.get("ext_ref", ""),
            "mime": "image/png",
            "size_hint": len(data),
            "filename": "photo.png",
            "purpose": params.get("purpose", "full"),
        })["result"]
        with open(prep["path"], "wb") as f:
            f.write(data)
        sha = hashlib.sha256(data).hexdigest()
        comm = call_host("blob/commit", {
            "blob_token": prep["blob_token"],
            "sha256": sha,
            "size_bytes": len(data),
        })["result"]
        send({"jsonrpc": "2.0", "id": mid, "result": {"blob_id": comm["blob_id"]}})
    elif method == "test/fetch_count":
        send({"jsonrpc": "2.0", "id": mid, "result": {"count": fetch_count}})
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
	if err := os.WriteFile(filepath.Join(pluginDir, "adapter.py"), []byte(adapterScript), 0o644); err != nil {
		t.Fatal(err)
	}

	sup, err := NewSupervisor(SupervisorOptions{
		StateStore: stateStore,
		Cache:      cache,
		Blobs:      blobs,
		Ephemeral:  bus,
		PythonResolver: func() (string, []string, error) {
			return pyExe, pyPrefix, nil
		},
	})
	if err != nil {
		t.Fatalf("NewSupervisor: %v", err)
	}
	defer sup.Close(context.Background())

	if _, err := sup.Register(PluginSpec{
		ID:                "sync-ext",
		Dir:               pluginDir,
		Runtime:           RuntimePython,
		Entrypoint:        "adapter.py",
		RunMode:           RunModeOnDemand,
		TrustConsentValid: true,
	}, true); err != nil {
		t.Fatalf("Register: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Outbound sync lifecycle + real Supervisor-wired 50-event ephemeral burst with zero WAL growth.
	// Establish a clean checkpointed baseline on ext-cache.sqlite first.
	if err := cache.Checkpoint(ctx); err != nil {
		t.Fatalf("baseline Checkpoint: %v", err)
	}
	walPath := cache.Path() + "-wal"
	walSize := func() int64 {
		info, err := os.Stat(walPath)
		if err != nil {
			return 0
		}
		return info.Size()
	}
	walBeforeBurst := walSize()

	const burstCount = 50
	ephCh := make(chan EphemeralEvent, burstCount)
	unsub := bus.Subscribe(func(ev EphemeralEvent) {
		ephCh <- ev
	})
	defer unsub()

	if err := sup.SyncStart(ctx, "sync-ext"); err != nil {
		t.Fatalf("SyncStart: %v", err)
	}
	for i := 0; i < burstCount; i++ {
		select {
		case <-ephCh:
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for event/ephemeral burst (%d/%d received)", i, burstCount)
		}
	}
	if active := bus.Active("sync-ext"); len(active) != burstCount {
		t.Fatalf("ephemeral active count = %d, want %d", len(active), burstCount)
	}
	if walAfterBurst := walSize(); walAfterBurst != walBeforeBurst {
		t.Fatalf("Supervisor event/ephemeral burst grew -wal: before=%d after=%d", walBeforeBurst, walAfterBurst)
	}

	if err := sup.SyncNow(ctx, "sync-ext", "", "workspace-1"); err != nil {
		t.Fatalf("SyncNow: %v", err)
	}
	sr, err := cache.Search(ctx, SearchRequest{PluginID: "sync-ext", RecordType: "test_note", Query: "cur-42"})
	if err != nil || len(sr.Records) != 1 {
		t.Fatalf("Search synced cursor record = (%+v, %v), want 1 hit", sr.Records, err)
	}

	hf, err := sup.HistoryFetch(ctx, "sync-ext", HistoryFetchParams{
		WorkspaceID:       "workspace-2",
		ConversationExtID: "c1",
		Limit:             20,
		Direction:         "older",
	})
	if err != nil || hf.Fetched != 1 || hf.NextCursor == nil || *hf.NextCursor != "page-2" {
		t.Fatalf("HistoryFetch = (%+v, %v), want fetched=1 next_cursor=page-2", hf, err)
	}

	for _, workspace := range []string{"workspace-1", "workspace-2"} {
		res, err := cache.Search(ctx, SearchRequest{PluginID: "sync-ext", RecordType: "test_note", Filters: map[string]any{"title": workspace}})
		if err != nil || len(res.Records) != 1 {
			t.Fatalf("core wrapper workspace %s: %+v %v", workspace, res, err)
		}
	}

	if err := sup.SyncStop(ctx, "sync-ext"); err != nil {
		t.Fatalf("SyncStop: %v", err)
	}

	// Concurrent BlobFetch dedup: two simultaneous calls for the same ext_ref reach the adapter ONCE.
	var wg sync.WaitGroup
	results := make([]BlobFetchResult, 2)
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = sup.BlobFetch(ctx, "sync-ext", "ref-dedup-1", BlobPurposeThumbnail)
		}(i)
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("concurrent BlobFetch errs = (%v, %v)", errs[0], errs[1])
	}
	if results[0].BlobID == "" || results[0].BlobID != results[1].BlobID {
		t.Fatalf("concurrent BlobFetch returned differing IDs: %+v vs %+v", results[0], results[1])
	}
	var countRes struct {
		Count int `json:"count"`
	}
	if err := sup.Call(ctx, "sync-ext", "test/fetch_count", map[string]any{}, &countRes); err != nil {
		t.Fatalf("test/fetch_count: %v", err)
	}
	if countRes.Count != 1 {
		t.Fatalf("adapter blob/fetch invoked %d times, want 1 (in-flight dedup)", countRes.Count)
	}
	meta, blobPath, err := blobs.OpenBlob(ctx, "sync-ext", results[0].BlobID)
	if err != nil || meta.Filename != "photo.png" {
		t.Fatalf("OpenBlob after BlobFetch = (meta=%+v, path=%q, err=%v)", meta, blobPath, err)
	}
}
