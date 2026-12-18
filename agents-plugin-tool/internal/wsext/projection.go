package wsext

import (
	"context"
	"database/sql"
	"errors"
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
