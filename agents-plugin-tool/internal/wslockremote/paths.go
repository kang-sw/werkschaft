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

// ValidateRelPath applies the portable workspace rule to cwd and fetch.
func ValidateRelPath(p string) (string, error) {
	return validateRelPath(p, false)
}

// ValidateSyncRoot also accepts . for a full-worktree sync. Archive entries,
// cwd and fetch paths still use ValidateRelPath and cannot name the root.
func ValidateSyncRoot(p string) (string, error) {
	clean, err := validateRelPath(p, true)
	if err == nil {
		for _, part := range strings.Split(clean, "/") {
			if part == ".ws-staging" || part == ".ws-ephemeral" {
				return "", fmt.Errorf("sync root %q is reserved for worker-owned transfers", p)
			}
		}
	}
	return clean, err
}

func validateRelPath(p string, allowRoot bool) (string, error) {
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
	if p == "." && !allowRoot {
		return bad()
	}
	return p, nil
}

// Excludes use basename * and ? globs, or slash-separated segment globs rooted
// at the sync directory (an initial / also anchors a basename). A whole **
// segment matches zero or more segments. A final / matches directories only.
// Matches protect the entire subtree from sending and deletion. Classes,
// escapes, traversal and non-portable names are rejected.
// ValidateExcludes checks configured sync patterns using the transfer rules.
func ValidateExcludes(patterns []string) error { return validateExcludes(patterns) }

func validateExcludes(patterns []string) error {
	if len(patterns) > 128 {
		return fmt.Errorf("too many sync excludes")
	}
	for _, p := range patterns {
		q := strings.TrimSuffix(p, "/")
		if q == "" || len(p) > 256 || strings.ContainsAny(q, "\\[]\x00") {
			return fmt.Errorf("unsupported exclude %q", p)
		}
		q = strings.TrimPrefix(q, "/")
		for _, segment := range strings.Split(q, "/") {
			if segment == "" || segment == "." || strings.Contains(segment, "**") && segment != "**" {
				return fmt.Errorf("unsupported exclude %q", p)
			}
		}
		if _, err := ValidateRelPath(strings.NewReplacer("*", "x", "?", "x").Replace(q)); err != nil {
			return fmt.Errorf("exclude %q: %w", p, err)
		}
	}
	return nil
}

func excluded(name string, dir bool, patterns []string) bool {
	parts := strings.Split(name, "/")
	for i, part := range parts {
		isDir := i < len(parts)-1 || dir
		if isDir && (part == ".ws-staging" || part == ".ws-ephemeral") {
			return true
		}
		for _, pattern := range patterns {
			if strings.HasSuffix(pattern, "/") && !isDir {
				continue
			}
			p := strings.TrimSuffix(pattern, "/")
			if strings.Contains(p, "/") || p == "**" {
				if matchSegments(strings.Split(strings.TrimPrefix(p, "/"), "/"), parts[:i+1]) {
					return true
				}
			} else if ok, _ := path.Match(p, part); ok {
				return true
			}
		}
	}
	return false
}

func reservedSyncExcludes() []string { return []string{".ws-staging/", ".ws-ephemeral/"} }

// combineExcludes merges validated user excludes with internal excludes (such
// as scoped remote_links) into a fresh slice without counting internal entries
// against validateExcludes' 128-pattern user quota.
func combineExcludes(userExcludes, internalExcludes []string) []string {
	if len(userExcludes) == 0 && len(internalExcludes) == 0 {
		return nil
	}
	out := make([]string, 0, len(userExcludes)+len(internalExcludes))
	seen := make(map[string]bool, len(userExcludes)+len(internalExcludes))
	for _, p := range userExcludes {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, p := range internalExcludes {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

// Each ** step keeps only the reachable name prefixes, avoiding exponential
// backtracking on long paths or repeated recursive segments.
func matchSegments(pattern, name []string) bool {
	reachable := make([]bool, len(name)+1)
	reachable[0] = true
	for _, segment := range pattern {
		next := make([]bool, len(name)+1)
		for i := range reachable {
			if segment == "**" {
				next[i] = reachable[i] || i > 0 && next[i-1]
			} else if i > 0 && reachable[i-1] {
				next[i], _ = path.Match(segment, name[i-1])
			}
		}
		reachable = next
	}
	return reachable[len(name)]
}

// GNU rsync's interior /**/ requires a directory; our ** also matches zero
// segments. Emit both forms for interior **. A terminal /** protects its prefix
// itself, so reduce it to that anchored prefix (including the directory-only
// suffix when present). Bound argv growth for patterns with many interior **.
func rsyncExcludes(patterns []string) ([]string, error) {
	var out []string
	seen := make(map[string]bool)
	bytes := 0
	var expand func([]string, string) error
	expand = func(parts []string, suffix string) error {
		for i := 1; i < len(parts)-1; i++ {
			if parts[i] != "**" {
				continue
			}
			without := append(append([]string{}, parts[:i]...), parts[i+1:]...)
			if err := expand(without, suffix); err != nil {
				return err
			}
			// Mark a retained recursive segment so it is not expanded twice.
			parts = append([]string{}, parts...)
			parts[i] = "\x00"
		}
		p := strings.ReplaceAll(strings.Join(parts, "/"), "\x00", "**") + suffix
		if !seen[p] {
			bytes += len(p) + len("--exclude=") + 1
			if len(out) >= 1024 || bytes > 24<<10 {
				return fmt.Errorf("recursive sync excludes exceed rsync argv budget; use sync_driver tar")
			}
			seen[p] = true
			out = append(out, p)
		}
		return nil
	}
	for _, pattern := range patterns {
		suffix := ""
		if strings.HasSuffix(pattern, "/") {
			suffix = "/"
		}
		q := strings.TrimSuffix(pattern, "/")
		anchored := strings.HasPrefix(q, "/")
		parts := strings.Split(strings.TrimPrefix(q, "/"), "/")
		// Consecutive recursive segments have the same language as one **.
		compact := parts[:0]
		for _, p := range parts {
			if p == "**" && len(compact) > 0 && compact[len(compact)-1] == "**" {
				continue
			}
			compact = append(compact, p)
		}
		parts = compact
		if len(parts) > 1 && parts[len(parts)-1] == "**" {
			parts = parts[:len(parts)-1]
			anchored = true
		}
		if anchored {
			parts[0] = "/" + parts[0]
		}
		if err := expand(parts, suffix); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func syncRootInfo(root, rel string) (string, fs.FileInfo, error) {
	if rel == "." {
		i, err := os.Lstat(root)
		return root, i, err
	}
	return safeInfo(root, rel)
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
	if IsReparsePoint(root, i) {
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
		if !i.IsDir() || IsReparsePoint(cur, i) {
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
	if !i.IsDir() || IsReparsePoint(p, i) {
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
