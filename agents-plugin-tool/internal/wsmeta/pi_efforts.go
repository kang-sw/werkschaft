package wsmeta

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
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

// SizeBytes accounts one row's key plus its two serialized JSON arrays. A nil
// slice is stored as SQL NULL and accounts 0 bytes; a non-nil empty slice is
// stored as "[]" and accounts 2 bytes. The length of each string's JSON
// encoding (including encoding/json HTML escaping) is computed arithmetically,
// so accounting a row never serializes it, let alone the whole cache.
func (row PiEfforts) SizeBytes() int {
	return len(row.Key.Provider) + len(row.Key.Endpoint) + len(row.Key.Model) +
		piEffortsJSONArrayLen(row.Supported) + piEffortsJSONArrayLen(row.Unsupported)
}

func piEffortsJSONArrayLen(efforts []string) int {
	if efforts == nil {
		return 0
	}
	n := 2 // "[" and "]"
	for i, effort := range efforts {
		if i > 0 {
			n++ // comma
		}
		n += piEffortsJSONStringLen(effort)
	}
	return n
}

// piEffortsJSONStringLen returns len(json.Marshal(s)) without marshaling,
// mirroring encoding/json's HTML-escaping string encoder.
func piEffortsJSONStringLen(s string) int {
	n := 2 // quotes
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			switch {
			case c == '"' || c == '\\' || c == '\n' || c == '\r' || c == '\t':
				n += 2
			case c == '<' || c == '>' || c == '&' || c < 0x20:
				n += 6 // <, >, & and control bytes become \u00XX
			default:
				n++
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			n += 6 // invalid byte becomes �
			i++
		} else if r == 0x2028 || r == 0x2029 {
			n += 6 // encoding/json escapes U+2028/U+2029
			i += size
		} else {
			n += size
			i += size
		}
	}
	return n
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

// piEffortsColumnBound caps how many characters of any single column value
// a load reads from SQLite at one more than the caller's byte budget. A row
// whose stored text is longer than that can never fit the budget, so it is
// skipped without materializing an oversized (possibly corrupt) blob.
func piEffortsColumnBound(maxBytes int) int64 {
	if maxBytes >= 1<<60 {
		return 1 << 60
	}
	if bound := int64(maxBytes) + 1; bound > 0 {
		return bound
	}
	return 1
}

// LoadPiEfforts returns rows updated at or after since (inclusive), newest
// first with a deterministic provider/endpoint/model tie-break, holding at
// most maxRows rows and maxBytes of summed PiEfforts.SizeBytes. Non-positive
// caps yield no rows. Corrupt rows (bad JSON, unparseable timestamps,
// oversized values) are skipped without consuming the caps, so one bad row
// cannot hide valid older rows or abort startup. This is startup-only: hot
// paths read the caller's in-memory cache, never this table.
func (s *Store) LoadPiEfforts(ctx context.Context, since time.Time, maxRows, maxBytes int) ([]PiEfforts, error) {
	var out []PiEfforts
	if maxRows <= 0 || maxBytes <= 0 {
		// Still surface a closed store instead of silently returning nothing.
		err := s.read(ctx, func(q querier) error { return nil })
		return nil, err
	}
	bound := piEffortsColumnBound(maxBytes)
	err := s.read(ctx, func(q querier) error {
		out = nil
		rows, err := q.QueryContext(driverCtx(ctx), `SELECT substr(CAST(provider AS TEXT), 1, ?), substr(CAST(endpoint AS TEXT), 1, ?), substr(CAST(model AS TEXT), 1, ?), LENGTH(provider), LENGTH(endpoint), LENGTH(model), substr(CAST(supported_efforts_json AS TEXT), 1, ?), LENGTH(supported_efforts_json), supported_efforts_json IS NOT NULL, substr(CAST(unsupported_efforts_json AS TEXT), 1, ?), LENGTH(unsupported_efforts_json), unsupported_efforts_json IS NOT NULL, updated_at FROM pi_model_efforts WHERE updated_at >= ? ORDER BY updated_at DESC, provider ASC, endpoint ASC, model ASC`,
			bound, bound, bound, bound, bound, since.UnixNano())
		if err != nil {
			return err
		}
		defer rows.Close()
		total := 0
		for len(out) < maxRows && rows.Next() {
			row, ok, err := scanPiEffortsRow(rows, bound)
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
			size := row.SizeBytes()
			if size > maxBytes-total {
				continue
			}
			total += size
			out = append(out, row)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func scanPiEffortsRow(row scanner, bound int64) (PiEfforts, bool, error) {
	var out PiEfforts
	var providerLen, endpointLen, modelLen int64
	var supported sql.NullString
	var supportedLen sql.NullInt64
	var supportedPresent int64
	var unsupported sql.NullString
	var unsupportedLen sql.NullInt64
	var unsupportedPresent int64
	var updatedAt any
	if err := row.Scan(&out.Key.Provider, &out.Key.Endpoint, &out.Key.Model,
		&providerLen, &endpointLen, &modelLen,
		&supported, &supportedLen, &supportedPresent,
		&unsupported, &unsupportedLen, &unsupportedPresent,
		&updatedAt); err != nil {
		return PiEfforts{}, false, err
	}
	// A truncated key or JSON value exceeds any budget this load could hold.
	if providerLen > bound || endpointLen > bound || modelLen > bound {
		return PiEfforts{}, false, nil
	}
	if supportedPresent != 0 && supportedLen.Valid && supportedLen.Int64 > bound {
		return PiEfforts{}, false, nil
	}
	if unsupportedPresent != 0 && unsupportedLen.Valid && unsupportedLen.Int64 > bound {
		return PiEfforts{}, false, nil
	}
	at, ok := parsePiEffortsTime(updatedAt)
	if !ok {
		return PiEfforts{}, false, nil
	}
	out.UpdatedAt = at
	supportedEfforts, ok := decodePiEffortsJSON(supported, supportedPresent != 0)
	if !ok {
		return PiEfforts{}, false, nil
	}
	unsupportedEfforts, ok := decodePiEffortsJSON(unsupported, unsupportedPresent != 0)
	if !ok {
		return PiEfforts{}, false, nil
	}
	out.Supported = supportedEfforts
	out.Unsupported = unsupportedEfforts
	return out, true, nil
}

// decodePiEffortsJSON distinguishes SQL NULL (unknown, nil) from "[]"
// (explicitly empty, non-nil). A stored JSON null is tolerated as unknown;
// any other non-string-array shape is corrupt.
func decodePiEffortsJSON(body sql.NullString, present bool) ([]string, bool) {
	if !present || !body.Valid {
		return nil, true
	}
	text := strings.TrimSpace(body.String)
	if text == "null" {
		return nil, true
	}
	var elems []*string
	if err := json.Unmarshal([]byte(text), &elems); err != nil {
		return nil, false
	}
	out := make([]string, 0, len(elems))
	for _, elem := range elems {
		if elem == nil {
			return nil, false
		}
		out = append(out, *elem)
	}
	return out, true
}

func parsePiEffortsTime(value any) (time.Time, bool) {
	switch v := value.(type) {
	case int64:
		return time.Unix(0, v).UTC(), true
	case float64:
		return time.Unix(0, int64(v)).UTC(), true
	case []byte:
		return parsePiEffortsTimeString(string(v))
	case string:
		return parsePiEffortsTimeString(v)
	default:
		return time.Time{}, false
	}
}

func parsePiEffortsTimeString(text string) (time.Time, bool) {
	text = strings.TrimSpace(text)
	if nanos, err := strconv.ParseInt(text, 10, 64); err == nil {
		return time.Unix(0, nanos).UTC(), true
	}
	if at, err := time.Parse(time.RFC3339Nano, text); err == nil {
		return at.UTC(), true
	}
	return time.Time{}, false
}

// DeleteExpiredPiEfforts deletes up to limit rows strictly older than before,
// oldest first, and reports how many rows were deleted. A non-positive limit
// deletes nothing: cleanup callers always pass a bounded batch size.
func (s *Store) DeleteExpiredPiEfforts(ctx context.Context, before time.Time, limit int) (int64, error) {
	if limit <= 0 {
		return 0, nil
	}
	var deleted int64
	err := s.write(ctx, relaxed, func(tx *sql.Tx) error {
		deleted = 0
		res, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM pi_model_efforts WHERE (provider, endpoint, model) IN (
			SELECT provider, endpoint, model FROM pi_model_efforts
			WHERE updated_at < ? ORDER BY updated_at ASC, provider ASC, endpoint ASC, model ASC LIMIT ?)`,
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
