package mcp

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestSubleadMarkerSharedAndUnsharedProvenance verifies SQL-backed sub-lead
// provenance for both bound shared daemon registries (zero filesystem I/O,
// cross-server visibility, no retired memoization) and unshared per-op stores.
func TestSubleadMarkerSharedAndUnsharedProvenance(t *testing.T) {
	t.Run("shared", func(t *testing.T) {
		f := newWhiteboardFixture(t)
		defer f.s.Close()
		seedLeadBoard(t, f.s, f.key, subleadSeed)

		caches := NewSessionRecordCaches()
		wstestutil.CloseBeforeTempDir(t, caches.Close)
		if err := caches.BindSessions(os.Getenv("WS_CACHE_HOME")); err != nil {
			t.Fatalf("BindSessions: %v", err)
		}
		f.s.sessions.records = caches
		f.s.sessions.boards.ShareSessionRecords(caches)

		peer := NewServerWithOptions(ServerOptions{
			Root:           f.root,
			Version:        "test",
			BoardOwner:     true,
			Boards:         f.s.sessions.boards,
			SessionRecords: caches,
		})
		defer peer.Close()

		sub := mintSublead(t, f.s, f.root, f.key, "ticket-runner")
		plain, err := f.s.sessions.mint(f.root, roleLead, f.key)
		if err != nil {
			t.Fatal(err)
		}

		for _, srv := range []*Server{f.s, peer} {
			if resp := callToolOnce(t, srv, 1, "whiteboard.query", map[string]any{"session_key": sub}); isToolError(resp) {
				t.Fatalf("sub-lead whiteboard.query: %s", toolText(t, resp))
			}
			if resp := callToolOnce(t, srv, 2, "whiteboard.query", map[string]any{"session_key": plain}); !isToolError(resp) {
				t.Fatalf("unmarked parented lead unexpectedly allowed: %s", toolText(t, resp))
			}
		}

		beforeIO := wsstate.FileIOCounters()
		if author, ok := peer.sessions.subleadPlaybook(sub); !ok || author != "ticket-runner" {
			t.Fatalf("shared subleadPlaybook(sub) = (%q, %v), want (ticket-runner, true)", author, ok)
		}
		if _, ok := peer.sessions.subleadPlaybook(plain); ok {
			t.Fatal("unmarked key must stay unmarked")
		}
		if delta := recordIODelta(beforeIO, ""); delta != 0 {
			t.Fatalf("shared subleadPlaybook touched filesystem: I/O=%d", delta)
		}

		// Clearing the SQL column immediately removes authority across all stores.
		sessionTestExec(t, f.s.sessions, sub, `UPDATE sessions SET sublead = NULL WHERE key = ?`, sub)
		if author, ok := f.s.sessions.subleadPlaybook(sub); ok || author != "" {
			t.Fatalf("owner cleared subleadPlaybook = (%q, %v), want empty/false", author, ok)
		}
		if author, ok := peer.sessions.subleadPlaybook(sub); ok || author != "" {
			t.Fatalf("cleared subleadPlaybook = (%q, %v), want empty/false", author, ok)
		}
		for _, srv := range []*Server{f.s, peer} {
			if resp := callToolOnce(t, srv, 3, "whiteboard.query", map[string]any{"session_key": sub}); !isToolError(resp) {
				t.Fatalf("cleared sub-lead unexpectedly allowed: %s", toolText(t, resp))
			}
		}
		assertNoLegacySessionDirs(t, f.s.sessions)
	})

	t.Run("unshared", func(t *testing.T) {
		cacheRoot := wstestutil.CanonicalTempDir(t)
		t.Setenv("WS_CACHE_HOME", cacheRoot)

		s1 := newSessionStore()
		s2 := newSessionStore()
		sub, err := s1.mint("/w", roleLead, "")
		if err != nil {
			t.Fatal(err)
		}
		plain, err := s1.mint("/w", roleLead, sub)
		if err != nil {
			t.Fatal(err)
		}
		if err := s1.writeSubleadMarker(sub, "ticket-runner"); err != nil {
			t.Fatal(err)
		}
		if author, ok := s2.subleadPlaybook(sub); !ok || author != "ticket-runner" {
			t.Fatalf("unshared peer subleadPlaybook = (%q, %v), want (ticket-runner, true)", author, ok)
		}
		if _, ok := s2.subleadPlaybook(plain); ok {
			t.Fatal("unshared unmarked key must stay unmarked")
		}
		if err := s2.writeSubleadMarker(plain, "peer-pb"); err != nil {
			t.Fatal(err)
		}
		if author, ok := s1.subleadPlaybook(plain); !ok || author != "peer-pb" {
			t.Fatalf("unshared reverse visibility = (%q, %v), want (peer-pb, true)", author, ok)
		}
		assertNoLegacySessionDirs(t, s1)

		// Per-op unshared handles close before returning, so BindSessions succeeds immediately.
		caches := NewSessionRecordCaches()
		wstestutil.CloseBeforeTempDir(t, caches.Close)
		if err := caches.BindSessions(cacheRoot); err != nil {
			t.Fatalf("BindSessions after unshared marker ops: %v", err)
		}
	})
}

func TestSubleadMarkerRetriesReadError(t *testing.T) {
	t.Run("sql_malformed_and_closed_fail_closed", func(t *testing.T) {
		cacheRoot := wstestutil.CanonicalTempDir(t)
		t.Setenv("WS_CACHE_HOME", cacheRoot)
		s := newSessionStore()
		d, err := s.dirs()
		if err != nil {
			t.Fatal(err)
		}
		key := "retry-marker-00"
		payload := []byte(`{"schema_version":2,"root":"/w","scope":"lead"}`)
		if claimed, err := s.claimKey(d, key, payload); err != nil || !claimed {
			t.Fatalf("claimKey = (%v, %v), want (true, nil)", claimed, err)
		}

		for _, bad := range [][]byte{[]byte(`{bad-json`), []byte(`{"playbook":"   "}`)} {
			sessionTestExec(t, s, key, `UPDATE sessions SET sublead = ? WHERE key = ?`, bad, key)
			if _, ok := s.subleadPlaybook(key); ok {
				t.Fatalf("malformed/blank SQL marker %q authorized key", bad)
			}
		}

		sessionTestExec(t, s, key, `UPDATE sessions SET sublead = ? WHERE key = ?`, []byte(`{"playbook":"sql-repaired"}`), key)
		if author, ok := s.subleadPlaybook(key); !ok || author != "sql-repaired" {
			t.Fatalf("retry after direct SQL repair = (%q, %v), want (sql-repaired, true)", author, ok)
		}
		if err := s.writeSubleadMarker(key, "ticket-runner"); err != nil {
			t.Fatal(err)
		}
		if author, ok := s.subleadPlaybook(key); !ok || author != "ticket-runner" {
			t.Fatalf("retry after SQL repair = (%q, %v), want (ticket-runner, true)", author, ok)
		}

		if _, ok := s.subleadPlaybook("../bad"); ok {
			t.Fatal("path-unsafe key authorized")
		}
		if _, ok := s.subleadPlaybook("missing-marker-00"); ok {
			t.Fatal("missing key authorized")
		}
		if err := s.writeSubleadMarker("missing-marker-00", "x"); !errors.Is(err, errSessionNotFound) {
			t.Fatalf("writeSubleadMarker(missing) = %v, want errSessionNotFound", err)
		}

		caches := NewSessionRecordCaches()
		wstestutil.CloseBeforeTempDir(t, caches.Close)
		if err := caches.BindSessions(cacheRoot); err != nil {
			t.Fatalf("BindSessions: %v", err)
		}
		sShared := &sessionStore{records: caches}
		if err := caches.Close(); err != nil {
			t.Fatal(err)
		}
		if _, ok := sShared.subleadPlaybook(key); ok {
			t.Fatal("closed registry authorized key")
		}
		if err := sShared.writeSubleadMarker(key, "other"); !errors.Is(err, errSessionDBClosed) {
			t.Fatalf("closed writeSubleadMarker = %v, want errSessionDBClosed", err)
		}
	})

	t.Run("legacy_read_through_retries_unreadable_marker", func(t *testing.T) {
		// Genuine legacy import fixture seeded on disk before opening sessions.db.
		_, d := newSessionDBTestDirs(t)
		t.Setenv("WS_CACHE_HOME", d.cacheRoot())
		s := newSessionStore()

		key := "retry-legacy-00"
		writeSplitFixtureFile(t, d, key, partKey.fileName(), []byte(`{"schema_version":2,"root":"/w","scope":"lead"}`), time.Now())
		markerPath := filepath.Join(d.keyDir(key), subleadMarkerName)
		// A directory gives a portable non-ENOENT read failure, even as root.
		if err := os.MkdirAll(markerPath, 0o755); err != nil {
			t.Fatal(err)
		}

		if _, ok := s.subleadPlaybook(key); ok {
			t.Fatal("an unreadable legacy marker authorized the key")
		}
		if err := s.withSessionDB(d, func(db *sessionDB) error {
			assertSessionRowMissing(t, db.db, key)
			return nil
		}); err != nil {
			t.Fatal(err)
		}

		if err := os.Remove(markerPath); err != nil {
			t.Fatal(err)
		}
		writeSplitFixtureFile(t, d, key, subleadMarkerName, []byte(`{"playbook":"ticket-runner"}`), time.Now())

		if author, ok := s.subleadPlaybook(key); !ok || author != "ticket-runner" {
			t.Fatalf("legacy read-through retry = (%q, %v), want (ticket-runner, true)", author, ok)
		}
		if row := sessionTestRow(t, s, key); !row.sublead.Valid || row.sublead.String != `{"playbook":"ticket-runner"}` {
			t.Fatalf("persisted sublead column = %+v", row.sublead)
		}
	})
}

func TestSubleadMarkerReclaimedKeyInvalidatesCache(t *testing.T) {
	for _, shared := range []bool{false, true} {
		mode := "unshared"
		if shared {
			mode = "shared"
		}
		t.Run(mode, func(t *testing.T) {
			cacheRoot := wstestutil.CanonicalTempDir(t)
			t.Setenv("WS_CACHE_HOME", cacheRoot)

			var caches *SessionRecordCaches
			if shared {
				caches = NewSessionRecordCaches()
				wstestutil.CloseBeforeTempDir(t, caches.Close)
				if err := caches.BindSessions(cacheRoot); err != nil {
					t.Fatalf("BindSessions: %v", err)
				}
			}
			s := &sessionStore{records: caches}
			peer := &sessionStore{records: caches}
			d, err := s.dirs()
			if err != nil {
				t.Fatal(err)
			}

			key := "reclaimed-marker-00"
			payload := []byte(`{"schema_version":2,"root":"/w","scope":"lead"}`)
			for _, marked := range []bool{true, false} {
				if claimed, err := s.claimKey(d, key, payload); err != nil || !claimed {
					t.Fatalf("initial claim = %v, %v", claimed, err)
				}
				if marked {
					if err := s.writeSubleadMarker(key, "old-playbook"); err != nil {
						t.Fatal(err)
					}
					if err := s.writePlaybookMarker(key, "old-playbook"); err != nil {
						t.Fatal(err)
					}
				}
				if _, ok := s.subleadPlaybook(key); ok != marked {
					t.Fatalf("initial marker = %v, want %v", ok, marked)
				}
				if _, ok := s.playbookMarkerOf(key); ok != marked {
					t.Fatalf("initial playbook marker = %v, want %v", ok, marked)
				}
				if _, ok := peer.subleadPlaybook(key); ok != marked {
					t.Fatalf("peer initial marker = %v, want %v", ok, marked)
				}
				if _, ok := peer.playbookMarkerOf(key); ok != marked {
					t.Fatalf("peer initial playbook marker = %v, want %v", ok, marked)
				}
				if claimedAgain, err := s.claimKey(d, key, payload); err != nil || claimedAgain {
					t.Fatalf("duplicate claim while active = (%v, %v), want (false, nil)", claimedAgain, err)
				}

				// Model retention pruning removing the row in sessions.db.
				sessionTestDelete(t, s, key)
				if _, ok := s.subleadPlaybook(key); ok {
					t.Fatal("deleted key retained sub-lead authority on owner")
				}
				if _, ok := s.playbookMarkerOf(key); ok {
					t.Fatal("deleted key retained playbook marker on owner")
				}
				if _, ok := peer.subleadPlaybook(key); ok {
					t.Fatal("deleted key retained sub-lead authority on peer")
				}
				if _, ok := peer.playbookMarkerOf(key); ok {
					t.Fatal("deleted key retained playbook marker on peer")
				}

				if claimed, err := s.claimKey(d, key, payload); err != nil || !claimed {
					t.Fatalf("reclaim = %v, %v", claimed, err)
				}
				// An unmarked successor must not inherit the old key's authority.
				if _, ok := s.subleadPlaybook(key); ok {
					t.Fatal("reclaimed key inherited sub-lead authority")
				}
				if _, ok := s.playbookMarkerOf(key); ok {
					t.Fatal("reclaimed key inherited playbook marker")
				}
				if _, ok := peer.subleadPlaybook(key); ok {
					t.Fatal("reclaimed key inherited sub-lead authority on peer")
				}
				if _, ok := peer.playbookMarkerOf(key); ok {
					t.Fatal("reclaimed key inherited playbook marker on peer")
				}
				sessionTestDelete(t, s, key)
			}
			assertNoLegacySessionDirs(t, s)
		})
	}
}
