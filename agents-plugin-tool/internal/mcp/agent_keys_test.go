package mcp

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

func assertNoLegacySessionDirs(t *testing.T, s *sessionStore) {
	t.Helper()
	d, err := s.dirs()
	if err != nil {
		t.Fatalf("dirs: %v", err)
	}
	for _, dir := range []string{d.sessions, d.legacy} {
		if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("expected no legacy session directory %q (stat err=%v)", dir, err)
		}
	}
}

func TestAgentKeyStoreMintAndEnsure(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "cache")
	t.Setenv("WS_CACHE_HOME", cache)
	root := t.TempDir()
	keys := NewAgentKeyStore()
	key, err := keys.Mint(root)
	if err != nil {
		t.Fatalf("Mint: %v", err)
	}
	assertNoLegacySessionDirs(t, keys.store)
	if _, err := os.Stat(filepath.Join(cache, sessionDBName)); err != nil {
		t.Fatalf("expected sessions.db after Mint: %v", err)
	}

	store := newSessionStore()
	entry, ok := store.lookup(key)
	if !ok || entry.scope != roleDelegate || entry.parent != "" || entry.root != root {
		t.Fatalf("an agent key is a parentless delegate key at its root: %+v %v", entry, ok)
	}

	old := time.Now().Add(-20 * 24 * time.Hour)
	sessionTestSetTouched(t, keys.store, key, old)
	if got := sessionTestTouched(t, keys.store, key); !got.Equal(old) {
		t.Fatalf("sessionTestTouched = %v, want %v", got, old)
	}
	if err := keys.Ensure(root, key); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if refreshed := sessionTestTouched(t, keys.store, key); !refreshed.After(old.Add(time.Hour)) {
		t.Fatalf("Ensure should refresh last_touched_at against age pruning: before=%v after=%v", old, refreshed)
	}
	assertNoLegacySessionDirs(t, keys.store)

	// Deleting the row from sessions.db simulates pruning; Ensure reclaims it.
	sessionTestDelete(t, keys.store, key)
	if _, ok := store.lookup(key); ok {
		t.Fatal("deleted key should not resolve before Ensure")
	}
	if err := keys.Ensure(root, key); err != nil {
		t.Fatalf("Ensure after delete: %v", err)
	}
	if entry, ok := store.lookup(key); !ok || entry.scope != roleDelegate || entry.root != root {
		t.Fatalf("a pruned key is written again with the same scope and root: %+v %v", entry, ok)
	}
	if row := sessionTestRow(t, keys.store, key); row.scope != string(roleDelegate) || row.root != root || row.parent != "" {
		t.Fatalf("reclaimed DB row = %+v", row)
	}
	assertNoLegacySessionDirs(t, keys.store)

	if err := keys.Ensure(t.TempDir(), key); err == nil || !strings.Contains(err.Error(), "not this conversation's") {
		t.Fatalf("a key rooted elsewhere is refused, got %v", err)
	}
	lead, err := store.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := keys.Ensure(root, lead); err == nil {
		t.Fatalf("Ensure must never adopt a lead key")
	}
	if err := keys.Ensure(root, "../escape"); err == nil {
		t.Fatalf("a malformed key is refused")
	}
	assertNoLegacySessionDirs(t, keys.store)
}

func TestCopyAgendaCopiesPayloadPreservesTodosAndRefreshesSummary(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	root := t.TempDir()
	keys := NewAgentKeyStore()

	sourceKey, err := keys.Mint(root)
	if err != nil {
		t.Fatalf("Mint source: %v", err)
	}
	targetKey, err := keys.Mint(root)
	if err != nil {
		t.Fatalf("Mint target: %v", err)
	}

	if err := keys.store.setAgenda(sourceKey, "implement", json.RawMessage(`{"ticket":"261214","phase":2}`)); err != nil {
		t.Fatalf("set source implement agenda: %v", err)
	}
	if err := keys.store.setAgenda(sourceKey, "notes", json.RawMessage(`"carry over"`)); err != nil {
		t.Fatalf("set source notes agenda: %v", err)
	}
	if err := keys.store.mutateTodos(sourceKey, func([]todoItem) ([]todoItem, error) {
		return []todoItem{{Key: "src-step", Title: "Source step", Status: todoPending}}, nil
	}); err != nil {
		t.Fatalf("set source todos: %v", err)
	}

	if err := keys.store.setAgenda(targetKey, "stale", json.RawMessage(`{"old":true}`)); err != nil {
		t.Fatalf("set target stale agenda: %v", err)
	}
	if err := keys.store.mutateTodos(targetKey, func([]todoItem) ([]todoItem, error) {
		return []todoItem{{Key: "target-step", Title: "Keep target todo", Status: todoWip, Instruction: stringPtr("keep instruction")}}, nil
	}); err != nil {
		t.Fatalf("set target todos: %v", err)
	}

	keys.PrimeCompactionSummaryState(targetKey)
	if before := keys.CompactionSummaryState(targetKey); !strings.Contains(before, `"stale"`) || !strings.Contains(before, "Keep target todo") {
		t.Fatalf("unexpected initial primed summary: %s", before)
	}

	if err := keys.CopyAgenda(sourceKey, targetKey); err != nil {
		t.Fatalf("CopyAgenda: %v", err)
	}

	row := sessionTestRow(t, keys.store, targetKey)
	if row.root != root || row.scope != string(roleDelegate) {
		t.Fatalf("target row identity changed: root=%q scope=%q", row.root, row.scope)
	}
	if !row.agenda.Valid {
		t.Fatal("target agenda SQL column is NULL after CopyAgenda")
	}
	var gotAgenda map[string]json.RawMessage
	if err := json.Unmarshal([]byte(row.agenda.String), &gotAgenda); err != nil {
		t.Fatalf("unmarshal target agenda: %v", err)
	}
	if len(gotAgenda) != 2 || string(gotAgenda["implement"]) != `{"ticket":"261214","phase":2}` || string(gotAgenda["notes"]) != `"carry over"` {
		t.Fatalf("target agenda = %+v, want source payload only", gotAgenda)
	}

	if !row.todos.Valid {
		t.Fatal("target todos SQL column became NULL after CopyAgenda")
	}
	var gotTodos []todoItem
	if err := json.Unmarshal([]byte(row.todos.String), &gotTodos); err != nil {
		t.Fatalf("unmarshal target todos: %v", err)
	}
	if len(gotTodos) != 1 || gotTodos[0].Key != "target-step" || gotTodos[0].Title != "Keep target todo" ||
		gotTodos[0].Status != todoWip || gotTodos[0].Instruction == nil || *gotTodos[0].Instruction != "keep instruction" {
		t.Fatalf("target todos changed by CopyAgenda: %+v", gotTodos)
	}

	gotState, ok := keys.store.readState(targetKey, partAgenda|partTodos|partKey)
	if !ok || len(gotState.Agenda) != 2 || len(gotState.Todos) != 1 || gotState.Todos[0].Key != "target-step" {
		t.Fatalf("readState after CopyAgenda = (%+v, %v)", gotState, ok)
	}

	afterSummary := keys.CompactionSummaryState(targetKey)
	if strings.Contains(afterSummary, `"stale"`) || strings.Contains(afterSummary, "Source step") ||
		!strings.Contains(afterSummary, `"261214"`) || !strings.Contains(afterSummary, `"carry over"`) ||
		!strings.Contains(afterSummary, "Keep target todo") || !strings.Contains(afterSummary, "keep instruction") {
		t.Fatalf("primed compaction summary not refreshed properly: %s", afterSummary)
	}

	// Clearing source agenda does not mutate target until copied again; copying empty clears target agenda while keeping todos.
	if err := keys.store.clearAllAgenda(sourceKey); err != nil {
		t.Fatalf("clearAllAgenda(sourceKey): %v", err)
	}
	if still := keys.CompactionSummaryState(targetKey); !strings.Contains(still, `"261214"`) {
		t.Fatalf("clearing source mutated target summary: %s", still)
	}
	if err := keys.CopyAgenda(sourceKey, targetKey); err != nil {
		t.Fatalf("CopyAgenda empty source: %v", err)
	}
	clearedRow := sessionTestRow(t, keys.store, targetKey)
	if clearedRow.agenda.Valid || !clearedRow.todos.Valid {
		t.Fatalf("empty CopyAgenda row agenda.Valid=%v todos.Valid=%v, want false/true", clearedRow.agenda.Valid, clearedRow.todos.Valid)
	}
	if clearedSummary := keys.CompactionSummaryState(targetKey); strings.Contains(clearedSummary, `"261214"`) || !strings.Contains(clearedSummary, "Keep target todo") {
		t.Fatalf("empty CopyAgenda summary = %s", clearedSummary)
	}

	if err := keys.CopyAgenda(targetKey, targetKey); err != nil {
		t.Fatalf("self CopyAgenda: %v", err)
	}
	if err := keys.CopyAgenda("missing-source", targetKey); err == nil {
		t.Fatal("CopyAgenda with missing source succeeded")
	}
	if err := keys.CopyAgenda(sourceKey, "missing-target"); err == nil {
		t.Fatal("CopyAgenda with missing target succeeded")
	}
	assertNoLegacySessionDirs(t, keys.store)
}

func TestAgentKeyIsRefusedLeadOnlyAndSessionTools(t *testing.T) {
	root := t.TempDir()
	initGit(t, root)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	server := NewServer(root, "test")
	key, err := NewAgentKeyStore().Mint(root)
	if err != nil {
		t.Fatal(err)
	}
	for i, tool := range []string{"config.tune", "session.children"} {
		if got := callToolOnce(t, server, 10+i, tool, map[string]any{"session_key": key}); !strings.Contains(got, "tool not available") {
			t.Fatalf("%s should be refused for an agent key: %s", tool, got)
		}
	}
}

func TestNoDashboardModeTurnsTheDashboardOff(t *testing.T) {
	dir := dashboardSessionEnv(t)
	root := dashboardGitRoot(t)
	s, key, _ := dashboardSessionServer(t, root, true)
	if !s.DashboardSettings().Enabled {
		t.Fatal("precondition: the ws dashboard manifest enables the dashboard")
	}
	t.Setenv(envNoDashboard, "1")
	if got := s.DashboardSettings(); got.Enabled {
		t.Fatalf("NoDashboardMode should report the dashboard off (no daemon ensure): %+v", got)
	}
	dashCall(t, s, "todo.list", map[string]any{"session_key": key})
	if _, ok := readRegistration(t, dir, key); ok {
		t.Fatal("NoDashboardMode must not register a session")
	}
}

func TestAllowedToolsEnvLimitsListAndCall(t *testing.T) {
	root := t.TempDir()
	initGit(t, root)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("WS_MCP_ALLOWED_TOOLS", "runtime.read,tickets.query")
	server := NewServer(root, "test")
	ordinaryToolInventory(t, server)

	list := callToolsList(t, server)
	for _, want := range []string{`"runtime.read"`, `"tickets.query"`} {
		if !strings.Contains(list, want) {
			t.Fatalf("tools/list should advertise %s: %s", want, list)
		}
	}
	for _, hidden := range []string{`"config.tune"`, `"git.commit"`, `"note.write"`} {
		if strings.Contains(list, hidden) {
			t.Fatalf("tools/list should hide %s outside the allowlist", hidden)
		}
	}
	key, err := NewAgentKeyStore().Mint(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := callToolOnce(t, server, 2, "runtime.read", map[string]any{"session_key": key}); !strings.Contains(got, "version:") {
		t.Fatalf("an allowlisted tool runs: %s", got)
	}
	if got := callToolOnce(t, server, 3, "git.status", map[string]any{"session_key": key}); !strings.Contains(got, "tool not available") {
		t.Fatalf("a tool outside the allowlist is refused at tools/call: %s", got)
	}
}

func TestMiniAssistantEnsureCompanionLeadCanonicalRoot(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	root := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	keys := NewAgentKeyStore()
	for _, role := range []string{CompanionRoleBody, CompanionRoleWork, CompanionRoleRigStudio, wsagent.CompanionRoleMiniAssistant} {
		t.Run(role, func(t *testing.T) {
			key, err := keys.MintCompanionLead(alias, role)
			if err != nil {
				t.Fatal(err)
			}
			if err := keys.EnsureCompanionLead(alias, key, role); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAgentKeyStoreSessionWriterAndDeleteLeadKey(t *testing.T) {
	var _ wsconfig.SessionReader = (*AgentKeyStore)(nil)
	var _ wsconfig.SessionWriter = (*AgentKeyStore)(nil)

	cache := filepath.Join(t.TempDir(), "cache")
	t.Setenv("WS_CACHE_HOME", cache)
	root := t.TempDir()
	initGit(t, root)
	keys := NewAgentKeyStore()

	// SetOverride / GetOverride / DeleteOverride round-trip and isolate siblings.
	leadA, err := keys.MintLead(root)
	if err != nil {
		t.Fatalf("MintLead A: %v", err)
	}
	leadB, err := keys.MintLead(root)
	if err != nil {
		t.Fatalf("MintLead B: %v", err)
	}
	if err := keys.SetOverride(leadA, wsconfig.ItemWorkflowMode, "vanilla"); err != nil {
		t.Fatalf("SetOverride: %v", err)
	}
	if got, ok := keys.GetOverride(leadA, wsconfig.ItemWorkflowMode); !ok || got != "vanilla" {
		t.Fatalf("GetOverride(leadA) = (%q, %v), want (\"vanilla\", true)", got, ok)
	}
	if got, ok := keys.GetOverride(leadB, wsconfig.ItemWorkflowMode); ok || got != "" {
		t.Fatalf("GetOverride(leadB) = (%q, %v), want (\"\", false)", got, ok)
	}
	if err := keys.DeleteOverride(leadA, wsconfig.ItemWorkflowMode); err != nil {
		t.Fatalf("DeleteOverride: %v", err)
	}
	if _, ok := keys.GetOverride(leadA, wsconfig.ItemWorkflowMode); ok {
		t.Fatal("override still present after DeleteOverride")
	}
	// Deleting an absent override is a no-op; missing session key returns error.
	if err := keys.DeleteOverride(leadA, wsconfig.ItemWorkflowMode); err != nil {
		t.Fatalf("DeleteOverride absent item: %v", err)
	}
	if err := keys.SetOverride("missing-key", wsconfig.ItemWorkflowMode, "vanilla"); err == nil {
		t.Fatal("SetOverride on missing key succeeded")
	}
	if err := keys.DeleteOverride("missing-key", wsconfig.ItemWorkflowMode); err == nil {
		t.Fatal("DeleteOverride on missing key succeeded")
	}

	// DeleteLeadKey removes DB row, invalidates lookup, and cleans split/legacy files.
	if err := keys.SetOverride(leadA, wsconfig.ItemWorkflowMode, "vanilla"); err != nil {
		t.Fatalf("SetOverride before delete: %v", err)
	}
	d, err := keys.store.dirs()
	if err != nil {
		t.Fatalf("dirs: %v", err)
	}
	if err := os.MkdirAll(d.keyDir(leadA), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d.partPath(leadA, partKey), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(d.legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d.legacyPath(leadA), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := keys.Root(leadA); !ok {
		t.Fatal("leadA not visible before DeleteLeadKey")
	}
	if err := keys.DeleteLeadKey(leadA); err != nil {
		t.Fatalf("DeleteLeadKey(leadA): %v", err)
	}
	if _, ok := keys.Root(leadA); ok {
		t.Fatal("leadA still visible after DeleteLeadKey")
	}
	if _, ok := keys.GetOverride(leadA, wsconfig.ItemWorkflowMode); ok {
		t.Fatal("leadA override still readable after DeleteLeadKey")
	}
	for _, path := range []string{d.keyDir(leadA), d.legacyPath(leadA)} {
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("expected %s removed, stat err=%v", path, err)
		}
	}
	// Deleting an already-absent key is a safe no-op.
	if err := keys.DeleteLeadKey(leadA); err != nil {
		t.Fatalf("DeleteLeadKey absent key: %v", err)
	}
	// Malformed key is rejected.
	if err := keys.DeleteLeadKey("../escape"); err == nil {
		t.Fatal("DeleteLeadKey malformed key succeeded")
	}

	// Refuse deleting a key that has a policy or direct child.
	child, err := keys.MintChild(root, leadB)
	if err != nil {
		t.Fatalf("MintChild: %v", err)
	}
	if err := keys.DeleteLeadKey(leadB); err == nil || !strings.Contains(err.Error(), "child") {
		t.Fatalf("DeleteLeadKey(leadB) with policy child = %v, want child guard error", err)
	}
	if _, ok := keys.Root(leadB); !ok {
		t.Fatal("leadB was deleted despite policy child")
	}
	if err := keys.DeleteLeadKey(child); err != nil {
		t.Fatalf("DeleteLeadKey(child): %v", err)
	}
	if _, _, err := keys.MintPlaybookChild(root, leadB, "sublead"); err != nil {
		t.Fatalf("MintPlaybookChild: %v", err)
	}
	if err := keys.DeleteLeadKey(leadB); err == nil || !strings.Contains(err.Error(), "child") {
		t.Fatalf("DeleteLeadKey(leadB) with direct child = %v, want child guard error", err)
	}
}
