package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func remotePayloadCwd(root, cwd string) error {
	resolved, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return fmt.Errorf("payload cwd: %w", err)
	}
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("payload cwd is not a directory")
	}
	rel, err := filepath.Rel(canonical, resolved)
	if err != nil || rel == ".." || filepath.IsAbs(rel) || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("payload cwd escapes workspace")
	}
	return nil
}

// Probe with the payload's environment, never by mutating this process's PATH.
// The contained adapter performs the actual exec lookup again after the gate.
func remotePayloadExecutable(program, cwd string, env []string) error {
	value := func(key string) string {
		for i := len(env) - 1; i >= 0; i-- {
			k, v, _ := strings.Cut(env[i], "=")
			if k == key || runtime.GOOS == "windows" && strings.EqualFold(k, key) {
				return v
			}
		}
		return ""
	}
	extensions := []string{""}
	if runtime.GOOS == "windows" && filepath.Ext(program) == "" {
		ext := value("PATHEXT")
		if ext == "" {
			ext = ".COM;.EXE;.BAT;.CMD"
		}
		extensions = strings.Split(ext, ";")
	}
	candidates := []string{program}
	if !strings.ContainsAny(program, "/\\") {
		candidates = nil
		for _, dir := range filepath.SplitList(value("PATH")) {
			if dir == "" {
				dir = cwd
			}
			if !filepath.IsAbs(dir) {
				dir = filepath.Join(cwd, dir)
			}
			candidates = append(candidates, filepath.Join(dir, program))
		}
	} else if !filepath.IsAbs(program) {
		candidates = []string{filepath.Join(cwd, program)}
	}
	for _, candidate := range candidates {
		for _, ext := range extensions {
			info, err := os.Stat(candidate + ext)
			if err == nil && !info.IsDir() && (runtime.GOOS == "windows" || info.Mode().Perm()&0111 != 0) {
				return nil
			}
		}
	}
	return fmt.Errorf("payload executable %q is unavailable", program)
}
