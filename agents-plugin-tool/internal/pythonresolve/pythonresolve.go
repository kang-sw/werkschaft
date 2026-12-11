// Package pythonresolve finds a Python interpreter suitable for holder and
// extension launches without changing the caller's PATH.
package pythonresolve

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const Env = "WS_MCP_HOLDER_PYTHON"

type Probe func(path string, prefixArgs []string) (bool, error)

// Resolve returns a Python interpreter and any launcher prefix arguments.
// Explicit configuration is trusted as an intentional override. Discovered
// candidates are probed only here, on Python launch/test paths.
func Resolve(goos string, getenv func(string) string, lookPath func(string) (string, error), probe Probe) (string, []string, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	if explicit := strings.TrimSpace(getenv(Env)); explicit != "" {
		return explicit, nil, nil
	}

	names := []string{"python3"}
	if goos == "windows" {
		names = append(names, "py", "python")
	}
	pathSep := ":"
	if goos == "windows" {
		pathSep = ";"
	}
	pathEntries := strings.Split(getenv("PATH"), pathSep)
	candidates := make([]candidate, 0, len(names)*(len(pathEntries)+1)+2)
	seen := map[string]bool{}
	add := func(path string, prefix []string, source string) {
		if strings.TrimSpace(path) == "" || seen[path] {
			return
		}
		seen[path] = true
		candidates = append(candidates, candidate{path: path, prefixArgs: prefix})
	}

	// Keep the injected lookup seam useful for callers with a virtual PATH;
	// the real LookPath result is the first candidate in the corresponding
	// name's PATH order, and the explicit scan below finds later candidates.
	for _, name := range names {
		path, err := lookPath(name)
		if err == nil {
			add(path, launcherPrefix(name), name)
		}
	}
	for _, name := range names {
		for _, dir := range pathEntries {
			if dir == "" {
				continue
			}
			for _, path := range pathCandidates(dir, name, goos, getenv("PATHEXT")) {
				if executable(path, goos) {
					add(path, launcherPrefix(name), name)
				}
			}
		}
	}
	if goos != "windows" {
		for _, path := range []string{"/opt/homebrew/bin/python3", "/usr/local/bin/python3"} {
			if executable(path, goos) {
				add(path, nil, "macOS fallback")
			}
		}
	}

	if probe == nil {
		probe = probePython
	}
	var failures []string
	for _, c := range candidates {
		ok, err := probe(c.path, c.prefixArgs)
		if err == nil && ok {
			return c.path, c.prefixArgs, nil
		}
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s (%v)", c.path, err))
		} else {
			failures = append(failures, c.path+" (requires Python >= 3.10)")
		}
	}
	checked := strings.Join(names, ", ")
	detail := ""
	if len(failures) > 0 {
		detail = ": checked " + strings.Join(failures, "; ")
	}
	if goos == "windows" {
		return "", nil, fmt.Errorf("no Python >= 3.10 interpreter found: %s is unset and none of %s is usable on PATH%s", Env, checked, detail)
	}
	return "", nil, fmt.Errorf("no Python >= 3.10 interpreter found: %s is unset and no usable %s was found on PATH or standard macOS locations%s", Env, checked, detail)
}

type candidate struct {
	path       string
	prefixArgs []string
}

func launcherPrefix(name string) []string {
	if name == "py" {
		return []string{"-3"}
	}
	return nil
}

func pathCandidates(dir, name, goos, pathext string) []string {
	paths := []string{filepath.Join(dir, name)}
	if goos == "windows" {
		exts := strings.Split(strings.ToLower(pathext), ";")
		for _, ext := range exts {
			if ext != "" && !strings.HasSuffix(strings.ToLower(name), ext) {
				paths = append(paths, filepath.Join(dir, name+ext))
			}
		}
	}
	return paths
}

func executable(path, goos string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	if goos == "windows" {
		return true
	}
	return info.Mode()&0111 != 0
}

func probePython(path string, prefixArgs []string) (bool, error) {
	args := append(append([]string(nil), prefixArgs...), "-c", "import sys; print(sys.version_info[0]); print(sys.version_info[1])")
	out, err := exec.Command(path, args...).Output()
	if err != nil {
		return false, err
	}
	lines := strings.Fields(string(out))
	if len(lines) < 2 {
		return false, errors.New("version probe returned no major/minor version")
	}
	major, err := strconv.Atoi(lines[0])
	if err != nil {
		return false, fmt.Errorf("invalid Python major version %q", lines[0])
	}
	minor, err := strconv.Atoi(lines[1])
	if err != nil {
		return false, fmt.Errorf("invalid Python minor version %q", lines[1])
	}
	return major > 3 || (major == 3 && minor >= 10), nil
}
