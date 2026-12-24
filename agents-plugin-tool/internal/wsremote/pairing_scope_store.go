package wsremote

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Pairing choices are Type 2 small mutable state. Reads use the restored RAM
// map; each add/delete is a delta WAL commit on the held bridge connection.
// The code column and the map key are the code's keyed lookup digest
// (pairingKey); the code itself is never persisted.
const bridgePairingScopeSchema = `
CREATE TABLE IF NOT EXISTS bridge_pairing_scope (
 code TEXT PRIMARY KEY, scope TEXT NOT NULL, approver INTEGER NOT NULL,
 expires_at TEXT NOT NULL);
`

type pairingChoice struct {
	PairingScope
	ExpiresAt time.Time
}

func (s *BridgeStore) restorePairingScopes() error {
	s.pairingScopes = make(map[string]pairingChoice)
	s.reads.Add(1)
	rows, err := s.conn.QueryContext(context.Background(), "SELECT code,scope,approver,expires_at FROM bridge_pairing_scope")
	if err != nil {
		return err
	}
	for rows.Next() {
		var key, expires string
		var choice pairingChoice
		if err = rows.Scan(&key, &choice.Scope, &choice.Approver, &expires); err != nil {
			break
		}
		choice.ExpiresAt = parseStamp(expires)
		s.pairingScopes[key] = choice
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return err
	}
	return s.prunePairingScopes(s.opts.Now())
}

func (s *BridgeStore) setPairingScope(code string, choice pairingChoice) error {
	key := s.pairingKey(code)
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.pairingScopes[key]; ok && old == choice {
		return nil
	}
	if err := s.delta(func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO bridge_pairing_scope VALUES(?,?,?,?) ON CONFLICT(code) DO UPDATE SET scope=excluded.scope,approver=excluded.approver,expires_at=excluded.expires_at", key, choice.Scope, choice.Approver, stamp(choice.ExpiresAt))
		return err
	}); err != nil {
		return err
	}
	s.pairingScopes[key] = choice
	return nil
}
func (s *BridgeStore) pairingScope(code string, now time.Time) PairingScope {
	key := s.pairingKey(code)
	s.mu.RLock()
	defer s.mu.RUnlock()
	if c, ok := s.pairingScopes[key]; ok && c.ExpiresAt.After(now) {
		return c.PairingScope
	}
	return PairingScope{Scope: "host"}
}
func (s *BridgeStore) deletePairingScope(code string) error {
	key := s.pairingKey(code)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.pairingScopes[key]; !ok {
		return nil
	}
	if err := s.delta(func(tx *sql.Tx) error {
		_, err := tx.Exec("DELETE FROM bridge_pairing_scope WHERE code=?", key)
		return err
	}); err != nil {
		return err
	}
	delete(s.pairingScopes, key)
	return nil
}

// prunePairingScopes works on the stored digest keys directly.
func (s *BridgeStore) prunePairingScopes(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var expired []string
	for key, c := range s.pairingScopes {
		if !c.ExpiresAt.After(now) {
			expired = append(expired, key)
		}
	}
	if len(expired) == 0 {
		return nil
	}
	if err := s.delta(func(tx *sql.Tx) error {
		for _, code := range expired {
			if _, err := tx.Exec("DELETE FROM bridge_pairing_scope WHERE code=?", code); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	for _, code := range expired {
		delete(s.pairingScopes, code)
	}
	return nil
}
