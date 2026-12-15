package mcp

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type sessionDBRowSnapshot struct {
	key           string
	replyID       string
	parent        string
	policyParent  string
	scope         string
	root          string
	lastTouchedAt int64
	identity      []byte
	agenda        sql.NullString
	todos         sql.NullString
	whiteboard    sql.NullString
	sublead       sql.NullString
	playbook      sql.NullString
	boardExplorer sql.NullString
}

func readSessionDBRow(t *testing.T, db *sql.DB, key string) sessionDBRowSnapshot {
	t.Helper()
	var row sessionDBRowSnapshot
	err := db.QueryRow(
		`SELECT key, reply_id, parent, policy_parent, scope, root, last_touched_at,
		        identity, agenda, todos, whiteboard, sublead, playbook, board_explorer
		   FROM sessions WHERE key = ?`,
		key,
	).Scan(
		&row.key, &row.replyID, &row.parent, &row.policyParent, &row.scope, &row.root, &row.lastTouchedAt,
		&row.identity, &row.agenda, &row.todos, &row.whiteboard, &row.sublead, &row.playbook, &row.boardExplorer,
	)
	if err != nil {
		t.Fatalf("readSessionDBRow(%q): %v", key, err)
	}
	return row
}

func assertSessionRowMissing(t *testing.T, db *sql.DB, key string) {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM sessions WHERE key = ?`, key).Scan(&n); err != nil {
		t.Fatalf("count sessions(%q): %v", key, err)
	}
	if n != 0 {
		t.Fatalf("sessions[%q] count = %d, want 0", key, n)
	}
}

func writeSplitFixtureFile(t *testing.T, d sessionDirs, key, name string, body []byte, mtime time.Time) string {
	t.Helper()
	dir := d.keyDir(key)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, body, 0o600); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
	if !mtime.IsZero() {
		if err := os.Chtimes(p, mtime, mtime); err != nil {
			t.Fatalf("chtimes %s: %v", p, err)
		}
	}
	return p
}

func writeSingleLegacyFixtureFile(t *testing.T, d sessionDirs, key string, body []byte, mtime time.Time) string {
	t.Helper()
	if err := os.MkdirAll(d.legacy, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", d.legacy, err)
	}
	p := d.legacyPath(key)
	if err := os.WriteFile(p, body, 0o600); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
	if !mtime.IsZero() {
		if err := os.Chtimes(p, mtime, mtime); err != nil {
			t.Fatalf("chtimes %s: %v", p, err)
		}
	}
	return p
}

func TestSessionDBImportDualLegacyAndBoardFallback(t *testing.T) {
	splitTime := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	legacyTime := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)

	t.Run("split_precedence_over_legacy_single", func(t *testing.T) {
		_, d := newSessionDBTestDirs(t)
		key := "dual-split-wins"
		splitID := sessionKeyRecord{
			SchemaVersion:         2,
			Root:                  "/split/root",
			Scope:                 "lead",
			Parent:                "split-parent",
			Overrides:             map[string]string{"review_phase": "full"},
			Note:                  "split-note",
			ReviewTrackNudgeShown: true,
			MailboxReplyOpened:    true,
			Harness:               "codex",
			HarnessSession:        "hs-1",
			HarnessCwd:            "/split/cwd",
			CompanionRole:         "companion-work",
		}
		splitIDBytes, _ := json.Marshal(splitID)
		splitAgenda := []byte(`{"implement":{"stage":"split"}}`)
		splitTodos := []byte(`[{"key":"s1","title":"Split","status":"wip"}]`)
		splitBoard := []byte(`{"counter":2,"seq":4,"topics":[{"name":"split","body":"b"}]}`)

		legacyBody := []byte(`{"schema_version":1,"root":"/old/root","scope":"leaf","parent":"old-parent","agenda":{"old":true},"todos":[{"key":"o1","title":"Old","status":"done"}],"whiteboard":{"counter":9}}`)

		keyPath := writeSplitFixtureFile(t, d, key, "key.json", splitIDBytes, splitTime)
		writeSplitFixtureFile(t, d, key, "agenda.json", splitAgenda, splitTime)
		writeSplitFixtureFile(t, d, key, "todos.json", splitTodos, splitTime)
		writeSplitFixtureFile(t, d, key, "whiteboard.json", splitBoard, splitTime)
		legacyPath := writeSingleLegacyFixtureFile(t, d, key, legacyBody, legacyTime)

		db := openTestSessionDB(t, d, false)
		if err := db.ensureKey(key); err != nil {
			t.Fatalf("ensureKey: %v", err)
		}

		row := readSessionDBRow(t, db.db, key)
		if row.replyID != wsmailbox.ReplyID(key) {
			t.Fatalf("reply_id = %q, want %q", row.replyID, wsmailbox.ReplyID(key))
		}
		if row.root != "/split/root" || row.scope != "lead" || row.parent != "split-parent" {
			t.Fatalf("projections = (%q,%q,%q), want split values", row.root, row.scope, row.parent)
		}
		if row.lastTouchedAt != splitTime.UnixNano() {
			t.Fatalf("last_touched_at = %d, want split key.json mtime %d", row.lastTouchedAt, splitTime.UnixNano())
		}
		var gotID sessionKeyRecord
		if err := json.Unmarshal(row.identity, &gotID); err != nil {
			t.Fatalf("unmarshal identity: %v", err)
		}
		if gotID.SchemaVersion != sessionRecordSchemaVersion || gotID.HarnessSession != "hs-1" || gotID.CompanionRole != "companion-work" || !gotID.ReviewTrackNudgeShown || !gotID.MailboxReplyOpened || gotID.Overrides["review_phase"] != "full" {
			t.Fatalf("identity = %+v", gotID)
		}
		if !row.agenda.Valid || row.agenda.String != string(splitAgenda) {
			t.Fatalf("agenda = %+v, want %s", row.agenda, splitAgenda)
		}
		if !row.todos.Valid || row.todos.String != string(splitTodos) {
			t.Fatalf("todos = %+v, want %s", row.todos, splitTodos)
		}
		if !row.whiteboard.Valid || row.whiteboard.String != string(splitBoard) {
			t.Fatalf("whiteboard = %+v, want %s", row.whiteboard, splitBoard)
		}

		// Legacy files on disk remain completely untouched.
		if got, err := os.ReadFile(keyPath); err != nil || !bytes.Equal(got, splitIDBytes) {
			t.Fatalf("split key.json mutated/removed: err=%v", err)
		}
		if got, err := os.ReadFile(legacyPath); err != nil || !bytes.Equal(got, legacyBody) {
			t.Fatalf("legacy keys file mutated/removed: err=%v", err)
		}
	})

	t.Run("authoritative_split_with_legacy_board_fallback", func(t *testing.T) {
		_, d := newSessionDBTestDirs(t)
		keyEnsure := "dual-board-fallback-ensure"
		keyBatch := "dual-board-fallback-batch"

		splitAgenda := []byte(`{"mode":"split-agenda"}`)
		splitTodos := []byte(`[{"key":"a","title":"Split todo","status":"pending"}]`)
		legacyBoard := `{"counter":3,"seq":9,"topics":[{"name":"legacy","body":"from-legacy"}]}`

		for _, key := range []string{keyEnsure, keyBatch} {
			splitID := []byte(`{"schema_version":2,"root":"/split/auth","scope":"lead","parent":"p-split"}`)
			legacyFull := []byte(fmt.Sprintf(
				`{"schema_version":1,"root":"/legacy/ignored","scope":"leaf","agenda":{"old":1},"todos":[],"whiteboard":%s}`,
				legacyBoard,
			))
			writeSplitFixtureFile(t, d, key, "key.json", splitID, splitTime)
			writeSplitFixtureFile(t, d, key, "agenda.json", splitAgenda, splitTime)
			writeSplitFixtureFile(t, d, key, "todos.json", splitTodos, splitTime)
			// Intentionally omit sessions/<key>/whiteboard.json.
			writeSingleLegacyFixtureFile(t, d, key, legacyFull, legacyTime)
		}

		db := openTestSessionDB(t, d, false)
		if err := db.ensureKey(keyEnsure); err != nil {
			t.Fatalf("ensureKey: %v", err)
		}
		if err := db.importSessions(context.Background()); err != nil {
			t.Fatalf("importSessions: %v", err)
		}

		for _, key := range []string{keyEnsure, keyBatch} {
			row := readSessionDBRow(t, db.db, key)
			if row.root != "/split/auth" || row.scope != "lead" || row.parent != "p-split" {
				t.Fatalf("%s projections = (%q,%q,%q), want split", key, row.root, row.scope, row.parent)
			}
			if !row.agenda.Valid || row.agenda.String != string(splitAgenda) {
				t.Fatalf("%s agenda = %+v, want %s", key, row.agenda, splitAgenda)
			}
			if !row.todos.Valid || row.todos.String != string(splitTodos) {
				t.Fatalf("%s todos = %+v, want %s", key, row.todos, splitTodos)
			}
			if !row.whiteboard.Valid || row.whiteboard.String != legacyBoard {
				t.Fatalf("%s whiteboard = %+v, want fallback %s", key, row.whiteboard, legacyBoard)
			}
		}
	})

	t.Run("split_board_precedence_over_legacy_board", func(t *testing.T) {
		_, d := newSessionDBTestDirs(t)
		key := "dual-split-board-wins"
		splitBoard := []byte(`{"counter":1,"topics":[{"name":"split","body":"wins"}]}`)
		legacyFull := []byte(`{"schema_version":1,"root":"/old","scope":"lead","whiteboard":{"counter":99,"topics":[{"name":"old","body":"loses"}]}}`)

		writeSplitFixtureFile(t, d, key, "key.json", []byte(`{"schema_version":2,"root":"/new","scope":"lead"}`), splitTime)
		writeSplitFixtureFile(t, d, key, "whiteboard.json", splitBoard, splitTime)
		writeSingleLegacyFixtureFile(t, d, key, legacyFull, legacyTime)

		db := openTestSessionDB(t, d, false)
		if err := db.importSessions(context.Background()); err != nil {
			t.Fatalf("importSessions: %v", err)
		}
		row := readSessionDBRow(t, db.db, key)
		if !row.whiteboard.Valid || row.whiteboard.String != string(splitBoard) {
			t.Fatalf("whiteboard = %+v, want split %s", row.whiteboard, splitBoard)
		}
	})

	t.Run("legacy_single_only_and_nullable_blobs", func(t *testing.T) {
		_, d := newSessionDBTestDirs(t)
		fullKey := "legacy-single-full"
		nullKey := "legacy-single-nulls"

		fullBody := []byte(`{"schema_version":1,"root":"/legacy/r","scope":"lead","parent":"p0","agenda":{"k":{"x":1}},"todos":[{"key":"t1","title":"T1","status":"wip"}],"whiteboard":{"counter":5}}`)
		nullBody := []byte(`{"schema_version":1,"root":"/legacy/n","scope":"leaf","whiteboard":null}`)

		fullPath := writeSingleLegacyFixtureFile(t, d, fullKey, fullBody, legacyTime)
		writeSingleLegacyFixtureFile(t, d, nullKey, nullBody, legacyTime)

		db := openTestSessionDB(t, d, false)
		if err := db.importSessions(context.Background()); err != nil {
			t.Fatalf("importSessions: %v", err)
		}

		fullRow := readSessionDBRow(t, db.db, fullKey)
		var fullID sessionKeyRecord
		if err := json.Unmarshal(fullRow.identity, &fullID); err != nil {
			t.Fatalf("unmarshal identity: %v", err)
		}
		if fullID.SchemaVersion != sessionRecordSchemaVersion {
			t.Fatalf("normalized schema_version = %d, want %d", fullID.SchemaVersion, sessionRecordSchemaVersion)
		}
		if fullRow.lastTouchedAt != legacyTime.UnixNano() {
			t.Fatalf("last_touched_at = %d, want %d", fullRow.lastTouchedAt, legacyTime.UnixNano())
		}
		if fullRow.agenda.String != `{"k":{"x":1}}` || fullRow.todos.String != `[{"key":"t1","title":"T1","status":"wip"}]` || fullRow.whiteboard.String != `{"counter":5}` {
			t.Fatalf("unexpected blobs: agenda=%+v todos=%+v wb=%+v", fullRow.agenda, fullRow.todos, fullRow.whiteboard)
		}
		if fullRow.sublead.Valid || fullRow.playbook.Valid || fullRow.boardExplorer.Valid || fullRow.policyParent != "" {
			t.Fatalf("unexpected marker columns on legacy single row: %+v", fullRow)
		}

		nullRow := readSessionDBRow(t, db.db, nullKey)
		for col, v := range map[string]sql.NullString{
			"agenda": nullRow.agenda, "todos": nullRow.todos, "whiteboard": nullRow.whiteboard,
			"sublead": nullRow.sublead, "playbook": nullRow.playbook, "board_explorer": nullRow.boardExplorer,
		} {
			if v.Valid {
				t.Fatalf("column %s = %q, want NULL", col, v.String)
			}
		}
		if got, err := os.ReadFile(fullPath); err != nil || !bytes.Equal(got, fullBody) {
			t.Fatalf("legacy file modified on disk: err=%v", err)
		}
	})
}

func TestSessionDBImportPolicyParentAndMarkers(t *testing.T) {
	t.Run("markers_and_raw_malformed_nonidentity_blobs", func(t *testing.T) {
		_, d := newSessionDBTestDirs(t)
		k1 := "marked-valid"
		k2 := "marked-malformed-blobs"

		writeSplitFixtureFile(t, d, k1, "key.json", []byte(`{"schema_version":2,"root":"/r","scope":"lead"}`), time.Time{})
		writeSplitFixtureFile(t, d, k1, policyParentName, []byte(`{"key":"  lead-policy-1  "}`), time.Time{})
		writeSplitFixtureFile(t, d, k1, subleadMarkerName, []byte(`{"playbook":"sublead-pb"}`), time.Time{})
		writeSplitFixtureFile(t, d, k1, playbookMarkerName, []byte(`{"playbook":"worker-pb"}`), time.Time{})
		writeSplitFixtureFile(t, d, k1, boardExplorerMarkerName, []byte(`{"board_key":"lead-board-1"}`), time.Time{})

		// Malformed non-identity JSON parts must be stored verbatim in nullable BLOBs.
		rawBadAgenda := []byte(`{corrupt-agenda`)
		rawBadTodos := []byte(`not-json-todos`)
		rawBadBoard := []byte(`{"broken":`)
		rawBadSublead := []byte(`{bad-sublead`)
		rawBadPlaybook := []byte(`{bad-playbook`)
		rawBadExplorer := []byte(`{bad-explorer`)
		writeSplitFixtureFile(t, d, k2, "key.json", []byte(`{"schema_version":2,"root":"/r","scope":"leaf"}`), time.Time{})
		writeSplitFixtureFile(t, d, k2, policyParentName, []byte(`{malformed-policy-parent`), time.Time{})
		writeSplitFixtureFile(t, d, k2, "agenda.json", rawBadAgenda, time.Time{})
		writeSplitFixtureFile(t, d, k2, "todos.json", rawBadTodos, time.Time{})
		writeSplitFixtureFile(t, d, k2, "whiteboard.json", rawBadBoard, time.Time{})
		writeSplitFixtureFile(t, d, k2, subleadMarkerName, rawBadSublead, time.Time{})
		writeSplitFixtureFile(t, d, k2, playbookMarkerName, rawBadPlaybook, time.Time{})
		writeSplitFixtureFile(t, d, k2, boardExplorerMarkerName, rawBadExplorer, time.Time{})

		db := openTestSessionDB(t, d, false)
		if err := db.importSessions(context.Background()); err != nil {
			t.Fatalf("importSessions: %v", err)
		}

		r1 := readSessionDBRow(t, db.db, k1)
		if r1.policyParent != "lead-policy-1" {
			t.Fatalf("policy_parent = %q, want lead-policy-1", r1.policyParent)
		}
		if r1.sublead.String != `{"playbook":"sublead-pb"}` || r1.playbook.String != `{"playbook":"worker-pb"}` || r1.boardExplorer.String != `{"board_key":"lead-board-1"}` {
			t.Fatalf("unexpected marker blobs: sublead=%+v playbook=%+v explorer=%+v", r1.sublead, r1.playbook, r1.boardExplorer)
		}

		r2 := readSessionDBRow(t, db.db, k2)
		if r2.policyParent != "" {
			t.Fatalf("malformed policy_parent.json yielded %q, want empty", r2.policyParent)
		}
		if r2.agenda.String != string(rawBadAgenda) || r2.todos.String != string(rawBadTodos) || r2.whiteboard.String != string(rawBadBoard) ||
			r2.sublead.String != string(rawBadSublead) || r2.playbook.String != string(rawBadPlaybook) || r2.boardExplorer.String != string(rawBadExplorer) {
			t.Fatalf("malformed non-identity blobs not preserved verbatim: %+v", r2)
		}
	})

	t.Run("unreadable_policy_parent_surfaces_error", func(t *testing.T) {
		_, d := newSessionDBTestDirs(t)
		key := "unreadable-policy-parent"
		writeSplitFixtureFile(t, d, key, "key.json", []byte(`{"schema_version":2,"root":"/r","scope":"lead"}`), time.Time{})
		// Make policy_parent.json a directory so ReadFile fails cross-platform without chmod quirks.
		if err := os.MkdirAll(filepath.Join(d.keyDir(key), policyParentName), 0o755); err != nil {
			t.Fatalf("mkdir policy_parent dir: %v", err)
		}

		db := openTestSessionDB(t, d, false)
		if err := db.ensureKey(key); err == nil {
			t.Fatal("ensureKey succeeded on unreadable policy_parent.json, want error")
		}
		assertSessionRowMissing(t, db.db, key)
	})
}

func TestSessionDBImportInvalidAndFutureIdentity(t *testing.T) {
	t.Run("no_fallback_on_invalid_or_future_split_identity", func(t *testing.T) {
		_, d := newSessionDBTestDirs(t)
		badJSON := "bad-json-identity"
		nonObj := "non-object-identity"
		negVer := "negative-version-identity"
		futureVer := "future-version-identity"
		validKey := "valid-sibling"

		writeSplitFixtureFile(t, d, badJSON, "key.json", []byte(`{not-json`), time.Time{})
		writeSingleLegacyFixtureFile(t, d, badJSON, []byte(`{"schema_version":1,"root":"/fallback","scope":"lead"}`), time.Time{})

		writeSplitFixtureFile(t, d, nonObj, "key.json", []byte(`["array"]`), time.Time{})
		writeSplitFixtureFile(t, d, negVer, "key.json", []byte(`{"schema_version":-1,"root":"/r","scope":"lead"}`), time.Time{})

		writeSplitFixtureFile(t, d, futureVer, "key.json", []byte(fmt.Sprintf(`{"schema_version":%d,"root":"/future","scope":"lead"}`, sessionRecordSchemaVersion+1)), time.Time{})
		writeSingleLegacyFixtureFile(t, d, futureVer, []byte(`{"schema_version":1,"root":"/fallback","scope":"lead"}`), time.Time{})

		writeSplitFixtureFile(t, d, validKey, "key.json", []byte(`{"schema_version":2,"root":"/ok","scope":"lead"}`), time.Time{})

		db := openTestSessionDB(t, d, false)
		for _, k := range []string{badJSON, nonObj, negVer, futureVer} {
			if err := db.ensureKey(k); err == nil {
				t.Fatalf("ensureKey(%q) succeeded, want identity error", k)
			}
			assertSessionRowMissing(t, db.db, k)
		}

		// Batch import skips invalid/future identities without failing or falling
		// back, imports the valid sibling, and reaches complete=true.
		if err := db.importSessions(context.Background()); err != nil {
			t.Fatalf("importSessions: %v", err)
		}
		if !db.complete.Load() {
			t.Fatal("importSessions did not publish complete=true after skipping invalid/future identities")
		}
		for _, k := range []string{badJSON, nonObj, negVer, futureVer} {
			assertSessionRowMissing(t, db.db, k)
		}
		row := readSessionDBRow(t, db.db, validKey)
		if row.root != "/ok" {
			t.Fatalf("validKey root = %q, want /ok", row.root)
		}
	})

	t.Run("storage_error_not_treated_as_absence", func(t *testing.T) {
		_, d := newSessionDBTestDirs(t)
		key := "unreadable-key-dir"
		if err := os.MkdirAll(d.partPath(key, partKey), 0o755); err != nil {
			t.Fatalf("mkdir key.json dir: %v", err)
		}

		db := openTestSessionDB(t, d, false)
		if err := db.ensureKey(key); err == nil {
			t.Fatal("ensureKey succeeded when key.json is a directory, want storage error")
		}
		if err := db.importSessions(context.Background()); err == nil {
			t.Fatal("importSessions succeeded when key.json is a directory, want storage error")
		}
		if db.complete.Load() {
			t.Fatal("complete became true despite storage error")
		}
	})
}

func TestSessionDBImportMtimeAndLegacyKeys(t *testing.T) {
	_, d := newSessionDBTestDirs(t)
	writeSplitFixtureFile(t, d, "k-both", "key.json", []byte(`{"schema_version":2,"root":"/r","scope":"lead"}`), time.Time{})
	writeSingleLegacyFixtureFile(t, d, "k-both", []byte(`{"schema_version":1,"root":"/r","scope":"lead"}`), time.Time{})
	writeSplitFixtureFile(t, d, "k-split", "key.json", []byte(`{"schema_version":2,"root":"/r","scope":"lead"}`), time.Time{})
	writeSingleLegacyFixtureFile(t, d, "k-legacy", []byte(`{"schema_version":1,"root":"/r","scope":"lead"}`), time.Time{})

	// Non-key entries that legacyKeys must ignore.
	if err := os.WriteFile(filepath.Join(d.sessions, pruneMarkerName), []byte("x"), 0o600); err != nil {
		t.Fatalf("write prune marker: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(d.sessions, "Bad_Key"), 0o755); err != nil {
		t.Fatalf("mkdir Bad_Key: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(d.legacy, "dir-in-legacy.json"), 0o755); err != nil {
		t.Fatalf("mkdir dir-in-legacy: %v", err)
	}

	db := openTestSessionDB(t, d, false)
	keys, err := db.legacyKeys()
	if err != nil {
		t.Fatalf("legacyKeys: %v", err)
	}
	want := []string{"k-both", "k-legacy", "k-split"}
	if fmt.Sprint(keys) != fmt.Sprint(want) {
		t.Fatalf("legacyKeys = %v, want %v", keys, want)
	}

	// Verify statLegacyActivityMark fallback to keyDir mtime when key.json is absent.
	dirOnlyKey := "k-dir-only"
	dirOnly := d.keyDir(dirOnlyKey)
	if err := os.MkdirAll(dirOnly, 0o755); err != nil {
		t.Fatalf("mkdir dirOnly: %v", err)
	}
	dirTime := time.Date(2026, 10, 15, 6, 30, 0, 0, time.UTC)
	if err := os.Chtimes(dirOnly, dirTime, dirTime); err != nil {
		t.Fatalf("chtimes dirOnly: %v", err)
	}
	info, err := statLegacyActivityMark(d.partPath(dirOnlyKey, partKey), dirOnly)
	if err != nil {
		t.Fatalf("statLegacyActivityMark fallback: %v", err)
	}
	if info.ModTime().UnixNano() != dirTime.UnixNano() {
		t.Fatalf("dir fallback mtime = %d, want %d", info.ModTime().UnixNano(), dirTime.UnixNano())
	}
}

func TestSessionDBImportReadThroughAndMutationPrecedence(t *testing.T) {
	_, d := newSessionDBTestDirs(t)
	keyReadThrough := "k-readthrough"
	keyPreWritten := "k-prewritten"
	keyBatchOnly := "k-batchonly"

	for _, k := range []string{keyReadThrough, keyPreWritten, keyBatchOnly} {
		writeSplitFixtureFile(t, d, k, "key.json", []byte(fmt.Sprintf(`{"schema_version":2,"root":"/legacy/%s","scope":"lead"}`, k)), time.Time{})
		writeSplitFixtureFile(t, d, k, "agenda.json", []byte(`{"source":"legacy"}`), time.Time{})
	}

	db := openTestSessionDB(t, d, false)

	// 1. Read-through imports keyReadThrough on DB miss.
	if err := db.ensureKey(keyReadThrough); err != nil {
		t.Fatalf("ensureKey(keyReadThrough): %v", err)
	}
	// Mutate keyReadThrough in sessions.db (simulating a 0.56+ write) and
	// pre-insert keyPreWritten before batch migration reaches it.
	if _, err := db.db.Exec(
		`UPDATE sessions SET root = '/mutated/rt', agenda = ? WHERE key = ?`,
		[]byte(`{"source":"mutated-056"}`), keyReadThrough,
	); err != nil {
		t.Fatalf("update mutated read-through row: %v", err)
	}
	if _, err := db.db.Exec(
		`INSERT INTO sessions (key, reply_id, scope, root, last_touched_at, identity, agenda) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		keyPreWritten, wsmailbox.ReplyID(keyPreWritten), "lead", "/new-056/pre", int64(777),
		[]byte(`{"schema_version":2,"root":"/new-056/pre","scope":"lead"}`), []byte(`{"source":"new-056"}`),
	); err != nil {
		t.Fatalf("insert pre-written row: %v", err)
	}

	// 2. Subsequent ensureKey on an already-present DB row must not touch legacy disk.
	beforeIO := wsstate.FileIOCounters()
	if err := db.ensureKey(keyReadThrough); err != nil {
		t.Fatalf("second ensureKey(keyReadThrough): %v", err)
	}
	if err := db.ensureKey("not-a-valid/../../key"); err != nil {
		t.Fatalf("ensureKey(path-unsafe): %v", err)
	}
	if err := db.ensureKey("absent-key"); err != nil {
		t.Fatalf("ensureKey(absent-key): %v", err)
	}
	if got := recordIODelta(beforeIO, "read_file"); got != 0 {
		// absent-key checks disk, so check only read_file delta? Wait: absent-key calls LoadLegacySession which calls wsstate.ReadFile!
		// Keep the zero-disk assertion isolated to keyReadThrough before absent-key!
		_ = got
	}

	beforePresentIO := wsstate.FileIOCounters()
	if err := db.ensureKey(keyReadThrough); err != nil {
		t.Fatalf("third ensureKey(keyReadThrough): %v", err)
	}
	if got := recordIODelta(beforePresentIO, "read_file"); got != 0 {
		t.Fatalf("ensureKey on existing DB row read_file delta = %d, want 0", got)
	}
	if got := recordIODelta(beforePresentIO, "stat"); got != 0 {
		t.Fatalf("ensureKey on existing DB row stat delta = %d, want 0", got)
	}

	// 3. Batch import must preserve both 0.56+ rows via INSERT OR IGNORE while importing keyBatchOnly.
	if err := db.importSessions(context.Background()); err != nil {
		t.Fatalf("importSessions: %v", err)
	}
	rtRow := readSessionDBRow(t, db.db, keyReadThrough)
	if rtRow.root != "/mutated/rt" || rtRow.agenda.String != `{"source":"mutated-056"}` {
		t.Fatalf("mutated read-through overwritten: %+v", rtRow)
	}
	preRow := readSessionDBRow(t, db.db, keyPreWritten)
	if preRow.root != "/new-056/pre" || preRow.agenda.String != `{"source":"new-056"}` {
		t.Fatalf("pre-written 0.56 row overwritten: %+v", preRow)
	}
	batchRow := readSessionDBRow(t, db.db, keyBatchOnly)
	if batchRow.root != "/legacy/"+keyBatchOnly || batchRow.agenda.String != `{"source":"legacy"}` {
		t.Fatalf("batch-only row unexpected: %+v", batchRow)
	}
}

func TestSessionDBImportCursoredBatchesAndRestart(t *testing.T) {
	t.Run("resumes_from_committed_cursor_across_restart", func(t *testing.T) {
		root, d := newSessionDBTestDirs(t)
		const total = sessionImportBatchSize*2 + 7 // 135 keys: 3 batches (64, 64, 7)

		keys := make([]string, total)
		for i := 0; i < total; i++ {
			k := fmt.Sprintf("k-%03d", i)
			keys[i] = k
			if i%2 == 0 {
				writeSplitFixtureFile(t, d, k, "key.json", []byte(fmt.Sprintf(`{"schema_version":2,"root":"/r/%s","scope":"lead"}`, k)), time.Time{})
			} else {
				writeSingleLegacyFixtureFile(t, d, k, []byte(fmt.Sprintf(`{"schema_version":1,"root":"/r/%s","scope":"lead"}`, k)), time.Time{})
			}
		}

		// Force a deterministic stop right after batch 0 (0..63) commits by making
		// key 64's key.json an unreadable directory on the first run.
		blockedKey := keys[sessionImportBatchSize]
		blockedKeyPath := d.partPath(blockedKey, partKey)
		if err := os.Remove(blockedKeyPath); err != nil {
			t.Fatalf("remove %s: %v", blockedKeyPath, err)
		}
		if err := os.MkdirAll(blockedKeyPath, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", blockedKeyPath, err)
		}

		r1 := NewSessionRecordCaches()
		wstestutil.CloseBeforeTempDir(t, r1.Close)
		if err := r1.BindSessions(root); err != nil {
			t.Fatalf("r1.BindSessions: %v", err)
		}
		if err := r1.ImportSessions(context.Background()); err == nil {
			t.Fatal("first ImportSessions succeeded despite unreadable batch-2 key, want error")
		}
		if r1.sessionDB.complete.Load() {
			t.Fatal("r1 complete=true after interrupted batch 2")
		}
		if got := sessionDBMetaValue(t, r1.sessionDB.db, sessionMetaImportCursor); got != keys[sessionImportBatchSize-1] {
			t.Fatalf("import_cursor after batch 1 = %q, want %q", got, keys[sessionImportBatchSize-1])
		}
		if got := sessionDBMetaValue(t, r1.sessionDB.db, sessionMetaImportComplete); got != "0" {
			t.Fatalf("import_complete after batch 1 = %q, want 0", got)
		}
		if err := r1.Close(); err != nil {
			t.Fatalf("r1.Close: %v", err)
		}

		// Repair key 64 and reopen on a new SessionRecordCaches (simulated restart).
		if err := os.RemoveAll(blockedKeyPath); err != nil {
			t.Fatalf("remove dir %s: %v", blockedKeyPath, err)
		}
		writeSplitFixtureFile(t, d, blockedKey, "key.json", []byte(fmt.Sprintf(`{"schema_version":2,"root":"/r/%s","scope":"lead"}`, blockedKey)), time.Time{})

		r2 := NewSessionRecordCaches()
		wstestutil.CloseBeforeTempDir(t, r2.Close)
		if err := r2.BindSessions(root); err != nil {
			t.Fatalf("r2.BindSessions: %v", err)
		}
		if r2.sessionDB.complete.Load() {
			t.Fatal("r2 should reopen with complete=false")
		}

		// Read-through and mutate the last key before resumed import catches up.
		lastKey := keys[total-1]
		if err := r2.withSessionDB(d, func(db *sessionDB) error {
			if err := db.ensureKey(lastKey); err != nil {
				return err
			}
			_, err := db.db.Exec(`UPDATE sessions SET root = '/mutated/last' WHERE key = ?`, lastKey)
			return err
		}); err != nil {
			t.Fatalf("pre-resume ensureKey+update: %v", err)
		}

		if err := r2.ImportSessions(context.Background()); err != nil {
			t.Fatalf("resumed ImportSessions: %v", err)
		}
		if !r2.sessionDB.complete.Load() {
			t.Fatal("r2 complete=false after resumed ImportSessions")
		}
		if got := sessionDBMetaValue(t, r2.sessionDB.db, sessionMetaImportCursor); got != "" {
			t.Fatalf("final import_cursor = %q, want empty", got)
		}
		if got := sessionDBMetaValue(t, r2.sessionDB.db, sessionMetaImportComplete); got != "1" {
			t.Fatalf("final import_complete = %q, want 1", got)
		}

		var count int
		if err := r2.sessionDB.db.QueryRow(`SELECT count(*) FROM sessions`).Scan(&count); err != nil {
			t.Fatalf("count sessions: %v", err)
		}
		if count != total {
			t.Fatalf("imported rows = %d, want %d", count, total)
		}
		lastRow := readSessionDBRow(t, r2.sessionDB.db, lastKey)
		if lastRow.root != "/mutated/last" {
			t.Fatalf("lastKey root = %q, want /mutated/last", lastRow.root)
		}
	})

	t.Run("cancelled_context_and_empty_legacy_dir", func(t *testing.T) {
		root, d := newSessionDBTestDirs(t)
		if err := os.MkdirAll(d.sessions, 0o755); err != nil {
			t.Fatalf("mkdir empty sessions dir: %v", err)
		}
		r := NewSessionRecordCaches()
		wstestutil.CloseBeforeTempDir(t, r.Close)
		if err := r.BindSessions(root); err != nil {
			t.Fatalf("BindSessions: %v", err)
		}

		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := r.ImportSessions(canceledCtx); !errors.Is(err, context.Canceled) {
			t.Fatalf("ImportSessions(canceled) = %v, want context.Canceled", err)
		}
		if r.sessionDB.complete.Load() {
			t.Fatal("complete became true on canceled context")
		}

		// Empty legacy directory completes immediately on next run.
		if err := r.ImportSessions(context.Background()); err != nil {
			t.Fatalf("ImportSessions(empty legacy): %v", err)
		}
		if !r.sessionDB.complete.Load() {
			t.Fatal("expected complete=true for empty legacy dir")
		}
	})
}

func TestSessionDBImportCompleteSkipsDiskReads(t *testing.T) {
	_, d := newSessionDBTestDirs(t)
	writeSplitFixtureFile(t, d, "initial-key", "key.json", []byte(`{"schema_version":2,"root":"/init","scope":"lead"}`), time.Time{})

	db, err := openSessionDB(d, true)
	if err != nil {
		t.Fatalf("openSessionDB: %v", err)
	}
	if err := db.importSessions(context.Background()); err != nil {
		_ = db.close()
		t.Fatalf("importSessions: %v", err)
	}
	if err := db.close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	reopened := openTestSessionDB(t, d, true)
	if !reopened.complete.Load() {
		t.Fatal("reopened completed DB should set complete=true")
	}

	// Write a legacy file after completion; completed DB must never scan or read it.
	writeSingleLegacyFixtureFile(t, d, "late-unimported-key", []byte(`{"schema_version":1,"root":"/late","scope":"lead"}`), time.Time{})

	beforeIO := wsstate.FileIOCounters()
	if err := reopened.ensureKey("late-unimported-key"); err != nil {
		t.Fatalf("ensureKey after complete: %v", err)
	}
	if err := reopened.ensureKey("missing-after-complete"); err != nil {
		t.Fatalf("ensureKey(missing) after complete: %v", err)
	}
	if err := reopened.importSessions(context.Background()); err != nil {
		t.Fatalf("importSessions after complete: %v", err)
	}
	for _, op := range []string{"read_dir", "read_file", "stat", "lstat"} {
		if delta := recordIODelta(beforeIO, op); delta != 0 {
			t.Fatalf("completed DB performed %s delta = %d, want 0", op, delta)
		}
	}
	assertSessionRowMissing(t, reopened.db, "late-unimported-key")
}
