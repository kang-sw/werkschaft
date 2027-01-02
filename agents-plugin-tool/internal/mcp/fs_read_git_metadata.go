package mcp

import (
	"os"
	"path/filepath"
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

// Internal metadata may not borrow authority through a symlink or reparse
// point, even in warn mode. In addition to this pre-open proof, its handle
// must name this exact path (or a proven no-reparse 8.3 equivalent on Windows).
func fsReadMetadataPath(path string) bool {
	if !fsReadWindowsNoReparseRaw(path) {
		return false
	}
	real, ok := fsReadPhysicalPath(path)
	return ok && fsReadSamePath(path, real)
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
	reach := fsWalkReach(o.protection)
	if reach == nil || !fsReadSamePathOrShort(repo, reach.root) || !fsReadMetadataPath(gitPath) {
		return nil
	}
	admin := fsReadMetadataResolve(repo, pointer)
	if !filepath.IsAbs(admin) || filepath.Base(filepath.Dir(admin)) != "worktrees" {
		return nil
	}
	common := filepath.Dir(filepath.Dir(admin))
	backlink, _, ok := o.readGitMetadata(fsReadMetadataResolve(admin, "gitdir"))
	back := filepath.FromSlash(strings.TrimSpace(string(backlink)))
	backPath := fsReadMetadataResolve(admin, back)
	if !ok || filepath.Clean(back) != back || !fsReadMetadataPath(backPath) || !fsReadSamePathOrShort(backPath, gitPath) {
		return nil
	}
	data, _, ok := o.readGitMetadata(fsReadMetadataResolve(admin, "commondir"))
	link := filepath.FromSlash(strings.TrimSpace(string(data)))
	if !ok || link != filepath.Join("..", "..") &&
		(filepath.Clean(link) != link || !fsReadSamePathOrShort(link, common)) {
		return nil
	}
	path := filepath.Join(common, "info", "exclude")
	data, info, ok := o.readGitMetadata(path)
	if !ok {
		return nil
	}
	return o.ignoreRulesFromInput(path, scope, data, info)
}
