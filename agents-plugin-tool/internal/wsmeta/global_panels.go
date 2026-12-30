package wsmeta

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
)

// AddGlobalPanel appends one machine-global pinned panel row in a single WAL
// transaction, preserving all fields in bodyJSON untouched.
func (s *Store) AddGlobalPanel(ctx context.Context, panelID, kind, sourceWorkspace string, bodyJSON []byte) error {
	return s.addGlobalPanel(ctx, panelID, kind, sourceWorkspace, bodyJSON, nil)
}

// addGlobalPanel appends the panel row and then runs also, when non-nil, in
// the same transaction.
func (s *Store) addGlobalPanel(ctx context.Context, panelID, kind, sourceWorkspace string, bodyJSON []byte, also func(tx *sql.Tx) error) error {
	if strings.TrimSpace(panelID) == "" {
		return fmt.Errorf("wsmeta: empty global panel id")
	}
	if strings.TrimSpace(kind) == "" {
		return fmt.Errorf("wsmeta: empty global panel kind")
	}
	if _, err := object(bodyJSON); err != nil {
		return fmt.Errorf("wsmeta: global panel body: %w", err)
	}
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		var pos int
		if err := tx.QueryRowContext(driverCtx(ctx), `SELECT COALESCE(MAX(position) + 1, 0) FROM global_panels`).Scan(&pos); err != nil {
			return err
		}
		_, err := tx.ExecContext(driverCtx(ctx),
			`INSERT INTO global_panels(position, panel_id, kind, source_workspace, body_json) VALUES(?, ?, ?, ?, ?)`,
			pos, panelID, kind, sourceWorkspace, bodyJSON)
		if err != nil || also == nil {
			return err
		}
		return also(tx)
	})
}

// UpdateGlobalPanel updates one machine-global pinned panel row in place by
// panelID without rewriting sibling panels. Returns os.ErrNotExist if missing.
func (s *Store) UpdateGlobalPanel(ctx context.Context, panelID, kind, sourceWorkspace string, bodyJSON []byte) error {
	if strings.TrimSpace(panelID) == "" {
		return fmt.Errorf("wsmeta: empty global panel id")
	}
	if strings.TrimSpace(kind) == "" {
		return fmt.Errorf("wsmeta: empty global panel kind")
	}
	if _, err := object(bodyJSON); err != nil {
		return fmt.Errorf("wsmeta: global panel body: %w", err)
	}
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		res, err := tx.ExecContext(driverCtx(ctx),
			`UPDATE global_panels SET kind = ?, source_workspace = ?, body_json = ? WHERE panel_id = ?`,
			kind, sourceWorkspace, bodyJSON, panelID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("wsmeta: global panel %q: %w", panelID, os.ErrNotExist)
		}
		return nil
	})
}

// DeleteGlobalPanel removes one machine-global pinned panel row by panelID,
// together with its private outside-preview mapping in the same transaction.
// Returns (false, nil) when no matching row exists.
func (s *Store) DeleteGlobalPanel(ctx context.Context, panelID string) (bool, error) {
	if strings.TrimSpace(panelID) == "" {
		return false, nil
	}
	var deleted bool
	err := s.write(ctx, relaxed, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		res, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM global_panels WHERE panel_id = ?`, panelID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		deleted = n > 0
		_, err = tx.ExecContext(driverCtx(ctx), `DELETE FROM global_panel_previews WHERE panel_id = ?`, panelID)
		return err
	})
	return deleted, err
}

// ReorderGlobalPanels rewrites the display positions of global_panels in one
// atomic transaction after validating that order is an exact permutation of
// the stored panel IDs.
func (s *Store) ReorderGlobalPanels(ctx context.Context, order []string) error {
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		existing := map[string]bool{}
		minPos := 0
		first := true
		if err := each(ctx, tx, `SELECT position, panel_id FROM global_panels ORDER BY position`, func(r scanner) error {
			var pos int
			var id string
			if err := r.Scan(&pos, &id); err != nil {
				return err
			}
			if first || pos < minPos {
				minPos = pos
				first = false
			}
			existing[id] = true
			return nil
		}); err != nil {
			return err
		}
		if len(order) != len(existing) {
			return fmt.Errorf("wsmeta: global panel reorder length mismatch (%d vs %d)", len(order), len(existing))
		}
		seen := make(map[string]bool, len(order))
		for _, id := range order {
			if !existing[id] {
				return fmt.Errorf("wsmeta: global panel reorder unknown id %q", id)
			}
			if seen[id] {
				return fmt.Errorf("wsmeta: global panel reorder duplicate id %q", id)
			}
			seen[id] = true
		}
		if len(order) == 0 {
			return nil
		}
		// Two-phase position update avoids PRIMARY KEY collisions in place.
		tempBase := minPos
		if tempBase > 0 {
			tempBase = 0
		}
		for i, id := range order {
			if _, err := tx.ExecContext(driverCtx(ctx), `UPDATE global_panels SET position = ? WHERE panel_id = ?`, tempBase-1-i, id); err != nil {
				return err
			}
		}
		for i, id := range order {
			if _, err := tx.ExecContext(driverCtx(ctx), `UPDATE global_panels SET position = ? WHERE panel_id = ?`, i, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// AddGlobalLaunchPreset appends one machine-global saved launcher preset row
// in a single WAL transaction, preserving all fields in bodyJSON untouched.
func (s *Store) AddGlobalLaunchPreset(ctx context.Context, presetID, kind string, bodyJSON []byte) error {
	if strings.TrimSpace(presetID) == "" {
		return fmt.Errorf("wsmeta: empty global launch preset id")
	}
	if strings.TrimSpace(kind) == "" {
		return fmt.Errorf("wsmeta: empty global launch preset kind")
	}
	if _, err := object(bodyJSON); err != nil {
		return fmt.Errorf("wsmeta: global launch preset body: %w", err)
	}
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		var pos int
		if err := tx.QueryRowContext(driverCtx(ctx), `SELECT COALESCE(MAX(position) + 1, 0) FROM global_launch_presets`).Scan(&pos); err != nil {
			return err
		}
		_, err := tx.ExecContext(driverCtx(ctx),
			`INSERT INTO global_launch_presets(position, preset_id, kind, body_json) VALUES(?, ?, ?, ?)`,
			pos, presetID, kind, bodyJSON)
		return err
	})
}

// DeleteGlobalLaunchPreset removes one machine-global saved launcher preset
// row by presetID. Returns (false, nil) when no matching row exists.
func (s *Store) DeleteGlobalLaunchPreset(ctx context.Context, presetID string) (bool, error) {
	if strings.TrimSpace(presetID) == "" {
		return false, nil
	}
	var deleted bool
	err := s.write(ctx, relaxed, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		res, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM global_launch_presets WHERE preset_id = ?`, presetID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		deleted = n > 0
		return nil
	})
	return deleted, err
}
