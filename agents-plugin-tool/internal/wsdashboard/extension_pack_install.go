package wsdashboard

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsext"
)

const (
	extensionDirName     = "extensions"
	extensionStagingName = ".extension-staging"
	extensionReceiptKind = "extension"
)

var (
	// errExtensionTrustConsentRequired is returned when installing a new code
	// extension without explicit trust_consent: true on the install request.
	errExtensionTrustConsentRequired = errors.New("installing an extension code tree requires explicit trust_consent: true")
	// errExtensionTrustConsentChanged is returned when updating an extension
	// whose runtime, entrypoint, or command changed without a fresh
	// trust_consent: true.
	errExtensionTrustConsentChanged = errors.New("updating this extension changes its runtime, entrypoint, or command and requires a fresh trust_consent: true")
)

// ExtensionTrustConsent records the user's explicit code-execution grant inside
// <config-home>/extensions/<id>/.ws-install.json.
type ExtensionTrustConsent struct {
	GrantedAt      string   `json:"granted_at"`
	ManifestSHA256 string   `json:"manifest_sha256"`
	Runtime        string   `json:"runtime"`
	Entrypoint     string   `json:"entrypoint,omitempty"`
	Command        []string `json:"command,omitempty"`
}

// ExtensionReceipt is the install provenance and trust-consent record stored at
// <config-home>/extensions/<id>/.ws-install.json. It lives exclusively under
// <config-home>/extensions/ and never touches companions/.
type ExtensionReceipt struct {
	Kind            string                `json:"kind"` // always "extension"
	Source          string                `json:"source"`
	SourceKind      string                `json:"sourceKind"` // git | zip | local
	Ref             string                `json:"ref,omitempty"`
	Commit          string                `json:"commit,omitempty"`
	ArchiveSHA256   string                `json:"archiveSha256,omitempty"`
	ExtensionSHA256 string                `json:"extensionSha256,omitempty"`
	Version         string                `json:"version"`
	InstalledAt     string                `json:"installedAt"`
	TrustConsent    ExtensionTrustConsent `json:"trust_consent"`
}

func parseExtensionReceipt(raw []byte) *ExtensionReceipt {
	if !utf8.Valid(raw) {
		return nil
	}
	obj, err := parseCompanionObject(raw)
	if err != nil {
		return nil
	}
	var r ExtensionReceipt
	var tcObj companionObject
	if obj.fields(map[string]any{
		"kind":            &r.Kind,
		"source":          &r.Source,
		"sourceKind":      &r.SourceKind,
		"ref":             &r.Ref,
		"commit":          &r.Commit,
		"archiveSha256":   &r.ArchiveSHA256,
		"extensionSha256": &r.ExtensionSHA256,
		"version":         &r.Version,
		"installedAt":     &r.InstalledAt,
		"trust_consent":   &tcObj,
	}) != nil {
		return nil
	}
	if r.Kind != extensionReceiptKind {
		return nil
	}
	switch r.SourceKind {
	case "git", "zip", "local":
	default:
		return nil
	}
	if companionText("source", r.Source, companionURLMax, true) != nil ||
		companionText("ref", r.Ref, companionRefMax, false) != nil ||
		companionText("version", r.Version, 64, false) != nil ||
		companionText("installedAt", r.InstalledAt, 64, false) != nil {
		return nil
	}
	if (r.Commit != "" && !companionCommitSHA.MatchString(r.Commit)) ||
		(r.ArchiveSHA256 != "" && !companionSHA256.MatchString(r.ArchiveSHA256)) ||
		(r.ExtensionSHA256 != "" && !companionSHA256.MatchString(r.ExtensionSHA256)) {
		return nil
	}
	if tcObj == nil {
		return nil
	}
	if tcObj.fields(map[string]any{
		"granted_at":      &r.TrustConsent.GrantedAt,
		"manifest_sha256": &r.TrustConsent.ManifestSHA256,
		"runtime":         &r.TrustConsent.Runtime,
		"entrypoint":      &r.TrustConsent.Entrypoint,
		"command":         &r.TrustConsent.Command,
	}) != nil {
		return nil
	}
	if companionText("granted_at", r.TrustConsent.GrantedAt, 64, true) != nil ||
		!companionSHA256.MatchString(r.TrustConsent.ManifestSHA256) {
		return nil
	}
	switch r.TrustConsent.Runtime {
	case extensionRuntimePython:
		if strings.TrimSpace(r.TrustConsent.Entrypoint) == "" || len(r.TrustConsent.Command) > 0 {
			return nil
		}
	case extensionRuntimeExec:
		if len(r.TrustConsent.Command) == 0 || r.TrustConsent.Entrypoint != "" {
			return nil
		}
	default:
		return nil
	}
	return &r
}

func extensionConsentMatches(prev ExtensionTrustConsent, m ExtensionManifest) bool {
	return prev.Runtime == m.Runtime &&
		prev.Entrypoint == m.Entrypoint &&
		slices.Equal(prev.Command, m.Command)
}

// ExtensionInstallPlan describes one extension marketplace listing or install
// operation over an already-fetched archive or cloned repository directory.
type ExtensionInstallPlan struct {
	// sourceBundle owns one retained reference, consumed by Install even on error.
	sourceBundle *extensionSourceBundle
	Archive      *companionArchive
	CloneDir     string
	Inflate      *companionInflate
	Market       ExtensionMarketplace
	Origin       extensionSourceOrigin
	// External fetches and verifies a url entry's zip archive; nil refuses url entries.
	External func(entry ExtensionMarketplaceEntry, inflate *companionInflate) (*companionArchive, error)
}

// ExtensionInstallOptions controls an ExtensionStore.Install call.
type ExtensionInstallOptions struct {
	IDs          []string
	DryRun       bool
	TrustConsent bool // explicit user grant; never read from a manifest
}

// ExtensionListing is the outcome listing of an extension source operation.
type ExtensionListing struct {
	Source     string                     `json:"source"`
	SourceKind string                     `json:"sourceKind"`
	Commit     string                     `json:"commit,omitempty"`
	Name       string                     `json:"name"`
	Owner      *companionMarketplaceOwner `json:"owner,omitempty"`
	Extensions []ExtensionListingItem     `json:"extensions"`
	Errors     []companionPackError       `json:"errors"`
}

// ExtensionListingItem is one marketplace entry's resolved status and result.
type ExtensionListingItem struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Version     string              `json:"version"`
	Author      string              `json:"author,omitempty"`
	License     string              `json:"license,omitempty"`
	Description string              `json:"description,omitempty"`
	URL         string              `json:"url,omitempty"`
	Runtime     string              `json:"runtime,omitempty"`
	Entrypoint  string              `json:"entrypoint,omitempty"`
	Command     []string            `json:"command,omitempty"`
	Rev         string              `json:"rev,omitempty"`
	Status      string              `json:"status"`
	Installed   bool                `json:"installed,omitempty"`
	Error       *companionPackError `json:"error,omitempty"`
}

// InstalledExtension represents one installed extension scanned from
// <config-home>/extensions/<id>/.
type InstalledExtension struct {
	LocalDev   bool              `json:"local_dev,omitempty"`
	LocalError string            `json:"local_error,omitempty"`
	ID         string            `json:"id"`
	Dir        string            `json:"dir"`
	Manifest   ExtensionManifest `json:"manifest"`
	Receipt    *ExtensionReceipt `json:"receipt,omitempty"`
}

// ExtensionInstallResult is returned by ExtensionStore.Install.
type ExtensionInstallResult struct {
	Listing   ExtensionListing     `json:"listing"`
	Installed []InstalledExtension `json:"installed,omitempty"`
}

type extensionInstallPaths struct{ home, extensions, staging string }

func extensionPaths(opts wsconfig.Options) (extensionInstallPaths, error) {
	configPath, err := wsconfig.GlobalPath(opts)
	if err != nil {
		return extensionInstallPaths{}, companionRefuse(http.StatusInternalServerError, "cannot resolve the extension directory")
	}
	home := filepath.Dir(configPath)
	return extensionInstallPaths{
		home:       home,
		extensions: filepath.Join(home, extensionDirName),
		staging:    filepath.Join(home, extensionStagingName),
	}, nil
}

// ExtensionStore manages installed extensions under <config-home>/extensions/
// staged atomically through <config-home>/.extension-staging/.
type ExtensionStore struct {
	localReg  *localExtensionRegistry
	mu        sync.Mutex
	open      companionPackOpen
	rename    func(oldPath, newPath string) error
	removeAll func(path string) error
	now       func() time.Time
	// CredStore optionally injects the live credential store so Uninstall
	// clears the removed plugin's config_secrets and runtime_session. When nil,
	// Uninstall falls back to clearing any existing credentials.json under
	// opts.CacheHome without creating a new file.
	CredStore *wscred.Store
}

func (s *ExtensionStore) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *ExtensionStore) renameFile(oldPath, newPath string) error {
	if s.rename != nil {
		return s.rename(oldPath, newPath)
	}
	return os.Rename(extensionOSPath(oldPath), extensionOSPath(newPath))
}

func (s *ExtensionStore) removeTree(path string) error {
	if s.removeAll != nil {
		return s.removeAll(path)
	}
	return os.RemoveAll(extensionOSPath(path))
}

func (s *ExtensionStore) checkExtensionsRoot(paths extensionInstallPaths) error {
	info, err := os.Lstat(extensionOSPath(paths.extensions))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return companionRefuse(http.StatusInternalServerError, "cannot inspect the extension directory")
	case info.Mode().Type() != fs.ModeDir:
		return companionRefuse(http.StatusConflict, "the extension directory must be a plain directory")
	}
	return nil
}

func (s *ExtensionStore) recoverStaging(paths extensionInstallPaths) error {
	info, err := os.Lstat(extensionOSPath(paths.staging))
	if err != nil || info.Mode().Type() != fs.ModeDir {
		return nil
	}
	fail := func() error {
		return companionRefuse(http.StatusInternalServerError, "cannot restore a previous extension left in staging")
	}
	runs, err := os.ReadDir(extensionOSPath(paths.staging))
	if err != nil {
		return fail()
	}
	type backup struct{ id, path string }
	var missing []backup
	for _, run := range runs {
		if !run.IsDir() {
			continue
		}
		runDir := filepath.Join(paths.staging, run.Name())
		children, err := os.ReadDir(extensionOSPath(runDir))
		if err != nil {
			return fail()
		}
		for _, child := range children {
			id, dotted := strings.CutPrefix(child.Name(), companionSwapAside)
			if !dotted || !child.IsDir() || validExtensionID(id) != nil {
				continue
			}
			bpath := filepath.Join(runDir, child.Name())
			if _, err := os.Lstat(extensionOSPath(filepath.Join(paths.extensions, id))); err == nil {
				if s.removeTree(bpath) != nil {
					return companionRefuse(http.StatusInternalServerError, "cannot remove a stale extension backup left in staging")
				}
				continue
			} else if !errors.Is(err, fs.ErrNotExist) {
				return fail()
			}
			missing = append(missing, backup{id, bpath})
		}
	}
	seen := map[string]bool{}
	for _, b := range missing {
		if seen[b.id] {
			return companionRefuse(http.StatusInternalServerError, "several previous copies of an extension are left in staging; remove the staging directory yourself after choosing one")
		}
		seen[b.id] = true
	}
	for _, b := range missing {
		if os.MkdirAll(extensionOSPath(paths.extensions), 0o755) != nil ||
			s.renameFile(b.path, filepath.Join(paths.extensions, b.id)) != nil {
			return fail()
		}
	}
	return nil
}

func (s *ExtensionStore) prepareStaging(paths extensionInstallPaths) (string, error) {
	info, err := os.Lstat(extensionOSPath(paths.staging))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := os.MkdirAll(extensionOSPath(paths.staging), 0o755); err != nil {
			return "", companionRefuse(http.StatusInternalServerError, "cannot create the extension staging directory")
		}
	case err != nil || info.Mode().Type() != fs.ModeDir:
		return "", companionRefuse(http.StatusConflict, "the extension staging path must be a plain directory")
	default:
		entries, err := os.ReadDir(extensionOSPath(paths.staging))
		if err != nil {
			return "", companionRefuse(http.StatusInternalServerError, "cannot list the extension staging directory")
		}
		for _, entry := range entries {
			_ = s.removeTree(filepath.Join(paths.staging, entry.Name()))
		}
	}
	run, err := os.MkdirTemp(extensionOSPath(paths.staging), "run-")
	if err != nil {
		return "", companionRefuse(http.StatusInternalServerError, "cannot create an extension staging directory")
	}
	return run, nil
}

func (s *ExtensionStore) localDirs(paths extensionInstallPaths) (companionLocalDirs, error) {
	dirs := companionLocalDirs{plain: map[string]bool{}, folded: map[string]string{}}
	entries, err := os.ReadDir(extensionOSPath(paths.extensions))
	if errors.Is(err, fs.ErrNotExist) {
		return dirs, nil
	}
	if err != nil {
		return dirs, companionRefuse(http.StatusInternalServerError, "cannot list the extension directory")
	}
	for _, entry := range entries {
		id := entry.Name()
		plain := entry.Type()&(fs.ModeSymlink|fs.ModeIrregular) == 0 && entry.IsDir()
		dirs.plain[id] = plain
		dirs.folded[strings.ToLower(id)] = id
		if plain && validExtensionID(id) == nil {
			dirs.visited++
		}
	}
	return dirs, nil
}

func (s *ExtensionStore) readReceiptFromDisk(paths extensionInstallPaths, id string) *ExtensionReceipt {
	receiptPath := filepath.Join(paths.extensions, id, companionSidecarName)
	info, err := os.Lstat(extensionOSPath(receiptPath))
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	raw, err := readRegularFileBounded(extensionOSPath(receiptPath), companionSidecarCap)
	if err != nil {
		return nil
	}
	return parseExtensionReceipt(raw)
}

type extensionScanResult struct {
	Installed     []InstalledExtension
	ShadowedLocal []InstalledExtension
	Errors        []companionPackError
}

// Scan reads installed extensions using pinned directory opens.
func (s *ExtensionStore) Scan(opts wsconfig.Options) ([]InstalledExtension, []companionPackError) {
	res := s.scanAll(opts)
	return res.Installed, res.Errors
}

func (s *ExtensionStore) scanAll(opts wsconfig.Options) extensionScanResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.scanAllLocked(opts)
}

func (s *ExtensionStore) scanLocked(opts wsconfig.Options) ([]InstalledExtension, []companionPackError) {
	res := s.scanAllLocked(opts)
	return res.Installed, res.Errors
}

func (s *ExtensionStore) scanAllLocked(opts wsconfig.Options) extensionScanResult {
	res := extensionScanResult{Installed: []InstalledExtension{}, ShadowedLocal: []InstalledExtension{}, Errors: []companionPackError{}}
	paths, err := extensionPaths(opts)
	if err != nil {
		res.Errors = append(res.Errors, companionPackError{Path: ".", Message: err.Error()})
		return res
	}
	open := s.open
	if open == nil {
		open = openCompanionPackEntry
	}
	seenFolded := map[string]bool{}
	root, err := open(nil, paths.extensions, true)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		res.Errors = append(res.Errors, companionPackError{Path: ".", Message: "cannot open the extension directory"})
		return res
	}
	if err == nil {
		defer root.Close()
		if !companionDirectory(root) {
			res.Errors = append(res.Errors, companionPackError{Path: ".", Message: "extension directory must be a plain directory"})
			return res
		}
		entries, err := root.ReadDir(-1)
		if err != nil {
			res.Errors = append(res.Errors, companionPackError{Path: ".", Message: "cannot list the extension directory"})
			return res
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		visited := 0
		for _, entry := range entries {
			id := entry.Name()
			seenFolded[strings.ToLower(id)] = true
			if entry.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
				res.Errors = append(res.Errors, companionPackError{ID: id, Path: id, Message: "extension directories must be plain directories"})
				continue
			}
			if !entry.IsDir() {
				continue
			}
			if err := validExtensionID(id); err != nil {
				res.Errors = append(res.Errors, companionPackError{ID: id, Path: id, Message: err.Error()})
				continue
			}
			if visited >= extensionMaxInstalled {
				res.Errors = append(res.Errors, companionPackError{ID: id, Path: id, Message: "local extension directory limit exceeded"})
				continue
			}
			visited++
			dir, err := open(root, id, true)
			if err != nil {
				res.Errors = append(res.Errors, companionPackError{ID: id, Path: id, Message: "cannot open extension directory"})
				continue
			}
			if !companionDirectory(dir) {
				_ = dir.Close()
				res.Errors = append(res.Errors, companionPackError{ID: id, Path: id, Message: "extension directory must be a plain directory"})
				continue
			}
			rawManifest, err := readCompanionLocalFile(open, dir, extensionManifestName, extensionManifestCap)
			if err != nil {
				_ = dir.Close()
				res.Errors = append(res.Errors, companionPackError{ID: id, Path: id + "/" + extensionManifestName, Message: err.Error()})
				continue
			}
			manifest, err := validateExtensionManifest(rawManifest, id, nil)
			if err != nil {
				_ = dir.Close()
				res.Errors = append(res.Errors, companionPackError{ID: id, Path: id + "/" + extensionManifestName, Message: err.Error()})
				continue
			}
			var receipt *ExtensionReceipt
			if rawReceipt, err := readCompanionLocalFile(open, dir, companionSidecarName, companionSidecarCap); err == nil {
				receipt = parseExtensionReceipt(rawReceipt)
			}
			_ = dir.Close()
			res.Installed = append(res.Installed, InstalledExtension{
				ID:       id,
				Dir:      filepath.Join(paths.extensions, id),
				Manifest: manifest,
				Receipt:  receipt,
			})
		}
	}
	r, err := s.loadLocalRegistryLocked(paths, false)
	if err != nil {
		res.Errors = append(res.Errors, companionPackError{Path: localRegistryFileName, Message: err.Error()})
		return res
	}
	ids := make([]string, 0, len(r.entries))
	for id := range r.entries {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		reg, _ := r.registration(id)
		ext := InstalledExtension{LocalDev: true, ID: reg.ID, Dir: reg.SourceDir, Manifest: ExtensionManifest{ID: reg.ID, Name: reg.ID}}
		if seenFolded[strings.ToLower(id)] {
			ext.LocalError = fmt.Sprintf("local development registration %q is shadowed by an extension directory with the same ID under extensions/; unregister this local entry or remove that directory", reg.ID)
			res.ShadowedLocal = append(res.ShadowedLocal, ext)
			continue
		}
		dir, err := normalizeLocalExtensionDir(reg.SourceDir, paths)
		if err == nil && dir != reg.SourceDir {
			err = errors.New("registered local source resolves to a different directory; inspect and register it again")
		}
		if err == nil {
			var m ExtensionManifest
			m, _, err = inspectLocalExtensionDir(open, dir, reg.ID)
			if err == nil {
				ext.Manifest = m
				ext.Receipt = synthesizeLocalExtensionReceipt(reg, m)
			}
		}
		if err != nil {
			ext.LocalError = err.Error()
			res.Errors = append(res.Errors, companionPackError{ID: reg.ID, Path: reg.SourceDir, Message: err.Error()})
		}
		res.Installed = append(res.Installed, ext)
	}
	return res
}

// Install validates the selected marketplace entries under the extension
// installer policy (allowCodeTree + requireTrustConsent, selected strictly by
// install kind) and, unless req.DryRun, enforces trust consent before any write,
// stages each extension under <config-home>/.extension-staging/, and atomically
// swaps it into <config-home>/extensions/<id>/.
func (s *ExtensionStore) Install(opts wsconfig.Options, plan ExtensionInstallPlan, req ExtensionInstallOptions) (ExtensionInstallResult, error) {
	if plan.sourceBundle != nil {
		defer plan.sourceBundle.Release()
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	policy := marketplacePolicyForKind(marketplaceInstallKindExtension)
	listing := ExtensionListing{
		Source:     plan.Origin.Source,
		SourceKind: plan.Origin.SourceKind,
		Commit:     plan.Origin.Commit,
		Name:       plan.Market.Name,
		Owner:      plan.Market.Owner,
		Extensions: []ExtensionListingItem{},
		Errors:     []companionPackError{},
	}
	result := ExtensionInstallResult{Listing: listing}
	paths, err := extensionPaths(opts)
	if err != nil {
		return result, err
	}
	var wanted map[string]bool
	if req.IDs != nil {
		wanted = make(map[string]bool, len(req.IDs))
		for _, id := range req.IDs {
			wanted[id] = true
		}
	}
	if err := s.checkExtensionsRoot(paths); err != nil {
		return result, err
	}
	if !req.DryRun {
		if err := s.recoverStaging(paths); err != nil {
			return result, err
		}
	}
	localReg, err := s.loadLocalRegistryLocked(paths, false)
	if err != nil {
		return result, err
	}
	existingList, _ := s.scanLocked(opts)
	existingByID := make(map[string]InstalledExtension, len(existingList))
	for _, ext := range existingList {
		if !ext.LocalDev {
			existingByID[ext.ID] = ext
		}
	}
	dirs, err := s.localDirs(paths)
	if err != nil {
		return result, err
	}

	for id := range localReg.entries {
		if _, shadowed := dirs.folded[strings.ToLower(id)]; !shadowed {
			dirs.visited++
		}
	}

	type stagedExtension struct {
		id      string
		tree    *extensionFileTree
		receipt ExtensionReceipt
		index   int
	}
	var ready []stagedExtension
	now := s.clock().UTC().Format(time.RFC3339)

	for _, entry := range plan.Market.Extensions {
		item := ExtensionListingItem{
			ID:          entry.ID,
			Name:        entry.Name,
			Version:     entry.Version,
			Author:      entry.Author,
			License:     entry.License,
			Description: entry.Description,
			URL:         entry.URL,
			Status:      companionStatusAvailable,
		}
		if entry.Err != nil {
			fail := companionAsPackError(entry.Err, entry.ID)
			item.Error = &fail
			listing.Extensions = append(listing.Extensions, item)
			continue
		}
		existing, hasExisting := existingByID[entry.ID]
		var existingReceipt *ExtensionReceipt
		if hasExisting && existing.Receipt != nil {
			existingReceipt = existing.Receipt
		} else if dirs.plain[entry.ID] {
			existingReceipt = s.readReceiptFromDisk(paths, entry.ID)
		}
		switch {
		case existingReceipt != nil:
			item.Status = companionStatusOther
			if extensionSameSource(*existingReceipt, plan.Origin) {
				item.Status = companionStatusInstalled
			}
		case hasExisting || dirs.plain[entry.ID]:
			item.Status = companionStatusManual
		}

		if (wanted != nil && !wanted[entry.ID]) || (req.DryRun && entry.URL != "") {
			if entry.URL != "" && item.Status == companionStatusInstalled && existingReceipt != nil && entry.SHA256 != existingReceipt.ArchiveSHA256 {
				item.Status = companionStatusUpdate
			}
			listing.Extensions = append(listing.Extensions, item)
			continue
		}

		tree, manifest, manifestSHA, fail := s.preparePlanEntry(plan, entry, paths, dirs, localReg, existingReceipt, policy)
		if fail != nil {
			item.Error = fail
			listing.Extensions = append(listing.Extensions, item)
			continue
		}
		rev := tree.revision()
		item.Rev = rev
		item.Runtime = manifest.Runtime
		item.Entrypoint = manifest.Entrypoint
		if len(manifest.Command) > 0 {
			item.Command = slices.Clone(manifest.Command)
		}
		if item.Status == companionStatusInstalled && existingReceipt != nil {
			if (entry.URL != "" && entry.SHA256 != existingReceipt.ArchiveSHA256) ||
				(entry.URL == "" && rev != existingReceipt.ExtensionSHA256) {
				item.Status = companionStatusUpdate
			}
		}

		// Trust consent gate runs BEFORE any write or staging directory creation.
		if !req.DryRun && policy.requireTrustConsent {
			if existingReceipt == nil {
				if !req.TrustConsent {
					e := companionPackError{ID: entry.ID, Message: errExtensionTrustConsentRequired.Error()}
					item.Error = &e
					listing.Extensions = append(listing.Extensions, item)
					continue
				}
			} else if !extensionConsentMatches(existingReceipt.TrustConsent, manifest) && !req.TrustConsent {
				e := companionPackError{ID: entry.ID, Message: errExtensionTrustConsentChanged.Error()}
				item.Error = &e
				listing.Extensions = append(listing.Extensions, item)
				continue
			}
		}

		if !req.DryRun {
			if _, existed := dirs.plain[entry.ID]; !existed {
				dirs.visited++
				dirs.plain[entry.ID] = true
			}
		}

		consent := ExtensionTrustConsent{
			GrantedAt:      now,
			ManifestSHA256: manifestSHA,
			Runtime:        manifest.Runtime,
			Entrypoint:     manifest.Entrypoint,
			Command:        slices.Clone(manifest.Command),
		}
		if !req.TrustConsent && existingReceipt != nil && extensionConsentMatches(existingReceipt.TrustConsent, manifest) {
			consent.GrantedAt = existingReceipt.TrustConsent.GrantedAt
		}
		receipt := ExtensionReceipt{
			Kind:            extensionReceiptKind,
			Source:          plan.Origin.Source,
			SourceKind:      plan.Origin.SourceKind,
			Ref:             plan.Origin.Ref,
			Commit:          plan.Origin.Commit,
			ArchiveSHA256:   plan.Origin.ArchiveSHA256,
			ExtensionSHA256: rev,
			Version:         manifest.Version,
			InstalledAt:     now,
			TrustConsent:    consent,
		}
		if entry.URL != "" {
			receipt.ArchiveSHA256 = entry.SHA256
		}
		ready = append(ready, stagedExtension{
			id:      entry.ID,
			tree:    tree,
			receipt: receipt,
			index:   len(listing.Extensions),
		})
		listing.Extensions = append(listing.Extensions, item)
	}

	result.Listing = listing
	if req.DryRun || len(ready) == 0 {
		return result, nil
	}

	run, err := s.prepareStaging(paths)
	if err != nil {
		return result, err
	}
	stranded := false
	defer func() {
		if stranded {
			return
		}
		_ = s.removeTree(run)
	}()

	var written []stagedExtension
	for _, item := range ready {
		if err := writeStagedExtension(filepath.Join(run, item.id), item.tree, item.receipt); err != nil {
			fail := companionPackError{ID: item.id, Message: err.Error()}
			result.Listing.Extensions[item.index].Error = &fail
			continue
		}
		written = append(written, item)
	}
	if len(written) == 0 {
		return result, nil
	}
	if err := os.MkdirAll(extensionOSPath(paths.extensions), 0o755); err != nil {
		return result, companionRefuse(http.StatusInternalServerError, "cannot create the extension directory")
	}

	failed := map[string]string{}
	for _, item := range written {
		if err := s.swapIn(paths, run, item.id); err != nil {
			failed[item.id] = err.Error()
			var lost *companionStrandedError
			stranded = stranded || errors.As(err, &lost)
		}
	}
	installed, _ := s.scanLocked(opts)
	loadedByID := make(map[string]InstalledExtension, len(installed))
	for _, ext := range installed {
		loadedByID[ext.ID] = ext
	}
	for _, item := range written {
		msg, bad := failed[item.id]
		if !bad {
			loaded, ok := loadedByID[item.id]
			if !ok || loaded.Receipt == nil || loaded.Receipt.ExtensionSHA256 != item.receipt.ExtensionSHA256 {
				msg, bad = "the installed extension did not load", true
			}
		}
		if bad {
			fail := companionPackError{ID: item.id, Message: msg}
			result.Listing.Extensions[item.index].Error = &fail
			continue
		}
		result.Listing.Extensions[item.index].Installed = true
		result.Listing.Extensions[item.index].Status = companionStatusInstalled
	}
	result.Installed = installed
	return result, nil
}

func (s *ExtensionStore) preparePlanEntry(
	plan ExtensionInstallPlan,
	entry ExtensionMarketplaceEntry,
	paths extensionInstallPaths,
	dirs companionLocalDirs,
	localReg *localExtensionRegistry,
	existingReceipt *ExtensionReceipt,
	policy marketplacePolicy,
) (*extensionFileTree, ExtensionManifest, string, *companionPackError) {
	fail := func(err error) (*extensionFileTree, ExtensionManifest, string, *companionPackError) {
		e := companionAsPackError(err, entry.ID)
		return nil, ExtensionManifest{}, "", &e
	}
	if localReg != nil {
		if _, isLocal := localReg.registration(entry.ID); isLocal {
			return fail(errors.New("a local development extension already uses this extension ID; unregister it first"))
		}
	}
	if spelled, clash := dirs.folded[strings.ToLower(entry.ID)]; clash && spelled != entry.ID {
		return fail(errors.New("an extension directory whose name differs only by case already uses this extension ID; remove it yourself to install this one"))
	}
	if plain, exists := dirs.plain[entry.ID]; exists {
		if !plain {
			return fail(errors.New("a file or link that is not an extension directory already uses this extension ID"))
		}
		if existingReceipt == nil {
			return fail(errors.New("a hand-made extension already uses this extension ID; remove it yourself to install this one"))
		}
	} else if dirs.visited >= extensionMaxInstalled {
		return fail(fmt.Errorf("the local extension limit of %d is reached", extensionMaxInstalled))
	}

	inflate := plan.Inflate
	if inflate == nil {
		if plan.Archive != nil && plan.Archive.inflate != nil {
			inflate = plan.Archive.inflate
		} else {
			inflate = newCompanionInflate()
		}
	}

	var tree *extensionFileTree
	var err error
	switch {
	case entry.URL != "":
		if plan.External == nil {
			return fail(errors.New("external extension URLs need a network source"))
		}
		extArchive, err := plan.External(entry, inflate)
		if err != nil {
			return fail(err)
		}
		prefix, ok := extArchive.root(extensionManifestName)
		if !ok {
			return fail(errors.New("the extension zip must hold ws-extension.json at its root or in its single top-level directory"))
		}
		tree, err = extractExtensionZipTree(extArchive, entry.ID, prefix, policy)
		if err != nil {
			return fail(err)
		}
	case plan.Archive != nil:
		prefix := plan.Market.prefix + entry.Path + "/"
		if _, ok := plan.Archive.files[prefix+extensionManifestName]; !ok {
			return fail(errors.New("path does not hold ws-extension.json"))
		}
		tree, err = extractExtensionZipTree(plan.Archive, entry.ID, prefix, policy)
		if err != nil {
			return fail(err)
		}
	case plan.CloneDir != "":
		tree, err = extractExtensionDirTree(plan.CloneDir, entry.ID, entry.Path, policy, inflate)
		if err != nil {
			return fail(err)
		}
	default:
		return fail(errors.New("install plan has neither an archive nor a cloned directory"))
	}

	rawManifest, ok := tree.files[extensionManifestName]
	if !ok {
		return fail(errors.New("extension tree is missing ws-extension.json"))
	}
	manifest, err := validateExtensionManifest(rawManifest, entry.ID, tree)
	if err != nil {
		return fail(err)
	}
	msum := sha256.Sum256(rawManifest)
	return tree, manifest, hex.EncodeToString(msum[:]), nil
}

func extensionSameSource(receipt ExtensionReceipt, origin extensionSourceOrigin) bool {
	if receipt.SourceKind != origin.SourceKind {
		return false
	}
	return origin.SourceKind == "local" || receipt.Source == origin.Source
}

func writeStagedExtension(dir string, tree *extensionFileTree, receipt ExtensionReceipt) error {
	if err := os.Mkdir(extensionOSPath(dir), 0o755); err != nil {
		return errors.New("cannot create the extension staging directory")
	}
	rawReceipt, err := json.MarshalIndent(receipt, "", "  ")
	if err != nil {
		return err
	}
	rawReceipt = append(rawReceipt, '\n')
	if err := writeNewFileExclusive(filepath.Join(dir, companionSidecarName), rawReceipt, 0o644); err != nil {
		return errors.New("cannot write the extension receipt")
	}
	for _, rel := range tree.names {
		target := filepath.Join(dir, filepath.FromSlash(rel))
		parent := filepath.Dir(target)
		if parent != dir {
			if err := os.MkdirAll(extensionOSPath(parent), 0o755); err != nil {
				return errors.New("cannot create staged extension subdirectory")
			}
		}
		perm := tree.modes[rel]
		if perm == 0 {
			perm = 0o644
		}
		if err := writeNewFileExclusive(target, tree.files[rel], perm); err != nil {
			return errors.New("cannot write the staged extension")
		}
	}
	return nil
}

func writeNewFileExclusive(path string, data []byte, perm fs.FileMode) error {
	f, err := os.OpenFile(extensionOSPath(path), os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

func (s *ExtensionStore) swapIn(paths extensionInstallPaths, run, id string) error {
	target := filepath.Join(paths.extensions, id)
	old := filepath.Join(run, companionSwapAside+id)
	_, err := os.Lstat(extensionOSPath(target))
	replacing := err == nil
	if replacing {
		if err := s.renameFile(target, old); err != nil {
			return errors.New("cannot move the installed extension aside")
		}
	}
	if err := s.renameFile(filepath.Join(run, id), target); err != nil {
		if replacing && s.renameFile(old, target) != nil {
			return &companionStrandedError{"cannot move the staged extension into place, and the previous extension could not be restored; it is kept aside and the next install or uninstall restores it"}
		}
		return errors.New("cannot move the staged extension into place")
	}
	return nil
}

// Uninstall removes an installed extension from <config-home>/extensions/<id>.
// Hand-made directories without a valid extension receipt are refused.
func (s *ExtensionStore) Uninstall(opts wsconfig.Options, id string) error {
	if validExtensionID(id) != nil {
		return companionRefuse(http.StatusNotFound, "extension not found")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	paths, err := extensionPaths(opts)
	if err != nil {
		return err
	}
	if err := s.checkExtensionsRoot(paths); err != nil {
		return err
	}
	if err := s.recoverStaging(paths); err != nil {
		return err
	}
	dirs, err := s.localDirs(paths)
	if err != nil {
		return err
	}
	directoryID := id
	if spelled, exists := dirs.folded[strings.ToLower(id)]; exists {
		directoryID = spelled
	} else {
		r, err := s.loadLocalRegistryLocked(paths, false)
		if err != nil {
			return err
		}
		reg, exists := r.registration(id)
		if !exists {
			return companionRefuse(http.StatusNotFound, "extension not found")
		}
		if _, err := s.unregisterLocalLocked(paths, reg.ID); err != nil {
			return err
		}
		if err := wsext.RemovePluginState(opts, reg.ID); err != nil {
			return err
		}
		return s.removePluginCredentials(opts, reg.ID)
	}
	target := filepath.Join(paths.extensions, directoryID)
	info, err := os.Lstat(extensionOSPath(target))
	if err != nil || info.Mode().Type() != fs.ModeDir {
		return companionRefuse(http.StatusNotFound, "extension not found")
	}
	if s.readReceiptFromDisk(paths, directoryID) == nil {
		return companionRefuse(http.StatusConflict, "only installed extensions can be uninstalled; remove a hand-made extension yourself")
	}
	run, err := s.prepareStaging(paths)
	if err != nil {
		return err
	}
	defer func() {
		_ = s.removeTree(run)
	}()
	if err := s.renameFile(target, filepath.Join(run, companionUninstallAside+directoryID)); err != nil {
		return companionRefuse(http.StatusInternalServerError, "cannot remove the extension directory")
	}
	// Drop the uninstalled plugin's extensions-state.json entry and wscred
	// plugin credentials (leaving other plugins and unknown members intact;
	// updates never touch these files).
	if err := wsext.RemovePluginState(opts, id); err != nil {
		return companionRefuse(http.StatusInternalServerError, "removed extension files but failed to clear extension state: "+err.Error())
	}
	if err := s.removePluginCredentials(opts, id); err != nil {
		return companionRefuse(http.StatusInternalServerError, "removed extension files but failed to clear extension credentials: "+err.Error())
	}
	return nil
}

func (s *ExtensionStore) removePluginCredentials(opts wsconfig.Options, id string) error {
	if s.CredStore != nil {
		_, err := s.CredStore.RemoveExtensionPlugin(id)
		return err
	}
	credPath, err := wscred.DefaultPath(opts.CacheHome)
	if err != nil {
		return nil
	}
	if _, err := os.Stat(credPath); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	_, err = wscred.NewStore(credPath).RemoveExtensionPlugin(id)
	return err
}
