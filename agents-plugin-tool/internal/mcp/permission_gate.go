package mcp

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsfs"
)

// permission_gate.go enforces a spawned agent's authority on its ws tools.
// The runner puts the child's level in its attached ws-mcp's environment
// (wsagent.EnvPermissionLevel): a hosted HTTP session's hello env, or a
// stdio ws-mcp's process env; both reach getenv. Blank is no level, and
// workdir-write and full refuse nothing, so only read-only gates here.

// readOnlyRefusedTool reports a ws tool call of the agent loadout that
// changes the work directory, review ledger, or ticket board, which a
// read-only agent may not call. The sage gate and stamp write sage-review
// posture into a ticket, and reviewers must never write it. worktree.acquire
// provisions and resets a pooled checkout and worktree.release hard-resets
// one, so neither is a read-only call. mailbox.send and non-bootstrap
// review.marker reads stay allowed.
func readOnlyRefusedTool(name string, args map[string]any) bool {
	switch name {
	case "agent.grant", "agent.revoke", agentDecideApprovalTool, "git.commit", "tickets.create_empty", "tickets.acquire", "tickets.release", "tickets.close", "tickets.move", "review.stamp", "tickets.sage_gate", "tickets.sage_stamp", "worktree.acquire", "worktree.release":
		return true
	case "review.marker":
		return boolArgument(args["bootstrap"])
	}
	return false
}

// readOnlyAuthority reports whether this server's caller is a read-only
// worker, whose exec launches the allowlist gate restricts.
func (s *Server) readOnlyAuthority() bool {
	if s.fileWrites != nil && s.fileWrites.CurrentAuthority != nil {
		level := s.fileWrites.CurrentAuthority()
		return level != wsfs.AuthorityFull && level != wsfs.AuthorityWorkdirWrite
	}
	return wsagent.PermissionLevel(strings.TrimSpace(s.getenv(wsagent.EnvPermissionLevel))) == wsagent.PermissionReadOnly
}

// isNativeAuto consults only the daemon's live token binding.
func (s *Server) isNativeAuto() bool {
	return s != nil && s.approvalStrategy != nil && s.approvalStrategy() == string(wsagent.ApprovalStrategyNativeAuto)
}

// readOnlyChildSafeRefusal is shared by ws/do execution and its discovery
// surfaces. Non-code-mode ws/call retains its existing permission contract.
func (s *Server) readOnlyChildSafeRefusal(name string) string {
	// Pipeline admission checks live config before this ChildSafe gate. Keep
	// execution independent of the discovery memo.
	if name == wsagent.FSPipeTool && s.toolAllowed(wsagent.FSPipeTool) {
		return ""
	}
	// Isolated research is registered separately; its visibility and dispatch
	// still enforce provider and activation policy. Other backends retain the
	// native child-safe allowlist.
	if isWebResearchTool(name) && s.webResearchBackend() {
		return ""
	}
	if s.immutableReadOnlyWorker() {
		switch name {
		case "exec.run", "exec.shell", "exec.list", "exec.tail", "exec.stop":
			return ""
		}
	}
	// This exception is local to the authenticated executor. The keyed
	// gate still checks the supplied key before rewriting a board call.
	if (name == "whiteboard.update" || name == whiteboardExploreTool) && s.boardSidecarCaller(s.connectionSessionKey()) {
		if key, entry, found := s.connectionSessionEntry(); found {
			if _, ok := s.boardSidecarFor(key, entry); ok {
				return ""
			}
		}
	}
	if s.readOnlyAuthority() && !slices.Contains(wsagent.ChildSafeWSTools, name) &&
		!(isFSWriteTool(name) && s.scratchWritesAdmitted()) {
		// Only the opted-in hosted lead gets these two calls. Use the
		// connection identity here, never a key supplied to the inner call.
		if name == whiteboardExecuteTool || name == whiteboardExploreTool {
			if entry, found := s.hostedSessionEntry(); found && s.boardExecuteAllowed(s.hostedSessionKey(), entry) &&
				(s.fileWrites == nil || s.fileWrites.CurrentAuthority == nil || s.fileWrites.CurrentAuthority() == wsfs.AuthorityReadOnly) {
				return ""
			}
		}
		return name + ": permission denied: read-only ws/do calls require ChildSafeWSTools"
	}
	return ""
}

// immutableReadOnlyWorker shares the direct checked-exec authority distinction.
// Live leads and workers whose authority changed must never inherit this exemption.
func (s *Server) immutableReadOnlyWorker() bool {
	return s.fileWrites != nil && !s.fileWrites.LiveAuthority &&
		s.fileWrites.Authority == wsfs.AuthorityReadOnly &&
		s.fileWrites.AuthorityForCall() == wsfs.AuthorityReadOnly
}

// readOnlyRefusedExecForm reports an exec launch form a read-only worker
// may not use: exec.spawn, mixed shell argument families, and caller-selected
// shells. Shell-free legacy calls use the same checked launch as cmd calls.
func readOnlyRefusedExecForm(tool string, args map[string]any) bool {
	switch tool {
	case "exec.spawn":
		return true
	case "exec.shell":
		_, refusal := execShellFamily(args)
		shell, present := args["shell"]
		return refusal != "" || present && shell != ""
	}
	return false
}

func (s *Server) refuseBoundReadOnlyExec(tool string) bool {
	switch tool {
	case "exec.run", "exec.locked", "exec.shell", "exec.spawn", "exec.write":
	default:
		return false
	}
	if s.conversation == "" || !s.readOnlyAuthority() {
		return false
	}
	// An active immutable read-only worker gets daemon-side read-only allowlist
	// exec parity (exec.run and shell-free exec.shell checked by execjob;
	// unchecked forms refused by readOnlyRefusedExecForm). Read-only
	// leads (LiveAuthority) and downgraded/revoked workers stay fail-closed.
	if s.immutableReadOnlyWorker() {
		return false
	}
	backend := s.execCutover
	if backend == "" {
		backend = s.agentAdmissionBackend()
	}
	return s.lifecycleOf(backend).ReadOnlyNoExec
}

// permissionRefusal is why this server refuses tool for its permission
// level, "" when it does not.
func (s *Server) permissionRefusal(tool string, args map[string]any) string {
	// Discovery and dispatch both ask here, so neither shows nor runs an
	// approval answer for a connection that may not give one.
	if refusal := s.agentApprovalAccessRefusal(tool); refusal != "" {
		return refusal
	}
	if !s.readOnlyAuthority() {
		return ""
	}
	if tool == "exec.shell" || tool == "exec.run" {
		if _, present := args["profile"]; present {
			return fmt.Sprintf("%s: permission denied: remote execution requires write authority (read-only session)", tool)
		}
	}
	level := strings.TrimSpace(s.getenv(wsagent.EnvPermissionLevel))
	if s.refuseBoundReadOnlyExec(tool) {
		return fmt.Sprintf("%s: permission denied: this read-only session cannot start or send input to an exec job", tool)
	}
	if readOnlyRefusedExecForm(tool, args) {
		if tool == "exec.shell" {
			if _, refusal := execShellFamily(args); refusal != "" {
				return fmt.Sprintf("%s: permission denied: %s", tool, refusal)
			}
		}
		return fmt.Sprintf("%s: permission denied: this agent runs at authority %s, which the session that spawned it chose, and %s launches a command in a form that is not checked. Read-only exec.shell requires cmd (not legacy command), without a custom shell. Use exec.run (exe and args) or exec.shell (cmd) with a read command such as git log or rg.", tool, level, tool)
	}
	if !readOnlyRefusedTool(tool, args) {
		return ""
	}
	return fmt.Sprintf("%s: permission denied: this agent runs at authority %s, which the session that spawned it chose, and %s changes the work directory, review ledger, or ticket board. Do the read-only part of the task and put the change you would make in your report.", tool, level, tool)
}
