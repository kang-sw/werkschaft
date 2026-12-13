package wsmeta

import (
	"context"
	"database/sql"
	"encoding/json"
)

// ArchiveRepair is a durable, one-shot type-2 locator scan checkpoint. Entry
// bounds a large bucket; Bucket advances only after that bucket commits.
type ArchiveRepair struct {
	Pending       bool
	Bucket, Entry string
}

func (s *Store) ArchiveRepairState(ctx context.Context) (ArchiveRepair, error) {
	var state ArchiveRepair
	err := s.archiveRead(ctx, func(q querier) error {
		return each(ctx, q, "SELECT value FROM meta WHERE key='session_archive_repair'", func(r scanner) error {
			var raw string
			if err := r.Scan(&raw); err != nil {
				return err
			}
			return json.Unmarshal([]byte(raw), &state)
		})
	})
	return state, err
}
func (s *Store) PutArchiveRepair(ctx context.Context, state ArchiveRepair, rows []CatalogRow) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return s.archiveWrite(ctx, durable, func(tx *sql.Tx) error {
		for _, r := range rows {
			if err := putCatalogTx(ctx, tx, r); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(driverCtx(ctx), "INSERT INTO meta(key,value) VALUES('session_archive_repair',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", string(raw))
		return err
	})
}
func (s *Store) RequestArchiveRepair(ctx context.Context) error {
	state, err := s.ArchiveRepairState(ctx)
	if err != nil || state.Pending {
		return err
	}
	return s.PutArchiveRepair(ctx, ArchiveRepair{Pending: true}, nil)
}
