package wsext

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// An interrupted SQLite statement can leave an open handle on Windows even
// after Close. Remove the database explicitly, then its directory and sidecars.
func removeCacheFiles(t *testing.T, dir string) {
	t.Helper()
	if err := os.Remove(filepath.Join(dir, CacheDBName)); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
}

func checkCacheCleanup(t *testing.T, cache *CacheStore) {
	t.Helper()
	t.Cleanup(func() {
		if err := cache.Checkpoint(context.Background()); err != nil {
			t.Errorf("checkpoint: %v", err)
		}
		if err := cache.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
		removeCacheFiles(t, cache.Dir())
	})
}

func TestCacheRestoresCursorAfterBusyDeadline(t *testing.T) {
	dir := t.TempDir()
	opts := CacheOptions{CheckpointIdle: -1}
	seed, err := OpenCache(dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer seed.Close()
	if err := seed.SaveCursor(context.Background(), "demo-ext", SyncCursorSaveParams{Scope: "inbox", Cursor: "tok-v1"}); err != nil {
		t.Fatal(err)
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}

	injected := false
	cache, err := openCache(dir, opts, func(ctx context.Context, busyUntil time.Time) (context.Context, time.Time) {
		deadline, ok := ctx.Deadline()
		if !ok || ctx.Err() != nil || busyUntil.IsZero() || !deadline.After(busyUntil) {
			t.Errorf("initialization deadline = %v, err = %v, busy deadline = %v", deadline, ctx.Err(), busyUntil)
		}
		injected = true
		return ctx, time.Unix(1, 0)
	})
	if err != nil {
		t.Fatalf("open after contention window expired: %v", err)
	}
	checkCacheCleanup(t, cache)
	if !injected {
		t.Fatal("cursor hook was not called")
	}
	got, err := cache.LoadCursor("demo-ext", SyncCursorLoadParams{Scope: "inbox"})
	if err != nil || got.Cursor == nil || *got.Cursor != "tok-v1" {
		t.Fatalf("restored cursor = %+v, err = %v, want tok-v1", got, err)
	}
}

type expiredCacheInit struct {
	context.Context
	done <-chan struct{}
}

func (expiredCacheInit) Deadline() (time.Time, bool) { return time.Unix(1, 0), true }
func (c expiredCacheInit) Done() <-chan struct{}     { return c.done }
func (expiredCacheInit) Err() error                  { return context.DeadlineExceeded }

func TestCacheExpiredInitializationRejectsCursorLoad(t *testing.T) {
	dir := t.TempDir()
	cache, err := openCache(dir, CacheOptions{CheckpointIdle: -1}, func(ctx context.Context, busyUntil time.Time) (context.Context, time.Time) {
		done := make(chan struct{})
		close(done)
		return expiredCacheInit{ctx, done}, busyUntil
	})
	if cache != nil {
		cache.Close()
		t.Fatal("open returned a cache after initialization expired")
	}
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "load cursors") {
		t.Fatalf("open = %v, want deadline exceeded loading cursors", err)
	}
	removeCacheFiles(t, dir)
}

func TestStoreCancelledContextNeverReachesDriver(t *testing.T) {
	cache, err := OpenCache(t.TempDir(), CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	checkCacheCleanup(t, cache)
	writeCtx, cancelWrite := context.WithCancel(context.Background())
	defer cancelWrite()
	err = cache.WithTx(writeCtx, func(ctx context.Context, tx *sql.Tx) error {
		cancelWrite()
		_, err := tx.ExecContext(ctx, `CREATE TABLE admitted AS SELECT 42 AS value`)
		return err
	})
	if err != nil || writeCtx.Err() == nil {
		t.Fatalf("write cancelled mid-transaction: %v, caller = %v", err, writeCtx.Err())
	}

	readCtx, cancelRead := context.WithCancel(context.Background())
	defer cancelRead()
	var value int
	err = cache.WithReadTx(readCtx, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT value FROM admitted`)
		if err != nil {
			return err
		}
		defer rows.Close()
		cancelRead()
		if ctx.Err() != nil || ctx.Done() != nil {
			t.Error("read callback received a cancellable context")
		}
		for rows.Next() {
			if err := rows.Scan(&value); err != nil {
				return err
			}
		}
		return rows.Err()
	})
	if err != nil || value != 42 || readCtx.Err() == nil {
		t.Fatalf("read cancelled mid-query: value = %d, err = %v, caller = %v", value, err, readCtx.Err())
	}

	unexpected := func(context.Context, *sql.Tx) error {
		t.Error("admitted a cancelled transaction")
		return nil
	}
	if err := cache.WithTx(readCtx, unexpected); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled write = %v", err)
	}
	if err := cache.WithReadTx(readCtx, unexpected); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled read = %v", err)
	}
	if err := cache.Checkpoint(readCtx); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled checkpoint = %v", err)
	}
}

func TestCacheCancelledAdmission(t *testing.T) {
	cache, p := projectorFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	check := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%s = %v, want context.Canceled", name, err)
		}
	}
	note := fixtureNote("a", "value")
	_, err := cache.UpsertIf(ctx, "demo-ext", CacheUpsertParams{Records: []CacheUpsertRecord{note}}, func(context.Context, *sql.Tx) (bool, error) {
		t.Error("admitted a cancelled predicate")
		return true, nil
	})
	check("upsert", err)
	check("register", cache.RegisterProjector(ctx, p))
	_, err = cache.Search(ctx, SearchRequest{PluginID: "demo-ext", RecordType: note.Type})
	check("search", err)
	_, _, err = cache.GetRecord(ctx, "demo-ext", note.Type, note.Key)
	check("record", err)
	check("save cursor", cache.SaveCursor(ctx, "demo-ext", SyncCursorSaveParams{Scope: "inbox", Cursor: "new"}))
	check("record blob", cache.RecordBlobMeta(ctx, BlobMeta{BlobID: "b", PluginID: "demo-ext"}))
	_, _, err = cache.GetBlobMeta(ctx, "demo-ext", "b")
	check("get blob", err)
	check("delete blob", cache.DeleteBlobMeta(ctx, "demo-ext", "b"))
	check("delete plugin", cache.DeletePluginData(ctx, "demo-ext"))
	cursor, err := cache.LoadCursor("demo-ext", SyncCursorLoadParams{Scope: "inbox"})
	if err != nil || cursor.Cursor != nil || p.calls != 0 || len(p.events) != 0 {
		t.Fatalf("cancelled admission: cursor = %+v, err = %v, calls = %d, events = %+v", cursor, err, p.calls, p.events)
	}
}

// Cancel the caller just before each hook uses its transaction context for SQL.
type cancellingProjector struct {
	*fixtureProjector
	cancel context.CancelFunc
}

func (p *cancellingProjector) Migrate(ctx context.Context, tx *sql.Tx) error {
	p.cancel()
	return p.fixtureProjector.Migrate(ctx, tx)
}

func (p *cancellingProjector) OnUpsert(ctx context.Context, tx *sql.Tx, plugin string, r ProjectedRecord) ([]ProjectionEvent, error) {
	p.cancel()
	return p.fixtureProjector.OnUpsert(ctx, tx, plugin, r)
}

func (p *cancellingProjector) OnTombstone(ctx context.Context, tx *sql.Tx, plugin, kind string, key map[string]string, now int64) ([]ProjectionEvent, error) {
	p.cancel()
	return p.fixtureProjector.OnTombstone(ctx, tx, plugin, kind, key, now)
}

func (p *cancellingProjector) OnDeletePlugin(ctx context.Context, tx *sql.Tx, plugin string) error {
	p.cancel()
	return p.fixtureProjector.OnDeletePlugin(ctx, tx, plugin)
}

func TestProjectorCancellationInsideSQLHooks(t *testing.T) {
	cache, err := OpenCache(t.TempDir(), CacheOptions{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	checkCacheCleanup(t, cache)
	registerTestNoteType(t, cache)
	p := &cancellingProjector{fixtureProjector: &fixtureProjector{cache: cache}}
	run := func(name string, fn func(context.Context) error) {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		p.cancel = cancel
		if err := fn(ctx); err != nil || ctx.Err() != context.Canceled {
			t.Fatalf("%s: err = %v, caller = %v", name, err, ctx.Err())
		}
	}

	run("migration", func(ctx context.Context) error {
		return cache.RegisterProjector(ctx, p)
	})
	run("upsert", func(ctx context.Context) error {
		_, err := cache.Upsert(ctx, "demo-ext", CacheUpsertParams{
			Records: []CacheUpsertRecord{fixtureNote("a", "first"), fixtureNote("b", "second"), fixtureNote("c", "third")},
		})
		return err
	})
	if p.readBack != 3 || len(p.events) != 3 {
		t.Fatalf("upsert: projected = %d, events = %+v", p.readBack, p.events)
	}
	run("tombstone", func(ctx context.Context) error {
		rec := fixtureNote("a", "")
		rec.Tombstone = true
		_, err := cache.Upsert(ctx, "demo-ext", CacheUpsertParams{Records: []CacheUpsertRecord{rec}})
		return err
	})
	if p.readBack != 2 || len(p.events) != 4 || p.events[3].Kind != "tombstone" {
		t.Fatalf("tombstone: projected = %d, events = %+v", p.readBack, p.events)
	}
	run("snapshot tombstone", func(ctx context.Context) error {
		_, err := cache.Upsert(ctx, "demo-ext", CacheUpsertParams{
			Mode:    CacheUpsertModeReplaceSnapshot,
			Scope:   map[string]any{"type": "test_note", "bucket": "b"},
			Records: []CacheUpsertRecord{fixtureNote("c", "third")},
		})
		return err
	})
	if p.readBack != 1 || len(p.events) != 6 || p.events[5].Kind != "tombstone" {
		t.Fatalf("snapshot: projected = %d, events = %+v", p.readBack, p.events)
	}
	run("delete", func(ctx context.Context) error {
		return cache.DeletePluginData(ctx, "demo-ext")
	})
	var remaining int
	err = cache.WithReadTx(context.Background(), func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM projected) + (SELECT count(*) FROM ext_records)`).Scan(&remaining)
	})
	if err != nil || remaining != 0 {
		t.Fatalf("delete: remaining rows = %d, err = %v", remaining, err)
	}
}

func TestProjectorCancelledPredicateCommitsButBusyStopsReplay(t *testing.T) {
	cache, p := projectorFixture(t)
	upsert := func(records ...CacheUpsertRecord) (CacheUpsertResult, error) {
		t.Helper()
		caller, cancel := context.WithCancel(context.Background())
		defer cancel()
		res, err := cache.UpsertIf(caller, "demo-ext", CacheUpsertParams{Records: records}, func(ctx context.Context, tx *sql.Tx) (bool, error) {
			cancel()
			var count int
			err := tx.QueryRowContext(ctx, `SELECT count(*) FROM projected`).Scan(&count)
			return count < 2, err
		})
		if caller.Err() != context.Canceled {
			t.Fatal("predicate did not cancel caller")
		}
		return res, err
	}
	original := fixtureNote("a", "original")
	res, err := upsert(original)
	if err != nil || res.Applied != 1 || p.readBack != 1 || len(p.events) != 1 || p.events[0].Kind != "upsert" {
		t.Fatalf("admitted predicate: result = %+v, err = %v, projected = %d, events = %+v", res, err, p.readBack, p.events)
	}

	// Stage a tombstone event before the real busy error on the second record.
	// Neither the event nor either table change may escape the rollback.
	busy := fixtureBusy(t)
	p.fault = busy
	tombstone := original
	tombstone.Tombstone = true
	next := fixtureNote("b", "uncommitted")
	res, err = upsert(tombstone, next)
	if !errors.Is(err, context.Canceled) || !errors.Is(err, busy) || res.Applied != 0 || p.calls != 2 || len(p.events) != 1 {
		t.Fatalf("busy after cancellation: result = %+v, err = %v, calls = %d, events = %+v", res, err, p.calls, p.events)
	}
	ctx := context.Background()
	got, found, err := cache.GetRecord(ctx, "demo-ext", original.Type, original.Key)
	if err != nil || !found || got.Tombstone || got.Data["body"] != "original" {
		t.Fatalf("rolled back tombstone: record = %+v, found = %v, err = %v", got, found, err)
	}
	if _, found, err := cache.GetRecord(ctx, "demo-ext", next.Type, next.Key); err != nil || found {
		t.Fatalf("rolled back upsert: found = %v, err = %v", found, err)
	}
	var count int
	var body string
	err = cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT count(*), (SELECT body FROM projected WHERE key='a') FROM projected`).Scan(&count, &body)
	})
	if err != nil || count != 1 || body != "original" {
		t.Fatalf("projection after rollback: rows = %d, body = %q, err = %v", count, body, err)
	}
}
