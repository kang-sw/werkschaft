package mcp

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// fs_cache_guard.go closes the ws cache root and the daemon state directory
// to the fs.* read tools by default. Only named workflow artifacts stay
// readable:
//
//   - cache root: proj/<key>/{review-paths,report-paths,prompt-paths}/**,
//     proj/<key>/shared/docs/** and scratch/<scratch-id>/**, for any caller;
//   - daemon state: exact regular files only, never a listing or a walk —
//     sessions/<id>/inbox/attachments/<attachment> when <id> is the bound
//     caller's reply ID or on its session lineage, or (fs.read only) the
//     owning Lead of a live silent non-board router explorer,
//     sessions/<own-id>/<import file> for the bound caller alone, and
//     ws/daemon.screenshot captures (sessions/<id>/screenshots/<shot> for the
//     connection's conversation, the caller or its lineage;
//     screenshots/<shot> for any caller).
//
// Every other path beneath a guarded root is refused, including files the
// daemon adds later. Paths are judged by their lexical spelling, their
// symlink-resolved spelling and, where the platform reports it, the opened
// handle's own path; a walk judges each entry by name against both the walked
// and the opened directory spelling, so a refused entry is neither opened nor
// listed.

var (
	errFSCacheProtected  = errors.New("the ws cache and daemon state directories are protected; only workflow artifacts are readable")
	errFSImportProtected = errors.New("session-private import files are protected")
)

// fsScreenshotName is the file name ws/daemon.screenshot allocates.
var fsScreenshotName = regexp.MustCompile(`^shot-[0-9]+-[0-9a-f]{16}\.png$`)

// fsGuardVerdict is the cache guard's judgement of one path.
type fsGuardVerdict int

const (
	// fsGuardOutside: the path is beneath no guarded root.
	fsGuardOutside fsGuardVerdict = iota
	// fsGuardAllow: a workflow artifact subtree; listings and walks included.
	fsGuardAllow
	// fsGuardFile: an exact regular file; never a directory, listing or walk.
	fsGuardFile
	// fsGuardDeny: protected cache or daemon state.
	fsGuardDeny
	// fsGuardDenyImport: another session's (or a keyless caller's) import
	// file, or the import staging area.
	fsGuardDenyImport
)

// fsGuardRoot is one guarded root spelling, split into comparison segments.
type fsGuardRoot struct {
	segments []string
	// state marks a daemon state directory; otherwise a cache root.
	state bool
}

// fsCacheGuard is one fs.* call's view of the guarded roots and of the
// caller's session identity. Roots are resolved once per call; lineage reply
// IDs only when a path names a session other than the caller's own.
type fsCacheGuard struct {
	roots []fsGuardRoot
	// reach tightens only the four fs read tools; nil preserves legacy checks.
	reach *fsReadReach
	// bound reports a resolved session key; own is its reply ID.
	bound bool
	own   string
	// conversation is the connection's hosted conversation ID, which names
	// its screenshot directory even for a keyless call.
	conversation string
	lineage      func() []string
	lineageIDs   []string
	lineageRead  bool
	// exploreLead, set only for fs.read, names a live silent explorer's
	// owning Lead ("" otherwise). It is consulted on every judgement, so
	// each of the lexical, resolved and opened checks re-proves ownership.
	exploreLead func() string
}

// newFSCacheGuard resolves the guarded roots for one fs.* call by the
// session key (empty for a keyless call). The roots are the caller's and this
// process's cache roots, the default-home cache root, the daemon state
// directory and each cache root's state directory, in their literal and
// symlink-resolved spellings.
func (s *Server) newFSCacheGuard(key string) *fsCacheGuard {
	g := &fsCacheGuard{conversation: s.conversation}
	if strings.TrimSpace(key) != "" {
		g.bound = true
		g.own = s.mailboxReplyID(key)
		g.lineage = func() []string {
			if s.sessions == nil {
				return nil
			}
			keys := s.sessions.lineageKeys(key)
			ids := make([]string, 0, len(keys))
			for _, k := range keys {
				ids = append(ids, s.mailboxReplyID(k))
			}
			return ids
		}
	}
	var caches, states []string
	if root, err := wsstate.CacheRoot(s.stateOptions()); err == nil {
		caches = append(caches, root)
	}
	if root, err := wsstate.CacheRoot(wsstate.Options{}); err == nil {
		caches = append(caches, root)
	}
	homes := []string{s.getenv("HOME")}
	if home, err := os.UserHomeDir(); err == nil {
		homes = append(homes, home)
	}
	for _, home := range homes {
		if home != "" && filepath.IsAbs(home) {
			caches = append(caches, filepath.Join(home, ".cache", wsstate.DefaultCacheDirName))
		}
	}
	if dir, err := s.dashboard.stateDir(); err == nil {
		states = append(states, dir)
	}
	for _, cache := range caches {
		if dir, err := wsdashboard.Dir(cache); err == nil {
			states = append(states, dir, filepath.Join(cache, filepath.Base(dir)))
		}
	}
	seen := map[string]bool{}
	// Resolve each cleaned literal once within this request, even when it is
	// both a cache and a state root. Never reuse resolutions across calls.
	resolved := map[string]string{}
	add := func(path string, state bool) {
		if path == "" || !filepath.IsAbs(path) {
			return
		}
		path = filepath.Clean(path)
		real, ok := resolved[path]
		if !ok {
			real = fsGuardResolve(path)
			resolved[path] = real
		}
		for _, spelling := range []string{path, real} {
			segments := fsGuardSegments(spelling)
			id := strings.ToLower(strings.Join(segments, "/"))
			if state {
				id = "state:" + id
			}
			if !seen[id] {
				seen[id] = true
				g.roots = append(g.roots, fsGuardRoot{segments: segments, state: state})
			}
		}
	}
	for _, cache := range caches {
		add(cache, false)
	}
	for _, state := range states {
		add(state, true)
	}
	return g
}

// fsGuardSegments splits path into the segments the guard compares. Windows
// device prefixes are dropped and, on macOS, the data-volume firmlink prefix.
// Root segments compare case-insensitively; artifact segments exactly.
func fsGuardSegments(path string) []string {
	path = filepath.ToSlash(filepath.Clean(wsstate.LocalDrivePath(path)))
	if runtime.GOOS == "darwin" {
		const firmlink = "/System/Volumes/Data"
		if len(path) > len(firmlink) && strings.EqualFold(path[:len(firmlink)], firmlink) && path[len(firmlink)] == '/' {
			path = path[len(firmlink):]
		}
	}
	return strings.Split(path, "/")
}

// fsGuardResolve is path with its symlinks resolved. When path does not
// exist, its deepest existing ancestor is resolved instead (following a
// dangling link's target a bounded number of times), so a missing name below
// a link into a guarded root is still judged there and its absence is not
// revealed.
func fsGuardResolve(path string) string {
	path = filepath.Clean(path)
	current := path
	var suffix []string
	for hops := 0; ; {
		if real, err := filepath.EvalSymlinks(current); err == nil {
			for i := len(suffix) - 1; i >= 0; i-- {
				real = filepath.Join(real, suffix[i])
			}
			return filepath.Clean(real)
		}
		if info, err := os.Lstat(current); err == nil && info.Mode()&os.ModeSymlink != 0 && hops < 40 {
			if target, err := os.Readlink(current); err == nil {
				hops++
				if !filepath.IsAbs(target) {
					target = filepath.Join(filepath.Dir(current), target)
				}
				current = filepath.Clean(target)
				continue
			}
		}
		parent := filepath.Dir(current)
		if parent == current {
			return path
		}
		suffix = append(suffix, filepath.Base(current))
		current = parent
	}
}

// classify judges one absolute path by the most specific guarded root it
// lies beneath; a state directory wins a tie with a cache root.
func (g *fsCacheGuard) classify(path string) fsGuardVerdict {
	segments := fsGuardSegments(path)
	best := -1
	for i, root := range g.roots {
		if len(root.segments) > len(segments) || !fsGuardPrefix(root.segments, segments) {
			continue
		}
		if best < 0 || len(root.segments) > len(g.roots[best].segments) ||
			(len(root.segments) == len(g.roots[best].segments) && root.state) {
			best = i
		}
	}
	if best < 0 {
		return fsGuardOutside
	}
	rel := segments[len(g.roots[best].segments):]
	// Windows names are case-insensitive; other hosts keep exact artifact names.
	if runtime.GOOS == "windows" {
		rel = slices.Clone(rel)
		for i := range rel {
			rel[i] = strings.ToLower(rel[i])
		}
	}
	if g.roots[best].state {
		return g.classifyState(rel)
	}
	return fsGuardClassifyCache(rel)
}

func fsGuardPrefix(root, path []string) bool {
	for i, segment := range root {
		if !strings.EqualFold(segment, path[i]) {
			return false
		}
	}
	return true
}

// fsGuardClassifyCache judges a path relative to a cache root. The artifact
// subtrees are caller-independent: path.generate and playbook.render write
// proj/<worktree-key>/{review,report,prompt}-paths, project docs live in
// proj/<project-key>/shared/docs, and scratch/<id> is the shared scratchpad.
func fsGuardClassifyCache(rel []string) fsGuardVerdict {
	if len(rel) >= 3 && rel[0] == "proj" && rel[1] != "" && rel[1] != "." && rel[1] != ".." {
		switch rel[2] {
		case "review-paths", "report-paths", "prompt-paths":
			return fsGuardAllow
		case "shared":
			if len(rel) >= 4 && rel[3] == "docs" {
				return fsGuardAllow
			}
		}
	}
	if len(rel) >= 2 && rel[0] == "scratch" && wsstate.ValidScratchSegment(rel[1]) {
		return fsGuardAllow
	}
	return fsGuardDeny
}

// classifyState judges a path relative to a daemon state directory.
func (g *fsCacheGuard) classifyState(rel []string) fsGuardVerdict {
	if len(rel) == 0 {
		return fsGuardDeny
	}
	if wsstate.IsImportStagingDir(rel[0]) {
		return fsGuardDenyImport
	}
	switch rel[0] {
	case "screenshots":
		if len(rel) == 2 && fsScreenshotName.MatchString(rel[1]) {
			return fsGuardFile
		}
		return fsGuardDeny
	case "sessions":
	default:
		return fsGuardDeny
	}
	if len(rel) < 3 || rel[1] == "" {
		return fsGuardDeny
	}
	id := rel[1]
	switch {
	case len(rel) == 3 && wsstate.IsSessionImportFile(rel[2]):
		// Import files keep bound-caller-only ownership: no lineage, no
		// keyless access.
		if g.bound && id == g.own {
			return fsGuardFile
		}
		return fsGuardDenyImport
	case len(rel) == 5 && rel[2] == "inbox" && rel[3] == "attachments" &&
		(wsinbox.ValidAttachmentName(rel[4]) || wsinbox.ValidTextAttachmentName(rel[4]) || wsinbox.ValidBinaryAttachmentName(rel[4])):
		if g.related(id) || g.exploreOwns(id) {
			return fsGuardFile
		}
	case len(rel) == 4 && rel[2] == "screenshots" && fsScreenshotName.MatchString(rel[3]):
		if (g.conversation != "" && id == g.conversation) || g.related(id) {
			return fsGuardFile
		}
	}
	return fsGuardDeny
}

// related reports whether reply ID id is the bound caller's own or belongs
// to a session on its lineage (the walk isAncestor follows). A keyless call
// relates to no session.
func (g *fsCacheGuard) related(id string) bool {
	if !g.bound || id == "" {
		return false
	}
	if id == g.own {
		return true
	}
	if !g.lineageRead {
		g.lineageRead = true
		if g.lineage != nil {
			g.lineageIDs = g.lineage()
		}
	}
	return slices.Contains(g.lineageIDs, id)
}

// exploreOwns reports whether reply ID id is the live owning Lead of a
// silent explorer reading through fs.read. It adds no lineage.
func (g *fsCacheGuard) exploreOwns(id string) bool {
	return g.exploreLead != nil && id != "" && g.exploreLead() == id
}

func fsGuardRefusal(v fsGuardVerdict) error {
	switch v {
	case fsGuardDeny:
		return errFSCacheProtected
	case fsGuardDenyImport:
		return errFSImportProtected
	}
	return nil
}

// checkPath judges a requested path by its lexical and its resolved
// spelling; both must pass. It runs before any stat, so a refused path is
// refused whether or not it exists.
func (g *fsCacheGuard) checkPath(path string) error {
	lexical := filepath.Clean(path)
	if err := fsGuardRefusal(g.classify(lexical)); err != nil {
		return err
	}
	if real := fsGuardResolve(lexical); real != lexical {
		return fsGuardRefusal(g.classify(real))
	}
	return nil
}

// execVerdict maps g.classify(path) on the exact spelling without resolving
// symlinks again; execjob supplies every lexical and resolved operand spelling.
func (g *fsCacheGuard) execVerdict(path string) execjob.CacheVerdict {
	if g == nil {
		return execjob.CacheProtected
	}
	switch g.classify(path) {
	case fsGuardOutside:
		return execjob.CacheOutside
	case fsGuardAllow, fsGuardFile:
		return execjob.CacheArtifact
	case fsGuardDeny, fsGuardDenyImport:
		return execjob.CacheProtected
	default:
		return execjob.CacheProtected
	}
}

// checkOpened judges an opened handle by the path the platform reports for
// it. An exact-file grant admits only a regular file.
func (g *fsCacheGuard) checkOpened(handlePath string, info os.FileInfo) error {
	v := g.classify(handlePath)
	if v == fsGuardFile && !info.Mode().IsRegular() {
		return errFSCacheProtected
	}
	return fsGuardRefusal(v)
}

// hidesEntry reports whether a listed or walked entry must be skipped. Only
// artifact subtrees and unguarded paths are enumerable; exact-file grants are
// never reached through a listing.
func (g *fsCacheGuard) hidesEntry(path string) bool {
	v := g.classify(path)
	return v != fsGuardOutside && v != fsGuardAllow
}

const fsVerifiedDirCap = 256

// fsProtection is one fs.* call's path policy: the provider and native
// credential checks shared with other readers, composed with the call's cache
// guard (nil for none).
type fsProtection struct {
	cred  *wsdashboard.ProviderCredentialProtection
	guard *fsCacheGuard
	// opened and openedPath remember the handle CheckOpened last resolved,
	// so a directory read can judge its entries by the opened spelling.
	opened       *os.File
	openedPath   string
	verifiedDirs map[string]string
}

func (p *fsProtection) recordVerifiedDir(dir, openedDir string) {
	if p.verifiedDirs == nil {
		p.verifiedDirs = make(map[string]string)
	} else if _, exists := p.verifiedDirs[dir]; !exists && len(p.verifiedDirs) >= fsVerifiedDirCap {
		p.verifiedDirs = make(map[string]string)
	}
	p.verifiedDirs[dir] = openedDir
}

func (p *fsProtection) isVerifiedDirEntry(dir, openedDir, name string) bool {
	if openedDir == "" || name == "" || name == "." || name == ".." ||
		strings.ContainsAny(name, `/\`) || filepath.VolumeName(name) != "" {
		return false
	}
	return p.verifiedDirs != nil && p.verifiedDirs[dir] == openedDir
}

func newFSProtection(guard *fsCacheGuard) *fsProtection {
	return &fsProtection{cred: wsdashboard.NewFileCredentialProtection(), guard: guard}
}

// CheckPath judges a requested target before it is opened.
func (p *fsProtection) CheckPath(path string) error {
	if err := p.cred.CheckPath(path); err != nil {
		return err
	}
	if p.guard != nil {
		if err := p.guard.checkPath(path); err != nil {
			return err
		}
		return p.checkReachPath(path, path != p.requestedPath())
	}
	return nil
}

// CheckEntry judges a walked entry the walk already admitted by name: the
// credential check as for any path, and the cache guard's resolution only
// for a symlink, whose target the name does not describe.
func (p *fsProtection) CheckEntry(path string, d fs.DirEntry) error {
	if err := p.cred.CheckPath(path); err != nil {
		return err
	}
	if p.guard != nil && d.Type()&fs.ModeSymlink != 0 {
		if err := p.guard.checkPath(path); err != nil {
			return err
		}
		return p.checkReachPath(path, true)
	}
	if p.guard != nil && p.guard.reach != nil {
		verdict := p.guard.classify(path)
		if err := fsGuardRefusal(verdict); err != nil {
			return err
		}
		if verdict == fsGuardFile {
			return errFSCacheProtected
		}
		return p.guard.reach.check(path, path, true, true)
	}
	return nil
}

func (p *fsProtection) requestedPath() string {
	if p.guard != nil && p.guard.reach != nil {
		return p.guard.reach.requested
	}
	return ""
}

// Only explicit paths and symlinks require physical resolution. Walks already
// judge regular entries against their verified opened parent in DeniesEntry.
func (p *fsProtection) checkReachPath(path string, walk bool) error {
	if p.guard.reach == nil {
		return nil
	}
	real, ok := fsReadPhysicalPath(path)
	if ok {
		// Mandatory denials precede confinement even in warn mode, including
		// raw link/.. spellings the legacy cleaned-path checks cannot see.
		if err := p.cred.CheckPath(real); err != nil {
			return err
		}
		if err := p.guard.checkPath(real); err != nil {
			return err
		}
	}
	return p.guard.reach.check(path, real, ok, walk)
}

// CheckOpened judges an opened handle, including the path the platform
// reports for it where supported.
func (p *fsProtection) CheckOpened(file *os.File, info os.FileInfo) error {
	if err := p.cred.CheckOpened(file, info); err != nil {
		return err
	}
	if p.guard == nil {
		return nil
	}
	p.opened, p.openedPath = file, ""
	lookup := fsHandlePath
	reach := p.guard.reach
	if reach != nil {
		// Exact-file allowances never admit a directory, even when handle
		// verification is unavailable and warn mode permits the read.
		if err := p.guard.checkOpened(file.Name(), info); err != nil {
			return err
		}
	}
	if reach != nil && reach.handlePath != nil {
		lookup = reach.handlePath
	}
	path, ok := lookup(file)
	if !ok || reach != nil && !filepath.IsAbs(path) {
		if reach != nil {
			return reach.report(file.Name(), "unverified_handle", file.Name() != reach.requested)
		}
		return nil
	}
	p.openedPath = path
	if err := p.guard.checkOpened(path, info); err != nil {
		return err
	}
	if reach != nil {
		if err := p.cred.CheckResolvedHandlePath(path); err != nil {
			return err
		}
		admitted, err := reach.checkAdmitted(file.Name(), path, filepath.IsAbs(path), file.Name() != reach.requested)
		if err != nil {
			return err
		}
		if admitted && info != nil && info.IsDir() && path != "" && !reach.containsFast(file.Name()) {
			p.recordVerifiedDir(file.Name(), path)
		}
		return nil
	}
	return nil
}

// OpenedPath is the path CheckOpened resolved for file, or "" when it was
// not the last handle checked or the platform reports none. Read it right
// after CheckOpened, before opening anything else.
func (p *fsProtection) OpenedPath(file *os.File) string {
	if file == nil || file != p.opened {
		return ""
	}
	return p.openedPath
}

// DeniesName checks a path without touching the filesystem.
func (p *fsProtection) DeniesName(path string) bool {
	if p.cred.DeniesName(path) || (p.guard != nil && p.guard.hidesEntry(path)) {
		return true
	}
	return p.guard != nil && p.guard.reach != nil && p.guard.reach.check(path, path, true, true) != nil
}

// DeniesEntry checks directory entry name by the walked directory spelling
// dir and, when known, the opened directory's own path openedDir, without
// touching the filesystem.
func (p *fsProtection) DeniesEntry(dir, openedDir, name string) bool {
	path := filepath.Join(dir, name)
	if p.cred.DeniesName(path) || p.guard != nil && p.guard.hidesEntry(path) {
		return true
	}
	if p.guard == nil || openedDir == "" {
		return p.guard != nil && p.guard.reach != nil && p.guard.reach.check(path, path, true, true) != nil
	}
	real := filepath.Join(openedDir, name)
	if p.guard.hidesEntry(real) || p.guard.reach != nil && p.cred.DeniesName(real) {
		return true
	}
	if p.guard.reach != nil {
		if p.isVerifiedDirEntry(dir, openedDir, name) {
			return p.guard.reach.check(real, real, true, true) != nil
		}
		return p.guard.reach.check(path, real, true, true) != nil
	}
	return false
}

// DeniesLink reports whether a listed symlink leads into protected cache or
// daemon state. Only symlink entries pay for the resolution.
func (p *fsProtection) DeniesLink(path string) bool {
	if p.guard == nil {
		return false
	}
	if p.guard.checkPath(path) != nil {
		return true
	}
	return p.checkReachPath(path, true) != nil
}
