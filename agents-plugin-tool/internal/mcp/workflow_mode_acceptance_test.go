package mcp

import (
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// acceptanceModeServer builds a connection server over env/root with the
// same descriptor resolution the mode fixtures use, so tools/list reflects
// the connection's captured mode.
func acceptanceModeServer(t *testing.T, env []string, root string, pin wsflowmode.ModeID) *Server {
	t.Helper()
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env, WorkflowMode: pin})
	t.Cleanup(s.Close)
	names := make([]string, 0, len(toolCatalog))
	for _, meta := range toolCatalog {
		names = append(names, meta.Name)
	}
	aliases, err := buildToolAliasTable(wsagent.ToolNameSchemeSanitize, names)
	if err != nil {
		t.Fatal(err)
	}
	s.descriptor = connectionDescriptor{aliases: aliases, callFallback: true}
	s.descriptorResolved = true
	return s
}

func assertSWToolsHidden(t *testing.T, s *Server) {
	t.Helper()
	listed := listedToolNames(t, s)
	for _, name := range hiddenSWTools(t) {
		if listed[name] {
			t.Errorf("hidden SW tool %s listed", name)
		}
	}
}

// TestWorkflowModeAcceptanceAuthenticatedPinSurvivesReopen: a hosted
// connection reopened after a live config flip keeps the mode its token
// pin captured (never re-resolving the new config), while an unpinned
// reopen resolves the flipped config. The pin is the only thing carried
// across the reopen — no stamp is synthesized from config.
func TestWorkflowModeAcceptanceAuthenticatedPinSurvivesReopen(t *testing.T) {
	t.Parallel()
	env, configHome, cacheHome := workflowModeTestEnv(t)
	root := t.TempDir()
	initGit(t, root)
	setGlobalWorkflowMode(t, env, configHome, cacheHome, "vanilla")

	pinned := acceptanceModeServer(t, env, root, wsflowmode.ModeVanilla)
	wantMode(t, pinned, wsflowmode.ModeVanilla)
	assertSWToolsHidden(t, pinned)
	pinned.Close()

	// The live config flips while the connection is down.
	setGlobalWorkflowMode(t, env, configHome, cacheHome, "wsflow")

	reopenedPinned := acceptanceModeServer(t, env, root, wsflowmode.ModeVanilla)
	wantMode(t, reopenedPinned, wsflowmode.ModeVanilla)
	assertSWToolsHidden(t, reopenedPinned)

	unpinned := acceptanceModeServer(t, env, root, "")
	wantMode(t, unpinned, wsflowmode.ModeWSFlow)
	if listed := listedToolNames(t, unpinned); !listed["git.status"] && !listed["git_status"] {
		t.Fatalf("unpinned reopen lost git.status after config flip: %v", listed)
	}
}

// TestWorkflowModeAcceptanceWorkerRestrictionSurvivesReopen: a worker
// connection's deny-only env restriction (vanilla) persists across a
// reopen after the workspace config flips to wsflow, and a wsflow env
// value on a non-worker connection never widens a vanilla workspace.
func TestWorkflowModeAcceptanceWorkerRestrictionSurvivesReopen(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	initGit(t, root)

	workerEnv, configHome, cacheHome := workflowModeTestEnv(t,
		wsagent.EnvAgentSessionKey+"=worker-key",
		wsagent.EnvWorkflowMode+"="+string(wsflowmode.ModeVanilla),
		envAllowedTools+"=doc,git.status",
	)
	setGlobalWorkflowMode(t, workerEnv, configHome, cacheHome, "wsflow")
	worker := acceptanceModeServer(t, workerEnv, root, "")
	wantMode(t, worker, wsflowmode.ModeVanilla)
	worker.Close()

	// Reopen on the identical worker env: the restriction rides the
	// launch env, not the (wsflow) workspace config.
	reopened := acceptanceModeServer(t, workerEnv, root, "")
	wantMode(t, reopened, wsflowmode.ModeVanilla)
	if reopened.toolAllowed("git.status") {
		t.Fatal("reopened worker allows git.status despite vanilla env restriction")
	}
	if !reopened.toolAllowed("doc") {
		t.Fatal("reopened worker lost non-SW doc tool")
	}

	// Forged widening: a wsflow env value without worker identity is
	// not a grant against a vanilla workspace config.
	forgedEnv, fConfigHome, fCacheHome := workflowModeTestEnv(t,
		wsagent.EnvWorkflowMode+"="+string(wsflowmode.ModeWSFlow),
	)
	setGlobalWorkflowMode(t, forgedEnv, fConfigHome, fCacheHome, "vanilla")
	forged := acceptanceModeServer(t, forgedEnv, root, "")
	wantMode(t, forged, wsflowmode.ModeVanilla)
	assertSWToolsHidden(t, forged)
}
