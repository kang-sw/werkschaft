package wsmeta

import (
	"context"
	"database/sql"
)

// SessionIndexEntry is derived small mutable state. JSON blobs remain opaque;
// registrations and visibility files retain their cross-process authority.
type SessionIndexEntry struct {
	ReplyID             string
	RegistrationJSON    []byte
	Hidden              bool
	EndedAt             string
	UpdatedAt           int64
	HasBoard            bool
	CountPolicy         int
	OpenAskIDs          string
	CountUnheldAcks     int
	OpenAckIDs          string
	Resumable           bool
	Fingerprint         string
	NonLiveFingerprint  string
	LiveStoresJSON      []byte
	SnapshotUpdatedAt   int64
	SnapshotStaleAt     int64
	CachedLive          bool
	CachedSnapshotStale bool
	DirMode             uint32
	DirSize             int64
	DirMtimeNS          int64
	DirIdentity         string
}

const sessionIndexSchema = `CREATE TABLE IF NOT EXISTS session_index (
 reply_id TEXT PRIMARY KEY,
 registration_json BLOB NOT NULL,
 hidden INTEGER NOT NULL DEFAULT 0,
 ended_at TEXT NOT NULL DEFAULT '',
 updated_at INTEGER NOT NULL,
 has_board INTEGER NOT NULL DEFAULT 0,
 count_policy INTEGER NOT NULL DEFAULT 0,
 open_ask_ids TEXT NOT NULL DEFAULT '',
 resumable INTEGER NOT NULL DEFAULT 0,
 fingerprint TEXT NOT NULL DEFAULT '',
 non_live_fingerprint TEXT NOT NULL DEFAULT '',
 live_stores_json BLOB,
 snapshot_updated_at INTEGER NOT NULL DEFAULT 0,
 snapshot_stale_at INTEGER NOT NULL DEFAULT 0,
 cached_live INTEGER NOT NULL DEFAULT 0,
 cached_snapshot_stale INTEGER NOT NULL DEFAULT 0,
 dir_mode INTEGER NOT NULL DEFAULT 0,
 dir_size INTEGER NOT NULL DEFAULT 0,
 dir_mtime_ns INTEGER NOT NULL DEFAULT 0,
 dir_identity TEXT NOT NULL DEFAULT ''
)`
const sessionIndexColumns = `reply_id, registration_json, hidden, ended_at, updated_at, has_board, count_policy, open_ask_ids, resumable, fingerprint, non_live_fingerprint, live_stores_json, snapshot_updated_at, snapshot_stale_at, cached_live, cached_snapshot_stale, dir_mode, dir_size, dir_mtime_ns, dir_identity`

func loadSessionIndex(ctx context.Context, q querier, snap *Snapshot) error {
	snap.SessionIndex = make(map[string]SessionIndexEntry)
	if err := each(ctx, q, "SELECT "+sessionIndexColumns+" FROM session_index"+activeArchiveFilter, func(row scanner) error {
		var e SessionIndexEntry
		if err := row.Scan(&e.ReplyID, &e.RegistrationJSON, &e.Hidden, &e.EndedAt, &e.UpdatedAt, &e.HasBoard, &e.CountPolicy, &e.OpenAskIDs, &e.Resumable, &e.Fingerprint, &e.NonLiveFingerprint, &e.LiveStoresJSON, &e.SnapshotUpdatedAt, &e.SnapshotStaleAt, &e.CachedLive, &e.CachedSnapshotStale, &e.DirMode, &e.DirSize, &e.DirMtimeNS, &e.DirIdentity); err != nil {
			return err
		}
		snap.SessionIndex[e.ReplyID] = e
		return nil
	}); err != nil {
		return err
	}
	if err := each(ctx, q, "SELECT reply_id, count_unheld_acks, open_ack_ids FROM session_index_acks"+activeArchiveFilter, func(row scanner) error {
		var id, ids string
		var n int
		if err := row.Scan(&id, &n, &ids); err != nil {
			return err
		}
		if e, ok := snap.SessionIndex[id]; ok {
			e.CountUnheldAcks, e.OpenAckIDs = n, ids
			snap.SessionIndex[id] = e
		}
		return nil
	}); err != nil {
		return err
	}
	return each(ctx, q, "SELECT value FROM meta WHERE key = 'session_index_seeded'", func(row scanner) error {
		var value string
		if err := row.Scan(&value); err != nil {
			return err
		}
		snap.SessionIndexSeeded = value == "1"
		return nil
	})
}

// PutSessionIndex commits one meaningful index change.
func (s *Store) PutSessionIndex(ctx context.Context, entry SessionIndexEntry) error {
	return s.PutSessionIndexBatch(ctx, []SessionIndexEntry{entry}, false)
}

// PutSessionIndexBatch atomically records rows and, after a clean backfill,
// its completion marker. A crash before commit leaves the backfill retryable.
func (s *Store) PutSessionIndexBatch(ctx context.Context, entries []SessionIndexEntry, markSeeded bool) error {
	for _, e := range entries {
		if err := validReplyID(e.ReplyID); err != nil {
			return err
		}
	}
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		for _, e := range entries {
			if _, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO session_index (`+sessionIndexColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(reply_id) DO UPDATE SET registration_json = excluded.registration_json, hidden = excluded.hidden, ended_at = excluded.ended_at, updated_at = excluded.updated_at, has_board = excluded.has_board, count_policy = excluded.count_policy, open_ask_ids = excluded.open_ask_ids, resumable = excluded.resumable, fingerprint = excluded.fingerprint, non_live_fingerprint = excluded.non_live_fingerprint, live_stores_json = excluded.live_stores_json, snapshot_updated_at = excluded.snapshot_updated_at, snapshot_stale_at = excluded.snapshot_stale_at, cached_live = excluded.cached_live, cached_snapshot_stale = excluded.cached_snapshot_stale, dir_mode = excluded.dir_mode, dir_size = excluded.dir_size, dir_mtime_ns = excluded.dir_mtime_ns, dir_identity = excluded.dir_identity`, e.ReplyID, e.RegistrationJSON, e.Hidden, e.EndedAt, e.UpdatedAt, e.HasBoard, e.CountPolicy, e.OpenAskIDs, e.Resumable, e.Fingerprint, e.NonLiveFingerprint, e.LiveStoresJSON, e.SnapshotUpdatedAt, e.SnapshotStaleAt, e.CachedLive, e.CachedSnapshotStale, e.DirMode, e.DirSize, e.DirMtimeNS, e.DirIdentity); err != nil {
				return err
			}
			if _, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO session_index_acks(reply_id, count_unheld_acks, open_ack_ids) VALUES (?, ?, ?) ON CONFLICT(reply_id) DO UPDATE SET count_unheld_acks=excluded.count_unheld_acks, open_ack_ids=excluded.open_ack_ids`, e.ReplyID, e.CountUnheldAcks, e.OpenAckIDs); err != nil {
				return err
			}
		}
		if markSeeded {
			_, err := tx.ExecContext(driverCtx(ctx), "INSERT INTO meta(key, value) VALUES ('session_index_seeded', '1') ON CONFLICT(key) DO UPDATE SET value = excluded.value")
			return err
		}
		return nil
	})
}

// DeleteSessionIndex removes a stale derived row.
func (s *Store) DeleteSessionIndex(ctx context.Context, replyID string) error {
	if err := validReplyID(replyID); err != nil {
		return err
	}
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(driverCtx(ctx), "DELETE FROM session_index_acks WHERE reply_id = ?", replyID); err != nil {
			return err
		}
		_, err := tx.ExecContext(driverCtx(ctx), "DELETE FROM session_index WHERE reply_id = ?", replyID)
		return err
	})
}
