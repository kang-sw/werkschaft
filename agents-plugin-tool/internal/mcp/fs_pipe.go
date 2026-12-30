package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsfspipe"
)

// callFSPipe serves direct and inner dispatch. Pre-execution failures are tool
// errors; Run's started-pipeline failures retain the same fixed JSON value.
func (s *Server) callFSPipe(ctx context.Context, id json.RawMessage, args, meta map[string]any, doCall *doCallState) (resp response) {
	var direct fsReadDiagnostics
	diagnostics := &direct
	if doCall != nil {
		diagnostics = &doCall.fsReadDiagnostics
	} else {
		defer func() { resp = direct.appendTo(resp, fsResultBudget) }()
	}
	script, cwd, timeout, err := fsPipeArguments(args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	// An opt-in never grows an explicit launch ceiling. In particular this
	// must not recognize or extend lists that happen to match defaults.
	if !s.toolAllowed(wsagent.FSPipeTool) || s.isRigStudioConnection() || s.routerExplore {
		diagnostics.addPipe(s.root, "", "invalid_authority")
		return toolErrorTextResponse(id, "fs.pipe: this connection does not admit pipelines")
	}
	key, root, err := s.fsPipeIdentity()
	if err != nil {
		diagnostics.addPipe(root, "", "identity_error")
		return toolTextResponse(id, "", err)
	}
	enabled, err := s.fsPipeEnabled()
	if err != nil {
		diagnostics.addPipe(root, "", "config_error")
		return toolTextResponse(id, "", err)
	}
	if !enabled {
		return toolErrorTextResponse(id, "fs.pipe: fs.pipe.enabled is false")
	}
	if text := s.splitBaseRefusalText(wsagent.FSPipeTool, args, "", sessionEntry{}, false); text != "" {
		return splitBaseRefusalResponse(id, text)
	}
	dir, err := fsPipeDirectory(root, cwd)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	reach, err := s.admitFSReadPolicy(cwd, diagnostics, true)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	cache := s.newFSCacheGuard(key)
	cache.reach = reach
	if reach != nil {
		reach.guard = cache
	}
	guard := &fsPipeGuard{protection: newFSProtection(cache), diagnostics: diagnostics, root: root}
	value, err := wsfspipe.Run(ctx, wsfspipe.Options{
		Script: script, Dir: dir, Timeout: timeout, Guard: guard, Report: guard.report,
	})
	return toolJSONResponse(id, value, err)
}

func fsPipeArguments(args map[string]any) (script, cwd string, timeout time.Duration, err error) {
	for name := range args {
		switch name {
		case "script", "cwd", "timeout_ms", "session_key":
		default:
			return "", "", 0, fmt.Errorf("fs.pipe: unknown argument %q", name)
		}
	}
	script, ok := args["script"].(string)
	if !ok || strings.TrimSpace(script) == "" || strings.IndexByte(script, 0) >= 0 {
		return "", "", 0, fmt.Errorf("fs.pipe: script must be a non-empty string without NUL")
	}
	for _, name := range []string{"cwd", "session_key"} {
		if raw, present := args[name]; present {
			value, ok := raw.(string)
			if !ok || strings.IndexByte(value, 0) >= 0 {
				return "", "", 0, fmt.Errorf("fs.pipe: %s must be a string without NUL", name)
			}
			if name == "cwd" {
				cwd = value
			}
		}
	}
	ms, err := exactIntegerArgument(args, "timeout_ms", int(wsfspipe.DefaultTimeout/time.Millisecond))
	if err != nil {
		return "", "", 0, fmt.Errorf("fs.pipe: %w", err)
	}
	if ms < 1 || ms > int(wsfspipe.MaxTimeout/time.Millisecond) {
		return "", "", 0, fmt.Errorf("fs.pipe: timeout_ms must be an integer from 1 to 30000")
	}
	return script, cwd, time.Duration(ms) * time.Millisecond, nil
}

func fsPipeDirectory(root, cwd string) (string, error) {
	cwd = fsPipeNativePath(cwd)
	if cwd == "" {
		cwd = root
	} else if !filepath.IsAbs(cwd) {
		if runtime.GOOS == "windows" && (filepath.VolumeName(cwd) != "" || cwd[0] == filepath.Separator) {
			return "", fmt.Errorf("fs.pipe: cwd must be absolute or relative to the session root")
		}
		// Preserve link/.. until the guard and kernel have interpreted it.
		cwd = root + string(filepath.Separator) + cwd
	}
	if !filepath.IsAbs(cwd) || strings.IndexByte(cwd, 0) >= 0 {
		return "", fmt.Errorf("fs.pipe: cwd must resolve to an absolute directory")
	}
	return cwd, nil
}

// Normalize shell /c/ syntax before filepath.IsAbs at the adapter boundary,
// including the shared static split-base shape predicate.
func fsPipeNativePath(path string) string {
	if runtime.GOOS != "windows" {
		return path
	}
	if len(path) >= 2 && path[0] == '/' &&
		(path[1] >= 'a' && path[1] <= 'z' || path[1] >= 'A' && path[1] <= 'Z') &&
		(len(path) == 2 || path[2] == '/') {
		path = strings.ToUpper(path[1:2]) + ":" + path[2:]
		if len(path) == 2 {
			path += "/"
		}
	}
	return filepath.FromSlash(path)
}
