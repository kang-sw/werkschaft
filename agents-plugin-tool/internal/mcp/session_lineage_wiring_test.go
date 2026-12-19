package mcp

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// session_lineage_wiring_test.go covers sessions.db lineage wiring into mint,
// children, deletion/reclaim, unknown-parent short-circuiting, unbound/bound
// interoperability, and SessionRecordCaches.BindSessions / Close.

func childKeys(children []sessionChild) []string {
	keys := make([]string, 0, len(children))
	for _, c := range children {
		keys = append(keys, c.key)
	}
	return keys
}

func TestLineageWiringMintVisibleWithoutListing(t *testing.T) {
	cacheRoot, d := lineageCacheHome(t)
	root := t.TempDir()
	records := boundLineageRecords(t, cacheRoot)
	s := newSessionStore()
	s.records = records

	lead, err := s.mint(root, roleLead, "")
	if err != nil {
		t.Fatalf("mint lead: %v", err)
	}
	child, err := s.mint(root, roleDelegate, lead)
	if err != nil {
		t.Fatalf("mint child: %v", err)
	}
	if _, err := os.Stat(filepath.Join(d.cacheRoot(), "session-lineage.db")); !os.IsNotExist(err) {
		t.Fatalf("mint created legacy session-lineage.db (stat err %v)", err)
	}

	beforeIO := wsstate.FileIOCounters()
	assertChildKeys(t, mustChildren(t, s, lead, 0), child)
	assertChildKeys(t, mustChildren(t, s, lead, 0), child)
	for _, op := range []string{"read_dir", "read_file"} {
		if delta := recordIODelta(beforeIO, op); delta != 0 {
			t.Fatalf("children after mint %s delta = %d, want 0", op, delta)
		}
	}
}

func TestLineageWiringUnboundAndBoundInterop(t *testing.T) {
	cacheRoot, _ := lineageCacheHome(t)
	root := t.TempDir()
	a := newSessionStore()
	b := newSessionStore()

	lead, err := a.mint(root, roleLead, "")
	if err != nil {
		t.Fatalf("mint lead: %v", err)
	}
	c1, err := a.mint(root, roleDelegate, lead)
	if err != nil {
		t.Fatalf("mint c1: %v", err)
	}
	assertChildKeys(t, mustChildren(t, a, lead, 0), c1)
	assertChildKeys(t, mustChildren(t, b, lead, 0), c1)

	c2, err := b.mint(root, roleDelegate, lead)
	if err != nil {
		t.Fatalf("mint c2 in b: %v", err)
	}
	both := []string{c1, c2}
	sort.Strings(both)
	assertChildKeys(t, mustChildren(t, a, lead, 0), both...)
	assertChildKeys(t, mustChildren(t, b, lead, 0), both...)

	// Bind a shared daemon cache over the unbound-populated sessions.db, add a
	// third child, close the bound cache, and verify an unbound store sees all.
	records := boundLineageRecords(t, cacheRoot)
	bound := newSessionStore()
	bound.records = records
	assertChildKeys(t, mustChildren(t, bound, lead, 0), both...)

	c3, err := bound.mint(root, roleDelegate, lead)
	if err != nil {
		t.Fatalf("mint c3 in bound: %v", err)
	}
	all := []string{c1, c2, c3}
	sort.Strings(all)
	assertChildKeys(t, mustChildren(t, bound, lead, 0), all...)

	if err := records.Close(); err != nil {
		t.Fatalf("records.Close: %v", err)
	}
	assertChildKeys(t, mustChildren(t, a, lead, 0), all...)
}

func TestLineageWiringUnknownParentDoesNothingAndScansNothing(t *testing.T) {
	cacheRoot, d := lineageCacheHome(t)
	// Seed a legacy directory so migration starts incomplete (!complete).
	writeSplitFixtureFile(t, d, "existing-legacy-00", "key.json", []byte(`{"schema_version":2,"root":"/w","scope":"lead"}`), time.Time{})
	records := boundLineageRecords(t, cacheRoot)
	s := newSessionStore()
	s.records = records

	beforeIO := wsstate.FileIOCounters()
	for _, unknown := range []string{"missing-key-00", "../bad"} {
		got, err := s.children(unknown, 0)
		if err != nil || len(got) != 0 {
			t.Fatalf("children(%q) = (%v, %v), want empty", unknown, got, err)
		}
	}
	if delta := recordIODelta(beforeIO, "read_dir"); delta != 0 {
		t.Fatalf("unknown parent listed %d directories, want 0", delta)
	}
	if _, err := os.Stat(filepath.Join(d.cacheRoot(), "session-lineage.db")); !os.IsNotExist(err) {
		t.Fatalf("unknown parent created legacy session-lineage.db (stat err %v)", err)
	}

	records.sessionDB.mu.Lock()
	defer records.sessionDB.mu.Unlock()
	assertSessionRowMissing(t, records.sessionDB.db, "missing-key-00")
	assertSessionRowMissing(t, records.sessionDB.db, "existing-legacy-00")
}

func TestLineageWiringDeletionAndReclaim(t *testing.T) {
	for _, bound := range []bool{false, true} {
		name := "unbound"
		if bound {
			name = "bound"
		}
		t.Run(name, func(t *testing.T) {
			cacheRoot, d := lineageCacheHome(t)
			root := t.TempDir()
			s := newSessionStore()
			if bound {
				s.records = boundLineageRecords(t, cacheRoot)
			}

			lead, err := s.mint(root, roleLead, "")
			if err != nil {
				t.Fatalf("mint lead: %v", err)
			}
			kid1, err := s.mint(root, roleDelegate, lead)
			if err != nil {
				t.Fatalf("mint kid1: %v", err)
			}
			kid2, err := s.mint(root, roleDelegate, lead)
			if err != nil {
				t.Fatalf("mint kid2: %v", err)
			}
			grand, err := s.mint(root, roleLeaf, kid1)
			if err != nil {
				t.Fatalf("mint grand: %v", err)
			}
			first := []string{kid1, kid2}
			sort.Strings(first)
			assertChildKeys(t, mustChildren(t, s, lead, 0), append(first, grand)...)

			payload, err := json.Marshal(sessionKeyRecord{
				SchemaVersion: sessionRecordSchemaVersion,
				Root:          root,
				Scope:         string(roleDelegate),
				Parent:        lead,
			})
			if err != nil {
				t.Fatal(err)
			}
			claimed, err := s.claimKeyWithPolicyParent(d, kid1, payload, "")
			if err != nil || claimed {
				t.Fatalf("claimKeyWithPolicyParent(%s) while live = (%v, %v), want (false, nil)", kid1, claimed, err)
			}

			sessionTestDelete(t, s, kid1)
			assertChildKeys(t, mustChildren(t, s, lead, 0), kid2)

			reclaimedPayload, err := json.Marshal(sessionKeyRecord{
				SchemaVersion: sessionRecordSchemaVersion,
				Root:          root,
				Scope:         string(roleLead),
				Parent:        lead,
			})
			if err != nil {
				t.Fatal(err)
			}
			reclaimed, err := s.claimKeyWithPolicyParent(d, kid1, reclaimedPayload, "")
			if err != nil || !reclaimed {
				t.Fatalf("reclaim claimKeyWithPolicyParent(%s) after delete = (%v, %v), want (true, nil)", kid1, reclaimed, err)
			}

			got := mustChildren(t, s, lead, 0)
			assertChildKeys(t, got, append(first, grand)...)
			if scope := childrenByKey(got)[kid1].scope; scope != roleLead {
				t.Fatalf("reclaimed %s scope = %q, want %q", kid1, scope, roleLead)
			}
		})
	}
}

func TestLineageWiringSharedRecordsBindCloseAndPersist(t *testing.T) {
	cacheRoot, _ := lineageCacheHome(t)
	root := t.TempDir()
	records := boundLineageRecords(t, cacheRoot)
	s := newSessionStore()
	s.records = records

	lead, err := s.mint(root, roleLead, "")
	if err != nil {
		t.Fatalf("mint lead: %v", err)
	}
	child, err := s.mint(root, roleDelegate, lead)
	if err != nil {
		t.Fatalf("mint child: %v", err)
	}
	assertChildKeys(t, mustChildren(t, s, lead, 1), child)

	records.mu.Lock()
	openBefore := records.sessionBound && records.sessionDB != nil
	records.mu.Unlock()
	if !openBefore {
		t.Fatal("BindSessions did not hold sessionDB open")
	}

	if err := records.Close(); err != nil {
		t.Fatalf("records.Close: %v", err)
	}
	records.mu.Lock()
	closedAfter := records.sessionClosed && records.sessionDB == nil
	records.mu.Unlock()
	if !closedAfter {
		t.Fatal("records.Close left sessionDB open")
	}

	if _, err := s.children(lead, 1); !errors.Is(err, errSessionDBClosed) {
		t.Fatalf("children after records.Close err = %v, want errSessionDBClosed", err)
	}

	// A fresh unbound store reads the persisted edges with zero directory scans
	// or legacy file reads.
	fresh := newSessionStore()
	beforeIO := wsstate.FileIOCounters()
	assertChildKeys(t, mustChildren(t, fresh, lead, 1), child)
	for _, op := range []string{"read_dir", "read_file"} {
		if delta := recordIODelta(beforeIO, op); delta != 0 {
			t.Fatalf("fresh unbound children %s delta = %d, want 0", op, delta)
		}
	}
}
