// Package wspathenv supplies platform-specific subprocess PATH defaults.
package wspathenv

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// Cache both positive and negative results for the process lifetime. Installing
// tools into a previously absent prefix takes effect after a process restart.
var fallbackDirs = cachedDirs(func(dir string) bool {
	info, err := os.Stat(dir)
	return err == nil && info.IsDir()
})

func cachedDirs(isDir func(string) bool) func() []string {
	return sync.OnceValue(func() []string {
		var dirs []string
		for _, dir := range []string{"/opt/homebrew/bin", "/usr/local/bin"} {
			if isDir(dir) {
				dirs = append(dirs, dir)
			}
		}
		return dirs
	})
}

// DarwinFallback appends installed tool prefixes at lowest precedence on macOS.
// It returns a new slice when modifying env; other platforms are unchanged.
func DarwinFallback(env []string) []string {
	if runtime.GOOS != "darwin" {
		return env
	}
	return appendFallback(env, fallbackDirs())
}

func appendFallback(env, dirs []string) []string {
	out := append([]string(nil), env...)
	found := false
	for i, kv := range out {
		if value, ok := strings.CutPrefix(kv, "PATH="); ok {
			out[i] = "PATH=" + fallbackPath(value, dirs)
			found = true
		}
	}
	if !found {
		out = append(out, "PATH="+fallbackPath("", dirs))
	}
	return out
}

func fallbackPath(value string, dirs []string) string {
	if value == "" {
		value = "/usr/bin:/bin:/usr/sbin:/sbin"
	}
	seen := make(map[string]bool)
	for _, entry := range strings.Split(value, ":") {
		seen[filepath.Clean(entry)] = true
	}
	for _, dir := range dirs {
		if !seen[filepath.Clean(dir)] {
			value += ":" + dir
			seen[filepath.Clean(dir)] = true
		}
	}
	return value
}
