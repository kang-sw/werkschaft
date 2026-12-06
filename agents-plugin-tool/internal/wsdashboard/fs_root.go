package wsdashboard

import (
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type rootProblem struct {
	code, message string
	status        int
}

func rootFailure(code, message string, status int) *rootProblem {
	return &rootProblem{code, message, status}
}
func networkRootFailure() *rootProblem {
	return rootFailure("network_root", "network/UNC/device folder paths are unsupported", 400)
}
func rootOSFailure(err error) *rootProblem {
	if errors.Is(err, fs.ErrPermission) {
		return rootFailure("root_permission", "folder permission or macOS privacy (TCC) access denied", 403)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return rootFailure("root_missing", "folder does not exist (or its link or volume is unavailable)", 400)
	}
	return rootFailure("root_access", "folder could not be accessed or resolved", 400)
}

// Normalization is lexical only: all security checks run on its result before
// filesystem resolution, and again on the resolved identity. No extra I/O.
func normalizeBrowseRoot(raw, goos string) (string, *rootProblem) {
	invalid := func() (string, *rootProblem) {
		return "", rootFailure("invalid_root", "invalid folder path (too long, NUL byte, or malformed file URL)", 400)
	}
	if len(raw) > filesQueryMax || strings.ContainsRune(raw, 0) {
		return invalid()
	}
	raw = strings.TrimSpace(raw)
	if len(raw) >= 2 && ((raw[0] == '"' && raw[len(raw)-1] == '"') || (raw[0] == '\'' && raw[len(raw)-1] == '\'')) {
		raw = raw[1 : len(raw)-1]
	}
	if strings.HasPrefix(strings.ToLower(raw), "file:") {
		u, err := url.Parse(raw)
		if err != nil {
			return invalid()
		}
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			return "", networkRootFailure()
		}
		if u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return invalid()
		}
		raw = u.Path
		if goos == "windows" && len(raw) >= 4 && raw[0] == '/' && raw[2] == ':' && raw[3] == '/' {
			raw = raw[1:]
		}
	}
	if raw == "~" {
		raw = "~/"
	}
	raw = homePath(raw)
	if len(raw) > filesQueryMax || strings.ContainsRune(raw, 0) {
		return invalid()
	}
	return raw, nil
}

func validateBrowseRoot(deny *denySet, raw string) (string, *rootProblem) {
	raw, problem := normalizeBrowseRoot(raw, runtime.GOOS)
	if problem != nil {
		return "", problem
	}
	if networkPath(raw) || deviceElementBeforeClean(raw) {
		return "", networkRootFailure()
	}
	native := filepath.FromSlash(raw)
	if !filepath.IsAbs(native) || !driveOrRootPath(native) {
		return "", rootFailure("root_absolute", "root must be an absolute folder path", 400)
	}
	clean := filepath.Clean(native)
	protected := func() (string, *rootProblem) {
		return "", rootFailure("root_protected", "protected system or credential folder path is blocked", 403)
	}
	if deviceElement(clean) {
		return "", networkRootFailure()
	}
	if deny.lexical(clean) {
		return protected()
	}
	real, err := filepath.EvalSymlinks(clean)
	if err != nil {
		// A missing descendant of an existing credential alias is protected,
		// just like an existing descendant, including when selected as a root.
		if deny.denied(clean) {
			return protected()
		}
		return "", rootOSFailure(err)
	}
	if networkPath(real) || deviceElement(real) {
		return "", networkRootFailure()
	}
	if !driveOrRootPath(real) {
		return "", networkRootFailure()
	}
	if deny.lexical(real) || deny.identityAtOrAbove(real) {
		return protected()
	}
	info, err := os.Stat(real)
	if err != nil {
		return "", rootOSFailure(err)
	}
	if !info.IsDir() {
		return "", rootFailure("root_file", "path is a file, not a folder", 400)
	}
	return clean, nil
}
