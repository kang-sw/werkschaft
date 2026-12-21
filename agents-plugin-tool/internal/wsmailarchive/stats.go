package wsmailarchive

import (
	"context"
	"database/sql"
)

// MailArchiveStats is the archive-wide summary behind the stats endpoint:
// resolved DB path, logical DB size, message counts, deduplicated blob
// totals, and every per-Folder backfill row. All counts are O(1) SQL
// aggregates (archive tables are indexed by scope/server_state and blob
// identity); only the per-Folder backfill metadata rows are materialized.
type MailArchiveStats struct {
	DBPath               string              `json:"db_path"`
	DBSizeBytes          int64               `json:"db_size_bytes"`
	TotalMessages        int64               `json:"total_messages"`
	DeletedOnServerCount int64               `json:"deleted_on_server_count"`
	BlobCount            int64               `json:"blob_count"`
	TotalBlobBytes       int64               `json:"total_blob_bytes"`
	DraftCount           int64               `json:"draft_count"`
	Backfill             []MailBackfillState `json:"backfill"`
}

// logicalDBSize reports page_count*page_size through any query handle (a
// transaction or the DB itself). This logical size tracks the main file
// after incremental vacuum + checkpoint and is comparable across dry-run
// previews and real trims.
func logicalDBSize(ctx context.Context, q interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}) (int64, error) {
	var pages, pageSize int64
	if err := q.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&pages); err != nil {
		return 0, err
	}
	if err := q.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&pageSize); err != nil {
		return 0, err
	}
	return pages * pageSize, nil
}

// Stats returns the archive-wide summary. The read runs in one transaction
// so counts and the backfill list are a consistent snapshot.
func (s *Store) Stats(ctx context.Context) (MailArchiveStats, error) {
	stats := MailArchiveStats{DBPath: s.Path(), DraftCount: 0, Backfill: []MailBackfillState{}}
	err := s.withTx(ctx, func(shielded context.Context, tx *sql.Tx) error {
		stats.Backfill = []MailBackfillState{}
		var err error
		if stats.DBSizeBytes, err = logicalDBSize(shielded, tx); err != nil {
			return err
		}
		if err := tx.QueryRowContext(shielded,
			`SELECT COUNT(*) FROM mail_archive_messages`).Scan(&stats.TotalMessages); err != nil {
			return err
		}
		if err := tx.QueryRowContext(shielded,
			`SELECT COUNT(*) FROM mail_archive_messages WHERE server_state = ?`,
			ServerStateDeleted).Scan(&stats.DeletedOnServerCount); err != nil {
			return err
		}
		if err := tx.QueryRowContext(shielded,
			`SELECT COUNT(*), COALESCE(SUM(size_bytes), 0) FROM mail_blobs`).
			Scan(&stats.BlobCount, &stats.TotalBlobBytes); err != nil {
			return err
		}
		if err := tx.QueryRowContext(shielded,
			`SELECT COUNT(*) FROM mail_drafts`).Scan(&stats.DraftCount); err != nil {
			return err
		}
		return listAllBackfillTx(shielded, tx, &stats.Backfill)
	})
	if err != nil {
		return MailArchiveStats{}, err
	}
	return stats, nil
}
