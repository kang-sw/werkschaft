package wsmeta

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

// SessionGCRecords reads common protection records and durable membership for
// at most 64 candidate IDs. Missing IDs are omitted. Holder cursors only overlay
// holder_seq, which GC does not use, so they are deliberately not loaded.
// Any error invalidates both results; callers must fail closed.
func (s *Store) SessionGCRecords(ctx context.Context, ids []string) (map[string]json.RawMessage, map[string]bool, error) {
	if len(ids) > 64 {
		return nil, nil, fmt.Errorf("wsmeta: session GC batch exceeds 64 IDs")
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		if err := validReplyID(id); err != nil {
			return nil, nil, err
		}
		args[i] = id
	}
	type parts struct {
		snapshot []byte
		deltas   [][]byte
	}
	var records map[string]*parts
	var durableIDs map[string]bool
	err := s.read(ctx, func(q querier) error {
		// A busy retry must discard every partial result of its previous attempt.
		records = make(map[string]*parts)
		durableIDs = make(map[string]bool)
		if err := s.requireImported(ctx, q); err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		in := "(" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ")"
		readRows := func(query string, scan func(scanner) error) error {
			rows, err := q.QueryContext(ctx, query, args...)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				if err := scan(rows); err != nil {
					return err
				}
			}
			if err := rows.Err(); err != nil {
				return err
			}
			return rows.Close()
		}
		if err := readRows("SELECT reply_id, snapshot_json FROM agent_records WHERE reply_id IN "+in, func(row scanner) error {
			var id string
			p := &parts{}
			if err := row.Scan(&id, &p.snapshot); err != nil {
				return err
			}
			records[id] = p
			return nil
		}); err != nil {
			return err
		}
		if err := readRows("SELECT reply_id, patch_json FROM agent_record_deltas WHERE reply_id IN "+in+" ORDER BY reply_id, seq", func(row scanner) error {
			var id string
			var delta []byte
			if err := row.Scan(&id, &delta); err != nil {
				return err
			}
			if p := records[id]; p != nil {
				p.deltas = append(p.deltas, delta)
			}
			return nil
		}); err != nil {
			return err
		}
		return readRows("SELECT reply_id FROM durable_agent_records WHERE reply_id IN "+in, func(row scanner) error {
			var id string
			if err := row.Scan(&id); err != nil {
				return err
			}
			durableIDs[id] = true
			return nil
		})
	})
	if err != nil {
		return nil, nil, err
	}
	out := make(map[string]json.RawMessage, len(records))
	// Decode and merge after releasing the shared metadata connection lock.
	for id, p := range records {
		raw := p.snapshot
		if len(p.deltas) != 0 {
			raw, err = mergeRecord(p.snapshot, p.deltas, nil)
		} else {
			_, err = object(raw)
		}
		if err != nil {
			return nil, nil, fmt.Errorf("wsmeta: session GC record %s: %w", id, err)
		}
		out[id] = raw
	}
	return out, durableIDs, nil
}

// SessionGCChildPage uses an ephemeral discovery cursor, never expiry authority.
func (s *Store) SessionGCChildPage(ctx context.Context, after int64) (ids []string, next int64, err error) {
	err = s.archiveRead(ctx, func(q querier) error {
		ids, next = nil, 0
		rows, err := q.QueryContext(driverCtx(ctx), "SELECT rowid,reply_id,expiry_class FROM session_archive_catalog INDEXED BY session_archive_catalog_location WHERE location='hot' AND rowid>? ORDER BY rowid LIMIT 64", after)
		if err != nil {
			return err
		}
		defer rows.Close()
		count := 0
		var last int64
		for rows.Next() {
			var id, class string
			if err := rows.Scan(&last, &id, &class); err != nil {
				return err
			}
			count++
			if class == "closed_subagent" {
				ids = append(ids, id)
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if count == 64 {
			next = last
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return ids, next, nil
}

// Recheck mutable Type 2 metadata inside the destructive transaction.
const childExpiryProof = `reply_id=? AND location IN ('hot','pending-hot','archive') AND expiry_class='closed_subagent'
 AND expiry_basis_at>0 AND expiry_basis_at<=? AND promoted_at<=?
 AND unread_mail=0 AND open_asks=0 AND open_acks=0
 AND NOT EXISTS (SELECT 1 FROM durable_agent_records d WHERE d.reply_id=session_archive_catalog.reply_id)
 AND NOT EXISTS (SELECT 1 FROM session_archive_intents i WHERE i.reply_id=session_archive_catalog.reply_id)`

// ConfirmChildExpiry retains the verified maximum while SQL protections hold
// and the common record remains present. It never inserts a proof.
func (s *Store) ConfirmChildExpiry(ctx context.Context, id string, basis int64) (bool, error) {
	return s.childExpiry(ctx, id, basis, false)
}

// ReleaseChildExpiry deletes proof and archive metadata for an expired gone
// worker while its common record remains absent.
func (s *Store) ReleaseChildExpiry(ctx context.Context, id string, basis int64) (bool, error) {
	return s.childExpiry(ctx, id, basis, true)
}

// ChildExpiryReleaseEntry is one member of an atomic child-group release.
// Child members delete a closed_subagent proof; retired_leads delete their
// retired_lead row after the same intake checks as ExpireCommit.
type ChildExpiryReleaseEntry struct {
	ReplyID string
	Basis   int64
	Child   bool
}

// ReleaseChildExpiryGroup atomically removes every member of a proven gone
// child group and its expiry marks. Any failed proof rolls the whole group back.
func (s *Store) ReleaseChildExpiryGroup(ctx context.Context, entries []ChildExpiryReleaseEntry) (bool, error) {
	if len(entries) == 0 {
		return false, nil
	}
	ids := make([]string, 0, len(entries))
	for _, e := range entries {
		if err := validReplyID(e.ReplyID); err != nil {
			return false, err
		}
		if e.Basis <= 0 {
			return false, fmt.Errorf("wsmeta: child expiry basis must be positive")
		}
		ids = append(ids, e.ReplyID)
	}
	affected := false
	err := s.archiveWrite(ctx, durable, func(tx *sql.Tx) error {
		affected = false
		for _, e := range entries {
			if e.Child {
				res, err := tx.ExecContext(driverCtx(ctx),
					"DELETE FROM session_archive_catalog WHERE "+childExpiryProof+" AND NOT EXISTS (SELECT 1 FROM agent_records r WHERE r.reply_id=session_archive_catalog.reply_id)",
					e.ReplyID, e.Basis, e.Basis)
				if err != nil {
					return err
				}
				n, err := res.RowsAffected()
				if err != nil {
					return err
				}
				if n != 1 {
					return errArchiveUnchanged
				}
				continue
			}
			var intents int
			if err := tx.QueryRowContext(driverCtx(ctx), "SELECT count(*) FROM session_archive_intents WHERE reply_id = ?", e.ReplyID).Scan(&intents); err != nil {
				return err
			}
			if intents > 0 {
				return fmt.Errorf("%w: %s", ErrIntentPending, e.ReplyID)
			}
			res, err := tx.ExecContext(driverCtx(ctx),
				"DELETE FROM session_archive_catalog WHERE reply_id=? AND location IN ('hot','pending-hot','archive') AND expiry_class='retired_lead' AND expiry_basis_at>0 AND expiry_basis_at<=? AND promoted_at<=? AND unread_mail=0 AND open_asks=0 AND open_acks=0 AND NOT EXISTS (SELECT 1 FROM durable_agent_records d WHERE d.reply_id=session_archive_catalog.reply_id) AND NOT EXISTS (SELECT 1 FROM agent_records r WHERE r.reply_id=session_archive_catalog.reply_id)",
				e.ReplyID, e.Basis, e.Basis)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n != 1 {
				return errArchiveUnchanged
			}
		}
		if err := deleteArchiveIDsTx(ctx, tx, ids,
			"session_layout_shadow",
			"session_archive_intents",
			"session_index_acks",
			"session_index",
			"session_archive_hot_due",
			"session_archive_expiry",
		); err != nil {
			return err
		}
		affected = true
		return nil
	})
	return affected && err == nil, err
}

func (s *Store) childExpiry(ctx context.Context, id string, basis int64, release bool) (bool, error) {
	if err := validReplyID(id); err != nil {
		return false, err
	}
	if basis <= 0 {
		return false, fmt.Errorf("wsmeta: child expiry basis must be positive")
	}
	affected := false
	err := s.archiveWrite(ctx, relaxed, func(tx *sql.Tx) error {
		affected = false
		query := "UPDATE session_archive_catalog SET expiry_basis_at=MAX(expiry_basis_at,?) WHERE " + childExpiryProof + " AND EXISTS (SELECT 1 FROM agent_records r WHERE r.reply_id=session_archive_catalog.reply_id)"
		args := []any{basis, id, basis, basis}
		if release {
			query = "DELETE FROM session_archive_catalog WHERE " + childExpiryProof + " AND NOT EXISTS (SELECT 1 FROM agent_records r WHERE r.reply_id=session_archive_catalog.reply_id)"
			args = []any{id, basis, basis}
		}
		result, err := tx.ExecContext(driverCtx(ctx), query, args...)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		affected = n > 0
		if !affected {
			return errArchiveUnchanged
		}
		if release {
			return deleteArchiveIDsTx(ctx, tx, []string{id}, "session_layout_shadow", "session_archive_intents", "session_index_acks", "session_index", "session_archive_hot_due", "session_archive_expiry")
		}
		return nil
	})
	return affected && err == nil, err
}
