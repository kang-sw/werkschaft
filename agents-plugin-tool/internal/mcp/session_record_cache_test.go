package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// sharedRecordFixture is retained for sibling sweep measurement tests pending cleanup.
func sharedRecordFixture(t *testing.T) (*SessionRecordCaches, *sessionStore, sessionDirs, *time.Time) {
	t.Helper()
	t.Setenv("WS_CACHE_HOME", wstestutil.CanonicalTempDir(t))
	t.Setenv("WS_CONFIG_HOME", wstestutil.CanonicalTempDir(t))
	now := time.Now().Truncate(time.Second)
	caches := NewSessionRecordCaches()
	caches.now = func() time.Time { return now }
	store := newSessionStore()
	store.records, store.now = caches, caches.now
	d, err := store.dirs()
	if err != nil {
		t.Fatal(err)
	}
	return caches, store, d, &now
}

func recordIOCount(counts map[string]int64, op string) int64 {
	var total int64
	for site, n := range counts {
		if strings.HasPrefix(site, "file_io_site:") && (op == "" || strings.HasSuffix(site, ":"+op)) {
			total += n
		}
	}
	return total
}

func recordIODelta(before map[string]int64, op string) int64 {
	return recordIOCount(wsstate.FileIOCounters(), op) - recordIOCount(before, op)
}

// recordCacheRead is retained for dashboard_sessions_sweep_test.go pending cleanup.
func recordCacheRead(t *testing.T, c *sessionRecordCache, path string) *sessionKeyRecord {
	t.Helper()
	_, v, err := c.read(path, func() any { return new(sessionKeyRecord) })
	if err != nil {
		t.Fatal(err)
	}
	return v.(*sessionKeyRecord)
}

func boundSessionFixture(t *testing.T) (string, *SessionRecordCaches, *sessionStore, sessionDirs, *time.Time) {
	t.Helper()
	cacheRoot := wstestutil.CanonicalTempDir(t)
	configRoot := wstestutil.CanonicalTempDir(t)
	t.Setenv("WS_CACHE_HOME", cacheRoot)
	t.Setenv("WS_CONFIG_HOME", configRoot)
	now := time.Now().Truncate(time.Second)
	caches := NewSessionRecordCaches()
	caches.now = func() time.Time { return now }
	wstestutil.CloseBeforeTempDir(t, caches.Close)
	if err := caches.BindSessions(cacheRoot); err != nil {
		t.Fatalf("BindSessions: %v", err)
	}
	store := newSessionStore()
	store.cacheHome = cacheRoot
	store.records = caches
	store.now = caches.now
	d, err := store.dirs()
	if err != nil {
		t.Fatal(err)
	}
	return cacheRoot, caches, store, d, &now
}

func TestSessionRecordCacheServersAndWriteThrough(t *testing.T) {
	cacheRoot := wstestutil.CanonicalTempDir(t)
	configRoot := wstestutil.CanonicalTempDir(t)
	t.Setenv("WS_CACHE_HOME", cacheRoot)
	t.Setenv("WS_CONFIG_HOME", configRoot)

	// External unshared store mints keys before the daemon binds sessions.db exclusively.
	external := newSessionStore()
	external.cacheHome = cacheRoot
	var keys []string
	for range 3 {
		key, err := external.mint("/work", roleLead, "")
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, key)
	}

	now := time.Now().Truncate(time.Second)
	caches := NewSessionRecordCaches()
	caches.now = func() time.Time { return now }
	wstestutil.CloseBeforeTempDir(t, caches.Close)
	if err := caches.BindSessions(cacheRoot); err != nil {
		t.Fatalf("BindSessions: %v", err)
	}

	// Mirror the option shapes of proxy, CLI, mini, hosted render and lead mail.
	options := []ServerOptions{
		{BoardOwner: true, OwnerPID: os.Getpid()},
		{BoardOwner: true, Harness: "codex"},
		{RecordReader: emptyRecordReader{}},
		{Harness: "claude", RecordReader: emptyRecordReader{}},
		{},
	}
	var servers []*Server
	for _, opts := range options {
		opts.SessionRecords = caches
		opts.Env = []string{"WS_CACHE_HOME=" + cacheRoot, "WS_CONFIG_HOME=" + configRoot, "WS_MCP_NO_DASHBOARD=1"}
		server := NewServerWithOptions(opts)
		t.Cleanup(server.Close)
		server.sessions.now = caches.now
		if _, err := server.sessions.dirs(); err != nil {
			t.Fatal(err)
		}
		servers = append(servers, server)
	}

	for pass := range 2 {
		beforeIO := wsstate.FileIOCounters()
		beforeCounters := map[string]int64{}
		caches.identityCounters(beforeCounters)
		for _, server := range servers {
			for _, key := range keys {
				got, err := server.resolveSession(sessionAccess{mode: sessionAccessLookup, key: key})
				if err != nil || !got.found || got.root != "/work" {
					t.Fatalf("pass %d resolve(%s) = %+v, %v", pass, key, got, err)
				}
			}
		}
		if got := recordIODelta(beforeIO, "read_file") + recordIODelta(beforeIO, "read_dir"); got != 0 {
			t.Fatalf("pass %d touched legacy FS: %d", pass, got)
		}
		afterCounters := map[string]int64{}
		caches.identityCounters(afterCounters)
		if pass == 0 {
			if afterCounters["record_cache_entries"] != int64(len(keys)) {
				t.Fatalf("entries = %d, want %d", afterCounters["record_cache_entries"], len(keys))
			}
			if got := afterCounters["record_cache_misses"] - beforeCounters["record_cache_misses"]; got != int64(len(keys)) {
				t.Fatalf("pass 0 misses = %d, want %d", got, len(keys))
			}
		} else {
			wantHits := int64(len(servers) * len(keys))
			if got := afterCounters["record_cache_hits"] - beforeCounters["record_cache_hits"]; got != wantHits {
				t.Fatalf("pass 1 hits = %d, want %d", got, wantHits)
			}
			if got := afterCounters["record_cache_misses"] - beforeCounters["record_cache_misses"]; got != 0 {
				t.Fatalf("pass 1 misses = %d, want 0", got)
			}
		}
	}

	key := keys[0]
	if err := servers[0].sessions.setAgenda(key, "shared", json.RawMessage(`{"answer":42}`)); err != nil {
		t.Fatal(err)
	}
	if err := servers[0].sessions.setOverride(key, "mode", "plan"); err != nil {
		t.Fatal(err)
	}
	beforeIO := wsstate.FileIOCounters()
	for _, server := range servers {
		rec, err := server.sessions.readStateWithError(key, partAgenda)
		if err != nil || string(rec.Agenda["shared"]) != `{"answer":42}` || rec.Overrides["mode"] != "plan" {
			t.Fatalf("write-through snapshot = %+v, %v", rec, err)
		}
		// Mutating one caller's snapshot must not leak to subsequent callers.
		rec.Agenda["shared"][0] = ' '
		rec.Overrides["mode"] = "corrupted"
	}
	if got := recordIODelta(beforeIO, "read_file") + recordIODelta(beforeIO, "read_dir"); got != 0 {
		t.Fatalf("write-through reads touched legacy FS: %d", got)
	}
}

func TestSessionRecordCacheMissingAndCorruptRecovery(t *testing.T) {
	_, caches, store, d, _ := boundSessionFixture(t)
	key := "retry-sql-key"

	beforeIO := wsstate.FileIOCounters()
	if _, found := store.lookup(key); found {
		t.Fatal("missing key resolved")
	}
	if _, err := store.readStateWithError(key, partKey); !errors.Is(err, errSessionNotFound) {
		t.Fatalf("missing err = %v, want errSessionNotFound", err)
	}
	if got := recordIODelta(beforeIO, "read_file") + recordIODelta(beforeIO, "read_dir"); got != 0 {
		t.Fatalf("missing lookup touched legacy FS: %d", got)
	}

	counts := map[string]int64{}
	caches.identityCounters(counts)
	if counts["record_cache_entries"] != 0 || counts["record_cache_bytes"] != 0 {
		t.Fatalf("missing lookup populated negative cache: %+v", counts)
	}

	// Claiming the missing key makes it readable immediately with no TTL wait.
	payload, err := json.Marshal(sessionKeyRecord{
		SchemaVersion: sessionRecordSchemaVersion,
		Root:          "/claimed",
		Scope:         string(roleLead),
	})
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := store.claimKey(d, key, payload)
	if err != nil || !claimed {
		t.Fatalf("claimKey = (%v, %v), want (true, nil)", claimed, err)
	}
	if got, ok := store.lookup(key); !ok || got.root != "/claimed" {
		t.Fatalf("claimed lookup = %+v, %v", got, ok)
	}

	// Malformed JSON or newer schema_version fails cleanly without caching corrupt bytes.
	sessionTestExec(t, store, key, `UPDATE sessions SET identity = ? WHERE key = ?`, []byte("{"), key)
	if _, err := store.readStateWithError(key, partKey); !errors.Is(err, errSessionUnreadable) {
		t.Fatalf("corrupt identity err = %v, want errSessionUnreadable", err)
	}
	caches.identityCounters(counts)
	if counts["record_cache_entries"] != 0 || counts["record_cache_bytes"] != 0 {
		t.Fatalf("corrupt identity cached: %+v", counts)
	}

	sessionTestExec(t, store, key, `UPDATE sessions SET identity = ? WHERE key = ?`,
		[]byte(fmt.Sprintf(`{"schema_version":%d,"root":"/future","scope":"lead"}`, sessionRecordSchemaVersion+1)), key)
	if _, err := store.readStateWithError(key, partKey); err == nil || !isFutureSessionRecordVersionError(err) {
		t.Fatalf("future schema err = %v, want newer schema error", err)
	}
	caches.identityCounters(counts)
	if counts["record_cache_entries"] != 0 {
		t.Fatalf("future schema identity cached: %+v", counts)
	}

	// Repairing the row converges immediately on the next read.
	repaired, err := json.Marshal(sessionKeyRecord{
		SchemaVersion: sessionRecordSchemaVersion,
		Root:          "/ok",
		Scope:         string(roleLead),
	})
	if err != nil {
		t.Fatal(err)
	}
	sessionTestExec(t, store, key, `UPDATE sessions SET identity = ? WHERE key = ?`, repaired, key)
	rec, err := store.readStateWithError(key, partKey)
	if err != nil || rec.Root != "/ok" {
		t.Fatalf("repaired readStateWithError = (%+v, %v), want /ok", rec, err)
	}
}

func TestSessionRecordCacheCrossStoreConvergence(t *testing.T) {
	t.Run("unbound_external_stores", func(t *testing.T) {
		cacheRoot := wstestutil.CanonicalTempDir(t)
		t.Setenv("WS_CACHE_HOME", cacheRoot)
		t.Setenv("WS_CONFIG_HOME", wstestutil.CanonicalTempDir(t))

		writer := newSessionStore()
		writer.cacheHome = cacheRoot
		reader := newSessionStore()
		reader.cacheHome = cacheRoot

		key, err := writer.mint("/old", roleLead, "")
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := reader.lookup(key); !ok || got.root != "/old" {
			t.Fatalf("initial reader lookup = %+v, %v", got, ok)
		}
		if err := writer.mutateRecordParts(key, partKey, partKey, func(r *sessionRecord) error {
			r.Root = "/new"
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		got, err := reader.readStateWithError(key, partKey)
		if err != nil || got.Root != "/new" {
			t.Fatalf("converged read = (%+v, %v), want /new", got, err)
		}
	})

	t.Run("bound_shared_stores", func(t *testing.T) {
		cacheRoot, caches, storeA, _, now := boundSessionFixture(t)
		storeB := &sessionStore{cacheHome: cacheRoot, records: caches, now: func() time.Time { return *now }}

		key, err := storeA.mint("/old", roleLead, "")
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := storeB.lookup(key); !ok || got.root != "/old" {
			t.Fatalf("initial storeB lookup = %+v, %v", got, ok)
		}
		if err := storeA.mutateRecordParts(key, partKey, partKey, func(r *sessionRecord) error {
			r.Root = "/new"
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if got, ok := storeB.lookup(key); !ok || got.root != "/new" {
			t.Fatalf("storeB post-mutation lookup = %+v, %v; want /new", got, ok)
		}
	})
}

func TestSessionRecordCacheDashboardWakeAndNewKey(t *testing.T) {
	dir := dashboardSessionEnv(t)
	root := dashboardGitRoot(t)
	cacheHome := os.Getenv("WS_CACHE_HOME")

	caches := NewSessionRecordCaches()
	now := time.Now().Truncate(time.Second)
	caches.now = func() time.Time { return now }
	wstestutil.CloseBeforeTempDir(t, caches.Close)

	server, key, root := dashboardSessionServer(t, root, true)
	if err := caches.BindSessions(cacheHome); err != nil {
		t.Fatalf("BindSessions: %v", err)
	}
	server.sessions.records = caches
	server.sessions.now = caches.now

	src := NewDashboardSessionSource()
	src.ShareSessionRecords(caches)
	src.now = caches.now
	src.stateDir = func() (string, error) { return dir, nil }

	reg := wsdashboard.Registration{ReplyID: wsmailbox.ReplyID(key), Project: root}
	beforePrint := readFingerprint(t, src, reg)

	d, err := src.store.dirs()
	if err != nil {
		t.Fatal(err)
	}

	if err := server.sessions.mutateRecordParts(key, partKey|partAgenda, partKey|partAgenda, func(r *sessionRecord) error {
		r.Note = root + "-changed"
		if r.Agenda == nil {
			r.Agenda = map[string]json.RawMessage{}
		}
		r.Agenda["wake"] = json.RawMessage(`{"v":1}`)
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	afterPrint := readFingerprint(t, src, reg)
	if afterPrint == beforePrint {
		t.Fatal("ReadSession failed to observe record mutation")
	}
	sweepData, ok, err := src.ReadSessionSweep(reg, &wsdashboard.RefreshSweep{})
	if err != nil || !ok || sweepData.Fingerprint != afterPrint {
		t.Fatalf("ReadSessionSweep = (%+v, %v, %v), want fingerprint %q", sweepData, ok, err, afterPrint)
	}

	if err := server.sessions.mutateRecordParts(key, partKey, partKey, func(r *sessionRecord) error {
		r.Note = root + "-forgotten"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	src.ForgetSession(reg.ReplyID)
	afterForget := readFingerprint(t, src, reg)
	if afterForget == afterPrint {
		t.Fatal("ReadSession after ForgetSession did not reflect mutated note")
	}
	if _, _, rec, found, err := src.lookupRecord(reg); err != nil || !found || rec.Note != root+"-forgotten" {
		t.Fatalf("lookupRecord after forget = (%q, %v, %v)", rec.Note, found, err)
	}

	newKey, err := server.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	reply := wsmailbox.ReplyID(newKey)
	src.mu.Lock()
	preDiscovered := len(src.byReply[reply])
	src.mu.Unlock()
	if preDiscovered != 0 {
		t.Fatal("new key unexpectedly scanned into source before lookup")
	}
	if _, ok := server.sessions.lookup(newKey); !ok {
		t.Fatal("new key not resolvable immediately")
	}
	if err := server.sessions.mutateRecordParts(newKey, partKey, partKey, func(r *sessionRecord) error {
		r.Note = root + "-new-key"
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	beforeIO := wsstate.FileIOCounters()
	keys, err := server.sessions.keysForReply(d, reply)
	if err != nil || len(keys) != 1 || keys[0] != newKey {
		t.Fatalf("keysForReply(%s) = (%v, %v), want [%s]", reply, keys, err, newKey)
	}
	if got := recordIODelta(beforeIO, "read_dir"); got != 0 {
		t.Fatalf("keysForReply read_dir delta = %d, want 0", got)
	}

	newReg := wsdashboard.Registration{ReplyID: reply, Project: root}
	newPrint := readFingerprint(t, src, newReg)
	if newPrint == "" {
		t.Fatal("new key ReadSession returned empty fingerprint")
	}
	if _, _, rec, found, err := src.lookupRecord(newReg); err != nil || !found || rec.Note != root+"-new-key" {
		t.Fatalf("new-key lookupRecord = (%q, %v, %v)", rec.Note, found, err)
	}

	// Mismatched project registration or owner deletion revokes dashboard access immediately.
	if _, ok, err := src.ReadSession(wsdashboard.Registration{ReplyID: reply, Project: root + "-other"}); err != nil || ok {
		t.Fatalf("mismatched project ReadSession = (%v, %v), want (false, nil)", ok, err)
	}
	sessionTestDelete(t, server.sessions, newKey)
	if _, ok, err := src.ReadSession(newReg); err != nil || ok {
		t.Fatalf("deleted key ReadSession = (%v, %v), want (false, nil)", ok, err)
	}
}

func TestSessionRecordCacheSharedTouchGuard(t *testing.T) {
	cacheRoot, caches, store, d, now := boundSessionFixture(t)
	key, err := store.mint("/work", roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	var servers []*Server
	for range 2 {
		s := NewServerWithOptions(ServerOptions{
			SessionRecords: caches,
			Env:            []string{"WS_CACHE_HOME=" + cacheRoot, "WS_CONFIG_HOME=" + os.Getenv("WS_CONFIG_HOME")},
		})
		t.Cleanup(s.Close)
		s.sessions.now = caches.now
		if _, err := s.sessions.dirs(); err != nil {
			t.Fatal(err)
		}
		servers = append(servers, s)
	}

	old := now.Add(-2 * touchGuardWindow)
	sessionTestSetTouched(t, store, key, old)

	// Window 0: first server touches DB; second server within touchGuardWindow is throttled.
	t0 := *now
	servers[0].sessions.touch(d, key)
	if got := sessionTestTouched(t, store, key); !got.Equal(t0) {
		t.Fatalf("first touch = %v, want %v", got, t0)
	}
	*now = t0.Add(time.Minute)
	servers[1].sessions.touch(d, key)
	if got := sessionTestTouched(t, store, key); !got.Equal(t0) {
		t.Fatalf("throttled second touch mutated DB to %v, want %v", got, t0)
	}

	// Window 1: advancing past touchGuardWindow lets the sibling server update SQLite.
	*now = t0.Add(touchGuardWindow)
	servers[1].sessions.touch(d, key)
	if got := sessionTestTouched(t, store, key); !got.Equal(*now) {
		t.Fatalf("post-window touch = %v, want %v", got, *now)
	}
}

func TestSessionRecordCacheDecoderIsolation(t *testing.T) {
	_, caches, store, d, _ := boundSessionFixture(t)
	key, err := store.mint("/work", roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.mutateRecordParts(key, partKey|partAgenda|partTodos, partKey|partAgenda|partTodos, func(r *sessionRecord) error {
		r.Overrides = map[string]string{"key": "value"}
		r.Agenda = map[string]json.RawMessage{"shared": json.RawMessage(`{"count":1}`)}
		r.Todos = []todoItem{{Key: "step", Title: "original", Status: todoPending}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	first, err := store.readStateWithError(key, partKey|partAgenda|partTodos)
	if err != nil {
		t.Fatal(err)
	}
	first.Overrides["key"] = "changed"
	first.Agenda["shared"][0] = ' '
	first.Todos[0].Title = "tampered"

	var raw bytes.Buffer
	if err := caches.withSessionDB(d, func(db *sessionDB) error {
		rec, err := db.readParts(key, partKey, &raw)
		if err != nil {
			return err
		}
		if rec.Overrides["key"] != "value" {
			return fmt.Errorf("db.readParts override = %q, want value", rec.Overrides["key"])
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if raw.Len() == 0 {
		t.Fatal("expected framed key bytes")
	}
	raw.Bytes()[0] = 'X'

	beforeIO := wsstate.FileIOCounters()
	second, err := store.readStateWithError(key, partKey|partAgenda|partTodos)
	if err != nil {
		t.Fatal(err)
	}
	if second.Overrides["key"] != "value" || string(second.Agenda["shared"]) != `{"count":1}` || second.Todos[0].Title != "original" {
		t.Fatalf("caller mutation leaked into subsequent read: %+v", second)
	}
	if got := recordIODelta(beforeIO, ""); got != 0 {
		t.Fatalf("isolated reads touched files: %d", got)
	}
}

func TestSessionRecordCacheLockedMutationReadsFresh(t *testing.T) {
	cacheRoot, caches, store, _, _ := boundSessionFixture(t)
	peer := &sessionStore{cacheHome: cacheRoot, records: caches, now: caches.now}

	key, err := store.mint("/work", roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := store.lookup(key); !ok {
		t.Fatal("warm lookup failed")
	}
	if err := peer.mutateRecordParts(key, partKey, partKey, func(r *sessionRecord) error {
		r.Note = "peer"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.mutateRecordParts(key, partKey, partKey, func(r *sessionRecord) error {
		r.Note += "+daemon"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err := store.readStateWithError(key, partKey)
	if err != nil {
		t.Fatal(err)
	}
	if got.Note != "peer+daemon" {
		t.Fatalf("locked mutation used stale input: %q", got.Note)
	}
	if row := sessionTestRow(t, store, key); !bytes.Contains(row.identity, []byte(`"peer+daemon"`)) {
		t.Fatalf("SQL identity missing merged note: %s", row.identity)
	}
}

func TestSessionRecordCacheHostedRenderAndMailbox(t *testing.T) {
	cacheRoot, caches, store, d, _ := boundSessionFixture(t)
	key, err := store.mint("/work", roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	env := []string{"WS_CACHE_HOME=" + cacheRoot, "WS_CONFIG_HOME=" + os.Getenv("WS_CONFIG_HOME")}
	t.Cleanup(func() { drainMCPBackground(t) })
	server, release, err := hostedRenderServer(env, "/work", HostedRender{SessionRecords: caches}, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	if server.sessions.records != caches {
		t.Fatal("hosted render lost shared registry")
	}
	mail := NewLeadMailbox(wstestutil.CanonicalTempDir(t))
	t.Cleanup(mail.server.Close)
	mail.ShareSessionRecords(caches)
	if mail.server.sessions.records != caches {
		t.Fatal("lead mail lost shared registry")
	}
	keys := NewAgentKeyStore()
	keys.ShareSessionRecords(caches)
	src := NewDashboardSessionSource()
	src.ShareSessionRecords(caches)

	var expectedDB *sessionDB
	for i, s := range []*sessionStore{store, server.sessions, mail.server.sessions, keys.store, src.store} {
		sd, err := s.dirs()
		if err != nil {
			t.Fatal(err)
		}
		if s.records != caches {
			t.Fatalf("store %d did not retain shared SessionRecordCaches", i)
		}
		if err := s.withSessionDB(sd, func(db *sessionDB) error {
			if expectedDB == nil {
				expectedDB = db
			} else if db != expectedDB {
				return fmt.Errorf("store %d got distinct sessionDB %p vs %p", i, db, expectedDB)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Write-through from mailbox store is immediately visible to hosted render and dashboard source.
	if err := mail.server.sessions.mutateRecordParts(key, partKey, partKey, func(r *sessionRecord) error {
		r.MailboxReplyOpened = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if rec, err := server.sessions.readStateWithError(key, partKey); err != nil || !rec.MailboxReplyOpened {
		t.Fatalf("hosted server missed mailbox write-through: %+v, %v", rec, err)
	}
	if rec, err := src.store.readStateWithError(key, partKey); err != nil || !rec.MailboxReplyOpened {
		t.Fatalf("dashboard source missed mailbox write-through: %+v, %v", rec, err)
	}
	if listed, err := keys.store.keysForReply(d, wsmailbox.ReplyID(key)); err != nil || len(listed) != 1 || listed[0] != key {
		t.Fatalf("keysForReply = (%v, %v), want [%s]", listed, err, key)
	}
}

func TestSessionRecordCacheReclaimsHistoricalKeys(t *testing.T) {
	_, caches, store, d, now := boundSessionFixture(t)
	base := *now
	for i := range 24 {
		*now = base.Add(time.Duration(i) * time.Minute)
		key, err := store.mint(fmt.Sprintf("/cycle-%03d", i), roleLead, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := store.lookup(key); !ok {
			t.Fatalf("cycle %d lookup failed", i)
		}
		if _, err := store.readStateWithError(key, partKey|partAgenda); err != nil {
			t.Fatalf("cycle %d readStateWithError: %v", i, err)
		}
		sessionTestDelete(t, store, key)
		if _, ok := store.lookup(key); ok {
			t.Fatalf("cycle %d deleted key still resolvable", i)
		}
		if keys, err := store.keysForReply(d, wsmailbox.ReplyID(key)); err != nil || len(keys) != 0 {
			t.Fatalf("cycle %d keysForReply after delete = (%v, %v)", i, keys, err)
		}
		counts := map[string]int64{}
		caches.identityCounters(counts)
		if counts["record_cache_entries"] != 0 || counts["record_cache_bytes"] != 0 {
			t.Fatalf("cycle %d retained cache accounting: %+v", i, counts)
		}
	}

	// A new live key remains readable and strictly bounded.
	liveKey, err := store.mint("/live", roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	beforeIO := wsstate.FileIOCounters()
	if got, ok := store.lookup(liveKey); !ok || got.root != "/live" {
		t.Fatalf("live lookup = (%+v, %v), want /live", got, ok)
	}
	if got := recordIODelta(beforeIO, "read_file") + recordIODelta(beforeIO, "read_dir"); got != 0 {
		t.Fatalf("live key lookup touched legacy FS: %d", got)
	}
	counts := map[string]int64{}
	caches.identityCounters(counts)
	if counts["record_cache_entries"] != 1 {
		t.Fatalf("live entries = %d, want 1", counts["record_cache_entries"])
	}
}

func TestSessionRecordCacheReclaimNoStaleLookups(t *testing.T) {
	for _, warmed := range []bool{false, true} {
		t.Run(fmt.Sprintf("warmed=%v", warmed), func(t *testing.T) {
			_, caches, store, d, _ := boundSessionFixture(t)
			key := "reclaim-key-01"
			oldPayload, err := json.Marshal(sessionKeyRecord{
				SchemaVersion: sessionRecordSchemaVersion,
				Root:          "/old",
				Scope:         string(roleLead),
				Note:          "old-note",
				Overrides:     map[string]string{"env": "old"},
			})
			if err != nil {
				t.Fatal(err)
			}
			claimed, err := store.claimKeyWithPolicyParent(d, key, oldPayload, "policy-old")
			if err != nil || !claimed {
				t.Fatalf("initial claimKey = (%v, %v)", claimed, err)
			}
			if warmed {
				if got, ok := store.lookup(key); !ok || got.root != "/old" {
					t.Fatalf("warm lookup = (%+v, %v)", got, ok)
				}
				if p, ok := store.policyParentOf(d, key); !ok || p != "policy-old" {
					t.Fatalf("warm policyParent = (%q, %v)", p, ok)
				}
				if v, ok := store.getOverride(key, "env"); !ok || v != "old" {
					t.Fatalf("warm override = (%q, %v)", v, ok)
				}
			}

			// Owner delete revokes lookups and clears identity + marker caches immediately.
			sessionTestDelete(t, store, key)
			if _, ok := store.lookup(key); ok {
				t.Fatal("deleted key still resolvable via lookup")
			}
			if _, err := store.readStateWithError(key, partKey); !errors.Is(err, errSessionNotFound) {
				t.Fatalf("deleted readStateWithError = %v, want errSessionNotFound", err)
			}
			if _, ok := store.policyParentOf(d, key); ok {
				t.Fatal("deleted key kept policyParent cache")
			}
			counts := map[string]int64{}
			caches.identityCounters(counts)
			if counts["record_cache_entries"] != 0 || counts["record_cache_bytes"] != 0 {
				t.Fatalf("delete left identity cache entry: %+v", counts)
			}

			// Reclaiming the same key name surfaces only the new identity and markers.
			newPayload, err := json.Marshal(sessionKeyRecord{
				SchemaVersion: sessionRecordSchemaVersion,
				Root:          "/new",
				Scope:         string(roleLead),
				Note:          "new-note",
				Overrides:     map[string]string{"env": "new"},
			})
			if err != nil {
				t.Fatal(err)
			}
			claimed, err = store.claimKeyWithPolicyParent(d, key, newPayload, "policy-new")
			if err != nil || !claimed {
				t.Fatalf("reclaim claimKey = (%v, %v)", claimed, err)
			}
			if got, ok := store.lookup(key); !ok || got.root != "/new" {
				t.Fatalf("reclaimed lookup = (%+v, %v), want /new", got, ok)
			}
			rec, err := store.readStateWithError(key, partKey)
			if err != nil || rec.Root != "/new" || rec.Note != "new-note" || rec.Overrides["env"] != "new" {
				t.Fatalf("reclaimed readStateWithError = (%+v, %v), want /new", rec, err)
			}
			if p, ok := store.policyParentOf(d, key); !ok || p != "policy-new" {
				t.Fatalf("reclaimed policyParent = (%q, %v), want policy-new", p, ok)
			}
			if v, ok := store.getOverride(key, "env"); !ok || v != "new" {
				t.Fatalf("reclaimed override = (%q, %v), want new", v, ok)
			}
		})
	}
}

func TestSessionRecordCacheCoherentReads(t *testing.T) {
	cacheRoot, caches, store, _, _ := boundSessionFixture(t)
	key, err := store.mint("/work/seq-0", roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.mutateRecordParts(key, partKey|partAgenda|partTodos, partKey|partAgenda|partTodos, func(r *sessionRecord) error {
		r.Overrides = map[string]string{"seq": "0"}
		r.Agenda = map[string]json.RawMessage{"seq": json.RawMessage(`"0"`)}
		r.Todos = []todoItem{{Key: "step", Title: "seq-0", Status: todoPending}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	srvWrite := NewServerWithOptions(ServerOptions{
		SessionRecords: caches,
		Env:            []string{"WS_CACHE_HOME=" + cacheRoot, "WS_CONFIG_HOME=" + os.Getenv("WS_CONFIG_HOME"), "WS_MCP_NO_DASHBOARD=1"},
	})
	t.Cleanup(srvWrite.Close)
	srvRead := NewServerWithOptions(ServerOptions{
		SessionRecords: caches,
		Env:            []string{"WS_CACHE_HOME=" + cacheRoot, "WS_CONFIG_HOME=" + os.Getenv("WS_CONFIG_HOME"), "WS_MCP_NO_DASHBOARD=1"},
	})
	t.Cleanup(srvRead.Close)

	const iterations = 60
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	start := make(chan struct{})
	errCh := make(chan error, 4)
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		select {
		case <-start:
		case <-ctx.Done():
			errCh <- ctx.Err()
			return
		}
		for seq := 1; seq <= iterations; seq++ {
			tag := fmt.Sprintf("%d", seq)
			if err := srvWrite.sessions.mutateRecordParts(key, partKey|partAgenda|partTodos, partKey|partAgenda|partTodos, func(r *sessionRecord) error {
				r.Root = "/work/seq-" + tag
				r.Overrides = map[string]string{"seq": tag}
				r.Agenda = map[string]json.RawMessage{"seq": json.RawMessage(fmt.Sprintf("%q", tag))}
				r.Todos = []todoItem{{Key: "step", Title: "seq-" + tag, Status: todoPending}}
				return nil
			}); err != nil {
				errCh <- fmt.Errorf("mutate seq=%d: %w", seq, err)
				return
			}
		}
	}()

	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case <-start:
			case <-ctx.Done():
				errCh <- ctx.Err()
				return
			}
			for range iterations {
				rec, err := srvRead.sessions.readStateWithError(key, partKey|partAgenda|partTodos)
				if err != nil {
					errCh <- fmt.Errorf("readStateWithError: %w", err)
					return
				}
				var agendaSeq string
				if err := json.Unmarshal(rec.Agenda["seq"], &agendaSeq); err != nil {
					errCh <- fmt.Errorf("unmarshal agenda seq: %w", err)
					return
				}
				wantRoot := "/work/seq-" + agendaSeq
				wantTodo := "seq-" + agendaSeq
				if rec.Root != wantRoot || rec.Overrides["seq"] != agendaSeq || len(rec.Todos) != 1 || rec.Todos[0].Title != wantTodo {
					errCh <- fmt.Errorf("incoherent snapshot: root=%q ov=%q agenda=%q todos=%+v", rec.Root, rec.Overrides["seq"], agendaSeq, rec.Todos)
					return
				}
				got, err := srvRead.resolveSession(sessionAccess{mode: sessionAccessLookup, key: key})
				if err != nil || !got.found || got.root == "" {
					errCh <- fmt.Errorf("resolveSession = (%+v, %v)", got, err)
					return
				}
			}
		}()
	}

	close(start)
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "coherent read workers finish", done)
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
	_ = context.Background()
}
