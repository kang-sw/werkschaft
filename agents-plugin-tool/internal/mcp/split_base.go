package mcp

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsfspipe"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

// Split-base guard: when a session's recorded launch cwd differs from its
// root, a relative or omitted-base fs.*/local exec.* call would silently
// resolve against one base while the caller likely means the other. The
// guard refuses those shapes pre-handler with both bases named; absolute
// retries and every excluded surface keep their existing resolution. An
// unknown or empty cwd fails open (no split is proven). This file only
// decides reachability at dispatch; it never changes how a passing call
// resolves its path or working directory.

// splitBaseRetryKind names the argument an absolute retry must set.
type splitBaseRetryKind int

const (
	splitBaseRetryPath splitBaseRetryKind = iota
	splitBaseRetryCwd
	splitBaseRetryWorkingDir
)

// splitBaseShape is the guard's verdict on one call's argument shape,
// decided without touching the filesystem.
type splitBaseShape struct {
	candidate bool
	retry     splitBaseRetryKind
}

const (
	splitBaseArgOmitted = iota
	splitBaseArgString
	splitBaseArgMalformed
	// splitBaseArgUnknown marks a doUnknown sentinel (ws/do static
	// preflight): the value exists statically but is only known at
	// runtime, so it proves neither omission nor a literal shape.
	// Sentinels are recognized only as typed in-process values (the
	// dispatchOptions guard view, or a direct Go caller); JSON decoding
	// never yields one, so an empty object arriving from JSON is
	// malformed, never unknown.
	splitBaseArgUnknown
)

// splitBaseStringArg reads one argument defensively: the guard runs before
// schema validation, so a non-string value is malformed (fail open to the
// schema/handler error), never a panic and never proof of absoluteness.
// A doUnknown sentinel (ws/do static preflight, carried in-process via
// dispatchOptions) is reported distinctly: it proves neither a literal
// value nor an omission, so omission-shaped rules must defer to the
// runtime guard. A sentinel-shaped value decoded from JSON (an empty
// object) is malformed here, never unknown.
func splitBaseStringArg(args map[string]any, key string) (string, int) {
	raw, present := args[key]
	if !present || raw == nil {
		return "", splitBaseArgOmitted
	}
	if _, unknown := raw.(doUnknown); unknown {
		return "", splitBaseArgUnknown
	}
	value, ok := raw.(string)
	if !ok {
		return "", splitBaseArgMalformed
	}
	return value, splitBaseArgString
}

// splitBaseShapeFor reports whether tool+args have a refused shape under a
// split session. Excluded tools (git.*, tickets.*, agent.spawn*, the exec
// readers, and every other tool) never produce a candidate.
func splitBaseShapeFor(tool string, args map[string]any) splitBaseShape {
	switch tool {
	case "fs.read", "fs.list", "fs.grep", "fs.write", "fs.edit":
		value, state := splitBaseStringArg(args, "path")
		if state != splitBaseArgString || strings.TrimSpace(value) == "" || filepath.IsAbs(value) {
			return splitBaseShape{}
		}
		return splitBaseShape{candidate: true, retry: splitBaseRetryPath}
	case "fs.glob", "code.symbols":
		value, state := splitBaseStringArg(args, "path")
		if state == splitBaseArgMalformed || state == splitBaseArgUnknown {
			// Unknown is not omitted: a dynamic script may supply an
			// absolute path at runtime, where the same guard applies.
			return splitBaseShape{}
		}
		// An omitted glob or code.symbols path defaults to "." at the handler, so omission
		// is itself a refused shape here.
		if state == splitBaseArgOmitted || strings.TrimSpace(value) == "" || !filepath.IsAbs(value) {
			return splitBaseShape{candidate: true, retry: splitBaseRetryPath}
		}
		return splitBaseShape{}
	case wsagent.FSPipeTool:
		value, state := splitBaseStringArg(args, "cwd")
		if state == splitBaseArgUnknown || state == splitBaseArgMalformed {
			return splitBaseShape{}
		}
		if state == splitBaseArgString && filepath.IsAbs(wsfspipe.NativePath(value)) {
			return splitBaseShape{}
		}
		return splitBaseShape{candidate: true, retry: splitBaseRetryCwd}
	case "exec.shell", "exec.run", "exec.locked", "exec.spawn":
		return splitBaseExecShapeFor(tool, args)
	}
	return splitBaseShape{}
}

func splitBaseExecShapeFor(tool string, args map[string]any) splitBaseShape {
	key, retry := "cwd", splitBaseRetryCwd
	switch tool {
	case "exec.spawn":
		key, retry = "working_dir", splitBaseRetryWorkingDir
	case "exec.shell":
		// Mirror the runtime's effective working directory: the legacy
		// form resolves working_dir, the current form resolves cwd. A
		// mixed form is refused by the permission/schema gates, so the
		// guard fails open and lets that refusal stand.
		family, refusal := execShellFamily(args)
		if refusal != "" {
			return splitBaseShape{}
		}
		if family.legacy {
			key, retry = "working_dir", splitBaseRetryWorkingDir
		}
	}
	value, state := splitBaseStringArg(args, key)
	if state == splitBaseArgMalformed || state == splitBaseArgUnknown {
		// Malformed fails open to schema/handler validation; unknown
		// (ws/do static preflight) is enforced by the runtime guard on
		// the actual value.
		return splitBaseShape{}
	}
	if state == splitBaseArgString && strings.TrimSpace(value) != "" && filepath.IsAbs(value) {
		return splitBaseShape{}
	}
	// The working-directory shape is proven bad (omitted, empty, or a
	// relative literal). A proven remote exclusion, or an unproven one
	// whose dynamic profile/mode may prove exclusion at runtime, defers
	// to the runtime guard instead of refusing here.
	if splitBaseRemoteExcluded(tool, args) || splitBaseExclusionUnproven(tool, args) {
		return splitBaseShape{}
	}
	return splitBaseShape{candidate: true, retry: retry}
}

// splitBaseDirectGuardArguments returns a guard-only view of a direct or
// ws/call-boundary call. The name-only precheck (tool_arguments.go) does not
// validate types, and two handlers read an optional working-directory
// argument with a comma-ok type assertion: a non-string fs.glob or code.symbols path becomes
// "" and then "." (server_fs.go), and a non-string exec cwd/working_dir
// becomes "" and defaults to the session root (server_exec_hosted.go). A
// malformed value at one of those effective-omission keys must not bypass
// the guard, so the view rewrites exactly that key to ""; the helper then
// sees the same shape the handler would act on (omitted/empty) and applies
// its existing remote-exclusion proof unchanged. The caller's argument map
// is never modified, required fs.* paths keep their handler error, and
// profile/mode values are untouched, so a malformed profile still proves no
// remote exclusion. This runs only on the direct/ws.call boundary (see
// dispatchOptions.splitGuardView): ws/do keeps its strict validation and
// doUnknown sentinels (which splitBaseStringArg reports as unknown, never
// malformed, so they are not rewritten here either).
func splitBaseDirectGuardArguments(tool string, args map[string]any) map[string]any {
	if args == nil {
		return args
	}
	key := ""
	switch tool {
	case "fs.glob", "code.symbols":
		key = "path"
	case "exec.run", "exec.locked":
		key = "cwd"
	case "exec.spawn":
		key = "working_dir"
	case "exec.shell":
		family, refusal := execShellFamily(args)
		if refusal != "" {
			return args
		}
		key = "cwd"
		if family.legacy {
			key = "working_dir"
		}
	default:
		return args
	}
	if _, state := splitBaseStringArg(args, key); state != splitBaseArgMalformed {
		return args
	}
	view := make(map[string]any, len(args))
	for name, value := range args {
		view[name] = value
	}
	view[key] = ""
	return view
}

// splitBaseExclusionUnproven reports a remote exclusion that static
// preflight cannot prove either way: a dynamic (doUnknown) profile that
// may select a remote profile at runtime, or a proven remote profile
// whose exec.locked mode is dynamic and may be "run" (excluded) rather
// than "hold" (local). A proven hold mode stays guarded regardless of
// profile. Literal malformed values prove nothing new and keep the
// existing fail-to-guard behavior.
func splitBaseExclusionUnproven(tool string, args map[string]any) bool {
	if tool == "exec.spawn" {
		return false
	}
	profile, pState := splitBaseStringArg(args, "profile")
	if pState == splitBaseArgUnknown {
		if tool == "exec.locked" {
			if mode, mState := splitBaseStringArg(args, "mode"); mState == splitBaseArgString && mode == wslockremote.ModeHold {
				return false
			}
		}
		return true
	}
	if tool == "exec.locked" && pState == splitBaseArgString && profile != "" {
		_, mState := splitBaseStringArg(args, "mode")
		return mState == splitBaseArgUnknown
	}
	return false
}

// splitBaseRemoteExcluded reports a positively proven remote execution:
// a non-empty string profile selecting remote mode. For exec.locked the
// mode must be absent (the run default) or "run"; hold mode executes
// locally and stays guarded. A malformed profile or mode proves nothing,
// so the local guard applies instead of granting the exclusion.
func splitBaseRemoteExcluded(tool string, args map[string]any) bool {
	if tool == "exec.spawn" {
		return false
	}
	profile, state := splitBaseStringArg(args, "profile")
	if state != splitBaseArgString || profile == "" {
		return false
	}
	if tool != "exec.locked" {
		return true
	}
	mode, mState := splitBaseStringArg(args, "mode")
	if mState == splitBaseArgOmitted {
		return true
	}
	return mState == splitBaseArgString && mode == wslockremote.ModeRun
}

// splitBaseIsSplit is the canonical predicate: split when cwd is known and
// does not name the same directory as root. Lexically equal clean paths
// short-circuit without filesystem I/O; otherwise both sides are
// canonicalized with EvalSymlinks (Clean fallback) and compared with
// pathsEqual (Windows case-insensitive, slash-normalized).
func splitBaseIsSplit(root, cwd string) bool {
	if strings.TrimSpace(root) == "" || strings.TrimSpace(cwd) == "" {
		return false
	}
	cleanRoot, cleanCwd := filepath.Clean(root), filepath.Clean(cwd)
	if pathsEqual(cleanRoot, cleanCwd) {
		return false
	}
	return !pathsEqual(splitBaseCanon(cleanRoot), splitBaseCanon(cleanCwd))
}

func splitBaseCanon(clean string) string {
	if resolved, err := filepath.EvalSymlinks(clean); err == nil && resolved != "" {
		return resolved
	}
	return clean
}

// splitBaseConnectionCwd is the connection-bound cwd: the trusted
// FileWriteSession binding first, then the daemon-accepted /mcp hello cwd.
// Both are launch facts supplied by the daemon, never tool arguments.
func (s *Server) splitBaseConnectionCwd() string {
	if s.fileWrites != nil && strings.TrimSpace(s.fileWrites.Cwd) != "" {
		return s.fileWrites.Cwd
	}
	return s.connectionCwd
}

// splitBaseRoots resolves the guard's (root, cwd) for the real caller. The
// connection sources (FileWriteSession / hello cwd) apply only when the
// caller key is the connection's own session, or when the call is keyless
// on an authenticated/bound connection; every other known caller uses its
// key record (entry). An explicit key that does not resolve fails open:
// no connection fallback is taken on an unknown key.
func (s *Server) splitBaseRoots(callerKey string, entry sessionEntry, found bool) (root, cwd string, ok bool) {
	key := strings.TrimSpace(callerKey)
	connCwd := s.splitBaseConnectionCwd()
	if found {
		root, cwd = entry.root, entry.cwd
		if connKey := strings.TrimSpace(s.connectionSessionKey()); connKey != "" && key == connKey && strings.TrimSpace(connCwd) != "" {
			cwd = connCwd
		}
		return root, cwd, true
	}
	if key != "" {
		return "", "", false
	}
	if strings.TrimSpace(connCwd) == "" && s.conversation == "" && s.fileWrites == nil {
		return "", "", false
	}
	root = s.root
	if s.fileWrites != nil && s.fileWrites.Root != "" {
		root = s.fileWrites.Root
	}
	cwd = connCwd
	if connKey := strings.TrimSpace(s.connectionSessionKey()); connKey != "" {
		if connEntry, foundConn := s.lookupSession(connKey); foundConn {
			if s.fileWrites == nil || s.fileWrites.Root == "" {
				root = connEntry.root
			}
			if strings.TrimSpace(cwd) == "" {
				cwd = connEntry.cwd
			}
		}
	}
	return root, cwd, true
}

func (s *Server) splitBaseRigStudioExcluded(callerKey string, entry sessionEntry, found bool) bool {
	if found && entry.companionRole == CompanionRoleRigStudio {
		return true
	}
	if found && strings.TrimSpace(callerKey) != "" && strings.TrimSpace(callerKey) == strings.TrimSpace(s.hostedSessionKey()) {
		// The already-resolved caller is the hosted session itself, so the
		// entry above is the hosted entry: a non-Rig result there settles
		// the hosted pack binding without a second key read on every
		// candidate fs read.
		return false
	}
	// Unknown/keyless and non-matching callers keep the hosted lookup: a
	// hosted Rig Studio connection's pack binding still excludes its reads.
	hosted, ok := s.hostedSessionEntry()
	return ok && hosted.companionRole == CompanionRoleRigStudio
}

// splitBaseRefusalText returns the exact refusal text for a guarded call
// under a split session, or "" when the call may proceed. Both bases are
// substituted verbatim (unnormalized) so the caller can recover both from
// the message alone in one turn.
func (s *Server) splitBaseRefusalText(tool string, args map[string]any, callerKey string, entry sessionEntry, found bool) string {
	shape := splitBaseShapeFor(tool, args)
	if !shape.candidate {
		return ""
	}
	switch tool {
	case "fs.read", "fs.list", "fs.grep", "fs.glob", "code.symbols":
		// Rig Studio pack reads resolve against the single pack root.
		if s.splitBaseRigStudioExcluded(callerKey, entry, found) {
			return ""
		}
	}
	// A pipe's optional supplied key cannot select a different split base on
	// an authenticated or launch-bound connection, including static preflight.
	if tool == wsagent.FSPipeTool && (s.conversation != "" || s.fileWrites != nil || s.connectionSessionKey() != "") {
		callerKey = s.connectionSessionKey()
		entry, found = s.lookupSession(callerKey)
	}
	root, cwd, ok := s.splitBaseRoots(callerKey, entry, found)
	if !ok || !splitBaseIsSplit(root, cwd) {
		// The Row 67 split check passed; only a relative write under a
		// foreign key can still be misdirected.
		if tool == "fs.write" || tool == "fs.edit" {
			return s.splitBaseForeignWriteText(tool, callerKey, entry, found)
		}
		return ""
	}
	action := "Retry with an explicit absolute path."
	switch shape.retry {
	case splitBaseRetryCwd:
		action = "Retry with an explicit absolute cwd."
	case splitBaseRetryWorkingDir:
		action = "Retry with an explicit absolute working_dir."
	}
	return fmt.Sprintf("%s: refused in a split session (the session root and cwd differ)\nsession root: %s\ncwd: %s\n%s", tool, root, cwd, action)
}

// splitBaseWriteBase is the base a relative fs.write/fs.edit resolves
// against: the connection's FileWriteSession Cwd, falling back to its Root
// (mirrors wsfs.Files.ResolvePath). "" when no write binding exists.
func (s *Server) splitBaseWriteBase() string {
	if s.fileWrites == nil {
		return ""
	}
	if strings.TrimSpace(s.fileWrites.Cwd) != "" {
		return s.fileWrites.Cwd
	}
	return s.fileWrites.Root
}

// splitBaseForeignWriteText refuses a relative fs.write/fs.edit whose known
// foreign session_key names a root other than the connection's effective
// write base: callFSWrite resolves relative paths against the connection
// binding, never the key's root, so the write would land in the wrong
// worktree. The connection's own key keeps the Row 67 connection-cwd check
// alone; an unknown key, a missing write base, and Rig Studio writes (whose
// Root/Cwd callFSWrite confines to the pack root) fail open. Only bases
// that differ lexically reach splitBaseCanon's filesystem access.
func (s *Server) splitBaseForeignWriteText(tool, callerKey string, entry sessionEntry, found bool) string {
	key := strings.TrimSpace(callerKey)
	if !found || key == "" {
		return ""
	}
	if connKey := strings.TrimSpace(s.connectionSessionKey()); connKey != "" && key == connKey {
		return ""
	}
	base := s.splitBaseWriteBase()
	if !splitBaseIsSplit(entry.root, base) {
		return ""
	}
	if s.splitBaseRigStudioExcluded(callerKey, entry, found) {
		return ""
	}
	return fmt.Sprintf("%s: refused for a foreign session_key (a relative path resolves against this connection's write base, not the session root)\nsession root: %s\nwrite base: %s\nRetry with an explicit absolute path.", tool, entry.root, base)
}

// splitBaseRefusalResponse builds the refusal reply and stamps the exact
// refusal text on the response marker, so an in-process formatting layer
// (ws/do) can surface the text verbatim instead of re-deriving it.
func splitBaseRefusalResponse(id json.RawMessage, text string) response {
	resp := toolErrorTextResponse(id, text)
	resp.splitBaseRefusal = text
	return resp
}
