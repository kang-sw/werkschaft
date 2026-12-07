package wslockremote

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ValidateRelPath applies the portable workspace rule to cwd, sync and fetch.
func ValidateRelPath(p string) (string, error) {
	bad := func() (string, error) { return "", fmt.Errorf("unsafe relative path %q", p) }
	if p == "" || !utf8.ValidString(p) || strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\:<>\"|?*") {
		return bad()
	}
	for _, r := range p {
		if unicode.IsControl(r) {
			return bad()
		}
	}
	for _, s := range strings.Split(p, "/") {
		if s == ".." {
			return bad()
		}
		if s == "" || s == "." {
			continue
		}
		if strings.HasSuffix(s, ".") || strings.HasSuffix(s, " ") {
			return bad()
		}
		base := strings.ToUpper(strings.SplitN(s, ".", 2)[0])
		if base == "CON" || base == "PRN" || base == "AUX" || base == "NUL" || base == "CONIN$" || base == "CONOUT$" ||
			len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && strings.ContainsRune("123456789¹²³", rune(base[3])) {
			return bad()
		}
		if strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT") {
			suffix := base[3:]
			if suffix == "¹" || suffix == "²" || suffix == "³" {
				return bad()
			}
		}
	}
	p = path.Clean(p)
	if p == "." {
		return bad()
	}
	return p, nil
}

// Excludes use rsync's portable subset: basename * and ? globs, or literal
// /anchored/paths; a final / restricts a match to directories. A match protects
// the whole subtree from both sending and deletion. **, classes and escapes are
// rejected rather than acquiring transport-dependent meanings.
func validateExcludes(patterns []string) error {
	if len(patterns) > 128 {
		return fmt.Errorf("too many sync excludes")
	}
	for _, p := range patterns {
		q := strings.TrimSuffix(p, "/")
		if q == "" || len(p) > 256 || strings.ContainsAny(q, "\\[]\x00") || strings.Contains(q, "**") {
			return fmt.Errorf("unsupported exclude %q", p)
		}
		if strings.HasPrefix(q, "/") {
			if _, err := ValidateRelPath(q[1:]); err != nil {
				return fmt.Errorf("exclude %q: %w", p, err)
			}
		} else {
			if strings.Contains(q, "/") {
				return fmt.Errorf("exclude %q must be a basename glob or anchored /path", p)
			}
			if _, err := ValidateRelPath(strings.NewReplacer("*", "x", "?", "x").Replace(q)); err != nil {
				return fmt.Errorf("exclude %q: %w", p, err)
			}
		}
	}
	return nil
}

func excluded(name string, dir bool, patterns []string) bool {
	parts := strings.Split(name, "/")
	for i, part := range parts {
		isDir := i < len(parts)-1 || dir
		for _, pattern := range patterns {
			if strings.HasSuffix(pattern, "/") && !isDir {
				continue
			}
			p := strings.TrimSuffix(pattern, "/")
			if strings.HasPrefix(p, "/") {
				if strings.Join(parts[:i+1], "/") == p[1:] {
					return true
				}
			} else if ok, _ := path.Match(p, part); ok {
				return true
			}
		}
	}
	return false
}

func canonicalRoot(root string) (string, error) {
	if !filepath.IsAbs(root) {
		return "", fmt.Errorf("workspace root must be absolute: %q", root)
	}
	root = filepath.Clean(root)
	i, err := os.Lstat(root)
	if err != nil {
		return "", err
	}
	if i.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("workspace root must not be a symlink: %q", root)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	i, err = os.Stat(root)
	if err != nil {
		return "", err
	}
	if !i.IsDir() {
		return "", fmt.Errorf("workspace root is not a directory")
	}
	return root, nil
}

// checkedPath never traverses a symlink below the trusted, canonical root.
// The worker owns this tree during the critical section; concurrent malicious
// same-user mutation is outside that ownership boundary.
func checkedPath(root, rel string, createParents bool) (string, error) {
	rel, err := ValidateRelPath(rel)
	if err != nil {
		return "", err
	}
	parts := strings.Split(rel, "/")
	cur := root
	for _, part := range parts[:len(parts)-1] {
		cur = filepath.Join(cur, part)
		i, err := os.Lstat(cur)
		if os.IsNotExist(err) && createParents {
			err = os.Mkdir(cur, 0755)
			if err == nil {
				i, err = os.Lstat(cur)
			}
		}
		if err != nil {
			return "", err
		}
		if !i.IsDir() || i.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("symlink or non-directory parent %q", cur)
		}
	}
	return filepath.Join(cur, parts[len(parts)-1]), nil
}

func ensureDir(root, rel string) (string, error) {
	p, err := checkedPath(root, rel, true)
	if err != nil {
		return "", err
	}
	i, err := os.Lstat(p)
	if os.IsNotExist(err) {
		err = os.Mkdir(p, 0755)
		if err == nil {
			i, err = os.Lstat(p)
		}
	}
	if err != nil {
		return "", err
	}
	if !i.IsDir() || i.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("unsafe directory %q", rel)
	}
	return p, nil
}

func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func linkTarget(root, name, target string) (string, error) {
	if target == "" || strings.ContainsAny(target, "\\:") || strings.HasPrefix(target, "/") {
		return "", fmt.Errorf("symlink %q: use a relative in-tree target, got %q", name, target)
	}
	for _, r := range target {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("symlink %q has a control character", name)
		}
	}
	rel := path.Clean(path.Join(path.Dir(name), target))
	if rel == "." {
		return root, nil
	}
	if _, err := ValidateRelPath(rel); err != nil {
		return "", fmt.Errorf("symlink %q escapes its tree: %q", name, target)
	}
	return filepath.Join(root, filepath.FromSlash(rel)), nil
}

// Resolve every existing prefix, including chained links and dangling links'
// parents. EvalSymlinks alone would miss an escape through a missing leaf.
func checkLink(root, name, target string) error {
	p, err := linkTarget(root, name, target)
	if err != nil {
		return err
	}
	for {
		resolved, err := filepath.EvalSymlinks(p)
		if err == nil {
			if !within(root, resolved) {
				return fmt.Errorf("symlink %q resolves outside sync tree", name)
			}
			return nil
		}
		if !os.IsNotExist(err) {
			return fmt.Errorf("symlink %q: %w", name, err)
		}
		if p == root {
			return err
		}
		p = filepath.Dir(p)
	}
}

func safeInfo(root, rel string) (string, fs.FileInfo, error) {
	p, err := checkedPath(root, rel, false)
	if err != nil {
		return "", nil, err
	}
	i, err := os.Lstat(p)
	return p, i, err
}
