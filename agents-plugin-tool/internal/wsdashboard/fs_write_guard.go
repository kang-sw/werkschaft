package wsdashboard

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// The write routes' guards beside the browsing rules (fs_write.go): the OS
// startup locations no write lands in, the denylist's spellings under the
// write's root, and the cancellable, plan-bound copy and removal steps.

var (
	errWritePersist = errors.New("an OS startup location is never written")
	errWriteChanged = errors.New("a source changed while it was copied")
	errWriteKept    = errors.New("copied, but the original kept entries it gained during the move")
)

// persistUnderHome are the per-user autostart folders and shell startup
// files, relative to a home, that run what they hold on their own: a write
// there would outlive the dashboard and run unasked.
var persistUnderHome = []string{
	"Library/LaunchAgents", "Library/LaunchDaemons", "Library/StartupItems",
	".config/autostart", ".config/systemd",
	"AppData/Roaming/Microsoft/Windows/Start Menu/Programs/Startup",
	".bashrc", ".bash_profile", ".bash_login", ".bash_logout",
	".zshrc", ".zshenv", ".zprofile", ".zlogin", ".zlogout", ".profile",
}

// persistSystem are the machine-wide ones. A path that is not absolute on
// this host ("/Library/..." on Windows) is left out.
var persistSystem = []string{
	"/Library/LaunchAgents", "/Library/LaunchDaemons", "/Library/StartupItems",
	"/etc/xdg/autostart", "/etc/systemd", "/etc/profile", "/etc/profile.d",
}

// persistGuard is one write request's view of the startup locations: their
// paths lowercased and clean, as spelled under each home the denylist
// knows (the environment's and its resolved spelling) and under each root
// of the write that is, by identity, one of their ancestors (a firmlink, a
// subst drive, a case or normalization spelling).
type persistGuard struct{ lower []string }

func persistBases(homes []string) []string {
	var bases []string
	add := func(p string) {
		if p = filepath.Clean(filepath.FromSlash(p)); p != "" && filepath.IsAbs(p) {
			bases = append(bases, p)
		}
	}
	for _, h := range homes {
		for _, rel := range persistUnderHome {
			add(filepath.Join(h, filepath.FromSlash(rel)))
		}
	}
	for _, p := range persistSystem {
		add(p)
	}
	for _, c := range []struct{ key, rel string }{
		{"APPDATA", "Microsoft/Windows/Start Menu/Programs/Startup"},
		{"PROGRAMDATA", "Microsoft/Windows/Start Menu/Programs/StartUp"},
		{"XDG_CONFIG_HOME", "autostart"}, {"XDG_CONFIG_HOME", "systemd"},
	} {
		if dir := os.Getenv(c.key); dir != "" {
			add(filepath.Join(dir, filepath.FromSlash(c.rel)))
		}
	}
	return bases
}

func newPersistGuard(homes []string, roots ...string) *persistGuard {
	bases := persistBases(homes)
	g := &persistGuard{}
	for _, b := range bases {
		g.lower = append(g.lower, strings.ToLower(b))
	}
	g.lower = append(g.lower, aliasSpellings(bases, roots)...)
	return g
}

// blocks reports whether a write creating path would land at or under a
// startup location; with ancestor, also whether path is a folder above one,
// which a moved folder (never walked: its contents keep their names) would
// bring into being.
func (g *persistGuard) blocks(path string, ancestor bool) bool {
	lower := strings.ToLower(filepath.Clean(path))
	for _, b := range g.lower {
		if atOrUnder(lower, b) || ancestor && atOrUnder(b, lower) {
			return true
		}
	}
	return false
}

// atOrUnder reports whether the clean path p is base or lies below it.
func atOrUnder(p, base string) bool {
	return p == base || len(p) > len(base) && strings.HasPrefix(p, base) &&
		(os.IsPathSeparator(base[len(base)-1]) || os.IsPathSeparator(p[len(base)]))
}

// aliasSpellings is each of bases, lowercased, as spelled under any of roots
// that is, by identity, the base or one of its ancestors: denySet.aliasRoots'
// rule for bases that need not exist. One stat per root and per distinct
// ancestor.
func aliasSpellings(bases, roots []string) []string {
	var infos []os.FileInfo
	var paths []string
	for _, r := range roots {
		if fi, err := os.Stat(r); err == nil {
			infos, paths = append(infos, fi), append(paths, filepath.Clean(r))
		}
	}
	if len(infos) == 0 {
		return nil
	}
	var out []string
	seen := map[string]os.FileInfo{}
	for _, base := range bases {
		for dir := base; ; dir = filepath.Dir(dir) {
			info, ok := seen[dir]
			if !ok {
				if fi, err := os.Stat(dir); err == nil {
					info = fi
				}
				seen[dir] = info
			}
			for i, ri := range infos {
				if info != nil && os.SameFile(info, ri) {
					if rel, err := filepath.Rel(dir, base); err == nil {
						out = append(out, strings.ToLower(filepath.Join(paths[i], rel)))
					}
				}
			}
			if filepath.Dir(dir) == dir {
				break
			}
		}
	}
	return out
}

// writeRoots is root as written and as resolved, for aliasRoots and
// newPersistGuard.
func writeRoots(root string) []string {
	roots := []string{filepath.Clean(root)}
	if real, err := filepath.EvalSymlinks(root); err == nil && real != roots[0] {
		roots = append(roots, real)
	}
	return roots
}

// copyChunk is how much copyCtx copies between two looks at the request.
const copyChunk = 8 << 20

// copyCtx copies in to out, stopping once ctx is done. io.CopyN keeps the
// kernel copy paths io.Copy takes for two files.
func copyCtx(ctx context.Context, out io.Writer, in io.Reader) (int64, error) {
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, err := io.CopyN(out, in, copyChunk)
		total += n
		if errors.Is(err, io.EOF) {
			return total, nil
		}
		if err != nil {
			return total, err
		}
	}
}

// samePlanned reports whether got is still the entry want describes.
//
// os.SameFile alone is no proof: Linux hands a freed inode number to the
// next file created, so a file deleted and recreated after the plan shares
// its device and inode. The entry planned also keeps its size and mtime.
func samePlanned(got, want fs.FileInfo) bool {
	return got != nil && want != nil && os.SameFile(got, want) &&
		got.Size() == want.Size() && got.ModTime().Equal(want.ModTime())
}

// openPlanned opens from for reading without following a last-element link
// or blocking on a FIFO (openNoFollow), and refuses the handle unless it is
// a regular file, the very file planned describes (when given, samePlanned),
// and no denied file by identity (a hardlink of a credential included).
func openPlanned(deny *denySet, from string, planned fs.FileInfo) (*os.File, fs.FileInfo, error) {
	in, err := openNoFollow(from)
	if err != nil {
		return nil, nil, err
	}
	info, err := in.Stat()
	switch {
	case err != nil:
	case !info.Mode().IsRegular():
		err = errWriteIrregular
	case planned != nil && !samePlanned(info, planned):
		err = errWriteChanged
	case deny != nil && deny.opened(info):
		err = errWriteDenied
	}
	if err != nil {
		in.Close()
		return nil, nil, err
	}
	return in, info, nil
}

// removePlanned removes a moved source after its cross-device copy, and
// only what was copied: top itself for a file, else plan's files, then its
// folders deepest first and top last, each with os.Remove and each only
// while it is still the entry planned. An entry the source gained after the
// plan (never copied) stays, and so does every folder holding one; each
// entry is checked with samePlanned.
func removePlanned(top string, info fs.FileInfo, plan *copyPlan) error {
	same := func(p string, want fs.FileInfo) bool {
		fi, err := os.Lstat(p)
		return err == nil && samePlanned(fi, want)
	}
	if info == nil {
		return errWriteKept
	}
	if !info.IsDir() {
		if !same(top, info) {
			return errWriteKept
		}
		return os.Remove(top)
	}
	var first error
	for i := len(plan.items) - 1; i >= 0; i-- {
		it := plan.items[i]
		if p := filepath.Join(top, it.rel); !it.dir && same(p, it.info) {
			if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) && first == nil {
				first = err
			}
		}
	}
	for i := len(plan.items) - 1; i >= 0; i-- {
		if it := plan.items[i]; it.dir {
			// A folder that is not empty holds what the plan never saw.
			os.Remove(filepath.Join(top, it.rel))
		}
	}
	if err := os.Remove(top); err != nil && !errors.Is(err, fs.ErrNotExist) && first == nil {
		first = errWriteKept
	}
	return first
}
