package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func mustClaimSessionDBKey(t *testing.T, db *sessionDB, key string, id sessionKeyRecord, policyParent string, now time.Time) {
	t.Helper()
	if id.SchemaVersion == 0 {
		id.SchemaVersion = sessionRecordSchemaVersion
	}
	payload, err := json.Marshal(id)
	if err != nil {
		t.Fatalf("marshal identity(%s): %v", key, err)
	}
	claimed, err := db.claimKey(key, payload, policyParent, now)
	if err != nil {
		t.Fatalf("claimKey(%s): %v", key, err)
	}
	if !claimed {
		t.Fatalf("claimKey(%s) = false, want true", key)
	}
}

func TestSessionDBReaderSelectiveWritesAndReads(t *testing.T) {
	t.Run("selective_writes_reads_and_null_clearing", func(t *testing.T) {
		_, d := newSessionDBTestDirs(t)
		db := openTestSessionDB(t, d, false)

		key := "reader-selective"
		t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
		t2 := t1.Add(time.Minute)
		t3 := t2.Add(time.Minute)
		t4 := t3.Add(time.Minute)

		mustClaimSessionDBKey(t, db, key, sessionKeyRecord{
			Root:   "/work/v1",
			Scope:  string(roleLead),
			Parent: "p1",
		}, "", t1)

		// Write only agenda: identity, projections, todos, and whiteboard remain unchanged.
		rec := sessionRecord{
			sessionKeyRecord: sessionKeyRecord{
				SchemaVersion: sessionRecordSchemaVersion,
				Root:          "/ignored/root",
				Scope:         "leaf",
				Parent:        "ignored-parent",
			},
			Agenda: map[string]json.RawMessage{
				"plan": json.RawMessage(`{"step":1}`),
			},
			Todos:      []todoItem{{Key: "ignored", Title: "Ignored", Status: todoWip}},
			Whiteboard: &wswhiteboard.State{Counter: 99},
		}
		if err := db.writeParts(key, &rec, partAgenda, t2); err != nil {
			t.Fatalf("writeParts(partAgenda): %v", err)
		}
		row := readSessionDBRow(t, db.db, key)
		if row.root != "/work/v1" || row.parent != "p1" || row.scope != string(roleLead) || row.lastTouchedAt != t2.UnixNano() {
			t.Fatalf("after partAgenda write row = (%q,%q,%q,%d)", row.root, row.parent, row.scope, row.lastTouchedAt)
		}
		if !row.agenda.Valid || row.todos.Valid || row.whiteboard.Valid {
			t.Fatalf("unexpected non-agenda columns populated: agenda=%v todos=%v wb=%v", row.agenda.Valid, row.todos.Valid, row.whiteboard.Valid)
		}

		// Write todos + whiteboard selectively, then update identity only.
		rec.Todos = []todoItem{{Key: "t1", Title: "Task 1", Status: todoPending}}
		rec.Whiteboard = &wswhiteboard.State{Counter: 7}
		if err := db.writeParts(key, &rec, partTodos|partWhiteboard, t3); err != nil {
			t.Fatalf("writeParts(partTodos|partWhiteboard): %v", err)
		}
		rec.Root = "/work/v2"
		rec.Parent = "p2"
		rec.Scope = string(roleDelegate)
		if err := db.writeParts(key, &rec, partKey, t4); err != nil {
			t.Fatalf("writeParts(partKey): %v", err)
		}

		var rawKey bytes.Buffer
		gotKeyOnly, err := db.readParts(key, partKey, &rawKey)
		if err != nil {
			t.Fatalf("readParts(partKey): %v", err)
		}
		if gotKeyOnly.Root != "/work/v2" || gotKeyOnly.Parent != "p2" || gotKeyOnly.Scope != string(roleDelegate) {
			t.Fatalf("gotKeyOnly = %+v", gotKeyOnly.sessionKeyRecord)
		}
		if len(gotKeyOnly.Agenda) != 0 || len(gotKeyOnly.Todos) != 0 || gotKeyOnly.Whiteboard != nil {
			t.Fatalf("readParts(partKey) leaked non-identity parts: %+v", gotKeyOnly)
		}
		if !bytes.Contains(rawKey.Bytes(), []byte("key.json\x00")) || bytes.Contains(rawKey.Bytes(), []byte("agenda.json\x00")) {
			t.Fatalf("unexpected rawKey framing: %q", rawKey.String())
		}

		var rawAll bytes.Buffer
		gotMulti, err := db.readParts(key, partAgenda|partTodos, &rawAll)
		if err != nil {
			t.Fatalf("readParts(partAgenda|partTodos): %v", err)
		}
		if gotMulti.Root != "/work/v2" || string(gotMulti.Agenda["plan"]) != `{"step":1}` || len(gotMulti.Todos) != 1 || gotMulti.Todos[0].Key != "t1" || gotMulti.Whiteboard != nil {
			t.Fatalf("gotMulti = %+v", gotMulti)
		}
		if !bytes.Contains(rawAll.Bytes(), []byte("agenda.json\x00")) || !bytes.Contains(rawAll.Bytes(), []byte("todos.json\x00")) || bytes.Contains(rawAll.Bytes(), []byte("whiteboard.json\x00")) {
			t.Fatalf("unexpected rawAll framing: %q", rawAll.String())
		}

		// Empty agenda clears column back to SQL NULL.
		rec.Agenda = nil
		if err := db.writeParts(key, &rec, partAgenda, t4.Add(time.Second)); err != nil {
			t.Fatalf("writeParts(empty agenda): %v", err)
		}
		if row := readSessionDBRow(t, db.db, key); row.agenda.Valid {
			t.Fatalf("empty agenda left SQL non-NULL: %q", row.agenda.String)
		}
	})

	t.Run("loadRecordWithBoard_error_classification", func(t *testing.T) {
		root, d := newSessionDBTestDirs(t)
		r := NewSessionRecordCaches()
		wstestutil.CloseBeforeTempDir(t, r.Close)
		if err := r.BindSessions(root); err != nil {
			t.Fatalf("BindSessions: %v", err)
		}
		s := &sessionStore{cacheHome: root, records: r}

		// True absence returns exact errSessionNotFound (not errSessionUnreadable).
		for _, missingKey := range []string{"does-not-exist", "../escape"} {
			if _, err := s.loadRecordWithBoard(d, missingKey, partKey, nil, nil); err != errSessionNotFound || errors.Is(err, errSessionUnreadable) {
				t.Fatalf("missing key %q err = %v, want exact errSessionNotFound", missingKey, err)
			}
		}

		// Seed one valid key and one future-record-version key, plus corrupt agenda key.
		if err := r.withSessionDB(d, func(db *sessionDB) error {
			mustClaimSessionDBKey(t, db, "board-err-key", sessionKeyRecord{Root: "/w", Scope: string(roleLead)}, "", time.Now())
			if err := db.writeParts("board-err-key", &sessionRecord{
				sessionKeyRecord: sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Root: "/w", Scope: string(roleLead)},
				Whiteboard:       &wswhiteboard.State{Counter: 42},
			}, partWhiteboard, time.Now()); err != nil {
				return err
			}
			_, err := db.db.Exec(
				`INSERT INTO sessions (key, reply_id, scope, root, last_touched_at, identity, agenda) VALUES (?, ?, ?, ?, ?, ?, ?)`,
				"future-rec-key", wsmailbox.ReplyID("future-rec-key"), string(roleLead), "/w", time.Now().UnixNano(),
				[]byte(fmt.Sprintf(`{"schema_version":%d,"root":"/w","scope":"lead"}`, sessionRecordSchemaVersion+1)),
				nil,
			)
			if err != nil {
				return err
			}
			_, err = db.db.Exec(
				`INSERT INTO sessions (key, reply_id, scope, root, last_touched_at, identity, agenda) VALUES (?, ?, ?, ?, ?, ?, ?)`,
				"bad-agenda-key", wsmailbox.ReplyID("bad-agenda-key"), string(roleLead), "/w", time.Now().UnixNano(),
				[]byte(`{"schema_version":2,"root":"/w","scope":"lead"}`),
				[]byte(`{broken-agenda`),
			)
			return err
		}); err != nil {
			t.Fatalf("seed records: %v", err)
		}

		// Board callback error is preserved untouched without sessionUnreadableError wrapping.
		boardErr := errors.New("board lock busy")
		_, err := s.loadRecordWithBoard(d, "board-err-key", partKey|partWhiteboard, nil, func(rec *sessionRecord, _ string, _ io.Writer, legacy legacyBoardReader) error {
			state, lerr := legacy()
			if lerr != nil || state == nil || state.Counter != 42 {
				t.Fatalf("legacy() = (%+v, %v), want counter=42", state, lerr)
			}
			return boardErr
		})
		if !errors.Is(err, boardErr) || errors.Is(err, errSessionUnreadable) || errors.Is(err, errSessionNotFound) {
			t.Fatalf("board callback err = %v, want exact boardErr", err)
		}

		// Future record schema_version is preserved without sessionUnreadableError wrapping.
		_, err = s.loadRecordWithBoard(d, "future-rec-key", partKey, nil, nil)
		if err == nil || !strings.Contains(err.Error(), "is newer than supported") || errors.Is(err, errSessionUnreadable) || errors.Is(err, errSessionNotFound) {
			t.Fatalf("future record version err = %v", err)
		}

		// Corrupt agenda JSON retains its own part decode error without matching errSessionNotFound.
		_, err = s.loadRecordWithBoard(d, "bad-agenda-key", partAgenda, nil, nil)
		if err == nil || !strings.Contains(err.Error(), "read session agenda.json") || errors.Is(err, errSessionUnreadable) || errors.Is(err, errSessionNotFound) {
			t.Fatalf("bad agenda err = %v", err)
		}

		// Closed registry / DB I/O error is wrapped as sessionUnreadableError (matching both sentinels).
		if err := r.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		_, err = s.loadRecordWithBoard(d, "board-err-key", partKey, nil, nil)
		if !errors.Is(err, errSessionUnreadable) || !errors.Is(err, errSessionNotFound) {
			t.Fatalf("closed DB load err = %v, want sessionUnreadableError", err)
		}

		// Corrupt sessions.db file on unbound store wraps DB I/O as sessionUnreadableError.
		badRoot, badDirs := newSessionDBTestDirs(t)
		if err := os.WriteFile(filepath.Join(badRoot, sessionDBName), []byte("not-a-sqlite-db"), 0o600); err != nil {
			t.Fatalf("write corrupt sessions.db: %v", err)
		}
		unbound := &sessionStore{cacheHome: badRoot}
		_, err = unbound.loadRecordWithBoard(badDirs, "any-key", partKey, nil, nil)
		if !errors.Is(err, errSessionUnreadable) || !errors.Is(err, errSessionNotFound) {
			t.Fatalf("corrupt DB load err = %v, want sessionUnreadableError", err)
		}

		// Future sessions.db schema_version preserves errSessionDBNewerSchema.
		newerRoot, newerDirs := newSessionDBTestDirs(t)
		newerDB := openTestSessionDB(t, newerDirs, false)
		if _, err := newerDB.db.Exec(`UPDATE session_meta SET value = ? WHERE key = ?`, strconv.Itoa(sessionDBSchemaVersion+1), sessionMetaSchemaVersion); err != nil {
			t.Fatalf("bump schema_version: %v", err)
		}
		_ = newerDB.close()
		newerStore := &sessionStore{cacheHome: newerRoot}
		_, err = newerStore.loadRecordWithBoard(newerDirs, "any-key", partKey, nil, nil)
		if !errors.Is(err, errSessionDBNewerSchema) || errors.Is(err, errSessionUnreadable) || errors.Is(err, errSessionNotFound) {
			t.Fatalf("newer DB schema err = %v, want errSessionDBNewerSchema", err)
		}
	})
}

func TestSessionDBReaderBoundCacheCoherenceConcurrentWrites(t *testing.T) {
	t.Run("concurrent_identity_and_part_writes_never_mix_versions", func(t *testing.T) {
		root, d := newSessionDBTestDirs(t)
		r := NewSessionRecordCaches()
		wstestutil.CloseBeforeTempDir(t, r.Close)
		if err := r.BindSessions(root); err != nil {
			t.Fatalf("BindSessions: %v", err)
		}

		key := "coherent-key"
		if err := r.withSessionDB(d, func(db *sessionDB) error {
			mustClaimSessionDBKey(t, db, key, sessionKeyRecord{
				Root:   "/work/seq-0",
				Scope:  string(roleLead),
				Parent: "parent-0",
			}, "", time.Now())
			return db.writeParts(key, &sessionRecord{
				sessionKeyRecord: sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Root: "/work/seq-0", Scope: string(roleLead), Parent: "parent-0"},
				Agenda:           map[string]json.RawMessage{"seq": json.RawMessage(`0`)},
			}, partAgenda, time.Now())
		}); err != nil {
			t.Fatalf("seed coherent-key: %v", err)
		}

		// Warm identity cache before concurrent updates.
		if err := r.withSessionDB(d, func(db *sessionDB) error {
			rec, err := db.readParts(key, partKey, nil)
			if err != nil {
				return err
			}
			if rec.Root != "/work/seq-0" {
				return fmt.Errorf("initial root = %q", rec.Root)
			}
			return nil
		}); err != nil {
			t.Fatalf("warm cache: %v", err)
		}

		const iterations = 120
		start := make(chan struct{})
		errCh := make(chan error, 8)
		var wg sync.WaitGroup

		// Writer commits matching (Root, Parent, Agenda["seq"]) atomically via writeParts.
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for seq := 1; seq <= iterations; seq++ {
				rec := sessionRecord{
					sessionKeyRecord: sessionKeyRecord{
						SchemaVersion: sessionRecordSchemaVersion,
						Root:          fmt.Sprintf("/work/seq-%d", seq),
						Scope:         string(roleLead),
						Parent:        fmt.Sprintf("parent-%d", seq),
					},
					Agenda: map[string]json.RawMessage{
						"seq": json.RawMessage(strconv.Itoa(seq)),
					},
				}
				if err := r.withSessionDB(d, func(db *sessionDB) error {
					return db.writeParts(key, &rec, partKey|partAgenda, time.Now())
				}); err != nil {
					errCh <- fmt.Errorf("write seq=%d: %w", seq, err)
					return
				}
			}
		}()

		// Multi-part readers verify identity and agenda always belong to the exact same commit.
		for readerID := 0; readerID < 3; readerID++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				for i := 0; i < iterations; i++ {
					var raw bytes.Buffer
					var got sessionRecord
					if err := r.withSessionDB(d, func(db *sessionDB) error {
						var err error
						got, err = db.readParts(key, partKey|partAgenda, &raw)
						return err
					}); err != nil {
						errCh <- fmt.Errorf("readParts multi: %w", err)
						return
					}
					var seq int
					if err := json.Unmarshal(got.Agenda["seq"], &seq); err != nil {
						errCh <- fmt.Errorf("unmarshal seq %q: %w", got.Agenda["seq"], err)
						return
					}
					wantRoot := fmt.Sprintf("/work/seq-%d", seq)
					wantParent := fmt.Sprintf("parent-%d", seq)
					if got.Root != wantRoot || got.Parent != wantParent {
						errCh <- fmt.Errorf("mixed identity/agenda read: got root=%q parent=%q with agenda seq=%d", got.Root, got.Parent, seq)
						return
					}
					if !bytes.Contains(raw.Bytes(), []byte(wantRoot)) {
						errCh <- fmt.Errorf("raw framing missing %q for seq=%d", wantRoot, seq)
						return
					}
				}
			}()
		}

		// Hot identity-only reader exercises the unlocked fast path concurrently.
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < iterations; i++ {
				var got sessionRecord
				if err := r.withSessionDB(d, func(db *sessionDB) error {
					var err error
					got, err = db.readParts(key, partKey, nil)
					return err
				}); err != nil {
					errCh <- fmt.Errorf("readParts id-only: %w", err)
					return
				}
				if !strings.HasPrefix(got.Root, "/work/seq-") {
					errCh <- fmt.Errorf("unexpected id-only root %q", got.Root)
					return
				}
			}
		}()

		close(start)
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatal(err)
		}
	})

	t.Run("bounded_cache_eviction_and_oversized_bypass", func(t *testing.T) {
		_, d := newSessionDBTestDirs(t)
		db := openTestSessionDB(t, d, true)

		db.mu.Lock()
		for i := 0; i < sessionDBIdentityMaxEntries+25; i++ {
			k := fmt.Sprintf("cap-%04d", i)
			db.putIdentityLocked(k, []byte(fmt.Sprintf(`{"schema_version":2,"root":"/w/%d","scope":"lead"}`, i)))
		}
		entries := len(db.identity)
		totalBytes := db.identityBytes
		// Oversized identity is never cached and does not evict existing entries.
		oversized := make([]byte, sessionDBIdentityMaxBytes+1)
		copy(oversized, `{"schema_version":2}`)
		db.putIdentityLocked("oversized-key", oversized)
		_, oversizedCached := db.identity["oversized-key"]
		db.mu.Unlock()

		if entries > sessionDBIdentityMaxEntries {
			t.Fatalf("identity cache entries = %d, want <= %d", entries, sessionDBIdentityMaxEntries)
		}
		if totalBytes > sessionDBIdentityMaxBytes {
			t.Fatalf("identity cache bytes = %d, want <= %d", totalBytes, sessionDBIdentityMaxBytes)
		}
		if oversizedCached {
			t.Fatal("oversized identity entry should not be cached")
		}
	})
}

func TestSessionDBReaderLockFreeCallbackReentry(t *testing.T) {
	for _, bound := range []bool{true, false} {
		name := "unbound"
		if bound {
			name = "bound"
		}
		t.Run(name, func(t *testing.T) {
			root, d := newSessionDBTestDirs(t)
			var r *SessionRecordCaches
			if bound {
				r = NewSessionRecordCaches()
				wstestutil.CloseBeforeTempDir(t, r.Close)
				if err := r.BindSessions(root); err != nil {
					t.Fatalf("BindSessions: %v", err)
				}
			}
			s := &sessionStore{cacheHome: root, records: r}

			if err := s.withSessionDB(d, func(db *sessionDB) error {
				mustClaimSessionDBKey(t, db, "primary-key", sessionKeyRecord{Root: "/w", Scope: string(roleLead)}, "", time.Now())
				if err := db.writeParts("primary-key", &sessionRecord{
					sessionKeyRecord: sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Root: "/w", Scope: string(roleLead)},
					Whiteboard:       &wswhiteboard.State{Counter: 11},
				}, partWhiteboard, time.Now()); err != nil {
					return err
				}
				mustClaimSessionDBKey(t, db, "peer-key", sessionKeyRecord{Root: "/w", Scope: string(roleDelegate), Parent: "primary-key"}, "", time.Now())
				return nil
			}); err != nil {
				t.Fatalf("seed records: %v", err)
			}

			// openBoard is skipped when partWhiteboard is not requested.
			if _, err := s.loadRecordWithBoard(d, "primary-key", partKey, nil, func(*sessionRecord, string, io.Writer, legacyBoardReader) error {
				t.Fatal("openBoard called without partWhiteboard")
				return nil
			}); err != nil {
				t.Fatalf("loadRecordWithBoard(partKey): %v", err)
			}

			callbackCalled := false
			rec, err := s.loadRecordWithBoard(d, "primary-key", partKey|partWhiteboard, nil, func(loaded *sessionRecord, key string, _ io.Writer, legacy legacyBoardReader) error {
				callbackCalled = true
				state, lerr := legacy()
				if lerr != nil || state == nil || state.Counter != 11 {
					return fmt.Errorf("legacy() = (%+v, %v)", state, lerr)
				}
				// Re-enter sessionStore and sessionDB reads/writes inside openBoard;
				// all db.mu and SQLite transactions must already be released.
				peer, perr := s.loadRecordWithBoard(d, "peer-key", partKey, nil, nil)
				if perr != nil || peer.Parent != "primary-key" {
					return fmt.Errorf("reentrant loadRecordWithBoard = (%+v, %v)", peer, perr)
				}
				keys, kerr := s.keysForReply(d, wsmailbox.ReplyID("peer-key"))
				if kerr != nil || len(keys) != 1 || keys[0] != "peer-key" {
					return fmt.Errorf("reentrant keysForReply = (%v, %v)", keys, kerr)
				}
				if werr := s.withSessionDB(d, func(db *sessionDB) error {
					return db.writeParts("peer-key", &sessionRecord{
						sessionKeyRecord: peer.sessionKeyRecord,
						Agenda:           map[string]json.RawMessage{"reentered": json.RawMessage(`true`)},
					}, partAgenda, time.Now())
				}); werr != nil {
					return fmt.Errorf("reentrant writeParts: %w", werr)
				}
				loaded.Whiteboard = state
				return nil
			})
			if err != nil {
				t.Fatalf("loadRecordWithBoard(partWhiteboard): %v", err)
			}
			if !callbackCalled || rec.Whiteboard == nil || rec.Whiteboard.Counter != 11 {
				t.Fatalf("callbackCalled=%v rec.Whiteboard=%+v", callbackCalled, rec.Whiteboard)
			}
		})
	}
}

func TestSessionDBReaderIndexedReplyFallback(t *testing.T) {
	root, d := newSessionDBTestDirs(t)
	r := NewSessionRecordCaches()
	wstestutil.CloseBeforeTempDir(t, r.Close)

	// Seed two legacy split sessions before BindSessions so !complete at open.
	kDB := "reply-already-in-db"
	kLegacy := "reply-legacy-fallback"
	writeSplitFixtureFile(t, d, kDB, "key.json", []byte(`{"schema_version":2,"root":"/w","scope":"lead"}`), time.Now())
	writeSplitFixtureFile(t, d, kLegacy, "key.json", []byte(`{"schema_version":2,"root":"/w","scope":"lead"}`), time.Now())

	if err := r.BindSessions(root); err != nil {
		t.Fatalf("BindSessions: %v", err)
	}
	s := &sessionStore{cacheHome: root, records: r}

	if keys, err := s.keysForReply(d, "   "); err != nil || len(keys) != 0 {
		t.Fatalf("blank keysForReply = (%v, %v), want nil, nil", keys, err)
	}

	// Import only kDB into SQLite while migration remains incomplete.
	if err := r.withSessionDB(d, func(db *sessionDB) error {
		return db.ensureKey(kDB)
	}); err != nil {
		t.Fatalf("ensureKey(%s): %v", kDB, err)
	}

	// Indexed DB hit must not scan legacy directories.
	beforeIO := wsstate.FileIOCounters()
	gotDB, err := s.keysForReply(d, wsmailbox.ReplyID(kDB))
	if err != nil {
		t.Fatalf("keysForReply(kDB): %v", err)
	}
	if fmt.Sprint(gotDB) != fmt.Sprint([]string{kDB}) {
		t.Fatalf("keysForReply(kDB) = %v, want [%s]", gotDB, kDB)
	}
	if got := recordIODelta(beforeIO, "read_dir"); got != 0 {
		t.Fatalf("indexed keysForReply read_dir delta = %d, want 0", got)
	}

	// Indexed DB miss while !complete falls back to legacy scan + read-through import.
	gotLegacy, err := s.keysForReply(d, wsmailbox.ReplyID(kLegacy))
	if err != nil {
		t.Fatalf("keysForReply(kLegacy): %v", err)
	}
	if fmt.Sprint(gotLegacy) != fmt.Sprint([]string{kLegacy}) {
		t.Fatalf("keysForReply(kLegacy) = %v, want [%s]", gotLegacy, kLegacy)
	}

	// Complete import, then verify misses touch zero filesystem directories or files.
	if err := r.ImportSessions(context.Background()); err != nil {
		t.Fatalf("ImportSessions: %v", err)
	}
	beforeIO = wsstate.FileIOCounters()
	gotMiss, err := s.keysForReply(d, "nonexistent-reply-id")
	if err != nil || len(gotMiss) != 0 {
		t.Fatalf("complete keysForReply(miss) = (%v, %v), want nil, nil", gotMiss, err)
	}
	if dDir, dFile := recordIODelta(beforeIO, "read_dir"), recordIODelta(beforeIO, "read_file"); dDir != 0 || dFile != 0 {
		t.Fatalf("complete keysForReply IO deltas = (read_dir=%d, read_file=%d), want (0, 0)", dDir, dFile)
	}
}

func TestSessionDBReaderClaimCollisionAndMarkers(t *testing.T) {
	t.Run("claimKey_collisions_and_incomplete_legacy_guard", func(t *testing.T) {
		_, d := newSessionDBTestDirs(t)
		legacySplit := "legacy-split-taken"
		legacySingle := "legacy-single-taken"
		splitBytes := []byte(`{"schema_version":2,"root":"/legacy/split","scope":"lead"}`)
		singleBytes := []byte(`{"schema_version":1,"root":"/legacy/single","scope":"leaf"}`)
		splitPath := writeSplitFixtureFile(t, d, legacySplit, "key.json", splitBytes, time.Now())
		singlePath := writeSingleLegacyFixtureFile(t, d, legacySingle, singleBytes, time.Now())

		db := openTestSessionDB(t, d, true)
		if db.complete.Load() {
			t.Fatal("expected incomplete migration when legacy dirs exist")
		}

		// Legacy split/single keys cannot be claimed while !complete and stay untouched on disk.
		for _, taken := range []string{legacySplit, legacySingle} {
			claimed, err := db.claimKey(taken, []byte(`{"schema_version":2,"root":"/new","scope":"lead"}`), "pp", time.Now())
			if err != nil || claimed {
				t.Fatalf("claimKey(%s) = (%v, %v), want (false, nil)", taken, claimed, err)
			}
			assertSessionRowMissing(t, db.db, taken)
		}
		if got, err := os.ReadFile(splitPath); err != nil || !bytes.Equal(got, splitBytes) {
			t.Fatalf("legacy split mutated: err=%v", err)
		}
		if got, err := os.ReadFile(singlePath); err != nil || !bytes.Equal(got, singleBytes) {
			t.Fatalf("legacy single mutated: err=%v", err)
		}

		// Fresh key claim writes row + policy_parent + identity cache; second claim collides cleanly.
		fresh := "fresh-claimed-key"
		payload := []byte(`{"schema_version":2,"root":"/w","scope":"worker","parent":"lead-1"}`)
		claimed, err := db.claimKey(fresh, payload, "  policy-lead  ", time.Now())
		if err != nil || !claimed {
			t.Fatalf("claimKey(%s) = (%v, %v), want (true, nil)", fresh, claimed, err)
		}
		row := readSessionDBRow(t, db.db, fresh)
		if row.policyParent != "policy-lead" || row.parent != "lead-1" || row.scope != "worker" || row.replyID != wsmailbox.ReplyID(fresh) {
			t.Fatalf("claimed row = %+v", row)
		}
		claimedAgain, err := db.claimKey(fresh, []byte(`{"schema_version":2,"root":"/other","scope":"lead"}`), "", time.Now())
		if err != nil || claimedAgain {
			t.Fatalf("duplicate claimKey(%s) = (%v, %v), want (false, nil)", fresh, claimedAgain, err)
		}
		if rowAfter := readSessionDBRow(t, db.db, fresh); rowAfter.root != "/w" {
			t.Fatalf("duplicate claim overwrote root to %q", rowAfter.root)
		}

		if _, err := db.claimKey("../bad", payload, "", time.Now()); err != errSessionNotFound {
			t.Fatalf("unsafe claimKey err = %v, want errSessionNotFound", err)
		}
		if _, err := db.claimKey("bad-json-claim", []byte(`not-json`), "", time.Now()); !errors.Is(err, errSessionUnreadable) {
			t.Fatalf("bad JSON claimKey err = %v, want sessionUnreadableError", err)
		}
	})

	t.Run("markers_read_write_validation_and_read_through", func(t *testing.T) {
		_, d := newSessionDBTestDirs(t)
		legacyKey := "marker-legacy-key"
		writeSplitFixtureFile(t, d, legacyKey, "key.json", []byte(`{"schema_version":2,"root":"/w","scope":"worker"}`), time.Now())
		writeSplitFixtureFile(t, d, legacyKey, policyParentName, []byte(`{"key":"legacy-policy"}`), time.Now())
		writeSplitFixtureFile(t, d, legacyKey, subleadMarkerName, []byte(`{"enabled":true}`), time.Now())

		db := openTestSessionDB(t, d, false)

		// Read-through imports legacy markers on incomplete migration.
		gotPolicy, err := db.readMarker(legacyKey, "policy_parent")
		if err != nil || string(gotPolicy) != "legacy-policy" {
			t.Fatalf("readMarker(policy_parent) = (%q, %v)", gotPolicy, err)
		}
		gotSublead, err := db.readMarker(legacyKey, "sublead")
		if err != nil || string(gotSublead) != `{"enabled":true}` {
			t.Fatalf("readMarker(sublead) = (%q, %v)", gotSublead, err)
		}

		beforeRow := readSessionDBRow(t, db.db, legacyKey)

		// writeMarker updates allowlisted markers without touching identity or last_touched_at.
		if err := db.writeMarker(legacyKey, "policy_parent", []byte("  new-policy  ")); err != nil {
			t.Fatalf("writeMarker(policy_parent): %v", err)
		}
		if err := db.writeMarker(legacyKey, "playbook", []byte(`{"stem":"worker"}`)); err != nil {
			t.Fatalf("writeMarker(playbook): %v", err)
		}
		if err := db.writeMarker(legacyKey, "board_explorer", []byte(`{"open":true}`)); err != nil {
			t.Fatalf("writeMarker(board_explorer): %v", err)
		}

		afterRow := readSessionDBRow(t, db.db, legacyKey)
		if !bytes.Equal(afterRow.identity, beforeRow.identity) || afterRow.lastTouchedAt != beforeRow.lastTouchedAt {
			t.Fatalf("writeMarker mutated identity or last_touched_at")
		}
		if afterRow.policyParent != "new-policy" || afterRow.playbook.String != `{"stem":"worker"}` || afterRow.boardExplorer.String != `{"open":true}` {
			t.Fatalf("marker row mismatch: %+v", afterRow)
		}

		// Clearing markers returns (nil, nil).
		if err := db.writeMarker(legacyKey, "policy_parent", nil); err != nil {
			t.Fatalf("clear policy_parent: %v", err)
		}
		if err := db.writeMarker(legacyKey, "board_explorer", nil); err != nil {
			t.Fatalf("clear board_explorer: %v", err)
		}
		if v, err := db.readMarker(legacyKey, "policy_parent"); err != nil || v != nil {
			t.Fatalf("cleared policy_parent = (%q, %v), want nil, nil", v, err)
		}
		if v, err := db.readMarker(legacyKey, "board_explorer"); err != nil || v != nil {
			t.Fatalf("cleared board_explorer = (%q, %v), want nil, nil", v, err)
		}

		// Validation & missing key errors.
		if err := db.writeMarker(legacyKey, "sublead", []byte("{bad-json")); err == nil {
			t.Fatal("writeMarker accepted invalid JSON")
		}
		if err := db.writeMarker(legacyKey, "identity", []byte(`{}`)); err == nil {
			t.Fatal("writeMarker accepted disallowed column")
		}
		if _, err := db.readMarker(legacyKey, "agenda"); err == nil {
			t.Fatal("readMarker accepted disallowed column")
		}
		if _, err := db.readMarker("missing-marker-key", "sublead"); err != errSessionNotFound {
			t.Fatalf("missing readMarker err = %v, want errSessionNotFound", err)
		}
		if err := db.writeMarker("missing-marker-key", "sublead", []byte(`{}`)); !errors.Is(err, errSessionNotFound) {
			t.Fatalf("missing writeMarker err = %v, want errSessionNotFound", err)
		}
	})
}
