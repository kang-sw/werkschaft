package wsagent

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// RigStudioPermissionMode refuses adapters without native per-write approval.
// Pi has no native approval transport; claude, agy, codex, and werk all support it.
func (r *Runner) RigStudioPermissionMode(backend string) (string, error) {
	reg, ok := r.opts.Backends[backend]
	if ok && reg.Catalog != nil && reg.Permission.RigStudioMode != "" {
		caps := reg.Catalog.Resolve(RoleLead, "")
		if caps.Grade(ItemApproval) == GradeNative {
			return reg.Permission.RigStudioMode, nil
		}
	}
	return "", fmt.Errorf("rig-studio requires native per-write approval and file tools; %s is unsupported; choose claude, agy, codex, or werk", backend)
}

// RigStudioPreapprovedTools are the ws tools a Rig Studio harness
// runs without a per-call approval prompt.
var RigStudioPreapprovedTools = []string{"do", "doc", "convention.read", "studio.std_list", "studio.std_read", "studio.inspect", "studio.capture", "studio.view_attachment", "mailbox.send", "mailbox.recv", "mailbox.history", "mailbox.read", "mailbox.lookup_peers", "mailbox.workspace_peers", "mailbox.recipients", "compact", "agenda.set", "agenda.clear", "agenda.list", "todo.add", "todo.check", "todo.erase", "todo.clear", "todo.list", "todo.read", "todo.reorder", "workflow_state", "session.call_user"}

// RigStudioToolset names the ws tools a Rig Studio session lists. A held
// process whose MCP binding predates this list is recycled at attach.
var RigStudioToolset = []string{
	"do", "doc", "convention.read", "fs.read", "fs.list", "fs.grep", "fs.glob", "fs.edit", "fs.write",
	"studio.std_list", "studio.std_read", "studio.unpack", "studio.materialize", "studio.inspect", "studio.capture", "studio.view_attachment", "studio.preview", "studio.file_delete", "studio.file_rename",
	"mailbox.send", "mailbox.recv", "mailbox.history", "mailbox.read", "mailbox.lookup_peers", "mailbox.workspace_peers", "mailbox.recipients",
	"compact", "agenda.set", "agenda.clear", "agenda.list", "todo.add", "todo.check", "todo.erase", "todo.clear", "todo.list", "todo.read", "todo.reorder", "workflow_state", "session.call_user",
}

func rigStudioWSMCPTool(tool string) (canonical string, write, ok bool) {
	name := strings.ToLower(strings.TrimSpace(tool))
	switch {
	case strings.HasPrefix(name, ReservedMCPServer+"/"):
		name = strings.TrimPrefix(name, ReservedMCPServer+"/")
	case strings.HasPrefix(name, "wsflow/"):
		name = strings.TrimPrefix(name, "wsflow/")
	case strings.HasPrefix(name, "mcp__"+ReservedMCPServer+"__"):
		rest := strings.TrimPrefix(name, "mcp__"+ReservedMCPServer+"__")
		if rest == "" || strings.Contains(rest, "__") {
			return "", false, false
		}
		name = rest
	case strings.HasPrefix(name, "mcp__wsflow__"):
		rest := strings.TrimPrefix(name, "mcp__wsflow__")
		if rest == "" || strings.Contains(rest, "__") {
			return "", false, false
		}
		name = rest
	case strings.HasPrefix(name, "mcp_"+ReservedMCPServer+"_"):
		name = strings.TrimPrefix(name, "mcp_"+ReservedMCPServer+"_")
	case strings.HasPrefix(name, "mcp_wsflow_"):
		name = strings.TrimPrefix(name, "mcp_wsflow_")
	}
	for _, tool := range RigStudioPreapprovedTools {
		if name == tool || name == strings.ReplaceAll(tool, ".", "_") {
			return tool, false, true
		}
	}
	switch name {
	case "convention.read", "convention_read":
		return "convention.read", false, true
	case "fs.read", "fs_read":
		return "fs.read", false, true
	case "fs.list", "fs_list":
		return "fs.list", false, true
	case "fs.glob", "fs_glob":
		return "fs.glob", false, true
	case "fs.grep", "fs_grep":
		return "fs.grep", false, true
	case "fs.edit", "fs_edit":
		return "fs.edit", true, true
	case "fs.write", "fs_write":
		return "fs.write", true, true
	case "studio.std_list", "studio_std_list":
		return "studio.std_list", false, true
	case "studio.std_read", "studio_std_read":
		return "studio.std_read", false, true
	case "studio.capture", "studio_capture":
		return "studio.capture", false, true
	case "studio.view_attachment", "studio_view_attachment":
		return "studio.view_attachment", false, true
	case "studio.inspect", "studio_inspect":
		return "studio.inspect", false, true
	case "studio.file_delete", "studio_file_delete":
		return "studio.file_delete", true, true
	case "studio.file_rename", "studio_file_rename":
		return "studio.file_rename", true, true
	case "studio.unpack", "studio_unpack":
		return "studio.unpack", true, true
	case "studio.materialize", "studio_materialize":
		return "studio.materialize", true, true
	case "studio.preview", "studio_preview":
		return "studio.preview", false, true
	case "compact":
		return "compact", false, true
	}
	return "", false, false
}

// rigStudioPackBound reports a studio.* tool. It names no path: the daemon
// binds every call to the session's own pack, so no path check applies.
func rigStudioPackBound(tool string) bool {
	canonical, _, ok := rigStudioWSMCPTool(tool)
	return ok && strings.HasPrefix(canonical, "studio.")
}

func rigStudioTool(tool string) (known, write bool) {
	if canonical, w, ok := rigStudioWSMCPTool(tool); ok {
		if canonical == "convention.read" {
			return false, false
		}
		return true, w
	}
	switch strings.ToLower(strings.TrimSpace(tool)) {
	case "read", "read_file", "view_file", "view_file_outline", "list_dir", "list_directory", "grep", "glob", "grep_search", "find_by_name", "search_files":
		return true, false
	case "edit", "write", "multiedit", "multi_edit", "edit_file", "write_file", "write_to_file", "replace_file_content", "multi_replace_file_content", "item/filechange/requestapproval", "filechange":
		return true, true
	}
	return false, false
}

func rigStudioConvention(tool string) bool {
	canonical, _, ok := rigStudioWSMCPTool(tool)
	return ok && canonical == "convention.read"
}

func rigStudioApprovalAllows(policy PermissionPolicy, rec Record, a ApprovalRequest, extraReadRoots ...string) bool {
	if isShellRequest(a) || !filepath.IsAbs(rec.Root) {
		return false
	}
	toolName := a.Tool
	rawInput := a.Input
	if policy.ParseRigStudioMCPApproval != nil {
		if parsedTool, parsedInput, handled := policy.ParseRigStudioMCPApproval(a); handled {
			canonical, _, valid := rigStudioWSMCPTool(parsedTool)
			if !valid {
				return false
			}
			toolName = canonical
			rawInput = parsedInput
		}
	}
	if canonical, _, ok := rigStudioWSMCPTool(toolName); ok {
		// These mutations require the user's native approval even within the pack.
		if canonical == "studio.file_delete" || canonical == "studio.file_rename" {
			return false
		}
		if slices.Contains(RigStudioPreapprovedTools, canonical) {
			return true
		}
	}
	if rigStudioConvention(toolName) || rigStudioPackBound(toolName) {
		return true
	}
	canonicalMCP, mcpWrite, isStudioMCP := rigStudioWSMCPTool(toolName)
	if !isStudioMCP && isWSMCPTool(toolName) {
		return false
	}
	known, write := rigStudioTool(toolName)
	if isStudioMCP {
		known, write = true, mcpWrite
		toolName = canonicalMCP
	}
	if !known {
		return false
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(rawInput, &obj) != nil || obj == nil {
		return false
	}
	// Permission expansions authorize future calls, not this inspected write.
	for _, key := range []string{"grantRoot", "grant_root", "permissions", "additionalPermissions", "cwd"} {
		if raw, ok := obj[key]; ok && string(raw) != "null" {
			return false
		}
	}
	paths, ok := rigStudioPaths(obj)
	if !ok || len(paths) == 0 || !rigStudioPatternsConfined(toolName, obj) {
		return false
	}
	root, err := resolvePathWithMissingLeaf(rec.Root)
	if err != nil {
		return false
	}
	readRoots := []string{root}
	if !write {
		for _, extra := range extraReadRoots {
			if !filepath.IsAbs(extra) {
				continue
			}
			resolved, err := resolvePathWithMissingLeaf(extra)
			if err == nil {
				readRoots = append(readRoots, resolved)
			}
		}
	}
	for _, target := range paths {
		// Resolve no path containing a parent component: filepath.Clean (used by
		// resolvePathWithMissingLeaf) must not erase `link/..` before the OS has
		// a chance to resolve link. This conservative refusal prevents a symlink
		// followed by `..` from escaping an allowed root, including missing leaves.
		if rigStudioHasParentSegment(target) {
			return false
		}
		if !filepath.IsAbs(target) {
			// Root-relative, UNC and drive-relative forms are not pack-relative on
			// Windows (and not valid anywhere): joining would falsely confine them.
			if rigStudioRootedOrVolume(target) {
				return false
			}
			target = filepath.Join(rec.Root, target)
		}
		resolved, err := resolvePathWithMissingLeaf(target)
		if err != nil {
			return false
		}
		contained := false
		for _, readRoot := range readRoots {
			if pathWithinRootOS(readRoot, resolved, runtime.GOOS == "windows") {
				contained = true
				break
			}
		}
		if !contained {
			return false
		}
		// Reads may list or search the pack root; writes need a file inside it.
		if write && filepath.Clean(root) == filepath.Clean(resolved) {
			return false
		}
	}
	return true
}

func rigStudioHasParentSegment(p string) bool {
	for _, segment := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if segment == ".." {
			return true
		}
	}
	return false
}

// rigStudioRootedOrVolume reports a non-absolute path that is root-relative
// (`/x`, `\x`, UNC) or carries a volume or drive-letter prefix (`C:x`).
func rigStudioRootedOrVolume(p string) bool {
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`) || filepath.VolumeName(p) != "" {
		return true
	}
	return len(p) >= 2 && p[1] == ':' && (p[0]|0x20) >= 'a' && (p[0]|0x20) <= 'z'
}

// Glob-style tools resolve their pattern below the inspected directory. A
// rooted, home-relative or parent-relative pattern could enumerate names
// outside the pack, so such patterns, or a missing one, fail closed.
func rigStudioPatternsConfined(tool string, obj map[string]json.RawMessage) bool {
	switch strings.ToLower(strings.TrimSpace(tool)) {
	case "glob", "find_by_name":
	default:
		return true
	}
	var patterns []string
	for key, raw := range obj {
		switch strings.ToLower(key) {
		case "pattern", "includes":
			var one string
			var list []string
			switch {
			case json.Unmarshal(raw, &one) == nil:
				patterns = append(patterns, one)
			case json.Unmarshal(raw, &list) == nil:
				patterns = append(patterns, list...)
			default:
				return false
			}
		}
	}
	if len(patterns) == 0 {
		return false
	}
	for _, p := range patterns {
		if strings.TrimSpace(p) == "" || strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`) || strings.HasPrefix(p, "~") ||
			filepath.IsAbs(p) || filepath.VolumeName(p) != "" || strings.Contains(p, "..") || strings.Contains(p, ":") {
			return false
		}
	}
	return true
}

// Only native path fields are inspected; content/diffs are opaque. Missing or
// malformed paths fail closed, including an empty member of a multi-file call.
func rigStudioPaths(obj map[string]json.RawMessage) ([]string, bool) {
	var paths []string
	for key, raw := range obj {
		switch strings.ToLower(key) {
		case "path", "file_path", "filepath", "targetfile", "target_file", "absolute_path", "absolutepath", "directorypath", "directory_path", "searchdirectory", "searchpath", "target_directory", "directory", "old_path", "new_path", "destination", "movepath", "move_path":
			var p string
			if json.Unmarshal(raw, &p) != nil || strings.TrimSpace(p) == "" || strings.HasPrefix(p, "~") || strings.Contains(p, "://") || strings.ContainsAny(p, "\x00*?") {
				return nil, false
			}
			paths = append(paths, p)
		case "paths", "files", "locations":
			var list []json.RawMessage
			if json.Unmarshal(raw, &list) != nil || len(list) == 0 {
				return nil, false
			}
			for _, item := range list {
				var p string
				if json.Unmarshal(item, &p) == nil {
					if strings.TrimSpace(p) == "" || strings.HasPrefix(p, "~") || strings.Contains(p, "://") || strings.ContainsAny(p, "\x00*?") {
						return nil, false
					}
					paths = append(paths, p)
				} else {
					var child map[string]json.RawMessage
					if json.Unmarshal(item, &child) != nil {
						return nil, false
					}
					more, ok := rigStudioPaths(child)
					if !ok || len(more) == 0 {
						return nil, false
					}
					paths = append(paths, more...)
				}
			}
		case "edits":
			var list []json.RawMessage
			if json.Unmarshal(raw, &list) != nil || len(list) == 0 {
				return nil, false
			}
			for _, item := range list {
				var child map[string]json.RawMessage
				if json.Unmarshal(item, &child) != nil {
					return nil, false
				}
				if !hasRigStudioPathKey(child) {
					// A path-less edit inherits its call's own path; with
					// none to inherit, the edit has no judged target.
					if !rigStudioHasOwnPath(obj) {
						return nil, false
					}
					continue
				}
				more, ok := rigStudioPaths(child)
				if !ok || len(more) == 0 {
					return nil, false
				}
				paths = append(paths, more...)
			}
		}
	}
	return paths, len(paths) > 0
}

// rigStudioHasOwnPath reports a direct single-path field on the call itself.
func rigStudioHasOwnPath(obj map[string]json.RawMessage) bool {
	for key := range obj {
		switch strings.ToLower(key) {
		case "path", "file_path", "filepath", "targetfile", "target_file", "absolute_path", "absolutepath":
			return true
		}
	}
	return false
}

func hasRigStudioPathKey(obj map[string]json.RawMessage) bool {
	for key := range obj {
		switch strings.ToLower(key) {
		case "path", "file_path", "filepath", "targetfile", "target_file", "absolute_path", "absolutepath", "directorypath", "directory_path", "searchdirectory", "searchpath", "target_directory", "directory", "old_path", "new_path", "destination", "movepath", "move_path", "paths", "files", "locations", "edits":
			return true
		}
	}
	return false
}

const rigStudioClaudeSettings = `{"permissions":{"allow":[],"deny":[],"ask":["Read","Grep","Glob","Edit","Write","MultiEdit"]}}`

// Merge with the existing plugin disables. Multiple --settings flags do not
// define a reliable precedence contract.
func rigStudioClaudePluginArgs(args []string) ([]string, error) {
	args = append([]string(nil), args...)
	for i := 0; i+1 < len(args); i++ {
		if args[i] != "--settings" {
			continue
		}
		var settings map[string]json.RawMessage
		if err := json.Unmarshal([]byte(args[i+1]), &settings); err != nil {
			return nil, err
		}
		var studio map[string]json.RawMessage
		if err := json.Unmarshal([]byte(rigStudioClaudeSettings), &studio); err != nil {
			return nil, err
		}
		settings["permissions"] = studio["permissions"]
		raw, err := json.Marshal(settings)
		if err != nil {
			return nil, err
		}
		args[i+1] = string(raw)
		return args, nil
	}
	return append(args, "--settings", rigStudioClaudeSettings), nil
}
