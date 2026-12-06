package wscatalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/kang-sw/devenv/internal/wsstate"
)

const RootEnv = "WERKSCHAFT_SESSION_ROOT"

type MCPDeclaration struct {
	Transport string            `json:"transport"`
	Command   string            `json:"command,omitempty"`
	Args      []string          `json:"args,omitempty"`
	URL       string            `json:"url,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
}

// LaunchPlan contains a freshly checked declaration. Track consumers must use
// this seam immediately before starting, and use Dir and Env without root
// interpolation. Raw retains the original declaration bytes.
type LaunchPlan struct {
	Declaration MCPDeclaration
	Raw         json.RawMessage
	Hash        string
	Dir         string
	Env         map[string]string
}

func parseMCP(raw []byte, root string, repo bool, cwd string) (MCPDeclaration, error) {
	var m MCPDeclaration
	if err := decodeMCP(raw, &m); err != nil {
		return m, err
	}
	if m.Transport != "stdio" && m.Transport != "http" {
		return m, errors.New("transport must be stdio or http")
	}
	for key, value := range m.Env {
		if strings.EqualFold(key, RootEnv) {
			return m, fmt.Errorf("%s is reserved", RootEnv)
		}
		if strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, 0) {
			return m, errors.New("invalid environment")
		}
	}
	if m.Transport == "http" {
		if !strings.HasPrefix(m.URL, "https://") && !strings.HasPrefix(m.URL, "http://") {
			return m, errors.New("http transport requires an http(s) url")
		}
		return m, nil
	}
	if strings.TrimSpace(m.Command) == "" || strings.ContainsRune(m.Command, 0) {
		return m, errors.New("stdio requires a command")
	}
	if !repo {
		return m, nil
	}
	realCWD, cwdErr := catalogRealPath(cwd)
	if cwd == "" || cwdErr != nil || within(root, realCWD) {
		return m, errors.New("stdio requires a daemon-owned working directory outside the session root")
	}
	for _, value := range append([]string{m.Command}, m.Args...) {
		if err := refuseRepoValue(root, cwd, value, false); err != nil {
			return m, err
		}
	}
	// Resolve PATH here too: a bare command may name a repo executable through PATH.
	if resolved, err := exec.LookPath(m.Command); err == nil {
		if err := refuseRepoValue(root, cwd, resolved, false); err != nil {
			return m, err
		}
	}
	for key, value := range m.Env {
		list := strings.EqualFold(key, "PYTHONPATH") || strings.EqualFold(key, "NODE_PATH") || strings.ContainsRune(value, os.PathListSeparator)
		if err := refuseRepoValue(root, cwd, value, list); err != nil {
			return m, err
		}
	}
	return m, nil
}

// resolveAncestors resolves symlinks even when a trailing target does not yet
// exist. A dangling symlink is an error, rather than a lexical fallback.
func resolveAncestors(p string) (string, error) {
	p, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	tail := []string{}
	for {
		resolved, e := catalogRealPath(p)
		if e == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return filepath.Clean(resolved), nil
		}
		if !os.IsNotExist(e) {
			return "", e
		}
		if info, le := wsstate.Lstat(p); le == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", e
		}
		parent := filepath.Dir(p)
		if parent == p {
			return "", e
		}
		tail = append(tail, filepath.Base(p))
		p = parent
	}
}

func refuseRepoValue(root, cwd, value string, list bool) error {
	if strings.ContainsAny(value, "$%") || strings.Contains(value, "{{") || strings.ContainsRune(value, 0) {
		return errors.New("repo stdio declarations cannot interpolate paths")
	}
	values := []string{value}
	if list {
		values = strings.Split(value, string(os.PathListSeparator))
	}

	for _, raw := range values {
		v := strings.Trim(raw, "\"'")
		if v == "" {
			if list {
				return errors.New("empty search-path element is not allowed in repo stdio")
			}
			continue
		}
		if err := checkRepoValueToken(root, cwd, v, true); err != nil {
			return err
		}
	}
	return nil
}

func checkRepoValueToken(root, cwd, v string, expand bool) error {
	v = strings.Trim(v, "\"'")
	if v == "" {
		return nil
	}
	if strings.Contains(v, root) {
		return errors.New("repo-resident command, argument, or environment path is refused")
	}
	if expand && strings.HasPrefix(v, "-") {
		if _, err := wsstate.Lstat(filepath.Join(root, v)); err == nil {
			if err := checkRepoCandidatePath(root, cwd, v); err != nil {
				return err
			}
		}
		if pathSuffix, ok := attachedFlagPath(v); ok {
			if err := checkRepoValueToken(root, cwd, pathSuffix, false); err != nil {
				return err
			}
		}
		if at := strings.IndexByte(v, '='); at >= 0 && !strings.ContainsAny(v[:at], `/\`) {
			if err := checkRepoValueToken(root, cwd, v[at+1:], true); err != nil {
				return err
			}
		}
		if strings.ContainsAny(v, " \t\n\r'\"`()[]{};,") {
			for _, tok := range splitEmbeddedRepoTokens(v) {
				if err := checkRepoValueToken(root, cwd, tok, false); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return checkRepoCandidatePath(root, cwd, v)
}

func attachedFlagPath(v string) (string, bool) {
	if !strings.HasPrefix(v, "-") {
		return "", false
	}
	for i := 1; i < len(v); i++ {
		switch v[i] {
		case ' ', '\t', '\n', '\r', '\'', '"', '`', '(', ')', '[', ']', '{', '}', ';', ',', '=':
			return "", false
		case '/', '\\':
			return v[i:], true
		case '.':
			if strings.HasPrefix(v[i:], "./") || strings.HasPrefix(v[i:], "../") || strings.HasPrefix(v[i:], `.\`) || strings.HasPrefix(v[i:], `..\`) {
				return v[i:], true
			}
		case ':':
			if i >= 2 && ((v[i-1] >= 'a' && v[i-1] <= 'z') || (v[i-1] >= 'A' && v[i-1] <= 'Z')) &&
				i+1 < len(v) && (v[i+1] == '\\' || (v[i+1] == '/' && (i+2 >= len(v) || v[i+2] != '/'))) {
				return v[i-1:], true
			}
		}
	}
	return "", false
}

func splitEmbeddedRepoTokens(v string) []string {
	return strings.FieldsFunc(v, func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\r', '\'', '"', '`', '(', ')', '[', ']', '{', '}', ';', ',':
			return true
		}
		return false
	})
}

func checkRepoCandidatePath(root, cwd, v string) error {
	// A plain word is data unless it names an existing root entry. Relative
	// path spellings are checked against both the neutral cwd and session root.
	pathlike := filepath.IsAbs(v) || !strings.HasPrefix(v, "-") && strings.ContainsAny(v, "/\\") || v == "." || v == ".."
	if !pathlike {
		if _, err := wsstate.Lstat(filepath.Join(root, v)); err != nil {
			return nil
		}
	}
	paths := []string{v}
	if !filepath.IsAbs(v) {
		paths = []string{filepath.Join(root, v), filepath.Join(cwd, v)}
	}
	for _, p := range paths {
		resolved, err := resolveAncestors(p)
		if err != nil {
			return fmt.Errorf("cannot resolve executable path: %w", err)
		}
		if within(root, resolved) {
			return errors.New("repo-resident command, argument, or environment path is refused")
		}
		if runtime.GOOS == "windows" && strings.HasPrefix(resolved, `\\`) {
			return errors.New("network executable paths are refused")
		}
	}
	return nil
}

// decodeMCP validates exact schema keys before encoding/json can fold aliases.
// CanonicalHash rejects repeated keys at every depth and trailing JSON.
func decodeMCP(raw []byte, dst *MCPDeclaration) error {
	if _, err := CanonicalHash(raw); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	for key := range fields {
		switch key {
		case "transport", "command", "args", "url", "env", "headers":
		default:
			return fmt.Errorf("unknown MCP declaration field %q", key)
		}
	}
	return json.Unmarshal(raw, dst)
}
