package wsmeta

import (
	"context"
	"database/sql"
	"errors"
)

// PricingCatalogCache is one validated models.dev payload and its original
// fetch time. It is Type 2 state on the held metadata handle, loaded only at
// startup; neither last-check times nor unchanged responses are persisted.
type PricingCatalogCache struct {
	Payload []byte
	ETag    string
	AsOf    string
}

func (s *Store) LoadPricingCatalog(ctx context.Context) (PricingCatalogCache, bool, error) {
	var c PricingCatalogCache
	found := false
	err := s.read(ctx, func(q querier) error {
		err := q.QueryRowContext(driverCtx(ctx), `SELECT payload, etag, as_of FROM pricing_catalog WHERE id = 1`).Scan(&c.Payload, &c.ETag, &c.AsOf)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		found = err == nil
		return err
	})
	return c, found, err
}

// SavePricingCatalog commits one changed payload in a relaxed WAL transaction.
// The manager compares canonical payloads in RAM before calling this method.
func (s *Store) SavePricingCatalog(ctx context.Context, c PricingCatalogCache) error {
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO pricing_catalog(id, payload, etag, as_of) VALUES(1, ?, ?, ?)
   ON CONFLICT(id) DO UPDATE SET payload = excluded.payload, etag = excluded.etag, as_of = excluded.as_of`, c.Payload, c.ETag, c.AsOf)
		return err
	})
}
