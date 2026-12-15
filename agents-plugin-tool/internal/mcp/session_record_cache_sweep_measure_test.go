package mcp

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func boundRecordSweepFixture(t *testing.T) (*SessionRecordCaches, *DashboardSessionSource, *wsdashboard.Index, []wsdashboard.Registration, []string, *time.Time) {
	t.Helper()
	cacheRoot := wstestutil.CanonicalTempDir(t)
	configRoot := wstestutil.CanonicalTempDir(t)
	stateDir := wstestutil.CanonicalTempDir(t)
	root := wstestutil.CanonicalTempDir(t)
	t.Setenv("WS_CACHE_HOME", cacheRoot)
	t.Setenv("WS_CONFIG_HOME", configRoot)
	t.Setenv("WS_MCP_NO_DASHBOARD", "1")

	now := time.Now().Truncate(time.Second)
	external := newSessionStore()
	external.cacheHome = cacheRoot
	external.now = func() time.Time { return now }

	var keys []string
	var regs []wsdashboard.Registration
	for i := 0; i < 5; i++ {
		key, err := external.mint(root, roleLead, "")
		if err != nil {
			t.Fatal(err)
		}
		agenda := json.RawMessage(fmt.Sprintf(`{"sample":%d}`, i))
		if err := external.mutateRecordParts(key, partAgenda|partTodos, partAgenda|partTodos, func(r *sessionRecord) error {
			r.Agenda = map[string]json.RawMessage{"agenda": agenda}
			r.Todos = []todoItem{{Key: "step", Title: fmt.Sprintf("step-%d", i), Status: todoPending}}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		sessionTestSetTouched(t, external, key, now.Add(-time.Minute))
		keys = append(keys, key)

		reg := wsdashboard.Registration{
			ReplyID:      wsmailbox.ReplyID(key),
			Project:      root,
			Harness:      "claude",
			RegisteredAt: now.Format(time.RFC3339),
			HeartbeatAt:  now.Format(time.RFC3339),
		}
		regs = append(regs, reg)
		if err := wsdashboard.WriteRegistration(stateDir, reg); err != nil {
			t.Fatal(err)
		}
	}

	caches := NewSessionRecordCaches()
	caches.now = func() time.Time { return now }
	wstestutil.CloseBeforeTempDir(t, caches.Close)
	if err := caches.BindSessions(cacheRoot); err != nil {
		t.Fatalf("BindSessions: %v", err)
	}

	src := NewDashboardSessionSource()
	src.ShareSessionRecords(caches)
	src.now = caches.now
	src.stateDir = func() (string, error) { return stateDir, nil }

	idx := wsdashboard.NewIndex(wsdashboard.IndexOptions{Dir: stateDir, Source: src, Now: caches.now})
	idx.Refresh()
	return caches, src, idx, regs, keys, &now
}

func TestSessionRecordCacheSweepMeasurement(t *testing.T) {
	caches, _, idx, regs, _, now := boundRecordSweepFixture(t)
	warm := map[string]int64{}
	caches.identityCounters(warm)
	wantSessions := int64(len(regs))
	if warm["record_cache_entries"] != wantSessions || warm["record_cache_misses"] != wantSessions || warm["record_cache_hits"] != wantSessions {
		t.Fatalf("warm identity counters = %+v, want entries=%d misses=%d hits=%d", warm, wantSessions, wantSessions, wantSessions)
	}

	*now = now.Add(6 * time.Second)
	beforeIO := wsstate.FileIOCounters()
	before := map[string]int64{}
	caches.identityCounters(before)
	idx.Refresh()
	after := map[string]int64{}
	caches.identityCounters(after)

	hits := after["record_cache_hits"] - before["record_cache_hits"]
	misses := after["record_cache_misses"] - before["record_cache_misses"]
	evictions := after["record_cache_evictions"] - before["record_cache_evictions"]
	invalidations := after["record_cache_invalidations"] - before["record_cache_invalidations"]
	legacyIO := legacySessionIODelta(beforeIO)
	t.Logf("safety sweep: sessions=%d resident_identities=%d identity_hits=%d identity_misses=%d legacy_io=%d",
		len(regs), after["record_cache_entries"], hits, misses, legacyIO)

	// Each session's safety sweep validates identity once on lookup and once on
	// full-part assembly, hitting the bound identity cache with zero misses and
	// zero legacy session file I/O.
	wantHits := 2 * wantSessions
	if after["record_cache_entries"] != wantSessions || hits != wantHits || misses != 0 || evictions != 0 || invalidations != 0 || legacyIO != 0 {
		t.Fatalf("sweep counters=%+v deltas=(hits=%d misses=%d evictions=%d invalidations=%d legacyIO=%d), want entries=%d hits=%d zeros otherwise",
			after, hits, misses, evictions, invalidations, legacyIO, wantSessions, wantHits)
	}
}
