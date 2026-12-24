package mcp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
)

// legacyIdentityRMW models a pre-workflow.prefer_subagent writer (base
// 3de5a2f220) doing the selective read-modify-write that
// sessionDB.writeParts(partKey) performs (session_db_parts.go:391): it decodes
// the stored identity into the T0 shape (sessionKeyRecord.Overrides is a plain
// map[string]string, session_auth.go:72), mutates it, and writes it back with
// the indexed projections, leaving every other column alone.
func legacyIdentityRMW(t *testing.T, s *sessionStore, key string, fn func(*sessionKeyRecord)) {
	t.Helper()
	d, err := s.dirs()
	if err != nil {
		t.Fatalf("legacy writer dirs: %v", err)
	}
	if err := s.withSessionDB(d, func(db *sessionDB) error {
		if db == nil || db.db == nil {
			return errSessionDBClosed
		}
		db.mu.Lock()
		defer db.mu.Unlock()
		ctx := context.Background()
		var raw []byte
		if err := db.db.QueryRowContext(ctx, `SELECT identity FROM sessions WHERE key = ?`, key).Scan(&raw); err != nil {
			return err
		}
		var rec sessionKeyRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			return err
		}
		fn(&rec)
		out, err := json.Marshal(&rec)
		if err != nil {
			return err
		}
		if _, err := db.db.ExecContext(ctx,
			`UPDATE sessions SET identity = ?, parent = ?, scope = ?, root = ? WHERE key = ?`,
			out, rec.Parent, rec.Scope, rec.Root, key); err != nil {
			return err
		}
		db.invalidateLocked(key)
		return nil
	}); err != nil {
		t.Fatalf("legacy identity RMW(%q): %v", key, err)
	}
	s.clearLastTouched(key)
}

// TestWorkflowPreferSubagentSessionOverrideSurvivesLegacyWriterReopen pins the
// Row 84 compatibility claim: workflow.prefer_subagent at ScopeSession is an
// ordinary key in the existing T0 identity.Overrides map, so a legacy writer's
// selective identity/agenda read-modify-write neither drops it nor is broken
// by it, and an unrelated existing preference.max-delegation entry survives
// every step through a fresh store reopen on the same sessions.db.
func TestWorkflowPreferSubagentSessionOverrideSurvivesLegacyWriterReopen(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	const (
		preferKey = "workflow.prefer_subagent"
		otherKey  = "preference.max-delegation"
	)

	writer := newSessionStore()
	key, err := writer.mint("/work/lead", roleDelegate, "")
	if err != nil {
		t.Fatalf("mint: %v", err)
	}

	// Legacy write 1: pre-existing unrelated preference plus an unrelated
	// identity field.
	legacyIdentityRMW(t, writer, key, func(r *sessionKeyRecord) {
		r.Overrides = map[string]string{otherKey: "3"}
		r.Note = "legacy-note-1"
	})

	// New-code write: the session-scope workflow.prefer_subagent override.
	if err := writer.setOverride(key, preferKey, "off"); err != nil {
		t.Fatalf("setOverride(%q): %v", preferKey, err)
	}

	// Legacy write 2: selective RMW changing an unrelated identity field, then
	// a different part (agenda) updated on its own.
	legacyIdentityRMW(t, writer, key, func(r *sessionKeyRecord) {
		r.Note = "legacy-note-2"
	})
	sessionTestExec(t, writer, key, `UPDATE sessions SET agenda = ? WHERE key = ?`,
		[]byte(`{"mode":{"legacy":true}}`), key)

	// Reopen: a fresh store over the same cache home.
	reopened := newSessionStore()
	if v, ok := reopened.getOverride(key, preferKey); !ok || v != "off" {
		t.Fatalf("reopened %s = (%q, %v), want (\"off\", true)", preferKey, v, ok)
	}
	if v, ok := reopened.getOverride(key, otherKey); !ok || v != "3" {
		t.Fatalf("reopened %s = (%q, %v), want (\"3\", true)", otherKey, v, ok)
	}
	d, err := reopened.dirs()
	if err != nil {
		t.Fatalf("dirs: %v", err)
	}
	rec, ok := reopened.readRecord(d, key, partKey|partAgenda)
	if !ok {
		t.Fatalf("reopened readRecord(%q) failed", key)
	}
	if rec.Note != "legacy-note-2" {
		t.Fatalf("reopened note = %q, want legacy-note-2", rec.Note)
	}
	if len(rec.Overrides) != 2 {
		t.Fatalf("reopened overrides = %v, want exactly the two entries", rec.Overrides)
	}
	if _, ok := rec.Agenda["mode"]; !ok {
		t.Fatalf("reopened agenda = %v, want legacy mode entry", rec.Agenda)
	}
}
