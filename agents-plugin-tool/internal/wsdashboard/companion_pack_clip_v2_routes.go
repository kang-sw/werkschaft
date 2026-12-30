package wsdashboard

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"strings"
)

type companionClipV2Mutation struct {
	key       string
	delete    bool
	convertV1 bool
}

func (d *Daemon) handleCompanionClipV2(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		file := r.PathValue("name")
		key, ok := strings.CutSuffix(file, companionClipV2Ext)
		if !ok || !validCompanionClipKey(key) {
			w.Header().Set("Cache-Control", "private, no-store")
			http.NotFound(w, r)
			return
		}
		d.serveCompanionPackData(w, r, "application/json", true, func(pack *companionPack) (companionPackResource, bool) {
			return companionEffectiveClipResource(pack, key)
		})
		return
	case http.MethodPut, http.MethodDelete:
	default:
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Allow", "GET, HEAD, PUT, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	rev, ok := companionAuthorGate(w, r)
	if !ok {
		return
	}
	key := r.PathValue("name")
	if !validCompanionClipKey(key) {
		companionWriteError(w, http.StatusBadRequest, "invalid clip key")
		return
	}
	plan := planCompanionClipV2Delete(key)
	if r.Method == http.MethodPut {
		body, ok := companionReadBody(w, r, companionClipFileCap+companionClipBodyOverhead)
		if !ok {
			return
		}
		var err error
		plan, err = planCompanionClipV2Put(key, body)
		if err != nil {
			companionClipFail(w, err)
			return
		}
	}
	result, err := d.companionPacks.editPack(d.companionOptions(), r.PathValue("id"), rev, plan)
	if err != nil {
		companionClipFail(w, err)
		return
	}
	if r.Method == http.MethodPut {
		d.companionStudioSaved(r.PathValue("id"), key, "put")
	} else {
		d.clearCompanionStudioValidation(r.PathValue("id"), companionClipV2File(key))
	}
	writeJSON(w, http.StatusOK, result)
}

func companionClipV2Object(obj *companionOrderedObject) (*companionOrderedObject, error) {
	raw, ok := obj.values[companionClipV2Field]
	if !ok {
		return &companionOrderedObject{values: map[string]json.RawMessage{}}, nil
	}
	v2, err := parseCompanionOrderedObject(raw)
	if err != nil {
		return nil, companionClipRefuse(http.StatusConflict, "pack.json clips_v2 cannot be rewritten safely (%s); fix it by hand", err)
	}
	return v2, nil
}

func companionClipV1Declared(obj *companionOrderedObject, key string) bool {
	sentinels, _ := companionSentinelObject(obj)
	if sentinels != nil && sentinels.values[key] != nil {
		return true
	}
	items, _ := companionActionItems(obj)
	return len(companionActionIndices(items, key)) > 0
}

func planCompanionClipV2Put(key string, body []byte) (func(*companionPack) (*companionClipChange, error), error) {
	req, err := parseCompanionObject(body)
	if err != nil {
		return nil, companionClipRefuse(http.StatusBadRequest, "the body must be a JSON object {clip?, entry}")
	}
	entryRaw, ok := req["entry"]
	if !ok {
		return nil, companionClipRefuse(http.StatusBadRequest, "entry is required")
	}
	sentinel := ""
	if companionSentinelKey(key) {
		sentinel = key
	}
	entry, err := parseCompanionClipV2Entry(entryRaw, sentinel)
	if err != nil {
		return nil, companionClipRefuse(http.StatusBadRequest, "entry: %s", err)
	}
	if entry.Key != key {
		return nil, companionClipRefuse(http.StatusBadRequest, "entry.key must match the clip key in the URL")
	}
	if err := companionDescriptionText(entry.Description); err != nil {
		return nil, companionClipRefuse(http.StatusBadRequest, "entry: %s", err)
	}
	var checked companionClipV2Validation
	data := req["clip"]
	if data != nil {
		if len(data) > companionClipFileCap {
			return nil, companionClipRefuse(http.StatusRequestEntityTooLarge, "clip exceeds the %s limit", companionByteSize(companionClipFileCap))
		}
		checked, err = validateCompanionClipV2(data, key)
		if err != nil {
			return nil, companionClipRefuse(http.StatusBadRequest, "clip: %s", err)
		}
	}
	return func(pack *companionPack) (*companionClipChange, error) {
		obj, err := companionManifestObject(pack)
		if err != nil {
			return nil, err
		}
		if companionClipV1Declared(obj, key) {
			return nil, companionClipRefuse(http.StatusConflict, "clip key %s already exists in the legacy catalog", key)
		}
		v2, err := companionClipV2Object(obj)
		if err != nil {
			return nil, err
		}
		isSentinel, err := companionEntrySentinel(v2, key)
		if err != nil {
			return nil, err
		}
		if !isSentinel {
			if _, err := parseCompanionClipV2Entry(entryRaw, ""); err != nil {
				return nil, companionClipRefuse(http.StatusBadRequest, "entry: %s", err)
			}
		}
		change := &companionClipChange{v2: &companionClipV2Mutation{key: key}, warnings: checked.Warnings}
		_, loaded := pack.clips[entry.File]
		submitted := data
		if !loaded && submitted == nil {
			submitted, _ = resolveEffectiveClipV2(pack, key)
		}
		// An entry-only PUT reports warnings for the clip bytes it keeps or inherits.
		if data == nil {
			kept := submitted
			if loaded {
				kept, err = pack.fileBytes(entry.File, false)
				if err != nil {
					return nil, companionClipRefuse(http.StatusConflict, "%s", err)
				}
			}
			if kept != nil {
				checked, err := validateCompanionClipV2(kept, key)
				if err != nil {
					return nil, companionClipRefuse(http.StatusBadRequest, "clip: %s", err)
				}
				change.warnings = checked.Warnings
			}
		}
		switch {
		case submitted != nil && (!loaded || !pack.fileEquals(entry.File, submitted)):
			change.write, change.data = entry.File, submitted
		case submitted == nil && !loaded:
			return nil, companionClipRefuse(http.StatusBadRequest, "clip is required: this key has no loaded v2 clip")
		}
		// Studio sends known editable fields only; retain authored tags when omitted.
		preservedEntry, err := companionClipV2KeepTags(v2, key, entryRaw)
		if err != nil {
			return nil, err
		}
		updated, err := companionSetEntry(v2, key, preservedEntry)
		if err != nil {
			return nil, err
		}
		if updated {
			obj.set(companionClipV2Field, v2.encode("  "))
			change.manifest = companionEncodeManifest(obj)
		}
		return change, nil
	}, nil
}

func planCompanionClipV2Delete(key string) func(*companionPack) (*companionClipChange, error) {
	return func(pack *companionPack) (*companionClipChange, error) {
		obj, err := companionManifestObject(pack)
		if err != nil {
			return nil, err
		}
		v2, err := companionClipV2Object(obj)
		if err != nil {
			return nil, err
		}
		if err := companionDropClipEntry(v2, key); err != nil {
			return nil, err
		}
		obj.set(companionClipV2Field, v2.encode("  "))
		return &companionClipChange{
			manifest: companionEncodeManifest(obj),
			remove:   []string{companionClipV2File(key)},
			v2:       &companionClipV2Mutation{key: key, delete: true},
		}, nil
	}
}

// v2 writes perform pinned reads of their target and reachable local files.
// Ordinary pack GETs and frame playback continue to consume snapshot bytes.
type companionClipV2Disk struct {
	store    *CompanionPackStore
	packDir  *os.File
	v2Dir    *os.File
	v1Dir    *os.File
	v1Opened bool
	current  map[string]companionClipV2DiskFile
}

type companionClipV2DiskFile struct {
	data []byte
	mode fs.FileMode
}

func (disk *companionClipV2Disk) openV1() error {
	if disk.v1Opened {
		return nil
	}
	var err error
	disk.v1Dir, err = disk.store.openNamedClipsDir(disk.packDir, companionClipsDirName, false)
	disk.v1Opened = err == nil
	return err
}

func (disk *companionClipV2Disk) read(name string) ([]byte, error) {
	if file, ok := disk.current[name]; ok {
		return file.data, nil
	}
	dir := disk.v2Dir
	space, base, _ := strings.Cut(name, "/")
	if space == companionClipsDirName {
		if err := disk.openV1(); err != nil {
			return nil, err
		}
		dir = disk.v1Dir
	}
	if dir == nil {
		return nil, fs.ErrNotExist
	}
	disk.store.fsop("read")
	data, mode, err := readCompanionLocalFileMode(openCompanionPackEntry, dir, base, companionClipFileCap)
	if err == nil {
		disk.current[name] = companionClipV2DiskFile{data, mode}
	}
	return data, err
}

func (disk *companionClipV2Disk) requireAbsent(dir *os.File, base string) error {
	if dir == nil {
		return nil
	}
	disk.store.fsop("open")
	file, err := openCompanionPackEntry(dir, base, false)
	if err == nil {
		_ = file.Close()
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return companionClipRefuse(http.StatusConflict, "clip file %s appeared or is not a plain file; reload the pack", base)
	}
	return nil
}

func (disk *companionClipV2Disk) checkTarget(pack *companionPack, edit companionClipV2Mutation) error {
	if !edit.delete {
		if err := disk.openV1(); err != nil {
			return err
		}
		if err := disk.requireAbsent(disk.v1Dir, edit.key+companionClipVRMAExt); err != nil {
			return err
		}
		if edit.convertV1 {
			name := companionClipFile(edit.key, companionClipKindClip)
			have, err := disk.read(name)
			want, loaded := pack.clips[name]
			if err != nil || !loaded || !bytes.Equal(have, want) {
				return companionClipRefuse(http.StatusConflict, "%s changed on disk; reload the pack", name)
			}
		} else if !pack.catalog.v2.owns(edit.key) {
			if err := disk.requireAbsent(disk.v1Dir, edit.key+companionClipExt); err != nil {
				return err
			}
		}
	}
	name := companionClipV2File(edit.key)
	return disk.checkRevisionFile(pack, name)
}

func (disk *companionClipV2Disk) checkRevisionFile(pack *companionPack, name string) error {
	want, old := pack.clips[name]
	digest, hashed := pack.catalog.v2.digests[name]
	have, err := disk.read(name)
	base, v2 := strings.CutPrefix(name, companionClipsV2DirName+"/")
	key := strings.TrimSuffix(base, companionClipV2Ext)
	switch {
	case old && err == nil && bytes.Equal(want, have):
		return nil
	case !old && hashed && err == nil && sha256.Sum256(have) == digest:
		return nil
	case !old && !hashed && errors.Is(err, fs.ErrNotExist) && !pack.catalog.v2.files[base]:
		return nil
	case v2 && !old && !hashed && err == nil && !pack.catalog.v2.declared[key]:
		return companionClipRefuse(http.StatusConflict, "uncatalogued v2 clip file %s already exists on disk", name)
	default:
		return companionClipRefuse(http.StatusConflict, "%s changed on disk; reload the pack", name)
	}
}

func (disk *companionClipV2Disk) checkDependencies(old, next *companionPack, target string) error {
	deps := map[string]bool{}
	collect := func(declared map[string][]string) {
		for root, files := range declared {
			if root == target || slices.Contains(files, target) {
				for _, file := range files {
					deps[file] = true
				}
			}
		}
	}
	collect(old.catalog.v2.deps)
	collect(next.catalog.v2.deps)
	delete(deps, target)
	for _, file := range sortedCompanionKeys(deps) {
		if err := disk.checkRevisionFile(old, file); err != nil {
			return err
		}
		if base, ok := strings.CutPrefix(file, companionClipsDirName+"/"); ok {
			key := strings.TrimSuffix(base, companionClipExt)
			if err := disk.requireAbsent(disk.v2Dir, key+companionClipV2Ext); err != nil {
				// Removing the target can intentionally expose a v1 file.
				if companionClipV2File(key) != target || next.clips[target] != nil {
					return err
				}
			}
		}
	}
	return nil
}

func checkCompanionClipV2Rebuild(old, next *companionPack, edit *companionClipV2Mutation) error {
	var target string
	if edit != nil {
		target = companionClipV2File(edit.key)
	}
	for _, name := range sortedCompanionKeys(old.catalog.v2.deps) {
		if name != target && next.catalog.v2.deps[name] == nil {
			return companionClipRefuse(http.StatusConflict, "the change would invalidate the blend closure for %s", name)
		}
	}
	return nil
}

// Explicit tags (including []) replace the old value; omission preserves it.
func companionClipV2KeepTags(obj *companionOrderedObject, key string, raw []byte) ([]byte, error) {
	fields, err := parseCompanionOrderedObject(raw)
	if err != nil {
		return nil, err
	}
	if _, present := fields.values["tags"]; present {
		return raw, nil
	}
	previous, err := companionExistingEntry(obj, key)
	if err != nil {
		return nil, err
	}
	old, _ := parseCompanionObject(previous)
	if tags, present := old["tags"]; present {
		fields.set("tags", tags)
		return fields.encode(""), nil
	}
	return raw, nil
}
