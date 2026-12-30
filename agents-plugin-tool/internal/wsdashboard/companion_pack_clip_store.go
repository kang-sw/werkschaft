package wsdashboard

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// --- store write path ---

// editPack applies one authoring write to a loaded, authorable VRM pack.
// File operations are traced through fsop. A legacy save probes the v2
// namespace once to catch a key written to disk after the last scan.
func (s *CompanionPackStore) editPack(opts wsconfig.Options, id, rev string, plan func(*companionPack) (*companionClipChange, error)) (companionClipResult, error) {
	return s.editPackWithOptions(opts, id, rev, true, plan)
}

func (s *CompanionPackStore) editPackWithOptions(opts wsconfig.Options, id, rev string, requireRev bool, plan func(*companionPack) (*companionClipChange, error)) (companionClipResult, error) {
	var result companionClipResult
	if !companionPackID.MatchString(id) || id == "auto" {
		return result, companionClipRefuse(http.StatusNotFound, "pack not found")
	}
	paths, err := companionPaths(opts)
	if err != nil {
		return result, err
	}
	s.installMu.Lock()
	defer s.installMu.Unlock()
	s.snapshot(opts)
	// scanMu is held from the drift read through the swap, so a concurrent
	// reload neither publishes a scan from before the write nor interleaves.
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	snapshot := s.active.Load()
	pack := snapshot.byID[id]
	switch {
	case id == companionDefaultID || pack == nil:
		return result, companionClipRefuse(http.StatusNotFound, "pack not found")
	case pack.info.Source != "local" || pack.info.Schema != companionPackVRMSchema:
		return result, companionClipRefuse(http.StatusConflict, "only local VRM packs carry clips")
	case pack.info.Origin != nil && pack.info.Origin.Kind != "local":
		return result, companionClipRefuse(http.StatusConflict, companionRemoteAuthorMsg)
	}
	if requireRev && rev != pack.info.Rev {
		return result, &companionClipError{status: http.StatusPreconditionFailed, message: "the pack changed since it was loaded; reload it and retry", rev: pack.info.Rev}
	}
	change, err := plan(pack)
	if err != nil {
		return result, err
	}
	result.Warnings = append(result.Warnings, change.warnings...)
	noChange := change.manifest == nil && change.write == "" && len(change.remove) == 0
	if noChange && change.v2 == nil {
		result.Pack = pack.info
		return result, nil
	}

	pack, err = pack.hydrate(false, nil)
	if err != nil {
		return result, companionClipRefuse(http.StatusConflict, "%s", err)
	}

	// Payload hydration precedes rebuild; caps still precede all writes.
	manifest := pack.manifest
	if change.manifest != nil {
		manifest = change.manifest
		if len(manifest) > companionManifestCap {
			return result, companionClipRefuse(http.StatusRequestEntityTooLarge, "pack.json would exceed the %s limit", companionByteSize(companionManifestCap))
		}
	}
	clips := make(map[string][]byte, len(pack.clips)+1)
	for name, data := range pack.clips {
		clips[name] = data
	}
	if change.write != "" {
		clips[change.write] = change.data
	}
	for _, name := range change.remove {
		delete(clips, name)
	}
	if change.v2 != nil && change.v2.convertV1 {
		// The uncatalogued v1 backup stays on disk, outside the live snapshot.
		delete(clips, companionClipFile(change.v2.key, companionClipKindClip))
	}
	size := len(manifest)
	for _, data := range pack.assets {
		size += len(data)
	}
	for _, data := range clips {
		size += len(data)
	}
	others := 0
	for otherID, other := range snapshot.byID {
		if otherID != id && other.info.Source == "local" {
			others += other.size
		}
	}
	if size > companionVrmPackCap {
		return result, companionClipRefuse(http.StatusRequestEntityTooLarge, "the pack would exceed the %s limit", companionByteSize(companionVrmPackCap))
	}
	if others+size > companionCacheCap {
		return result, companionClipRefuse(http.StatusRequestEntityTooLarge, "total local pack cache byte limit exceeded")
	}
	// The next pack is built from memory before any file is touched, so a
	// rebuild failure leaves both the disk and the snapshot unchanged.
	var next *companionPack
	build := func() error {
		var err error
		next, err = rebuildCompanionPack(pack, manifest, clips, companionCacheCap-others, change.v2)
		if err != nil {
			var refused *companionClipError
			if errors.As(err, &refused) {
				return refused
			}
			return companionClipRefuse(http.StatusConflict, "the change would not validate: %s", err)
		}
		return checkCompanionClipV2Rebuild(pack, next, change.v2)
	}
	if change.v2 == nil {
		if err := build(); err != nil {
			return result, err
		}
	}

	s.fsop("open")
	root, err := openCompanionDirAt(nil, paths.packs)
	if err != nil {
		return result, companionClipRefuse(http.StatusConflict, "the companion pack directory must be a plain directory")
	}
	defer root.Close()
	s.fsop("open")
	dir, err := openCompanionDirAt(root, id)
	if err != nil {
		return result, companionClipRefuse(http.StatusConflict, "the pack directory must be a plain directory")
	}
	defer dir.Close()
	s.fsop("read")
	current, perm, err := readCompanionLocalFileMode(openCompanionPackEntry, dir, companionManifestName, companionManifestCap)
	if err != nil || !bytes.Equal(current, pack.manifest) {
		return result, companionClipRefuse(http.StatusConflict, companionDriftMsg)
	}
	// Rewritten files keep pack.json's mode (a 0600 pack stays private).
	perm |= 0o600

	if change.v1Key != "" {
		v2Dir, err := s.openNamedClipsDir(dir, companionClipsV2DirName, false)
		if err != nil {
			return result, err
		}
		if v2Dir != nil {
			defer v2Dir.Close()
			disk := companionClipV2Disk{store: s}
			if err := disk.requireAbsent(v2Dir, change.v1Key+companionClipV2Ext); err != nil {
				return result, err
			}
		}
	}

	var clipsDir *os.File
	var previousV2 companionClipV2DiskFile
	var hadV2 bool
	dirName := companionClipsDirName
	if change.v2 != nil {
		dirName = companionClipsV2DirName
		clipsDir, err = s.openNamedClipsDir(dir, dirName, false)
		if err != nil {
			return result, err
		}
		if clipsDir != nil {
			defer clipsDir.Close()
		}
		disk := companionClipV2Disk{store: s, packDir: dir, v2Dir: clipsDir, current: map[string]companionClipV2DiskFile{}}
		defer func() {
			if disk.v1Dir != nil {
				_ = disk.v1Dir.Close()
			}
		}()
		if err := disk.checkTarget(pack, *change.v2); err != nil {
			return result, err
		}
		if err := build(); err != nil {
			return result, err
		}
		if err := disk.checkDependencies(pack, next, companionClipV2File(change.v2.key)); err != nil {
			return result, err
		}
		previousV2, hadV2 = disk.current[companionClipV2File(change.v2.key)]
		if noChange {
			result.Pack = pack.info
			return result, nil
		}
		if clipsDir == nil && change.write != "" {
			clipsDir, err = s.openNamedClipsDir(dir, dirName, true)
			if err != nil {
				return result, err
			}
			defer clipsDir.Close()
			if err := disk.requireAbsent(clipsDir, change.v2.key+companionClipV2Ext); err != nil {
				return result, err
			}
		}
	} else if change.write != "" || len(change.remove) > 0 {
		clipsDir, err = s.openNamedClipsDir(dir, dirName, change.write != "")
		if err != nil {
			return result, err
		}
		if clipsDir != nil {
			defer clipsDir.Close()
		}
	}
	base := func(name string) string { return strings.TrimPrefix(name, dirName+"/") }
	if change.v2 != nil && change.v2.delete && hadV2 {
		if err := s.removeAt(clipsDir, base(change.remove[0])); err != nil {
			return result, companionClipRefuse(http.StatusInternalServerError, "cannot remove the v2 clip file")
		}
	}
	if change.write != "" {
		clipMode := perm
		if hadV2 {
			clipMode = previousV2.mode
		}
		err = s.writeCompanionFileAt(clipsDir, base(change.write), change.data, clipMode, hadV2, change.noReplace)
		if err != nil {
			if change.noReplace && errors.Is(err, fs.ErrExist) {
				return result, companionClipRefuse(http.StatusConflict, "%s already exists on disk; refusing to clobber concurrent file", base(change.write))
			}
			return result, companionClipRefuse(http.StatusInternalServerError, "cannot write the clip file: %v", err)
		}
	}
	if change.manifest != nil {
		if err := s.writeFileAt(dir, companionManifestName, change.manifest, perm, false); err != nil {
			msg := "cannot write pack.json; the change was rolled back"
			if change.noReplace {
				// A native writer can replace or edit the published destination
				// at any time. Retain it; pathname cleanup cannot be conditional.
				return result, companionClipRefuse(http.StatusInternalServerError, "cannot write pack.json; %s retained on disk to preserve concurrent native writes", change.write)
			}
			if change.v2 != nil {
				var restoreErr error
				switch {
				case hadV2 && (change.write != "" || change.v2.delete):
					restoreErr = s.writeFileAt(clipsDir, change.v2.key+companionClipV2Ext, previousV2.data, previousV2.mode, true)
				case change.write != "":
					restoreErr = s.removeAt(clipsDir, base(change.write))
				}
				if restoreErr != nil {
					if errors.Is(restoreErr, fs.ErrExist) {
						msg = fmt.Sprintf("cannot write pack.json; concurrent edits to %s were preserved", base(change.write))
					} else {
						msg = "cannot write pack.json or restore the previous v2 clip; reload the pack"
					}
				}
			} else if change.write != "" {
				// Put the previous clip back (its bytes are in memory), or
				// remove the new one, so the pack on disk matches the
				// snapshot. A previous copy that never loaded (invalid or
				// over budget) was already replaced and cannot be restored.
				if prev, ok := pack.clips[change.write]; ok {
					_ = s.writeFileAt(clipsDir, base(change.write), prev, perm, false)
				} else {
					_ = s.removeAt(clipsDir, base(change.write))
					msg += "; any previous unloaded " + change.write + " on disk was replaced and is gone"
				}
			}
			return result, companionClipRefuse(http.StatusInternalServerError, "%s", msg)
		}
	}
	for _, name := range change.remove {
		if clipsDir == nil || change.v2 != nil {
			break
		}
		if err := s.removeAt(clipsDir, base(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			result.Warnings = append(result.Warnings, "could not remove "+name+"; the pack no longer references it")
		}
	}

	s.active.Store(snapshot.replace(next))
	result.Pack = next.info
	return result, nil
}

// openNamedClipsDir pins the named clip namespace, creating it on the first
// save. It returns nil, nil for an absent directory when create is false.
func (s *CompanionPackStore) openNamedClipsDir(dir *os.File, name string, create bool) (*os.File, error) {
	s.fsop("open")
	clipsDir, err := openCompanionDirAt(dir, name)
	if errors.Is(err, fs.ErrNotExist) {
		if !create {
			return nil, nil
		}
		s.fsop("mkdir")
		if err := mkdirCompanionAt(dir, name); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, companionClipRefuse(http.StatusInternalServerError, "cannot create the clips directory")
		}
		s.fsop("open")
		clipsDir, err = openCompanionDirAt(dir, name)
	}
	if err != nil {
		return nil, companionClipRefuse(http.StatusConflict, "the pack's %s folder must be a plain directory", name)
	}
	return clipsDir, nil
}

// writeFileAt replaces name in dir with data: exclusive temp create, write,
// fsync, rename relative to the pinned directory, close.
func (s *CompanionPackStore) writeFileAt(dir *os.File, name string, data []byte, perm os.FileMode, exactMode bool) error {
	return s.writeCompanionFileAt(dir, name, data, perm, exactMode, false)
}

func (s *CompanionPackStore) writeCompanionFileAt(dir *os.File, name string, data []byte, perm os.FileMode, exactMode, noReplace bool) error {
	var suffix [6]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	tmpName := "." + name + ".tmp-" + hex.EncodeToString(suffix[:])
	s.fsop("create")
	tmp, err := createCompanionTempAt(dir, tmpName, perm)
	if err != nil {
		return err
	}
	published := false
	tmpClosed := false
	defer func() {
		if !published {
			if !tmpClosed {
				_ = tmp.Close()
			}
			_ = removeCompanionAt(dir, tmpName)
		}
	}()
	if exactMode {
		s.fsop("chmod")
		if err := tmp.Chmod(perm); err != nil {
			return err
		}
	}
	s.fsop("write")
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	s.fsop("fsync")
	if err := tmp.Sync(); err != nil {
		return err
	}
	s.fsop("rename")
	if s.fault != nil {
		if err := s.fault("rename", name); err != nil {
			return err
		}
	}
	if noReplace {
		tmpClosed, err = publishCompanionNoReplaceAt(dir, tmp, tmpName, name, func() error {
			if s.fault != nil {
				return s.fault("linked", name)
			}
			return nil
		})
		if err != nil {
			return err
		}
		published = true
		s.fsop("close")
		if !tmpClosed {
			if err := tmp.Close(); err != nil {
				return err
			}
		}
		return nil
	}
	if err := renameCompanionAt(dir, tmp, tmpName, name); err != nil {
		return err
	}
	published = true
	s.fsop("close")
	if err := tmp.Close(); err != nil {
		return err
	}
	return nil
}

func (s *CompanionPackStore) removeAt(dir *os.File, name string) error {
	s.fsop("remove")
	if s.fault != nil {
		if err := s.fault("remove", name); err != nil {
			return err
		}
	}
	return removeCompanionAt(dir, name)
}

// rebuildCompanionPack builds the updated pack from bytes already in memory:
// the shared flat assets, the new manifest and the new clip set.
func rebuildCompanionPack(old *companionPack, manifest []byte, clips map[string][]byte, budget int, v2 *companionClipV2Mutation) (*companionPack, error) {
	obj, err := parseCompanionObject(manifest)
	if err != nil {
		return nil, err
	}
	m, files, err := validateCompanionVRMManifest(obj, old.info.ID)
	if err != nil {
		return nil, err
	}
	if strings.Join(files, "\x00") != strings.Join(old.files, "\x00") {
		return nil, errors.New("the flat asset list changed")
	}
	next := &companionPack{manifest: manifest, assets: old.assets, files: old.files, size: len(manifest), info: old.info, vrmVersion: old.vrmVersion}
	next.info.Name, next.info.Persona = m.Name, m.Persona
	syncCompanionStateMachine(next, m.StateMachine)
	for _, data := range next.assets {
		next.size += len(data)
	}
	next.info.Rev = companionPackRevision(manifest, old.files, next.assets, nil)
	next.catalog, next.info.ClipWarnings = parseCompanionClipCatalog(obj)
	attachCompanionClips(next, budget, func(base string, limit int) ([]byte, error) {
		data, ok := clips[companionClipsDirName+"/"+base]
		switch {
		case !ok:
			return nil, errors.New("cannot open file (only plain files are allowed)")
		case len(data) > limit:
			return nil, errCompanionFileLimit
		}
		return data, nil
	})
	if len(old.catalog.v2.digests) > 0 {
		next.catalog.v2.digests = make(map[string][sha256.Size]byte, len(old.catalog.v2.digests))
		for name, digest := range old.catalog.v2.digests {
			next.catalog.v2.digests[name] = digest
		}
		if v2 != nil && v2.delete {
			delete(next.catalog.v2.digests, companionClipV2File(v2.key))
		}
	}
	if len(old.catalog.v2.files) > 0 || v2 != nil {
		next.catalog.v2.files = make(map[string]bool, len(old.catalog.v2.files)+1)
		for name := range old.catalog.v2.files {
			next.catalog.v2.files[name] = true
		}
		if v2 != nil {
			if v2.delete {
				delete(next.catalog.v2.files, v2.key+companionClipV2Ext)
			} else {
				next.catalog.v2.files[v2.key+companionClipV2Ext] = true
			}
		}
	}
	if len(next.catalog.v2.declared) > 0 || len(next.catalog.v2.files) > 0 {
		untracked := errCompanionClipUntracked
		failed := attachCompanionV2Clips(next, budget, companionClipV2Std(), func(file string, limit int) ([]byte, error) {
			if data, ok := clips[file]; ok {
				if len(data) > limit {
					return nil, errCompanionFileLimit
				}
				return data, nil
			}
			return nil, untracked
		})
		if v2 != nil && !v2.delete {
			target := companionClipV2File(v2.key)
			if next.catalog.v2.deps[target] == nil && failed[target] == nil {
				return nil, companionClipRefuse(http.StatusBadRequest, "clip entry %s could not be loaded", v2.key)
			}
			if err := failed[target]; err != nil {
				status := http.StatusBadRequest
				if errors.Is(err, untracked) {
					status = http.StatusConflict
				}
				return nil, companionClipRefuse(status, "invalid clip or blend closure for %s: %s", v2.key, err)
			}
		}
	}
	prepareCompanionEffective(next)
	return next, nil
}

// replace returns a copy of the snapshot with one pack swapped; every other
// pack pointer is shared.
func (s *companionSnapshot) replace(pack *companionPack) *companionSnapshot {
	next := &companionSnapshot{
		packs:  append([]companionPackInfo(nil), s.packs...),
		errors: append([]companionPackError(nil), s.errors...),
		byID:   make(map[string]*companionPack, len(s.byID)),
	}
	for i := range next.packs {
		if next.packs[i].ID == pack.info.ID {
			next.packs[i] = pack.info
		}
	}
	for id, p := range s.byID {
		next.byID[id] = p
	}
	if previous := s.byID[pack.info.ID]; previous != nil && previous.fileMeta != nil {
		pack = previous.publishReplacement(pack)
	}
	next.byID[pack.info.ID] = pack
	return next
}
