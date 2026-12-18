package mcp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// boundMigrationFixture wires SessionMigrationStores and the runner's key store
// to one daemon-shaped bound exclusive sessions.db handle. Every migration test
// using it exercises the SQLite-backed production path rather than legacy files.
type boundMigrationFixture struct {
	stores    *SessionMigrationStores
	keys      *AgentKeyStore
	boards    *WhiteboardStores
	records   *SessionRecordCaches
	dashDir   string
	cacheRoot string
	dirs      sessionDirs
}

func newBoundMigrationFixture(t *testing.T) *boundMigrationFixture {
	t.Helper()
	cacheRoot, d := lineageCacheHome(t)
	records := boundLineageRecords(t, cacheRoot)
	dashDir := t.TempDir()
	boards := NewWhiteboardStores(dashDir, io.Discard)
	wstestutil.CloseBeforeTempDir(t, boards.Close)
	stores := NewSessionMigrationStores(SessionMigrationStoresOptions{
		DashboardDir:   dashDir,
		Boards:         boards,
		CacheHome:      cacheRoot,
		SessionRecords: records,
	})
	keys := NewAgentKeyStore(boards)
	keys.store.records = records
	keys.store.cacheHome = cacheRoot
	return &boundMigrationFixture{
		stores:    stores,
		keys:      keys,
		boards:    boards,
		records:   records,
		dashDir:   dashDir,
		cacheRoot: cacheRoot,
		dirs:      d,
	}
}

type migrationSessionSQLRow struct {
	Parent        string
	Scope         string
	Root          string
	Identity      []byte
	CompanionRole string
	Agenda        sql.NullString
	Todos         sql.NullString
	Whiteboard    sql.NullString
}

func loadMigrationSessionSQL(s *sessionStore, key string) (migrationSessionSQLRow, bool, error) {
	d, err := s.dirs()
	if err != nil {
		return migrationSessionSQLRow{}, false, err
	}
	var row migrationSessionSQLRow
	found := false
	if err := s.withSessionDB(d, func(db *sessionDB) error {
		db.mu.Lock()
		defer db.mu.Unlock()
		err := db.db.QueryRowContext(context.Background(),
			`SELECT parent, scope, root, identity, agenda, todos, whiteboard FROM sessions WHERE key = ?`, key,
		).Scan(&row.Parent, &row.Scope, &row.Root, &row.Identity, &row.Agenda, &row.Todos, &row.Whiteboard)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		var id sessionKeyRecord
		if err := json.Unmarshal(row.Identity, &id); err != nil {
			return err
		}
		row.CompanionRole = id.CompanionRole
		return nil
	}); err != nil {
		return migrationSessionSQLRow{}, false, err
	}
	return row, found, nil
}

func readMigrationSessionSQL(t *testing.T, s *sessionStore, key string) (migrationSessionSQLRow, bool) {
	t.Helper()
	row, found, err := loadMigrationSessionSQL(s, key)
	if err != nil {
		t.Fatalf("read sessions row %q: %v", key, err)
	}
	return row, found
}

func (r migrationSessionSQLRow) agendaNonEmpty() bool {
	if !r.Agenda.Valid {
		return false
	}
	var agenda map[string]json.RawMessage
	if err := json.Unmarshal([]byte(r.Agenda.String), &agenda); err != nil {
		return strings.TrimSpace(r.Agenda.String) != ""
	}
	return len(agenda) > 0
}

func (r migrationSessionSQLRow) agenda(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	if !r.Agenda.Valid || strings.TrimSpace(r.Agenda.String) == "" {
		return nil
	}
	var agenda map[string]json.RawMessage
	if err := json.Unmarshal([]byte(r.Agenda.String), &agenda); err != nil {
		t.Fatalf("decode agenda %q: %v", r.Agenda.String, err)
	}
	return agenda
}

func (r migrationSessionSQLRow) todos(t *testing.T) []todoItem {
	t.Helper()
	if !r.Todos.Valid || strings.TrimSpace(r.Todos.String) == "" {
		return nil
	}
	var todos []todoItem
	if err := json.Unmarshal([]byte(r.Todos.String), &todos); err != nil {
		t.Fatalf("decode todos %q: %v", r.Todos.String, err)
	}
	return todos
}

func setMigrationTodos(t *testing.T, s *sessionStore, key string, todos ...todoItem) {
	t.Helper()
	if err := s.mutateRecord(key, partTodos, func(rec *sessionRecord) error {
		rec.Todos = todos
		return nil
	}); err != nil {
		t.Fatalf("set todos %s: %v", key, err)
	}
}

func TestSessionMigrationAgendaSQLiteOnlyAndFirstRestore(t *testing.T) {
	f := newBoundMigrationFixture(t)
	ctx := context.Background()
	srcRoot := wstestutil.CanonicalTempDir(t)
	dstRoot := wstestutil.CanonicalTempDir(t)
	srcKey, err := f.stores.sessions.mint(srcRoot, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	dstKey, err := f.stores.sessions.mint(dstRoot, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.sessions.setAgenda(srcKey, "focus", json.RawMessage(`{"goal":"move safely","step":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := f.stores.sessions.setAgenda(srcKey, "notes", json.RawMessage(`["a","b"]`)); err != nil {
		t.Fatal(err)
	}
	setMigrationTodos(t, f.stores.sessions, srcKey, todoItem{Key: "src", Title: "Do not copy", Status: todoPending})
	setMigrationTodos(t, f.stores.sessions, dstKey, todoItem{Key: "own", Title: "Keep target todo", Status: todoPending})
	f.keys.PrimeCompactionSummaryState(srcKey)
	f.keys.PrimeCompactionSummaryState(dstKey)

	if err := f.stores.CopyAgenda(ctx, srcKey, dstKey); err != nil {
		t.Fatalf("CopyAgenda: %v", err)
	}

	srcRow, ok := readMigrationSessionSQL(t, f.stores.sessions, srcKey)
	if !ok {
		t.Fatal("source row missing")
	}
	dstRow, ok := readMigrationSessionSQL(t, f.stores.sessions, dstKey)
	if !ok {
		t.Fatal("destination row missing")
	}
	if dstRow.Root != dstRoot || dstRow.Scope != string(roleLead) || dstRow.Parent != "" || dstRow.CompanionRole != "" {
		t.Fatalf("destination identity changed: %+v", dstRow)
	}
	if got := dstRow.agenda(t); string(got["focus"]) != `{"goal":"move safely","step":1}` || string(got["notes"]) != `["a","b"]` {
		t.Fatalf("destination SQL agenda = %+v", got)
	}
	dstTodos := dstRow.todos(t)
	if len(dstTodos) != 1 || dstTodos[0].Key != "own" {
		t.Fatalf("destination todos changed: %+v", dstTodos)
	}
	if srcRow.Root != srcRoot {
		t.Fatalf("source identity changed: %+v", srcRow)
	}
	if got := srcRow.agenda(t); string(got["focus"]) != `{"goal":"move safely","step":1}` || string(got["notes"]) != `["a","b"]` {
		t.Fatalf("source SQL agenda changed: %+v", got)
	}
	if srcTodos := srcRow.todos(t); len(srcTodos) != 1 || srcTodos[0].Key != "src" {
		t.Fatalf("source todos changed: %+v", srcTodos)
	}

	// A fresh store sharing the daemon-bound handle reads the same SQL state.
	fresh := newSessionStore()
	fresh.cacheHome = f.cacheRoot
	fresh.records = f.records
	got, ok := fresh.readState(dstKey, partAgenda|partTodos)
	if !ok || string(got.Agenda["focus"]) != `{"goal":"move safely","step":1}` || len(got.Todos) != 1 || got.Todos[0].Key != "own" {
		t.Fatalf("fresh readState = (%+v, %v)", got, ok)
	}

	// The destination's first restore bundle and rendered session state expose
	// the SQLite-only agenda before any turn can run.
	restore := renderHostedRestoreBundle(dstKey, "compaction", got, nil, false)
	for _, want := range []string{`### agenda: focus`, `{"goal":"move safely","step":1}`, `### agenda: notes`, `["a","b"]`, "Keep target todo"} {
		if !strings.Contains(restore, want) {
			t.Fatalf("first restore missing %q:\n%s", want, restore)
		}
	}
	if strings.Contains(restore, "Do not copy") {
		t.Fatalf("first restore leaked source todos:\n%s", restore)
	}
	state := renderSessionState(got)
	if !strings.Contains(state, `### agenda: focus`) || !strings.Contains(state, "move safely") || !strings.Contains(state, "Keep target todo") {
		t.Fatalf("rendered session state missing agenda or target todo:\n%s", state)
	}

	summary := f.keys.CompactionSummaryState(dstKey)
	if !strings.Contains(summary, `"goal":"move safely"`) || !strings.Contains(summary, `["a","b"]`) || !strings.Contains(summary, "Keep target todo") || strings.Contains(summary, "Do not copy") {
		t.Fatalf("destination summary incoherent: %s", summary)
	}
}

func TestSessionMigrationAgendaEmptySourceKeepsTarget(t *testing.T) {
	f := newBoundMigrationFixture(t)
	ctx := context.Background()
	srcRoot := wstestutil.CanonicalTempDir(t)
	dstRoot := wstestutil.CanonicalTempDir(t)
	srcKey, err := f.stores.sessions.mint(srcRoot, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	missingKey, err := f.stores.sessions.mint(srcRoot, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	dstKey, err := f.stores.sessions.mint(dstRoot, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.sessions.setAgenda(dstKey, "keep", json.RawMessage(`{"target":"state"}`)); err != nil {
		t.Fatal(err)
	}
	setMigrationTodos(t, f.stores.sessions, dstKey, todoItem{Key: "own", Title: "Dst own todo", Status: todoPending})
	f.keys.PrimeCompactionSummaryState(dstKey)
	beforeSummary := f.keys.CompactionSummaryState(dstKey)

	for _, source := range []string{srcKey, missingKey} {
		if err := f.stores.CopyAgenda(ctx, source, dstKey); err != nil {
			t.Fatalf("CopyAgenda empty source %s: %v", source, err)
		}
		dstRow, ok := readMigrationSessionSQL(t, f.stores.sessions, dstKey)
		if !ok {
			t.Fatal("destination row missing")
		}
		if got := dstRow.agenda(t); string(got["keep"]) != `{"target":"state"}` || len(got) != 1 {
			t.Fatalf("empty source %s changed destination agenda: %+v", source, got)
		}
		if todos := dstRow.todos(t); len(todos) != 1 || todos[0].Key != "own" {
			t.Fatalf("empty source %s changed destination todos: %+v", source, todos)
		}
		if got := f.keys.CompactionSummaryState(dstKey); got != beforeSummary || !strings.Contains(got, `"target":"state"`) {
			t.Fatalf("empty source %s changed destination summary: got=%s want=%s", source, got, beforeSummary)
		}
	}
	if row, ok := readMigrationSessionSQL(t, f.stores.sessions, srcKey); !ok || row.Agenda.Valid {
		t.Fatalf("empty source row = (%+v, %v)", row, ok)
	}
}

func TestSessionMigrationAgendaCancellationAndGuards(t *testing.T) {
	f := newBoundMigrationFixture(t)
	ctx := context.Background()
	srcRoot := wstestutil.CanonicalTempDir(t)
	dstRoot := wstestutil.CanonicalTempDir(t)
	srcKey, err := f.stores.sessions.mint(srcRoot, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	dstKey, err := f.stores.sessions.mint(dstRoot, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.sessions.setAgenda(srcKey, "plan", json.RawMessage(`"source"`)); err != nil {
		t.Fatal(err)
	}
	if err := f.stores.sessions.setAgenda(dstKey, "keep", json.RawMessage(`"target"`)); err != nil {
		t.Fatal(err)
	}
	setMigrationTodos(t, f.stores.sessions, dstKey, todoItem{Key: "own", Title: "Dst own todo", Status: todoPending})
	f.keys.PrimeCompactionSummaryState(dstKey)

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := f.stores.CopyAgenda(canceled, srcKey, dstKey); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled CopyAgenda = %v, want context.Canceled", err)
	}
	dstRow, ok := readMigrationSessionSQL(t, f.stores.sessions, dstKey)
	if !ok {
		t.Fatal("destination row missing")
	}
	if got := dstRow.agenda(t); string(got["keep"]) != `"target"` || len(got) != 1 {
		t.Fatalf("canceled CopyAgenda changed destination agenda: %+v", got)
	}
	// Source was never primed; priming now must still read the original row.
	f.keys.PrimeCompactionSummaryState(srcKey)
	if src := f.keys.CompactionSummaryState(srcKey); !strings.Contains(src, `"source"`) {
		t.Fatalf("source summary = %s", src)
	}
	if got := f.keys.CompactionSummaryState(dstKey); !strings.Contains(got, `"target"`) || strings.Contains(got, `"source"`) {
		t.Fatalf("destination summary after canceled copy = %s", got)
	}

	for _, tc := range []struct {
		name     string
		src, dst string
	}{
		{"same key", srcKey, srcKey},
		{"invalid source", "../escape", dstKey},
		{"invalid destination", srcKey, "../escape"},
	} {
		if err := f.stores.CopyAgenda(ctx, tc.src, tc.dst); err == nil {
			t.Fatalf("CopyAgenda %s succeeded", tc.name)
		}
	}
	if err := f.stores.DiscardDestination(canceled, wsagent.MigrationSessionRef{ReplyID: wsmailbox.ReplyID(dstKey), WSKey: dstKey, Root: dstRoot}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled DiscardDestination = %v, want context.Canceled", err)
	}
	dstRow, ok = readMigrationSessionSQL(t, f.stores.sessions, dstKey)
	if !ok || string(dstRow.agenda(t)["keep"]) != `"target"` {
		t.Fatalf("canceled DiscardDestination changed destination: %+v ok=%v", dstRow, ok)
	}
}

// TestSessionMigrationMoveCleanupPreservesSourceAndTargetState drives a Move
// rollback through the real runner and bound SQLite stores. CopyAgenda stages
// the source agenda into the destination; a later store failure must clean only
// the destination agenda while preserving both source state and destination
// todos and keeping primed compaction summaries coherent.
func TestSessionMigrationMoveCleanupPreservesSourceAndTargetState(t *testing.T) {
	setupMailboxTestEnv(t)
	f := newBoundMigrationFixture(t)
	mail := NewLeadMailbox(f.dashDir)
	t.Cleanup(mail.server.Close)
	f.stores.mailbox = mail
	ctx := context.Background()
	root, target := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
	initGit(t, root)
	initGit(t, target)
	meta := moveTestMeta(t, f.dashDir, wsmeta.Options{})
	reg := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
	reg.Backend = &lifecycleBackend{}
	keys := f.keys

	var (
		dstKeySeen string
		dstTodoKey = "dst-own"
		failure    = errors.New("stop move after agenda copy")
	)
	wrapped := &moveCleanupStores{
		SessionMigrationStores: f.stores,
		keys:                   keys,
		onCopyAgenda: func(srcKey, dstKey string) {
			dstKeySeen = dstKey
			setMigrationTodos(t, f.stores.sessions, dstKey, todoItem{Key: dstTodoKey, Title: "Dst own todo", Status: todoPending})
			keys.PrimeCompactionSummaryState(dstKey)
		},
		copyWhiteboardErr: failure,
	}
	snap, err := meta.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r := wsagent.NewRunner(wsagent.Options{
		Dir: f.dashDir, Keys: keys, LeadKeys: keys, Holders: lifecycleHolders{},
		SessionMigration: wrapped,
		Backends:         map[string]wsagent.BackendRegistration{wsagent.BackendClaude: reg},
	})
	r.SetMeta(meta, snap)
	r.Start(nil)
	t.Cleanup(r.Close)

	src, err := r.CreateLead(wsagent.BackendClaude, root, wsagent.LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	source, ok := keys.LeadSession(root, src.ID)
	if !ok {
		t.Fatal("missing source key")
	}
	if err := f.stores.sessions.setAgenda(source.Key, "plan", json.RawMessage(`"move agenda"`)); err != nil {
		t.Fatal(err)
	}
	setMigrationTodos(t, f.stores.sessions, source.Key, todoItem{Key: "src", Title: "Src todo", Status: todoPending})
	keys.PrimeCompactionSummaryState(source.Key)
	// Seed source board and attachment so rollback cleanup proves it never
	// touches the source stores.
	boardDir := f.boards.boardDirForReplyID(src.ID)
	if err := f.boards.useDirectoryQuiet(boardDir, root, source.Key, nil, false, func(slot *whiteboardSlot) error {
		b, err := wswhiteboard.CreateBoardDB(boardDir, &wswhiteboard.State{
			Seq: 1, EntrySeq: 1,
			Topics: []wswhiteboard.TopicDoc{{Name: "keep", Entries: []wswhiteboard.Entry{{ID: "e1", Kind: wswhiteboard.EntryAgent, Text: "src stays", At: "2026-12-14T12:00:00Z"}}}},
		}, f.boards.options)
		if err != nil {
			return err
		}
		slot.board = b
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	attDir := f.stores.attachmentsDir(src.ID)
	if err := os.MkdirAll(attDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attDir, "0123456789abcdef-1.png"), []byte("img"), 0o644); err != nil {
		t.Fatal(err)
	}

	result, err := r.ExecuteSessionMigration(ctx, wsdashboard.SessionMigrationRequest{
		Mode: wsdashboard.MigrationMove, SourceReplyID: src.ID, TargetRoot: target,
	})
	if !errors.Is(err, failure) || result.ReplyID != "" || result.SourceRetired {
		t.Fatalf("move result=%+v err=%v, want rollback after %v", result, err, failure)
	}
	if dstKeySeen == "" || dstKeySeen == source.Key {
		t.Fatalf("destination key not observed: %q", dstKeySeen)
	}

	srcRow, ok := readMigrationSessionSQL(t, f.stores.sessions, source.Key)
	if !ok {
		t.Fatal("source row missing after rollback")
	}
	if got := srcRow.agenda(t); string(got["plan"]) != `"move agenda"` {
		t.Fatalf("source agenda changed: %+v", got)
	}
	if todos := srcRow.todos(t); len(todos) != 1 || todos[0].Key != "src" {
		t.Fatalf("source todos changed: %+v", todos)
	}
	if summary := keys.CompactionSummaryState(source.Key); !strings.Contains(summary, `"move agenda"`) || !strings.Contains(summary, "Src todo") {
		t.Fatalf("source summary changed: %s", summary)
	}
	if !f.boards.holdsDir(boardDir) {
		t.Fatal("source board slot was evicted")
	}
	if err := f.boards.useDirectoryQuiet(boardDir, root, source.Key, nil, false, func(slot *whiteboardSlot) error {
		if slot.board == nil || len(slot.board.State().Topics) != 1 {
			t.Fatalf("source board damaged: %+v", slot.board)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(attDir, "0123456789abcdef-1.png")); err != nil || string(raw) != "img" {
		t.Fatalf("source attachment damaged: %q %v", raw, err)
	}

	dstRow, ok := readMigrationSessionSQL(t, f.stores.sessions, dstKeySeen)
	if !ok {
		t.Fatal("destination row missing after rollback")
	}
	if dstRow.Agenda.Valid || len(dstRow.agenda(t)) != 0 {
		t.Fatalf("destination agenda not cleared: %+v", dstRow.agenda(t))
	}
	if todos := dstRow.todos(t); len(todos) != 1 || todos[0].Key != dstTodoKey {
		t.Fatalf("destination todos not preserved: %+v", todos)
	}
	if summary := keys.CompactionSummaryState(dstKeySeen); !strings.Contains(summary, dstTodoKey) || strings.Contains(summary, "move agenda") {
		t.Fatalf("destination summary after cleanup = %s", summary)
	}
	dstID := wsmailbox.ReplyID(dstKeySeen)
	if _, err := os.Stat(f.stores.attachmentsDir(dstID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("destination attachments still present: %v", err)
	}
	if _, err := os.Stat(f.boards.boardDirForReplyID(dstID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("destination board still present: %v", err)
	}
	// The source actor remains live and the destination is gone.
	if _, err := r.Get(src.ID); err != nil {
		t.Fatalf("source unavailable after rollback: %v", err)
	}
	if _, err := r.Get(dstID); err == nil {
		t.Fatal("rolled-back destination still resident")
	}
}

type moveCleanupStores struct {
	*SessionMigrationStores
	keys              *AgentKeyStore
	onCopyAgenda      func(srcKey, dstKey string)
	copyWhiteboardErr error
}

func (s *moveCleanupStores) CopyAgenda(ctx context.Context, srcKey, dstKey string) error {
	if err := s.SessionMigrationStores.CopyAgenda(ctx, srcKey, dstKey); err != nil {
		return err
	}
	if s.onCopyAgenda != nil {
		s.onCopyAgenda(srcKey, dstKey)
	}
	return nil
}

func (s *moveCleanupStores) CopyWhiteboard(ctx context.Context, src, dst wsagent.MigrationSessionRef) error {
	if s.copyWhiteboardErr != nil {
		return s.copyWhiteboardErr
	}
	return s.SessionMigrationStores.CopyWhiteboard(ctx, src, dst)
}
