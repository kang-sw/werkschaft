package mcp

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsgit"
)

var worktreeCurrentOS = runtime.GOOS
var worktreeRemoveReserved = os.RemoveAll
var worktreeReservedPath = toWindowsExtendedPath

func isWindowsReservedSegment(seg string) bool {
	if seg == "." || seg == ".." {
		return false
	}
	if strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") {
		return true
	}
	base, _, _ := strings.Cut(seg, ".")
	base = strings.ToUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	if strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT") {
		switch base[3:] {
		case "0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³":
			return true
		}
	}
	return false
}
func hasWindowsReservedSegment(rel string) bool {
	for _, seg := range strings.FieldsFunc(rel, func(r rune) bool { return r == '/' || r == 92 }) {
		if isWindowsReservedSegment(seg) {
			return true
		}
	}
	return false
}
func toWindowsExtendedPath(p string) string {
	p = strings.ReplaceAll(p, "/", `\`)
	if strings.HasPrefix(p, `\\?\`) {
		return p
	}
	if strings.HasPrefix(p, `\\`) {
		return `\\?\UNC\` + p[2:]
	}
	return `\\?\` + p
}

// Git clean has no -z option. Decode its C-quoted line protocol instead.
func windowsCleanCandidates(out string) ([]string, error) {
	var paths []string
	for _, line := range strings.Split(out, "\n") {
		p, ok := strings.CutPrefix(line, "Would remove ")
		if !ok {
			continue
		}
		if strings.HasPrefix(p, `"`) {
			var err error
			p, err = strconv.Unquote(p)
			if err != nil {
				return nil, err
			}
		}
		p = strings.ReplaceAll(p, `\`, "/")
		if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, ":") {
			return nil, fmt.Errorf("unsafe clean candidate %q", p)
		}
		for _, seg := range strings.Split(p, "/") {
			if seg == ".." || seg == "." {
				return nil, fmt.Errorf("unsafe clean candidate %q", p)
			}
		}
		paths = append(paths, p)
	}
	return paths, nil
}
func recoverWindowsClean(ctx context.Context, runner wsgit.Runner, root string, clean []string) (bool, error) {
	dry := append([]string(nil), clean...)
	dry[1] = "-ffndx"
	out, err := runner.RunGit(ctx, root, noSubmoduleRecurse(append([]string{"-c", "core.longPaths=true"}, dry...)...)...)
	if err != nil {
		return false, err
	}
	candidates, err := windowsCleanCandidates(string(out))
	if err != nil {
		return false, err
	}
	removed := false
	for _, rel := range candidates {
		parts := strings.Split(strings.TrimSuffix(rel, "/"), "/")
		parent := root
		for _, part := range parts[:len(parts)-1] {
			parent = filepath.Join(parent, part)
			info, e := os.Lstat(worktreeReservedPath(parent))
			if e != nil {
				return removed, e
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return removed, fmt.Errorf("symlink ancestor in clean candidate %q", rel)
			}
		}
		full := worktreeReservedPath(filepath.Join(root, filepath.FromSlash(strings.TrimSuffix(rel, "/"))))
		if hasWindowsReservedSegment(rel) {
			if err := worktreeRemoveReserved(full); err != nil {
				return removed, err
			}
			removed = true
		} else if strings.HasSuffix(rel, "/") {
			err := filepath.WalkDir(full, func(p string, d fs.DirEntry, e error) error {
				if e != nil {
					return e
				}
				if p == full || !isWindowsReservedSegment(d.Name()) {
					return nil
				}
				if e := worktreeRemoveReserved(p); e != nil {
					return e
				}
				removed = true
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			})
			if err != nil {
				return removed, err
			}
		}
	}
	return removed, nil
}
