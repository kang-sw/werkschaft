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
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// preparePlanEntry applies the guards and the full pack validation to one
// entry. It never writes.
func (s *CompanionPackStore) preparePlanEntry(plan companionInstallPlan, entry companionMarketplaceEntry,
	paths companionInstallPaths, dirs companionLocalDirs, sizes map[string]int) (*companionPack, *companionPackError) {
	fail := func(err error) (*companionPack, *companionPackError) {
		e := companionAsPackError(err, entry.ID)
		return nil, &e
	}
	if spelled, clash := dirs.folded[strings.ToLower(entry.ID)]; clash && spelled != entry.ID {
		return fail(errors.New("a pack directory whose name differs only by case already uses this pack ID; remove it yourself to install this one"))
	}
	if plain, exists := dirs.plain[entry.ID]; exists {
		if !plain {
			return fail(errors.New("a file or link that is not a pack directory already uses this pack ID"))
		}
		if !s.hasSidecar(paths, entry.ID) {
			return fail(errors.New("a hand-made pack already uses this pack ID; remove it yourself to install this one"))
		}
	} else if dirs.visited >= companionMaxPacks {
		return fail(fmt.Errorf("the local pack limit of %d is reached", companionMaxPacks))
	}
	budget := companionCacheCap
	for id, size := range sizes {
		if id != entry.ID {
			budget -= size
		}
	}
	if budget <= 0 {
		return fail(errors.New("total local pack cache byte limit exceeded"))
	}
	archive, prefix := plan.archive, plan.market.prefix+entry.Path+"/"
	if entry.URL != "" {
		if plan.external == nil {
			return fail(errors.New("external pack URLs need a network source"))
		}
		var err error
		if archive, err = plan.external(entry, plan.archive.inflate); err != nil {
			return fail(err)
		}
		var ok bool
		if prefix, ok = archive.root(companionManifestName); !ok {
			return fail(errors.New("the pack zip must hold pack.json at its root or in its single top-level directory"))
		}
	} else if _, ok := plan.archive.files[prefix+companionManifestName]; !ok {
		return fail(errors.New("path does not hold pack.json"))
	}
	policy := marketplacePolicyForKind(marketplaceInstallKindCompanion)
	if !policy.allowFlatAssetsOnly || policy.allowCodeTree {
		return fail(errors.New("companion pack installs require flat-assets-only policy"))
	}
	files, err := archive.pack(entry.ID, prefix)
	if err != nil {
		return fail(err)
	}
	pack, err := archive.prepare(entry.ID, files, budget)
	if err != nil {
		return fail(err)
	}
	return pack, nil
}

func companionAsPackError(err error, id string) companionPackError {
	var fail companionPackError
	if errors.As(err, &fail) {
		if fail.ID == "" {
			fail.ID = id
		}
		return fail
	}
	return companionPackError{ID: id, Message: err.Error()}
}

func companionSameSource(origin companionSidecar, plan companionInstallOrigin) bool {
	if origin.Kind != plan.Kind {
		return false
	}
	return plan.Kind == "local" || origin.Source == plan.Source
}

func companionHasError(snapshot *companionSnapshot, id string) bool {
	for _, e := range snapshot.errors {
		if e.ID == id {
			return true
		}
	}
	return false
}

// writeStaged writes the pack into its staging directory. Files are named
// only from the validated manifest, never from zip paths: pack.json keeps
// its original bytes because the store serves raw bytes.
func (s *CompanionPackStore) writeStaged(dir string, pack *companionPack, origin companionSidecar) error {
	s.fsop("mkdir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		return errors.New("cannot create the staging directory")
	}
	sidecar, err := json.MarshalIndent(origin, "", "  ")
	if err != nil {
		return err
	}
	files := map[string][]byte{companionManifestName: pack.manifest, companionSidecarName: append(sidecar, '\n')}
	for name, data := range pack.assets {
		files[name] = data
	}
	created := map[string]bool{}
	for name, data := range pack.clips {
		if !validCompanionArchiveClip(name) {
			return errors.New("invalid staged clip path")
		}
		files[name] = data
	}
	for _, name := range sortedCompanionKeys(files) {
		if strings.Contains(name, "/") {
			subdir, _, _ := strings.Cut(name, "/")
			if !created[subdir] {
				s.fsop("mkdir")
				if err := os.Mkdir(filepath.Join(dir, subdir), 0o755); err != nil {
					return errors.New("cannot create the staged clip directory")
				}
				created[subdir] = true
			}
		}
		if err := s.writeNew(filepath.Join(dir, filepath.FromSlash(name)), files[name]); err != nil {
			return errors.New("cannot write the staged pack")
		}
	}
	return nil
}

func (s *CompanionPackStore) writeNew(name string, data []byte) error {
	s.fsop("create")
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	s.fsop("write")
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

// swapIn moves a staged pack into place. An existing directory is first
// renamed into the staging run, and restored when the second rename fails; if
// that restore fails too, the copy stays in the run and a
// companionStrandedError tells the caller not to delete the run. The caller
// holds scanMu through swapAndLoad.
func (s *CompanionPackStore) swapIn(paths companionInstallPaths, run, id string) error {
	// A pack ID never starts with a dot, so the moved-aside name cannot meet
	// another staged pack. recoverStaging restores only this "." name.
	target := filepath.Join(paths.packs, id)
	old := filepath.Join(run, companionSwapAside+id)
	s.fsop("lstat")
	_, err := os.Lstat(target)
	replacing := err == nil
	if replacing {
		authored, err := s.diskHasCompanionAuthored(target)
		if err != nil {
			return errors.New("cannot verify authored clips before replacing the installed pack")
		}
		if authored {
			return errors.New("this pack has Studio-authored clips; uninstall it first")
		}
		if err := s.renameFile(target, old); err != nil {
			return errors.New("cannot move the installed pack aside")
		}
	}
	if err := s.renameFile(filepath.Join(run, id), target); err != nil {
		if replacing && s.renameFile(old, target) != nil {
			return &companionStrandedError{"cannot move the staged pack into place, and the previous pack could not be restored; it is kept aside and the next install or uninstall restores it"}
		}
		return errors.New("cannot move the staged pack into place")
	}
	return nil
}

// uninstall removes an installed pack. Only a directory carrying an install
// sidecar is removed; a hand-made pack belongs to the user.
func (s *CompanionPackStore) uninstall(opts wsconfig.Options, id string) (*companionSnapshot, error) {
	if !companionPackID.MatchString(id) || id == companionDefaultID || id == "auto" {
		return nil, companionRefuse(http.StatusNotFound, "pack not found")
	}
	s.installMu.Lock()
	defer s.installMu.Unlock()
	paths, err := companionPaths(opts)
	if err != nil {
		return nil, err
	}
	if err := s.checkPacksRoot(paths); err != nil {
		return nil, err
	}
	if err := s.recoverStaging(opts, paths); err != nil {
		return nil, err
	}
	target := filepath.Join(paths.packs, id)
	s.fsop("lstat")
	info, err := os.Lstat(target)
	if err != nil || info.Mode().Type() != fs.ModeDir {
		return nil, companionRefuse(http.StatusNotFound, "pack not found")
	}
	if !s.hasSidecar(paths, id) {
		return nil, companionRefuse(http.StatusConflict, "only installed packs can be uninstalled; remove a hand-made pack yourself")
	}
	run, err := s.prepareStaging(paths)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = s.removeTree(run)
	}()
	var moved error
	snapshot := s.swapAndLoad(opts, func() {
		moved = s.renameFile(target, filepath.Join(run, companionUninstallAside+id))
	})
	if moved != nil {
		return snapshot, companionRefuse(http.StatusInternalServerError, "cannot remove the pack directory")
	}
	return snapshot, nil
}

const (
	companionVRMUploadFallback = "upload.vrm"
	companionVRMModelName      = "model.vrm"
	companionVRMDefaultDisplay = "VRM Avatar"
	companionVRMDefaultSlug    = "vrm-avatar"
)

func companionStripVRMExt(name string) string {
	if len(name) >= 4 && strings.EqualFold(name[len(name)-4:], ".vrm") {
		return name[:len(name)-4]
	}
	return name
}

func companionUploadVRMName(raw string) string {
	if i := strings.LastIndexAny(raw, `/\`); i >= 0 {
		raw = raw[i+1:]
	}
	raw = strings.TrimSpace(raw)
	if raw == "" || !utf8.ValidString(raw) {
		return companionVRMUploadFallback
	}
	for _, r := range raw {
		if unicode.IsControl(r) {
			return companionVRMUploadFallback
		}
	}
	if utf8.RuneCountInString(raw) > companionUploadNameMax {
		raw = string([]rune(raw)[:companionUploadNameMax])
	}
	return raw
}

func companionVRMDisplayName(displayName, filename string) (string, error) {
	if displayName != "" {
		trimmed := strings.TrimSpace(displayName)
		if err := companionText("name", trimmed, 64, true); err != nil {
			return "", err
		}
		return trimmed, nil
	}
	base := companionStripVRMExt(companionUploadVRMName(filename))
	var b strings.Builder
	for _, r := range base {
		if !unicode.IsControl(r) {
			b.WriteRune(r)
		}
	}
	cleaned := strings.TrimSpace(b.String())
	if utf8.RuneCountInString(cleaned) > 64 {
		cleaned = strings.TrimSpace(string([]rune(cleaned)[:64]))
	}
	if cleaned == "" {
		return companionVRMDefaultDisplay, nil
	}
	return cleaned, nil
}

func companionVRMSlug(raw string) string {
	raw = companionStripVRMExt(strings.TrimSpace(raw))
	var b strings.Builder
	prevDash := false
	for _, r := range raw {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			prevDash = false
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r + ('a' - 'A'))
			prevDash = false
		case r == '_':
			b.WriteByte('_')
			prevDash = false
		default:
			if !prevDash && b.Len() > 0 {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	slug := strings.Trim(b.String(), "-_")
	if len(slug) > 64 {
		slug = strings.TrimRight(slug[:64], "-_")
	}
	if slug == "" || !companionPackID.MatchString(slug) {
		slug = companionVRMDefaultSlug
	}
	if slug == companionDefaultID || slug == "auto" || companionReservedName(slug) {
		slug = "vrm-" + slug
		if len(slug) > 64 {
			slug = strings.TrimRight(slug[:64], "-_")
		}
	}
	return slug
}

// importVRM validates a single uploaded .vrm file, synthesizes a minimal
// ws-companion-vrm/v1 pack with an install sidecar, stages and atomically
// installs it, and reloads the in-memory snapshot.
func (s *CompanionPackStore) importVRM(opts wsconfig.Options, data []byte, explicitID, displayName, filename string) (companionPackInfo, error) {
	if len(data) == 0 {
		return companionPackInfo{}, companionRefuse(http.StatusBadRequest, "the uploaded VRM file is empty")
	}
	if len(data) > companionVrmAssetCap {
		return companionPackInfo{}, companionRefuse(http.StatusRequestEntityTooLarge, "the uploaded VRM file exceeds the %s limit", companionByteSize(companionVrmAssetCap))
	}
	if _, err := inspectCompanionVRM(data); err != nil {
		return companionPackInfo{}, companionRefuse(http.StatusBadRequest, "invalid VRM file: %s", err.Error())
	}
	explicitID = strings.TrimSpace(explicitID)
	if explicitID != "" {
		switch {
		case !companionPackID.MatchString(explicitID):
			return companionPackInfo{}, companionRefuse(http.StatusBadRequest, "id must be 1-64 lowercase letters, digits, - or _")
		case explicitID == companionDefaultID || explicitID == "auto":
			return companionPackInfo{}, companionRefuse(http.StatusBadRequest, "pack ID is reserved")
		case companionReservedName(explicitID):
			return companionPackInfo{}, companionRefuse(http.StatusBadRequest, "pack ID is a reserved device name")
		}
	}
	name, err := companionVRMDisplayName(displayName, filename)
	if err != nil {
		return companionPackInfo{}, companionRefuse(http.StatusBadRequest, "%s", err.Error())
	}

	s.installMu.Lock()
	defer s.installMu.Unlock()

	paths, err := companionPaths(opts)
	if err != nil {
		return companionPackInfo{}, err
	}
	if err := s.checkPacksRoot(paths); err != nil {
		return companionPackInfo{}, err
	}
	if err := s.recoverStaging(opts, paths); err != nil {
		return companionPackInfo{}, err
	}
	snapshot := s.snapshot(opts)
	dirs, err := s.localDirs(paths)
	if err != nil {
		return companionPackInfo{}, err
	}

	occupied := func(candidate string) bool {
		if candidate == companionDefaultID || candidate == "auto" || companionReservedName(candidate) {
			return true
		}
		if _, exists := snapshot.byID[candidate]; exists {
			return true
		}
		if _, exists := dirs.plain[candidate]; exists {
			return true
		}
		if _, clash := dirs.folded[strings.ToLower(candidate)]; clash {
			return true
		}
		return companionHasError(snapshot, candidate)
	}

	var id string
	if explicitID != "" {
		if occupied(explicitID) {
			return companionPackInfo{}, companionRefuse(http.StatusConflict, "pack ID %q is already installed; uninstall it first to replace it", explicitID)
		}
		id = explicitID
	} else {
		slugSource := displayName
		if strings.TrimSpace(slugSource) == "" {
			slugSource = companionUploadVRMName(filename)
		}
		base := companionVRMSlug(slugSource)
		if !occupied(base) {
			id = base
		} else {
			for n := 2; n <= 1000; n++ {
				suffix := "-" + strconv.Itoa(n)
				prefix := base
				if len(prefix)+len(suffix) > 64 {
					prefix = strings.TrimRight(prefix[:64-len(suffix)], "-_")
					if prefix == "" {
						prefix = "vrm"
					}
				}
				candidate := prefix + suffix
				if !occupied(candidate) {
					id = candidate
					break
				}
			}
			if id == "" {
				return companionPackInfo{}, companionRefuse(http.StatusConflict, "could not allocate a free pack ID")
			}
		}
	}

	if dirs.visited >= companionMaxPacks {
		return companionPackInfo{}, companionRefuse(http.StatusConflict, "the local pack limit of %d is reached", companionMaxPacks)
	}
	budget := companionCacheCap
	for _, pack := range snapshot.byID {
		if pack.info.Source == "local" {
			budget -= pack.size
		}
	}
	if budget <= 0 {
		return companionPackInfo{}, companionRefuse(http.StatusConflict, "total local pack cache byte limit exceeded")
	}

	manifestObj := struct {
		Schema string `json:"schema"`
		ID     string `json:"id"`
		Name   string `json:"name"`
		Model  string `json:"model"`
	}{
		Schema: companionPackVRMSchema,
		ID:     id,
		Name:   name,
		Model:  companionVRMModelName,
	}
	manifestBytes, err := json.MarshalIndent(manifestObj, "", "  ")
	if err != nil {
		return companionPackInfo{}, companionRefuse(http.StatusInternalServerError, "cannot build the VRM pack manifest")
	}
	manifestBytes = append(manifestBytes, '\n')

	pack, _, err := loadCompanionPack(id, "local", budget, func(file string, limit int) ([]byte, error) {
		switch file {
		case companionManifestName:
			if len(manifestBytes) > limit {
				return nil, errCompanionFileLimit
			}
			return manifestBytes, nil
		case companionVRMModelName:
			if len(data) > limit {
				return nil, errCompanionFileLimit
			}
			return data, nil
		default:
			return nil, errors.New("file is missing")
		}
	})
	if err != nil {
		if strings.Contains(err.Error(), "total local pack cache byte limit") {
			return companionPackInfo{}, companionRefuse(http.StatusConflict, "%s", err.Error())
		}
		return companionPackInfo{}, companionRefuse(http.StatusBadRequest, "%s", err.Error())
	}

	sum := sha256.Sum256(data)
	sourceName := companionUploadVRMName(filename)
	if filename == "" && displayName != "" {
		sourceName = companionUploadVRMName(displayName)
	}
	sidecar := companionSidecar{
		Source:        sourceName,
		Kind:          "local",
		ArchiveSHA256: hex.EncodeToString(sum[:]),
		PackSHA256:    pack.info.Rev,
		Version:       "1.0.0",
		InstalledAt:   time.Now().UTC().Format(time.RFC3339),
		Official:      false,
	}

	run, err := s.prepareStaging(paths)
	if err != nil {
		return companionPackInfo{}, err
	}
	stranded := false
	defer func() {
		if stranded {
			return
		}
		_ = s.removeTree(run)
	}()
	if err := s.writeStaged(filepath.Join(run, id), pack, sidecar); err != nil {
		return companionPackInfo{}, companionRefuse(http.StatusInternalServerError, "%s", err.Error())
	}
	s.fsop("mkdir")
	if err := os.MkdirAll(paths.packs, 0o755); err != nil {
		return companionPackInfo{}, companionRefuse(http.StatusInternalServerError, "cannot create the companion pack directory")
	}
	var swapErr error
	snapshot = s.swapAndLoad(opts, func() {
		swapErr = s.swapIn(paths, run, id)
		var lost *companionStrandedError
		stranded = errors.As(swapErr, &lost)
	})
	if swapErr != nil {
		return companionPackInfo{}, companionRefuse(http.StatusInternalServerError, "%s", swapErr.Error())
	}
	loaded := snapshot.byID[id]
	if loaded == nil || loaded.info.Rev != pack.info.Rev {
		return companionPackInfo{}, companionRefuse(http.StatusInternalServerError, "the installed VRM pack did not load")
	}
	return loaded.info, nil
}
