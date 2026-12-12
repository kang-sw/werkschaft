package wsclaudeimport

import (
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf16"
)

type Env struct {
	Home, ClaudeConfigDir string
	ExcludeDirs           []string
}

func pathKey(p string) string {
	p = filepath.Clean(p)
	if runtime.GOOS == "windows" {
		p = strings.ToLower(p)
	}
	return p
}
func beneath(root, p string) bool {
	rel, err := filepath.Rel(pathKey(root), pathKey(p))
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
func ProjectRoots(env Env) []string {
	candidates := []string{filepath.Join(env.Home, ".claude", "projects")}
	excluded := false
	config := env.ClaudeConfigDir
	canonicalConfig, _ := fsys.EvalSymlinks(config)
	for _, e := range env.ExcludeDirs {
		ce, _ := fsys.EvalSymlinks(e)
		if pathKey(config) == pathKey(e) || beneath(e, config) || (canonicalConfig != "" && ce != "" && (pathKey(ce) == pathKey(canonicalConfig) || beneath(ce, canonicalConfig))) {
			excluded = true
		}
	}
	if config != "" && !excluded {
		candidates = append(candidates, filepath.Join(config, "projects"))
	}
	var out []string
	seen := map[string]bool{}
	for _, p := range candidates {
		c, err := fsys.EvalSymlinks(p)
		if err != nil {
			continue
		}
		st, err := fsys.Stat(c)
		if err == nil && st.IsDir() && !seen[pathKey(c)] {
			seen[pathKey(c)] = true
			out = append(out, c)
		}
	}
	return out
}
func MangleWorkspace(p string) string {
	var b strings.Builder
	for _, c := range utf16.Encode([]rune(p)) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' {
			b.WriteByte(byte(c))
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}
func SourceDirs(roots []string, workspace string) (dirs []string, verifyCwd bool) {
	names := []string{MangleWorkspace(workspace)}
	if c, err := fsys.EvalSymlinks(workspace); err == nil {
		m := MangleWorkspace(c)
		if m != names[0] {
			names = append(names, m)
			verifyCwd = true
		}
	}
	seen := map[string]bool{}
	for _, root := range roots {
		entries, err := fsys.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			match := false
			for _, n := range names {
				if pathKey(e.Name()) == pathKey(n) {
					match = true
				}
				if len(n) > 200 && strings.HasPrefix(pathKey(e.Name()), pathKey(n[:200])) {
					match = true
					verifyCwd = true
				}
			}
			if !match {
				continue
			}
			c, err := fsys.EvalSymlinks(filepath.Join(root, e.Name()))
			if err != nil {
				continue
			}
			st, err := fsys.Stat(c)
			if err == nil && st.IsDir() && !seen[pathKey(c)] {
				dirs = append(dirs, c)
				seen[pathKey(c)] = true
			}
		}
	}
	if len(dirs) > 1 {
		verifyCwd = true
	}
	return
}
