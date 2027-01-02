package mcp

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func fsWalkReach(p *fsProtection) *fsReadReach {
	if p == nil || p.guard == nil {
		return nil
	}
	return p.guard.reach
}

// Preserve the OS meaning of a raw link/.. directory spelling. filepath.Join
// would clean it before the next open and could select a different directory.
func fsWalkEntryPath(p *fsProtection, dir, name string) string {
	if fsWalkReach(p) != nil {
		return strings.TrimRight(dir, string(filepath.Separator)) + string(filepath.Separator) + name
	}
	return filepath.Join(dir, name)
}

func fsReadMetadataResolve(base, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return base + string(filepath.Separator) + path
}

func fsReadSamePath(a, b string) bool {
	return filepath.IsAbs(a) && filepath.IsAbs(b) && fsReadWithin(a, b) && fsReadWithin(b, a)
}

func fsReadSamePathOrShort(a, b string) bool {
	return fsReadSamePath(a, b) || (filepath.IsAbs(a) && filepath.IsAbs(b) && fsReadShortPathEqual(a, b))
}

func fsReadSamePathOrShortWith(a, b string, probe func(string) fsShortPathIdentity) bool {
	if probe == nil {
		return fsReadSamePathOrShort(a, b)
	}
	return fsReadSamePath(a, b) || (filepath.IsAbs(a) && filepath.IsAbs(b) && fsReadShortPathSame(a, b, probe))
}

// fsReadShortWorktreesParent verifies that parent (whose final segment is an
// 8.3 short name) refers to the exact same no-reparse directory as <common>\worktrees.
func fsReadShortWorktreesParent(parent, common string, probe func(string) fsShortPathIdentity) bool {
	if probe == nil {
		return false
	}
	vol, pSegs, ok := fsReadWindowsCleanSplit(parent)
	if !ok || len(pSegs) == 0 || !fsReadIsShortSegment(pSegs[len(pSegs)-1]) {
		return false
	}
	cVol, cSegs, cOK := fsReadWindowsCleanSplit(common)
	if !cOK || !strings.EqualFold(vol, cVol) || len(cSegs)+1 != len(pSegs) {
		return false
	}
	for i := range cSegs {
		if !strings.EqualFold(cSegs[i], pSegs[i]) {
			return false
		}
	}
	want := fsReadWindowsJoin(cVol, append(append([]string(nil), cSegs...), "worktrees"))
	dirProbe := func(path string) fsShortPathIdentity {
		id := probe(path)
		if !id.isDir {
			return fsShortPathIdentity{}
		}
		return id
	}
	return fsReadShortPathSame(parent, want, dirProbe)
}

// Internal metadata may not borrow authority through a symlink or reparse
// point, even in warn mode. In addition to this pre-open proof, its handle
// must name this exact path (or a proven no-reparse 8.3 equivalent on Windows).
func fsReadMetadataPath(path string) bool {
	return fsReadMetadataPathPlatform(path)
}

// fsReadRawNoSymlink inspects every raw path component before collapsing ".."
// on non-Windows hosts (matching Windows' fsReadWindowsNoReparsePath) so a
// symlink preceding ".." fails closed even when it resolves to the same dir.
func fsReadRawNoSymlink(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	vol := filepath.VolumeName(path)
	cur := vol + string(filepath.Separator)
	parts := strings.FieldsFunc(path[len(vol):], func(r rune) bool { return r == '/' || r == filepath.Separator })
	for _, part := range parts {
		switch part {
		case ".":
			continue
		case "..":
			cur = filepath.Dir(cur)
			continue
		}
		next := filepath.Join(cur, part)
		info, err := os.Lstat(next)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return false
		}
		cur = next
	}
	return true
}

func (o *fsWalkOptions) readGitMetadata(path string) ([]byte, os.FileInfo, bool) {
	// Share credential identities and scan counters with the user read; only
	// confinement is exempted, on these private, validated metadata inputs.
	guard := *o.protection.guard
	guard.reach = nil
	protection := &fsProtection{cred: o.protection.cred, guard: &guard}
	return o.readIgnoreInputProtected(path, 1<<20, protection, true)
}

// linkedIgnore reads only the bound worktree's own administrative linkage.
// A nested .git marker or an admitted external subtree cannot bootstrap this
// exception. The conventional worktrees/<id> layout and reciprocal gitdir file
// prove the connection before commondir or info/exclude can supply ignore rules.
// No authority is added to the caller's guard or the process-wide parse cache.
func (o *fsWalkOptions) linkedIgnore(repo, gitPath, pointer, scope string) []fsIgnoreRule {
	return o.linkedIgnoreWith(repo, gitPath, pointer, scope, fsReadShortWorktreesParent)
}

func (o *fsWalkOptions) linkedIgnoreWith(
	repo, gitPath, pointer, scope string,
	sameWorktreesParent func(parent, common string, probe func(string) fsShortPathIdentity) bool,
) []fsIgnoreRule {
	reach := fsWalkReach(o.protection)
	if reach == nil || !fsReadSamePathOrShortWith(repo, reach.root, reach.shortProbe) || !fsReadMetadataPath(gitPath) {
		return nil
	}
	admin := fsReadMetadataResolve(repo, pointer)
	if !filepath.IsAbs(admin) {
		return nil
	}
	parent := filepath.Dir(admin)
	// Reject trailing separator, ".", or ".." so raw admin's final segment
	// names the worktree entry directly under parent.
	if filepath.Dir(filepath.Clean(admin)) != parent {
		return nil
	}
	common := filepath.Dir(parent)
	if base := filepath.Base(parent); base != "worktrees" {
		if !fsReadIsShortSegment(base) {
			return nil
		}
		probe := reach.shortProbe
		if probe == nil {
			probe = fsReadShortPathDefaultProbe()
		}
		// Keep raw admin (not cleaned) below so reparse/junction defenses run unchanged.
		if probe == nil || !fsReadMetadataPath(admin) || (runtime.GOOS != "windows" && !fsReadRawNoSymlink(admin)) || sameWorktreesParent == nil || !sameWorktreesParent(parent, common, probe) {
			return nil
		}
	}
	backlink, _, ok := o.readGitMetadata(fsReadMetadataResolve(admin, "gitdir"))
	back := filepath.FromSlash(strings.TrimSpace(string(backlink)))
	backPath := fsReadMetadataResolve(admin, back)
	if !ok || filepath.Clean(back) != back || !fsReadMetadataPath(backPath) || !fsReadSamePathOrShortWith(backPath, gitPath, reach.shortProbe) {
		return nil
	}
	data, _, ok := o.readGitMetadata(fsReadMetadataResolve(admin, "commondir"))
	link := filepath.FromSlash(strings.TrimSpace(string(data)))
	if !ok || link != filepath.Join("..", "..") &&
		(filepath.Clean(link) != link || !fsReadSamePathOrShortWith(link, common, reach.shortProbe)) {
		return nil
	}
	path := filepath.Join(common, "info", "exclude")
	data, info, ok := o.readGitMetadata(path)
	if !ok {
		return nil
	}
	return o.ignoreRulesFromInput(path, scope, data, info)
}
