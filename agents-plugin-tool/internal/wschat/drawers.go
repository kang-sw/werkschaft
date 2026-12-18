package wschat

import (
	"context"
	"database/sql"
	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wsext"
	"strings"
)

type Drawer struct {
	DrawerID       string `json:"drawer_id"`
	PluginID       string `json:"plugin_id"`
	Domain         string `json:"domain"`
	WorkspaceExtID string `json:"workspace_ext_id"`
	Label          string `json:"label"`
	Icon           string `json:"icon"`
	Accent         string `json:"accent"`
	SortOrder      int64  `json:"sort_order"`
	Hidden         bool   `json:"hidden"`
	CreatedAtMS    int64  `json:"created_at_ms"`
	UpdatedAtMS    int64  `json:"updated_at_ms"`
}
type DrawerPatch struct {
	Label     *string `json:"label,omitempty"`
	Accent    *string `json:"accent,omitempty"`
	SortOrder *int64  `json:"sort_order,omitempty"`
	Hidden    *bool   `json:"hidden,omitempty"`
}

func validAccent(v string) bool {
	return v == "" || v == "blue" || v == "green" || v == "amber" || v == "purple" || v == "teal"
}
func (s *Service) CreateDrawer(ctx context.Context, d Drawer) (Drawer, error) {
	if err := wsext.ValidatePluginID(d.PluginID); err != nil {
		return d, invalid(err.Error())
	}
	if d.Domain != "chat" && d.Domain != "mail" || strings.TrimSpace(d.Label) == "" || !validAccent(d.Accent) {
		return d, invalid("invalid drawer domain, label or accent")
	}
	if s.runtime != nil {
		snap, ok := s.runtime.Snapshot(d.PluginID)
		if ok && snap.Enabled && snap.Running && snap.Capabilities != nil {
			c, err := ParseCapabilities(snap.Capabilities, snap.Limits)
			if err != nil {
				return d, err
			}
			if !c[d.Domain] {
				return d, invalid("domain not supported by this plugin")
			}
		}
	}
	d.DrawerID = "drawer_" + uuid.NewString()
	d.CreatedAtMS = s.opts.Now().UnixMilli()
	d.UpdatedAtMS = d.CreatedAtMS
	err := s.cache.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO chat_drawers(drawer_id,plugin_id,domain,workspace_ext_id,label,icon,accent,sort_order,hidden,created_at_ms,updated_at_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, d.DrawerID, d.PluginID, d.Domain, d.WorkspaceExtID, d.Label, d.Icon, d.Accent, d.SortOrder, d.Hidden, d.CreatedAtMS, d.UpdatedAtMS)
		return err
	})
	if err == nil {
		s.publish(d.PluginID, "drawer.changed", d)
	}
	return d, err
}
func (s *Service) Drawers(ctx context.Context) ([]Drawer, error) {
	result := []Drawer{}
	err := s.cache.WithReadTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		result = result[:0]
		rows, err := tx.QueryContext(ctx, `SELECT drawer_id,plugin_id,domain,workspace_ext_id,label,icon,accent,sort_order,hidden,created_at_ms,updated_at_ms FROM chat_drawers ORDER BY hidden,sort_order,created_at_ms,drawer_id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var d Drawer
			if err := rows.Scan(&d.DrawerID, &d.PluginID, &d.Domain, &d.WorkspaceExtID, &d.Label, &d.Icon, &d.Accent, &d.SortOrder, &d.Hidden, &d.CreatedAtMS, &d.UpdatedAtMS); err != nil {
				return err
			}
			result = append(result, d)
		}
		return rows.Err()
	})
	return result, err
}
func (s *Service) UpdateDrawer(ctx context.Context, id string, p DrawerPatch) error {
	if p.Label != nil && strings.TrimSpace(*p.Label) == "" || p.Accent != nil && !validAccent(*p.Accent) {
		return invalid("invalid drawer label or accent")
	}
	var plugin string
	err := s.cache.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT plugin_id FROM chat_drawers WHERE drawer_id=?`, id).Scan(&plugin); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE chat_drawers SET label=coalesce(?,label),accent=coalesce(?,accent),sort_order=coalesce(?,sort_order),hidden=coalesce(?,hidden),updated_at_ms=? WHERE drawer_id=?`, p.Label, p.Accent, p.SortOrder, p.Hidden, s.opts.Now().UnixMilli(), id)
		return err
	})
	if err == nil {
		s.publish(plugin, "drawer.changed", map[string]any{"drawer_id": id})
	}
	return err
}
func (s *Service) DeleteDrawer(ctx context.Context, id string) error {
	var plugin string
	err := s.cache.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT plugin_id FROM chat_drawers WHERE drawer_id=?`, id).Scan(&plugin); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM chat_drawers WHERE drawer_id=?`, id)
		return err
	})
	if err == nil {
		s.publish(plugin, "drawer.changed", map[string]any{"drawer_id": id})
	}
	return err
}
