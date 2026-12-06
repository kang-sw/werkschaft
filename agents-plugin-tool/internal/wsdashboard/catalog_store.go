package wsdashboard

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wscatalog"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

func (d *Daemon) catalogConfigOptions() wsconfig.Options {
	opts := d.companionOptions()
	if opts.ConfigHome == "" && d.home != "" {
		opts.ConfigHome = filepath.Join(d.home, ".ws")
	}
	return opts
}

func (d *Daemon) catalogOptions() (wscatalog.Options, error) {
	if d.dir == "" {
		return wscatalog.Options{}, errors.New("dashboard state directory unavailable")
	}
	home := d.home
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	cfgPath, err := wsconfig.GlobalPath(d.catalogConfigOptions())
	if err != nil {
		return wscatalog.Options{}, fmt.Errorf("resolve config directory: %w", err)
	}
	neutralDir := filepath.Join(d.dir, "catalog-cwd")
	if err := os.MkdirAll(neutralDir, 0o700); err != nil {
		return wscatalog.Options{}, fmt.Errorf("create catalog neutral directory: %w", err)
	}

	var bundled []wscatalog.Source
	if fsAgents, err := wsrsrc.PackageResources(""); err == nil {
		bundled = append(bundled, wscatalog.Source{
			Provenance: "bundled",
			Dirs:       map[wscatalog.Kind]string{wscatalog.Agents: "."},
			FS:         fsAgents,
		})
	} else if d.log != nil {
		fmt.Fprintf(d.log, "dashboard: bundled catalog agents unavailable: %v\n", err)
	}
	if fsSkills, err := wsrsrc.PackageSkills(""); err == nil {
		bundled = append(bundled, wscatalog.Source{
			Provenance: "bundled",
			Dirs:       map[wscatalog.Kind]string{wscatalog.Skills: "."},
			FS:         fsSkills,
		})
	} else if d.log != nil {
		fmt.Fprintf(d.log, "dashboard: bundled catalog skills unavailable: %v\n", err)
	}

	return wscatalog.Options{
		Home:          catalogResolvedPath(home),
		ConfigDir:     catalogResolvedPath(filepath.Dir(cfgPath)),
		NeutralDir:    catalogResolvedPath(neutralDir),
		Bundled:       bundled,
		LegacySources: d.catalogLegacySources,
		LegacyConsent: d.catalogLegacyConsent,
	}, nil
}

func (d *Daemon) catalogResolver() (*wscatalog.Resolver, error) {
	if res := d.catalog.Load(); res != nil {
		return res, nil
	}
	d.catalogMu.Lock()
	defer d.catalogMu.Unlock()
	if res := d.catalog.Load(); res != nil {
		return res, nil
	}
	opts, err := d.catalogOptions()
	if err != nil {
		return nil, err
	}
	res := wscatalog.New(opts)
	_ = res.SetLiveRoots(d.catalogLiveRoots())
	d.catalog.Store(res)
	return res, nil
}

func (d *Daemon) catalogLiveRoots() []string {
	if d.index == nil {
		return nil
	}
	seen := map[string]bool{}
	var roots []string
	for _, s := range d.index.Sessions() {
		if !s.Live || s.Project == "" {
			continue
		}
		key := filepath.Clean(s.Project)
		if seen[key] {
			continue
		}
		seen[key] = true
		roots = append(roots, s.Project)
	}
	sort.Strings(roots)
	return roots
}

func (d *Daemon) syncCatalogLiveRoots() {
	res := d.catalog.Load()
	if res == nil {
		return
	}
	_ = res.SetLiveRoots(d.catalogLiveRoots())
}

// refreshCatalogIfInitialized refreshes catalog snapshots after extension
// installs or local registrations. Callers must not hold ExtensionStore.mu so
// lock ordering stays wscatalog.Resolver.mu -> ExtensionStore.mu.
func (d *Daemon) refreshCatalogIfInitialized() {
	res := d.catalog.Load()
	if res == nil {
		return
	}
	_ = res.Refresh()
}

func (d *Daemon) catalogLegacySources() ([]wscatalog.Source, error) {
	dirs, err := d.extensions.catalogLocalExtensionDirs(d.catalogConfigOptions())
	if err != nil {
		return nil, err
	}
	if len(dirs) == 0 {
		return nil, nil
	}
	return []wscatalog.Source{{
		Provenance: "legacy",
		Paths:      map[wscatalog.Kind][]string{wscatalog.Extensions: dirs},
	}}, nil
}

func (d *Daemon) catalogLegacyConsent(e wscatalog.Entry, manifestRaw []byte) (bool, error) {
	if e.Kind != wscatalog.Extensions || e.Provenance != "legacy" {
		return false, nil
	}
	m, err := validateExtensionManifest(manifestRaw, e.ID, nil)
	if err != nil {
		return false, err
	}
	opts := d.catalogConfigOptions()
	paths, err := extensionPaths(opts)
	if err != nil {
		return false, err
	}
	extDir := filepath.Dir(e.Path)
	if catalogWithinDir(paths.extensions, extDir) {
		if receipt := readExtensionReceiptAt(filepath.Join(extDir, companionSidecarName)); receipt != nil {
			return extensionConsentMatches(receipt.TrustConsent, m), nil
		}
		return false, nil
	}
	reg, ok, err := d.extensions.catalogLocalRegistration(opts, e.ID, extDir)
	if err != nil || !ok {
		return false, err
	}
	return extensionConsentMatches(reg.TrustConsent, m), nil
}

func readExtensionReceiptAt(path string) *ExtensionReceipt {
	osPath := extensionOSPath(path)
	info, err := os.Lstat(osPath)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	raw, err := readRegularFileBounded(osPath, companionSidecarCap)
	if err != nil {
		return nil
	}
	return parseExtensionReceipt(raw)
}

func (s *ExtensionStore) catalogLocalExtensionDirs(opts wsconfig.Options) ([]string, error) {
	paths, err := extensionPaths(opts)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	reg, err := s.loadLocalRegistryLocked(paths, false)
	if err != nil {
		return nil, err
	}
	if len(reg.entries) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(reg.entries))
	for id := range reg.entries {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	dirs := make([]string, 0, len(ids))
	for _, id := range ids {
		if item, ok := reg.registration(id); ok && item.SourceDir != "" {
			dirs = append(dirs, item.SourceDir)
		}
	}
	return dirs, nil
}

func (s *ExtensionStore) catalogLocalRegistration(opts wsconfig.Options, id, extDir string) (LocalExtensionRegistration, bool, error) {
	paths, err := extensionPaths(opts)
	if err != nil {
		return LocalExtensionRegistration{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	reg, err := s.loadLocalRegistryLocked(paths, false)
	if err != nil {
		return LocalExtensionRegistration{}, false, err
	}
	item, ok := reg.registration(id)
	if !ok || item.ID != id || !catalogSamePath(item.SourceDir, extDir) {
		return LocalExtensionRegistration{}, false, nil
	}
	return item, true, nil
}

func catalogResolvedPath(p string) string {
	if p == "" {
		return ""
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(real)
	}
	return filepath.Clean(abs)
}

func catalogSamePath(a, b string) bool {
	ra, rb := catalogResolvedPath(a), catalogResolvedPath(b)
	return ra != "" && ra == rb
}

func catalogWithinDir(root, target string) bool {
	r, t := catalogResolvedPath(root), catalogResolvedPath(target)
	if r == "" || t == "" {
		return false
	}
	rel, err := filepath.Rel(r, t)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
