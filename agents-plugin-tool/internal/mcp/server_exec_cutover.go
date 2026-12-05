package mcp

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/execjob"
)

// server_exec_cutover.go decides what a connection whose bound conversation
// launched under the exec cutover (its native shell tools removed in favour
// of the ws exec tools) lists and admits beyond the ordinary inventory.

// cutoverExecTools are the exec tools a cutover session lists. The legacy
// launch and reader names stay callable everywhere but are never listed.
var cutoverExecTools = []string{"exec.run", "exec.shell", "exec.stop", "exec.tail", "exec.list", "exec.write"}

// fsReadToolNames are the read-only fs.* tools offered to cutover sessions
// whose backend supplies this read surface.
var fsReadToolNames = []string{"fs.read", "fs.grep", "fs.list"}

// isFSReadTool reports whether name is one of the fs.* read tools.
func isFSReadTool(name string) bool { return slices.Contains(fsReadToolNames, name) }

var errNoFSReadTools = errors.New("this read tool requires a dashboard-hosted session with daemon file tools enabled; use your harness's file tools here")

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
	return canonicalName == "call" || canonicalName == "doc" || slices.Contains(descriptor.directTools, canonicalName) || s.cutoverListed(canonicalName) || (s.isRigStudioConnection() && rigStudioAllowsTool(canonicalName)) || (isDaemonControlTool(canonicalName) && s.daemonControlListedFor(canonicalName)) || (isConvTool(canonicalName) && s.convToolListedFor(canonicalName)) || (isExtChatTool(canonicalName) && s.extChatToolsListed())
}

func rigStudioAllowsTool(name string) bool {
	switch name {
	case "convention.read", "fs.read", "fs.list", "fs.grep", "fs.edit", "fs.write",
		"mailbox.send", "mailbox.recv", "mailbox.history", "mailbox.read", "mailbox.lookup_peers", "mailbox.workspace_peers", "mailbox.recipients":
		return true
	}
	if name == "compact" {
		return true
	}
	return isStudioTool(name)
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

// fsReadTools requires a trusted cutover binding to a backend that declares
// the daemon read tools, or a Rig Studio session (whose calls are confined to
// Record.Root). A non-Rig-Studio supplied session key cannot grant this surface.
func (s *Server) fsReadTools() bool {
	entry, _ := s.hostedSessionEntry()
	return s.fsReadToolsForRole(entry)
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

func (s *Server) fsReadToolsForArgs(args map[string]any) bool {
	return s.fsReadToolsForRole(s.sessionEntryForArgs(args))
}

func (s *Server) fsReadToolsForRole(entry sessionEntry) bool {
	if entry.companionRole == CompanionRoleRigStudio {
		if s.fileWrites != nil && s.fileWrites.CurrentAuthority != nil {
			return s.fileWrites.CurrentAuthority().Valid()
		}
		return true
	}
	if s.conversation == "" {
		return false
	}
	if s.fileWrites != nil && s.fileWrites.CurrentAuthority != nil {
		return s.fileWrites.CurrentAuthority().Valid() && s.lifecycleOf(s.agentAdmissionBackend()).ExecReadTools
	}
	return s.execCutover != "" && s.lifecycleOf(s.execCutover).ExecReadTools
}

// cutoverListed reports whether a tool permanentlyHiddenTool hides is
// listed on this connection anyway.
func (s *Server) cutoverListed(name string) bool {
	hostedEntry, _ := s.hostedSessionEntry()
	return s.cutoverListedForRole(name, hostedEntry)
}

func (s *Server) cutoverListedForRole(name string, entry sessionEntry) bool {
	switch {
	case isFSWriteTool(name):
		return s.fileWriteToolsForRole(entry)
	case isFSReadTool(name):
		return s.fsReadToolsForRole(entry)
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
