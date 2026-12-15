// Package pythonresolve finds a Python interpreter suitable for holder and
// extension launches without changing the caller's PATH.
package pythonresolve

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsexec"
)

const Env = "WS_MCP_HOLDER_PYTHON"

const probeTimeout = 3 * time.Second

type Probe func(path string, prefixArgs []string) (bool, error)

// Resolve returns a Python interpreter and any launcher prefix arguments.
// Explicit configuration is trusted as an intentional override. Discovered
// candidates are probed only here, on Python launch/test paths.
func Resolve(goos string, getenv func(string) string, lookPath func(string) (string, error), probe Probe) (string, []string, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	defaultLookPath := lookPath == nil
	if defaultLookPath {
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
	add := func(path string, prefix []string) {
		key := normalizePath(path, goos)
		if strings.TrimSpace(path) == "" || seen[key] {
			return
		}
		seen[key] = true
		candidates = append(candidates, candidate{path: path, prefixArgs: prefix})
	}

	// Keep the injected lookup seam useful for callers with a virtual PATH;
	// the real LookPath result is the first candidate in the corresponding
	// name's PATH order, and the explicit scan below finds later candidates.
	for _, name := range names {
		path, err := lookPath(name)
		if err == nil {
			add(path, launcherPrefix(name))
		}
	}
	if defaultLookPath {
		for _, name := range names {
			for _, dir := range pathEntries {
				if dir == "" {
					continue
				}
				for _, path := range pathCandidates(dir, name, goos, getenv("PATHEXT")) {
					if executable(path, goos) {
						add(path, launcherPrefix(name))
					}
				}
			}
		}
	}
	if defaultLookPath && goos == "darwin" {
		for _, path := range []string{"/opt/homebrew/bin/python3", "/usr/local/bin/python3"} {
			if executable(path, goos) {
				add(path, nil)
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
	return "", nil, fmt.Errorf("no Python >= 3.10 interpreter found: %s is unset and no usable %s was found on PATH%s", Env, checked, detail)
}

// ResolveWithDeadline performs normal discovery, then retries only timed-out
// candidates within the caller's shared deadline. Resolve's production probe
// budget and discovery order remain unchanged.
func ResolveWithDeadline(goos string, getenv func(string) string, probe Probe, deadline time.Time) (string, []string, error) {
	return resolveWithDeadline(goos, getenv, nil, probe, deadline)
}

func resolveWithDeadline(goos string, getenv func(string) string, lookPath func(string) (string, error), probe Probe, deadline time.Time) (string, []string, error) {
	firstProbe := probe
	if firstProbe == nil {
		firstProbe = probePython
	}
	var timedOut []candidate
	path, prefix, originalErr := Resolve(goos, getenv, lookPath, func(path string, prefixArgs []string) (bool, error) {
		ok, err := firstProbe(path, prefixArgs)
		if errors.Is(err, context.DeadlineExceeded) {
			timedOut = append(timedOut, candidate{path: path, prefixArgs: append([]string(nil), prefixArgs...)})
		}
		return ok, err
	})
	if originalErr == nil {
		return path, prefix, nil
	}
	for _, c := range timedOut {
		if time.Until(deadline) <= 0 {
			break
		}
		retryProbe := probe
		if retryProbe == nil {
			retryProbe = func(path string, prefixArgs []string) (bool, error) {
				return probePythonCached(path, prefixArgs, defaultProbeCache.values, &defaultProbeCache.Mutex, func(path string, prefixArgs []string) (bool, error) {
					// Stat/cache lookup can consume the remaining budget. Never
					// pass a non-positive timeout, which restores the default.
					remaining := time.Until(deadline)
					if remaining <= 0 {
						return false, context.DeadlineExceeded
					}
					return probePythonWithTimeout(path, prefixArgs, remaining)
				})
			}
		}
		ok, err := retryProbe(c.path, c.prefixArgs)
		if err == nil && ok {
			return c.path, c.prefixArgs, nil
		}
	}
	return "", nil, originalErr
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
	if goos != "windows" {
		return []string{filepath.Join(dir, name)}
	}
	if pathext == "" {
		pathext = ".COM;.EXE;.BAT;.CMD"
	}
	paths := make([]string, 0, 4)
	if filepath.Ext(name) != "" {
		paths = append(paths, filepath.Join(dir, name))
		return paths
	}
	for _, ext := range strings.Split(strings.ToLower(pathext), ";") {
		if ext != "" {
			paths = append(paths, filepath.Join(dir, name+ext))
		}
	}
	return paths
}

func normalizePath(path, goos string) string {
	path = filepath.Clean(path)
	if goos == "windows" {
		return strings.ToLower(path)
	}
	return path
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

type probeCacheKey struct {
	path       string
	prefixArgs string
	mtime      int64
	size       int64
}

type probeCacheValue struct {
	ok  bool
	err error
}

var defaultProbeCache = struct {
	sync.Mutex
	values map[probeCacheKey]probeCacheValue
}{values: make(map[probeCacheKey]probeCacheValue)}

func probePython(path string, prefixArgs []string) (bool, error) {
	return probePythonCached(path, prefixArgs, defaultProbeCache.values, &defaultProbeCache.Mutex, probePythonUncached)
}

// Explicit dependencies let tests exercise cache decisions without global hooks.
func probePythonCached(path string, prefixArgs []string, values map[probeCacheKey]probeCacheValue, mu *sync.Mutex, probe Probe) (bool, error) {
	var key probeCacheKey
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		key = probeCacheKey{
			path:       normalizePath(path, runtime.GOOS),
			prefixArgs: strings.Join(prefixArgs, "\x00"),
			mtime:      info.ModTime().UnixNano(),
			size:       info.Size(),
		}
		mu.Lock()
		cached, ok := values[key]
		mu.Unlock()
		if ok {
			return cached.ok, cached.err
		}
	}
	ok, err := probe(path, prefixArgs)
	if key.path != "" && !errors.Is(err, context.DeadlineExceeded) {
		mu.Lock()
		values[key] = probeCacheValue{ok: ok, err: err}
		mu.Unlock()
	}
	return ok, err
}

func probePythonUncached(path string, prefixArgs []string) (bool, error) {
	return probePythonWithTimeout(path, prefixArgs, probeTimeout)
}

func probePythonWithTimeout(path string, prefixArgs []string, timeout time.Duration) (bool, error) {
	if timeout <= 0 {
		timeout = probeTimeout
	}
	args := append(append([]string(nil), prefixArgs...), "-c", "import sys; print(sys.version_info[0]); print(sys.version_info[1])")
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := wsexec.HideWindow(exec.CommandContext(ctx, path, args...)).Output()
	if ctx.Err() != nil {
		return false, fmt.Errorf("Python version probe timed out after %s: %w", timeout, ctx.Err())
	}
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
	ok := major > 3 || (major == 3 && minor >= 10)
	return ok, nil
}
