package wsattach

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wssensitive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// outsideAllowedFolders is the label-only rejection detail. It has no
// colon-space because attachmentTagError splits on the last delimiter.
const outsideAllowedFolders = "outside the allowed folders (worktree, session inbox, review/report/prompt artifact folders, or an existing outbox/ folder in the session scratchpad). Use an absolute path outside the worktree."

// Resolved retains the verified handle, so snapshotting never reopens a path.
// The caller must Close the file after taking its snapshot.
type Resolved struct {
	Path, Name string
	File       *os.File
	Size       int64
}

func (r Resolved) Close() error { return r.File.Close() }

func inside(path, root string, fold bool) bool {
	path = filepath.Clean(path)
	root = filepath.Clean(root)
	if fold {
		path = strings.ToLower(path)
		root = strings.ToLower(root)
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
func gitComponent(path string) bool {
	for _, part := range strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' }) {
		if strings.EqualFold(part, ".git") {
			return true
		}
	}
	return false
}

func Resolve(path string, roots []string) (res Resolved, err error) {
	name := SanitizeName(path)
	fail := func(reason string) (Resolved, error) { return Resolved{}, rejected(name, reason) }
	if len(roots) == 0 || path == "" || strings.ContainsRune(path, 0) {
		return fail(outsideAllowedFolders)
	}
	if gitComponent(path) {
		return fail("protected location")
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(roots[0], path)
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return fail(outsideAllowedFolders)
	}
	deny := newSensitivePaths()
	if gitComponent(path) || deny.blocked(path, nil) {
		return fail("protected location")
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fail("not a regular file")
	}
	if gitComponent(real) || deny.blocked(real, nil) {
		return fail("protected location")
	}
	rootIDs := make([]os.FileInfo, 0, len(roots))
	for _, root := range roots {
		if !filepath.IsAbs(root) {
			continue
		}
		r, err := filepath.EvalSymlinks(root)
		if err != nil {
			continue
		}
		if id, err := os.Stat(r); err == nil && id.IsDir() {
			rootIDs = append(rootIDs, id)
		}
	}
	if !containedBy(real, rootIDs) {
		return fail(outsideAllowedFolders)
	}
	info, err := os.Lstat(real)
	if err != nil || !info.Mode().IsRegular() {
		return fail("not a regular file")
	}
	if info.Size() > MaxPlaintext {
		return fail("too large (max 25 MiB)")
	}
	f, err := openRegular(real)
	if err != nil {
		return fail("not a regular file")
	}
	defer func() {
		if err != nil {
			_ = f.Close()
		}
	}()
	opened, statErr := f.Stat()
	if statErr != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return fail("not a regular file")
	}
	// Re-resolve after opening, so swapping an ancestor to an outside alias
	// cannot turn the initial containment check into authority for another file.
	again, resolveErr := filepath.EvalSymlinks(path)
	if resolveErr != nil || again != real {
		return fail(outsideAllowedFolders)
	}
	// A directory walk cannot prove the absence of a sensitive alias while
	// other processes rename entries. Accept only a known single-link file.
	if deny.blocked(real, opened) || !singleLink(f, opened) {
		return fail("protected location")
	}
	if opened.Size() > MaxPlaintext {
		return fail("too large (max 25 MiB)")
	}
	return Resolved{Path: real, Name: name, File: f, Size: opened.Size()}, nil
}

// Directory identity honors the actual volume's case rules. Lexical folding
// would grant access to a distinct case-variant sibling on sensitive volumes.
func containedBy(path string, roots []os.FileInfo) bool {
	for p := path; ; p = filepath.Dir(p) {
		info, err := os.Stat(p)
		if err != nil {
			return false
		}
		if info.IsDir() {
			for _, root := range roots {
				if os.SameFile(info, root) {
					return true
				}
			}
		}
		if filepath.Dir(p) == p {
			return false
		}
	}
}

type sensitivePaths struct {
	homes, bases []string
	ids          []os.FileInfo
}

func newSensitivePaths() sensitivePaths {
	var s sensitivePaths
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		s.homes = append(s.homes, home)
		if real, err := filepath.EvalSymlinks(home); err == nil && real != home {
			s.homes = append(s.homes, real)
		}
	}
	for _, home := range s.homes {
		for _, name := range wssensitive.HomeRelative() {
			s.bases = append(s.bases, filepath.Join(home, filepath.FromSlash(name)))
		}
	}
	if root, err := wsstate.CacheRoot(wsstate.Options{}); err == nil {
		s.bases = append(s.bases, filepath.Join(root, "dashboard"), filepath.Join(root, "auth"))
	}
	if p, err := wscred.DefaultPath(""); err == nil {
		s.bases = append(s.bases, filepath.Dir(p))
	}
	if p, err := wscred.DefaultSlotsRoot(""); err == nil {
		s.bases = append(s.bases, p)
	}
	s.bases = append(s.bases, wscred.RegisteredSlotDirs()...)
	for _, key := range []string{"GH_CONFIG_DIR", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE"} {
		if p := os.Getenv(key); p != "" {
			s.bases = append(s.bases, p)
		}
	}
	for _, e := range []struct{ key, name string }{{"XDG_CONFIG_HOME", "gh"}, {"XDG_CONFIG_HOME", "gcloud"}, {"APPDATA", "GitHub CLI"}, {"APPDATA", "gcloud"}, {"CODEX_HOME", "auth.json"}, {"CLAUDE_CONFIG_DIR", ".credentials.json"}, {"PI_CODING_AGENT_DIR", "auth.json"}} {
		if p := os.Getenv(e.key); p != "" {
			s.bases = append(s.bases, filepath.Join(p, e.name))
		}
	}
	s.bases = append(s.bases, filepath.SplitList(os.Getenv("KUBECONFIG"))...)
	for _, base := range s.bases {
		if info, err := os.Stat(base); err == nil {
			s.ids = append(s.ids, info)
		}
	}
	return s
}
func (s sensitivePaths) blocked(path string, opened os.FileInfo) bool {
	if runtime.GOOS == "linux" {
		parts := strings.Split(strings.TrimPrefix(filepath.Clean(path), "/"), "/")
		if len(parts) >= 3 && parts[0] == "proc" && parts[len(parts)-1] == "environ" && (len(parts) == 3 || len(parts) == 5 && parts[2] == "task") {
			return true
		}
	}
	for _, base := range s.bases {
		if base != "" && inside(path, base, true) {
			return true
		}
	}
	if len(s.homes) == 0 {
		p := "/" + strings.ToLower(filepath.ToSlash(path)) + "/"
		for _, name := range wssensitive.HomeRelative() {
			if strings.Contains(p, "/"+strings.ToLower(name)+"/") {
				return true
			}
		}
	}
	for p := path; ; p = filepath.Dir(p) {
		info := opened
		if p != path || info == nil {
			info, _ = os.Stat(p)
		}
		if info != nil {
			for _, id := range s.ids {
				if os.SameFile(info, id) {
					return true
				}
			}
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	return false
}
