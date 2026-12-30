package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// loadPrepareLedger reads key's prepare ledger. found is false, without an
// error, for a session that never stored one and for a database without the
// prepare_state column.
func (s *sessionStore) loadPrepareLedger(key string) (ledger PrepareLedger, found bool, err error) {
	var raw []byte
	err = s.withPrepareLedgerDB(key, func(db *sessionDB) error {
		db.mu.Lock()
		defer db.mu.Unlock()
		var err error
		raw, err = readPrepareState(context.Background(), db.db, key)
		if isMissingPrepareStateColumn(err) {
			return nil
		}
		return err
	})
	if err != nil || len(raw) == 0 {
		return ledger, false, err
	}
	// Scan into *[]byte owns these bytes; decode after releasing both the SQL
	// lock and the shared store handle, without extending either critical section.
	ledger, err = decodePrepareLedger(key, raw)
	return ledger, err == nil, err
}

// updatePrepareLedger applies fn to key's ledger in one write transaction, so
// concurrent updates and resets, in this process or another, never lose each
// other's changes. An error from fn leaves the stored ledger unchanged. fn runs
// under the database lock and must not use the session store.
func (s *sessionStore) updatePrepareLedger(key string, fn func(*PrepareLedger) error) (PrepareLedger, error) {
	ledger, _, err := s.mutatePrepareLedger(key, func(raw []byte) (PrepareLedger, bool, error) {
		ledger, err := decodePrepareLedger(key, raw)
		if err == nil {
			err = fn(&ledger)
		}
		return ledger, true, err
	})
	return ledger, err
}

// resetPrepareLedger starts a new epoch with an empty ledger and reports
// whether it did. A non-empty token names one compaction handoff: repeating the
// last reset's token preserves the epoch and delivery state, but may confirm
// grace. A ledger that cannot be decoded is replaced, because the reset
// discards its contents anyway. Confirmation never regresses on a valid ledger.
func (s *sessionStore) resetPrepareLedger(key, token string, confirmNow bool) (PrepareLedger, bool, error) {
	reset := false
	ledger, _, err := s.mutatePrepareLedger(key, func(raw []byte) (PrepareLedger, bool, error) {
		ledger, err := decodePrepareLedger(key, raw)
		if err != nil {
			ledger = newPrepareLedger(0, "")
		}
		if token != "" && ledger.LastResetToken == token {
			if confirmNow && !ledger.EnforceConfirmed {
				ledger.EnforceConfirmed = true
				return ledger, true, nil
			}
			return ledger, false, nil
		}
		confirmed := ledger.EnforceConfirmed || confirmNow
		ledger = newPrepareLedger(ledger.Epoch+1, "")
		ledger.EnforceConfirmed = confirmed
		ledger.LastResetToken = token
		reset = true
		return ledger, true, nil
	})
	return ledger, reset && err == nil, err
}

// mutatePrepareLedger runs one read-modify-write of prepare_state. BeginTx
// takes SQLite's write lock at once (_txlock=immediate), before the read.
func (s *sessionStore) mutatePrepareLedger(key string, mutate func(raw []byte) (PrepareLedger, bool, error)) (ledger PrepareLedger, changed bool, err error) {
	err = s.withPrepareLedgerDB(key, func(db *sessionDB) error {
		ctx := context.Background()
		db.mu.Lock()
		defer db.mu.Unlock()
		tx, err := db.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		raw, err := readPrepareState(ctx, tx, key)
		if err != nil {
			return err
		}
		next, write, err := mutate(raw)
		if err != nil {
			return err
		}
		next.ensureInitialized()
		if write {
			next.UpdatedAt = s.clock().UTC().Format(time.RFC3339)
			data, err := json.Marshal(next)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE sessions SET prepare_state = ? WHERE key = ?`, data, key); err != nil {
				return err
			}
			if err := tx.Commit(); err != nil {
				return err
			}
		}
		ledger, changed = next, write
		return nil
	})
	return ledger, changed, err
}

// withPrepareLedgerDB imports key's legacy record if needed before fn. The
// import runs its own transaction on the pool's only connection, so it must
// finish before fn locks the database.
func (s *sessionStore) withPrepareLedgerDB(key string, fn func(*sessionDB) error) error {
	if !sessionKeyFilenamePattern.MatchString(key) {
		return errSessionNotFound
	}
	d, err := s.dirs()
	if err != nil {
		return err
	}
	return s.withSessionDB(d, func(db *sessionDB) error {
		if err := db.ensureKey(key); err != nil {
			return err
		}
		return fn(db)
	})
}

func readPrepareState(ctx context.Context, q sessionDBQuerier, key string) ([]byte, error) {
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT prepare_state FROM sessions WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errSessionNotFound
	}
	return raw, err
}

func isMissingPrepareStateColumn(err error) bool {
	return err != nil && strings.Contains(err.Error(), "no such column: prepare_state")
}

// decodePrepareLedger returns an empty epoch-0 ledger for a NULL column.
func decodePrepareLedger(key string, raw []byte) (PrepareLedger, error) {
	ledger := newPrepareLedger(0, "")
	if len(raw) == 0 {
		return ledger, nil
	}
	if err := json.Unmarshal(raw, &ledger); err != nil {
		return PrepareLedger{}, fmt.Errorf("decode prepare ledger for session key %q: %w", key, err)
	}
	ledger.ensureInitialized()
	return ledger, nil
}

// resetPrepareLedger resets key's ledger and tells onPrepareReset about a new
// epoch. The restore renderer resets through a short-lived Server that has no
// hook, so epoch-keyed state must also compare the stored epoch on use.
func (s *Server) resetPrepareLedger(key, token string) (PrepareLedger, bool, error) {
	confirmNow := s.effectivePrepareMode(key) == PrepareModeEnforce
	ledger, reset, err := s.sessions.resetPrepareLedger(key, token, confirmNow)
	if err == nil && reset && s.onPrepareReset != nil {
		s.onPrepareReset(key, ledger.Epoch)
	}
	return ledger, reset, err
}

// resetPrepareLedgerOrWarn is resetPrepareLedger for callers whose own result
// must not fail with the ledger.
func (s *Server) resetPrepareLedgerOrWarn(key, token string) {
	if _, _, err := s.resetPrepareLedger(key, token); err != nil {
		if s.diag != nil {
			fmt.Fprintf(s.diag, "ws-mcp: reset prepare ledger: %v\n", err)
		}
	}
}

// resetPrepareLedgerOnRevive starts a new epoch when an external lead re-reads
// its manual or state with an existing key, which it does after compaction. A
// hosted session gets its reset from the restore bundle instead.
func (s *Server) resetPrepareLedgerOnRevive(key string) {
	if key == freshBootstrapKey || s.hostedSessionKey() != "" {
		return
	}
	if _, found := s.lookupSession(key); found {
		s.resetPrepareLedgerOrWarn(key, "")
	}
}
