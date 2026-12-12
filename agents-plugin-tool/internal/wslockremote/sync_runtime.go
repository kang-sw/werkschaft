package wslockremote

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Relative client programs and PATH entries belong to the source worktree,
// never the hosting process cwd. Keep nil env's standalone behavior intact.
func syncClientEnv(env []string, dir string) []string {
	if env == nil || dir == "" {
		return env
	}
	out := append([]string{}, env...)
	for i, pair := range out {
		k, v, ok := strings.Cut(pair, "=")
		if !ok || !(k == "PATH" || runtime.GOOS == "windows" && strings.EqualFold(k, "PATH")) {
			continue
		}
		parts := filepath.SplitList(v)
		for j, p := range parts {
			if !filepath.IsAbs(p) {
				parts[j] = filepath.Join(dir, p)
			}
		}
		out[i] = k + "=" + strings.Join(parts, string(os.PathListSeparator))
	}
	return out
}
func syncClientProgram(program, dir string) string {
	if dir != "" && strings.ContainsAny(program, `\/`) && !filepath.IsAbs(program) {
		return filepath.Join(dir, program)
	}
	return program
}
