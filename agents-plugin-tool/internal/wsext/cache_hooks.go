package wsext

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Durable pending batch-hook receipts.
//
// When a post-commit BatchHook fails in UpsertIf, the shared records stay
// committed but the caller is not acknowledged. Adapter supervisors replay
// such batches themselves, but host-originated upserts (e.g. wschat's
// synthesized sent-message row) have no supervisor replay: a same-key retry
// would otherwise find the committed shared row and report success while
// the hook's durable work (the mail-archive copy) is still missing. To make
// that debt survive retries and process restarts, UpsertIf records a small
// receipt per affected record in the existing ext-cache `meta` table (no
// schema bump: meta is a free-form key/value table, and unknown keys are
// ignored by older binaries reading this database). A successful hook run
// for a record clears its receipt, so work that already landed — including
// copies a user later trims from the archive — is never re-driven.
//
// Receipts are written and cleared while the per-plugin batch lock is held
// (see UpsertIf), and ReplayBatchHooksForRecord re-checks and clears them
// under the same lock, so a receipt can neither be lost nor double-driven
// by a concurrent same-plugin upsert. The meta writes themselves are short
// transactions on the shared connection; no other store's lock is taken
// while they run, and hooks never run under the shared mutex.

const pendingBatchHookMetaPrefix = "batch_hook_pending:v1:"

type pendingBatchHookReceipt struct {
	PluginID    string `json:"plugin_id"`
	RecordType  string `json:"record_type"`
	RecordKey   string `json:"record_key"`
	UpdatedAtMS int64  `json:"updated_at_ms"`
}

// pendingRecordKey derives the canonical ext_records key and the meta key
// for one normalized record key. The meta key is a digest of the plugin,
// record type, and canonical record key, so identity fields containing
// separators or NUL bytes cannot alias another record's receipt.
func (s *CacheStore) pendingRecordKey(pluginID, recordType string, key map[string]string) (string, string, error) {
	s.mu.Lock()
	spec, ok := s.types[recordType]
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return "", "", ErrCacheClosed
	}
	if !ok {
		return "", "", fmt.Errorf("wsext cache: unregistered record type %q", recordType)
	}
	anyKey := make(map[string]any, len(key))
	for k, v := range key {
		anyKey[k] = v
	}
	_, canon, _, err := validateAndEncodeKey(spec, anyKey)
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256([]byte(pluginID + "\x00" + recordType + "\x00" + canon))
	return canon, pendingBatchHookMetaPrefix + hex.EncodeToString(sum[:]), nil
}

func pendingBatchRecords(batch Batch) []BatchRecord {
	records := make([]BatchRecord, 0, len(batch.Records)+len(batch.Absent))
	records = append(records, batch.Records...)
	records = append(records, batch.Absent...)
	return records
}

type pendingMetaID struct {
	canon      string
	recordType string
}

func (s *CacheStore) pendingMetaKeys(pluginID string, records []BatchRecord) (map[string]pendingMetaID, error) {
	// metaKey -> canonical record identity, deduplicated.
	out := make(map[string]pendingMetaID, len(records))
	for _, rec := range records {
		canon, metaKey, err := s.pendingRecordKey(pluginID, rec.Type, rec.Key)
		if err != nil {
			return nil, err
		}
		out[metaKey] = pendingMetaID{canon: canon, recordType: rec.Type}
	}
	return out, nil
}

// recordPendingBatchHooks durably marks every record of a batch whose hook
// run failed as still needing hook work. It is best-effort durability on
// top of an already-failed upsert: the caller joins any error here onto
// the hook error it returns. The context is shielded from cancellation
// because the shared commit already landed — losing the receipt to a
// cancelled caller would silently drop the pending work.
func (s *CacheStore) recordPendingBatchHooks(ctx context.Context, pluginID string, batch Batch) error {
	records := pendingBatchRecords(batch)
	if len(records) == 0 {
		return nil
	}
	metaKeys, err := s.pendingMetaKeys(pluginID, records)
	if err != nil {
		return err
	}
	nowMs := s.opts.Now().UTC().UnixMilli()
	type row struct{ metaKey, value string }
	rows := make([]row, 0, len(metaKeys))
	for metaKey, id := range metaKeys {
		raw, err := json.Marshal(pendingBatchHookReceipt{
			PluginID: pluginID, RecordType: id.recordType, RecordKey: id.canon, UpdatedAtMS: nowMs,
		})
		if err != nil {
			return err
		}
		rows = append(rows, row{metaKey, string(raw)})
	}
	return s.WithTx(context.WithoutCancel(ctx), func(ctx context.Context, tx *sql.Tx) error {
		for _, r := range rows {
			if _, err := tx.ExecContext(ctx, `INSERT INTO meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, r.metaKey, r.value); err != nil {
				return err
			}
		}
		return nil
	})
}

// clearPendingBatchHooks removes receipts for a batch whose hooks all
// succeeded. The existence pre-check keeps the common case (no receipts)
// free of a write transaction on the shared connection.
func (s *CacheStore) clearPendingBatchHooks(ctx context.Context, pluginID string, batch Batch) error {
	records := pendingBatchRecords(batch)
	if len(records) == 0 {
		return nil
	}
	metaKeys, err := s.pendingMetaKeys(pluginID, records)
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(metaKeys))
	for metaKey := range metaKeys {
		keys = append(keys, metaKey)
	}
	existing, err := s.existingPendingMetaKeys(ctx, keys)
	if err != nil || len(existing) == 0 {
		return err
	}
	return s.deletePendingMetaKeys(context.WithoutCancel(ctx), existing)
}

func (s *CacheStore) existingPendingMetaKeys(ctx context.Context, keys []string) ([]string, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	placeholders := make([]string, len(keys))
	args := make([]any, len(keys))
	for i, k := range keys {
		placeholders[i] = "?"
		args[i] = k
	}
	query := `SELECT key FROM meta WHERE key IN (` + strings.Join(placeholders, ",") + `)`
	var found []string
	err := s.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var k string
			if err := rows.Scan(&k); err != nil {
				return err
			}
			found = append(found, k)
		}
		return rows.Err()
	})
	return found, err
}

func (s *CacheStore) deletePendingMetaKeys(ctx context.Context, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	return s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		for _, k := range keys {
			if _, err := tx.ExecContext(ctx, `DELETE FROM meta WHERE key = ?`, k); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *CacheStore) hasPendingBatchHookMeta(ctx context.Context, metaKey string) (bool, error) {
	var one int
	err := s.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT 1 FROM meta WHERE key = ?`, metaKey).Scan(&one)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// HasPendingBatchHook reports whether a previously failed post-commit hook
// run left durable work for this record. Key is the normalized record key
// (the same string fields a BatchRecord carries).
func (s *CacheStore) HasPendingBatchHook(ctx context.Context, pluginID, recordType string, key map[string]string) (bool, error) {
	_, metaKey, err := s.pendingRecordKey(pluginID, recordType, key)
	if err != nil {
		return false, err
	}
	return s.hasPendingBatchHookMeta(ctx, metaKey)
}

// ClearPendingBatchHook removes one record's pending receipt under the
// per-plugin batch lock, serialized with UpsertIf's hook phase. Callers
// use it when authoritative state outside the cache (e.g. an archive copy
// that already lives under a newer key) proves the work is superseded.
func (s *CacheStore) ClearPendingBatchHook(ctx context.Context, pluginID, recordType string, key map[string]string) error {
	_, metaKey, err := s.pendingRecordKey(pluginID, recordType, key)
	if err != nil {
		return err
	}
	pluginLock, _ := s.batchHookLock(pluginID)
	if pluginLock != nil {
		pluginLock.Lock()
		defer pluginLock.Unlock()
	}
	return s.deletePendingMetaKeys(ctx, []string{metaKey})
}

// ReplayBatchHooksForRecord re-runs the registered batch hooks for one
// record whose earlier hook run failed, if any receipt remains. It reports
// whether a receipt existed. The record handed to the hooks is rebuilt
// from the authoritative current ext_records row — never from caller
// arguments beyond the key — so a replay archives the current shared data
// (or marks a current tombstone), and a record whose shared row is gone
// entirely is dropped instead of resurrected. The whole replay is
// serialized by the same per-plugin batch lock UpsertIf holds across its
// commit and hook phase; the shared mutex is only taken for short reads
// and writes, never held across hook work or any other store's lock.
//
// With no hooks registered there is nothing to replay with: the receipt is
// left in place and (false, nil) is returned, preserving legacy behavior
// for hosts that never registered a hook.
func (s *CacheStore) ReplayBatchHooksForRecord(ctx context.Context, pluginID, recordType string, key map[string]string) (bool, error) {
	canon, metaKey, err := s.pendingRecordKey(pluginID, recordType, key)
	if err != nil {
		return false, err
	}
	pluginLock, hooks := s.batchHookLock(pluginID)
	if pluginLock != nil {
		pluginLock.Lock()
		defer pluginLock.Unlock()
	}
	pending, err := s.hasPendingBatchHookMeta(ctx, metaKey)
	if err != nil {
		return false, err
	}
	if !pending || len(hooks) == 0 {
		return false, nil
	}
	var dataJSON string
	var tombstone, updatedAt int64
	err = s.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `SELECT data_json, tombstone, updated_at FROM ext_records WHERE plugin_id = ? AND record_type = ? AND record_key = ?`, pluginID, recordType, canon).Scan(&dataJSON, &tombstone, &updatedAt)
	})
	if errors.Is(err, sql.ErrNoRows) {
		// The authoritative shared row is gone (e.g. plugin data was
		// purged). Dropping the receipt is the only move that cannot
		// resurrect stale caller-supplied contents.
		if err := s.deletePendingMetaKeys(ctx, []string{metaKey}); err != nil {
			return true, err
		}
		return true, nil
	}
	if err != nil {
		return true, err
	}
	rec := BatchRecord{Type: recordType, Key: cloneStringMap(key), Tombstone: tombstone != 0, UpdatedAt: updatedAt}
	if !rec.Tombstone {
		data, err := decodeJSONObjectWithNumbers([]byte(dataJSON))
		if err != nil {
			return true, fmt.Errorf("wsext cache: decode current record %s: %w", recordType, err)
		}
		rec.Data = data
	}
	batch := Batch{Records: []BatchRecord{rec}}
	for _, hook := range hooks {
		if err := hook.AfterUpsertBatch(ctx, pluginID, batch); err != nil {
			return true, fmt.Errorf("wsext cache: replay batch hook %s: %w", recordType, err)
		}
	}
	if err := s.deletePendingMetaKeys(ctx, []string{metaKey}); err != nil {
		return true, err
	}
	return true, nil
}
