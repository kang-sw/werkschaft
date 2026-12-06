package wsdashboard

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

//go:embed all:assets/scenery-packs/official
var sceneryOfficialFS embed.FS

type sceneryPackEntry struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Layer   string   `json:"layer"`
	Rev     string   `json:"rev"`
	Slots   []string `json:"slots"`
	Shadows []string `json:"shadows"`
	Files   []string `json:"files"`
}

type sceneryPackError struct {
	ID      string `json:"id,omitempty"`
	Layer   string `json:"layer"`
	Path    string `json:"path,omitempty"`
	File    string `json:"file,omitempty"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type sceneryPackCatalog struct {
	Rev        string             `json:"rev"`
	Packs      []sceneryPackEntry `json:"packs"`
	Errors     []sceneryPackError `json:"errors"`
	DevFolders int                `json:"devFolders"`
}

type sceneryPack struct {
	entry sceneryPackEntry
	files map[string][]byte
}

// Each result retains its own valid bytes and errors. Keeping layers separate
// lets a Dev observation replace one folder without reopening other packs.
type sceneryPackResult struct {
	folder   string
	pack     *sceneryPack
	errors   []sceneryPackError
	observed map[string]companionStudioFile
}

type scenerySnapshot struct {
	catalog                  sceneryPackCatalog
	byID                     map[string]*sceneryPack
	official, installed, dev []sceneryPackResult
}

// SceneryPackStore publishes immutable memory snapshots. Its zero value uses
// the embedded official bundle and the persisted Dev registry. Injection fields are set
// before first use; devSource must return a copy in registry order.
type SceneryPackStore struct {
	active     atomic.Pointer[scenerySnapshot]
	scanMu     sync.Mutex
	officialFS fs.FS // root contains pack directories; nil selects the embed
	devSource  func() []string
	open       companionPackOpen
	trace      func(op string)
	// Called after each changed catalog is published, with scanMu held. It may
	// read the active snapshot, but must not reload or rebuild synchronously.
	onCatalogChange func(previous, current *scenerySnapshot)
	devRegistry     *sceneryDevRegistry // scanMu protects the registry and its error
	events          sceneryEventHub
	devTick         func() (<-chan time.Time, func())
	devNow          func() time.Time
	devPollDone     func() // optional test notification after a complete poll
}

func newSceneryPackStore(official fs.FS, devSource func() []string) *SceneryPackStore {
	return &SceneryPackStore{officialFS: official, devSource: devSource}
}

func (s *SceneryPackStore) snapshot(opts wsconfig.Options) *scenerySnapshot {
	if current := s.active.Load(); current != nil {
		return current
	}
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	if current := s.active.Load(); current != nil {
		return current
	}
	return s.load(opts)
}

func (s *SceneryPackStore) reload(opts wsconfig.Options) *scenerySnapshot {
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	s.devFolders(opts, true)
	previous := s.active.Load()
	current := s.load(opts)
	if previous != nil && previous.catalog.Rev == current.catalog.Rev {
		s.events.mu.Lock()
		s.catalogEventLocked(current.catalog.Rev)
		s.reconcileSceneryPollLocked()
		s.events.mu.Unlock()
	}
	return current
}

func (s *SceneryPackStore) load(opts wsconfig.Options) *scenerySnapshot {
	var official []sceneryPackResult
	if old := s.active.Load(); old != nil {
		official = old.official
	} else {
		official = s.scanOfficial()
	}
	installed := s.scanInstalled(opts)
	var dev []sceneryPackResult
	previous := map[string]*sceneryPack{}
	if old := s.active.Load(); old != nil {
		for _, result := range old.dev {
			previous[result.folder] = result.pack
		}
	}
	for _, folder := range s.devFolders(opts, false) {
		result := s.scanDev(folder)
		if result.pack == nil {
			result.pack = previous[folder]
		}
		dev = append(dev, result)
	}
	return s.publish(official, installed, dev)
}

// rebuildDev replaces only a registered folder's result. Other layer results
// and bytes are shared immutably. A failed edit keeps that folder's last valid
// pack while publishing its current validation errors.
func (s *SceneryPackStore) rebuildDev(opts wsconfig.Options, folder string) *scenerySnapshot {
	s.snapshot(opts)
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	old := s.active.Load()
	dev := append([]sceneryPackResult(nil), old.dev...)
	for i, result := range dev {
		if result.folder != folder {
			continue
		}
		next := s.scanDev(folder)
		if next.pack == nil {
			next.pack = result.pack
		}
		dev[i] = next
		return s.publish(old.official, old.installed, dev)
	}
	return old
}

func (s *SceneryPackStore) publish(official, installed, dev []sceneryPackResult) *scenerySnapshot {
	next := &scenerySnapshot{
		catalog: sceneryPackCatalog{Packs: []sceneryPackEntry{}, Errors: []sceneryPackError{}, DevFolders: len(dev)},
		byID:    make(map[string]*sceneryPack), official: official, installed: installed, dev: dev,
	}
	if s.devRegistry != nil && s.devRegistry.err != nil {
		next.catalog.Errors = append(next.catalog.Errors, sceneryPackError{Layer: "dev", Code: "registry", Message: s.devRegistry.err.Error()})
	}
	// Registry paths participate in the catalog revision even if all its packs
	// fail or swapping folders leaves the resolved bytes unchanged.
	folders := make([]string, 0, len(dev))
	for _, r := range dev {
		folders = append(folders, r.folder)
	}
	for _, layer := range [][]sceneryPackResult{dev, installed, official} {
		seen := map[string]bool{}
		for _, result := range layer {
			next.catalog.Errors = append(next.catalog.Errors, result.errors...)
			pack := result.pack
			if pack == nil {
				continue
			}
			id := pack.entry.ID
			if seen[id] {
				next.catalog.Errors = append(next.catalog.Errors, sceneryPackError{ID: id, Layer: pack.entry.Layer, Path: result.folder, Code: "duplicate_id", Message: "an earlier shader pack folder serves this id"})
				continue
			}
			seen[id] = true
			if winner := next.byID[id]; winner != nil {
				winner.entry.Shadows = append(winner.entry.Shadows, pack.entry.Layer)
			} else {
				copyPack := *pack
				copyPack.entry.Shadows = []string{}
				next.byID[id] = &copyPack
			}
		}
	}
	ids := make([]string, 0, len(next.byID))
	for id := range next.byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		next.catalog.Packs = append(next.catalog.Packs, next.byID[id].entry)
	}
	raw, _ := json.Marshal(struct {
		Catalog sceneryPackCatalog
		Folders []string
	}{next.catalog, folders})
	sum := sha256.Sum256(raw)
	next.catalog.Rev = hex.EncodeToString(sum[:8])
	old := s.active.Swap(next)
	if old == nil || old.catalog.Rev != next.catalog.Rev {
		s.sceneryCatalogChanged(old, next)
		if s.onCatalogChange != nil {
			s.onCatalogChange(old, next)
		}
	}
	return next
}

func sceneryResult(layer, folder, id, file, code, message string) sceneryPackResult {
	return sceneryPackResult{folder: folder, errors: []sceneryPackError{{ID: id, Layer: layer, Path: folder, File: file, Code: code, Message: message}}}
}

func sceneryValidated(files []sceneryPackFile, layer, folder, expectedID string) sceneryPackResult {
	info, issues := validateSceneryPackFiles(files)
	result := sceneryPackResult{folder: folder}
	for _, issue := range issues {
		result.errors = append(result.errors, sceneryPackError{ID: info.ID, Layer: layer, Path: folder, File: issue.File, Code: issue.Code, Message: issue.Message})
	}
	if expectedID != "" && info.ID != "" && expectedID != info.ID {
		result.errors = append(result.errors, sceneryPackError{ID: expectedID, Layer: layer, Path: folder, File: sceneryPackManifestName, Code: "id", Message: "pack directory name must equal the manifest id"})
	}
	if len(result.errors) != 0 {
		return result
	}
	pack := &sceneryPack{entry: sceneryPackEntry{ID: info.ID, Name: info.Name, Layer: layer, Slots: info.Slots, Shadows: []string{}, Files: []string{}}, files: make(map[string][]byte)}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	h := sha256.New()
	for _, file := range files {
		pack.files[file.Name] = file.Data
		pack.entry.Files = append(pack.entry.Files, file.Name)
		hashCompanionPart(h, []byte(file.Name))
		hashCompanionPart(h, file.Data)
	}
	pack.entry.Rev = hex.EncodeToString(h.Sum(nil)[:8])
	result.pack = pack
	return result
}
