package wsmeta

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"strings"
	"time"
)

// PiEffortKey scopes a learned pi effort constraint to one resolved endpoint.
type PiEffortKey struct {
	Provider string
	Endpoint string
	Model    string
}

// PiEfforts is one learned pi effort constraint row.
//
// A nil Supported slice means the supported set is unknown; a non-nil empty
// slice means reasoning is explicitly off (no supported levels). The same
// nil-versus-empty distinction applies to Unsupported. The distinction is
// persisted as SQL NULL versus the JSON array "[]".
type PiEfforts struct {
	Key         PiEffortKey
	Supported   []string
	Unsupported []string
	UpdatedAt   time.Time
}

// Type 2 state uses the existing held SQLite handle. This independent table
// is T0: schema-1 writers enumerate only their own tables, ignore this one,
// and leave its rows intact; SchemaVersion stays 1. Hot paths never touch
// this table: the owning cache loads rows once at startup via LoadPiEfforts
// and serves turns from memory.
const piEffortsSchema = `CREATE TABLE IF NOT EXISTS pi_model_efforts (
	provider TEXT NOT NULL,
	endpoint TEXT NOT NULL,
	model TEXT NOT NULL,
	supported_efforts_json TEXT,
	unsupported_efforts_json TEXT,
	updated_at INTEGER NOT NULL,
	PRIMARY KEY(provider, endpoint, model)
)`

// piEffortsUpdatedIndex makes the newest-first startup scan and the bounded
// expiry delete indexed, deterministic timestamp scans.
const piEffortsUpdatedIndex = `CREATE INDEX IF NOT EXISTS pi_model_efforts_updated_at_idx ON pi_model_efforts(updated_at DESC, provider ASC, endpoint ASC, model ASC)`

// maxPiEffortLevels bounds a stored learned set to the full pi effort scale
// (off, minimal, low, medium, high, xhigh, max). A longer stored array is
// corrupt for this table and is rejected without decoding it whole.
const maxPiEffortLevels = 7

// SizeBytes accounts one row's key plus its two serialized JSON arrays. A nil
// slice is stored as SQL NULL and accounts 0 bytes; a non-nil empty slice is
// stored as "[]" and accounts 2 bytes. The length is the exact length of
// encoding/json's marshaling of this single row's array, so accounting stays
// exact for every string escape without a hand-rolled encoder, and it never
// serializes more than this one small row.
func (row PiEfforts) SizeBytes() int {
	return len(row.Key.Provider) + len(row.Key.Endpoint) + len(row.Key.Model) +
		piEffortsJSONArrayLen(row.Supported) + piEffortsJSONArrayLen(row.Unsupported)
}

func piEffortsJSONArrayLen(efforts []string) int {
	if efforts == nil {
		return 0
	}
	body, err := json.Marshal(efforts)
	if err != nil {
		return 0 // unreachable for []string: invalid bytes are replaced, not errors
	}
	return len(body)
}

func piEffortsJSONColumn(efforts []string) (any, error) {
	if efforts == nil {
		return nil, nil // SQL NULL: unknown
	}
	body, err := json.Marshal(efforts)
	if err != nil {
		return nil, err
	}
	return string(body), nil
}

// PutPiEfforts persists one changed learned row in a relaxed WAL commit on the
// held handle. A zero UpdatedAt is stamped from the store clock.
func (s *Store) PutPiEfforts(ctx context.Context, row PiEfforts) error {
	supported, err := piEffortsJSONColumn(row.Supported)
	if err != nil {
		return err
	}
	unsupported, err := piEffortsJSONColumn(row.Unsupported)
	if err != nil {
		return err
	}
	updatedAt := row.UpdatedAt
	if updatedAt.IsZero() {
		now := time.Now
		if s.opts.Now != nil {
			now = s.opts.Now
		}
		updatedAt = now()
	}
	return s.write(ctx, relaxed, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO pi_model_efforts(provider, endpoint, model, supported_efforts_json, unsupported_efforts_json, updated_at) VALUES(?, ?, ?, ?, ?, ?)
		ON CONFLICT(provider, endpoint, model) DO UPDATE SET supported_efforts_json = excluded.supported_efforts_json, unsupported_efforts_json = excluded.unsupported_efforts_json, updated_at = excluded.updated_at`,
			row.Key.Provider, row.Key.Endpoint, row.Key.Model, supported, unsupported, updatedAt.UnixNano())
		return err
	})
}

// LoadPiEfforts returns rows updated at or after since (inclusive), newest
// first with a deterministic provider/endpoint/model tie-break, holding at
// most maxRows rows and maxBytes. Non-positive caps yield no rows.
//
// Startup work is bounded in SQL, not by scanning history in Go: the query
// is the indexed newest-first ORDER BY with LIMIT maxRows, so at most
// maxRows rows are ever visited, corrupt or not. The projection guards every
// text column with a byte-length CASE (length(CAST(... AS BLOB)) <= maxBytes)
// so an oversized corrupt blob reaches Go as NULL (plus its length, which
// distinguishes it from a real SQL NULL) instead of being materialized, and
// it only returns updated_at as an integer (typeof = 'integer'); this table
// is new with an INTEGER column, so there is no legacy string/float/RFC3339
// timestamp form to parse. In Go, each visited row's raw input bytes (blob
// lengths of the stored columns) count against maxBytes, corrupt rows
// included, and the retained rows' summed SizeBytes must also fit maxBytes;
// exceeding either budget stops the load instead of skipping on to older
// rows. Corrupt rows inside the budgets (bad JSON, a non-integer timestamp,
// more than maxPiEffortLevels levels, a JSON null element) are skipped
// without aborting startup. This is startup-only: hot paths read the
// caller's in-memory cache, never this table.
func (s *Store) LoadPiEfforts(ctx context.Context, since time.Time, maxRows, maxBytes int) ([]PiEfforts, error) {
	var out []PiEfforts
	if maxRows <= 0 || maxBytes <= 0 {
		// Still surface a closed store instead of silently returning nothing.
		err := s.read(ctx, func(q querier) error { return nil })
		return nil, err
	}
	bound := int64(maxBytes)
	budget := int64(maxBytes)
	err := s.read(ctx, func(q querier) error {
		out = nil
		var totalRaw, totalRetained int64
		rows, err := q.QueryContext(driverCtx(ctx), `SELECT
			CASE WHEN length(CAST(provider AS BLOB)) <= ? THEN CAST(provider AS TEXT) END,
			CASE WHEN length(CAST(endpoint AS BLOB)) <= ? THEN CAST(endpoint AS TEXT) END,
			CASE WHEN length(CAST(model AS BLOB)) <= ? THEN CAST(model AS TEXT) END,
			CASE WHEN length(CAST(supported_efforts_json AS BLOB)) <= ? THEN CAST(supported_efforts_json AS TEXT) END,
			length(CAST(supported_efforts_json AS BLOB)),
			CASE WHEN length(CAST(unsupported_efforts_json AS BLOB)) <= ? THEN CAST(unsupported_efforts_json AS TEXT) END,
			length(CAST(unsupported_efforts_json AS BLOB)),
			CASE WHEN typeof(updated_at) = 'integer' THEN updated_at END
			FROM pi_model_efforts
			WHERE updated_at >= ?
			ORDER BY updated_at DESC, provider ASC, endpoint ASC, model ASC
			LIMIT ?`, bound, bound, bound, bound, bound, since.UnixNano(), maxRows)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var provider, endpoint, model sql.NullString
			var supported, unsupported sql.NullString
			var supportedLen, unsupportedLen sql.NullInt64
			var updatedAt sql.NullInt64
			if err := rows.Scan(&provider, &endpoint, &model,
				&supported, &supportedLen, &unsupported, &unsupportedLen,
				&updatedAt); err != nil {
				return err
			}
			// Oversize guard: keys are NOT NULL in the schema, so a NULL
			// key here is the CASE rejecting an over-bound column, and an
			// over-bound (or missing-but-present) JSON value is likewise a
			// guarded NULL rather than a real SQL NULL. A single column
			// alone already exceeds the whole budget, so stop the load.
			if !provider.Valid || !endpoint.Valid || !model.Valid ||
				(supportedLen.Valid && (supportedLen.Int64 > bound || !supported.Valid)) ||
				(unsupportedLen.Valid && (unsupportedLen.Int64 > bound || !unsupported.Valid)) {
				break
			}
			raw := int64(len(provider.String)) + int64(len(endpoint.String)) + int64(len(model.String))
			if supportedLen.Valid {
				raw += supportedLen.Int64
			}
			if unsupportedLen.Valid {
				raw += unsupportedLen.Int64
			}
			if raw > budget-totalRaw {
				break
			}
			if !updatedAt.Valid {
				totalRaw += raw
				continue
			}
			supportedEfforts, ok := decodePiEffortsJSON(supported, supportedLen.Valid)
			if !ok {
				totalRaw += raw
				continue
			}
			unsupportedEfforts, ok := decodePiEffortsJSON(unsupported, unsupportedLen.Valid)
			if !ok {
				totalRaw += raw
				continue
			}
			row := PiEfforts{
				Key:         PiEffortKey{Provider: provider.String, Endpoint: endpoint.String, Model: model.String},
				Supported:   supportedEfforts,
				Unsupported: unsupportedEfforts,
				UpdatedAt:   time.Unix(0, updatedAt.Int64).UTC(),
			}
			size := int64(row.SizeBytes())
			if size > budget-totalRetained {
				break
			}
			totalRaw += raw
			totalRetained += size
			out = append(out, row)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// decodePiEffortsJSON distinguishes SQL NULL (unknown, nil) from "[]"
// (explicitly empty, non-nil). A stored JSON null is tolerated as unknown;
// any other non-string-array shape is corrupt. Decoding streams element by
// element and rejects as soon as a (maxPiEffortLevels+1)-th element appears,
// so an oversized corrupt array never allocates a slice of millions of
// strings.
func decodePiEffortsJSON(body sql.NullString, present bool) ([]string, bool) {
	if !present || !body.Valid {
		return nil, true
	}
	text := strings.TrimSpace(body.String)
	if text == "null" {
		return nil, true
	}
	dec := json.NewDecoder(strings.NewReader(text))
	tok, err := dec.Token()
	if err != nil {
		return nil, false
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '[' {
		return nil, false
	}
	out := make([]string, 0, maxPiEffortLevels)
	for dec.More() {
		if len(out) >= maxPiEffortLevels {
			return nil, false
		}
		var elem *string
		if err := dec.Decode(&elem); err != nil || elem == nil {
			return nil, false
		}
		out = append(out, *elem)
	}
	tok, err = dec.Token()
	if err != nil {
		return nil, false
	}
	if delim, ok := tok.(json.Delim); !ok || delim != ']' {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false // trailing data after the array
	}
	return out, true
}

// DeleteExpiredPiEfforts deletes up to limit rows strictly older than before,
// oldest first, and reports how many rows were deleted. A non-positive limit
// deletes nothing: cleanup callers always pass a bounded batch size. The
// candidate order is the exact reverse of piEffortsUpdatedIndex
// (updated_at ASC, then provider/endpoint/model DESC), so the bounded
// subquery is a direct reverse index walk with LIMIT, narrowed by rowid.
func (s *Store) DeleteExpiredPiEfforts(ctx context.Context, before time.Time, limit int) (int64, error) {
	if limit <= 0 {
		return 0, nil
	}
	var deleted int64
	err := s.write(ctx, relaxed, func(tx *sql.Tx) error {
		deleted = 0
		res, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM pi_model_efforts WHERE rowid IN (
			SELECT rowid FROM pi_model_efforts
			WHERE updated_at < ? ORDER BY updated_at ASC, provider DESC, endpoint DESC, model DESC LIMIT ?)`,
			before.UnixNano(), limit)
		if err != nil {
			return err
		}
		deleted, err = res.RowsAffected()
		return err
	})
	if err != nil {
		return 0, err
	}
	return deleted, nil
}
