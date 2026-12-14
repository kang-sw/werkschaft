package mcp

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// session_lineage_wiring_test.go proves the lineage index's wiring into
// children, claim, prune and the shared records' Close. The index's own
// regression coverage lives in session_lineage_test.go.

// lineageWiringStore returns a standalone store on a fresh cache root and its
// lineage, whose clock runs an hour ahead so fresh root mtimes never make the
// stamp racy (the racy-window rule is covered elsewhere).
func lineageWiringStore(t *testing.T) (*sessionStore, sessionDirs, *sessionLineage) {
	t.Helper()
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	s := newSessionStore()
	d, err := s.dirs()
	if err != nil {
		t.Fatalf("dirs: %v", err)
	}
	l := s.lineage(d)
	l.now = func() time.Time { return time.Now().Add(time.Hour) }
	return s, d, l
}

func childKeys(children []sessionChild) []string {
	keys := make([]string, 0, len(children))
	for _, c := range children {
		keys = append(keys, c.key)
	}
	return keys
}

func TestLineageWiringMintWritesThroughAndSteadyStateSkipsListing(t *testing.T) {
	s, d, l := lineageWiringStore(t)
	root := t.TempDir()
	lead, err := s.mint(root, roleLead, "")
	if err != nil {
		t.Fatalf("mint lead: %v", err)
	}
	child, err := s.mint(root, roleDelegate, lead)
	if err != nil {
		t.Fatalf("mint child: %v", err)
	}
	if _, err := os.Stat(lineageDBPath(d)); !os.IsNotExist(err) {
		t.Fatalf("mint created the index (stat err %v); want none before a refresh", err)
	}

	before := l.stats()
	got, err := s.children(lead, 0)
	if err != nil {
		t.Fatalf("children: %v", err)
	}
	if keys := childKeys(got); len(keys) != 1 || keys[0] != child {
		t.Fatalf("children = %v, want [%s]", keys, child)
	}
	first := l.stats()
	if first.listings-before.listings != 1 || first.discoverReads != before.discoverReads {
		t.Fatalf("cold call: listings +%d, discoverReads +%d; want one listing and no reads of minted keys",
			first.listings-before.listings, first.discoverReads-before.discoverReads)
	}
	if first.dbWrites-before.dbWrites != 1 {
		t.Fatalf("cold call committed %d index writes, want 1 (the minted edges)", first.dbWrites-before.dbWrites)
	}

	if _, err := s.children(lead, 0); err != nil {
		t.Fatalf("children again: %v", err)
	}
	second := l.stats()
	if second.listings != first.listings || second.discoverReads != first.discoverReads || second.dbOpens != first.dbOpens {
		t.Fatalf("steady call listed/read/opened: before %+v after %+v", first, second)
	}
}

func TestLineageWiringOutOfBandChildIsDiscovered(t *testing.T) {
	s, d, l := lineageWiringStore(t)
	root := t.TempDir()
	writeSessionRecordForTest(t, s, "oob-lead-00", root, roleLead, "")
	// Backdate sessions/ before warming so the out-of-band mkdir below always
	// advances its mtime past coarse filesystem ticks.
	backdateMtime(t, d.sessions, time.Minute)
	if got, err := s.children("oob-lead-00", 1); err != nil || len(got) != 0 {
		t.Fatalf("children before = %v, %v; want empty", got, err)
	}
	writeSessionRecordForTest(t, s, "oob-child-00", root, roleDelegate, "oob-lead-00")
	before := l.stats()
	got, err := s.children("oob-lead-00", 1)
	if err != nil {
		t.Fatalf("children: %v", err)
	}
	if keys := childKeys(got); len(keys) != 1 || keys[0] != "oob-child-00" {
		t.Fatalf("children = %v, want [oob-child-00]", keys)
	}
	if reads := l.stats().discoverReads - before.discoverReads; reads != 1 {
		t.Fatalf("discovery read %d records, want only the new key", reads)
	}
}

func TestLineageWiringUnknownParentBuildsNothing(t *testing.T) {
	s, d, l := lineageWiringStore(t)
	got, err := s.children("missing-key-00", 0)
	if err != nil || len(got) != 0 {
		t.Fatalf("children(unknown) = %v, %v; want empty", got, err)
	}
	if st := l.stats(); st.validations != 0 || st.listings != 0 {
		t.Fatalf("unknown parent validated the index: %+v", st)
	}
	if _, err := os.Stat(lineageDBPath(d)); !os.IsNotExist(err) {
		t.Fatalf("unknown parent created the index (stat err %v)", err)
	}
}

func TestLineageWiringPruneInvalidates(t *testing.T) {
	s, d, l := lineageWiringStore(t)
	root := t.TempDir()
	lead, err := s.mint(root, roleLead, "")
	if err != nil {
		t.Fatalf("mint lead: %v", err)
	}
	stale, err := s.mint(root, roleDelegate, lead)
	if err != nil {
		t.Fatalf("mint child: %v", err)
	}
	if got, err := s.children(lead, 0); err != nil || len(got) != 1 {
		t.Fatalf("children before prune = %v, %v; want one child", got, err)
	}
	backdateMtime(t, d.partPath(stale, partKey), keyRetentionAge+time.Hour)
	s.maybePrune()
	l.mu.Lock()
	dirty := l.dirty
	l.mu.Unlock()
	if !dirty {
		t.Fatalf("maybePrune removed %s but left the lineage clean", stale)
	}
	got, err := s.children(lead, 0)
	if err != nil {
		t.Fatalf("children after prune: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("children after prune = %v, want empty", childKeys(got))
	}
}

func TestLineageWiringSharedRecordsPersistAndClose(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	records := NewSessionRecordCaches()
	t.Cleanup(func() { _ = records.Close() })
	s := newSessionStore()
	s.records = records
	d, err := s.dirs()
	if err != nil {
		t.Fatalf("dirs: %v", err)
	}
	l := s.lineage(d)
	if !l.persistent || l != records.cache(d).lineageIndex() {
		t.Fatalf("shared store's lineage is not the records' persistent one")
	}
	root := t.TempDir()
	lead, err := s.mint(root, roleLead, "")
	if err != nil {
		t.Fatalf("mint lead: %v", err)
	}
	child, err := s.mint(root, roleDelegate, lead)
	if err != nil {
		t.Fatalf("mint child: %v", err)
	}
	got, err := s.children(lead, 1)
	if err != nil {
		t.Fatalf("children: %v", err)
	}
	if keys := childKeys(got); len(keys) != 1 || keys[0] != child {
		t.Fatalf("children = %v, want [%s]", keys, child)
	}
	l.mu.Lock()
	open := l.db != nil
	l.mu.Unlock()
	if !open {
		t.Fatalf("persistent lineage closed its handle after a refresh")
	}
	if err := records.Close(); err != nil {
		t.Fatalf("records.Close: %v", err)
	}
	l.mu.Lock()
	open = l.db != nil
	l.mu.Unlock()
	if open {
		t.Fatalf("records.Close left the lineage handle open")
	}

	// A fresh process reads the persisted edges instead of the key files.
	fresh := newSessionStore()
	fl := fresh.lineage(d)
	if _, err := fresh.children(lead, 1); err != nil {
		t.Fatalf("fresh children: %v", err)
	}
	if st := fl.stats(); st.dbRowsRead != 2 || st.discoverReads != 0 {
		t.Fatalf("fresh store: rows read %d, discovery reads %d; want 2 and 0", st.dbRowsRead, st.discoverReads)
	}
}
