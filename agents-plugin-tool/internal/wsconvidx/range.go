package wsconvidx

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// MaxRangeLimit bounds one SearchRange page.
const MaxRangeLimit = 200

// RangeParams configures Store.SearchRange: one session's entries in entry_id
// (= ring stamp = chronological) order between exclusive entry_id bounds, with
// an optional FTS query. It is the keyset-paged sibling of Search for callers
// that merge the ring with another ordered source.
type RangeParams struct {
	SessionID    string
	Query        string // optional; empty selects every entry passing the filters
	Kinds        []string
	ExcludeKinds []string
	SinceMs      int64
	UntilMs      int64
	AfterID      string // exclusive lower entry_id bound
	BeforeID     string // exclusive upper entry_id bound
	Ascending    bool   // oldest first; default newest first
	Limit        int
}

// RangeHit is one entry returned by SearchRange with its indexed display text
// (bounded by MaxEntryBytes at index time).
type RangeHit struct {
	EntryID   string
	Kind      string
	TS        int64
	Text      string
	Bytes     int
	Truncated bool
}

// SearchRange returns at most Limit entries of one session in entry_id order.
func (s *Store) SearchRange(ctx context.Context, p RangeParams) ([]RangeHit, error) {
	if p.SessionID == "" {
		return nil, fmt.Errorf("session_id is required")
	}
	limit := p.Limit
	if limit <= 0 {
		limit = DefaultSearchLimit
	}
	if limit > MaxRangeLimit {
		limit = MaxRangeLimit
	}
	raw := strings.TrimSpace(p.Query)
	if raw == "" {
		return s.runRangeQuery(ctx, "", p, limit)
	}
	expr := buildFTSQuery(raw)
	if expr == "" {
		return []RangeHit{}, nil
	}
	hits, err := s.runRangeQuery(ctx, expr, p, limit)
	if err != nil && isFTSSyntaxError(err) {
		fallback := quoteAllTokensFTS(raw)
		if fallback == "" {
			return []RangeHit{}, nil
		}
		hits, err = s.runRangeQuery(ctx, fallback, p, limit)
	}
	return hits, err
}

func (s *Store) runRangeQuery(ctx context.Context, ftsExpr string, p RangeParams, limit int) ([]RangeHit, error) {
	var where []string
	var args []any
	from := `conv_entries e`
	if ftsExpr != "" {
		from = `conv_entries_fts JOIN conv_entries e ON e.rowid = conv_entries_fts.rowid`
		where = append(where, `conv_entries_fts MATCH ?`)
		args = append(args, ftsExpr)
	}
	where = append(where, `e.session_id = ?`)
	args = append(args, p.SessionID)
	in := func(col string, not bool, vals []string) {
		if len(vals) == 0 {
			return
		}
		ph := strings.Repeat("?,", len(vals))
		op := "IN"
		if not {
			op = "NOT IN"
		}
		where = append(where, fmt.Sprintf(`%s %s (%s)`, col, op, ph[:len(ph)-1]))
		for _, v := range vals {
			args = append(args, v)
		}
	}
	in(`e.kind`, false, p.Kinds)
	in(`e.kind`, true, p.ExcludeKinds)
	if p.SinceMs > 0 {
		where = append(where, `e.ts >= ?`)
		args = append(args, p.SinceMs)
	}
	if p.UntilMs > 0 {
		where = append(where, `e.ts <= ?`)
		args = append(args, p.UntilMs)
	}
	if p.AfterID != "" {
		where = append(where, `e.entry_id > ?`)
		args = append(args, p.AfterID)
	}
	if p.BeforeID != "" {
		where = append(where, `e.entry_id < ?`)
		args = append(args, p.BeforeID)
	}
	dir := `DESC`
	if p.Ascending {
		dir = `ASC`
	}
	sqlStr := fmt.Sprintf(`
		SELECT e.entry_id, e.kind, e.ts, e.text, e.full_bytes, e.truncated
		FROM %s
		WHERE %s
		ORDER BY e.entry_id %s
		LIMIT ?`, from, strings.Join(where, " AND "), dir)
	args = append(args, limit)
	hits := []RangeHit{}
	err := s.read(ctx, func(ctx context.Context, db *sql.DB) error {
		hits = hits[:0]
		rows, err := db.QueryContext(ctx, sqlStr, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var h RangeHit
			var text string
			var trunc int
			if err := rows.Scan(&h.EntryID, &h.Kind, &h.TS, &text, &h.Bytes, &trunc); err != nil {
				return err
			}
			h.Text = displayIndexedText(h.Kind, text)
			h.Truncated = trunc != 0
			hits = append(hits, h)
		}
		return rows.Err()
	})
	return hits, err
}
