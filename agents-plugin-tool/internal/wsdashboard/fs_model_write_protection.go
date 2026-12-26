package wsdashboard

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
)

var errModelDaemonState = errors.New("daemon state is read-only to model file tools")

// ModelFileWriteOptions pins the trusted inputs for a single model write.
// State selects the primary cache. Home and StateDir add the caller's home
// and explicit daemon directory to the process protections. Only a bound
// file call supplies the scratch pair, taken from the same wsfs.Files and
// admitted authority that will perform the mutation. Grants leave it empty.
// ScopedReplacement is set for a workdir-write or read-only mutation, which
// publishes a new file and leaves every hard link to the old one untouched:
// a multiply linked destination is then compared only with the named daemon
// state files, never walked against the whole cache. Zero is a full write.
type ModelFileWriteOptions struct {
	State             wsstate.Options
	Home              string
	StateDir          string
	ScratchBase       string
	ScratchWriteRoot  string
	ScopedReplacement bool
}

// NewModelFileWriteProtection protects the daemon's state directory on
// write calls. Read calls use the file credential guard without state restrictions.
func NewModelFileWriteProtection() *modelFileWriteProtection {
	p := &modelFileWriteProtection{}
	dir, err := Dir("")
	if err != nil {
		p.stateErr = fmt.Errorf("resolve daemon state directory: %w", err)
		return p
	}
	if !filepath.IsAbs(dir) || networkPath(dir) || deviceElement(dir) {
		p.stateErr = errors.New("daemon state directory is not a local path")
		return p
	}
	p.ProviderCredentialProtection = NewFileCredentialProtection()
	p.stateDir = filepath.Clean(dir)
	p.stateRoot = &denySet{loaded: true, lower: []string{strings.ToLower(p.stateDir)}}
	p.stateRoot.prepareComparisonPaths()
	return p
}

type modelFileWriteProtection struct {
	*ProviderCredentialProtection
	// cache, set by NewModelFileWriteProtectionFor, protects every cache
	// root and state directory; nil keeps the dashboard-only protection.
	cache *modelCacheGuard
	// scoped mutations replace the destination; see ScopedReplacement.
	scoped bool
	// linkVolume replaces the Windows volume query of the link walk for
	// this guard only; nil is the real query.
	linkVolume  modelVolumeQuery
	stateDir    string
	stateRoot   *denySet
	rootLoaded  bool
	files       []os.FileInfo
	filesLoaded bool
	stateErr    error
}

func (p *modelFileWriteProtection) CheckPath(path string) error {
	if p.stateErr != nil {
		return p.stateErr
	}
	if p.DeniesName(path) {
		return errProviderCredentialPath
	}
	if p.stateRoot.containsBasePath(strings.ToLower(filepath.Clean(path))) {
		return errModelDaemonState
	}
	exempt := false
	var areaErr error
	if p.cache != nil {
		// A state directory refuses at once. A cache area refusal waits for
		// the credential check, so a credential path is reported as one.
		if exempt, areaErr = p.cache.checkName(path); areaErr == errModelDaemonState {
			return areaErr
		}
	}
	if err := p.ProviderCredentialProtection.CheckPath(path); err != nil {
		return err
	}
	if areaErr != nil {
		return areaErr
	}
	if p.cache != nil {
		// The guard's roots include this state directory's identity.
		if err := p.cache.checkIdentity(path, exempt); err != nil {
			return err
		}
		p.cache.scratchUsed = p.cache.scratchUsed || exempt
		return nil
	}
	if err := p.loadRootIdentity(); err != nil {
		return err
	}
	if len(p.stateRoot.ids) > 0 && p.stateRoot.aboveDenied(filepath.Clean(path), p.stateRoot.ids) {
		return errModelDaemonState
	}
	return nil
}

func (p *modelFileWriteProtection) CheckOpened(file *os.File, info os.FileInfo) error {
	if p.stateErr != nil {
		return p.stateErr
	}
	if err := p.ProviderCredentialProtection.CheckOpened(file, info); err != nil {
		return err
	}
	if info.IsDir() && p.cache != nil {
		if err := p.cache.checkOpenedDir(info); err != nil {
			return err
		}
	} else if info.IsDir() {
		if err := p.loadRootIdentity(); err != nil {
			return err
		}
		if sameDeniedFile(info, p.stateRoot.ids) {
			return errModelDaemonState
		}
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	// Root protection handles paths into the store. Only a destination
	// with another directory entry can be a hard link to a state file.
	linked, err := wsfs.HasMultipleLinks(file, info)
	if err != nil {
		return fmt.Errorf("cannot verify daemon state file identity: check destination link count: %w", err)
	}
	if !linked {
		return nil
	}
	if p.cache != nil && !p.scoped {
		return p.cache.checkLinked(file, info, p.linkVolume)
	}
	if !p.filesLoaded {
		p.filesLoaded = true
		if err := p.loadStateFiles(); err != nil {
			p.stateErr = fmt.Errorf("cannot verify daemon state file identity: %w", err)
			return p.stateErr
		}
	}
	if sameDeniedFile(info, p.files) {
		return errModelDaemonState
	}
	return nil
}

func (p *modelFileWriteProtection) loadRootIdentity() error {
	if p.rootLoaded {
		return p.stateErr
	}
	p.rootLoaded = true
	info, err := os.Stat(p.stateDir)
	if errors.Is(err, os.ErrNotExist) {
		// First use can precede creation of the dashboard directory. A
		// dangling final link is an unresolved directory, not an absent one.
		if _, linkErr := os.Lstat(p.stateDir); errors.Is(linkErr, os.ErrNotExist) {
			return nil
		}
	}
	if err == nil && !info.IsDir() {
		err = errors.New("path is not a directory")
	}
	if err != nil {
		p.stateErr = fmt.Errorf("resolve daemon state directory: %w", err)
		return p.stateErr
	}
	p.stateRoot.ids = append(p.stateRoot.ids, info)
	return nil
}

// loadStateFiles collects the named daemon state files of the dashboard
// directory, or of every existing state directory the cache guard names,
// each directory once however it is spelled.
func (p *modelFileWriteProtection) loadStateFiles() error {
	if p.cache == nil {
		return p.loadFileIdentities(p.stateDir)
	}
	if err := p.cache.load(); err != nil {
		return err
	}
	var loaded []os.FileInfo
	for _, root := range p.cache.roots {
		if !root.state || root.info == nil || sameDeniedFile(root.info, loaded) {
			continue
		}
		loaded = append(loaded, root.info)
		if err := p.loadFileIdentities(root.path); err != nil {
			return err
		}
	}
	return nil
}

// Retained name check for the persisted journal directory under each session.
func (p *modelFileWriteProtection) loadFileIdentities(stateDir string) error {
	add := func(path string) error {
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err == nil && info.Mode().IsRegular() {
			p.files = append(p.files, info)
		}
		return err
	}
	db := filepath.Join(stateDir, wsmeta.DBName)
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if err := add(db + suffix); err != nil {
			return err
		}
	}
	sessions, err := os.ReadDir(SessionDir(stateDir, ""))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, session := range sessions {
		if !session.IsDir() {
			continue
		}
		dir := SessionDir(stateDir, session.Name())
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		inbox := wsinbox.Dir(dir)
		for _, entry := range entries {
			switch strings.ToLower(entry.Name()) {
			case AgentRecordFileName, registrationFileName, SessionPermissionFileName,
				SessionSystemPromptFileName, wslive.SnapshotName:
				if err := add(filepath.Join(dir, entry.Name())); err != nil {
					return err
				}
			case wsstate.WerkJournalDirName:
				journalDir := filepath.Join(dir, entry.Name())
				journals, err := os.ReadDir(journalDir)
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				if err != nil {
					return err
				}
				for _, journal := range journals {
					if strings.EqualFold(filepath.Ext(journal.Name()), ".jsonl") {
						if err := add(filepath.Join(journalDir, journal.Name())); err != nil {
							return err
						}
					}
				}
			case filepath.Base(inbox):
				if err := wsinbox.VisitTurnInputPaths(inbox, add); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
