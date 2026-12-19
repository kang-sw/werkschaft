package mcp

import (
	"errors"
	"os"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestSessionAccessIdentityMintKeepsStoreOnlyBehavior(t *testing.T) {
	root, seed := hostedLoginEnv(t)
	t.Cleanup(seed.Close)
	t.Setenv(envHostedSession, "")
	lead, err := seed.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	hostedSessionEnv(t, lead)
	s := NewServer(root, "test")
	t.Cleanup(s.Close)
	childRoot := t.TempDir()

	caches := NewSessionRecordCaches()
	wstestutil.CloseBeforeTempDir(t, caches.Close)
	if err := caches.BindSessions(os.Getenv("WS_CACHE_HOME")); err != nil {
		t.Fatalf("BindSessions: %v", err)
	}
	s.sessions.records = caches

	before := sessionKeyFileCount(t, s)
	beforeCounts := map[string]int64{}
	caches.identityCounters(beforeCounts)
	beforeIO := wsstate.FileIOCounters()

	got, err := s.resolveSession(sessionAccess{mode: sessionAccessMintIdentity, root: childRoot, scope: roleLead, parent: lead})
	if err != nil || !got.found || got.key == "" || got.key == lead || got.root != childRoot || got.scope != roleLead || got.parent != lead || got.hosted {
		t.Fatalf("identity mint = %+v, %v", got, err)
	}
	afterCounts := map[string]int64{}
	caches.identityCounters(afterCounts)
	if afterCounts["record_cache_hits"] != beforeCounts["record_cache_hits"] ||
		afterCounts["record_cache_misses"] != beforeCounts["record_cache_misses"] ||
		afterCounts["record_cache_entries"] != beforeCounts["record_cache_entries"]+1 ||
		s.hostedKey != "" {
		t.Fatalf("store-only mint added an identity read or hosted adoption: before=%+v after=%+v hosted=%q", beforeCounts, afterCounts, s.hostedKey)
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - beforeIO["file_io_total"]; delta != 0 {
		t.Fatalf("store-only mint performed %d file ops", delta)
	}
	if delta := legacySessionIODelta(beforeIO); delta != 0 {
		t.Fatalf("store-only mint touched legacy session files: %d", delta)
	}

	beforeLookupIO := wsstate.FileIOCounters()
	entry, found := s.lookupSession(got.key)
	if !found || entry != got.entry() || entry.isTopLevelLead() {
		t.Fatalf("minted identity = %+v, %v; projected %+v", entry, found, got.entry())
	}
	afterLookupCounts := map[string]int64{}
	caches.identityCounters(afterLookupCounts)
	if afterLookupCounts["record_cache_hits"] != afterCounts["record_cache_hits"]+1 ||
		afterLookupCounts["record_cache_misses"] != afterCounts["record_cache_misses"] {
		t.Fatalf("minted identity lookup missed bound sessions.db cache: before=%+v after=%+v", afterCounts, afterLookupCounts)
	}
	if delta := legacySessionIODelta(beforeLookupIO); delta != 0 {
		t.Fatalf("minted identity lookup touched legacy session files: %d", delta)
	}

	row := sessionTestRow(t, s.sessions, got.key)
	if row.root != childRoot || row.scope != string(roleLead) || row.parent != lead || row.replyID != wsmailbox.ReplyID(got.key) {
		t.Fatalf("sessions.db row = (%q, %q, %q, %q)", row.root, row.scope, row.parent, row.replyID)
	}
	if after := sessionKeyFileCount(t, s); after != before+1 {
		t.Fatalf("identity mint created %d records, want one", after-before)
	}

	// Actual sessions.db failure must fail mint cleanly without hosted probe or legacy fallback.
	if err := caches.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	beforeFailIO := wsstate.FileIOCounters()
	if failed, failErr := s.resolveSession(sessionAccess{mode: sessionAccessMintIdentity, root: childRoot, scope: roleLead, parent: lead}); !errors.Is(failErr, errSessionDBClosed) || failed.found || failed.key != "" || s.hostedKey != "" {
		t.Fatalf("closed sessions.db mint = (%+v, %v), hosted=%q", failed, failErr, s.hostedKey)
	}
	if delta := legacySessionIODelta(beforeFailIO); delta != 0 {
		t.Fatalf("closed sessions.db mint touched legacy session files: %d", delta)
	}
}
