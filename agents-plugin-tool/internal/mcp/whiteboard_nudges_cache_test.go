package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestWhiteboardNudgeCacheMetadataAndAuthority(t *testing.T) {
	n, caches, store, target := sharedNudgeDBFixture(t)
	want := map[nudgeTarget]time.Time{target: {}}
	check := func(label string, expected map[nudgeTarget]time.Time) {
		t.Helper()
		if got := n.discover(); !reflect.DeepEqual(got, expected) {
			t.Fatalf("%s: got %v, want %v", label, got, expected)
		}
	}

	beforeIO := wsstate.FileIOCounters()
	check("cold", want)
	if rec, ok := n.identity(target); !ok || rec.Scope != string(roleLead) || rec.Root != target.root {
		t.Fatalf("cold identity = (%+v, %v), want lead", rec, ok)
	}
	if !nudgeSessionDBIdentityCached(caches.sessionDB, target.key) {
		t.Fatal("identity read did not populate active RAM cache")
	}
	check("warm", want)
	if !n.discoverTarget(target) {
		t.Fatal("warm discoverTarget rejected lead")
	}
	if delta := recordIODelta(beforeIO, ""); delta != 0 {
		t.Fatalf("bound SQL discovery/poke all-site I/O=%d, want 0", delta)
	}

	// Equal-length scope mutation via sessionStore updates SQLite and RAM immediately.
	beforeIO = wsstate.FileIOCounters()
	if err := store.mutateRecord(target.key, partKey, func(r *sessionRecord) error {
		r.Scope = "xxxx"
		return nil
	}); err != nil {
		t.Fatalf("mutateRecord(xxxx): %v", err)
	}
	check("same-size scope change", map[nudgeTarget]time.Time{})
	if n.discoverTarget(target) || n.known[target.key].Scope != "xxxx" {
		t.Fatalf("same-size write retained stale identity: known=%+v", n.known[target.key])
	}
	if _, ok := n.identity(target); ok {
		t.Fatal("delivery accepted mutated non-lead")
	}

	// Restoring via writeParts is visible to discover, discoverTarget, and identity.
	d, err := store.dirs()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.writeParts(d, target.key, &sessionRecord{
		sessionKeyRecord: sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Scope: string(roleLead), Root: target.root},
	}, partKey); err != nil {
		t.Fatalf("writeParts(restore): %v", err)
	}
	check("restored", want)
	if !n.discoverTarget(target) {
		t.Fatal("restored target rejected")
	}
	if _, ok := n.identity(target); !ok {
		t.Fatal("delivery rejected restored lead")
	}

	// Direct SQL write with invalidation forces a fresh SQL read (no stale RAM).
	delegateJSON, err := json.Marshal(sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Scope: string(roleDelegate), Root: target.root})
	if err != nil {
		t.Fatal(err)
	}
	sessionTestExec(t, store, target.key, `UPDATE sessions SET scope = 'delegate', identity = ? WHERE key = ?`, delegateJSON, target.key)
	// Seed a conflicting legacy disk file after import_complete=1; SQL remains authoritative.
	nudgeWriteJSON(t, n.dirs().partPath(target.key, partKey), sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Scope: string(roleLead), Root: target.root})
	check("sql delegate ignores legacy disk", map[nudgeTarget]time.Time{})
	if n.discoverTarget(target) {
		t.Fatal("discoverTarget resurrected lead from legacy disk")
	}
	if _, ok := n.identity(target); ok {
		t.Fatal("delivery accepted SQL-demoted lead")
	}
	if delta := recordIODelta(beforeIO, ""); delta != 0 {
		t.Fatalf("SQL authority checks touched filesystem: all-site I/O=%d, want 0", delta)
	}
}

func TestWhiteboardNudgeCacheFallbackErrorsAndRaces(t *testing.T) {
	t.Run("genuine_import_precedence_and_post_import_isolation", func(t *testing.T) {
		cacheRoot := wstestutil.CanonicalTempDir(t)
		projectRoot := wstestutil.CanonicalTempDir(t)
		n := NewWhiteboardNudges(filepath.Join(cacheRoot, "dashboard"), nil, io.Discard)
		caches := NewSessionRecordCaches()
		wstestutil.CloseBeforeTempDir(t, func() error {
			n.Close()
			return caches.Close()
		})

		d := n.dirs()
		legacy := nudgeTarget{"legacy-valid-lead", projectRoot}
		shadowed := nudgeTarget{"shadowed-split-lead", projectRoot}
		corrupt := nudgeTarget{"corrupt-legacy-lead", projectRoot}
		nudgeWriteJSON(t, d.legacyPath(legacy.key), sessionRecord{sessionKeyRecord: sessionKeyRecord{Scope: string(roleLead), Root: projectRoot}})
		nudgeWriteJSON(t, d.legacyPath(shadowed.key), sessionRecord{sessionKeyRecord: sessionKeyRecord{Scope: string(roleLead), Root: projectRoot}})
		nudgeWriteJSON(t, d.partPath(shadowed.key, partKey), sessionKeyRecord{SchemaVersion: 999, Scope: string(roleLead), Root: projectRoot})
		if err := os.MkdirAll(filepath.Dir(d.legacyPath(corrupt.key)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(d.legacyPath(corrupt.key), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}

		if err := caches.BindSessions(n.cache); err != nil {
			t.Fatalf("BindSessions: %v", err)
		}
		n.ShareSessionRecords(caches)
		if got := sessionDBMetaValue(t, caches.sessionDB.db, sessionMetaImportComplete); got != "0" {
			t.Fatalf("import_complete = %q, want 0", got)
		}

		beforeIO := wsstate.FileIOCounters()
		if got := n.discover(); len(got) != 0 {
			t.Fatalf("pre-import discover = %+v, want empty", got)
		}
		if delta := recordIODelta(beforeIO, "read_dir") + recordIODelta(beforeIO, "read_file") + recordIODelta(beforeIO, "lstat"); delta != 0 {
			t.Fatalf("pre-import discover touched legacy disk: delta=%d", delta)
		}

		nudgeImportSessions(t, n)
		want := map[nudgeTarget]time.Time{legacy: {}}
		if got := n.discover(); !reflect.DeepEqual(got, want) {
			t.Fatalf("post-import discover = %+v, want %+v", got, want)
		}
		if _, ok := n.identity(legacy); !ok {
			t.Fatal("imported legacy lead rejected by identity")
		}
		for _, bad := range []nudgeTarget{shadowed, corrupt} {
			if n.discoverTarget(bad) {
				t.Fatalf("discoverTarget accepted invalid imported key %v", bad)
			}
			if _, ok := n.identity(bad); ok {
				t.Fatalf("identity accepted invalid imported key %v", bad)
			}
		}

		// Repairing corrupt legacy disk post-import is ignored; SQL delete does not resurrect.
		nudgeWriteJSON(t, d.legacyPath(corrupt.key), sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Scope: string(roleLead), Root: projectRoot})
		store := &sessionStore{cacheHome: n.cache, records: caches}
		sessionTestDelete(t, store, legacy.key)
		beforeIO = wsstate.FileIOCounters()
		if got := n.discover(); len(got) != 0 {
			t.Fatalf("post-delete discover = %+v, want empty", got)
		}
		if n.discoverTarget(legacy) || n.discoverTarget(corrupt) {
			t.Fatal("post-import legacy files affected SQL authority")
		}
		if delta := recordIODelta(beforeIO, ""); delta != 0 {
			t.Fatalf("post-import discovery touched filesystem: all-site I/O=%d, want 0", delta)
		}
		if _, err := os.Stat(d.legacyPath(legacy.key)); err != nil {
			t.Fatalf("legacy rollback file mutated: %v", err)
		}
	})

	t.Run("malformed_rows_and_sql_errors_fail_closed", func(t *testing.T) {
		n, caches, store, target := sharedNudgeDBFixture(t)
		for _, bad := range []struct {
			key      string
			identity []byte
		}{
			{"bad-json-lead", []byte("{")},
			{"non-object-lead", []byte("[]")},
			{"future-schema-lead", []byte(fmt.Sprintf(`{"schema_version":%d,"root":%q,"scope":"lead"}`, sessionRecordSchemaVersion+1, target.root))},
			{"neg-schema-lead", []byte(fmt.Sprintf(`{"schema_version":-1,"root":%q,"scope":"lead"}`, target.root))},
			{"../bad-key", []byte(fmt.Sprintf(`{"schema_version":%d,"root":%q,"scope":"lead"}`, sessionRecordSchemaVersion, target.root))},
		} {
			sessionTestExec(
				t, store, bad.key,
				`INSERT INTO sessions (key, reply_id, parent, policy_parent, scope, root, last_touched_at, identity) VALUES (?, ?, '', '', 'lead', ?, ?, ?)`,
				bad.key, wsmailbox.ReplyID(bad.key), target.root, nudgeNow.UnixNano(), bad.identity,
			)
		}
		want := map[nudgeTarget]time.Time{target: {}}
		if got := n.discover(); !reflect.DeepEqual(got, want) {
			t.Fatalf("discover with malformed rows = %+v, want %+v", got, want)
		}
		for _, key := range []string{"bad-json-lead", "non-object-lead", "future-schema-lead", "neg-schema-lead", "../bad-key"} {
			badTarget := nudgeTarget{key, target.root}
			if n.discoverTarget(badTarget) {
				t.Fatalf("discoverTarget accepted malformed row %q", key)
			}
			if _, ok := n.identity(badTarget); ok {
				t.Fatalf("identity accepted malformed row %q", key)
			}
		}

		// Closed bound cache fails closed without panic or legacy fallback.
		if err := caches.Close(); err != nil {
			t.Fatalf("caches.Close: %v", err)
		}
		if got := n.discover(); len(got) != 0 {
			t.Fatalf("closed DB discover = %+v, want empty", got)
		}
		if n.discoverTarget(target) {
			t.Fatal("closed DB discoverTarget returned true")
		}
		if _, ok := n.identity(target); ok {
			t.Fatal("closed DB identity returned true")
		}
	})

	t.Run("db_schema_error_fails_closed_without_legacy_fallback", func(t *testing.T) {
		cacheRoot := wstestutil.CanonicalTempDir(t)
		projectRoot := wstestutil.CanonicalTempDir(t)
		d := sessionDirs{
			sessions: filepath.Join(cacheRoot, sessionsDirName),
			legacy:   filepath.Join(cacheRoot, legacyKeysDirName),
		}
		seed := nudgeTarget{"schema-err-lead", projectRoot}
		nudgeWriteJSON(t, d.partPath(seed.key, partKey), sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Scope: string(roleLead), Root: projectRoot})

		db := openTestSessionDB(t, d, false)
		if _, err := db.db.Exec(`UPDATE session_meta SET value = ? WHERE key = ?`, strconv.Itoa(sessionDBSchemaVersion+1), sessionMetaSchemaVersion); err != nil {
			t.Fatalf("bump schema_version: %v", err)
		}
		if err := db.close(); err != nil {
			t.Fatalf("close db: %v", err)
		}

		n := NewWhiteboardNudges(filepath.Join(cacheRoot, "dashboard"), nil, io.Discard)
		defer n.Close()
		if got := n.discover(); len(got) != 0 {
			t.Fatalf("newer DB schema discover = %+v, want empty", got)
		}
		if n.discoverTarget(seed) {
			t.Fatal("newer DB schema discoverTarget fell back to legacy")
		}
		if _, ok := n.identity(seed); ok {
			t.Fatal("newer DB schema identity fell back to legacy")
		}
	})
}

func TestWhiteboardNudgeCacheCollisionIntroducedAndRemoved(t *testing.T) {
	// Exercise the association gate with a synthetic colliding association:
	// finding a real four-word hash collision is not a deterministic fixture.
	target := nudgeTarget{"collision-lead", wstestutil.CanonicalTempDir(t)}
	id := wsmailbox.ReplyID(target.key)
	for _, count := range []int{1, 2, 1} {
		out := map[nudgeTarget]time.Time{target: {}}
		nudgeSuppressCollisions(out, map[string]int{id: count})
		if (len(out) == 1) != (count == 1) {
			t.Fatalf("association count %d: %v", count, out)
		}
	}
}

func TestWhiteboardNudgeCacheScopeRootAndParentChanges(t *testing.T) {
	n, _, store, target := sharedNudgeDBFixture(t)
	want := map[nudgeTarget]time.Time{target: {}}
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
	for _, record := range []sessionKeyRecord{
		{SchemaVersion: sessionRecordSchemaVersion, Scope: string(roleDelegate), Root: target.root},
		{SchemaVersion: sessionRecordSchemaVersion, Scope: string(roleLead), Root: target.root, Parent: "other"},
		{SchemaVersion: sessionRecordSchemaVersion, Scope: string(roleLead), Root: "relative"},
	} {
		if err := store.mutateRecord(target.key, partKey, func(r *sessionRecord) error {
			r.sessionKeyRecord = record
			return nil
		}); err != nil {
			t.Fatalf("mutateRecord: %v", err)
		}
		if got := n.discover(); len(got) != 0 {
			t.Fatalf("changed identity discovered: %v", got)
		}
		if n.discoverTarget(target) {
			t.Fatalf("changed identity discoverTarget accepted %+v", record)
		}
		if _, ok := n.identity(target); ok {
			t.Fatalf("changed identity delivery accepted %+v", record)
		}
	}
	if err := store.mutateRecord(target.key, partKey, func(r *sessionRecord) error {
		r.sessionKeyRecord = sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Scope: string(roleLead), Root: target.root}
		return nil
	}); err != nil {
		t.Fatalf("restore lead: %v", err)
	}
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("restored discover = %v, want %v", got, want)
	}
	sessionTestDelete(t, store, target.key)
	if got := n.discover(); len(got) != 0 || len(n.known) != 0 {
		t.Fatalf("removed identity: got=%v known=%v", got, n.known)
	}
}

func BenchmarkWhiteboardNudgeDiscovery3500(b *testing.B) {
	cache, root := wstestutil.CanonicalTempDir(b), wstestutil.CanonicalTempDir(b)
	n := NewWhiteboardNudges(filepath.Join(cache, "dashboard"), nil, io.Discard)
	caches := NewSessionRecordCaches()
	wstestutil.CloseBeforeTempDir(b, func() error {
		n.Close()
		return caches.Close()
	})
	if err := caches.BindSessions(n.cache); err != nil {
		b.Fatalf("BindSessions: %v", err)
	}
	n.ShareSessionRecords(caches)

	db := caches.sessionDB
	ctx := context.Background()
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		b.Fatal(err)
	}
	stmt, err := tx.PrepareContext(ctx, insertClaimedSessionSQL)
	if err != nil {
		_ = tx.Rollback()
		b.Fatal(err)
	}
	wantLeads := 0
	ts := nudgeNow.UnixNano()
	for i := 0; i < 3500; i++ {
		key := fmt.Sprintf("bench-nudge-%04d", i)
		rec := sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Scope: string(roleDelegate), Root: root}
		if i%9 == 0 {
			rec.Scope = string(roleLead)
			wantLeads++
		} else if i%3 == 0 {
			rec.Parent = "bench-parent"
			rec.Scope = string(roleLead)
		}
		payload, err := json.Marshal(rec)
		if err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			b.Fatal(err)
		}
		if _, err := stmt.ExecContext(ctx, key, wsmailbox.ReplyID(key), rec.Parent, "", rec.Scope, rec.Root, ts, payload); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			b.Fatal(err)
		}
	}
	if err := stmt.Close(); err != nil {
		_ = tx.Rollback()
		b.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}

	beforeIO := wsstate.FileIOCounters()
	if got := len(n.discover()); got != wantLeads {
		b.Fatalf("discovered %d leads, want %d", got, wantLeads)
	}
	if delta := recordIODelta(beforeIO, ""); delta != 0 {
		b.Fatalf("SQLite discovery touched filesystem: all-site I/O=%d", delta)
	}
	b.Run("sqlite-indexed-leads", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if got := len(n.discover()); got != wantLeads {
				b.Fatalf("discovered %d leads, want %d", got, wantLeads)
			}
		}
	})
}

func TestWhiteboardNudgeCacheSmallWarmReads(t *testing.T) {
	n, caches, _, target := sharedNudgeDBFixture(t)
	for i := 0; i < 8; i++ {
		scope := string(roleDelegate)
		parent := ""
		if i%2 == 0 {
			scope = string(roleLead)
			parent = target.key
		}
		mustClaimSessionDBKey(t, caches.sessionDB, fmt.Sprintf("non-root-nudge-%02d", i), sessionKeyRecord{
			Scope:  scope,
			Parent: parent,
			Root:   target.root,
		}, "", nudgeNow)
	}
	want := map[nudgeTarget]time.Time{target: {}}
	beforeIO := wsstate.FileIOCounters()
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("cold discover = %v, want %v", got, want)
	}
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("warm discover = %v, want %v", got, want)
	}
	if !n.discoverTarget(target) {
		t.Fatal("discoverTarget rejected lead")
	}
	if _, ok := n.identity(target); !ok {
		t.Fatal("identity rejected lead")
	}
	if !nudgeSessionDBIdentityCached(caches.sessionDB, target.key) {
		t.Fatal("active RAM identity cache missing lead")
	}
	if delta := recordIODelta(beforeIO, ""); delta != 0 {
		t.Fatalf("warm SQLite reads touched filesystem: all-site I/O=%d, want 0", delta)
	}
}

func TestWhiteboardNudgeDiscoveryListedLegacyIdentity(t *testing.T) {
	cacheRoot := wstestutil.CanonicalTempDir(t)
	projectRoot := wstestutil.CanonicalTempDir(t)
	n := NewWhiteboardNudges(filepath.Join(cacheRoot, "dashboard"), nil, io.Discard)
	caches := NewSessionRecordCaches()
	wstestutil.CloseBeforeTempDir(t, func() error {
		n.Close()
		return caches.Close()
	})

	d := n.dirs()
	target := nudgeTarget{"split-nudge-lead", projectRoot}
	nudgeWriteJSON(t, d.partPath(target.key, partKey), sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Scope: string(roleLead), Root: projectRoot})

	const legacyKeys = 10
	for i := 0; i < legacyKeys; i++ {
		path := d.legacyPath(fmt.Sprintf("legacy-nudge-%02d", i))
		nudgeWriteJSON(t, path, sessionRecord{sessionKeyRecord: sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Scope: string(roleDelegate), Root: projectRoot}})
	}
	shadowedKey := "legacy-nudge-01"
	nudgeWriteJSON(t, d.partPath(shadowedKey, partKey), sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Scope: string(roleLead), Root: projectRoot, Parent: "split"})

	if err := caches.BindSessions(n.cache); err != nil {
		t.Fatalf("BindSessions: %v", err)
	}
	n.ShareSessionRecords(caches)

	beforeIO := wsstate.FileIOCounters()
	if got := n.discover(); len(got) != 0 {
		t.Fatalf("pre-import discover = %+v, want empty", got)
	}
	if delta := recordIODelta(beforeIO, "read_dir") + recordIODelta(beforeIO, "read_file") + recordIODelta(beforeIO, "lstat"); delta != 0 {
		t.Fatalf("pre-import discovery scanned legacy files: delta=%d", delta)
	}

	nudgeImportSessions(t, n)
	if got := sessionDBMetaValue(t, caches.sessionDB.db, sessionMetaImportComplete); got != "1" {
		t.Fatalf("import_complete = %q, want 1", got)
	}

	want := map[nudgeTarget]time.Time{target: {}}
	beforeIO = wsstate.FileIOCounters()
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("post-import cold: got %v, want %v", got, want)
	}
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("post-import warm: got %v, want %v", got, want)
	}
	if rec, err := n.readIdentityRecord(shadowedKey); err != nil || rec.Parent != "split" {
		t.Fatalf("split did not shadow legacy during import: rec=%+v err=%v", rec, err)
	}
	if delta := recordIODelta(beforeIO, ""); delta != 0 {
		t.Fatalf("post-import SQL discovery touched filesystem: all-site I/O=%d, want 0", delta)
	}

	// Post-import edits or split additions on legacy disk are ignored with zero I/O.
	nudgeWriteJSON(t, d.legacyPath("legacy-nudge-00"), sessionRecord{sessionKeyRecord: sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Scope: string(roleLead), Root: projectRoot}})
	nudgeWriteJSON(t, d.partPath("legacy-nudge-02", partKey), sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Scope: string(roleLead), Root: projectRoot})
	beforeIO = wsstate.FileIOCounters()
	if got := n.discover(); !reflect.DeepEqual(got, want) {
		t.Fatalf("post-import disk edit leaked into discover: %v", got)
	}
	for _, key := range []string{"legacy-nudge-00", "legacy-nudge-02"} {
		if n.discoverTarget(nudgeTarget{key, projectRoot}) {
			t.Fatalf("post-import disk edit leaked into discoverTarget(%s)", key)
		}
	}
	if delta := recordIODelta(beforeIO, ""); delta != 0 {
		t.Fatalf("post-import check touched filesystem: all-site I/O=%d, want 0", delta)
	}
}
