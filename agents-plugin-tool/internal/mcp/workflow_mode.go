package mcp

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// workflow_mode.go captures one workflow mode per connection at construction
// and enforces it on every discovery and dispatch surface. The capture is
// immutable: later config edits never change a live connection (a new
// connection re-captures). Manual rendering and worker-profile wiring read
// the same captured spec through workflowMode instead of resolving again.

// workflowMode returns the connection's captured mode spec. The stored spec
// is never mutated after construction; the registry copy is returned so a
// caller cannot mutate shared slices through it either.
func (s *Server) workflowMode() wsflowmode.ModeSpec {
	if spec, ok := wsflowmode.Get(s.workflowModeSpec.ID); ok {
		return spec
	}
	spec, _ := wsflowmode.Get(wsflowmode.DefaultID())
	return spec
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
	return fmt.Sprintf("%s is unavailable in %s mode: software-workflow tools are hidden in this mode. Reconnect in wsflow mode (set workflow.mode to wsflow, for example with config.tune, and start a new session) to use it.", canonical, spec.ID)
}

// defaultWorkflowModeSpec is the legacy wsflow spec every unpinned
// daemon-hosted connection keeps until a trusted pin supersedes it.
func defaultWorkflowModeSpec() wsflowmode.ModeSpec {
	spec, _ := wsflowmode.Get(wsflowmode.DefaultID())
	return spec
}

// captureWorkflowMode resolves the one mode a new connection carries.
//
//   - An explicit ServerOptions.WorkflowMode is a trusted pin: a valid id
//     wins verbatim on every surface, hosted or standalone, with no
//     plain-folder fallback. An invalid id keeps the legacy default.
//   - An unpinned authenticated hosted connection (token-bound
//     Conversation), any daemon-hosted server (Live set), and a worker
//     connection (its session key in the caller environment) always keep
//     the default: mode pinning travels with the trusted launch that
//     creates them, never with a later config read. Synthetic hosted
//     renders pass an explicit default from hostedRenderServer.
//   - Otherwise the server stands alone (stdio or a test server): resolve
//     workflow.mode once through the scoped resolver anchored at the
//     launch root, then apply the registry plain-folder fallback. No
//     session scope participates — no session exists at construction.
func captureWorkflowMode(opts ServerOptions, getenv func(string) string, environ []string) wsflowmode.ModeSpec {
	if opts.WorkflowMode != "" {
		if spec, ok := wsflowmode.Get(opts.WorkflowMode); ok {
			return spec
		}
		return defaultWorkflowModeSpec()
	}
	if opts.Conversation != "" || opts.Live != nil || strings.TrimSpace(getenv(wsagent.EnvAgentSessionKey)) != "" {
		return defaultWorkflowModeSpec()
	}

	launchRoot := ""
	if root := filepath.Clean(opts.Root); root != "." && root != "" {
		launchRoot = root
	}
	if launchRoot != "" && !filepath.IsAbs(launchRoot) {
		if opts.Env != nil {
			// A relative root names the caller process's directory, which
			// a snapshot environment cannot reproduce; never ground the
			// probe in this process's cwd.
			launchRoot = ""
		} else if abs, err := filepath.Abs(launchRoot); err == nil {
			launchRoot = abs
		} else {
			launchRoot = ""
		}
	}
	if opts.Root == "." || opts.Root == "" {
		// The launch root is this process's working directory (the
		// NewServer(".") shape). Ground it only for a server describing
		// its own process; a snapshot environment belongs to another
		// process whose cwd is unknowable here.
		if opts.Env == nil {
			if cwd, err := filepath.Abs("."); err == nil {
				launchRoot = cwd
			}
		}
	}

	configured, scope := "", wsflowmode.SourceScopeBuiltin
	resolverOpts := wsconfig.Options{
		Env:        environ,
		ConfigHome: getenv(wsconfig.EnvConfigHome),
		CacheHome:  getenv(wsstate.EnvCacheHome),
	}
	if launchRoot != "" {
		resolverOpts.RepoRoot = launchRoot
	}
	resolver := wsconfig.NewResolver(resolverOpts, builtinConfigDefaults(), nil, nil)
	if resolved, err := resolver.Get("", wsconfig.ItemWorkflowMode); err == nil {
		configured, scope = resolved.Value, string(resolved.Scope)
	}
	isPlainFolder := launchRoot != "" && convPeekPlainFolder(launchRoot)
	effective := wsflowmode.Resolve(configured, scope, isPlainFolder).EffectiveID
	if spec, ok := wsflowmode.Get(effective); ok {
		return spec
	}
	return defaultWorkflowModeSpec()
}
