package wsdashboard

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

const (
	companionDefaultID    = "default"
	companionManifestName = "pack.json"
	companionMaxPacks     = 32
	companionManifestCap  = 512 << 10
	companionAssetCap     = 2 << 20
	companionCacheCap     = 128 << 20
)

// CompanionPackStore loads one immutable catalog on demand. Reloads are
// serialized with first use. Metadata reads never wait on disk; local payloads
// are loaded through a separate bounded byte cache.
type CompanionPackStore struct {
	active   atomic.Pointer[companionSnapshot]
	resident companionByteResidency
	scanMu   sync.Mutex
	open     companionPackOpen // nil selects the disk implementation
	// installMu serializes install, update, uninstall, and dry runs. It is
	// always taken before scanMu, never while holding it.
	installMu    sync.Mutex
	trace        func(op string)                     // counts installer file operations in tests
	rename       func(oldPath, newPath string) error // injects rename failures in tests; nil selects os.Rename
	removeAll    func(path string) error             // injects removal failures in tests; nil selects os.RemoveAll
	fault        func(op, name string) error         // injects clip write rename/remove failures in tests
	afterPublish func()                              // runs after a studio observation publishes its snapshot; nil in production, test-only and not a file operation
}

type companionPackOpen func(parent companionPackFile, name string, directory bool) (companionPackFile, error)

type companionPackFile interface {
	io.ReadCloser
	Stat() (fs.FileInfo, error)
	ReadDir(int) ([]fs.DirEntry, error)
	Fd() uintptr
	Name() string
}

type companionPackInfo struct {
	ID        string             `json:"id"`
	Name      string             `json:"name"`
	Schema    string             `json:"schema"`
	Renderer  string             `json:"renderer"`
	Source    string             `json:"source"`
	Rev       string             `json:"rev"`
	Presets   []string           `json:"presets"`
	AutoMatch companionAutoMatch `json:"autoMatch"`
	// Persona is the validated pack persona; the shell's companion modal
	// reads it here rather than from the raw manifest.
	Persona *CompanionPersona `json:"persona,omitempty"`
	// Origin is the install sidecar of an installed local pack, read during
	// a scan; a hand-made pack or a malformed sidecar has none.
	Origin *companionSidecar `json:"origin,omitempty"`
	// ClipWarnings lists dropped actions/sentinels entries, disabled clips
	// and ignored reserved fields of a VRM pack; the pack still loads.
	ClipWarnings []string `json:"clipWarnings,omitempty"`
	// StateMachine describes the pack's optional sandboxed script; nil when
	// legacy packs declare none; VRM packs may inherit the embedded base.
	StateMachine *companionStateMachineInfo `json:"stateMachine,omitempty"`
}

type companionPackError struct {
	ID      string `json:"id"`
	Path    string `json:"path"`
	Message string `json:"message"`
}

type companionPack struct {
	fileMeta          map[string]companionFileMetadata
	location          companionPackLocation
	directorClips     map[string]companionDirectorClip
	info              companionPackInfo
	manifest          []byte
	effectiveManifest []byte
	// assets/clips contain payloads only on eager validation/write models.
	// Published packs keep nil values as immutable membership indexes.
	assets     map[string][]byte
	vrmVersion string
	size       int
	// files is the validator's flat asset order, which the revision hashes.
	files []string
	// catalog is the parsed actions/sentinels state of a VRM pack, and clips
	// holds the loaded, validated clip files by clips/-prefixed name. Both
	// are immutable once the pack is published.
	catalog *companionClipCatalog
	clips   map[string][]byte
}

type companionSnapshot struct {
	packs  []companionPackInfo
	errors []companionPackError
	byID   map[string]*companionPack
}

type companionAutoResolution struct {
	PackID    string `json:"packId"`
	MatchedBy string `json:"matchedBy"`
}

type companionCatalog struct {
	Packs        []companionPackInfo     `json:"packs"`
	Errors       []companionPackError    `json:"errors"`
	ResolvedAuto companionAutoResolution `json:"resolvedAuto"`
}

func (s *CompanionPackStore) snapshot(opts wsconfig.Options) *companionSnapshot {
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

func (s *CompanionPackStore) reload(opts wsconfig.Options) *companionSnapshot {
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	return s.load(opts)
}

// load is called with scanMu held. It finishes the full snapshot before the
// atomic swap.
func (s *CompanionPackStore) load(opts wsconfig.Options) *companionSnapshot {
	next := &companionSnapshot{
		packs:  []companionPackInfo{},
		errors: []companionPackError{},
		byID:   make(map[string]*companionPack),
	}
	s.scanLocal(next, opts)
	s.active.Store(next)
	return next
}

func (s *CompanionPackStore) scanLocal(snapshot *companionSnapshot, opts wsconfig.Options) {
	configPath, err := wsconfig.GlobalPath(opts)
	if err != nil {
		snapshot.addError("", ".", "cannot resolve the companion pack directory")
		return
	}
	open := s.open
	if open == nil {
		open = openCompanionPackEntry
	}
	root, err := open(nil, filepath.Join(filepath.Dir(configPath), "companions"), true)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		snapshot.addError("", ".", "cannot open the companion pack directory")
		return
	}
	defer root.Close()
	if !companionDirectory(root) {
		snapshot.addError("", ".", "companion pack directory must be a plain directory")
		return
	}
	entries, err := root.ReadDir(-1)
	if err != nil {
		snapshot.addError("", ".", "cannot list the companion pack directory")
		return
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })

	var visited, cached int
	for _, entry := range entries {
		id := entry.Name()
		if entry.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			snapshot.addError(id, id, "pack directories must be plain directories")
			continue
		}
		if !entry.IsDir() {
			continue
		}
		switch {
		case id == companionDefaultID || id == "auto":
			snapshot.addError(id, id, "pack ID is reserved")
		case !companionPackID.MatchString(id):
			snapshot.addError(id, id, "invalid pack ID")
		case visited >= companionMaxPacks:
			snapshot.addError(id, id, "local pack directory limit exceeded")
		default:
			pack, name, err := loadCompanionLocal(open, root, id, companionCacheCap-cached)
			if err != nil {
				// Gracefully skip legacy 2D (ws-companion/v1) directories left on disk
				// without deleting them, polluting the catalog error list, or consuming
				// the 32-pack VRM cap (T1).
				if errors.Is(err, errCompanionLegacy2DPack) {
					continue
				}
				visited++
				snapshot.addError(id, name, err.Error())
				continue
			}
			visited++
			cached += pack.size
			snapshot.add(pack.freeze(companionPackLocation{store: s, root: filepath.Join(filepath.Dir(configPath), "companions")}))
		}
	}
}

func loadCompanionLocal(open companionPackOpen, root companionPackFile, id string, budget int) (*companionPack, string, error) {
	dir, err := open(root, id, true)
	if err != nil {
		return nil, id, fmt.Errorf("cannot open pack directory")
	}
	defer dir.Close()
	if !companionDirectory(dir) {
		return nil, id, fmt.Errorf("pack directory must be a plain directory")
	}
	pack, name, err := loadCompanionPack(id, "local", budget, func(name string, limit int) ([]byte, error) {
		return readCompanionLocalFile(open, dir, name, limit)
	})
	if err != nil {
		return pack, id + "/" + name, err
	}
	// The sidecar is read here only, during a scan or reload; warm requests
	// serve the snapshot. It is not counted against the cache budget.
	pack.info.Origin = readCompanionSidecar(open, dir)
	// Clip files load after the flat assets, through a pinned clips/ open,
	// and only those the catalog names.
	loadCompanionLocalClips(open, dir, pack, budget)
	if pack.catalog != nil {
		loadCompanionLocalV2Clips(open, dir, pack, budget)
	}
	prepareCompanionEffective(pack)
	return pack, name, nil
}

func companionDirectory(f companionPackFile) bool {
	info, err := f.Stat()
	return err == nil && info.Mode().Type() == fs.ModeDir
}

var errCompanionFileLimit = errors.New("file byte limit exceeded")

func readCompanionLocalFile(open companionPackOpen, parent companionPackFile, name string, limit int) ([]byte, error) {
	raw, _, err := readCompanionLocalFileMode(open, parent, name, limit)
	return raw, err
}

// readCompanionLocalFileMode is readCompanionLocalFile that also reports the
// file's permission bits from the same handle.
func readCompanionLocalFileMode(open companionPackOpen, parent companionPackFile, name string, limit int) ([]byte, fs.FileMode, error) {
	file, err := open(parent, name, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, fmt.Errorf("cannot open file: %w", fs.ErrNotExist)
	}
	if err != nil {
		return nil, 0, fmt.Errorf("cannot open file (only plain files are allowed)")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("expected a regular file")
	}
	if info.Size() > int64(limit) {
		return nil, 0, errCompanionFileLimit
	}
	raw, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return nil, 0, fmt.Errorf("cannot read file")
	}
	if len(raw) > limit {
		return nil, 0, errCompanionFileLimit
	}
	return raw, info.Mode().Perm(), nil
}

func loadCompanionPack(id, source string, budget int, read func(string, int) ([]byte, error)) (*companionPack, string, error) {
	return loadCompanionPackWithValidator(id, source, budget, read, validateCompanionManifest)
}

func loadCompanionPackWithValidator(
	id, source string,
	budget int,
	read func(string, int) ([]byte, error),
	validate func([]byte, string) (companionManifest, []string, error),
) (*companionPack, string, error) {
	packCap := companionVrmPackCap
	readWithinBudget := func(name string, fileCap, used int) ([]byte, error) {
		cacheLeft, packLeft := budget-used, packCap-used
		data, err := read(name, min(fileCap, cacheLeft, packLeft))
		if errors.Is(err, errCompanionFileLimit) {
			switch {
			case cacheLeft < fileCap && cacheLeft < packLeft:
				err = fmt.Errorf("total local pack cache byte limit exceeded")
			case packLeft < fileCap:
				err = fmt.Errorf("pack byte limit exceeded")
			}
		}
		return data, err
	}

	raw, err := readWithinBudget(companionManifestName, companionManifestCap, 0)
	if err != nil {
		return nil, companionManifestName, err
	}
	manifest, files, err := validate(raw, id)
	if err != nil {
		return nil, companionManifestName, err
	}
	pack := &companionPack{manifest: raw, assets: make(map[string][]byte, len(files)), size: len(raw), files: files}
	stickerFiles := map[string]bool{}
	for _, sticker := range manifest.Stickers {
		stickerFiles[sticker.File] = true
	}
	// A shared thumbnail remains required even when its sticker use is dropped.
	if obj, err := parseCompanionObject(raw); err == nil {
		var thumbnail string
		_ = obj.field("thumbnail", &thumbnail)
		delete(stickerFiles, thumbnail)
	}
	for _, name := range files {
		data, err := readWithinBudget(name, companionAssetCapFor(name), pack.size)
		if stickerFiles[name] {
			if err == nil {
				err = checkCompanionStickerRaster(name, data)
			}
			if err != nil {
				manifest.Warnings = append(manifest.Warnings, fmt.Sprintf("stickers.%s: %v; dropped", name, err))
				continue
			}
		}
		if err != nil {
			return nil, name, err
		}
		switch {
		case validCompanionVRMFile(name):
			ver, err := inspectCompanionVRM(data)
			if err != nil {
				return nil, name, err
			}
			pack.vrmVersion = ver
		case validCompanionVRMAFile(name):
			if err := validateCompanionVRMA(data); err != nil {
				return nil, name, err
			}
		}
		pack.size += len(data)
		pack.assets[name] = data
	}
	var script *companionStateMachineInfo
	if name := manifest.StateMachine; name != "" {
		data, err := readWithinBudget(name, companionStateMachineCap, pack.size)
		if script = companionLoadedStateMachine(name, data, err); script.usable() {
			pack.size += len(data)
			pack.assets[name] = data
		}
	}

	auto := manifest.AutoMatch
	if auto.Harnesses == nil {
		auto.Harnesses = []string{}
	}
	if auto.Models == nil {
		auto.Models = []string{}
	}
	pack.info = companionPackInfo{
		ID: id, Name: manifest.Name, Schema: manifest.Schema, Renderer: companionPackRendererVRM, Source: source,
		Rev: companionPackRevision(raw, files, pack.assets, nil), Presets: []string{}, AutoMatch: auto,
		Persona: manifest.Persona, StateMachine: script,
	}
	// The validator accepted the manifest, so it is a JSON object.
	if obj, err := parseCompanionObject(raw); err == nil {
		pack.catalog, pack.info.ClipWarnings = parseCompanionClipCatalog(obj)
	}
	pack.info.ClipWarnings = append(pack.info.ClipWarnings, manifest.Warnings...)
	prepareCompanionEffective(pack)
	return pack, "", nil
}

func hashCompanionPart(h hash.Hash, data []byte) {
	// Length framing prevents concatenation ambiguities across files.
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(len(data)))
	_, _ = h.Write(length[:])
	_, _ = h.Write(data)
}

func (s *companionSnapshot) add(pack *companionPack) {
	s.packs = append(s.packs, pack.info)
	s.byID[pack.info.ID] = pack
}

func (s *companionSnapshot) addError(id, path, message string) {
	s.errors = append(s.errors, companionPackError{ID: id, Path: path, Message: message})
}

// resolveAuto resolves dashboard.companion_pack = "auto" deterministically:
//  1. matching installed VRM pack by (harness, model) autoMatch if any matches,
//  2. otherwise the first installed VRM pack (s.packs[0], ascending ID order),
//  3. otherwise empty (only when zero VRM packs are installed).
func (s *companionSnapshot) resolveAuto(harness, model string) companionAutoResolution {
	if s == nil || len(s.packs) == 0 {
		return companionAutoResolution{}
	}
	if harness != "" || model != "" {
		lowerModel := strings.ToLower(model)
		best := 0
		var matched companionAutoResolution
		// Local entries were visited in ascending ID order. Equal scores leave
		// the earlier entry in place.
		for _, pack := range s.packs {
			if pack.Source != "local" {
				continue
			}
			var score int
			for _, tag := range pack.AutoMatch.Harnesses {
				if strings.EqualFold(tag, harness) {
					score++
					break
				}
			}
			for _, tag := range pack.AutoMatch.Models {
				if strings.Contains(lowerModel, strings.ToLower(tag)) {
					score += 2
					break
				}
			}
			if score > best {
				best = score
				matchedBy := "harness"
				if score >= 2 {
					matchedBy = "model"
				}
				matched = companionAutoResolution{PackID: pack.ID, MatchedBy: matchedBy}
			}
		}
		if matched.PackID != "" {
			return matched
		}
	}
	return companionAutoResolution{PackID: s.packs[0].ID, MatchedBy: "fallback"}
}

// resolvePackID resolves a configured or reported pack selector (including
// literal "auto") to an installed pack ID, or "" when none resolves.
func (s *companionSnapshot) resolvePackID(selector, harness, model string) string {
	id := strings.TrimSpace(selector)
	if id == "" {
		return ""
	}
	if id == "auto" {
		return s.resolveAuto(harness, model).PackID
	}
	return id
}

func (s *companionSnapshot) catalog(harness, model string) companionCatalog {
	return companionCatalog{
		Packs:        s.packs,
		Errors:       s.errors,
		ResolvedAuto: s.resolveAuto(harness, model),
	}
}
