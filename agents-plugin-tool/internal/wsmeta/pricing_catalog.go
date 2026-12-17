package wsmeta

import (
	"context"
	"database/sql"
	"errors"
)

// PricingCatalogCache is one validated models.dev or OpenRouter payload and
// its original fetch time. It is Type 2 state on the held metadata handle,
// loaded only at startup; neither last-check times nor unchanged responses are
// persisted.
type PricingCatalogCache struct {
	Payload []byte
	ETag    string
	AsOf    string
}

const (
	pricingCatalogTable           = "pricing_catalog"
	openRouterPricingCatalogTable = "openrouter_pricing_catalog"
)

func (s *Store) LoadPricingCatalog(ctx context.Context) (PricingCatalogCache, bool, error) {
	return s.loadPricingCatalog(ctx, pricingCatalogTable)
}

func (s *Store) SavePricingCatalog(ctx context.Context, c PricingCatalogCache) error {
	return s.savePricingCatalog(ctx, pricingCatalogTable, c)
}

// LoadOpenRouterPricingCatalog loads the OpenRouter fallback catalog cache
// from its independent additive schema-1 table.
func (s *Store) LoadOpenRouterPricingCatalog(ctx context.Context) (PricingCatalogCache, bool, error) {
	return s.loadPricingCatalog(ctx, openRouterPricingCatalogTable)
}

// SaveOpenRouterPricingCatalog commits one changed OpenRouter payload in a
// relaxed WAL transaction without touching the models.dev pricing_catalog row.
func (s *Store) SaveOpenRouterPricingCatalog(ctx context.Context, c PricingCatalogCache) error {
	return s.savePricingCatalog(ctx, openRouterPricingCatalogTable, c)
}

func (s *Store) loadPricingCatalog(ctx context.Context, table string) (PricingCatalogCache, bool, error) {
	var c PricingCatalogCache
	found := false
	err := s.read(ctx, func(q querier) error {
		err := q.QueryRowContext(driverCtx(ctx), `SELECT payload, etag, as_of FROM `+table+` WHERE id = 1`).Scan(&c.Payload, &c.ETag, &c.AsOf)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		found = err == nil
		return err
	})
	return c, found, err
}

// savePricingCatalog commits one changed payload in a relaxed WAL transaction.
// The manager compares canonical payloads in RAM before calling this method.
func (s *Store) savePricingCatalog(ctx context.Context, table string, c PricingCatalogCache) error {
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO `+table+`(id, payload, etag, as_of) VALUES(1, ?, ?, ?)
   ON CONFLICT(id) DO UPDATE SET payload = excluded.payload, etag = excluded.etag, as_of = excluded.as_of`, c.Payload, c.ETag, c.AsOf)
		return err
	})
}
