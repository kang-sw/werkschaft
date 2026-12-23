package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// workflow_mode.go captures one workflow mode per connection and enforces it
// on every discovery and dispatch surface. A trusted pin resolves in the
// constructor with no I/O. An unpinned connection resolves exactly once, at
// its first workflowMode read — never in the constructor, where the bound
// conversation is not assigned yet and a test may not have registered its
// hosted identity — and is immutable afterwards: later config edits never
// change a live connection (a new connection re-captures). Manual rendering
// and worker-profile wiring read the same captured spec through
// workflowMode instead of resolving again.

// workflowMode returns the connection's captured mode spec. The stored spec
// is returned as-is (read-only for callers): no registry clone, config read,
// or Git probe repeats per tool. A server built without the constructor has
// no captured spec and keeps the legacy default.
func (s *Server) workflowMode() wsflowmode.ModeSpec {
	if s.workflowModePending {
		s.workflowModeOnce.Do(s.resolveWorkflowMode)
	}
	if s.workflowModeSpec.ID != "" {
		return s.workflowModeSpec
	}
	return defaultWorkflowModeSpec()
}

// withParentWorkflowMode stamps a spawn caller with this connection's
// captured mode (s.workflowMode().ID), the spine every worker spawn reads:
// agent.spawn, agent.spawn_playbook, and agent.spawn_batch all launch
// through the caller built in handleAgentTool, and the whiteboard and
// web-research spawn paths stamp their own callers the same way. The mode
// is trusted server state, never a tool argument; wsagent normalizes it
// deny-only downstream (only a hiding mode restricts, wsflow is legacy).
func (s *Server) withParentWorkflowMode(caller wsagent.AgentCaller) wsagent.AgentCaller {
	caller.ParentWorkflowMode = s.workflowMode().ID
	return caller
}

// workflowModeRefusal reports the mode-specific refusal for a canonical tool
// name the captured mode hides, or "" when the mode allows it. Callers pass
// the canonical dotted name (aliases resolved first); the predicate in
// wsflowmode covers the full software-workflow namespaces, so tools added
// there later are gated without a new enumeration here.
func (s *Server) workflowModeRefusal(canonical string) string {
	spec := s.workflowMode()
	if !spec.HidesTool(canonical) {
		return ""
	}
	return fmt.Sprintf("%s is unavailable in %s mode: software-workflow tools are hidden in this mode. Open a Git workspace with workflow.mode set to wsflow and start a new session there to use it; wsflow mode needs Git, so a plain folder stays in vanilla mode.", canonical, spec.ID)
}

// defaultWorkflowModeSpec is the legacy wsflow spec every unpinned
// daemon-hosted connection keeps until a trusted pin supersedes it.
func defaultWorkflowModeSpec() wsflowmode.ModeSpec {
	spec, _ := wsflowmode.Get(wsflowmode.DefaultID())
	return spec
}

// planWorkflowMode records the constructor-time half of capture: a valid
// explicit pin wins verbatim (an invalid one keeps the legacy default), and
// an unpinned server defers to resolveWorkflowMode with its launch root
// grounded from opts alone. It performs no I/O and never forces
// hostedSessionKey.
func (s *Server) planWorkflowMode(opts ServerOptions) {
	s.workflowModeLaunchRoot = workflowLaunchRoot(opts)
	if opts.WorkflowMode != "" {
		if spec, ok := wsflowmode.Get(opts.WorkflowMode); ok {
			s.workflowModeSpec = spec
		} else {
			s.workflowModeSpec = defaultWorkflowModeSpec()
		}
		return
	}
	s.workflowModePending = true
}

// resolveWorkflowMode runs once, at the first workflowMode read of an
// unpinned server. True hosted connections keep the legacy default: a
// token-bound conversation or the legacy validated-PID hosted session
// (hostedSessionKey, whose sync.Once is only consumed here, after
// construction completed and any test registration landed). A worker
// launch keeps the legacy default too unless the runner stamped a hiding
// parent restriction into its environment (see below). Live is
// deliberately not proof of hosting: the proxy sets it on standalone
// launcher connections too. Every other connection — standalone stdio, a
// test server, or a standalone client the daemon forwards — resolves the
// scoped workflow.mode once. No session scope participates: no session is
// bound to the connection at capture time.
func (s *Server) resolveWorkflowMode() {
	if strings.TrimSpace(s.getenv(wsagent.EnvAgentSessionKey)) != "" {
		// A worker connection: the runner's launch stamped the parent's
		// deny-only restriction into EnvWorkflowMode beside the tool
		// allowlist. Honor it only here (a worker launch, never a hosted
		// lead or standalone connection) and only when it hides tools, so
		// the env can subtract but never grant. With no hiding stamp the
		// worker keeps the legacy wsflow default.
		if spec, ok := wsflowmode.Get(wsflowmode.ModeID(strings.TrimSpace(s.getenv(wsagent.EnvWorkflowMode)))); ok && spec.HideSWWorkflowTools {
			s.workflowModeSpec = spec
			return
		}
		s.workflowModeSpec = defaultWorkflowModeSpec()
		return
	}
	if s.conversation != "" || s.hostedSessionKey() != "" {
		// A true hosted connection without a trusted pin (opts pin or
		// token-resolved ProxyHello) keeps the legacy default — except
		// the deny-only launch env: the runner stamps the captured
		// mode into its stdio ws-mcp entry env, and that entry env can
		// only narrow (hide tools), never widen past the default. A
		// wsflow env claim therefore changes nothing here; only a
		// hiding mode is honored, exactly like the worker branch.
		if spec, ok := wsflowmode.Get(wsflowmode.ModeID(strings.TrimSpace(s.getenv(wsagent.EnvWorkflowMode)))); ok && spec.HideSWWorkflowTools {
			s.workflowModeSpec = spec
			return
		}
		s.workflowModeSpec = defaultWorkflowModeSpec()
		return
	}
	s.workflowModeSpec = resolveConfiguredWorkflowMode(s.workflowModeLaunchRoot, s.getenv, s.environ())
}

// workflowLaunchRoot grounds opts.Root for the one-time config resolution.
// A relative root over a snapshot environment names the caller process's
// directory, which this process cannot reproduce, so it grounds nothing
// rather than probing this process's cwd; "." or "" grounds only for a
// server describing its own process (no snapshot environment).
func workflowLaunchRoot(opts ServerOptions) string {
	root := filepath.Clean(opts.Root)
	if root == "." {
		if opts.Env != nil {
			return ""
		}
		if cwd, err := filepath.Abs("."); err == nil {
			return cwd
		}
		return ""
	}
	if filepath.IsAbs(root) {
		return root
	}
	if opts.Env != nil {
		return ""
	}
	if abs, err := filepath.Abs(root); err == nil {
		return abs
	}
	return ""
}

// resolveConfiguredWorkflowMode resolves workflow.mode once through the
// one-shot fresh reader (project > repo > global > builtin, anchored at
// the launch root on Git and plain folders alike), then applies the
// registry plain-folder fallback through wsstate.IsPlainFolder on the
// connection environment. The plain probe runs only when the configured
// mode could fall back at all, so known-Git and explicit-vanilla captures
// pay no Git run beyond the resolver's own cached identity resolution.
//
// The fresh reader registers no config-snapshot watch: capture is a
// one-time decision per connection, and arming live directory watchers on
// the project/repo/global config paths from a catalog hot path would keep
// watcher goroutines doing file I/O long after the single read.
func resolveConfiguredWorkflowMode(launchRoot string, getenv func(string) string, environ []string) wsflowmode.ModeSpec {
	configOpts := wsconfig.Options{
		Env:        environ,
		ConfigHome: getenv(wsconfig.EnvConfigHome),
		CacheHome:  getenv(wsstate.EnvCacheHome),
	}
	if launchRoot != "" {
		// ProjectRoot keeps the launch root as given: the per-clone
		// project identity resolves subdirectories to their common root
		// itself, and keeping the spelling lets capture populate the same
		// identity-cache entries the connection's own config accessors
		// (anchored at this root) will hit. RepoRoot instead takes the
		// canonical worktree top level, the anchor RepoPath requires.
		configOpts.ProjectRoot = launchRoot
		configOpts.RepoRoot = canonicalWorkflowLaunchRoot(launchRoot)
	}
	configured, scope := "", wsflowmode.SourceScopeBuiltin
	if resolved, err := wsconfig.FreshWorkflowMode(configOpts, builtinConfigDefaults()[wsconfig.ItemWorkflowMode]); err == nil {
		configured, scope = resolved.Value, string(resolved.Scope)
	}
	spec, ok := wsflowmode.Get(wsflowmode.ModeID(configured))
	if !ok {
		spec, _ = wsflowmode.Get(wsflowmode.DefaultID())
	}
	isPlainFolder := launchRoot != "" && spec.RequiresGit && spec.FallbackMode != "" && wsstate.IsPlainFolder(environ, launchRoot)
	effective := wsflowmode.Resolve(configured, scope, isPlainFolder).EffectiveID
	if resolvedSpec, ok := wsflowmode.Get(effective); ok {
		return resolvedSpec
	}
	return defaultWorkflowModeSpec()
}

// canonicalWorkflowLaunchRoot maps a launch root inside a Git worktree
// subdir to the worktree's top level, so the repo-scope file at
// <toplevel>/.ws-workflow/config.json anchors correctly when the server
// was launched below the top level: the nearest ancestor carrying a .git
// entry (a directory for a normal checkout, a gitfile for a linked
// worktree or submodule) is the top level Git itself would report. A
// launch root that is already the top level (it carries .git itself) or
// has no .git ancestor (a plain folder, a missing root) is returned as
// given, preserving the caller's spelling — and with it the identity-
// cache keys the connection's own config accessors resolve under. The
// walk is symlink-resolved and in-process: capture must not spawn Git or
// churn the identity caches on a catalog hot path.
func canonicalWorkflowLaunchRoot(launchRoot string) string {
	if _, err := os.Lstat(filepath.Join(launchRoot, ".git")); err == nil {
		return launchRoot
	}
	root := launchRoot
	if evaluated, err := filepath.EvalSymlinks(launchRoot); err == nil {
		root = evaluated
	}
	for dir := filepath.Dir(root); ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		if parent := filepath.Dir(dir); parent == dir {
			return launchRoot
		}
	}
}
