package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wssqlite"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func mustSessionDirs(t *testing.T, s *sessionStore) sessionDirs {
	t.Helper()
	d, err := s.dirs()
	if err != nil {
		t.Fatalf("dirs: %v", err)
	}
	return d
}

func sidecarSQLState(t *testing.T, s *sessionStore, key string) (policy string, marker []byte, markerNull bool) {
	t.Helper()
	d := mustSessionDirs(t, s)
	if err := s.withSessionDB(d, func(db *sessionDB) error {
		db.mu.Lock()
		defer db.mu.Unlock()
		var raw []byte
		if err := db.db.QueryRowContext(context.Background(),
			`SELECT policy_parent, board_sidecar, board_sidecar IS NULL FROM sessions WHERE key = ?`, key,
		).Scan(&policy, &raw, &markerNull); err != nil {
			return err
		}
		if !markerNull {
			marker = append([]byte(nil), raw...)
		}
		return nil
	}); err != nil {
		t.Fatalf("sidecarSQLState(%q): %v", key, err)
	}
	return policy, marker, markerNull
}

func sidecarRowCount(t *testing.T, s *sessionStore, key string) int {
	t.Helper()
	d := mustSessionDirs(t, s)
	var n int
	if err := s.withSessionDB(d, func(db *sessionDB) error {
		db.mu.Lock()
		defer db.mu.Unlock()
		return db.db.QueryRowContext(context.Background(), `SELECT count(*) FROM sessions WHERE key = ?`, key).Scan(&n)
	}); err != nil {
		t.Fatalf("sidecarRowCount(%q): %v", key, err)
	}
	return n
}

func newSidecarFixture(t *testing.T) (*SessionRecordCaches, *sessionStore, *AgentKeyStore, string, string, string, wsagent.PlaybookCredential) {
	t.Helper()
	cacheRoot, _ := lineageCacheHome(t)
	records := boundLineageRecords(t, cacheRoot)
	store := newSessionStore()
	store.records = records
	keys := NewAgentKeyStore()
	keys.ShareSessionRecords(records)
	root := t.TempDir()
	board, err := keys.store.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	child, credential, err := keys.MintBoardSidecarChild(root, board)
	if err != nil {
		t.Fatal(err)
	}
	return records, store, keys, root, board, child, credential
}

func TestSessionDBSidecarClaimAtomicMarkerPolicy(t *testing.T) {
	t.Run("mint_board_sidecar_child_atomic", func(t *testing.T) {
		_, store, keys, root, board, child, credential := newSidecarFixture(t)
		if credential.Scope != string(roleLead) || credential.SpawnerKey != board || !credential.Parented {
			t.Fatalf("credential = %+v", credential)
		}
		row := sessionTestRow(t, store, child)
		var identity sessionKeyRecord
		if err := json.Unmarshal(row.identity, &identity); err != nil {
			t.Fatal(err)
		}
		if identity.Root != root || identity.Scope != string(roleLead) || identity.Parent != board || identity.CompanionRole != "" {
			t.Fatalf("child identity = %+v", identity)
		}
		policy, marker, markerNull := sidecarSQLState(t, store, child)
		if policy != board || markerNull {
			t.Fatalf("child sidecar state policy=%q marker=%s null=%v", policy, marker, markerNull)
		}
		if owner, marked := store.boardSidecarBoardKey(child); !marked || owner != board {
			t.Fatalf("boardSidecarBoardKey = (%q, %v)", owner, marked)
		}
		if _, proof := store.boardSidecarProof(board, child); proof != boardSidecarProofValid {
			t.Fatalf("proof = %v", proof)
		}
		if p, m, null := sidecarSQLState(t, store, board); p != "" || !null || len(m) != 0 {
			t.Fatalf("board unexpectedly marked: policy=%q marker=%s null=%v", p, m, null)
		}

		ordinary, err := store.mint(root, roleLead, board)
		if err != nil {
			t.Fatal(err)
		}
		if p, m, null := sidecarSQLState(t, store, ordinary); p != "" || !null || len(m) != 0 {
			t.Fatalf("ordinary child marked: policy=%q marker=%s null=%v", p, m, null)
		}
		if owner, marked := store.boardSidecarBoardKey(ordinary); marked || owner != "" {
			t.Fatalf("ordinary child classified = (%q, %v)", owner, marked)
		}

		// Invalid sidecarOwner rejects the whole claim, leaving no row or marker.
		d := mustSessionDirs(t, store)
		badPayload, err := json.Marshal(sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Root: root, Scope: string(roleLead), Parent: "other-parent"})
		if err != nil {
			t.Fatal(err)
		}
		if claimed, err := store.claimSession(d, "sidecar-bad-00", badPayload, board, board); claimed || err == nil {
			t.Fatalf("invalid sidecar claim = (%v, %v), want false error", claimed, err)
		}
		if n := sidecarRowCount(t, store, "sidecar-bad-00"); n != 0 {
			t.Fatalf("failed sidecar claim left %d rows", n)
		}

		// A second top-level lead cannot mint an executor.
		otherBoard, err := keys.store.mint(root, roleLead, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := keys.MintBoardSidecarChild(root, otherBoard+"-child"); err == nil {
			t.Fatal("minted sidecar for unknown lead")
		}

		// An already-published ordinary row cannot be promoted by a later claim.
		d = mustSessionDirs(t, store)
		if claimed, err := store.claimSession(d, ordinary, badPayload, board, board); claimed || err != nil {
			t.Fatalf("pre-claimed promotion = (%v, %v), want false nil", claimed, err)
		}
		if p, m, null := sidecarSQLState(t, store, ordinary); p != "" || !null || len(m) != 0 {
			t.Fatalf("pre-claimed row promoted: policy=%q marker=%s null=%v", p, m, null)
		}
	})

	t.Run("concurrent_claim_conflict_write_once", func(t *testing.T) {
		_, store, _, root, board, _, _ := newSidecarFixture(t)
		key := "sidecar-race-00"
		payload, err := json.Marshal(sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Root: root, Scope: string(roleLead), Parent: board})
		if err != nil {
			t.Fatal(err)
		}
		d := mustSessionDirs(t, store)
		const workers = 2
		var wg sync.WaitGroup
		results := make([]bool, workers)
		errs := make([]error, workers)
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				results[i], errs[i] = store.claimSession(d, key, payload, board, board)
			}(i)
		}
		wg.Wait()
		wins := 0
		for i := range results {
			if errs[i] != nil {
				t.Fatalf("claim %d: %v", i, errs[i])
			}
			if results[i] {
				wins++
			}
		}
		if wins != 1 {
			t.Fatalf("claim wins = %d, want 1", wins)
		}
		policy, marker, markerNull := sidecarSQLState(t, store, key)
		if policy != board || markerNull {
			t.Fatalf("conflicting claim marker state policy=%q marker=%s null=%v", policy, marker, markerNull)
		}
		// A later conflicting claim cannot rewrite the immutable marker/policy.
		conflicting, err := json.Marshal(sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Root: root, Scope: string(roleLead), Parent: "replacement-board"})
		if err != nil {
			t.Fatal(err)
		}
		if claimed, err := store.claimSession(d, key, conflicting, "replacement-board", ""); claimed || err != nil {
			t.Fatalf("post-issue claim = (%v, %v), want false nil", claimed, err)
		}
		policyAfter, markerAfter, nullAfter := sidecarSQLState(t, store, key)
		if policyAfter != policy || nullAfter != markerNull || string(markerAfter) != string(marker) {
			t.Fatalf("write-once violated: policy %q -> %q marker %s -> %s", policy, policyAfter, marker, markerAfter)
		}
	})
}

func TestSessionDBSidecarProofStates(t *testing.T) {
	rewriteIdentity := func(t *testing.T, store *sessionStore, key string, change func(*sessionKeyRecord)) {
		t.Helper()
		raw := sessionTestRow(t, store, key).identity
		var rec sessionKeyRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			t.Fatal(err)
		}
		change(&rec)
		payload, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		sessionTestExec(t, store, key, `UPDATE sessions SET identity = ? WHERE key = ?`, payload, key)
	}

	cases := []struct {
		name   string
		want   boardSidecarProofResult
		mutate func(t *testing.T, store *sessionStore, board, child, root string)
	}{
		{"valid", boardSidecarProofValid, func(*testing.T, *sessionStore, string, string, string) {}},
		{"missing_child", boardSidecarProofMissing, func(t *testing.T, store *sessionStore, _, child, _ string) {
			sessionTestDelete(t, store, child)
		}},
		{"missing_parent", boardSidecarProofInvalid, func(t *testing.T, store *sessionStore, board, _, _ string) {
			sessionTestDelete(t, store, board)
		}},
		{"absent_marker", boardSidecarProofInvalid, func(t *testing.T, store *sessionStore, _, child, _ string) {
			sessionTestExec(t, store, child, `UPDATE sessions SET board_sidecar = NULL WHERE key = ?`, child)
		}},
		{"malformed_marker", boardSidecarProofInvalid, func(t *testing.T, store *sessionStore, _, child, _ string) {
			sessionTestExec(t, store, child, `UPDATE sessions SET board_sidecar = ? WHERE key = ?`, []byte(`{`), child)
		}},
		{"wrong_marker_child", boardSidecarProofInvalid, func(t *testing.T, store *sessionStore, board, child, _ string) {
			data, _ := json.Marshal(boardSidecarMarker{ChildKey: "someone-else", BoardKey: board})
			sessionTestExec(t, store, child, `UPDATE sessions SET board_sidecar = ? WHERE key = ?`, data, child)
		}},
		{"wrong_marker_board", boardSidecarProofInvalid, func(t *testing.T, store *sessionStore, _, child, _ string) {
			data, _ := json.Marshal(boardSidecarMarker{ChildKey: child, BoardKey: "other-board"})
			sessionTestExec(t, store, child, `UPDATE sessions SET board_sidecar = ? WHERE key = ?`, data, child)
		}},
		{"wrong_policy", boardSidecarProofInvalid, func(t *testing.T, store *sessionStore, _, child, _ string) {
			sessionTestExec(t, store, child, `UPDATE sessions SET policy_parent = 'other-board' WHERE key = ?`, child)
		}},
		{"malformed_child_identity", boardSidecarProofInvalid, func(t *testing.T, store *sessionStore, _, child, _ string) {
			sessionTestExec(t, store, child, `UPDATE sessions SET identity = ? WHERE key = ?`, []byte(`{`), child)
		}},
		{"malformed_parent_identity", boardSidecarProofInvalid, func(t *testing.T, store *sessionStore, board, _, _ string) {
			sessionTestExec(t, store, board, `UPDATE sessions SET identity = ? WHERE key = ?`, []byte(`{`), board)
		}},
		{"child_parent", boardSidecarProofInvalid, func(t *testing.T, store *sessionStore, _, child, _ string) {
			rewriteIdentity(t, store, child, func(r *sessionKeyRecord) { r.Parent = "wrong-parent" })
		}},
		{"child_scope", boardSidecarProofInvalid, func(t *testing.T, store *sessionStore, _, child, _ string) {
			rewriteIdentity(t, store, child, func(r *sessionKeyRecord) { r.Scope = string(roleDelegate) })
		}},
		{"child_companion", boardSidecarProofInvalid, func(t *testing.T, store *sessionStore, _, child, _ string) {
			rewriteIdentity(t, store, child, func(r *sessionKeyRecord) { r.CompanionRole = CompanionRoleBody })
		}},
		{"root_mismatch", boardSidecarProofInvalid, func(t *testing.T, store *sessionStore, _, child, _ string) {
			rewriteIdentity(t, store, child, func(r *sessionKeyRecord) { r.Root = t.TempDir() })
		}},
		{"parent_scope", boardSidecarProofInvalid, func(t *testing.T, store *sessionStore, board, _, _ string) {
			rewriteIdentity(t, store, board, func(r *sessionKeyRecord) { r.Scope = string(roleDelegate) })
		}},
		{"parent_parented", boardSidecarProofInvalid, func(t *testing.T, store *sessionStore, board, _, _ string) {
			rewriteIdentity(t, store, board, func(r *sessionKeyRecord) { r.Parent = "another-lead" })
		}},
		{"parent_companion", boardSidecarProofInvalid, func(t *testing.T, store *sessionStore, board, _, _ string) {
			rewriteIdentity(t, store, board, func(r *sessionKeyRecord) { r.CompanionRole = CompanionRoleBody })
		}},
		{"root_empty", boardSidecarProofInvalid, func(t *testing.T, store *sessionStore, _, child, _ string) {
			rewriteIdentity(t, store, child, func(r *sessionKeyRecord) { r.Root = "" })
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, store, _, root, board, child, _ := newSidecarFixture(t)
			tc.mutate(t, store, board, child, root)
			proof, result := store.boardSidecarProof(board, child)
			if result != tc.want {
				t.Fatalf("proof result = %v, want %v", result, tc.want)
			}
			if tc.want == boardSidecarProofValid && proof.root != root {
				t.Fatalf("proof root = %q, want %q", proof.root, root)
			}
		})
	}

	t.Run("classification_distinguishes_absent_and_malformed", func(t *testing.T) {
		_, store, _, root, board, child, _ := newSidecarFixture(t)
		ordinary, err := store.mint(root, roleLead, board)
		if err != nil {
			t.Fatal(err)
		}
		if owner, marked := store.boardSidecarBoardKey(child); !marked || owner != board {
			t.Fatalf("valid classification = (%q, %v)", owner, marked)
		}
		if owner, marked := store.boardSidecarBoardKey(ordinary); marked || owner != "" {
			t.Fatalf("absent classification = (%q, %v)", owner, marked)
		}
		if owner, marked := store.boardSidecarBoardKey("never-existed-00"); marked || owner != "" {
			t.Fatalf("missing row classification = (%q, %v)", owner, marked)
		}
		sessionTestExec(t, store, ordinary, `UPDATE sessions SET board_sidecar = ? WHERE key = ?`, []byte(`{`), ordinary)
		if owner, marked := store.boardSidecarBoardKey(ordinary); !marked || owner != "" {
			t.Fatalf("malformed classification = (%q, %v), want empty marked", owner, marked)
		}
		sessionTestExec(t, store, child, `UPDATE sessions SET board_sidecar = ? WHERE key = ?`, []byte(`{"child_key":"other","board_key":"other-board"}`), child)
		if owner, marked := store.boardSidecarBoardKey(child); !marked || owner != "" {
			t.Fatalf("mismatched classification = (%q, %v), want empty marked", owner, marked)
		}
	})
}

func TestSessionDBSidecarImportPrecedenceAndMalformed(t *testing.T) {
	t.Run("split_import_precedence_and_malformed", func(t *testing.T) {
		cacheRoot, d := lineageCacheHome(t)
		root := t.TempDir()
		board := "imp-board-00"
		validKey := "imp-valid-00"
		malformedKey := "imp-malformed-00"
		mtime := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
		identity := func(key string) []byte {
			b, _ := json.Marshal(sessionKeyRecord{SchemaVersion: 2, Root: root, Scope: string(roleLead), Parent: board})
			return b
		}
		validMarker, _ := json.Marshal(boardSidecarMarker{ChildKey: validKey, BoardKey: board})
		validMarkerPath := writeSplitFixtureFile(t, d, validKey, boardSidecarMarkerName, validMarker, mtime)
		policyPath := writeSplitFixtureFile(t, d, validKey, policyParentName, []byte(`{"key":"  `+board+`  "}`), mtime)
		writeSplitFixtureFile(t, d, validKey, "key.json", identity(validKey), mtime)
		malformedMarker := []byte(`{malformed-board-sidecar`)
		malformedMarkerPath := writeSplitFixtureFile(t, d, malformedKey, boardSidecarMarkerName, malformedMarker, mtime)
		writeSplitFixtureFile(t, d, malformedKey, policyParentName, []byte(`{malformed-policy`), mtime)
		writeSplitFixtureFile(t, d, malformedKey, "key.json", identity(malformedKey), mtime)

		records := boundLineageRecords(t, cacheRoot)
		store := newSessionStore()
		store.records = records

		// On-demand read-through imports both legacy markers without touching files.
		if owner, marked := store.boardSidecarBoardKey(validKey); !marked || owner != board {
			t.Fatalf("read-through marker = (%q, %v)", owner, marked)
		}
		if policy, ok := store.policyParentOf(d, validKey); !ok || policy != board {
			t.Fatalf("read-through policy = (%q, %v)", policy, ok)
		}
		if owner, marked := store.boardSidecarBoardKey(malformedKey); !marked || owner != "" {
			t.Fatalf("malformed read-through = (%q, %v), want marked empty", owner, marked)
		}
		_, marker, null := sidecarSQLState(t, store, malformedKey)
		if null || string(marker) != string(malformedMarker) {
			t.Fatalf("malformed marker not preserved: null=%v marker=%q", null, marker)
		}
		if policy, _, _ := sidecarSQLState(t, store, malformedKey); policy != "" {
			t.Fatalf("malformed policy imported as %q", policy)
		}
		if got, err := os.ReadFile(validMarkerPath); err != nil || string(got) != string(validMarker) {
			t.Fatalf("legacy marker modified: %q %v", got, err)
		}
		if got, err := os.ReadFile(policyPath); err != nil || !strings.Contains(string(got), board) {
			t.Fatalf("legacy policy modified: %q %v", got, err)
		}
		if got, err := os.ReadFile(malformedMarkerPath); err != nil || string(got) != string(malformedMarker) {
			t.Fatalf("legacy malformed marker modified: %q %v", got, err)
		}

		// An existing SQL row wins over conflicting legacy markers during batch import.
		precedenceKey, err := store.mint(root, roleLead, board)
		if err != nil {
			t.Fatal(err)
		}
		legacyMarker, _ := json.Marshal(boardSidecarMarker{ChildKey: precedenceKey, BoardKey: board})
		writeSplitFixtureFile(t, d, precedenceKey, boardSidecarMarkerName, legacyMarker, mtime)
		writeSplitFixtureFile(t, d, precedenceKey, policyParentName, []byte(`{"key":"`+board+`"}`), mtime)
		writeSplitFixtureFile(t, d, precedenceKey, "key.json", identity(precedenceKey), mtime)
		if p, _, null := sidecarSQLState(t, store, precedenceKey); p != "" || !null {
			t.Fatalf("minted precedence row pre-import = policy %q null %v", p, null)
		}

		if err := records.ImportSessions(context.Background()); err != nil {
			t.Fatalf("ImportSessions: %v", err)
		}
		if p, _, null := sidecarSQLState(t, store, precedenceKey); p != "" || !null {
			t.Fatalf("legacy overwrote existing SQL row: policy %q null %v", p, null)
		}

		// Late legacy files are never scanned or read after completion.
		lateKey := "imp-late-00"
		writeSplitFixtureFile(t, d, lateKey, boardSidecarMarkerName, validMarker, mtime)
		writeSplitFixtureFile(t, d, lateKey, "key.json", identity(lateKey), mtime)
		beforeIO := wsstate.FileIOCounters()
		if owner, marked := store.boardSidecarBoardKey(validKey); !marked || owner != board {
			t.Fatalf("completed marker = (%q, %v)", owner, marked)
		}
		if owner, marked := store.boardSidecarBoardKey(lateKey); marked || owner != "" {
			t.Fatalf("late legacy imported after completion: (%q, %v)", owner, marked)
		}
		if err := records.ImportSessions(context.Background()); err != nil {
			t.Fatalf("second ImportSessions: %v", err)
		}
		for _, op := range []string{"read_dir", "read_file"} {
			if delta := recordIODelta(beforeIO, op); delta != 0 {
				t.Fatalf("post-completion %s delta = %d, want 0", op, delta)
			}
		}
	})

	t.Run("unreadable_marker_on_demand_marked_without_row", func(t *testing.T) {
		cacheRoot, d := lineageCacheHome(t)
		root := t.TempDir()
		key := "imp-unreadable-00"
		writeSplitFixtureFile(t, d, key, "key.json", []byte(mustMarshalJSON(t, sessionKeyRecord{SchemaVersion: 2, Root: root, Scope: string(roleLead)})), time.Time{})
		if err := os.MkdirAll(filepath.Join(d.keyDir(key), boardSidecarMarkerName), 0o755); err != nil {
			t.Fatal(err)
		}
		records := boundLineageRecords(t, cacheRoot)
		store := newSessionStore()
		store.records = records
		if owner, marked := store.boardSidecarBoardKey(key); !marked || owner != "" {
			t.Fatalf("unreadable marker = (%q, %v), want empty marked", owner, marked)
		}
		if n := sidecarRowCount(t, store, key); n != 0 {
			t.Fatalf("unreadable marker inserted %d rows", n)
		}
	})
}

func TestSessionDBSidecarUpgradePreColumnV1(t *testing.T) {
	oldSchema := []string{
		`CREATE TABLE session_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL) WITHOUT ROWID`,
		`CREATE TABLE sessions (
			key TEXT PRIMARY KEY,
			reply_id TEXT NOT NULL,
			parent TEXT NOT NULL DEFAULT '',
			policy_parent TEXT NOT NULL DEFAULT '',
			scope TEXT NOT NULL DEFAULT '',
			root TEXT NOT NULL DEFAULT '',
			last_touched_at INTEGER NOT NULL,
			identity BLOB NOT NULL,
			agenda BLOB,
			todos BLOB,
			whiteboard BLOB,
			sublead BLOB,
			playbook BLOB,
			board_explorer BLOB
		)`,
		`CREATE INDEX sessions_reply ON sessions(reply_id, key)`,
		`CREATE INDEX sessions_parent ON sessions(parent, key)`,
		`CREATE INDEX sessions_policy ON sessions(policy_parent, key)`,
		`CREATE INDEX sessions_scope ON sessions(scope)`,
		`CREATE INDEX sessions_root ON sessions(root)`,
		`CREATE INDEX sessions_activity ON sessions(last_touched_at, key)`,
	}
	seedOldV1 := func(t *testing.T, d sessionDirs, key, root string, at time.Time) {
		t.Helper()
		dbPath := filepath.Join(d.cacheRoot(), sessionDBName)
		if err := os.MkdirAll(d.cacheRoot(), 0o700); err != nil {
			t.Fatal(err)
		}
		raw, err := sql.Open("sqlite", wssqlite.FileURI(dbPath))
		if err != nil {
			t.Fatalf("raw sqlite: %v", err)
		}
		defer raw.Close()
		for _, stmt := range oldSchema {
			if _, err := raw.Exec(stmt); err != nil {
				t.Fatalf("%s: %v", stmt, err)
			}
		}
		payload, err := json.Marshal(sessionKeyRecord{SchemaVersion: sessionRecordSchemaVersion, Root: root, Scope: string(roleLead)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := raw.Exec(`INSERT INTO sessions (key, reply_id, parent, policy_parent, scope, root, last_touched_at, identity) VALUES (?, ?, '', '', ?, ?, ?, ?)`,
			key, wsmailbox.ReplyID(key), string(roleLead), root, at.UnixNano(), payload); err != nil {
			t.Fatalf("seed row: %v", err)
		}
		if _, err := raw.Exec(`INSERT INTO session_meta (key, value) VALUES ('schema_version', '1')`); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("partial_import_preserved_then_completed", func(t *testing.T) {
		cacheRoot, d := lineageCacheHome(t)
		root := t.TempDir()
		at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
		existing := "upgrade-existing-00"
		seedOldV1(t, d, existing, root, at)
		rawDB, err := sql.Open("sqlite", wssqlite.FileURI(filepath.Join(cacheRoot, sessionDBName)))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rawDB.Exec(`INSERT INTO session_meta (key, value) VALUES ('import_cursor', 'legacy-0500'), ('import_complete', '0')`); err != nil {
			t.Fatal(err)
		}
		if err := rawDB.Close(); err != nil {
			t.Fatal(err)
		}
		// One key before the cursor (no replay) and one after it (imported).
		identity := []byte(mustMarshalJSON(t, sessionKeyRecord{SchemaVersion: 2, Root: root, Scope: string(roleLead)}))
		writeSplitFixtureFile(t, d, "legacy-0000", "key.json", identity, at)
		writeSplitFixtureFile(t, d, "legacy-1000", "key.json", identity, at)

		db := openTestSessionDB(t, d, false)
		if cols := sessionDBTableColumns(t, db.db, "sessions"); len(cols) != 16 || cols[14] != "board_sidecar" || cols[15] != "prepare_state" {
			t.Fatalf("upgraded columns = %v", cols)
		}
		if got := sessionDBMetaValue(t, db.db, sessionMetaImportCursor); got != "legacy-0500" {
			t.Fatalf("import_cursor = %q, want preserved legacy-0500", got)
		}
		if got := sessionDBMetaValue(t, db.db, sessionMetaImportComplete); got != "0" {
			t.Fatalf("import_complete = %q, want preserved 0", got)
		}
		if db.complete.Load() {
			t.Fatal("partial upgrade opened complete=true")
		}
		row := readSessionDBRow(t, db.db, existing)
		if row.root != root || row.scope != string(roleLead) || row.lastTouchedAt != at.UnixNano() {
			t.Fatalf("existing row changed across upgrade: %+v", row)
		}
		_, marker, null := sidecarSQLState(t, newSessionStoreWithRecords(t, db, d), existing)
		if !null || len(marker) != 0 {
			t.Fatalf("upgraded existing marker = %s null=%v", marker, null)
		}
		if err := db.importSessions(context.Background()); err != nil {
			t.Fatalf("import after upgrade: %v", err)
		}
		if !db.complete.Load() || sessionDBMetaValue(t, db.db, sessionMetaImportComplete) != "1" || sessionDBMetaValue(t, db.db, sessionMetaImportCursor) != "" {
			t.Fatal("import did not complete cleanly after upgrade")
		}
		if sessionGCCount(t, db, "legacy-0000") != 0 {
			t.Fatal("key at/before preserved cursor replayed")
		}
		if sessionGCCount(t, db, "legacy-1000") != 1 {
			t.Fatal("key after preserved cursor was not imported")
		}
		if err := db.close(); err != nil {
			t.Fatal(err)
		}
		// Repeated open is idempotent and keeps rows/import state.
		for i := 0; i < 2; i++ {
			reopened := openTestSessionDB(t, d, true)
			if cols := sessionDBTableColumns(t, reopened.db, "sessions"); len(cols) != 16 || cols[14] != "board_sidecar" || cols[15] != "prepare_state" {
				t.Fatalf("reopen %d columns = %v", i, cols)
			}
			if sessionGCCount(t, reopened, existing) != 1 || sessionGCCount(t, reopened, "legacy-1000") != 1 {
				t.Fatal("repeated open lost rows")
			}
			if !reopened.complete.Load() {
				t.Fatal("repeated open lost completion")
			}
			if err := reopened.close(); err != nil {
				t.Fatal(err)
			}
		}
	})

	t.Run("completed_upgrade_no_post_completion_io", func(t *testing.T) {
		cacheRoot, d := lineageCacheHome(t)
		root := t.TempDir()
		at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
		existing := "upgrade-done-00"
		seedOldV1(t, d, existing, root, at)
		rawDB, err := sql.Open("sqlite", wssqlite.FileURI(filepath.Join(cacheRoot, sessionDBName)))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := rawDB.Exec(`INSERT INTO session_meta (key, value) VALUES ('import_cursor', ''), ('import_complete', '1')`); err != nil {
			t.Fatal(err)
		}
		if err := rawDB.Close(); err != nil {
			t.Fatal(err)
		}
		writeSingleLegacyFixtureFile(t, d, "late-upgrade-00", []byte(mustMarshalJSON(t, sessionKeyRecord{SchemaVersion: 1, Root: root, Scope: string(roleLead)})), at)
		beforeIO := wsstate.FileIOCounters()
		for i := 0; i < 2; i++ {
			db := openTestSessionDB(t, d, i == 1)
			if !db.complete.Load() {
				t.Fatal("completed pre-column DB opened incomplete")
			}
			if cols := sessionDBTableColumns(t, db.db, "sessions"); len(cols) != 16 || cols[14] != "board_sidecar" || cols[15] != "prepare_state" {
				t.Fatalf("completed upgrade columns = %v", cols)
			}
			store := newSessionStoreWithRecords(t, db, d)
			if owner, marked := store.boardSidecarBoardKey(existing); marked || owner != "" {
				t.Fatalf("existing completed marker = (%q, %v)", owner, marked)
			}
			if owner, marked := store.boardSidecarBoardKey("late-upgrade-00"); marked || owner != "" {
				t.Fatalf("late completed marker = (%q, %v)", owner, marked)
			}
			if err := db.ensureKey("late-upgrade-00"); err != nil {
				t.Fatal(err)
			}
			if err := db.importSessions(context.Background()); err != nil {
				t.Fatal(err)
			}
			if sessionGCCount(t, db, "late-upgrade-00") != 0 {
				t.Fatal("completed DB imported late legacy key")
			}
			if err := db.close(); err != nil {
				t.Fatal(err)
			}
		}
		for _, op := range []string{"read_dir", "read_file"} {
			if delta := recordIODelta(beforeIO, op); delta != 0 {
				t.Fatalf("completed upgrade/reopen %s delta = %d, want 0", op, delta)
			}
		}
	})

	t.Run("invalid_existing_marker_survives_reopen", func(t *testing.T) {
		_, store, _, _, board, child, _ := newSidecarFixture(t)
		// A malformed marker on an already-upgraded DB remains intact across open/close.
		sessionTestExec(t, store, child, `UPDATE sessions SET board_sidecar = ? WHERE key = ?`, []byte(`{bad`), child)
		records := store.records
		if err := records.Close(); err != nil {
			t.Fatal(err)
		}
		reopenedRecords := boundLineageRecords(t, os.Getenv("WS_CACHE_HOME"))
		reopened := newSessionStore()
		reopened.records = reopenedRecords
		if owner, marked := reopened.boardSidecarBoardKey(child); !marked || owner != "" {
			t.Fatalf("reopened malformed marker = (%q, %v)", owner, marked)
		}
		if _, result := reopened.boardSidecarProof(board, child); result != boardSidecarProofInvalid {
			t.Fatalf("reopened malformed proof = %v", result)
		}
	})
}

// newSessionStoreWithRecords wraps an already-open sessionDB in a throwaway
// registry so unbound test helpers can read through it without reopening.
func newSessionStoreWithRecords(t *testing.T, db *sessionDB, d sessionDirs) *sessionStore {
	t.Helper()
	r := NewSessionRecordCaches()
	r.sessionBound = true
	r.boundRoot = d.cacheRoot()
	r.sessionDB = db
	r.sessionDB.sidecarCache = &r.sidecar
	r.sessionDB.clearSidecarOnClose = true
	s := newSessionStore()
	s.records = r
	return s
}
