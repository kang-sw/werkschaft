package wsdashboard

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

type companionUnpackSkip struct {
	Ref    string `json:"ref"`
	Key    string `json:"key"`
	Reason string `json:"reason"`
}
type companionUnpackResult struct {
	Unpacked []string              `json:"unpacked"`
	Skipped  []companionUnpackSkip `json:"skipped"`
	Catalog  []json.RawMessage     `json:"catalog"`
	Pack     companionPackInfo     `json:"pack"`
}

func companionStudioStdOrder(refs []string) {
	groups := map[string]int{"motion": 0, "pose": 1, "hand": 2, "fx": 3}
	sort.SliceStable(refs, func(i, j int) bool {
		gi, _, _ := strings.Cut(strings.TrimPrefix(refs[i], "std:"), "/")
		gj, _, _ := strings.Cut(strings.TrimPrefix(refs[j], "std:"), "/")
		if groups[gi] != groups[gj] {
			return groups[gi] < groups[gj]
		}
		return refs[i] < refs[j]
	})
}

func (d *Daemon) handleCompanionPackUnpack(w http.ResponseWriter, r *http.Request) {
	if !companionStudioWriteGate(w, r) {
		return
	}
	body, ok := companionReadBody(w, r, 32<<10)
	if !ok {
		return
	}
	var req struct {
		Refs      []string `json:"refs"`
		All       bool     `json:"all"`
		Overwrite bool     `json:"overwrite"`
	}
	if json.Unmarshal(body, &req) != nil || (req.All && len(req.Refs) > 0) || (!req.All && len(req.Refs) == 0) || len(req.Refs) > companionStudioFilesMax {
		companionWriteError(w, 400, "provide refs or all:true")
		return
	}
	id := r.PathValue("id")
	pack := d.companionPacks.snapshot(d.companionOptions()).byID[id]
	if err := companionStudioAuthorable(pack); err != nil {
		companionClipFail(w, err)
		return
	}
	if req.All {
		req.Refs = sortedCompanionKeys(companionClipV2Std())
	}
	for _, ref := range req.Refs {
		if !clipV2StdRef.MatchString(ref) || companionClipV2Std()[ref] == nil {
			companionWriteError(w, 400, "unknown std clip ref: "+ref)
			return
		}
	}
	companionStudioStdOrder(req.Refs)
	result := companionUnpackResult{Unpacked: []string{}, Skipped: []companionUnpackSkip{}, Catalog: []json.RawMessage{}}
	seen := map[string]bool{}
	for _, ref := range req.Refs {
		_, key, _ := strings.Cut(strings.TrimPrefix(ref, "std:"), "/")
		skip := func(reason string) { result.Skipped = append(result.Skipped, companionUnpackSkip{ref, key, reason}) }
		data := companionClipV2Std()[ref]
		if _, err := validateCompanionClipV2(data, ""); err != nil {
			skip(err.Error())
			continue
		}
		// Embedded ref names may use hyphens; the validated document owns
		// the portable local key. Keep its source bytes unchanged.
		var document struct{ Key string }
		_ = json.Unmarshal(data, &document)
		key = document.Key
		if seen[key] {
			skip("duplicate key from a higher-precedence ref")
			continue
		}
		seen[key] = true
		pack = d.companionPacks.active.Load().byID[id]
		if pack == nil {
			companionWriteError(w, 409, "pack disappeared during unpack")
			return
		}
		if !req.Overwrite && pack.catalog.v2.owns(key) {
			skip("existing clips-v2 file or catalog entry; overwrite is false")
			continue
		}
		if companionSentinelKey(key) {
			skip("sentinel keys cannot be unpacked into actions")
			continue
		}
		// Observe an explicitly overwritten uncatalogued file before invoking
		// the ordinary pinned transaction. Its exact bytes remain drift-checked.
		if req.Overwrite && pack.catalog.v2.files[key+companionClipV2Ext] {
			if err := d.companionPacks.observeCompanionStudioTarget(d.companionOptions(), id, key); err != nil {
				skip(err.Error())
				continue
			}
			pack = d.companionPacks.active.Load().byID[id]
			if pack == nil {
				companionWriteError(w, 409, "pack disappeared during unpack")
				return
			}
		}
		plan, err := planCompanionClipV2Put(key, companionStudioPutBody(data, companionStudioEntry(key, data)))
		if err == nil {
			original := plan
			plan = func(p *companionPack) (*companionClipChange, error) {
				obj, e := companionManifestObject(p)
				if e != nil {
					return nil, e
				}
				v2, e := companionClipV2Object(obj)
				if e != nil {
					return nil, e
				}
				items, e := companionActionItems(v2)
				if e != nil {
					return nil, e
				}
				if len(companionActionIndices(items, key)) == 0 && len(items) >= companionActionsMax {
					return nil, errors.New("clips_v2.actions is at the 64-entry cap")
				}
				change, err := original(p)
				if err == nil {
					// Unpack copies the embedded file verbatim, beyond its JSON token.
					change.write, change.data = "", nil
					if !bytes.Equal(p.clips[companionClipV2File(key)], data) {
						change.write, change.data = companionClipV2File(key), data
					}
				}
				return change, err
			}
			_, err = d.companionPacks.editPack(d.companionOptions(), id, pack.info.Rev, plan)
		}
		if err != nil {
			skip(err.Error())
			continue
		}
		result.Unpacked = append(result.Unpacked, key)
		d.companionStudioSaved(id, key, "unpack")
	}
	// A concurrent uninstall can land after the last per-ref check.
	pack = d.companionPacks.active.Load().byID[id]
	if pack == nil {
		companionWriteError(w, 409, "pack disappeared during unpack")
		return
	}
	result.Pack = pack.info
	obj, err := companionManifestObject(pack)
	if err == nil {
		v2, e := companionClipV2Object(obj)
		if e == nil {
			result.Catalog, _ = companionActionItems(v2)
		}
	}
	if result.Catalog == nil {
		result.Catalog = []json.RawMessage{}
	}
	writeJSON(w, 200, result)
}

// observeCompanionStudioTarget covers a user-authorized overwrite without
// bypassing editPack's later pinned file/manifest/dependency revision checks.
func (s *CompanionPackStore) observeCompanionStudioTarget(opts wsconfig.Options, id, key string) error {
	s.installMu.Lock()
	defer s.installMu.Unlock()
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	snapshot := s.active.Load()
	old := snapshot.byID[id]
	if err := companionStudioAuthorable(old); err != nil {
		return err
	}
	paths, err := companionPaths(opts)
	if err != nil {
		return err
	}
	s.fsop("open")
	root, err := openCompanionDirAt(nil, paths.packs)
	if err != nil {
		return err
	}
	defer root.Close()
	s.fsop("open")
	dir, err := openCompanionDirAt(root, id)
	if err != nil {
		return err
	}
	defer dir.Close()
	v2, err := s.openNamedClipsDir(dir, companionClipsV2DirName, false)
	if err != nil {
		return err
	}
	if v2 == nil {
		return fs.ErrNotExist
	}
	defer v2.Close()
	s.fsop("read")
	data, err := readCompanionLocalFile(openCompanionPackEntry, v2, key+companionClipV2Ext, companionClipFileCap)
	if err != nil {
		return err
	}
	base, cat := *old, *old.catalog
	base.catalog = &cat
	cat.v2.digests = map[string][sha256.Size]byte{}
	for name, digest := range old.catalog.v2.digests {
		cat.v2.digests[name] = digest
	}
	cat.v2.digests[companionClipV2File(key)] = sha256.Sum256(data)
	clips := map[string][]byte{}
	for name, raw := range old.clips {
		clips[name] = raw
	}
	clips[companionClipV2File(key)] = data
	next, err := rebuildCompanionPack(&base, old.manifest, clips, companionCacheCap, nil)
	if err != nil {
		return err
	}
	s.active.Store(snapshot.replace(next))
	s.fsop("publish") // trace-only seam, not a file operation: lets tests act between publish and the caller's reload
	return nil
}
