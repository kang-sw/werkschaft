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
var worktreeReservedLstat = os.Lstat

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
	// Preflight all candidates before deleting anything. Windows junctions can
	// report ModeDir|ModeIrregular rather than ModeSymlink in Go 1.23+.
	// Only plain directories may be ancestors or traversed directories.
	var removals []string
	for _, rel := range candidates {
		parts := strings.Split(strings.TrimSuffix(rel, "/"), "/")
		parent := root
		for i := 0; i < len(parts); i++ {
			info, e := worktreeReservedLstat(worktreeReservedPath(parent))
			if e != nil {
				return false, e
			}
			if info.Mode()&os.ModeType != os.ModeDir {
				return false, fmt.Errorf("non-regular directory in clean candidate %q", rel)
			}
			parent = filepath.Join(parent, parts[i])
		}
		full := worktreeReservedPath(parent)
		reserved := hasWindowsReservedSegment(rel)
		if !reserved && !strings.HasSuffix(rel, "/") {
			continue
		}
		info, e := worktreeReservedLstat(full)
		if e != nil {
			return false, e
		}
		if info.Mode()&os.ModeType != 0 && info.Mode()&os.ModeType != os.ModeDir {
			return false, fmt.Errorf("special clean candidate %q", rel)
		}
		if info.IsDir() {
			e = filepath.WalkDir(full, func(p string, d fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				entry, err := worktreeReservedLstat(p)
				if err != nil {
					return err
				}
				kind := entry.Mode() & os.ModeType
				if kind != 0 && kind != os.ModeDir {
					return fmt.Errorf("special entry in clean candidate %q", p)
				}
				if !reserved && isWindowsReservedSegment(d.Name()) {
					removals = append(removals, p)
				}
				return nil
			})
			if e != nil {
				return false, e
			}
		}
		if reserved {
			removals = append(removals, full)
		}
	}
	removed := false
	for _, p := range removals {
		if err := worktreeRemoveReserved(p); err != nil {
			return removed, err
		}
		removed = true
	}
	return removed, nil
}
