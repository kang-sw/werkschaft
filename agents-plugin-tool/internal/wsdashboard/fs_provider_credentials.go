package wsdashboard

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wshttpauth"
	"github.com/kang-sw/devenv/internal/wssecret"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func providerCredentialBases(cacheHome string) []string {
	dirs, files, _ := providerCredentialPaths(cacheHome)
	return append(dirs, files...)
}

func providerCredentialPaths(cacheHome string) (dirs, files []string, err error) {
	path, err := wscred.DefaultPath(cacheHome)
	if err != nil {
		return nil, nil, err
	}
	current := filepath.Dir(path)
	legacy := filepath.Join(filepath.Dir(filepath.Dir(current)), filepath.Base(current))
	committed, retiring, staged := wscred.GenerationPaths(path)
	// The keyring and the sealed HTTP auth store live only beside the current
	// store; legacy roots never held either.
	keyring := filepath.Join(current, wssecret.KeyringName)
	files = []string{committed, retiring, staged, filepath.Join(legacy, wscred.FileName), keyring}
	for _, name := range httpAuthStoreNames() {
		files = append(files, filepath.Join(current, name))
	}
	return []string{current, legacy}, files, nil
}

var errProviderCredentialPath = errors.New("the provider credential store is protected")

// ErrProviderCredentialScanBudget reports an incomplete credential identity scan.
// Search callers must propagate it rather than silently skip an ordinary path.
var ErrProviderCredentialScanBudget = errors.New("provider credential identity scan budget exhausted")

// ProviderCredentialProtection holds one file operation's view of the daemon's
// credential store and the default and legacy locations it may have used.
type ProviderCredentialProtection struct {
	deny             *denySet
	credentialFiles  []string
	identityErr      error
	nativeBases      []string
	managedSlotRoots []string
	nativeBudget     *int
	nativeStat       func(string) (os.FileInfo, error)
	nativeReady      bool
	nativeIdentities []os.FileInfo
	nativeDirs       []string
	nativeErr        error
	nativeScanned    bool
	nativeScanErr    error
	nativeEntries    []os.FileInfo
}

func NewProviderCredentialProtection() *ProviderCredentialProtection {
	return newCredentialProtection(false)
}

// NewFileCredentialProtection protects provider and native harness credentials
// without restricting unrelated dashboard or workflow cache files.
func NewFileCredentialProtection() *ProviderCredentialProtection {
	return newCredentialProtection(true)
}

func newCredentialProtection(includeNative bool) *ProviderCredentialProtection {
	return newCredentialProtectionFor(includeNative, "")
}

// newCredentialProtectionFor protects the store of the primary cache home
// ("" is the process default) and of each extra cache root. Only the primary
// lookup is required: an extra root that does not resolve adds nothing. A
// cache spelled like one already looked up is looked up once.
func newCredentialProtectionFor(includeNative bool, primary string, extra ...string) *ProviderCredentialProtection {
	return newCredentialProtectionLenient(includeNative, false, primary, extra...)
}

// newCredentialProtectionLenient is newCredentialProtectionFor; with
// skipUnusable, a credential file of a secondary root (extra or the home
// cache) whose path runs through a non-directory is treated as absent instead
// of failing identity verification. The primary's files and every other
// lookup error stay strict.
func newCredentialProtectionLenient(includeNative, skipUnusable bool, primary string, extra ...string) *ProviderCredentialProtection {
	deny := &denySet{loaded: true}
	bases, files, err := providerCredentialPaths(primary)
	p := &ProviderCredentialProtection{deny: deny, identityErr: err}
	primaryFiles := map[string]bool{}
	for _, name := range files {
		primaryFiles[name] = true
	}
	cacheKey := func(cache string) string {
		if cache == "" {
			return ""
		}
		return filepath.Clean(cache)
	}
	homeCache := ""
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		homeCache = filepath.Join(home, ".cache", wsstate.DefaultCacheDirName)
	}
	// The home cache is looked up last, where its failure is reported.
	looked := map[string]bool{cacheKey(primary): true}
	if homeCache != "" {
		looked[homeCache] = true
	}
	for _, cache := range extra {
		if looked[cacheKey(cache)] {
			continue
		}
		looked[cacheKey(cache)] = true
		if dirs, names, err := providerCredentialPaths(cache); err == nil {
			bases = append(bases, dirs...)
			files = append(files, names...)
		}
	}
	secondaryFiles := map[string]bool{}
	for _, name := range files {
		if !primaryFiles[name] {
			secondaryFiles[name] = true
		}
	}
	if homeCache != "" && homeCache != cacheKey(primary) {
		homeDirs, homeFiles, homeErr := providerCredentialPaths(homeCache)
		if homeErr != nil && p.identityErr == nil {
			p.identityErr = homeErr
		}
		bases = append(bases, homeDirs...)
		files = append(files, homeFiles...)
		for _, name := range homeFiles {
			if !primaryFiles[name] {
				secondaryFiles[name] = true
			}
		}
	}
	fileSet := make(map[string]bool)
	for _, path := range files {
		if !fileSet[path] {
			p.credentialFiles = append(p.credentialFiles, path)
			fileSet[path] = true
			if (networkPath(path) || deviceElement(path)) && p.identityErr == nil {
				p.identityErr = errors.New("credential location is not a local file path")
			}
		}
	}
	deny.stat = func(path string) (os.FileInfo, error) {
		if !fileSet[path] {
			return os.Stat(path)
		}
		// wssecret.Open follows a committed keyring symlink as it does
		// credentials.json, and the HTTP auth store opens its committed name.
		if base := filepath.Base(path); base == wscred.FileName || base == wssecret.KeyringName || base == wshttpauth.FileName {
			file, info, err := wscred.OpenCredentialFileForRead(path)
			if err != nil {
				if skipUnusable && secondaryFiles[path] && !primaryFiles[path] && errors.Is(err, syscall.ENOTDIR) {
					return nil, os.ErrNotExist
				}
				if p.identityErr == nil {
					p.identityErr = err
				}
				return nil, err
			}
			if file == nil {
				return nil, os.ErrNotExist
			}
			_ = file.Close()
			return info, nil
		}
		file, err := wscred.OpenCredentialFile(path)
		if err != nil {
			if skipUnusable && secondaryFiles[path] && !primaryFiles[path] && errors.Is(err, syscall.ENOTDIR) {
				return nil, os.ErrNotExist
			}
			return nil, err
		}
		defer file.Close()
		return file.Stat()
	}
	seen := make(map[string]bool)
	for _, base := range append(bases, p.credentialFiles...) {
		if !seen[base] {
			seen[base] = true
			deny.bases = append(deny.bases, base)
			deny.lower = append(deny.lower, strings.ToLower(base))
		}
	}
	if includeNative {
		p.addNativeBases(seen)
	}
	deny.prepareComparisonPaths()
	return p
}

func (p *ProviderCredentialProtection) addNativeBases(seen map[string]bool) {
	homes := homeDirs()
	caches := []string{""}
	for _, home := range homes {
		caches = append(caches, filepath.Join(home, ".cache", wsstate.DefaultCacheDirName))
	}
	roots := map[string]bool{}
	for _, cache := range caches {
		if root, err := wscred.DefaultSlotsRoot(cache); err == nil && !roots[root] {
			roots[root] = true
			p.managedSlotRoots = append(p.managedSlotRoots, root)
		}
	}
	bases := nativeCredentialBases(homes)
	for _, base := range bases {
		managed := false
		for root := range roots {
			if base == root || strings.HasPrefix(base, root+string(filepath.Separator)) {
				managed = true
				break
			}
		}
		if !managed {
			p.nativeBases = append(p.nativeBases, base)
		}
	}
	for _, base := range bases {
		if !seen[base] {
			seen[base] = true
			p.deny.bases = append(p.deny.bases, base)
			p.deny.lower = append(p.deny.lower, strings.ToLower(base))
		}
	}
}

// DeniesName checks a path without touching the filesystem, for directory walks.
func (p *ProviderCredentialProtection) DeniesName(path string) bool {
	return p.deny.namePaths.contains(credentialComparisonPath(path))
}

// AliasNamesUnder extends DeniesName, for this operation only, with each
// existing base's symlink-resolved spelling and, where that resolved base lies
// by identity under one of roots, its spelling under the root as given. A
// caller that joins candidate names onto a root spelled differently from a
// configured base (a symlinked temp or home directory, or a base configured
// through a link that points into the root) then keeps a name-only check
// without per-name I/O. Only bases that already resolved to an identity are
// followed, so resolution reaches no location their stat did not; network,
// device, relative, and unresolvable spellings add nothing. It costs one
// resolution per base and one stat per root and distinct resolved ancestor.
func (p *ProviderCredentialProtection) AliasNamesUnder(roots ...string) {
	p.deny.identities()
	local := func(name string) bool {
		return filepath.IsAbs(name) && !networkPath(name) && !deviceElement(filepath.Clean(name))
	}
	var rootInfos []os.FileInfo
	var rootPaths []string
	for _, root := range roots {
		if !local(root) {
			continue
		}
		root = filepath.Clean(root)
		if info, err := os.Stat(root); err == nil && info.IsDir() {
			rootInfos, rootPaths = append(rootInfos, info), append(rootPaths, root)
		}
	}
	have := make(map[string]bool, len(p.deny.namePaths))
	for _, m := range p.deny.namePaths {
		have[m.path] = true
	}
	add := func(name string) {
		if !local(name) {
			return
		}
		m := newCredentialPathMatch(name)
		if !have[m.path] {
			have[m.path] = true
			p.deny.namePaths = append(p.deny.namePaths, m)
		}
	}
	seen := map[string]os.FileInfo{}
	for _, base := range p.deny.idPaths {
		real, err := filepath.EvalSymlinks(base)
		if err != nil || !local(real) {
			continue
		}
		real = filepath.Clean(real)
		add(real)
		if len(rootInfos) == 0 {
			continue
		}
		// Every ancestor of a resolved path is a real directory, so these
		// stats follow no further link.
		for dir := real; ; dir = filepath.Dir(dir) {
			info, ok := seen[dir]
			if !ok {
				if fi, err := os.Stat(dir); err == nil {
					info = fi
				}
				seen[dir] = info
			}
			for i, root := range rootInfos {
				if info == nil || !os.SameFile(info, root) {
					continue
				}
				if rel, err := filepath.Rel(dir, real); err == nil {
					add(filepath.Join(rootPaths[i], rel))
				}
			}
			if filepath.Dir(dir) == dir {
				break
			}
		}
	}
}

func (p *ProviderCredentialProtection) CheckPath(path string) error {
	if p.DeniesName(path) {
		return errProviderCredentialPath
	}
	if real, err := filepath.EvalSymlinks(path); err == nil && real != path {
		path = real
		if p.DeniesName(path) {
			return errProviderCredentialPath
		}
	}
	if identities := p.deny.identities(); len(identities) > 0 && p.deny.aboveDenied(filepath.Clean(path), identities) {
		return errProviderCredentialPath
	}
	return p.checkIdentityError()
}

// CheckResolvedHandlePath checks an absolute, resolved path reported by a trusted
// opened-handle lookup, without resolving its components again. Callers must also
// use CheckOpened to verify the handle's own credential identity.
func (p *ProviderCredentialProtection) CheckResolvedHandlePath(path string) error {
	if p.DeniesName(path) {
		return errProviderCredentialPath
	}
	if identities := p.deny.identities(); len(identities) > 0 && p.deny.aboveDenied(filepath.Clean(path), identities) {
		return errProviderCredentialPath
	}
	return p.checkIdentityError()
}

func (p *ProviderCredentialProtection) CheckOpened(file *os.File, info os.FileInfo) error {
	if p.deny.opened(info) {
		return errProviderCredentialPath
	}
	if len(p.nativeBases) > 0 || len(p.managedSlotRoots) > 0 {
		if err := p.checkOpenedNative(file, info); err != nil {
			return err
		}
	}
	return p.checkIdentityError()
}

// Native bases are refreshed lazily after the operation's first open. Every
// handle, including a single-link file or directory, uses this fresh snapshot.
// Only linked/uncountable regular files need the bounded directory snapshot;
// ordinary workspace walks neither scan credential directories nor spend budget.
func (p *ProviderCredentialProtection) checkOpenedNative(file *os.File, info os.FileInfo) error {
	if !p.nativeReady {
		p.nativeReady = true
		p.refreshNativeBases()
	}
	for _, current := range p.nativeIdentities {
		if os.SameFile(info, current) {
			return errProviderCredentialPath
		}
	}
	if p.nativeErr != nil {
		return p.nativeErr
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	linked, linkErr := wsfs.HasMultipleLinks(file, info)
	if !linked && linkErr == nil {
		return nil
	}
	if !p.nativeScanned {
		p.nativeScanned = true
		if p.nativeBudget == nil {
			remaining := 4096
			p.nativeBudget = &remaining
		}
		if p.nativeScanErr == nil {
			for _, dir := range p.nativeDirs {
				if err := scanNativeCredentialDirectory(dir, &p.nativeEntries, p.nativeBudget, 0); err != nil {
					p.nativeScanErr = err
					break
				}
			}
		}
		if p.nativeScanErr == nil {
			for _, root := range p.managedSlotRoots {
				if err := scanManagedSlotCredentials(root, &p.nativeEntries, p.nativeBudget, 0); err != nil {
					p.nativeScanErr = err
					break
				}
			}
		}
	}
	for _, current := range p.nativeEntries {
		if os.SameFile(info, current) {
			return errProviderCredentialPath
		}
	}
	return p.nativeScanErr
}

func (p *ProviderCredentialProtection) refreshNativeBases() {
	stat := p.nativeStat
	if stat == nil {
		stat = os.Stat
	}
	seen := make(map[string]bool)
	for _, base := range p.nativeBases {
		if seen[base] {
			continue
		}
		seen[base] = true
		if networkPath(base) || deviceElement(base) {
			p.nativeScanErr = errProviderCredentialPath
			continue
		}
		current, err := stat(base)
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			continue
		}
		if err != nil {
			p.nativeErr = errProviderCredentialPath
			continue
		}
		p.nativeIdentities = append(p.nativeIdentities, current)
		if current.IsDir() {
			p.nativeDirs = append(p.nativeDirs, base)
		}
	}
}

// Bound the operation's cached identities, depth and each directory read. An
// incomplete scan fails closed; budget failures stay distinct from credentials.
// Symlinked child directories fail closed instead of escaping the budget.
func scanNativeCredentialDirectory(dir string, identities *[]os.FileInfo, remaining *int, depth int) error {
	if depth >= 32 {
		return fmt.Errorf("%w: %s", ErrProviderCredentialScanBudget, dir)
	}
	directory, err := os.Open(dir)
	if err != nil {
		return errProviderCredentialPath
	}
	defer directory.Close()
	for {
		entries, readErr := directory.ReadDir(min(128, max(1, *remaining+1)))
		for _, entry := range entries {
			if *remaining <= 0 {
				return fmt.Errorf("%w: %s", ErrProviderCredentialScanBudget, dir)
			}
			*remaining--
			name := filepath.Join(dir, entry.Name())
			info, err := os.Stat(name)
			if err != nil {
				return errProviderCredentialPath
			}
			*identities = append(*identities, info)
			if info.IsDir() {
				if entry.Type()&os.ModeSymlink != 0 {
					return errProviderCredentialPath
				}
				if err := scanNativeCredentialDirectory(name, identities, remaining, depth+1); err != nil {
					return err
				}
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return errProviderCredentialPath
		}
	}
}

func (p *ProviderCredentialProtection) checkIdentityError() error {
	if p.identityErr != nil {
		return fmt.Errorf("cannot verify provider credential identity: %w", p.identityErr)
	}
	return nil
}

// CheckGitWorktreeCredentials checks for links Git's own worktree reads
// could follow, including links to a generation being retired.
func (p *ProviderCredentialProtection) CheckGitWorktreeCredentials() error {
	unverified := errors.New("cannot verify provider credential hard links before reading the worktree; retry when the credential store is accessible")
	if p.identityErr != nil {
		return unverified
	}
	for _, path := range p.credentialFiles {
		linked, err := providerCredentialLinkType(path)
		if err != nil {
			return unverified
		}
		switch linked {
		case credentialNameLink:
			return errors.New("worktree search refused because a provider credential filename is a symbolic link or reparse point; restore a regular credential file, then retry")
		case credentialHardLink:
			return errors.New("worktree search refused because a provider credential file has an extra hard link; remove the extra link while keeping the store's file, then retry")
		}
	}
	return nil
}

type credentialLinkType int

const (
	credentialNoLink credentialLinkType = iota
	credentialNameLink
	credentialHardLink
)

func providerCredentialLinkType(path string) (credentialLinkType, error) {
	name, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return credentialNoLink, nil
	}
	if err != nil {
		return credentialNoLink, err
	}
	if wscred.CredentialNameIsLink(name) {
		return credentialNameLink, nil
	}
	file, err := wscred.OpenCredentialFile(path)
	if err != nil {
		return credentialNoLink, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return credentialNoLink, err
	}
	if wscred.CredentialNameIsLink(info) {
		return credentialNameLink, nil
	}
	if !info.Mode().IsRegular() || !os.SameFile(name, info) {
		return credentialNoLink, errors.New("credential file identity could not be verified")
	}
	if linked, err := wsfs.HasMultipleLinks(file, info); linked || err != nil {
		return credentialHardLink, err
	}
	return credentialNoLink, nil
}

// credentialPathMatch holds an immutable normalized base and its child prefix.
type credentialPathMatch struct {
	path, prefix string
}

type credentialPathMatches []credentialPathMatch

func newCredentialPathMatch(base string) credentialPathMatch {
	base = credentialComparisonPath(base)
	return credentialPathMatch{path: base, prefix: strings.TrimRight(base, "/") + "/"}
}

func newDeniedPathMatch(base string) credentialPathMatch {
	base = credentialComparisonPath(base)
	prefix := base
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	return credentialPathMatch{path: base, prefix: prefix}
}

func (paths credentialPathMatches) contains(name string) bool {
	for _, base := range paths {
		if name == base.path || strings.HasPrefix(name, base.prefix) {
			return true
		}
	}
	return false
}

// credentialComparisonPath compares drive aliases on every host without weakening
// the independent file-identity checks.
func credentialComparisonPath(p string) string {
	p = wsstate.LocalDrivePath(p)
	if len(p) >= 2 && p[1] == ':' {
		return strings.ToLower(path.Clean(strings.ReplaceAll(p, "\\", "/")))
	}
	return strings.ToLower(filepath.ToSlash(filepath.Clean(p)))
}

// scanManagedSlotCredentials lists only harness/slot directories. Slot history
// never contributes identities or consumes the credential scan budget.
func scanManagedSlotCredentials(dir string, identities *[]os.FileInfo, remaining *int, depth int) error {
	info, err := managedCredentialInfo(dir, identities, remaining, false)
	if err != nil {
		return err
	}
	if info == nil {
		if depth > 0 {
			return errProviderCredentialPath
		}
		return nil
	}
	if !info.IsDir() {
		// Listed ordinary files cannot name a harness or slot.
		if depth > 0 && info.Mode().IsRegular() {
			return nil
		}
		return errProviderCredentialPath
	}
	if depth == 2 {
		prefixes := make(map[string]os.FileInfo)
		for _, target := range wscred.ManagedSlotCredentialTargets() {
			current := dir
			parts := strings.Split(target, "/")
			for i, part := range parts {
				current = filepath.Join(current, part)
				info, checked := prefixes[current]
				if !checked {
					var err error
					info, err = managedCredentialInfo(current, identities, remaining, i == len(parts)-1)
					if err != nil {
						return err
					}
					prefixes[current] = info
				}
				if info == nil {
					break
				}
				if i < len(parts)-1 && !info.IsDir() {
					return errProviderCredentialPath
				}
				if i == len(parts)-1 && !info.Mode().IsRegular() {
					return errProviderCredentialPath
				}
			}
		}
		return nil
	}
	directory, err := os.Open(dir)
	if err != nil {
		return errProviderCredentialPath
	}
	defer directory.Close()
	for {
		entries, readErr := directory.ReadDir(min(128, max(1, *remaining+1)))
		for _, entry := range entries {
			if err := scanManagedSlotCredentials(filepath.Join(dir, entry.Name()), identities, remaining, depth+1); err != nil {
				return err
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return errProviderCredentialPath
		}
	}
}

// Missing optional paths are harmless; inaccessible or linked directory
// components fail closed. File symlinks retain their resolved identity.
func managedCredentialInfo(name string, identities *[]os.FileInfo, remaining *int, followFileLink bool) (os.FileInfo, error) {
	if *remaining <= 0 {
		return nil, fmt.Errorf("%w: %s", ErrProviderCredentialScanBudget, filepath.Dir(name))
	}
	*remaining--
	if networkPath(name) || deviceElement(name) {
		return nil, errProviderCredentialPath
	}
	info, err := os.Lstat(name)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return nil, nil
	}
	if err != nil {
		return nil, errProviderCredentialPath
	}
	if wscred.CredentialNameIsLink(info) {
		if !followFileLink {
			return nil, errProviderCredentialPath
		}
		info, err = os.Stat(name)
		if err != nil || info.IsDir() {
			return nil, errProviderCredentialPath
		}
	}
	*identities = append(*identities, info)
	return info, nil
}
