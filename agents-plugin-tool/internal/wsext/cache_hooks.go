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

// Durable pending batch-hook receipts (pre-commit intent).
//
// A BatchHook runs after the shared ext-record transaction commits, but
// before UpsertIf acknowledges the batch. Some hook work has no supervisor
// replay: host-originated upserts (e.g. wschat's synthesized sent-message
// row) are followed by same-key shortcuts that treat the committed shared
// row as complete. If the hook then fails — or the process dies before it
// runs — that shortcut would report success while the hook's durable work
// (the mail-archive copy) is missing.
//
// To close both gaps, a hook may opt individual records into a pending
// receipt via BatchHookPendingClassifier. UpsertIf writes the receipt
// inside the shared ext-record transaction, before tx.Commit, so the
// intent and the record become durable atomically: a crash at any point
// during the hook phase leaves the receipt behind, and a concurrent
// same-plugin caller serialized on the per-plugin batch lock observes it
// (ReplayBatchHooksForRecord re-checks under that lock). Receipts live in
// the existing ext-cache `meta` table (no schema bump: meta is free-form
// key/value and unknown keys are ignored by older binaries). After all
// hooks succeed, UpsertIf clears exactly the receipts it wrote, shielded
// from caller cancellation; a clear failure surfaces as an error and the
// idempotent replay path re-drives the hook. Records a hook does not opt
// in — ordinary chat, incoming sync, snapshot sweeps — never touch the
// receipt machinery at all, and keep relying on supervisor replay.

const pendingBatchHookMetaPrefix = "batch_hook_pending:v1:"

type pendingBatchHookReceipt struct {
	PluginID    string `json:"plugin_id"`
	RecordType  string `json:"record_type"`
	RecordKey   string `json:"record_key"`
	UpdatedAtMS int64  `json:"updated_at_ms"`
}

// BatchHookPendingClassifier is an optional interface a BatchHook may
// implement to opt individual records into durable pre-commit pending
// receipts (see the file comment). UpsertIf calls it inside the shared
// transaction, after the batch's records are applied and before commit,
// with the CacheStore mutex held.
//
// The classifier must be a pure, fast classification: it may inspect the
// record and read through the supplied tx (same transaction), but it must
// never call other stores or adapters, reenter CacheStore, or block. On
// any internal lookup error it should return false, falling back to the
// legacy supervisor-replay behavior for that record.
type BatchHookPendingClassifier interface {
	BatchHookNeedsPendingReceipt(ctx context.Context, tx *sql.Tx, pluginID string, rec BatchRecord) bool
}

func pendingClassifiers(hooks []BatchHook) []BatchHookPendingClassifier {
	var out []BatchHookPendingClassifier
	for _, h := range hooks {
		if c, ok := h.(BatchHookPendingClassifier); ok {
			out = append(out, c)
		}
	}
	return out
}

// pendingMetaKeyFor derives the meta key for one canonical record key.
// The digest covers plugin, record type, and the canonical key bytes, so
// identity fields containing separators or NUL bytes cannot alias another
// record's receipt. It is pure: callers inside the shared transaction
// (mutex held) must not re-acquire s.mu to compute it.
func pendingMetaKeyFor(pluginID, recordType, canon string) string {
	sum := sha256.Sum256([]byte(pluginID + "\x00" + recordType + "\x00" + canon))
	return pendingBatchHookMetaPrefix + hex.EncodeToString(sum[:])
}

// pendingRecordKey derives the canonical ext_records key and the meta key
// for one normalized record key.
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
	return canon, pendingMetaKeyFor(pluginID, recordType, canon), nil
}

// insertPendingReceiptTx writes one record's intent receipt inside the
// caller's shared transaction. The caller holds s.mu; this helper must
// only use tx.
func insertPendingReceiptTx(ctx context.Context, tx *sql.Tx, pluginID, recordType, canon string, nowMs int64) (string, error) {
	metaKey := pendingMetaKeyFor(pluginID, recordType, canon)
	raw, err := json.Marshal(pendingBatchHookReceipt{
		PluginID: pluginID, RecordType: recordType, RecordKey: canon, UpdatedAtMS: nowMs,
	})
	if err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, metaKey, string(raw)); err != nil {
		return "", err
	}
	return metaKey, nil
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

// clearPendingMetaKeys removes receipts after their hook work succeeded.
// The context is shielded from cancellation: the hook work already landed
// in another store, and losing the clear to a cancelled caller would leave
// a stale receipt that re-drives idempotent work on a later retry. Errors
// surface to the caller rather than being swallowed.
func (s *CacheStore) clearPendingMetaKeys(ctx context.Context, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	return s.deletePendingMetaKeys(context.WithoutCancel(ctx), keys)
}

func escapeLikeLiteral(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// deletePendingReceiptsForPluginTx removes every pending receipt owned by
// pluginID inside the caller's transaction (DeletePluginData), so an
// uninstall/reinstall cannot orphan receipts pointing at purged records.
// The scan is bounded by the receipt prefix; receipts exist only for
// opted-in records, and the plugin match rides the receipt's own JSON.
func deletePendingReceiptsForPluginTx(ctx context.Context, tx *sql.Tx, pluginID string) error {
	pattern := escapeLikeLiteral(pendingBatchHookMetaPrefix) + "%"
	_, err := tx.ExecContext(ctx, `DELETE FROM meta WHERE key LIKE ? ESCAPE '\' AND json_extract(value, '$.plugin_id') = ?`, pattern, pluginID)
	return err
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

// HasPendingBatchHook reports whether a record carries a durable
// pre-commit intent receipt whose hook work has not yet succeeded. Key is
// the normalized record key (the same string fields a BatchRecord carries).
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
// The delete is shielded from cancellation and its error surfaces.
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
	return s.clearPendingMetaKeys(ctx, []string{metaKey})
}

// ReplayBatchHooksForRecord re-runs the registered batch hooks for one
// record whose intent receipt remains, if any. It reports whether a
// receipt existed. The record handed to the hooks is rebuilt from the
// authoritative current ext_records row — never from caller arguments
// beyond the key — so a replay archives the current shared data (or
// marks a current tombstone), and a record whose shared row is gone
// entirely is dropped instead of resurrected. A tombstoned row's retained
// data_json rides along as BatchRecord.RetainedTombstoneData (Data stays
// nil): a server tombstone or snapshot sweep that landed while the
// receipt was outstanding must not discard the payload the receipt still
// owes a hook, but hooks still see a tombstone, never a live upsert.
// The whole replay is serialized by the
// same per-plugin batch lock UpsertIf holds across its commit and hook
// phase: while the original hook is still running, replay waits for it
// and then re-checks the receipt, so a concurrent caller can neither
// bypass nor double-drive the hook. The shared mutex is only taken for
// short reads and writes, never held across hook work or any other
// store's lock. The receipt is cleared only after every hook succeeds,
// shielded from cancellation, and a clear failure surfaces as an error.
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
		if err := s.clearPendingMetaKeys(ctx, []string{metaKey}); err != nil {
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
	} else if data, err := decodeJSONObjectWithNumbers([]byte(dataJSON)); err == nil {
		// Retained payload of a tombstoned row (tombstone upserts only
		// flip tombstone/indexed_text/updated_at, so data_json survives).
		// An undecodable payload degrades to an ordinary tombstone replay
		// rather than wedging the receipt forever; nothing archivable
		// could be recovered from it either way.
		rec.RetainedTombstoneData = data
	}
	batch := Batch{Records: []BatchRecord{rec}}
	for _, hook := range hooks {
		if err := hook.AfterUpsertBatch(ctx, pluginID, batch); err != nil {
			return true, fmt.Errorf("wsext cache: replay batch hook %s: %w", recordType, err)
		}
	}
	if err := s.clearPendingMetaKeys(ctx, []string{metaKey}); err != nil {
		return true, err
	}
	return true, nil
}
