package wsdashboard

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wshttpauth"
	"github.com/kang-sw/devenv/internal/wssecret"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// Keep the default locations protected even when a tool relocates its current
// credentials. Relocated homes protect the same credential files as defaults,
// not unrelated history/session files in those directories.
func deniedBasePaths(homes []string) []string {
	return deniedBasePathsExceptDashboard(homes, "")
}

func deniedBasePathsExceptDashboard(homes []string, exempt string) []string {
	deniedBasePathBuilds.Add(1)
	var bases []string
	seen := map[string]bool{}
	add := func(path string) {
		if path == "" {
			return
		}
		path = filepath.FromSlash(homePath(path))
		if !filepath.IsAbs(path) {
			var err error
			path, err = filepath.Abs(path)
			if err != nil {
				return
			}
		}
		path = filepath.Clean(path)
		if !seen[path] {
			seen[path] = true
			bases = append(bases, path)
		}
	}
	addDashboard := func(dir string) {
		if exempt != "" && !networkPath(dir) && !deviceElement(dir) {
			if real, err := filepath.EvalSymlinks(dir); err == nil && sameLocalSpelling(real, exempt) {
				return
			}
		}
		add(dir)
	}
	addDaemonDir := func(dir string) {
		addDashboard(dir)
		add(filepath.Join(dir, "auth"))
		add(filepath.Join(dir, "auth", "credentials.json"))
		add(filepath.Join(dir, "auth", wssecret.KeyringName))
		// The sealed HTTP auth store and its staged generation, like the keyring.
		for _, name := range httpAuthStoreNames() {
			add(filepath.Join(dir, "auth", name))
		}
		// Individual identities also protect hardlinks outside the directory.
		for _, name := range []string{localhostSecretFile, LANTokenFileName, endpointFileName} {
			add(filepath.Join(dir, name))
		}
	}
	// The provider credential file, its directory, and the pre-release
	// directory beside the daemon's, until the daemon moves the file out
	// of it (wscred.Store.MigrateLegacy). The release baseline already
	// denies the daemon directory the file lives under.
	for _, home := range homes {
		for _, name := range outsideDenied {
			p := filepath.Join(home, filepath.FromSlash(name))
			if name == ".cache/"+wsstate.DefaultCacheDirName+"/dashboard" {
				addDashboard(p)
			} else {
				add(p)
			}
		}
		if dir, err := Dir(filepath.Join(home, ".cache", wsstate.DefaultCacheDirName)); err == nil {
			addDaemonDir(dir)
		}
		for _, base := range providerCredentialBases(filepath.Join(home, ".cache", wsstate.DefaultCacheDirName)) {
			add(base)
		}
		if slotsRoot, err := wscred.DefaultSlotsRoot(filepath.Join(home, ".cache", wsstate.DefaultCacheDirName)); err == nil {
			add(slotsRoot)
		}
	}
	// Use the daemon's own resolver, including WS_CACHE_HOME relocation.
	if dir, err := Dir(""); err == nil {
		addDaemonDir(dir)
	}
	for _, base := range providerCredentialBases("") {
		add(base)
	}
	if slotsRoot, err := wscred.DefaultSlotsRoot(""); err == nil {
		add(slotsRoot)
	}
	for _, base := range nativeCredentialBases(homes) {
		add(base)
	}

	return bases
}

// httpAuthStoreNames are the sealed HTTP auth store's committed and staged
// file names inside the auth directory, beside the shared keyring.
func httpAuthStoreNames() []string {
	return []string{wshttpauth.FileName, wshttpauth.FileName + ".staged"}
}

// nativeCredentialBases excludes dashboard state so MCP workflow artifacts remain
// accessible. Construction only enumerates configured names; identities are lazy.
func nativeCredentialBases(homes []string) []string {
	var bases []string
	add := func(p string) {
		if p == "" {
			return
		}
		p = filepath.FromSlash(homePath(p))
		if !filepath.IsAbs(p) {
			var err error
			p, err = filepath.Abs(p)
			if err != nil {
				return
			}
		}
		bases = append(bases, filepath.Clean(p))
	}
	for _, home := range homes {
		for _, name := range outsideDenied {
			if name == ".cache/"+wsstate.DefaultCacheDirName+"/dashboard" {
				continue
			}
			add(filepath.Join(home, filepath.FromSlash(name)))
		}
	}
	// Managed slots remain protected before the account registry is loaded.
	caches := []string{""}
	for _, home := range homes {
		caches = append(caches, filepath.Join(home, ".cache", wsstate.DefaultCacheDirName))
	}
	for _, cache := range caches {
		if root, err := wscred.DefaultSlotsRoot(cache); err == nil {
			add(root)
		}
	}
	// Every registered account slot config_dir (including user-supplied paths
	// outside the managed slots root) and its credential files are blocked from
	// child fs.* access. Served from memory (zero disk I/O).
	for _, slotDir := range wscred.RegisteredSlotDirs() {
		add(slotDir)
		add(filepath.Join(slotDir, "auth.json"))
		add(filepath.Join(slotDir, ".credentials.json"))
	}
	for _, key := range []string{"GH_CONFIG_DIR", "GLAB_CONFIG_DIR", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE"} {
		add(os.Getenv(key))
	}
	for _, c := range []struct{ key, name string }{
		{"XDG_CONFIG_HOME", "gh"}, {"XDG_CONFIG_HOME", "glab-cli"}, {"XDG_CONFIG_HOME", "gcloud"},
		{"APPDATA", "GitHub CLI"}, {"APPDATA", "glab-cli"}, {"APPDATA", "gcloud"},
		// Retained name check: the providers' own credential locations, denied by name
		// (TestFSLocalDeniedProviderCredentials).
		{"CODEX_HOME", "auth.json"}, {"CLAUDE_CONFIG_DIR", ".credentials.json"}, {"PI_CODING_AGENT_DIR", "auth.json"},
	} {
		if dir := os.Getenv(c.key); dir != "" {
			add(filepath.Join(dir, c.name))
		}
	}
	for _, path := range filepath.SplitList(os.Getenv("KUBECONFIG")) {
		add(path)
	}
	return bases
}

// deniedBasePathBuilds counts deniedBasePaths calls, the start of every
// deny-set computation; tests use it to pin O(1) computations per request.
var deniedBasePathBuilds atomic.Int64

// denySet is one request's view of the always-denied credential locations:
// the homes, the denied base paths, and the identities of the bases that
// exist, each computed at most once per request instead of once per path
// checked. A fresh set per request keeps freshly created or replaced
// credentials protected on the next request, which a process-wide TTL cache
// would not. It also memoizes the identity verdict of resolved directories,
// which a request's candidates share. Not safe for concurrent use.
type denySet struct {
	fixed, loaded, statted bool
	attachment             *attachmentFile
	homes, bases           []string
	// lower are bases lowercased, for the case-insensitive prefix check.
	lower []string
	// Comparison entries are built with the paths, never during a name check.
	namePaths, lowerPaths credentialPathMatches
	// ids are the identities of the bases that exist, at idPaths.
	ids     []os.FileInfo
	idPaths []string
	above   map[string]bool
	stat    func(string) (os.FileInfo, error)
}

// newDenySet is a lazy deny set for one request, for the current homes.
func newDenySet() *denySet { return &denySet{} }

func denySetFor(homes []string) *denySet { return &denySet{fixed: true, homes: homes} }

// Keep the two normalization orders: provider names clean before case folding,
// while the general deny set historically folds bases before cleaning.
func (s *denySet) prepareComparisonPaths() {
	s.namePaths = make(credentialPathMatches, 0, len(s.bases))
	for _, base := range s.bases {
		s.namePaths = append(s.namePaths, newCredentialPathMatch(base))
	}
	s.lowerPaths = make(credentialPathMatches, 0, len(s.lower))
	for _, base := range s.lower {
		s.lowerPaths = append(s.lowerPaths, newDeniedPathMatch(base))
	}
}

func (s *denySet) load() {
	if s.loaded {
		return
	}
	s.loaded = true
	if !s.fixed {
		s.homes = homeDirs()
	}
	if s.attachment != nil {
		s.bases = deniedBasePathsExceptDashboard(s.homes, s.attachment.realRoot)
	} else {
		s.bases = deniedBasePaths(s.homes)
	}
	for _, base := range s.bases {
		s.lower = append(s.lower, strings.ToLower(base))
	}
	s.prepareComparisonPaths()
}

// homeDirs are the homes this set checks against.
func (s *denySet) homeDirs() []string {
	s.load()
	return s.homes
}

// lexical is the string-only part of alwaysDenied: Linux process
// environments, a path at or under a denied base without regard to case,
// and, without a home, a denied name anywhere in the path. It touches no
// filesystem once the set is loaded.
func (s *denySet) lexical(path string) bool {
	if deniedProcEnviron(path) {
		return true
	}
	s.load()
	lower := credentialComparisonPath(path)
	if len(s.homes) == 0 {
		slashed := "/" + filepath.ToSlash(lower) + "/"
		for _, name := range outsideDenied {
			if strings.Contains(slashed, "/"+strings.ToLower(name)+"/") {
				return true
			}
		}
	}
	return s.containsBasePath(lower)
}

func (s *denySet) containsBasePath(lower string) bool {
	return s.lowerPaths.contains(credentialComparisonPath(lower))
}

// identities stats each base once for this request, rather than once per
// candidate ancestor. ENOTDIR, missing, and unreadable bases cannot supply
// identities, but remain lexically protected; one broken base never blocks
// other reads.
func (s *denySet) identities() []os.FileInfo {
	if s.statted {
		return s.ids
	}
	s.statted = true
	s.load()
	stat := s.stat
	if stat == nil {
		stat = os.Stat
	}
	for _, base := range s.bases {
		// Do not trigger network/device access just to inspect a configured
		// credential location. Such paths remain lexically denied.
		if networkPath(base) || deviceElement(base) {
			continue
		}
		if info, err := stat(base); err == nil && info != nil {
			s.ids = append(s.ids, info)
			s.idPaths = append(s.idPaths, base)
		}
	}
	return s.ids
}

// aliasRoots extends the string bases with each existing denied base as
// spelled under any of roots that is, by identity, the base or one of its
// ancestors: a subst drive, a macOS firmlink, or a case or normalization
// spelling that EvalSymlinks keeps. String checks of names under such a root
// then catch what only per-name identity checks did before. It costs one
// stat per root and per distinct base ancestor, whatever the names checked.
func (s *denySet) aliasRoots(roots []string) {
	s.identities()
	var rootInfos []os.FileInfo
	var rootPaths []string
	for _, root := range roots {
		if info, err := os.Stat(root); err == nil {
			rootInfos, rootPaths = append(rootInfos, info), append(rootPaths, root)
		}
	}
	if len(rootInfos) == 0 {
		return
	}
	seen := map[string]os.FileInfo{}
	for _, base := range s.idPaths {
		for dir := base; ; dir = filepath.Dir(dir) {
			info, ok := seen[dir]
			if !ok {
				// A directory that does not stat stays nil and matches no root.
				if fi, err := os.Stat(dir); err == nil {
					info = fi
				}
				seen[dir] = info
			}
			for i, root := range rootInfos {
				if info == nil || !os.SameFile(info, root) {
					continue
				}
				if rel, err := filepath.Rel(dir, base); err == nil {
					base := strings.ToLower(filepath.Join(rootPaths[i], rel))
					s.lower = append(s.lower, base)
					s.lowerPaths = append(s.lowerPaths, newDeniedPathMatch(base))
				}
			}
			if filepath.Dir(dir) == dir {
				break
			}
		}
	}
}

// opened inspects the identity of an actually opened handle: a pathname can
// change between authorization and open, or gain a credential hardlink in
// that window. It costs no syscall beyond the handle's own Stat.
func (s *denySet) opened(info os.FileInfo) bool {
	return s.attachment != nil && !os.SameFile(s.attachment.info, info) ||
		sameDeniedFile(info, s.identities())
}

// identityAtOrAbove checks the resolved path and each ancestor by identity.
// EvalSymlinks alone does not canonicalize APFS names or firmlinks; SameFile
// does not depend on their spelling. Stat also covers aliases of denylisted
// individual files. The verdict per resolved path is memoized for the
// request; resolution itself never is, so a re-resolve after open still sees
// a swapped path.
func (s *denySet) identityAtOrAbove(real string) bool {
	if deniedProcEnviron(real) {
		return true
	}
	bases := s.identities()
	if len(bases) == 0 {
		return false
	}
	return s.aboveDenied(filepath.Clean(real), bases)
}

func (s *denySet) aboveDenied(path string, bases []os.FileInfo) bool {
	if denied, ok := s.above[path]; ok {
		return denied
	}
	info, err := os.Stat(path)
	denied := err == nil && sameDeniedFile(info, bases)
	if parent := filepath.Dir(path); !denied && parent != path {
		denied = s.aboveDenied(parent, bases)
	}
	if s.above == nil {
		s.above = map[string]bool{}
	}
	s.above[path] = denied
	return denied
}

// validEntrySyntax is a string-only gate shared by the HTTP handlers and
// entry preflight. It runs before root validation or attachment lookup.
func validEntrySyntax(path string) bool {
	return len(path) <= openTargetMax && !strings.ContainsRune(path, 0) &&
		!networkPath(path) && !deviceElement(filepath.Clean(filepath.FromSlash(path)))
}

// deniedEntry checks a lexically contained, local candidate before callers
// require it to exist. identityAtOrAbove follows existing ancestor identities
// even when the final child is missing, so credential aliases cannot reveal
// existence through different protected/missing responses.
func (s *denySet) deniedEntry(root, path string) bool {
	if !validEntrySyntax(path) {
		return false
	}
	rel, ok := relativeInside(root, path)
	if !ok {
		return false
	}
	full, ok := outsidePath(filepath.Join(root, rel))
	return ok && s.denied(full)
}

// denied is alwaysDenied under this set: the lexical check, then the identity
// of the path resolved through its symlinks and of each ancestor.
func (s *denySet) denied(path string) bool {
	if s.lexical(path) {
		return true
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return s.lexical(real) || s.identityAtOrAbove(real)
	}
	return s.deniedPartial(path)
}

// deniedPartial expands links in filesystem order without cleaning unresolved
// target components: a link in "alias/.." must be expanded before "..".
// Missing tails still retain their canonical prefix for protection checks.
func (s *denySet) deniedPartial(path string) bool {
	segments := func(path string) []string {
		return strings.FieldsFunc(path, func(r rune) bool {
			return r < 128 && os.IsPathSeparator(uint8(r))
		})
	}
	volume := filepath.VolumeName(path)
	cur := volume + string(filepath.Separator)
	queue := segments(path[len(volume):])
	hops, depth, missingDepth := 0, 0, 0
	for len(queue) != 0 {
		seg := queue[0]
		queue = queue[1:]
		switch seg {
		case ".":
			continue
		case "..":
			cur = filepath.Dir(cur)
			if depth > 0 {
				depth--
			}
			if depth < missingDepth {
				missingDepth = 0
			}
		default:
			parent := cur
			cur = filepath.Join(cur, seg)
			depth++
			if missingDepth == 0 {
				info, err := os.Lstat(cur)
				if os.IsNotExist(err) {
					missingDepth = depth
				} else if err != nil {
					// Other Lstat errors (e.g. EACCES) leave the component's
					// identity unknowable, so fail open as non-denied; the later
					// open fails on the same error, so nothing is disclosed.
					return false
				} else if info.Mode()&os.ModeSymlink != 0 {
					// A protected spelling is denied even when it is a dangling link.
					if s.lexical(cur) || s.identityAtOrAbove(cur) {
						return true
					}
					// Same budget as filepath.EvalSymlinks (255 expansions, the
					// 256th fails), so chains resolve identically whether or not
					// the protected target exists.
					hops++
					if hops > 255 {
						return false
					}
					target, err := os.Readlink(cur)
					if err != nil || networkPath(target) {
						return false
					}
					cur, depth = parent, depth-1
					targetVolume := filepath.VolumeName(target)
					if filepath.IsAbs(target) {
						cur, depth = targetVolume+string(filepath.Separator), 0
					} else if targetVolume != "" {
						return false // Drive-relative targets lack a stable local root.
					} else if len(target) > 0 && os.IsPathSeparator(target[0]) {
						cur, depth = filepath.VolumeName(cur)+string(filepath.Separator), 0
					}
					queue = append(segments(target[len(targetVolume):]), queue...)
					continue
				}
			}
		}
		if s.lexical(cur) || s.identityAtOrAbove(cur) {
			return true
		}
	}
	return false
}

func sameDeniedFile(info os.FileInfo, bases []os.FileInfo) bool {
	for _, base := range bases {
		if os.SameFile(info, base) {
			return true
		}
	}
	return false
}

// deniedOpenedFile is opened under a fresh set, for a caller with none.
func deniedOpenedFile(info os.FileInfo) bool {
	return newDenySet().opened(info)
}

func deniedProcEnviron(path string) bool {
	if runtime.GOOS != "linux" || !filepath.IsAbs(path) {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(filepath.Clean(path), "/"), "/")
	return len(parts) >= 3 && parts[0] == "proc" && parts[len(parts)-1] == "environ" &&
		(len(parts) == 3 || (len(parts) == 5 && parts[2] == "task"))
}
