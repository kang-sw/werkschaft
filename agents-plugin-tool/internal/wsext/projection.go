package wsext

import (
	"context"
	"database/sql"
	"errors"
	"sync"
)

// ProjectedRecord is the merged adapter record inside the cache transaction.
type ProjectedRecord struct {
	Type      string
	Key       map[string]string
	Data      map[string]any
	UpdatedAt int64
}

// ProjectionEvent is opaque to the cache. Projectors publish committed events.
type ProjectionEvent struct {
	Kind    string
	Payload any
}

// RecordProjector maintains a consumer projection on the cache's sole handle.
// SQL hooks and transaction callbacks must not reenter CacheStore. Hooks can be
// replayed on SQLITE_BUSY; only AfterCommit may publish external side effects.
type RecordProjector interface {
	Migrate(context.Context, *sql.Tx) error
	Validate(recordType string, key map[string]string, mergedData map[string]any) error
	OnUpsert(context.Context, *sql.Tx, string, ProjectedRecord) ([]ProjectionEvent, error)
	OnTombstone(context.Context, *sql.Tx, string, string, map[string]string, int64) ([]ProjectionEvent, error)
	OnDeletePlugin(context.Context, *sql.Tx, string) error
	AfterCommit(string, []ProjectionEvent)
}

// BatchRecord is one accepted record of a committed cache/upsert batch.
// Data is the merged (delta-applied, normalized-validation) payload for
// upserts and nil for tombstones. Key is the normalized key.
// RetainedTombstoneData is the exception: it is non-nil only on a
// pending-receipt replay (CacheStore.ReplayBatchHooksForRecord) of a
// tombstoned row, where it carries that row's retained data_json. A
// tombstone that lands before a pending replay must not erase the hook
// work the receipt still owes, so the replay hands the retained payload
// to hooks explicitly instead of folding it into Data (which would make
// a tombstone indistinguishable from a live upsert). Ordinary tombstones
// — direct upserts and snapshot sweeps — always leave it nil.
type BatchRecord struct {
	Type                  string
	Key                   map[string]string
	Data                  map[string]any
	RetainedTombstoneData map[string]any
	Tombstone             bool
	UpdatedAt             int64
}

// SnapshotScope describes a replace_snapshot batch's scope prefix.
type SnapshotScope struct {
	Type  string
	Scope map[string]string
}

// Batch is the accepted outcome of one UpsertIf call, handed to batch hooks
// after the shared transaction commits but before the call returns (the
// acknowledgement an adapter supervisor may act on, e.g. to advance its
// sync cursor). Records are the applied upserts and explicit tombstones in
// submission order; Absent holds full keys swept by a replace_snapshot
// scope that were not listed in the batch. Rejected records never appear
// in Records or Absent. SnapshotListedKeys (replace_snapshot only) holds
// the normalized full key of every valid record listed in scope — including
// records later rejected for data/projector validation — so hooks can
// reconcile a replayed snapshot (whose sweep already tombstoned the
// omissions in the shared cache, leaving Absent empty) and archive-only
// rows the shared cache no longer holds against the authoritative listing.
type Batch struct {
	Records            []BatchRecord
	Absent             []BatchRecord
	Scope              *SnapshotScope
	SnapshotListedKeys []map[string]string
}

// BatchHook observes committed upsert batches. Hooks run outside the shared
// CacheStore mutex (heavy work such as streaming attachment bytes into a
// second store is safe there), serialized per plugin in commit order, and
// before projector AfterCommit events publish. A hook MUST NOT call
// CacheStore.Upsert/UpsertIf for the same plugin (the per-plugin batch lock
// is held); it may use WithTx/WithReadTx and blob/metadata reads. Returning
// an error makes UpsertIf fail after the shared commit: the caller sees no
// acknowledgement, records stay in the shared cache, and replaying the same
// batch re-runs the hook idempotently. Hooks are not invoked for projector
// Migrate replay at startup or for DeletePluginData.
type BatchHook interface {
	AfterUpsertBatch(ctx context.Context, pluginID string, batch Batch) error
}

// RegisterBatchHook adds a post-commit batch hook. Register before starting
// adapter runners; hooks run in registration order.
func (s *CacheStore) RegisterBatchHook(hook BatchHook) {
	if hook == nil {
		return
	}
	s.batchMu.Lock()
	defer s.batchMu.Unlock()
	s.batchHooks = append(s.batchHooks, hook)
}

// batchHookLock returns the per-plugin serialization lock and a hooks
// snapshot, or (nil, nil) when no hook is registered (the fast path keeps
// the pre-hook locking behavior exactly).
func (s *CacheStore) batchHookLock(pluginID string) (*sync.Mutex, []BatchHook) {
	s.batchMu.Lock()
	defer s.batchMu.Unlock()
	if len(s.batchHooks) == 0 {
		return nil, nil
	}
	hooks := append([]BatchHook(nil), s.batchHooks...)
	if s.batchLocks == nil {
		s.batchLocks = map[string]*sync.Mutex{}
	}
	lock, ok := s.batchLocks[pluginID]
	if !ok {
		lock = &sync.Mutex{}
		s.batchLocks[pluginID] = lock
	}
	return lock, hooks
}

// RegisterProjector migrates atomically before making the projector active.
// Register consumer record types and projectors before starting adapter runners.
func (s *CacheStore) RegisterProjector(ctx context.Context, projector RecordProjector) error {
	if projector == nil {
		return errors.New("wsext cache: nil projector")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrCacheClosed
	}
	if err := s.withTxLocked(ctx, false, projector.Migrate); err != nil {
		return err
	}
	s.projectors = append(s.projectors, projector)
	s.scheduleCheckpointLocked()
	return nil
}

// WithTx runs a replayable write callback on the shared EXCLUSIVE connection.
// Use the callback context for SQL so cancellation cannot interrupt a transaction.
func (s *CacheStore) WithTx(ctx context.Context, fn func(context.Context, *sql.Tx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrCacheClosed
	}
	if err := s.withTxLocked(ctx, false, fn); err != nil {
		return err
	}
	s.scheduleCheckpointLocked()
	return nil
}

// WithReadTx runs a replayable read callback on the same held connection.
// As with WithTx, use the callback context for SQL.
func (s *CacheStore) WithReadTx(ctx context.Context, fn func(context.Context, *sql.Tx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrCacheClosed
	}
	return s.withTxLocked(ctx, true, fn)
}

func (s *CacheStore) withTxLocked(ctx context.Context, readOnly bool, fn func(context.Context, *sql.Tx) error) error {
	return cacheRetry(ctx, func(ctx context.Context) error {
		tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: readOnly})
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := fn(ctx, tx); err != nil {
			return err
		}
		return tx.Commit()
	})
}
