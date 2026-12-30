package mcp

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsagent"
)

// server_exec_cutover.go decides what a connection whose bound conversation
// launched under the exec cutover (its native shell tools removed in favour
// of the ws exec tools) lists and admits beyond the ordinary inventory.

// cutoverExecTools are the exec tools a cutover session lists. The legacy
// launch and reader names stay callable everywhere but are never listed.
var cutoverExecTools = []string{"exec.locked", "exec.run", "exec.shell", "exec.stop", "exec.tail", "exec.list", "exec.write"}

// fsReadToolNames are the read-only fs.* tools, plus code.symbols, offered to
// cutover sessions whose backend supplies this read surface.
var fsReadToolNames = []string{"fs.read", "fs.grep", "fs.list", "fs.glob", "code.symbols"}

// isFSReadTool reports whether name is one of the fs.* read tools or code.symbols.
func isFSReadTool(name string) bool { return slices.Contains(fsReadToolNames, name) }

var errNoFSReadTools = errors.New("direct file reads require a dashboard-hosted session with daemon read tools enabled; use ws/do on a code-mode connection or your harness's file tools")

// execToolsListed reports whether this connection lists the exec tools: a
// trusted binding to a conversation that launched under the cutover, on a
// daemon that runs hosted exec jobs (or a daemon-side lead manual render for
// a cutover session).
func (s *Server) execToolsListed() bool {
	return (s.hostedExec() || s.connectionDescriptor().leadRender) && s.execCutover != ""
}

// isDirectTool reports whether canonicalName is listed directly in tools/list
// when descriptor.directTools restricts discovery. Cutover-listed tools and
// opt-in conv.* tools are always direct so directTools does not silently strip
// them behind call.
func (s *Server) isDirectTool(descriptor connectionDescriptor, canonicalName string) bool {
	if projection, enforce := s.connectionPrepareListing(); enforce {
		return projection.directNames[canonicalName]
	}
	if canonicalName == wsagent.FSPipeTool {
		return s.fsPipeListed()
	}
	if s.routerExplore {
		return s.routerTool(canonicalName)
	}
	// Executor profiles omit do/call. A restricted direct list must still
	// expose their admitted tools. filteredTools checks live authority.
	if isBoardSidecarTool(canonicalName) && s.boardSidecarCaller(s.connectionSessionKey()) {
		if key, entry, ok := s.connectionSessionEntry(); ok {
			if _, ok := s.boardSidecarFor(key, entry); ok {
				return true
			}
		}
	}
	if isBoardExplorerTool(canonicalName) && s.isCodeModeTier0Tool(canonicalName) {
		return true
	}
	return (canonicalName == computerUseTool && s.computerUseToolsListed()) || canonicalName == "call" || canonicalName == "doc" || canonicalName == "prepare" || slices.Contains(descriptor.directTools, canonicalName) || s.cutoverListed(canonicalName) || (s.isRigStudioConnection() && rigStudioAllowsTool(canonicalName)) || (isDaemonControlTool(canonicalName) && s.daemonControlListedFor(canonicalName)) || (isConvTool(canonicalName) && s.convToolListedFor(canonicalName)) || (isExtChatTool(canonicalName) && s.extChatToolsListed())
}

func rigStudioAllowsTool(name string) bool {
	return slices.Contains(wsagent.RigStudioToolset, name)
}

// hostedSessionEntry resolves the trusted connection binding's session, never
// a caller-supplied key.
func (s *Server) hostedSessionEntry() (sessionEntry, bool) {
	key := s.hostedSessionKey()
	if key == "" {
		return sessionEntry{}, false
	}
	return s.lookupSession(key)
}

func (s *Server) isRigStudioConnection() bool {
	entry, ok := s.hostedSessionEntry()
	return ok && entry.companionRole == CompanionRoleRigStudio
}

// rigStudioKeyRefusal pins a Rig Studio connection to its own binding: a
// supplied session_key naming any other session cannot switch role or root.
func (s *Server) rigStudioKeyRefusal(name string, args map[string]any) string {
	if !s.isRigStudioConnection() {
		return ""
	}
	raw, present := args["session_key"]
	if !present || raw == nil {
		return ""
	}
	key, ok := raw.(string)
	if ok && (strings.TrimSpace(key) == "" || key == s.hostedSessionKey()) {
		return ""
	}
	return fmt.Sprintf("%s: session_key does not match this Rig Studio connection; omit it", name)
}

// fsReadTools is the direct projection: a trusted daemon-read or native-tool
// removal binding, or a Rig Studio session confined to Record.Root. A
// non-Rig-Studio supplied session key cannot grant this surface.
func (s *Server) fsReadTools() bool {
	entry, _ := s.hostedSessionEntry()
	return s.fsReadDirectForRole(entry)
}

func (s *Server) sessionEntryForArgs(args map[string]any) sessionEntry {
	if entry, ok := s.hostedSessionEntry(); ok && entry.companionRole == CompanionRoleRigStudio {
		return entry
	}
	key, _ := args["session_key"].(string)
	if strings.TrimSpace(key) == "" {
		key = s.hostedSessionKey()
	}
	if strings.TrimSpace(key) != "" {
		if entry, ok := s.lookupSession(key); ok {
			return entry
		}
	}
	return sessionEntry{}
}

// fsReadDirectForRole keeps direct reads tied to native-tool removal or a
// daemon-only binding. Per-call write authority must never promote reads.
// A future FS-cutover launch declaration joins this projection here.
func (s *Server) fsReadDirectForRole(entry sessionEntry) bool {
	if s.routerExplore {
		return s.routerBoard == nil && s.routerExploreActive()
	}
	if entry.companionRole == CompanionRoleRigStudio {
		if s.fileWrites != nil && s.fileWrites.CurrentAuthority != nil {
			return s.fileWrites.CurrentAuthority().Valid()
		}
		return true
	}
	if s.conversation == "" {
		return false
	}
	if s.nativeReadsRemoved {
		return true
	}
	if s.fileWrites != nil && s.fileWrites.CurrentAuthority != nil {
		return s.fileWrites.CurrentAuthority().Valid() && s.lifecycleOf(s.agentAdmissionBackend()).ExecReadTools
	}
	return s.execCutover != "" && s.lifecycleOf(s.execCutover).ExecReadTools
}

// fsReadInnerForRole admits batching without duplicating native read schemas.
// The connection, rather than a supplied session key, grants this surface.
func (s *Server) fsReadInnerForRole(entry sessionEntry) bool {
	return s.fsReadDirectForRole(entry) || s.conversation != "" && s.codeModeEnabled()
}

// cutoverListed reports whether a tool permanentlyHiddenTool hides is
// listed on this connection anyway.
func (s *Server) cutoverListed(name string) bool {
	hostedEntry, _ := s.hostedSessionEntry()
	return s.cutoverListedForRole(name, hostedEntry)
}

func (s *Server) cutoverListedForRole(name string, entry sessionEntry) bool {
	if !s.toolSchemaVisible(name) {
		return false
	}
	switch {
	case isFSWriteTool(name):
		return s.fileWriteToolsForRole(entry)
	case isFSReadTool(name):
		return s.fsReadDirectForRole(entry)
	case isWebFetchTool(name):
		return s.webFetchTools()
	case isWebResearchTool(name):
		return s.webResearchToolsForRole(entry)
	case slices.Contains(cutoverExecTools, name):
		return s.execToolsListed() && !s.refuseBoundReadOnlyExec(name)
	}
	return false
}

// worktreeExecFence reserves worktree target for a release or removal
// against exec jobs: the daemon's hosted jobs (execjob.Hosted.FenceRoot)
// and this process's file-backed legacy jobs (execjob.FenceLegacyRoot),
// each under one lock with its own admission.
func (s *Server) worktreeExecFence(target string) (func(), error) {
	return s.worktreeExecFenceAs(target, execjob.FenceReleasing)
}

// worktreeAcquireExecFence is worktreeExecFence for worktree.acquire's
// claim: a launch it refuses is told the worktree is being acquired.
func (s *Server) worktreeAcquireExecFence(target string) (func(), error) {
	return s.worktreeExecFenceAs(target, execjob.FenceAcquiring)
}

// worktreeExecFenceAs is worktreeExecFence whose refusal of a new launch
// names reason.
func (s *Server) worktreeExecFenceAs(target, reason string) (func(), error) {
	unfenceLegacy, err := execjob.FenceLegacyRootAs(target, reason)
	if err != nil {
		return nil, err
	}
	unfenceHosted, err := s.execJobs().FenceRootAs(target, reason)
	if err != nil {
		unfenceLegacy()
		return nil, err
	}
	return func() {
		unfenceHosted()
		unfenceLegacy()
	}, nil
}
