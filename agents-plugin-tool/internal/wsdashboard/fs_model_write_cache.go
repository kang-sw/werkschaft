package wsdashboard

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// modelCacheRoot is one spelling of a protected ws cache root or daemon state
// directory.
type modelCacheRoot struct {
	path  string // cleaned, as named and walked
	match credentialPathMatch
	state bool
	// primary roots belong to the connection's own cache; one that exists
	// but is not a directory fails the protection closed.
	primary bool
	info    os.FileInfo // existing directory identity, after load
}

// modelCacheGuard is one write operation's view of every ws cache root the
// connection, the process and either home name, and of the one scratch folder
// the admitted call may write. Nothing in it outlives the operation.
type modelCacheGuard struct {
	roots []modelCacheRoot
	// scratch is the exempt scratch write root as stored, scratchBase the
	// cache root it was built under; "" is no exemption.
	scratch, scratchBase string
	scratchChecked       bool
	scratchErr           error
	// scratchUsed records that CheckPath admitted a scratch path, whose
	// deepest existing parent may be the cache root itself.
	scratchUsed bool
	loaded      bool
	loadErr     error
	stats       map[string]os.FileInfo
	// walkBudget overrides modelLinkWalkBudget for this guard when positive.
	walkBudget int
	links      []modelLinkVerdict
}

// NewModelFileWriteProtectionFor protects every cache root a model write can
// name: the connection's primary cache (opts.State), the process default and
// the caches of opts.Home and the process home, each with its daemon state
// directory, plus opts.StateDir. Only the scratch folder opts names, inside
// its cache's scratch area, stays writable. A primary root that cannot be
// resolved fails every check; another that cannot is skipped.
func NewModelFileWriteProtectionFor(opts ModelFileWriteOptions) *modelFileWriteProtection {
	p := &modelFileWriteProtection{}
	primary, err := wsstate.CacheRoot(opts.State)
	if err != nil {
		p.stateErr = fmt.Errorf("resolve daemon state directory: %w", err)
		return p
	}
	g := &modelCacheGuard{}
	notLocal := errors.New("daemon state directory is not a local path")
	if scratch := modelScratchRoot(opts.ScratchBase, opts.ScratchWriteRoot); scratch != "" {
		g.scratch, g.scratchBase = scratch, filepath.Clean(opts.ScratchBase)
	}
	// CacheRoot memoizes a resolved cache home, so the configured spelling
	// is protected beside the canonical one.
	literal := opts.State.CacheHome
	if literal == "" {
		literal = os.Getenv(wsstate.EnvCacheHome)
	}
	for _, root := range []string{primary, literal} {
		if root == primary || filepath.IsAbs(root) {
			if !localModelRoot(root) {
				p.stateErr = notLocal
				return p
			}
			g.addCache(root, true)
		}
	}
	if opts.StateDir != "" {
		if !localModelRoot(opts.StateDir) {
			p.stateErr = notLocal
			return p
		}
		g.add(opts.StateDir, true, true)
	}
	var extra []string
	secondary := func(root string) {
		if localModelRoot(root) {
			g.addCache(root, false)
			extra = append(extra, filepath.Clean(root))
		}
	}
	if root, err := wsstate.CacheRoot(wsstate.Options{}); err == nil {
		secondary(root)
	}
	secondary(os.Getenv(wsstate.EnvCacheHome))
	homes := []string{opts.Home}
	if home, err := os.UserHomeDir(); err == nil {
		homes = append(homes, home)
	}
	for _, home := range homes {
		if filepath.IsAbs(home) {
			secondary(filepath.Join(home, ".cache", wsstate.DefaultCacheDirName))
		}
	}
	p.ProviderCredentialProtection = newCredentialProtectionFor(true, opts.State.CacheHome, extra...)
	p.stateDir = filepath.Join(primary, dirName)
	p.stateRoot = &denySet{loaded: true, lower: []string{strings.ToLower(p.stateDir)}}
	p.stateRoot.prepareComparisonPaths()
	p.cache = g
	return p
}

func localModelRoot(root string) bool {
	return filepath.IsAbs(root) && !networkPath(root) && !deviceElement(filepath.Clean(root))
}

// modelScratchRoot is root when it is a session or child scratch folder
// spelled exactly under base, else "". Nothing is resolved or case folded.
func modelScratchRoot(base, root string) string {
	if !localModelRoot(base) || !localModelRoot(root) {
		return ""
	}
	base, root = filepath.Clean(base), filepath.Clean(root)
	prefix := strings.TrimSuffix(base, string(filepath.Separator)) + string(filepath.Separator)
	if !strings.HasPrefix(root, prefix) {
		return ""
	}
	parts := strings.Split(root[len(prefix):], string(filepath.Separator))
	if len(parts) != 2 && len(parts) != 4 || parts[0] != wsstate.ScratchDirName || !wsstate.ValidScratchSegment(parts[1]) {
		return ""
	}
	if len(parts) == 4 && (parts[2] != wsstate.ScratchAgentsDirName || !wsstate.ValidScratchSegment(parts[3])) {
		return ""
	}
	return root
}

// addCache protects a cache root and the daemon state directory inside it.
func (g *modelCacheGuard) addCache(root string, primary bool) {
	g.add(root, false, primary)
	g.add(filepath.Join(root, dirName), true, primary)
}

func (g *modelCacheGuard) add(path string, state, primary bool) {
	path = filepath.Clean(path)
	for i := range g.roots {
		if g.roots[i].path == path && g.roots[i].state == state {
			g.roots[i].primary = g.roots[i].primary || primary
			return
		}
	}
	g.roots = append(g.roots, modelCacheRoot{path: path, match: newCredentialPathMatch(modelComparisonPath(path)), state: state, primary: primary})
}

// modelComparisonPath folds case and drive spelling and, on macOS, the data
// volume firmlink, so names compare on component boundaries.
func modelComparisonPath(path string) string {
	name := credentialComparisonPath(path)
	if runtime.GOOS == "darwin" {
		const firmlink = "/system/volumes/data"
		if strings.HasPrefix(name, firmlink+"/") {
			name = name[len(firmlink):]
		}
	}
	return name
}

// checkName judges path's spelling. A state directory always refuses; a
// cache root refuses unless path lies in the exempt scratch folder, which
// the returned exempt reports.
func (g *modelCacheGuard) checkName(path string) (exempt bool, err error) {
	name := modelComparisonPath(path)
	exempt = g.inScratch(path)
	var cache *modelCacheRoot
	for i := range g.roots {
		root := &g.roots[i]
		if name != root.match.path && !strings.HasPrefix(name, root.match.prefix) {
			continue
		}
		if root.state {
			return false, errModelDaemonState
		}
		if cache == nil {
			cache = root
		}
	}
	if cache == nil || exempt {
		return exempt, nil
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(name, cache.match.prefix), "/")
	if name == cache.match.path {
		first = ""
	}
	return false, modelCacheAreaError(first)
}

// inScratch compares path with the scratch folder as stored. The folder's
// own components below its cache must be ordinary directories.
func (g *modelCacheGuard) inScratch(path string) bool {
	return g.scratch != "" && strings.HasPrefix(filepath.Clean(path), g.scratch+string(filepath.Separator)) && g.scratchIntact()
}

func (g *modelCacheGuard) scratchIntact() bool {
	if !g.scratchChecked {
		g.scratchChecked = true
		g.scratchErr = wsfs.CheckScratchBoundary(g.scratchBase, g.scratch)
	}
	return g.scratchErr == nil
}

// load stats every root once for the operation. Missing roots are only
// named; a primary root that exists but is dangling or not a directory
// fails the protection closed.
func (g *modelCacheGuard) load() error {
	if g.loaded {
		return g.loadErr
	}
	g.loaded = true
	for i := range g.roots {
		root := &g.roots[i]
		info, err := os.Stat(root.path)
		if err == nil && info.IsDir() {
			root.info = info
			continue
		}
		if !root.primary {
			continue
		}
		if errors.Is(err, os.ErrNotExist) {
			if _, linkErr := os.Lstat(root.path); errors.Is(linkErr, os.ErrNotExist) {
				continue
			}
		}
		if err == nil {
			err = errors.New("path is not a directory")
		}
		g.loadErr = fmt.Errorf("resolve daemon state directory: %w", err)
		return g.loadErr
	}
	return nil
}

// checkIdentity compares path and each existing ancestor with the roots'
// identities, which no spelling of a link, firmlink or case variant evades.
// An exempt scratch path is still refused inside a state directory.
func (g *modelCacheGuard) checkIdentity(path string, exempt bool) error {
	if err := g.load(); err != nil {
		return err
	}
	if g.stats == nil {
		g.stats = map[string]os.FileInfo{}
	}
	child := ""
	for dir := filepath.Clean(path); ; {
		info, ok := g.stats[dir]
		if !ok {
			info, _ = os.Stat(dir)
			g.stats[dir] = info
		}
		if info != nil {
			for _, root := range g.roots {
				if root.info == nil || !os.SameFile(info, root.info) {
					continue
				}
				if root.state {
					return errModelDaemonState
				}
				if !exempt {
					return modelCacheAreaError(child)
				}
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		child, dir = filepath.Base(dir), parent
	}
}

// checkOpenedDir refuses a pinned directory that is a protected root. A
// cache root is the expected parent of a scratch folder not yet created.
func (g *modelCacheGuard) checkOpenedDir(info os.FileInfo) error {
	if err := g.load(); err != nil {
		return err
	}
	for _, root := range g.roots {
		if root.info == nil || !os.SameFile(info, root.info) {
			continue
		}
		if root.state {
			return errModelDaemonState
		}
		if !g.scratchUsed {
			return modelCacheAreaError("")
		}
	}
	return nil
}

// modelCacheAreaError names the cache area below a root: proj, scratch, or
// any other cache content.
func modelCacheAreaError(first string) error {
	switch strings.ToLower(first) {
	case "proj":
		return fmt.Errorf("%w: the ws cache proj area is protected; write generated artifacts with path.write", errModelDaemonState)
	case "scratch":
		return fmt.Errorf("%w: the ws cache scratch area is protected outside the caller's own scratch folder", errModelDaemonState)
	}
	return fmt.Errorf("%w: the ws cache area is protected", errModelDaemonState)
}
