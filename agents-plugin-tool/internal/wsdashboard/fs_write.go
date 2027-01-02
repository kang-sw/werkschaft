package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// The explorer's write operations (fs/copy, fs/move: fs_write_route.go;
// fs/upload: fs_upload_route.go). These are the only dashboard routes that
// write into a browsing root, so every one keeps the same data-safety rules:
//
//   - Nothing is overwritten. A name that is taken in the target folder gets
//     a " (n)" suffix before its extension ("a (1).txt"; a folder or a name
//     without an extension: "a (1)"), and the name is claimed atomically: a
//     file with O_CREATE|O_EXCL, a folder with os.Mkdir, a move with a rename
//     that refuses an existing target (renameNoReplace, fs_rename_*.go).
//   - Nothing under .git is read for a write or written: a source, a target
//     folder or an uploaded path with a ".git" element (any letter case, a
//     Windows trailing dot or space, an NTFS stream suffix) is refused, as
//     the path is named and as it resolves, and so is a copied tree that
//     holds one or a moved folder with a .git entry of its own.
//   - Every source and the target folder lie inside the browsing root
//     lexically and once resolved through every symlink (containedEntry),
//     and pass the request's sensitive-path denylist (fileViewer: none for
//     the local owner; denySet.localPath) for the very
//     path the write uses. Below a copied folder each entry passes it too:
//     by string under the root as written and as resolved (aliasRoots), and
//     by identity (denySet.opened), so a hardlink of a credential or an
//     aliased spelling of a denied folder is refused. A copy never follows
//     a symlink below the entries the request names: such links and special
//     files are skipped and counted. A file is read only through a handle
//     that is still the regular file the plan saw (openPlanned).
//   - Nothing is written into an OS autostart or shell startup location
//     (persistGuard, fs_write_guard.go), whatever the root.
//   - A folder never goes into itself or below itself, decided by file
//     identity up the target's ancestors, so a differently cased or linked
//     spelling cannot hide it.
//   - A request is validated whole before anything is written, and an entry
//     whose copy fails part way is removed again: only what the request
//     created is ever removed. A move removes its source only after a
//     cross-device copy of it completed, and then only the entries copied
//     (removePlanned).
//
// An entry from outside the browsing root (a file dropped from the OS file
// manager, or pasted) arrives by upload, as bytes: no route takes a host path
// from outside the root, so an outside source can only be copied, never
// moved or changed.

const (
	// fsWriteMaxEntries bounds the entries one copy request creates.
	fsWriteMaxEntries = 20000
	// fsWriteMaxBytes bounds the bytes one copy request writes.
	fsWriteMaxBytes = 4 << 30
	// fsWriteNameTries bounds the " (n)" suffixes tried for one name.
	fsWriteNameTries = 1000
)

var (
	errWriteGit       = errors.New("a .git path is never written")
	errWriteDenied    = errors.New("a sensitive path is never written")
	errWriteTooLarge  = errors.New("the request is too large")
	errWriteNoName    = errors.New("no free name in the target folder")
	errWriteLinks     = errors.New("a folder holding links or special files cannot be moved across devices")
	errWriteIrregular = errors.New("not a regular file")
)

// gitSegment reports whether any element of p, under either separator, is
// ".git" in any letter case. Windows resolves ".git." and ".git " to .git and
// ".git::$INDEX_ALLOCATION" to its directory stream, so a trailing dot or
// space and a ":" suffix are dropped first.
func gitSegment(p string) bool {
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if i := strings.IndexByte(seg, ':'); i >= 0 {
			seg = seg[:i]
		}
		if strings.EqualFold(strings.TrimRight(seg, ". "), ".git") {
			return true
		}
	}
	return false
}

// suffixedName is name with the collision suffix n: name itself for 0,
// "base (n).ext" for a file with an extension, "name (n)" for a folder, a
// name without an extension, or a dot name (".env (1)").
func suffixedName(name string, n int, dir bool) string {
	if n == 0 {
		return name
	}
	ext := ""
	if !dir {
		if ext = filepath.Ext(name); ext == name {
			ext = ""
		}
	}
	return fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), n, ext)
}

// allocate claims name in dir, else the first free suffixedName: try claims
// one candidate path atomically and answers fs.ErrExist when it is taken.
// Any other error stops the search.
func allocate(dir, name string, isDir bool, try func(path string) error) (string, error) {
	for n := 0; n < fsWriteNameTries; n++ {
		p := filepath.Join(dir, suffixedName(name, n, isDir))
		err := try(p)
		if err == nil {
			return p, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	return "", errWriteNoName
}

// createUnique creates a new file named name, or its first free suffixed
// name, in dir.
func createUnique(dir, name string, perm fs.FileMode) (*os.File, string, error) {
	var f *os.File
	p, err := allocate(dir, name, false, func(p string) error {
		var err error
		f, err = os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		return err
	})
	return f, p, err
}

// mkdirUnique creates a new folder named name, or its first free suffixed
// name, in dir.
func mkdirUnique(dir, name string, perm fs.FileMode) (string, error) {
	return allocate(dir, name, true, func(p string) error { return os.Mkdir(p, perm) })
}

// renameChecked is the rename for a file system without an atomic
// no-replace rename: it refuses an existing target, then renames.
func renameChecked(from, to string) error {
	if _, err := os.Lstat(to); err == nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: fs.ErrExist}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.Rename(from, to)
}

// writeSource is one validated source entry.
type writeSource struct {
	name  string // the entry's own name, which a copy or a move keeps
	entry string // the entry itself, a link left unresolved: its resolved folder and its name
	real  string // the entry resolved through every link
	link  bool   // entry is a symlink
	dir   bool   // real is a folder
	info  fs.FileInfo
}

// writeSources checks every path of paths under root as the package comment
// lists, and returns the sources in request order, without repeats.
func writeSources(deny *denySet, root string, paths []string) ([]writeSource, bool) {
	out := make([]writeSource, 0, len(paths))
	seen := make(map[string]bool, len(paths))
	for _, p := range paths {
		if p == "" || p == "." || len(p) > openTargetMax || gitSegment(p) {
			return nil, false
		}
		rel, ok := relativeInside(root, p)
		if !ok {
			return nil, false
		}
		parent, ok := containedEntry(root, filepath.Dir(rel))
		if !ok {
			return nil, false
		}
		name := filepath.Base(rel)
		entry := filepath.Join(parent, name)
		li, err := os.Lstat(entry)
		if err != nil {
			return nil, false
		}
		real, ok := containedEntry(root, rel)
		if !ok {
			return nil, false
		}
		// The denylist checks the path the write uses (root joined with rel,
		// absolute, so no "~/" expansion can make it check another).
		if _, _, ok := deny.localPath(root, filepath.Join(filepath.Clean(root), rel)); !ok || deny.lexical(entry) {
			return nil, false
		}
		info, err := os.Stat(real)
		if err != nil || !(info.IsDir() || info.Mode().IsRegular()) || gitSegment(entry) || gitSegment(real) {
			return nil, false
		}
		if seen[entry] {
			continue
		}
		seen[entry] = true
		out = append(out, writeSource{name: name, entry: entry, real: real, link: li.Mode()&fs.ModeSymlink != 0, dir: info.IsDir(), info: info})
	}
	return out, true
}

// writeDest resolves dest ("" or "." is root itself) to the existing folder
// inside root a write goes into.
func writeDest(deny *denySet, root, dest string) (string, bool) {
	if dest == "." {
		dest = ""
	}
	if len(dest) > openTargetMax || gitSegment(dest) {
		return "", false
	}
	real, ok := containedEntry(root, dest)
	if !ok {
		return "", false
	}
	// As writeSources: the denylist checks the folder written, absolute.
	named := filepath.Clean(root)
	if dest != "" {
		rel, ok := relativeInside(root, dest)
		if !ok {
			return "", false
		}
		named = filepath.Join(named, rel)
	}
	if _, _, ok := deny.localPath(root, named); !ok {
		return "", false
	}
	info, err := os.Stat(real)
	if err != nil || !info.IsDir() || gitSegment(real) {
		return "", false
	}
	return real, true
}

// within reports whether the resolved folder dir is the folder info
// describes or lies below it, by file identity all the way up.
func within(dir string, info os.FileInfo) bool {
	for cur := dir; ; {
		if fi, err := os.Stat(cur); err == nil && os.SameFile(fi, info) {
			return true
		}
		up := filepath.Dir(cur)
		if up == cur {
			return false
		}
		cur = up
	}
}

// sameFolder reports whether a and b are the same folder by identity.
func sameFolder(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	return err == nil && os.SameFile(ai, bi)
}

// hasGitChild reports whether the folder dir holds a .git entry of its own,
// in any letter case. It reads dir's names only, never deeper.
func hasGitChild(dir string) (bool, error) {
	f, err := os.Open(dir)
	if err != nil {
		return false, err
	}
	defer f.Close()
	names, err := f.Readdirnames(-1)
	if err != nil {
		return false, err
	}
	for _, n := range names {
		if gitSegment(n) {
			return true, nil
		}
	}
	return false, nil
}

// copyItem is one entry below a copied folder, and its identity as the plan
// found it.
type copyItem struct {
	rel  string
	dir  bool
	info fs.FileInfo
}

// copyPlan is what copying one folder creates, found before anything is
// written: its entries in creation order (a folder before its contents),
// their bytes, and the links and special files it skips.
type copyPlan struct {
	items   []copyItem
	bytes   int64
	skipped int
}

// walk adds the entries below src's rel to p. It refuses a .git entry and a
// denied path, by string and by identity, and stops at the request's bounds
// or once ctx is done; entries already counted by other plans of the
// request come in through budget.
func (p *copyPlan) walk(ctx context.Context, deny *denySet, src, rel string, budget *int) error {
	ents, err := os.ReadDir(filepath.Join(src, rel))
	if err != nil {
		return err
	}
	for _, e := range ents {
		if err := ctx.Err(); err != nil {
			return err
		}
		child := filepath.Join(rel, e.Name())
		if gitSegment(e.Name()) {
			return errWriteGit
		}
		if deny.lexical(filepath.Join(src, child)) {
			return errWriteDenied
		}
		t := e.Type()
		if !t.IsDir() && !t.IsRegular() {
			p.skipped++
			continue
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		if deny.opened(info) {
			return errWriteDenied
		}
		if *budget--; *budget < 0 {
			return errWriteTooLarge
		}
		p.items = append(p.items, copyItem{rel: child, dir: t.IsDir(), info: info})
		if t.IsDir() {
			if err := p.walk(ctx, deny, src, child, budget); err != nil {
				return err
			}
			continue
		}
		if p.bytes += info.Size(); p.bytes > fsWriteMaxBytes {
			return errWriteTooLarge
		}
	}
	return nil
}

func dirPerm(m fs.FileMode) fs.FileMode  { return m.Perm() | 0o700 }
func filePerm(m fs.FileMode) fs.FileMode { return m.Perm() | 0o600 }

// fillFile copies in to out, closes out, gives it keep's modification time
// when keep is set, and removes path on failure.
func fillFile(ctx context.Context, out *os.File, path string, in io.Reader, keep fs.FileInfo) error {
	_, err := copyCtx(ctx, out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && keep != nil {
		err = os.Chtimes(path, keep.ModTime(), keep.ModTime())
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}

// runCopy copies src into the folder dest under its own name or the first
// free suffixed one, following plan for a folder, and returns the entry it
// created. A failed or cancelled copy removes what it created. keepTimes
// keeps each file's modification time (a move's copy).
func runCopy(ctx context.Context, deny *denySet, src writeSource, plan *copyPlan, dest string, keepTimes bool) (string, error) {
	if !src.dir {
		in, info, err := openPlanned(deny, src.real, src.info)
		if err != nil {
			return "", err
		}
		defer in.Close()
		out, path, err := createUnique(dest, src.name, filePerm(info.Mode()))
		if err != nil {
			return "", err
		}
		if !keepTimes {
			info = nil
		}
		return path, fillFile(ctx, out, path, in, info)
	}
	info, err := os.Stat(src.real)
	if err != nil {
		return "", err
	}
	top, err := mkdirUnique(dest, src.name, dirPerm(info.Mode()))
	if err != nil {
		return "", err
	}
	for _, it := range plan.items {
		to := filepath.Join(top, it.rel)
		if err = ctx.Err(); err == nil && it.dir {
			err = os.Mkdir(to, dirPerm(it.info.Mode()))
		} else if err == nil {
			err = copyFile(ctx, deny, filepath.Join(src.real, it.rel), to, it.info, keepTimes)
		}
		if err != nil {
			os.RemoveAll(top)
			return "", err
		}
	}
	return top, nil
}

// copyFile copies the regular file from, still the file planned describes,
// to the new file to.
func copyFile(ctx context.Context, deny *denySet, from, to string, planned fs.FileInfo, keepTimes bool) error {
	in, info, err := openPlanned(deny, from, planned)
	if err != nil {
		return err
	}
	defer in.Close()
	// resource-close:allow fillFile takes ownership and closes out before Chtimes/Remove
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, filePerm(info.Mode()))
	if err != nil {
		return err
	}
	if !keepTimes {
		info = nil
	}
	return fillFile(ctx, out, to, in, info)
}

// runMove moves src into the folder dest under its own name or the first
// free suffixed one: a rename that never replaces, or across devices a
// complete copy followed by the removal of what it copied.
func runMove(ctx context.Context, deny *denySet, src writeSource, dest string) (string, error) {
	path, err := allocate(dest, src.name, src.dir && !src.link, func(p string) error { return renameNoReplace(src.entry, p) })
	if err == nil || !crossDevice(err) {
		return path, err
	}
	if src.link {
		return "", errWriteLinks
	}
	moved := src
	moved.real = src.entry
	plan := &copyPlan{}
	if src.dir {
		budget := fsWriteMaxEntries
		if err := plan.walk(ctx, deny, src.entry, "", &budget); err != nil {
			return "", err
		}
		if plan.skipped > 0 {
			return "", errWriteLinks
		}
	}
	created, err := runCopy(ctx, deny, moved, plan, dest, true)
	if err != nil {
		return "", err
	}
	if err := removePlanned(src.entry, src.info, plan); err != nil {
		if errors.Is(err, errWriteKept) {
			return created, err
		}
		return created, fmt.Errorf("copied, but the original could not be removed: %w", err)
	}
	return created, nil
}

// writeCause is err without the host paths an *fs.PathError or an
// *os.LinkError adds, for an answer the page shows.
func writeCause(err error) error {
	var pe *fs.PathError
	var le *os.LinkError
	switch {
	case errors.As(err, &pe):
		return pe.Err
	case errors.As(err, &le):
		return le.Err
	}
	return err
}
