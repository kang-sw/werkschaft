package wsdashboard

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

type companionForkResult struct {
	Pack companionPackInfo `json:"pack"`
	ID   string            `json:"id"`
	Dir  string            `json:"dir"`
}

func (d *Daemon) handleCompanionPackFork(w http.ResponseWriter, r *http.Request) {
	if !companionStudioWriteGate(w, r) {
		return
	}
	result, err := d.companionPacks.forkCompanionPack(d.companionOptions(), r.PathValue("id"))
	if err != nil {
		companionClipFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *CompanionPackStore) forkCompanionPack(opts wsconfig.Options, id string) (companionForkResult, error) {
	var result companionForkResult
	if !companionPackID.MatchString(id) {
		return result, companionClipRefuse(404, "pack not found")
	}
	paths, err := companionPaths(opts)
	if err != nil {
		return result, err
	}
	s.installMu.Lock()
	defer s.installMu.Unlock()
	snapshot := s.snapshot(opts)
	old := snapshot.byID[id]
	if old == nil || old.info.Schema != companionPackVRMSchema {
		return result, companionClipRefuse(404, "VRM pack not found")
	}
	if err := s.checkPacksRoot(paths); err != nil {
		return result, err
	}
	if err := s.recoverStaging(opts, paths); err != nil {
		return result, err
	}
	dirs, err := s.localDirs(paths)
	if err != nil {
		return result, err
	}
	if dirs.visited >= companionMaxPacks {
		return result, companionClipRefuse(409, "local pack directory limit exceeded")
	}
	var random [8]byte
	if _, err = rand.Read(random[:]); err != nil {
		return result, err
	}
	prefix := id
	if len(prefix) > 40 {
		prefix = prefix[:40]
	}
	newID := prefix + "-local-" + hex.EncodeToString(random[:])
	if _, exists := dirs.folded[strings.ToLower(newID)]; exists {
		return result, companionClipRefuse(409, "fork ID already exists; retry")
	}
	obj, err := companionManifestObject(old)
	if err != nil {
		return result, err
	}
	rawID, _ := json.Marshal(newID)
	obj.set("id", rawID)
	if old.info.StateMachine != nil && !old.info.StateMachine.Inherited {
		// An older binary that ignores stateMachine still sees an authored
		// fork through "props"; writeStaged copies the script with the assets.
		companionEnsureReservedProps(obj)
	}
	old, err = old.hydrate(false, func(name string) bool { return strings.Contains(name, "/") })
	if err != nil {
		return result, companionClipRefuse(http.StatusConflict, "%s", err)
	}
	fork := *old
	fork.info = old.info
	fork.info.ID = newID
	fork.manifest = companionEncodeManifest(obj)
	// Copy recognized plain clip files, including uncatalogued drafts, through
	// pinned source directories. Assets come from the validated snapshot.
	clips, err := s.readCompanionForkClips(paths.packs, id, old.manifest)
	if err != nil {
		return result, err
	}
	size := len(fork.manifest)
	for _, data := range fork.assets {
		size += len(data)
	}
	for _, data := range clips {
		size += len(data)
	}
	if size > companionVrmPackCap {
		return result, companionClipRefuse(413, "fork exceeds the pack byte cap")
	}
	total := size
	for _, pack := range snapshot.byID {
		total += pack.size
	}
	if total > companionCacheCap {
		return result, companionClipRefuse(413, "fork exceeds the local cache byte cap")
	}
	run, err := s.prepareStaging(paths)
	if err != nil {
		return result, err
	}
	defer s.removeTree(run)
	stage := filepath.Join(run, newID)
	// Forking copies all recognized pinned disk clips below, including drafts
	// and backups. Leave that copy authoritative instead of staging the loaded
	// subset twice now that archive staging also writes pack.clips.
	fork.clips = nil
	origin := companionSidecar{Source: "local", Kind: "local", Version: "1", InstalledAt: time.Now().UTC().Format(time.RFC3339)}
	if err = s.writeStaged(stage, &fork, origin); err != nil {
		return result, err
	}
	for _, space := range []string{companionClipsDirName, companionClipsV2DirName} {
		created := false
		for _, name := range sortedCompanionKeys(clips) {
			if !strings.HasPrefix(name, space+"/") {
				continue
			}
			if !created {
				s.fsop("mkdir")
				if err = os.Mkdir(filepath.Join(stage, space), 0700); err != nil {
					return result, err
				}
				created = true
			}
			if err = s.writeNew(filepath.Join(stage, filepath.FromSlash(name)), clips[name]); err != nil {
				return result, err
			}
		}
	}
	snapshot = s.swapAndLoad(opts, func() { err = s.swapIn(paths, run, newID) })
	if err != nil {
		return result, err
	}
	pack := snapshot.byID[newID]
	if pack == nil {
		return result, companionClipRefuse(500, "fork could not be loaded")
	}
	result = companionForkResult{Pack: pack.info, ID: newID, Dir: filepath.Join(paths.packs, newID)}
	return result, nil
}

func (s *CompanionPackStore) readCompanionForkClips(packs, id string, manifest []byte) (map[string][]byte, error) {
	s.fsop("open")
	root, err := openCompanionDirAt(nil, packs)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	s.fsop("open")
	dir, err := openCompanionDirAt(root, id)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	s.fsop("read")
	raw, err := readCompanionLocalFile(openCompanionPackEntry, dir, companionManifestName, companionManifestCap)
	if err != nil || !bytes.Equal(raw, manifest) {
		return nil, companionClipRefuse(409, companionDriftMsg)
	}
	files := map[string][]byte{}
	total := 0
	for _, space := range []string{companionClipsDirName, companionClipsV2DirName} {
		clips, err := s.openNamedClipsDir(dir, space, false)
		if err != nil {
			return nil, err
		}
		if clips == nil {
			continue
		}
		err = func() error {
			defer clips.Close()
			s.fsop("readdir")
			entries, err := clips.ReadDir(companionStudioFilesMax + 1)
			if err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			if len(entries) > companionStudioFilesMax {
				return errors.New("fork clip directory exceeds the 256-file cap")
			}
			for _, entry := range entries {
				name := entry.Name()
				limit := companionClipFileCap
				if space == companionClipsV2DirName {
					key, ok := strings.CutSuffix(name, companionClipV2Ext)
					if !ok || !validCompanionClipKey(key) {
						return errors.New("fork contains an unsupported v2 clip filename")
					}
				} else {
					if !companionClipFileName.MatchString(name) {
						return errors.New("fork contains an unsupported v1 clip filename")
					}
					if strings.HasSuffix(name, companionClipVRMAExt) {
						limit = companionVrmaAssetCap
					}
				}
				s.fsop("read")
				data, err := readCompanionLocalFile(openCompanionPackEntry, clips, name, limit)
				if err != nil {
					return err
				}
				total += len(data)
				if total > companionVrmPackCap {
					return errors.New("fork clips exceed the pack byte cap")
				}
				files[space+"/"+name] = data
			}
			return nil
		}()
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}
