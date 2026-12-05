package wsconvidx

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wslive"
)

// KeywordCount is an aggregate FTS hit count per session/workspace/UTC hour.
// It contains no conversation text. Callers cache these off interactive paths.
type KeywordCount struct {
	SessionID string
	Workspace string
	HourStart int64
	Count     int64
}

// UserKeywordCounts counts every matching user entry in the half-open window.
// Unlike Search it has no display-result cap, so a chart cannot silently count
// only the newest fifty matches. The keyword is a literal FTS phrase, never an
// expression supplied by an agent or browser. SQLite's retained index defines
// coverage; absent/deleted index history is not reconstructed here.
func (s *Store) UserKeywordCounts(ctx context.Context, keyword string, since, until int64) ([]KeywordCount, error) {
	if strings.TrimSpace(keyword) == "" {
		return nil, fmt.Errorf("keyword is required")
	}
	expr := `"` + strings.ReplaceAll(keyword, `"`, `""`) + `"`
	counts := []KeywordCount{}
	err := s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		counts = counts[:0]
		rows, err := db.QueryContext(ctx, `
   SELECT e.session_id,e.workspace,(e.ts / 3600000) * 3600000,COUNT(*)
   FROM conv_entries_fts
   JOIN conv_entries e ON e.rowid=conv_entries_fts.rowid
   WHERE conv_entries_fts MATCH ? AND e.kind=? AND e.ts>=? AND e.ts<?
   GROUP BY e.session_id,e.workspace,(e.ts / 3600000)`, expr, wslive.RingUser, since, until)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c KeywordCount
			if err = rows.Scan(&c.SessionID, &c.Workspace, &c.HourStart, &c.Count); err != nil {
				return err
			}
			counts = append(counts, c)
		}
		return rows.Err()
	})
	return counts, err
}
