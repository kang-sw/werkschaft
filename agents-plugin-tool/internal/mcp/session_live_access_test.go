package mcp

import (
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestSessionAccessCachedReadsKeepTouchAndRevocationBounds(t *testing.T) {
	root, s := hostedLoginEnv(t)
	t.Setenv(envHostedSession, "")
	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * touchGuardWindow).Truncate(time.Second)
	sessionTestSetTouched(t, s.sessions, key, old)
	advance := intakeClock(s)

	if entry, found, transient := s.activeSession(key); !found || transient || entry.root != root {
		t.Fatalf("cold timer inspection = %+v, %v, %v", entry, found, transient)
	}
	if got := sessionTestTouched(t, s.sessions, key); !got.Equal(old) {
		t.Fatalf("timer inspection touched activity: got %v, want %v", got, old)
	}
	if entry, found := s.intakeSession(key); !found || entry.root != root {
		t.Fatalf("warm intake = %+v, %v", entry, found)
	}
	if got := sessionTestTouched(t, s.sessions, key); !got.After(old) {
		t.Fatalf("intake did not touch old activity: got %v, want after %v", got, old)
	}

	// Delete the SQL row while the intake cache is warm within intakeRecheck:
	// warm cache reads must keep serving without querying sessions.db, while
	// lookupSession observes revocation immediately.
	sessionTestDelete(t, s.sessions, key)
	for i := 0; i < 5; i++ {
		if _, found, transient := s.activeSession(key); !found || transient {
			t.Fatalf("warm activeSession %d hit sessions.db inside intakeRecheck: found=%v transient=%v", i, found, transient)
		}
		if _, found := s.intakeSession(key); !found {
			t.Fatalf("warm intakeSession %d hit sessions.db inside intakeRecheck", i)
		}
	}
	if _, found := s.lookupSession(key); found {
		t.Fatal("ordinary keyed access delayed revocation")
	}
	if _, found, transient := s.activeSession(key); !found || transient {
		t.Fatal("cached timer view changed before the existing recheck bound")
	}
	advance(intakeRecheck + time.Second)
	if _, found, transient := s.activeSession(key); found || transient {
		t.Fatalf("timer after revocation bound = found %v, transient %v", found, transient)
	}
	if _, found := s.intakeSession(key); found {
		t.Fatal("intake kept a revoked key beyond the existing recheck bound")
	}
}

func TestSessionAccessTimerRetainsTransientReadDistinction(t *testing.T) {
	root, s := hostedLoginEnv(t)
	d, err := s.sessions.dirs()
	if err != nil {
		t.Fatal(err)
	}
	cacheRoot := d.cacheRoot()
	r := NewSessionRecordCaches()
	wstestutil.CloseBeforeTempDir(t, r.Close)
	if err := r.BindSessions(cacheRoot); err != nil {
		t.Fatalf("BindSessions: %v", err)
	}
	s.sessions.records = r

	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}

	// Closing the bound sessions.db surfaces errSessionDBClosed -> sessionUnreadableError,
	// so cold activeSession reports transient=true while cold intakeSession refuses.
	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, found, transient := s.activeSession(key); found || !transient {
		t.Fatalf("unreadable timer inspection = found %v, transient %v", found, transient)
	}
	if _, found := s.intakeSession(key); found {
		t.Fatal("cold intake treated an unreadable identity as present")
	}

	r2 := NewSessionRecordCaches()
	wstestutil.CloseBeforeTempDir(t, r2.Close)
	if err := r2.BindSessions(cacheRoot); err != nil {
		t.Fatalf("rebind BindSessions: %v", err)
	}
	s.sessions.records = r2
	if _, found, transient := s.activeSession(key); !found || transient {
		t.Fatalf("recovered timer inspection = found %v, transient %v", found, transient)
	}
}
