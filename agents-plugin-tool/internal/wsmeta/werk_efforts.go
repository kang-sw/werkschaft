package wsmeta

import (
	"context"
	"database/sql"
	"encoding/json"
)

// WerkEffortKey scopes learned reasoning support to a provider endpoint and model.
type WerkEffortKey struct {
	Provider string
	Endpoint string
	Model    string
}

// Type 2 state uses the existing held SQLite handle. This independent table is
// T0: schema-1 writers leave unknown tables intact; SchemaVersion stays 1.
const werkEffortsSchema = `CREATE TABLE IF NOT EXISTS werk_model_efforts (
	provider TEXT NOT NULL,
	endpoint TEXT NOT NULL,
	model TEXT NOT NULL,
	efforts_json TEXT NOT NULL,
	PRIMARY KEY(provider, endpoint, model)
)`

// PutWerkEfforts persists one changed learned value in a relaxed WAL commit.
// The cache owner compares values in memory and schedules writes off the hot path.
// A nil or empty slice records unsupported reasoning; no row means unknown.
func (s *Store) PutWerkEfforts(ctx context.Context, key WerkEffortKey, efforts []string) error {
	body, err := json.Marshal(efforts)
	if err != nil {
		return err
	}
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO werk_model_efforts(provider, endpoint, model, efforts_json) VALUES(?, ?, ?, ?)
		ON CONFLICT(provider, endpoint, model) DO UPDATE SET efforts_json = excluded.efforts_json`, key.Provider, key.Endpoint, key.Model, string(body))
		return err
	})
}

func loadWerkEfforts(ctx context.Context, q querier, snap *Snapshot) error {
	return each(ctx, q, `SELECT provider, endpoint, model, efforts_json FROM werk_model_efforts`, func(row scanner) error {
		var key WerkEffortKey
		var body string
		if err := row.Scan(&key.Provider, &key.Endpoint, &key.Model, &body); err != nil {
			return err
		}
		var efforts []string
		if err := json.Unmarshal([]byte(body), &efforts); err != nil {
			// Optional learned data must not prevent daemon startup.
			return nil
		}
		snap.WerkEfforts[key] = efforts
		return nil
	})
}
