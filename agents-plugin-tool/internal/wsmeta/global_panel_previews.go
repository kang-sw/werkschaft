package wsmeta

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

const outsidePreviewPanelKind = "preview_outside"

// OutsidePreview is the local-only mapping behind one preview_outside global
// panel. Ref is the opaque reference the panel body carries; Path and Title
// must never reach the panel row, a Snapshot or a shared projection.
type OutsidePreview struct {
	Ref   string
	Path  string
	Title string
}

// AddOutsidePreviewPanel appends a preview_outside global panel with an empty
// source workspace and stores its private mapping in the same transaction.
// bodyJSON is stored as given: the caller keeps the path and title out of it.
// Ref must be unique across mappings.
func (s *Store) AddOutsidePreviewPanel(ctx context.Context, panelID string, bodyJSON []byte, preview OutsidePreview) error {
	if strings.TrimSpace(preview.Ref) == "" {
		return fmt.Errorf("wsmeta: empty outside preview ref")
	}
	if strings.TrimSpace(preview.Path) == "" {
		return fmt.Errorf("wsmeta: empty outside preview path")
	}
	return s.addGlobalPanel(ctx, panelID, outsidePreviewPanelKind, "", bodyJSON, func(tx *sql.Tx) error {
		// An older binary may have deleted a panel of this id and left its mapping.
		if _, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM global_panel_previews WHERE panel_id = ?`, panelID); err != nil {
			return err
		}
		_, err := tx.ExecContext(driverCtx(ctx),
			`INSERT INTO global_panel_previews(panel_id, ref, path, title) VALUES(?, ?, ?, ?)`,
			panelID, preview.Ref, preview.Path, preview.Title)
		return err
	})
}

// LoadOutsidePreviews returns the private mappings keyed by panel id, for
// dashboard startup only. A mapping whose panel is missing or is not a
// preview_outside panel is left out and deleted. The caller must still check
// that a panel's ref equals the mapping's Ref before joining them.
func (s *Store) LoadOutsidePreviews(ctx context.Context) (map[string]OutsidePreview, error) {
	previews := map[string]OutsidePreview{}
	orphaned := false
	err := s.read(ctx, func(q querier) error {
		if err := s.requireImported(ctx, q); err != nil {
			return err
		}
		clear(previews)
		orphaned = false
		return each(ctx, q, `SELECT m.panel_id, m.ref, m.path, m.title, COALESCE(p.kind, '')
			FROM global_panel_previews m LEFT JOIN global_panels p ON p.panel_id = m.panel_id`, func(r scanner) error {
			var id, kind string
			var preview OutsidePreview
			if err := r.Scan(&id, &preview.Ref, &preview.Path, &preview.Title, &kind); err != nil {
				return err
			}
			if kind != outsidePreviewPanelKind {
				orphaned = true
				return nil
			}
			previews[id] = preview
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	if !orphaned {
		return previews, nil
	}
	err = s.write(ctx, relaxed, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM global_panel_previews
			WHERE panel_id NOT IN (SELECT panel_id FROM global_panels WHERE kind = ?)`, outsidePreviewPanelKind)
		return err
	})
	if err != nil {
		// The orphans are already excluded; the next startup retries the sweep.
		s.logf("wsmeta %s: sweep outside preview mappings: %v", s.path, err)
	}
	return previews, nil
}
