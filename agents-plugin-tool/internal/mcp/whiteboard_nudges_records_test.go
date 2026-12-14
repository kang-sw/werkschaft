package mcp

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func sharedNudgeDBFixture(t *testing.T) (*WhiteboardNudges, *SessionRecordCaches, *sessionStore, nudgeTarget) {
	t.Helper()
	cacheRoot := wstestutil.CanonicalTempDir(t)
	projectRoot := wstestutil.CanonicalTempDir(t)
	n := NewWhiteboardNudges(filepath.Join(cacheRoot, "dashboard"), nil, io.Discard)
	caches := NewSessionRecordCaches()
	wstestutil.CloseBeforeTempDir(t, func() error {
		n.Close()
		return caches.Close()
	})
	if err := caches.BindSessions(n.cache); err != nil {
		t.Fatalf("BindSessions: %v", err)
	}
	n.ShareSessionRecords(caches)
	target := nudgeTarget{"shared-nudge-lead", projectRoot}
	mustClaimSessionDBKey(t, caches.sessionDB, target.key, sessionKeyRecord{
		Scope: string(roleLead),
		Root:  target.root,
	}, "", nudgeNow)
	return n, caches, &sessionStore{cacheHome: n.cache, records: caches}, target
}

func nudgeSessionDBIdentityCached(db *sessionDB, key string) bool {
	db.mu.Lock()
	defer db.mu.Unlock()
	_, ok := db.peekIdentityLocked(key)
	return ok
}

func TestWhiteboardNudgeSharedDiscoveryAndActiveMemoryLookup(t *testing.T) {
	n, caches, store, target := sharedNudgeDBFixture(t)
	targets := []nudgeTarget{target}
	for i := range 12 {
		next := nudgeTarget{fmt.Sprintf("shared-nudge-%02d", i), target.root}
		mustClaimSessionDBKey(t, caches.sessionDB, next.key, sessionKeyRecord{
			Scope: string(roleLead),
			Root:  next.root,
		}, "", nudgeNow)
		targets = append(targets, next)
	}

	beforeIO := wsstate.FileIOCounters()
	if got := n.discover(); len(got) != len(targets) {
		t.Fatalf("discovered %d targets, want %d", len(got), len(targets))
	}
	for _, item := range targets {
		if !n.discoverTarget(item) {
			t.Fatalf("discoverTarget rejected %v", item)
		}
		if !nudgeSessionDBIdentityCached(caches.sessionDB, item.key) {
			t.Fatalf("active identity cache missing %q", item.key)
		}
	}
	if got := recordIODelta(beforeIO, ""); got != 0 {
		t.Fatalf("bound DB discovery/pokes touched filesystem: all-site I/O=%d", got)
	}

	// Direct SQL mutation without cache invalidation still hits active RAM;
	// explicit invalidation via sessionTestExec forces a fresh SQLite read.
	delegateJSON := fmt.Sprintf(`{"schema_version":%d,"root":%q,"scope":"delegate"}`, sessionRecordSchemaVersion, target.root)
	caches.sessionDB.mu.Lock()
	_, err := caches.sessionDB.db.ExecContext(context.Background(), `UPDATE sessions SET scope = 'delegate', identity = ? WHERE key = ?`, []byte(delegateJSON), target.key)
	caches.sessionDB.mu.Unlock()
	if err != nil {
		t.Fatalf("raw SQL update: %v", err)
	}
	if !n.discoverTarget(target) {
		t.Fatal("active memory cache did not serve cached identity before invalidation")
	}

	sessionTestExec(t, store, target.key, `UPDATE sessions SET scope = 'delegate', identity = ? WHERE key = ?`, []byte(delegateJSON), target.key)
	if nudgeSessionDBIdentityCached(caches.sessionDB, target.key) {
		t.Fatal("sessionTestExec did not invalidate active memory cache")
	}
	if n.discoverTarget(target) {
		t.Fatal("invalidated target retained stale lead identity")
	}
	if n.known[target.key].Scope != string(roleDelegate) {
		t.Fatalf("known scope = %q, want delegate", n.known[target.key].Scope)
	}
	if !nudgeSessionDBIdentityCached(caches.sessionDB, target.key) {
		t.Fatal("discoverTarget did not repopulate active memory cache")
	}

	// writeParts updates active memory in place with zero filesystem I/O.
	d, err := store.dirs()
	if err != nil {
		t.Fatal(err)
	}
	beforeIO = wsstate.FileIOCounters()
	if err := store.writeParts(d, target.key, &sessionRecord{
		sessionKeyRecord: sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Root: target.root, Scope: string(roleLead)},
	}, partKey); err != nil {
		t.Fatalf("writeParts: %v", err)
	}
	if !n.discoverTarget(target) {
		t.Fatal("writeParts did not update active identity cache")
	}
	if got := recordIODelta(beforeIO, ""); got != 0 {
		t.Fatalf("writeParts + discoverTarget all-site I/O=%d, want 0", got)
	}

	// Deleting the session evicts active memory and clears known evidence.
	sessionTestDelete(t, store, target.key)
	if nudgeSessionDBIdentityCached(caches.sessionDB, target.key) {
		t.Fatal("sessionTestDelete retained active memory entry")
	}
	if n.discoverTarget(target) {
		t.Fatal("deleted key still discovered")
	}
	if _, ok := n.known[target.key]; ok {
		t.Fatal("deleted key retained in known evidence")
	}
}

func TestWhiteboardNudgeSharedIdentityAndMarkerAuthority(t *testing.T) {
	t.Run("identity_validation", func(t *testing.T) {
		n, caches, store, target := sharedNudgeDBFixture(t)
		db := caches.sessionDB

		mustClaimSessionDBKey(t, db, "delegate-key", sessionKeyRecord{Scope: string(roleDelegate), Root: target.root}, "", nudgeNow)
		mustClaimSessionDBKey(t, db, "child-lead-key", sessionKeyRecord{Scope: string(roleLead), Parent: target.key, Root: target.root}, "", nudgeNow)
		mustClaimSessionDBKey(t, db, "relative-root-key", sessionKeyRecord{Scope: string(roleLead), Root: "relative/root"}, "", nudgeNow)

		for _, row := range []struct {
			key      string
			identity []byte
		}{
			{"future-schema-key", []byte(fmt.Sprintf(`{"schema_version":%d,"root":%q,"scope":"lead"}`, sessionRecordSchemaVersion+1, target.root))},
			{"negative-schema-key", []byte(fmt.Sprintf(`{"schema_version":-1,"root":%q,"scope":"lead"}`, target.root))},
			{"corrupt-json-key", []byte("{")},
			{"../escape-key", []byte(fmt.Sprintf(`{"schema_version":%d,"root":%q,"scope":"lead"}`, sessionRecordSchemaVersion, target.root))},
		} {
			sessionTestExec(
				t, store, row.key,
				`INSERT INTO sessions (key, reply_id, parent, policy_parent, scope, root, last_touched_at, identity) VALUES (?, ?, '', '', 'lead', ?, ?, ?)`,
				row.key, wsmailbox.ReplyID(row.key), target.root, nudgeNow.UnixNano(), row.identity,
			)
		}

		want := map[nudgeTarget]time.Time{target: {}}
		if got := n.discover(); !reflect.DeepEqual(got, want) {
			t.Fatalf("discover = %+v, want only valid lead %+v", got, want)
		}
		for _, bad := range []nudgeTarget{
			{"delegate-key", target.root},
			{"child-lead-key", target.root},
			{"relative-root-key", "relative/root"},
			{"future-schema-key", target.root},
			{"negative-schema-key", target.root},
			{"corrupt-json-key", target.root},
			{"../escape-key", target.root},
		} {
			if n.discoverTarget(bad) {
				t.Fatalf("discoverTarget accepted invalid identity %v", bad)
			}
		}
	})

	t.Run("import_marker_authority_and_no_unimported_scan", func(t *testing.T) {
		cacheRoot := wstestutil.CanonicalTempDir(t)
		projectRoot := wstestutil.CanonicalTempDir(t)
		n := NewWhiteboardNudges(filepath.Join(cacheRoot, "dashboard"), nil, io.Discard)
		caches := NewSessionRecordCaches()
		wstestutil.CloseBeforeTempDir(t, func() error {
			n.Close()
			return caches.Close()
		})

		seeded := nudgeTarget{"pre-open-seeded-lead", projectRoot}
		nudgeWriteJSON(t, n.dirs().partPath(seeded.key, partKey), sessionKeyRecord{SchemaVersion: 2, Scope: string(roleLead), Root: projectRoot})

		if err := caches.BindSessions(n.cache); err != nil {
			t.Fatalf("BindSessions: %v", err)
		}
		n.ShareSessionRecords(caches)
		if got := sessionDBMetaValue(t, caches.sessionDB.db, sessionMetaImportComplete); got != "0" {
			t.Fatalf("import_complete before import = %q, want 0", got)
		}

		// Incomplete marker never triggers a directory scan during discover().
		beforeIO := wsstate.FileIOCounters()
		if got := n.discover(); len(got) != 0 {
			t.Fatalf("pre-import discover = %+v, want empty", got)
		}
		if delta := recordIODelta(beforeIO, "read_dir") + recordIODelta(beforeIO, "read_file"); delta != 0 {
			t.Fatalf("pre-import discover touched legacy disk: delta=%d", delta)
		}

		nudgeImportSessions(t, n)
		if got := sessionDBMetaValue(t, caches.sessionDB.db, sessionMetaImportComplete); got != "1" {
			t.Fatalf("import_complete after import = %q, want 1", got)
		}

		// Once import_complete=1 is committed, unimported legacy files are ignored.
		late := nudgeTarget{"late-legacy-lead", projectRoot}
		nudgeWriteJSON(t, n.dirs().legacyPath(late.key), sessionKeyRecord{Scope: string(roleLead), Root: projectRoot})
		nudgeImportSessions(t, n)

		beforeIO = wsstate.FileIOCounters()
		if got := n.discover(); !reflect.DeepEqual(got, map[nudgeTarget]time.Time{seeded: {}}) {
			t.Fatalf("post-complete discover = %+v, want %v", got, seeded)
		}
		if n.discoverTarget(late) {
			t.Fatal("post-complete discoverTarget imported late legacy key")
		}
		if delta := recordIODelta(beforeIO, ""); delta != 0 {
			t.Fatalf("post-complete discovery touched filesystem: all-site I/O=%d", delta)
		}
	})

	t.Run("newer_db_schema_fails_closed", func(t *testing.T) {
		cacheRoot := wstestutil.CanonicalTempDir(t)
		projectRoot := wstestutil.CanonicalTempDir(t)
		d := sessionDirs{
			sessions: filepath.Join(cacheRoot, sessionsDirName),
			legacy:   filepath.Join(cacheRoot, legacyKeysDirName),
		}
		db := openTestSessionDB(t, d, false)
		if _, err := db.db.Exec(`UPDATE session_meta SET value = ? WHERE key = ?`, strconv.Itoa(sessionDBSchemaVersion+1), sessionMetaSchemaVersion); err != nil {
			t.Fatalf("bump schema_version: %v", err)
		}
		if err := db.close(); err != nil {
			t.Fatalf("close newer DB: %v", err)
		}

		n := NewWhiteboardNudges(filepath.Join(cacheRoot, "dashboard"), nil, io.Discard)
		defer n.Close()
		if got := n.discover(); len(got) != 0 {
			t.Fatalf("newer DB schema discover = %+v, want empty", got)
		}
		if n.discoverTarget(nudgeTarget{"any-lead", projectRoot}) {
			t.Fatal("newer DB schema discoverTarget returned true")
		}
	})
}

func TestWhiteboardNudgeSharedDeliveryRevalidationBeforeEnqueue(t *testing.T) {
	f := newNudgeFixture(t)
	caches := NewSessionRecordCaches()
	wstestutil.CloseBeforeTempDir(t, caches.Close)
	if err := caches.BindSessions(f.n.cache); err != nil {
		t.Fatalf("BindSessions: %v", err)
	}
	f.n.ShareSessionRecords(caches)
	nudgeImportSessions(t, f.n)

	x := registrationLookupIndex(t, f.n.dir)
	f.n.SetRegistrationLookup(x.Registration)

	beforeIO := wsstate.FileIOCounters()
	gate := f.n.deliveryGate(f.target)
	if got := recordIODelta(beforeIO, ""); got != 0 {
		t.Fatalf("warm initial gate: all-site I/O=%d, want 0", got)
	}
	if !gate() {
		t.Fatal("fresh unchanged identity rejected")
	}

	store := &sessionStore{cacheHome: f.n.cache, records: caches}
	d, err := store.dirs()
	if err != nil {
		t.Fatal(err)
	}
	origSession := f.record.HarnessSession
	rec := sessionRecord{sessionKeyRecord: f.record}
	rec.SchemaVersion = sessionRecordSchemaVersion
	rec.HarnessSession = "external-replacement"
	if err := store.writeParts(d, f.target.key, &rec, partKey); err != nil {
		t.Fatalf("writeParts: %v", err)
	}
	if gate() {
		t.Fatal("cached initial identity hid harness replacement")
	}

	rec.HarnessSession = origSession
	if err := store.writeParts(d, f.target.key, &rec, partKey); err != nil {
		t.Fatalf("restore HarnessSession: %v", err)
	}
	if !gate() {
		t.Fatal("restored identity rejected")
	}

	// Final gate must bypass cached registration lookup on removal.
	regPath := wsdashboard.RegistrationPath(f.n.dir, f.row.ReplyID)
	if err := os.Remove(regPath); err != nil {
		t.Fatal(err)
	}
	if gate() {
		t.Fatal("final gate accepted removed registration")
	}
	if err := wsdashboard.WriteRegistration(f.n.dir, f.row); err != nil {
		t.Fatal(err)
	}

	// Vanished session row stops both final gate and process without resurrection.
	sessionTestDelete(t, store, f.target.key)
	if gate() {
		t.Fatal("final gate accepted deleted session")
	}
	f.n.process(f.target, nudgeNow.Add(8*time.Hour))
	if len(f.queue(t)) != 0 {
		t.Fatal("deleted session enqueued")
	}
	assertSessionRowMissing(t, caches.sessionDB.db, f.target.key)
}

func TestWhiteboardNudgeSharedCrossStoreAndVanishedSafety(t *testing.T) {
	t.Run("shared_cache_cross_store_updates", func(t *testing.T) {
		n, caches, _, target := sharedNudgeDBFixture(t)
		s1 := &sessionStore{cacheHome: n.cache, records: caches}
		s2 := &sessionStore{cacheHome: n.cache, records: caches}

		minted, err := s1.mint(target.root, roleLead, "")
		if err != nil {
			t.Fatalf("s1.mint: %v", err)
		}
		mintedTarget := nudgeTarget{minted, target.root}

		beforeIO := wsstate.FileIOCounters()
		got := n.discover()
		if !reflect.DeepEqual(got, map[nudgeTarget]time.Time{target: {}, mintedTarget: {}}) {
			t.Fatalf("discover after s1.mint = %+v", got)
		}
		if !n.discoverTarget(mintedTarget) {
			t.Fatal("discoverTarget missed key minted by s1")
		}
		if delta := recordIODelta(beforeIO, ""); delta != 0 {
			t.Fatalf("shared cross-store discovery all-site I/O=%d, want 0", delta)
		}

		if err := s2.mutateRecord(minted, partKey, func(r *sessionRecord) error {
			r.Scope = string(roleDelegate)
			return nil
		}); err != nil {
			t.Fatalf("s2.mutateRecord: %v", err)
		}
		if n.discoverTarget(mintedTarget) {
			t.Fatal("discoverTarget missed cross-store demotion from s2")
		}
		if got := n.discover(); !reflect.DeepEqual(got, map[nudgeTarget]time.Time{target: {}}) {
			t.Fatalf("discover after s2 demotion = %+v", got)
		}
	})

	t.Run("unbound_cross_store_updates_and_vanished_safety", func(t *testing.T) {
		cacheRoot := wstestutil.CanonicalTempDir(t)
		projectRoot := wstestutil.CanonicalTempDir(t)
		unbound := NewWhiteboardNudges(filepath.Join(cacheRoot, "dashboard"), nil, io.Discard)
		wstestutil.CloseBeforeTempDir(t, func() error { unbound.Close(); return nil })

		writer := newSessionStore()
		writer.cacheHome = unbound.cache
		k, err := writer.mint(projectRoot, roleLead, "")
		if err != nil {
			t.Fatalf("writer.mint: %v", err)
		}
		kt := nudgeTarget{k, projectRoot}

		if got := unbound.discover(); !reflect.DeepEqual(got, map[nudgeTarget]time.Time{kt: {}}) {
			t.Fatalf("unbound discover = %+v, want %v", got, kt)
		}
		if !unbound.discoverTarget(kt) {
			t.Fatal("unbound discoverTarget missed minted key")
		}

		if err := writer.mutateRecord(k, partKey, func(r *sessionRecord) error {
			r.Parent = "parent-key"
			return nil
		}); err != nil {
			t.Fatalf("writer.mutateRecord: %v", err)
		}
		if unbound.discoverTarget(kt) {
			t.Fatal("unbound discoverTarget missed cross-store parent update")
		}

		sessionTestDelete(t, writer, k)
		if got := unbound.discover(); len(got) != 0 {
			t.Fatalf("unbound discover after delete = %+v, want empty", got)
		}
		for _, bad := range []nudgeTarget{kt, {"../escape", projectRoot}, {"missing-key", projectRoot}} {
			if unbound.discoverTarget(bad) || unbound.deliveryGate(bad)() {
				t.Fatalf("invalid/vanished target %v accepted", bad)
			}
			unbound.process(bad, nudgeNow)
		}
	})
}

func TestWhiteboardNudgeRosterSQLSubset(t *testing.T) {
	n, caches, store, target := sharedNudgeDBFixture(t)
	var ids []string
	want := map[nudgeTarget]time.Time{}
	for i := range nudgeRosterReplyBatchSize*2 + 7 {
		key := fmt.Sprintf("roster-lead-%04d", i)
		mustClaimSessionDBKey(t, caches.sessionDB, key, sessionKeyRecord{Scope: string(roleLead), Root: target.root}, "", nudgeNow)
		ids = append(ids, wsmailbox.ReplyID(key))
		want[nudgeTarget{key, target.root}] = time.Time{}
	}
	for i := range 20 {
		mustClaimSessionDBKey(t, caches.sessionDB, fmt.Sprintf("historical-%d", i), sessionKeyRecord{Scope: string(roleLead), Root: target.root}, "", nudgeNow)
	}
	for _, raw := range []string{"{", fmt.Sprintf(`{"schema_version":%d,"root":%q,"scope":"lead"}`, sessionRecordSchemaVersion+1, target.root)} {
		key := fmt.Sprintf("invalid-%d", len(ids))
		sessionTestExec(t, store, key, `INSERT INTO sessions (key, reply_id, parent, policy_parent, scope, root, last_touched_at, identity) VALUES (?, ?, '', '', 'lead', ?, ?, ?)`, key, wsmailbox.ReplyID(key), target.root, nudgeNow.UnixNano(), []byte(raw))
		ids = append(ids, wsmailbox.ReplyID(key))
	}
	ready := make(chan struct{})
	close(ready)
	n.SetSessionRoster(ready, func() []string { return ids })
	before := wsstate.FileIOCounters()
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("subset has %d targets, want %d: %v", len(got), len(want), got)
	}
	if len(n.known) != len(want) {
		t.Fatalf("known=%d want %d", len(n.known), len(want))
	}
	if delta := recordIODelta(before, ""); delta != 0 {
		t.Fatalf("roster discovery filesystem I/O=%d", delta)
	}
	// A shrinking roster must discard historical collision evidence.
	ids = []string{wsmailbox.ReplyID(target.key)}
	if got := n.discover(); len(got) != 1 || len(n.known) != 1 {
		t.Fatalf("shrunk roster: %v known=%v", got, n.known)
	}
	ids = nil
	before = wsstate.FileIOCounters()
	if got := n.discover(); len(got) != 0 || len(n.known) != 0 {
		t.Fatalf("empty roster: %v known=%v", got, n.known)
	}
	if delta := recordIODelta(before, ""); delta != 0 {
		t.Fatalf("empty roster I/O=%d", delta)
	}
	// A poke for a freshly minted key participates before Index sees it.
	fresh := nudgeTarget{"new-pending-lead", target.root}
	mustClaimSessionDBKey(t, caches.sessionDB, fresh.key, sessionKeyRecord{Scope: string(roleLead), Root: fresh.root}, "", nudgeNow)
	if got := n.discoverForPending(map[nudgeTarget]bool{fresh: true}); !reflect.DeepEqual(got, map[nudgeTarget]time.Time{fresh: {}}) {
		t.Fatalf("pending discovery=%v", got)
	}
	if len(n.known) != 1 {
		t.Fatalf("pending known=%v", n.known)
	}
	if got := n.discover(); len(got) != 0 || len(n.known) != 0 {
		t.Fatalf("pending evidence survived next empty scan: %v", got)
	}
}

func TestWhiteboardNudgeRosterCloseBeforeReady(t *testing.T) {
	n, _, _, _ := sharedNudgeDBFixture(t)
	ready := make(chan struct{})
	var calls atomic.Int32
	n.SetSessionRoster(ready, func() []string { calls.Add(1); return nil })
	n.Start()
	done := make(chan struct{})
	go func() { n.Close(); close(done) }()
	wstestutil.WaitSignal(t, "nudger closes without roster readiness", done)
	if calls.Load() != 0 {
		t.Fatalf("roster queried before readiness: %d", calls.Load())
	}
}
