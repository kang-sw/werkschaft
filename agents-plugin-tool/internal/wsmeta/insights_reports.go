package wsmeta

import (
	"context"
	"database/sql"
	"encoding/json"
)

// InsightsReportTile is a frozen, renderer-formatted gallery metric.
type InsightsReportTile struct {
	MetricKey string `json:"metric_key"`
	Label     string `json:"label"`
	Value     string `json:"value"`
}

// InsightsReport is Type 2 metadata. HTML remains a write-once Type 5 file.
// Static reports leave Harness, Model and Tokens empty.
type InsightsReport struct {
	ID            string                `json:"id"`
	Title         string                `json:"title"`
	CreatedMs     int64                 `json:"created_ms"`
	Range         string                `json:"range"`
	ScopeLabel    string                `json:"scope_label"`
	WorkspaceKeys []string              `json:"workspace_keys"`
	Preset        string                `json:"preset"`
	LLM           bool                  `json:"llm"`
	Harness       string                `json:"harness"`
	Model         string                `json:"model"`
	Tokens        *InsightsReportTokens `json:"tokens"`
	Persona       string                `json:"persona"`
	Teaser        string                `json:"teaser"`
	Metrics       []InsightsReportTile  `json:"metrics"`
	Size          int                   `json:"size"`
	SHA256        string                `json:"sha256"`
	SchemaVersion int                   `json:"schema_version"`
	CSP           string                `json:"-"`
}

type InsightsReportTokens struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
}

// The CSP is recovery metadata, not gallery prose.
type insightsReportDisk struct {
	InsightsReport
	CSP string `json:"csp"`
}

const insightsReportSchema = `CREATE TABLE IF NOT EXISTS insights_reports (
 id TEXT PRIMARY KEY, row_json TEXT NOT NULL
)`

func (s *Store) InsertInsightsReport(ctx context.Context, row InsightsReport) error {
	raw, err := json.Marshal(insightsReportDisk{row, row.CSP})
	if err != nil {
		return err
	}
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(driverCtx(ctx), "INSERT INTO insights_reports(id,row_json) VALUES (?,?)", row.ID, string(raw))
		return err
	})
}

func (s *Store) DeleteInsightsReport(ctx context.Context, id string) error {
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(driverCtx(ctx), "DELETE FROM insights_reports WHERE id=?", id)
		return err
	})
}

// LoadInsightsReports runs once at daemon startup. Gallery requests use RAM.
func (s *Store) LoadInsightsReports(ctx context.Context) ([]InsightsReport, error) {
	rows := []InsightsReport{}
	err := s.read(ctx, func(q querier) error {
		return each(ctx, q, "SELECT row_json FROM insights_reports", func(r scanner) error {
			var raw string
			if err := r.Scan(&raw); err != nil {
				return err
			}
			var v insightsReportDisk
			if err := json.Unmarshal([]byte(raw), &v); err != nil {
				return err
			}
			v.InsightsReport.CSP = v.CSP
			rows = append(rows, v.InsightsReport)
			return nil
		})
	})
	return rows, err
}
