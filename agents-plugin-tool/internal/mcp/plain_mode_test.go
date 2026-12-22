package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// plainFolderServer logs a lead in at a fresh plain (non-Git) folder and
// returns the folder, the server, and the lead key. It pins wsflow
// explicitly: these legacy plain-folder tests exercise preexisting wsflow
// handler behavior (tickets, Git-only refusals, and the Git-only workflow
// manual guidance) without Git, so the plain-folder -> Vanilla fallback
// must not hide the tools under test. New unpinned plain-folder behavior
// is covered by separate tests.
func plainFolderServer(t *testing.T, loginID int) (string, *Server, string) {
	t.Helper()
	useLeadProfile(t)
	root := t.TempDir()
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	server := NewServerWithOptions(ServerOptions{Root: root, Version: "test", WorkflowMode: wsflowmode.ModeWSFlow})
	t.Cleanup(server.Close)
	key, _ := parseLoginResponse(t, callLogin(t, server, loginID, root, nil))
	if key == "" {
		t.Fatal("plain-folder login returned no session key")
	}
	return root, server, key
}

func TestPlainFolderTicketsMoveAndCloseRenameWithoutGit(t *testing.T) {
	root, server, key := plainFolderServer(t, 903100)
	stem := "261127-feat-plain-board"
	ticket := "---\ntitle: Plain board\n---\n\n# Plain board\n"
	ideaPath := filepath.Join(root, "ai-docs", "tickets", "idea", stem+".md")
	if err := os.MkdirAll(filepath.Dir(ideaPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ideaPath, []byte(ticket), 0o644); err != nil {
		t.Fatal(err)
	}

	moved := callToolWithKey(t, server, 1, key, "tickets.move", map[string]any{"stem": stem, "to": "todo"})
	if !strings.Contains(moved, "ai-docs/tickets/todo/"+stem+".md") {
		t.Fatalf("tickets.move in a plain folder = %s", moved)
	}
	if _, err := os.Stat(filepath.Join(root, "ai-docs", "tickets", "todo", stem+".md")); err != nil {
		t.Fatalf("moved ticket missing: %v", err)
	}

	closed := callToolWithKey(t, server, 2, key, "tickets.close", map[string]any{"stem": stem, "status": "done", "resolution": "Done without Git."})
	if !strings.Contains(closed, "ai-docs/tickets/.done/"+stem+".md") {
		t.Fatalf("tickets.close in a plain folder = %s", closed)
	}
	for _, gitOnly := range []string{"next_instruction:", "review-watermark:"} {
		if strings.Contains(closed, gitOnly) {
			t.Fatalf("plain tickets.close carries the Git-only %q nudge: %s", gitOnly, closed)
		}
	}
	body, err := os.ReadFile(filepath.Join(root, "ai-docs", "tickets", ".done", stem+".md"))
	if err != nil {
		t.Fatalf("closed ticket missing: %v", err)
	}
	if !strings.Contains(string(body), "## Resolution (") {
		t.Fatalf("closed ticket lacks its resolution:\n%s", body)
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); !os.IsNotExist(err) {
		t.Fatalf("plain ticket mutations created .git: %v", err)
	}
}

// TestPlainFolderNoteLayersQueryAndSurviveGitInit pins the plain layer mapping:
// the worktree and clone layers both resolve under the folder's own key, so a
// multi-layer note.query answers instead of failing on the clone layer, and
// the notes stay readable once `git init` promotes the folder (identical key).
func TestPlainFolderNoteLayersQueryAndSurviveGitInit(t *testing.T) {
	root, server, key := plainFolderServer(t, 903102)
	for i, layer := range []string{"worktree", "clone"} {
		resp := callToolWithKey(t, server, 10+i, key, "note.write", map[string]any{
			"layer":  layer,
			"reason": "the folder's other sessions need it",
			"notes":  []any{map[string]any{"key": "plain." + layer, "value": layer + " note in a plain folder", "priority": 1}},
		})
		if !strings.Contains(resp, "wrote 1 note(s)") {
			t.Fatalf("note.write layer %s in a plain folder = %s", layer, resp)
		}
	}
	query := func(id int) string {
		return callToolWithKey(t, server, id, key, "note.query", map[string]any{"layer": []any{"worktree", "clone"}, "glob": "plain.*"})
	}
	if resp := query(20); !strings.Contains(resp, "plain.worktree") || !strings.Contains(resp, "plain.clone") {
		t.Fatalf("multi-layer note.query in a plain folder = %s", resp)
	}

	initGit(t, root)
	if resp := query(21); !strings.Contains(resp, "plain.worktree") || !strings.Contains(resp, "plain.clone") {
		t.Fatalf("multi-layer note.query after git init = %s", resp)
	}
}

func TestPlainFolderMailboxWorktreeScopeDelivers(t *testing.T) {
	setupMailboxTestEnv(t)
	t.Setenv(envMailboxAuto, "")
	root := t.TempDir()
	t.Setenv(envMailbox, "alice@worktree")
	serverA := NewServer(root, "test")
	keyA := mailboxLogin(t, serverA, 1, root)
	t.Setenv(envMailbox, "")
	serverB := NewServer(root, "test")
	keyB := mailboxLogin(t, serverB, 1, root)

	mustSend(t, serverB, 2, keyB, "alice@worktree", "hello from a plain folder")
	if got := callToolWithKey(t, serverA, 3, keyA, "mailbox.recv", map[string]any{}); !strings.Contains(got, "hello from a plain folder") {
		t.Fatalf("mailbox.recv at alice@worktree in a plain folder = %s", got)
	}
}

func TestPlainFolderGitOnlyToolsAnswerUnsupported(t *testing.T) {
	root, server, key := plainFolderServer(t, 903103)
	// Each call carries schema-valid arguments, so the plain refusal (not the
	// argument check) answers it.
	calls := []struct {
		tool string
		args map[string]any
	}{
		{"git.status", map[string]any{}},
		{"git.log", map[string]any{}},
		{"git.merge", map[string]any{"title": "merge", "ai_context": []any{"plain"}}},
		{"worktree.list", map[string]any{}},
		{"worktree.acquire", map[string]any{"base": "develop", "profile": "full", "target_branch": "impl/develop/plain"}},
	}
	for i, c := range calls {
		tool := c.tool
		resp := callToolWithKey(t, server, 30+i, key, tool, c.args)
		if !strings.Contains(resp, tool+" is unsupported here") || !strings.Contains(resp, "project_mode: plain") {
			t.Fatalf("%s in a plain folder = %s", tool, resp)
		}
	}
	initGit(t, root)
	if resp := callToolWithKey(t, server, 40, key, "git.status", map[string]any{}); strings.Contains(resp, "is unsupported here") {
		t.Fatalf("git.status after git init still refused: %s", resp)
	}
}

// plainGitOnlyPhrases are the Git-only banners and phrasing a plain-folder
// manual or state must not carry.
var plainGitOnlyPhrases = []string{"gitignored", "(gitignored)"}

// TestPlainFolderWorkflowManualAndStateReportProjectMode pins project_mode:
// plain in the FRESH-with-root and CONTINUE manuals and in workflow_state
// (which stays byte-identical to the manual's Session State suffix), the
// plain manuals guidance, and the absence of every Git-only banner; a Git
// root carries no project_mode line.
func TestPlainFolderWorkflowManualAndStateReportProjectMode(t *testing.T) {
	root, server, _ := plainFolderServer(t, 903104)
	ordinaryToolInventory(t, server)
	t.Setenv("WS_RSRC_ROOT", filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc"))

	fresh := callToolWithKey(t, server, 1, freshBootstrapKey, "workflow_manual", map[string]any{"root": root})
	key, _ := parseLoginResponse(t, callLogin(t, server, 2, root, nil))
	continued := callToolWithKey(t, server, 3, key, "workflow_manual", nil)
	for name, resp := range map[string]string{"FRESH": fresh, "CONTINUE": continued} {
		if !strings.Contains(resp, "## Session State\n"+projectModePlainLine+"\n") {
			t.Fatalf("plain %s workflow_manual lacks project_mode: plain under Session State: %s", name, resp)
		}
		if !strings.Contains(resp, manualsAuthoringGuidancePlain) {
			t.Fatalf("plain %s workflow_manual lacks the plain manuals guidance: %s", name, resp)
		}
		// Shared instructions may mention the marker label inline; only an
		// emitted advisory line would claim checkpoint debt for a plain root.
		for _, line := range strings.Split(resp, "\n") {
			if strings.HasPrefix(line, "review-watermark:") {
				t.Fatalf("plain %s workflow_manual carries a watermark advisory: %s", name, line)
			}
		}
		for _, phrase := range plainGitOnlyPhrases {
			if strings.Contains(resp, phrase) {
				t.Fatalf("plain %s workflow_manual carries the Git-only %q: %s", name, phrase, resp)
			}
		}
	}

	for _, phrase := range []string{"/lead-review and /lead-ship require Git", "edits/ticket moves stay on disk uncommitted", "keeping notes, tickets, and sessions"} {
		if !strings.Contains(continued, phrase) {
			t.Fatalf("plain manual missing %q", phrase)
		}
	}
	state := callToolWithKey(t, server, 4, key, "workflow_state", nil)
	if !strings.HasPrefix(state, "## Session State\n"+projectModePlainLine+"\n") {
		t.Fatalf("plain workflow_state lacks project_mode: plain: %s", state)
	}
	if idx := strings.Index(continued, "## Session State\n"); idx < 0 || strings.TrimRight(continued[idx:], "\n") != strings.TrimRight(state, "\n") {
		t.Fatalf("plain workflow_state is not the CONTINUE manual's Session State suffix:\nstate:\n%s\nmanual:\n%s", state, continued)
	}

	initGit(t, root)
	// Git roots carry zero bytes of plain-mode guidance.
	if resp := callToolWithKey(t, server, 5, key, "workflow_state", nil); strings.Contains(resp, projectModePlainLine) {
		t.Fatalf("workflow_state after git init still reports project_mode: %s", resp)
	}
	if resp := callToolWithKey(t, server, 6, key, "workflow_manual", nil); strings.Contains(resp, "project_mode: plain") || !strings.Contains(resp, manualsAuthoringGuidance) {
		t.Fatalf("workflow_manual after git init = %s", resp)
	}
}

func TestWithProjectModeLeavesGitStateUnchanged(t *testing.T) {
	t.Parallel()

	state := renderSessionState(sessionRecord{})
	if got := withProjectMode(state, false); got != state {
		t.Fatalf("withProjectMode(git) changed the state:\n%s", got)
	}
	if got := withProjectMode(state, true); !strings.HasPrefix(got, "## Session State\n"+projectModePlainLine+"\n") || !strings.HasSuffix(got, strings.TrimPrefix(state, "## Session State\n")) {
		t.Fatalf("withProjectMode(plain) = %q", got)
	}
}

func TestPlainFolderOversizeNoteChallengeDropsGitignored(t *testing.T) {
	_, server, key := plainFolderServer(t, 903105)
	long := strings.Repeat("x", noteOversizeThreshold)
	for i, layer := range []string{"worktree", "clone"} {
		resp := callToolWithKey(t, server, 50+i, key, "note.write", map[string]any{
			"layer":  layer,
			"reason": "the folder's other sessions need it",
			"notes":  []any{map[string]any{"key": "plain.big." + layer, "value": long, "priority": 1}},
		})
		if !strings.Contains(resp, "Large note") || strings.Contains(resp, "gitignored") {
			t.Fatalf("oversize note.write layer %s in a plain folder = %s", layer, resp)
		}
	}
}

func TestPlainFolderTicketsAcquireAndReleaseExplainNoIndex(t *testing.T) {
	_, server, key := plainFolderServer(t, 903101)
	for i, tool := range []string{"tickets.acquire", "tickets.release"} {
		resp := callToolWithKey(t, server, i+1, key, tool, map[string]any{"ticket_stem": "261127-feat-plain-board"})
		if !strings.Contains(resp, "status: ok") || !strings.Contains(resp, "not a Git repository") || !strings.Contains(resp, "no ticket ownership index") {
			t.Fatalf("%s in a plain folder = %s", tool, resp)
		}
	}
}

// TestPlainFolderRunnerCreatesLeadSession pins the server half of a plain
// folder's .rnew: the hosted runner, with the production AgentKeyStore as its
// lead key store, starts a lead session rooted at the plain folder's
// canonical path and mints a key bound there; a broken repository (a .git file
// naming a missing directory) still refuses.
func TestPlainFolderRunnerCreatesLeadSession(t *testing.T) {
	setupMailboxTestEnv(t)
	dir, err := wsdashboard.Dir("")
	if err != nil {
		t.Fatal(err)
	}
	keys := NewAgentKeyStore()
	claude := wsagent.BuiltinBackendRegistrations()[wsagent.BackendClaude]
	runner := wsagent.NewRunner(wsagent.Options{Dir: dir, Keys: keys, LeadKeys: keys, Holders: lifecycleHolders{}, Mail: NewLeadMailbox(dir), Backends: map[string]wsagent.BackendRegistration{wsagent.BackendClaude: {Permission: claude.Permission, Lifecycle: claude.Lifecycle, Backend: &lifecycleBackend{}, LeadProfile: wsagent.LeadProfileClaude, PermissionModes: wsagent.LeadPermissionModes}}})
	// Close the runner before the cache temp dir is removed: its background
	// work still writes there.
	t.Cleanup(runner.Close)

	plain := wstestutil.CanonicalTempDir(t)
	st, err := runner.CreateLead(wsagent.BackendClaude, plain, wsagent.LeadOptions{})
	if err != nil {
		t.Fatalf("lead session in a plain folder: %v", err)
	}
	if st.Root != plain {
		t.Fatalf("plain lead session root = %q, want %q", st.Root, plain)
	}
	if _, err := os.Stat(filepath.Join(plain, ".git")); !os.IsNotExist(err) {
		t.Fatalf("plain lead spawn created .git: %v", err)
	}

	broken := wstestutil.CanonicalTempDir(t)
	if err := os.WriteFile(filepath.Join(broken, ".git"), []byte("gitdir: "+filepath.Join(broken, "missing")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The runner refuses it before the key store (its worktree reservation
	// cannot stat the missing git directory); either way it never opens as a
	// plain folder.
	if st, err := runner.CreateLead(wsagent.BackendClaude, broken, wsagent.LeadOptions{}); err == nil {
		t.Fatalf("lead session at a broken repository opened: %+v", st)
	}
}

// TestPlainFolderPlaybookRenderRootOverrideBindsPlainFolder pins that a
// delegate render from a plain-folder lead binds its child key to a plain
// root_override at its canonical path, while a broken repository (a .git
// file naming a missing directory) still refuses instead of reading as plain.
func TestPlainFolderPlaybookRenderRootOverrideBindsPlainFolder(t *testing.T) {
	useLeadProfile(t)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	useResourceFixture(t, buildTestRsrcTree(t, map[string]string{
		"impl-pb/impl-pb.md": implementerPlaybookContent,
	}))

	lead := wstestutil.CanonicalTempDir(t)
	other := wstestutil.CanonicalTempDir(t)
	s := NewServer(lead, "test")
	s.observeHarness("test", "claude")
	leadKey, err := s.sessions.mint(lead, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}

	resp := callToolOnce(t, s, 1, "playbook.render", map[string]any{"name": "impl-pb", "session_key": leadKey, "root_override": other})
	if toolIsError(t, resp) {
		t.Fatalf("playbook.render with a plain root_override: %s", resp)
	}
	body, err := os.ReadFile(strings.Split(strings.TrimSpace(toolText(t, resp)), "\n")[0])
	if err != nil {
		t.Fatal(err)
	}
	child := extractSplicedKey(t, string(body))
	if entry, ok := s.sessions.lookup(child); !ok || entry.root != other || entry.scope != roleDelegate {
		t.Fatalf("plain root_override child = %+v, found=%v; want a delegate bound to %q", entry, ok, other)
	}

	broken := wstestutil.CanonicalTempDir(t)
	if err := os.WriteFile(filepath.Join(broken, ".git"), []byte("gitdir: "+filepath.Join(broken, "missing")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	resp = callToolOnce(t, s, 2, "playbook.render", map[string]any{"name": "impl-pb", "session_key": leadKey, "root_override": broken})
	if !toolIsError(t, resp) {
		t.Fatalf("playbook.render with a broken-repository root_override = %s, want a refusal", resp)
	}
}
