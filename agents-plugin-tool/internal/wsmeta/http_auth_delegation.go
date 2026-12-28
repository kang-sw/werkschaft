package wsmeta

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"
)

// MaxHTTPAuthDelegations bounds the http_auth_delegation table. The slot store
// holds fewer slots, so only rows of slots deleted elsewhere can approach it.
const MaxHTTPAuthDelegations = 256

const maxHTTPAuthDelegationSlot = 128

// ErrHTTPAuthDelegationFull reports a table at or beyond its row bound.
var ErrHTTPAuthDelegationFull = errors.New("wsmeta: too many http auth delegation rows")

func validHTTPAuthDelegationSlot(id string) error {
	if id == "" || len(id) > maxHTTPAuthDelegationSlot || !utf8.ValidString(id) || strings.ContainsRune(id, 0) {
		return errors.New("wsmeta: invalid http auth delegation slot id")
	}
	return nil
}

// HTTPAuthDelegations returns every stored delegable setting by slot ID. A slot
// without a row is not delegable. It refuses with ErrNotImported before
// cutover, and returns no partial result on any failure.
func (s *Store) HTTPAuthDelegations(ctx context.Context) (map[string]bool, error) {
	var out map[string]bool
	err := s.read(ctx, func(q querier) error {
		out = map[string]bool{}
		if err := s.requireImported(ctx, q); err != nil {
			return err
		}
		rows, err := q.QueryContext(driverCtx(ctx), `SELECT slot_id, delegable FROM http_auth_delegation LIMIT ?`, MaxHTTPAuthDelegations+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			var delegable int
			if err := rows.Scan(&id, &delegable); err != nil {
				return err
			}
			out[id] = delegable == 1
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(out) > MaxHTTPAuthDelegations {
			return ErrHTTPAuthDelegationFull
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SetHTTPAuthDelegable durably stores one slot's setting.
func (s *Store) SetHTTPAuthDelegable(ctx context.Context, slotID string, delegable bool) error {
	if err := validHTTPAuthDelegationSlot(slotID); err != nil {
		return err
	}
	return s.write(ctx, durable, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		var others int
		if err := tx.QueryRowContext(driverCtx(ctx), `SELECT count(*) FROM http_auth_delegation WHERE slot_id != ?`, slotID).Scan(&others); err != nil {
			return err
		}
		if others >= MaxHTTPAuthDelegations {
			return ErrHTTPAuthDelegationFull
		}
		_, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO http_auth_delegation(slot_id, delegable) VALUES(?, ?)
			ON CONFLICT(slot_id) DO UPDATE SET delegable = excluded.delegable`, slotID, boolInt(delegable))
		return err
	})
}

// DeleteHTTPAuthDelegations durably removes the settings of deleted slots in
// one transaction. A missing row is not an error.
func (s *Store) DeleteHTTPAuthDelegations(ctx context.Context, slotIDs []string) error {
	if len(slotIDs) == 0 {
		return nil
	}
	return s.write(ctx, durable, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		for _, id := range slotIDs {
			if _, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM http_auth_delegation WHERE slot_id = ?`, id); err != nil {
				return err
			}
		}
		return nil
	})
}
