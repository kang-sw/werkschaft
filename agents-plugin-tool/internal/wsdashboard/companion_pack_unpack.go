package wsdashboard

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/regexcache"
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
	Warnings []string              `json:"warnings,omitempty"`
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
		Sentinel  string   `json:"sentinel"`
	}
	if json.Unmarshal(body, &req) != nil || (req.All && len(req.Refs) > 0) || (!req.All && len(req.Refs) == 0) || len(req.Refs) > companionStudioFilesMax {
		companionWriteError(w, 400, "provide refs or all:true")
		return
	}
	if req.Sentinel != "" && (req.All || len(req.Refs) != 1 || !companionSentinelSeedValid(req.Sentinel, req.Refs[0])) {
		companionWriteError(w, 400, companionSentinelSeedError)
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
		key, reason, gone, warnings := d.companionStudioUnpackRefAs(id, ref, req.Sentinel, req.Overwrite, seen, req.Sentinel != "")
		if gone {
			companionWriteError(w, 409, "pack disappeared during unpack")
			return
		}
		if reason != "" {
			result.Skipped = append(result.Skipped, companionUnpackSkip{ref, key, reason})
			continue
		}
		result.Unpacked = append(result.Unpacked, key)
		result.Warnings = append(result.Warnings, warnings...)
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

// companionUnpackExistsReason is the refusal for an owned key without overwrite.
const companionUnpackExistsReason = "existing clips-v2 file or catalog entry; overwrite is false"

const companionSentinelSeedError = "sentinel requires its single std seed ref"

// companionStudioUnpackRef copies one validated embedded ref into the pack. A
// non-empty targetKey renames the local key; reason reports a refused ref and
// gone a pack that disappeared mid-transaction.
func (d *Daemon) companionStudioUnpackRef(id, ref, targetKey string, overwrite bool, seen map[string]bool) (key, reason string, gone bool) {
	key, reason, gone, _ = d.companionStudioUnpackRefAs(id, ref, targetKey, overwrite, seen, false)
	return
}

// Every sentinel can seed its matching bundled motion.
func companionSentinelSeedValid(sentinel, ref string) bool {
	return companionSentinelKey(sentinel) && ref == "std:motion/"+sentinel
}

// companionStudioUnpackRefAs is companionStudioUnpackRef; sentinel seeds the
// override clips-v2/<sentinel>.clip2.json (targetKey) and binds
// clips_v2.sentinels[<sentinel>] instead of an action.
func (d *Daemon) companionStudioUnpackRefAs(id, ref, targetKey string, overwrite bool, seen map[string]bool, sentinel bool) (key, reason string, gone bool, warnings []string) {
	if sentinel && !companionSentinelSeedValid(targetKey, ref) {
		return targetKey, companionSentinelSeedError, false, warnings
	}
	_, key, _ = strings.Cut(strings.TrimPrefix(ref, "std:"), "/")
	data := companionClipV2Std()[ref]
	if data == nil {
		return key, "unknown std clip ref", false, warnings
	}
	checked, err := validateCompanionClipV2(data, "")
	warnings = checked.Warnings
	if err != nil {
		return key, err.Error(), false, warnings
	}
	// Embedded ref names may use hyphens; the validated document owns
	// the portable local key. Keep its source bytes unchanged.
	var document struct{ Key string }
	_ = json.Unmarshal(data, &document)
	key = document.Key
	if targetKey != "" && targetKey != key {
		if !validCompanionClipKey(targetKey) {
			return targetKey, "invalid target_key", false, warnings
		}
		renamed, err := companionStudioRekey(data, key, targetKey)
		if err != nil {
			return targetKey, err.Error(), false, warnings
		}
		data, key = renamed, targetKey
	}
	if seen[key] {
		return key, "duplicate key from a higher-precedence ref", false, warnings
	}
	seen[key] = true
	pack := d.companionPacks.active.Load().byID[id]
	if pack == nil {
		return key, "", true, warnings
	}
	if !overwrite && pack.catalog.v2.owns(key) {
		return key, companionUnpackExistsReason, false, warnings
	}
	if sentinel {
		// overwrite must never clobber a same-named v2 action's file.
		for _, action := range pack.catalog.v2.actions {
			if action.Key == key {
				return key, "a v2 action already uses this key", false, warnings
			}
		}
	}
	obj, err := companionManifestObject(pack)
	if err != nil {
		return key, err.Error(), false, warnings
	}
	v2, err := companionClipV2Object(obj)
	if err != nil {
		return key, err.Error(), false, warnings
	}
	isSentinel, err := companionEntrySentinel(v2, key)
	if err != nil {
		return key, err.Error(), false, warnings
	}
	if isSentinel != sentinel {
		return key, "sentinel keys cannot be unpacked into actions", false, warnings
	}
	// Observe an explicitly overwritten uncatalogued file before invoking
	// the ordinary pinned transaction. Its exact bytes remain drift-checked.
	if overwrite && pack.catalog.v2.files[key+companionClipV2Ext] {
		if err := d.companionPacks.observeCompanionStudioTarget(d.companionOptions(), id, key); err != nil {
			return key, err.Error(), false, warnings
		}
		pack = d.companionPacks.active.Load().byID[id]
		if pack == nil {
			return key, "", true, warnings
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
			if !sentinel && len(companionActionIndices(items, key)) == 0 && len(items) >= companionActionsMax {
				return nil, errors.New("clips_v2.actions is at the 64-entry cap")
			}
			change, err := original(p)
			if err == nil {
				// Unpack copies the embedded file verbatim, beyond its JSON token.
				change.write, change.data = "", nil
				if !p.fileEquals(companionClipV2File(key), data) {
					change.write, change.data = companionClipV2File(key), data
				}
			}
			return change, err
		}
		_, err = d.companionPacks.editPack(d.companionOptions(), id, pack.info.Rev, plan)
	}
	if err != nil {
		return key, err.Error(), false, warnings
	}
	d.companionStudioSaved(id, key, "unpack")
	return key, "", false, warnings
}

// companionStudioRekey renames a clip's top-level key while keeping the
// remaining authored bytes; the result is revalidated under the new key.
func companionStudioRekey(data []byte, from, to string) ([]byte, error) {
	pattern, err := regexcache.Compile(`"key"\s*:\s*"` + regexp.QuoteMeta(from) + `"`)
	if err != nil {
		return nil, err
	}
	loc := pattern.FindIndex(data)
	if loc == nil {
		return nil, errors.New("embedded clip has no renamable key")
	}
	out := append(append(append([]byte(nil), data[:loc[0]]...), []byte(`"key": "`+to+`"`)...), data[loc[1]:]...)
	if _, err := validateCompanionClipV2(out, to); err != nil {
		return nil, err
	}
	return out, nil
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
	material, err := old.hydrate(false, func(name string) bool { return name == companionClipV2File(key) })
	if err != nil {
		return err
	}
	base, cat := *material, *old.catalog
	base.catalog = &cat
	cat.v2.digests = map[string][sha256.Size]byte{}
	for name, digest := range old.catalog.v2.digests {
		cat.v2.digests[name] = digest
	}
	cat.v2.digests[companionClipV2File(key)] = sha256.Sum256(data)
	clips := map[string][]byte{}
	for name, raw := range material.clips {
		clips[name] = raw
	}
	clips[companionClipV2File(key)] = data
	next, err := rebuildCompanionPack(&base, old.manifest, clips, companionCacheCap, nil)
	if err != nil {
		return err
	}
	s.active.Store(snapshot.replace(next))
	if s.afterPublish != nil {
		s.afterPublish()
	}
	return nil
}
