package wschat

import (
	"context"
	"database/sql"
	"strings"
)

// migrateVisibleFTS upgrades Type 4 derived history without changing the cache
// version or display columns. Persisted triggers use only built-in SQLite
// functions, so old binaries retain and execute them via CREATE IF NOT EXISTS
// (T0). The trigger definition is the durable marker, committed with the seed.
func migrateVisibleFTS(ctx context.Context, tx *sql.Tx) error {
	var definition string
	if err := tx.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type='trigger' AND name='chat_messages_ai'`).Scan(&definition); err != nil {
		return err
	}
	if strings.Contains(definition, "&#39;") {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `DROP TRIGGER chat_messages_ai; DROP TRIGGER chat_messages_ad; DROP TRIGGER chat_messages_au; DROP TABLE chat_messages_fts;`); err != nil {
		return err
	}
	start := strings.Index(projectionDDL, "CREATE VIRTUAL TABLE IF NOT EXISTS chat_messages_fts")
	end := strings.Index(projectionDDL, "CREATE TABLE IF NOT EXISTS chat_users")
	if _, err := tx.ExecContext(ctx, projectionDDL[start:end]); err != nil {
		return err
	}
	// FTS5's built-in rebuild reads escaped external content, so explicitly
	// seed with exactly the same single-pass decoding as the triggers.
	_, err := tx.ExecContext(ctx, `INSERT INTO chat_messages_fts(rowid,plain_fallback,text_md,mail_subject,attachment_names) SELECT rowid, replace(replace(replace(replace(replace(plain_fallback, '&#39;', ''''), '&#34;', '"'), '&lt;', '<'), '&gt;', '>'), '&amp;', '&'), replace(replace(replace(replace(replace(text_md, '&#39;', ''''), '&#34;', '"'), '&lt;', '<'), '&gt;', '>'), '&amp;', '&'), mail_subject, attachment_names FROM chat_messages`)
	return err
}
