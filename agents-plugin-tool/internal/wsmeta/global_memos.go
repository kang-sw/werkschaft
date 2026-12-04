package wsmeta

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

// AddGlobalMemo prepends one machine-global memo item without rewriting
// existing items, returning its assigned stable Position.
func (s *Store) AddGlobalMemo(ctx context.Context, m GlobalMemo) (int, error) {
	if _, err := object(m.Body); err != nil {
		return 0, fmt.Errorf("wsmeta: global memo body: %w", err)
	}
	var pos int
	err := s.write(ctx, relaxed, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		if err := tx.QueryRowContext(driverCtx(ctx), `SELECT COALESCE(MIN(position) - 1, 0) FROM global_memos`).Scan(&pos); err != nil {
			return err
		}
		_, err := tx.ExecContext(driverCtx(ctx),
			`INSERT INTO global_memos(position, memo_id, source_workspace, body_json) VALUES(?, ?, ?, ?)`,
			pos, m.ID, m.SourceWorkspace, []byte(m.Body))
		return err
	})
	return pos, err
}

// UpdateGlobalMemo updates one machine-global memo row in place without
// rewriting sibling memos or changing its original source_workspace.
func (s *Store) UpdateGlobalMemo(ctx context.Context, position int, m GlobalMemo) error {
	if _, err := object(m.Body); err != nil {
		return fmt.Errorf("wsmeta: global memo body: %w", err)
	}
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		_, err := tx.ExecContext(driverCtx(ctx),
			`UPDATE global_memos SET memo_id = ?, body_json = ? WHERE position = ?`,
			m.ID, []byte(m.Body), position)
		return err
	})
}

// DeleteGlobalMemo removes one machine-global memo row without rewriting
// sibling memos.
func (s *Store) DeleteGlobalMemo(ctx context.Context, position int) error {
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		_, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM global_memos WHERE position = ?`, position)
		return err
	})
}

// MigrateGlobalMemos performs a 1-time idempotent copy of legacy per-workspace
// memos (joined with memo_docs) into global_memos, deduplicating by memo_id
// and preserving body_json (recording source_workspace in JSON metadata when
// present and unset) while leaving memo_docs and memos untouched on disk.
// Returns the full ordered global memo slice if migration ran now, or migrated=false
// when the marker row already exists.
func (s *Store) MigrateGlobalMemos(ctx context.Context, nowMs int64) ([]GlobalMemo, bool, error) {
	var (
		out      []GlobalMemo
		migrated bool
	)
	err := s.write(ctx, relaxed, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		var done int
		err := tx.QueryRowContext(driverCtx(ctx), `SELECT 1 FROM global_memo_migration WHERE id = 1`).Scan(&done)
		if err == nil {
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}

		seen := map[string]bool{}
		var existing []GlobalMemo
		maxPos := -1
		if err := each(ctx, tx, `SELECT position, memo_id, source_workspace, body_json FROM global_memos ORDER BY position`, func(r scanner) error {
			var gm GlobalMemo
			var body []byte
			if err := r.Scan(&gm.Position, &gm.ID, &gm.SourceWorkspace, &body); err != nil {
				return err
			}
			gm.Body = body
			if len(existing) == 0 || gm.Position > maxPos {
				maxPos = gm.Position
			}
			if gm.ID != "" {
				seen[gm.ID] = true
			}
			existing = append(existing, gm)
			return nil
		}); err != nil {
			return err
		}

		type legacyRow struct {
			workspace string
			memoID    string
			body      []byte
		}
		var legacy []legacyRow
		if err := each(ctx, tx, `SELECT COALESCE(md.workspace, ''), m.memo_id, m.body_json
			FROM memos m
			LEFT JOIN memo_docs md ON md.workspace_hash = m.workspace_hash
			ORDER BY COALESCE(md.workspace, '') ASC, m.workspace_hash ASC, m.position ASC`, func(r scanner) error {
			var row legacyRow
			if err := r.Scan(&row.workspace, &row.memoID, &row.body); err != nil {
				return err
			}
			legacy = append(legacy, row)
			return nil
		}); err != nil {
			return err
		}

		out = append(out, existing...)
		nextPos := maxPos + 1
		if len(existing) == 0 {
			nextPos = 0
		}
		for _, row := range legacy {
			trimmed := bytes.TrimSpace(row.body)
			if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
				continue
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(trimmed, &fields); err != nil || fields == nil {
				continue
			}
			id := strings.TrimSpace(row.memoID)
			if id == "" {
				_ = json.Unmarshal(fields["id"], &id)
				id = strings.TrimSpace(id)
			}
			var text string
			_ = json.Unmarshal(fields["text"], &text)
			if id == "" || strings.TrimSpace(text) == "" {
				continue
			}
			if seen[id] {
				continue
			}
			seen[id] = true

			body := json.RawMessage(append([]byte(nil), trimmed...))
			if row.workspace != "" {
				if _, hasSW := fields["source_workspace"]; !hasSW {
					if wsRaw, err := json.Marshal(row.workspace); err == nil {
						fields["source_workspace"] = wsRaw
						if encoded, err := json.Marshal(fields); err == nil {
							body = encoded
						}
					}
				}
			}

			gm := GlobalMemo{
				Position:        nextPos,
				ID:              id,
				SourceWorkspace: row.workspace,
				Body:            body,
			}
			if _, err := tx.ExecContext(driverCtx(ctx),
				`INSERT INTO global_memos(position, memo_id, source_workspace, body_json) VALUES(?, ?, ?, ?)`,
				gm.Position, gm.ID, gm.SourceWorkspace, []byte(gm.Body)); err != nil {
				return err
			}
			nextPos++
			out = append(out, gm)
		}

		if _, err := tx.ExecContext(driverCtx(ctx),
			`INSERT OR IGNORE INTO global_memo_migration(id, migrated_at) VALUES(1, ?)`, nowMs); err != nil {
			return err
		}
		migrated = true
		return nil
	})
	return out, migrated, err
}
