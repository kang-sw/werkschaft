package wsmeta

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"
)

// MaxHTTPAuthProposals bounds one HTTPAuthProposals read. The daemon keeps
// far fewer rows (a bounded active queue plus a pruned delivered tail), so
// the cap only guards against a corrupted or foreign-grown table.
const MaxHTTPAuthProposals = 256

// maxHTTPAuthProposalRecipe bounds one stored non-secret recipe document.
const maxHTTPAuthProposalRecipe = 16 << 10

// maxHTTPAuthProposalField bounds the id, status, and saved-method columns.
const maxHTTPAuthProposalField = 128

// HTTPAuthProposal is one daemon-private HTTP auth secret request row. Recipe
// is the requester's validated non-secret recipe JSON; it never holds a key.
// Times are unix milliseconds. SaveAttempted marks a decision whose owner
// save started but whose outcome was not yet recorded; Notified marks an
// outcome the requester's mailbox has durably received.
type HTTPAuthProposal struct {
	ID            string
	Requester     string
	Recipe        []byte
	Status        string
	SavedMethod   string
	CreatedAt     int64
	DecidedAt     int64
	SaveAttempted bool
	Notified      bool
}

func validHTTPAuthProposalField(name, v string, required bool) error {
	if v == "" {
		if required {
			return errors.New("wsmeta: empty http auth proposal " + name)
		}
		return nil
	}
	if len(v) > maxHTTPAuthProposalField || !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
		return errors.New("wsmeta: invalid http auth proposal " + name)
	}
	return nil
}

func validHTTPAuthProposal(p HTTPAuthProposal) error {
	if err := validHTTPAuthProposalField("id", p.ID, true); err != nil {
		return err
	}
	if err := validReplyID(p.Requester); err != nil {
		return err
	}
	if err := validHTTPAuthProposalField("status", p.Status, true); err != nil {
		return err
	}
	if err := validHTTPAuthProposalField("saved method", p.SavedMethod, false); err != nil {
		return err
	}
	if len(p.Recipe) == 0 || len(p.Recipe) > maxHTTPAuthProposalRecipe {
		return errors.New("wsmeta: invalid http auth proposal recipe size")
	}
	return nil
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// HTTPAuthProposals returns at most MaxHTTPAuthProposals rows in creation
// order. It refuses with ErrNotImported before cutover.
func (s *Store) HTTPAuthProposals(ctx context.Context) ([]HTTPAuthProposal, error) {
	var out []HTTPAuthProposal
	err := s.read(ctx, func(q querier) error {
		out = nil
		if err := s.requireImported(ctx, q); err != nil {
			return err
		}
		rows, err := q.QueryContext(driverCtx(ctx), `SELECT id, requester, recipe_json, status, saved_method,
			created_at, decided_at, save_attempted, notified
			FROM http_auth_proposals ORDER BY created_at, id LIMIT ?`, MaxHTTPAuthProposals)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p HTTPAuthProposal
			var attempted, notified int
			if err := rows.Scan(&p.ID, &p.Requester, &p.Recipe, &p.Status, &p.SavedMethod,
				&p.CreatedAt, &p.DecidedAt, &attempted, &notified); err != nil {
				return err
			}
			p.SaveAttempted, p.Notified = attempted != 0, notified != 0
			out = append(out, p)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// PutHTTPAuthProposal durably inserts or replaces one row by ID. Every state
// change (request, save attempt, outcome, delivery checkpoint) is a durable
// write so a crash never loses an acknowledged request or outcome.
func (s *Store) PutHTTPAuthProposal(ctx context.Context, p HTTPAuthProposal) error {
	if err := validHTTPAuthProposal(p); err != nil {
		return err
	}
	return s.write(ctx, durable, func(tx *sql.Tx) error {
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		_, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO http_auth_proposals(id, requester, recipe_json, status,
			saved_method, created_at, decided_at, save_attempted, notified) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET requester = excluded.requester, recipe_json = excluded.recipe_json,
			status = excluded.status, saved_method = excluded.saved_method, created_at = excluded.created_at,
			decided_at = excluded.decided_at, save_attempted = excluded.save_attempted, notified = excluded.notified`,
			p.ID, p.Requester, p.Recipe, p.Status, p.SavedMethod, p.CreatedAt, p.DecidedAt,
			boolInt(p.SaveAttempted), boolInt(p.Notified))
		return err
	})
}

// PruneHTTPAuthProposals deletes delivered (notified) rows beyond the newest
// keep by decision time and returns how many it removed. Undelivered rows are
// never pruned.
func (s *Store) PruneHTTPAuthProposals(ctx context.Context, keep int) (int64, error) {
	if keep < 0 {
		keep = 0
	}
	var n int64
	err := s.write(ctx, relaxed, func(tx *sql.Tx) error {
		n = 0
		if err := s.requireImported(ctx, tx); err != nil {
			return err
		}
		res, err := tx.ExecContext(driverCtx(ctx), `DELETE FROM http_auth_proposals WHERE notified = 1 AND id NOT IN (
			SELECT id FROM http_auth_proposals WHERE notified = 1 ORDER BY decided_at DESC, id LIMIT ?)`, keep)
		if err != nil {
			return err
		}
		n, err = res.RowsAffected()
		return err
	})
	return n, err
}
