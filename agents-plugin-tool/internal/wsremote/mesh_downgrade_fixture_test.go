package wsremote

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
)

// Snapshot every additive table, including metadata, around the older reader's
// known-column restore and positional writes. Nonempty rows prevent a vacuous
// compatibility pass when a newly introduced table was forgotten by the seed.
func meshDowngradeRows(t *testing.T, conn interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, tables ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, table := range tables {
		rows, err := conn.QueryContext(context.Background(), "SELECT * FROM "+table+" ORDER BY rowid")
		if err != nil {
			t.Fatal(err)
		}
		columns, err := rows.Columns()
		if err != nil {
			_ = rows.Close()
			t.Fatal(err)
		}
		var text strings.Builder
		for rows.Next() {
			values, destinations := make([]any, len(columns)), make([]any, len(columns))
			for i := range values {
				destinations[i] = &values[i]
			}
			if err := rows.Scan(destinations...); err != nil {
				_ = rows.Close()
				t.Fatal(err)
			}
			fmt.Fprintf(&text, "%#v\n", values)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
		if text.Len() == 0 {
			t.Fatalf("downgrade fixture has no rows in %s", table)
		}
		out[table] = text.String()
	}
	return out
}
