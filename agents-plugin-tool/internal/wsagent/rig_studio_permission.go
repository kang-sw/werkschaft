package wsagent

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
)

// RigStudioPermissionMode refuses adapters without native approval and a proved
// per-write mode. In particular Pi has no approval transport, and Werk's file
// tools require fs.* MCP calls, outside Studio's convention-only inventory.
func (r *Runner) RigStudioPermissionMode(backend string) (string, error) {
	reg, ok := r.opts.Backends[backend]
	if ok && reg.Catalog != nil && reg.Permission.RigStudioMode != "" {
		caps := reg.Catalog.Resolve(RoleLead, "")
		if caps.Grade(ItemApproval) == GradeNative {
			return reg.Permission.RigStudioMode, nil
		}
	}
	return "", fmt.Errorf("rig-studio requires native per-write approval and file tools; %s is unsupported; choose claude, codex, or agy", backend)
}

func rigStudioTool(tool string) (known, write bool) {
	switch strings.ToLower(strings.TrimSpace(tool)) {
	case "read", "read_file", "view_file", "view_file_outline", "list_dir", "list_directory", "grep", "glob", "grep_search", "find_by_name", "search_files", "fs.read", "fs.list", "fs.grep":
		return true, false
	case "edit", "write", "multiedit", "multi_edit", "edit_file", "write_file", "write_to_file", "replace_file_content", "multi_replace_file_content", "fs.write", "fs.edit", "item/filechange/requestapproval", "filechange":
		return true, true
	}
	return false, false
}

func rigStudioConvention(tool string) bool {
	switch strings.ToLower(strings.TrimSpace(tool)) {
	case "convention.read", "ws/convention.read", "mcp__ws__convention_read", "mcp_ws_convention_read":
		return true
	}
	return false
}

func rigStudioApprovalAllows(rec Record, a ApprovalRequest) bool {
	if rigStudioConvention(a.Tool) {
		return true
	}
	if isWSMCPTool(a.Tool) {
		return false
	}
	known, _ := rigStudioTool(a.Tool)
	if !known || isShellRequest(a) || !filepath.IsAbs(rec.Root) {
		return false
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(a.Input, &obj) != nil || obj == nil {
		return false
	}
	// Permission expansions authorize future calls, not this inspected write.
	for _, key := range []string{"grantRoot", "grant_root", "permissions", "additionalPermissions", "cwd"} {
		if raw, ok := obj[key]; ok && string(raw) != "null" {
			return false
		}
	}
	paths, ok := rigStudioPaths(obj)
	if !ok || len(paths) == 0 {
		return false
	}
	root, err := filepath.EvalSymlinks(rec.Root)
	if err != nil {
		return false
	}
	for _, target := range paths {
		if !filepath.IsAbs(target) {
			target = filepath.Join(rec.Root, target)
		}
		resolved, err := resolvePathWithMissingLeaf(target)
		if err != nil || !pathWithinRootOS(root, resolved, runtime.GOOS == "windows") || filepath.Clean(root) == filepath.Clean(resolved) {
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
		case "paths", "files", "locations", "edits":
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
		}
	}
	return paths, len(paths) > 0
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
