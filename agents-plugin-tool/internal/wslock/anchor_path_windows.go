//go:build windows

package wslock

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// resolveAnchorPath resolves a payload executable against env's PATH and PATHEXT
// relative to dir without mutating the process environment or working directory.
// Returned paths are absolute; ErrDot and ErrNotFound match exec.LookPath.
func resolveAnchorPath(name, dir string, env []string) (string, error) {
	if name == "" {
		return "", &exec.Error{Name: name, Err: errors.New("exec: empty command")}
	}
	if strings.ContainsRune(name, '\x00') {
		return "", &exec.Error{Name: name, Err: errors.New("exec: invalid command")}
	}

	exts := anchorPathExt(env)
	if strings.ContainsAny(name, `:\/`) {
		candidate := resolveAnchorCandidate(name, dir)
		if abs, err := filepath.Abs(candidate); err == nil {
			candidate = abs
		}
		f, err := findAnchorExecutable(candidate, exts)
		if err == nil {
			return f, nil
		}
		return "", &exec.Error{Name: name, Err: err}
	}

	var (
		dotf   string
		dotErr error
	)
	if !anchorHasEnv(env, "NoDefaultCurrentDirectoryInExePath") {
		dotBase := dir
		if dotBase == "" {
			dotBase = "."
		}
		if f, err := findAnchorExecutable(filepath.Join(dotBase, name), exts); err == nil {
			if abs, absErr := filepath.Abs(f); absErr == nil {
				f = abs
			}
			dotf, dotErr = f, &exec.Error{Name: name, Err: exec.ErrDot}
		}
	}

	pathVal := anchorEnv(env, "PATH")
	for _, entry := range filepath.SplitList(pathVal) {
		if entry == "" {
			continue
		}
		entryRel := !filepath.IsAbs(entry)
		searchDir := entry
		if entryRel {
			searchDir = resolveAnchorCandidate(entry, dir)
		}
		f, err := findAnchorExecutable(filepath.Join(searchDir, name), exts)
		if err != nil {
			continue
		}
		if abs, absErr := filepath.Abs(f); absErr == nil {
			f = abs
		}
		if dotErr != nil {
			dotfi, dotfiErr := os.Lstat(dotf)
			fi, fiErr := os.Lstat(f)
			if dotfiErr != nil || fiErr != nil || !os.SameFile(dotfi, fi) {
				return dotf, dotErr
			}
		}
		if entryRel {
			if dotErr == nil {
				dotf, dotErr = f, &exec.Error{Name: name, Err: exec.ErrDot}
			}
			continue
		}
		return f, nil
	}

	if dotErr != nil {
		return dotf, dotErr
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}

func resolveAnchorCandidate(name, dir string) string {
	if filepath.IsAbs(name) || dir == "" {
		return name
	}
	if len(name) > 0 && os.IsPathSeparator(name[0]) {
		if vol := filepath.VolumeName(dir); vol != "" {
			return vol + name
		}
		return name
	}
	if filepath.VolumeName(name) == "" {
		return filepath.Join(dir, name)
	}
	return name
}

func anchorHasEnv(env []string, key string) bool {
	for i := len(env) - 1; i >= 0; i-- {
		k, _, ok := strings.Cut(env[i], "=")
		if ok && strings.EqualFold(k, key) {
			return true
		}
	}
	return false
}

func anchorPathExt(env []string) []string {
	raw := anchorEnv(env, "PATHEXT")
	if raw == "" {
		return []string{".com", ".exe", ".bat", ".cmd"}
	}
	var exts []string
	for _, e := range strings.Split(strings.ToLower(raw), ";") {
		if e == "" {
			continue
		}
		if e[0] != '.' {
			e = "." + e
		}
		exts = append(exts, e)
	}
	return exts
}

func anchorHasExt(file string) bool {
	i := strings.LastIndex(file, ".")
	if i < 0 {
		return false
	}
	return strings.LastIndexAny(file, `:\/`) < i
}

func anchorChkStat(file string) error {
	d, err := os.Stat(file)
	if err != nil {
		return err
	}
	if d.IsDir() {
		return fs.ErrPermission
	}
	return nil
}

func findAnchorExecutable(file string, exts []string) (string, error) {
	if len(exts) == 0 {
		return file, anchorChkStat(file)
	}
	if anchorHasExt(file) {
		if anchorChkStat(file) == nil {
			return file, nil
		}
	}
	for _, e := range exts {
		if f := file + e; anchorChkStat(f) == nil {
			return f, nil
		}
	}
	if anchorHasExt(file) {
		return "", fs.ErrNotExist
	}
	return "", exec.ErrNotFound
}
