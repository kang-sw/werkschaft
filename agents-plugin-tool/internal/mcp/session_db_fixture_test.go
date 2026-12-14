package mcp

import (
	"context"
	"testing"
	"time"
)

func sessionTestExecRows(t *testing.T, s *sessionStore, key, query string, args ...any) int64 {
	t.Helper()
	if s == nil {
		t.Fatal("sessionTestExec: sessionStore is nil")
	}
	d, err := s.dirs()
	if err != nil {
		t.Fatalf("sessionTestExec dirs: %v", err)
	}
	var affected int64
	if err := s.withSessionDB(d, func(db *sessionDB) error {
		if db == nil || db.db == nil {
			return errSessionDBClosed
		}
		db.mu.Lock()
		defer db.mu.Unlock()
		res, err := db.db.ExecContext(context.Background(), query, args...)
		if err != nil {
			return err
		}
		affected, err = res.RowsAffected()
		if err != nil {
			return err
		}
		db.invalidateLocked(key)
		return nil
	}); err != nil {
		t.Fatalf("sessionTestExec(%q): %v", query, err)
	}
	s.clearLastTouched(key)
	return affected
}

func sessionTestExec(t *testing.T, s *sessionStore, key, query string, args ...any) {
	t.Helper()
	sessionTestExecRows(t, s, key, query, args...)
}

func sessionTestSetTouched(t *testing.T, s *sessionStore, key string, at time.Time) {
	t.Helper()
	if rows := sessionTestExecRows(t, s, key, `UPDATE sessions SET last_touched_at = ? WHERE key = ?`, at.UnixNano(), key); rows == 0 {
		t.Fatalf("sessionTestSetTouched(%q): session row not found", key)
	}
}

func sessionTestTouched(t *testing.T, s *sessionStore, key string) time.Time {
	t.Helper()
	if s == nil {
		t.Fatal("sessionTestTouched: sessionStore is nil")
	}
	d, err := s.dirs()
	if err != nil {
		t.Fatalf("sessionTestTouched dirs: %v", err)
	}
	var ns int64
	if err := s.withSessionDB(d, func(db *sessionDB) error {
		if db == nil || db.db == nil {
			return errSessionDBClosed
		}
		db.mu.Lock()
		defer db.mu.Unlock()
		return db.db.QueryRowContext(context.Background(), `SELECT last_touched_at FROM sessions WHERE key = ?`, key).Scan(&ns)
	}); err != nil {
		t.Fatalf("sessionTestTouched(%q): %v", key, err)
	}
	return time.Unix(0, ns)
}

func sessionTestDelete(t *testing.T, s *sessionStore, key string) {
	t.Helper()
	sessionTestExec(t, s, key, `DELETE FROM sessions WHERE key = ?`, key)
	s.sublead.Delete(key)
	s.boardExplorer.Delete(key)
	s.policyParent.Delete(key)
	s.playbookMarker.Delete(key)
}

func sessionTestRow(t *testing.T, s *sessionStore, key string) sessionDBRowSnapshot {
	t.Helper()
	if s == nil {
		t.Fatal("sessionTestRow: sessionStore is nil")
	}
	d, err := s.dirs()
	if err != nil {
		t.Fatalf("sessionTestRow dirs: %v", err)
	}
	var row sessionDBRowSnapshot
	if err := s.withSessionDB(d, func(db *sessionDB) error {
		if db == nil || db.db == nil {
			return errSessionDBClosed
		}
		db.mu.Lock()
		defer db.mu.Unlock()
		row = readSessionDBRow(t, db.db, key)
		return nil
	}); err != nil {
		t.Fatalf("sessionTestRow(%q): %v", key, err)
	}
	return row
}
