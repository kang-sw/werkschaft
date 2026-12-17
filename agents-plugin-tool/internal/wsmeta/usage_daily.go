package wsmeta

import (
	"context"
	"database/sql"
	"strings"
)

// UsageDayMs is the width of one UTC day in milliseconds.
const UsageDayMs int64 = 24 * 60 * 60 * 1000

// FloorUTCDayStart floors positive epoch milliseconds to UTC midnight.
// Non-positive timestamps return 0.
func FloorUTCDayStart(ms int64) int64 {
	if ms <= 0 {
		return 0
	}
	return (ms / UsageDayMs) * UsageDayMs
}

// UsageProjectWorkspace retains a project's resolved workspace identity.
// An empty Workspace means the project itself until evidence resolves it.
type UsageProjectWorkspace struct {
	ProjectRoot string
	Workspace   string
	UpdatedAt   int64
}

func sanitizeUsageProjectWorkspaces(rows []UsageProjectWorkspace) []UsageProjectWorkspace {
	clean := make([]UsageProjectWorkspace, 0, len(rows))
	for _, row := range rows {
		row.ProjectRoot = strings.TrimSpace(row.ProjectRoot)
		row.Workspace = strings.TrimSpace(row.Workspace)
		row.UpdatedAt = clampNonNegative(row.UpdatedAt)
		if row.ProjectRoot != "" {
			clean = append(clean, row)
		}
	}
	return clean
}

func upsertUsageProjectWorkspaces(ctx context.Context, tx *sql.Tx, rows []UsageProjectWorkspace) error {
	if len(rows) == 0 {
		return nil
	}
	stmt, err := tx.PrepareContext(driverCtx(ctx), `INSERT INTO usage_project_workspaces(project_root, workspace, updated_at)
		VALUES (?, ?, ?) ON CONFLICT(project_root) DO UPDATE SET
			workspace = excluded.workspace,
			updated_at = MAX(usage_project_workspaces.updated_at, excluded.updated_at)
		WHERE usage_project_workspaces.workspace = '' AND excluded.workspace <> ''`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, row := range rows {
		if _, err := stmt.ExecContext(driverCtx(ctx), row.ProjectRoot, row.Workspace, row.UpdatedAt); err != nil {
			return err
		}
	}
	return nil
}

func pruneUsageProjectWorkspaces(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM usage_project_workspaces
		WHERE NOT EXISTS (SELECT 1 FROM harness_token_usage_daily h WHERE h.project_root = usage_project_workspaces.project_root)
		AND NOT EXISTS (SELECT 1 FROM werk_model_usage_daily w WHERE w.project_root = usage_project_workspaces.project_root)`)
	return err
}

// LoadUsageProjectWorkspaces reads persisted project mappings in project order.
func (s *Store) LoadUsageProjectWorkspaces(ctx context.Context) (out []UsageProjectWorkspace, err error) {
	err = s.read(ctx, func(q querier) error {
		var err error
		out, err = loadUsageProjectWorkspaces(ctx, q)
		return err
	})
	return out, err
}

func loadUsageProjectWorkspaces(ctx context.Context, q querier) ([]UsageProjectWorkspace, error) {
	rows, err := q.QueryContext(driverCtx(ctx), `SELECT project_root, workspace, updated_at FROM usage_project_workspaces ORDER BY project_root`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UsageProjectWorkspace
	for rows.Next() {
		var row UsageProjectWorkspace
		if err := rows.Scan(&row.ProjectRoot, &row.Workspace, &row.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// ReconcileUsageDaily adds caller-computed shortfalls to unattributed rows in
// one transaction. It never changes project-attributed rows or source tables.
func (s *Store) ReconcileUsageDaily(ctx context.Context, harness []HarnessTokenUsageDaily, werk []WerkModelUsageDaily) error {
	h := sanitizeHarnessTokenUsageDaily(harness, 0)
	w := sanitizeWerkModelUsageDaily(werk, 0)
	if len(h) == 0 && len(w) == 0 {
		return nil
	}
	for i := range h {
		h[i].ProjectRoot = ""
	}
	for i := range w {
		w[i].ProjectRoot = ""
	}
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		if len(w) > 0 {
			if err := s.requireImported(ctx, tx); err != nil {
				return err
			}
		}
		if err := addHarnessTokenUsageDaily(ctx, tx, h); err != nil {
			return err
		}
		return addWerkModelUsageDaily(ctx, tx, w)
	})
}

func loadHarnessTokenUsageSnapshot(ctx context.Context, q querier, snap *Snapshot) error {
	rows, err := loadHarnessTokenUsageBuckets(ctx, q, 0)
	if err != nil {
		return err
	}
	for _, row := range rows {
		snap.HarnessTokenUsageBuckets[row.Key()] = row
	}
	return nil
}

func loadUsageDailySnapshot(ctx context.Context, q querier, snap *Snapshot) error {
	harness, err := loadHarnessTokenUsageDaily(ctx, q, 0)
	if err != nil {
		return err
	}
	for _, row := range harness {
		snap.HarnessTokenUsageDaily[row.Key()] = row
	}
	werk, err := loadWerkModelUsageDaily(ctx, q, 0)
	if err != nil {
		return err
	}
	for _, row := range werk {
		snap.WerkModelUsageDaily[row.Key()] = row
	}
	workspaces, err := loadUsageProjectWorkspaces(ctx, q)
	if err != nil {
		return err
	}
	for _, row := range workspaces {
		snap.UsageProjectWorkspaces[row.ProjectRoot] = row
	}
	return nil
}
