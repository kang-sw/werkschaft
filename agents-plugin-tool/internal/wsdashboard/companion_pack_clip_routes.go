package wsdashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Authoring write API for pack clips (actions, sentinels, calibration). Every
// write is local-viewer and same-origin only, carries If-Match with the pack
// revision, takes installMu then scanMu, refuses when pack.json changed on
// disk since the last scan, writes through pinned directory handles, and
// publishes a copy-on-write snapshot rebuilt from memory (no rescan).

const (
	companionClipBodyOverhead = 64 << 10
	companionCalibrationCap   = 64 << 10
	companionRemoteAuthorMsg  = "packs installed from a source are replaced on update; import the .vrm as a local pack to author clips"
	companionDriftMsg         = "pack.json changed on disk; reload the pack"
)

func (d *Daemon) registerCompanionClipRoutes(mux *http.ServeMux) {
	mux.HandleFunc(companionPacksRoute+"/{id}/clips/{name}", d.handleCompanionClip)
	mux.HandleFunc(companionPacksRoute+"/{id}/clips-v2/{name}", d.handleCompanionClipV2)
	mux.HandleFunc(companionPacksRoute+"/{id}/clips-v2/{name}/convert-v1", d.handleCompanionClipV2ConvertV1)
	mux.HandleFunc(companionClipV2StdRoute, serveCompanionClipV2Std)
	// A literal segment is more specific than {name}; keys never hold "-".
	mux.HandleFunc(companionPacksRoute+"/{id}/clips/import-vrma", d.handleCompanionClipImport)
	mux.HandleFunc(companionPacksRoute+"/{id}/calibration", d.handleCompanionCalibration)
}

// companionClipError is an authoring failure with an HTTP status; rev, when
// set, is reported as X-Companion-Current-Rev.
type companionClipError struct {
	status  int
	message string
	rev     string
}

func (e *companionClipError) Error() string { return e.message }

func companionClipRefuse(status int, format string, args ...any) error {
	return &companionClipError{status: status, message: fmt.Sprintf(format, args...)}
}

func companionClipFail(w http.ResponseWriter, err error) {
	var ce *companionClipError
	if errors.As(err, &ce) {
		if ce.rev != "" {
			w.Header().Set("X-Companion-Current-Rev", ce.rev)
		}
		companionWriteError(w, ce.status, ce.message)
		return
	}
	companionOperationError(w, err)
}

// companionClipChange is the planned effect of one write: a new pack.json
// (nil leaves it), one clip file to write, and clip files to unlink after
// pack.json commits.
type companionClipChange struct {
	manifest  []byte
	write     string
	data      []byte
	remove    []string
	v2        *companionClipV2Mutation
	v1Key     string
	warnings  []string
	noReplace bool
}

type companionClipResult struct {
	Pack     companionPackInfo `json:"pack"`
	Warnings []string          `json:"warnings,omitempty"`
}

// --- HTTP handlers ---

// companionAuthorGate answers 404 for a non-local viewer and 403 for a
// cross-origin request, after the caller's method check, then requires
// If-Match (428).
func companionAuthorGate(w http.ResponseWriter, r *http.Request) (string, bool) {
	local, own := TrustedWrite(r)
	if !local {
		http.NotFound(w, r)
		return "", false
	}
	if !own {
		http.Error(w, "same-origin request required", http.StatusForbidden)
		return "", false
	}
	rev, ok := companionIfMatch(r)
	if !ok {
		companionWriteError(w, http.StatusPreconditionRequired, `If-Match with the pack revision ("<rev>") is required`)
		return "", false
	}
	return rev, true
}

func companionIfMatch(r *http.Request) (string, bool) {
	values := r.Header.Values("If-Match")
	if len(values) != 1 {
		return "", false
	}
	v := strings.TrimSpace(values[0])
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		v = v[1 : len(v)-1]
	}
	if v == "" || v == "*" || strings.ContainsAny(v, `", `) {
		return "", false
	}
	return v, true
}

// companionReadBody reads at most limit bytes, answering 413 or 400 itself.
func companionReadBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			companionWriteError(w, http.StatusRequestEntityTooLarge, "the request body is too large")
			return nil, false
		}
		companionWriteError(w, http.StatusBadRequest, "the request body could not be read")
		return nil, false
	}
	return data, true
}

func (d *Daemon) handleCompanionClip(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		d.serveCompanionClip(w, r)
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
	id, key := r.PathValue("id"), r.PathValue("name")
	if !validCompanionClipKey(key) {
		companionWriteError(w, http.StatusBadRequest, "clip keys are 1-32 lowercase letters, digits or _, starting with a letter, and not a device name")
		return
	}
	var plan func(*companionPack) (*companionClipChange, error)
	if r.Method == http.MethodDelete {
		plan = planCompanionClipDelete(key)
	} else {
		body, ok := companionReadBody(w, r, companionClipFileCap+companionClipBodyOverhead)
		if !ok {
			return
		}
		var err error
		if plan, err = planCompanionClipPut(key, body); err != nil {
			companionClipFail(w, err)
			return
		}
	}
	result, err := d.companionPacks.editPack(d.companionOptions(), id, rev, plan)
	if err != nil {
		companionClipFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (d *Daemon) handleCompanionClipImport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rev, ok := companionAuthorGate(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	key := q.Get("key")
	if !validCompanionClipKey(key) {
		companionWriteError(w, http.StatusBadRequest, "clip keys are 1-32 lowercase letters, digits or _, starting with a letter, and not a device name")
		return
	}
	data, ok := companionReadBody(w, r, companionVrmaAssetCap)
	if !ok {
		return
	}
	if err := validateCompanionVRMA(data); err != nil {
		companionWriteError(w, http.StatusBadRequest, "invalid .vrma file: "+err.Error())
		return
	}
	plan := planCompanionClipImport(key, data, q.Get("replace") == "1", q.Get("expose") == "1", q.Get("sentinel") == "1")
	result, err := d.companionPacks.editPack(d.companionOptions(), r.PathValue("id"), rev, plan)
	if err != nil {
		companionClipFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (d *Daemon) handleCompanionCalibration(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if r.Method != http.MethodPut {
		w.Header().Set("Allow", "PUT")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rev, ok := companionAuthorGate(w, r)
	if !ok {
		return
	}
	body, ok := companionReadBody(w, r, companionCalibrationCap)
	if !ok {
		return
	}
	if err := validateCompanionCalibration(body); err != nil {
		companionWriteError(w, http.StatusBadRequest, "calibration: "+err.Error())
		return
	}
	result, err := d.companionPacks.editPack(d.companionOptions(), r.PathValue("id"), rev, planCompanionCalibration(body))
	if err != nil {
		companionClipFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// serveCompanionClip serves a loaded clip from snapshot memory with the
// pack's revision, ETag and sandbox CSP.
func (d *Daemon) serveCompanionClip(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("name")
	match := companionClipFileName.FindStringSubmatch(file)
	if match == nil {
		w.Header().Set("Cache-Control", "private, no-store")
		http.NotFound(w, r)
		return
	}
	contentType := "application/json"
	if match[2] == "vrma" {
		contentType = "model/gltf-binary"
	}
	d.serveCompanionPackData(w, r, contentType, true, func(pack *companionPack) ([]byte, bool) {
		data, ok := pack.clips[companionClipsDirName+"/"+file]
		return data, ok
	})
}

// --- write plans (pure; they read the published pack only) ---

func companionManifestObject(pack *companionPack) (*companionOrderedObject, error) {
	obj, err := parseCompanionOrderedObject(pack.manifest)
	if err != nil {
		return nil, companionClipRefuse(http.StatusConflict, "pack.json cannot be rewritten safely (%s); fix it by hand", err)
	}
	return obj, nil
}

func companionActionItems(obj *companionOrderedObject) ([]json.RawMessage, error) {
	raw, ok := obj.values["actions"]
	if !ok {
		return nil, nil
	}
	var items []json.RawMessage
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &items) != nil {
		return nil, companionClipRefuse(http.StatusConflict, "pack.json actions is not an array; fix it by hand")
	}
	return items, nil
}

func companionSentinelObject(obj *companionOrderedObject) (*companionOrderedObject, error) {
	raw, ok := obj.values["sentinels"]
	if !ok {
		return &companionOrderedObject{values: map[string]json.RawMessage{}}, nil
	}
	sentinels, err := parseCompanionOrderedObject(raw)
	if err != nil {
		return nil, companionClipRefuse(http.StatusConflict, "pack.json sentinels is not an object; fix it by hand")
	}
	return sentinels, nil
}

func companionEncodeManifest(obj *companionOrderedObject) []byte {
	return append(obj.encode(""), '\n')
}

// companionCatalogEntry finds the parsed entry for key.
func companionCatalogEntry(pack *companionPack, key string) (companionClipEntry, bool) {
	if pack.catalog == nil {
		return companionClipEntry{}, false
	}
	if e, ok := pack.catalog.sentinels[key]; ok {
		return e, true
	}
	for _, e := range pack.catalog.actions {
		if e.Key == key {
			return e, true
		}
	}
	return companionClipEntry{}, false
}

func companionOtherKind(kind string) string {
	if kind == companionClipKindVRMA {
		return companionClipKindClip
	}
	return companionClipKindVRMA
}

// companionEntrySentinel resolves the existing namespace before routing a new
// key. Two declarations share a derived filename, so refuse ambiguous mutations.
func companionEntrySentinel(obj *companionOrderedObject, key string) (bool, error) {
	if !companionSentinelKey(key) {
		return false, nil
	}
	if companionReservedSentinelKey(key) {
		return true, nil
	}
	sentinels, err := companionSentinelObject(obj)
	if err != nil {
		return false, err
	}
	items, err := companionActionItems(obj)
	if err != nil {
		return false, err
	}
	action := len(companionActionIndices(items, key)) > 0
	if action && sentinels.values[key] != nil {
		return false, companionClipRefuse(http.StatusConflict, "clip key %s exists in both actions and sentinels; fix pack.json by hand", key)
	}
	return !action, nil
}

// companionSetEntry writes entry (already validated) for key into the
// manifest. It reports false when the stored entry is already equal.
func companionSetEntry(obj *companionOrderedObject, key string, entry []byte) (bool, error) {
	sentinel, err := companionEntrySentinel(obj, key)
	if err != nil {
		return false, err
	}
	return companionSetEntryAs(obj, key, entry, sentinel)
}

func companionSetEntryAs(obj *companionOrderedObject, key string, entry []byte, sentinel bool) (bool, error) {
	value, err := companionIndentValue(entry, "    ")
	if err != nil {
		return false, companionClipRefuse(http.StatusBadRequest, "entry must be JSON")
	}
	if sentinel {
		sentinels, err := companionSentinelObject(obj)
		if err != nil {
			return false, err
		}
		if old, ok := sentinels.values[key]; ok && companionSameJSON(old, entry) {
			return false, nil
		}
		sentinels.set(key, value)
		obj.set("sentinels", sentinels.encode("  "))
		return true, nil
	}
	items, err := companionActionItems(obj)
	if err != nil {
		return false, err
	}
	if idx := companionActionIndices(items, key); len(idx) > 0 {
		if len(idx) == 1 && companionSameJSON(items[idx[0]], entry) {
			return false, nil
		}
		items[idx[0]] = value
		items = companionActionsWithout(items, idx[1:])
	} else {
		if len(items) >= companionActionsMax {
			return false, companionClipRefuse(http.StatusRequestEntityTooLarge, "a pack holds at most %d actions", companionActionsMax)
		}
		items = append(items, value)
	}
	obj.set("actions", companionEncodeArray(items, "  "))
	return true, nil
}

// companionExistingEntry returns the raw stored entry for key, if any.
func companionExistingEntry(obj *companionOrderedObject, key string) (json.RawMessage, error) {
	sentinel, err := companionEntrySentinel(obj, key)
	if err != nil {
		return nil, err
	}
	if sentinel {
		sentinels, err := companionSentinelObject(obj)
		if err != nil {
			return nil, err
		}
		return sentinels.values[key], nil
	}
	items, err := companionActionItems(obj)
	if err != nil {
		return nil, err
	}
	if idx := companionActionIndices(items, key); len(idx) > 0 {
		return items[idx[0]], nil
	}
	return nil, nil
}

// planCompanionClipPut validates a PUT body {clip?, entry} up front and
// returns the plan that applies it to the published pack.
func planCompanionClipPut(key string, body []byte) (func(*companionPack) (*companionClipChange, error), error) {
	req, err := parseCompanionObject(body)
	if err != nil {
		return nil, companionClipRefuse(http.StatusBadRequest, "the body must be a JSON object {clip?, entry}")
	}
	entryRaw, ok := req["entry"]
	if !ok {
		return nil, companionClipRefuse(http.StatusBadRequest, "entry is required")
	}
	sentinelKey := ""
	if companionSentinelKey(key) {
		sentinelKey = key
	}
	entry, err := parseCompanionClipEntry(entryRaw, sentinelKey)
	if err != nil {
		return nil, companionClipRefuse(http.StatusBadRequest, "entry: %s", err)
	}
	if entry.Key != key {
		return nil, companionClipRefuse(http.StatusBadRequest, "entry.key must match the clip key in the URL")
	}
	if sentinelKey == "" {
		if err := companionDescriptionText(entry.Description); err != nil {
			return nil, companionClipRefuse(http.StatusBadRequest, "entry: %s", err)
		}
	}
	var data []byte
	if clipRaw, ok := req["clip"]; ok && !bytes.Equal(bytes.TrimSpace(clipRaw), []byte("null")) {
		if entry.Kind != companionClipKindClip {
			return nil, companionClipRefuse(http.StatusBadRequest, `clip is only accepted with entry kind "clip"`)
		}
		var b bytes.Buffer
		if err := json.Indent(&b, clipRaw, "", "  "); err != nil {
			return nil, companionClipRefuse(http.StatusBadRequest, "clip must be JSON")
		}
		b.WriteByte('\n')
		if b.Len() > companionClipFileCap {
			return nil, companionClipRefuse(http.StatusRequestEntityTooLarge, "clip exceeds the %s limit", companionByteSize(companionClipFileCap))
		}
		data = b.Bytes()
		if _, err := validateCompanionClip(data, key); err != nil {
			return nil, companionClipRefuse(http.StatusBadRequest, "clip: %s", err)
		}
	}
	return func(pack *companionPack) (*companionClipChange, error) {
		if pack.catalog.v2.owns(key) {
			return nil, companionClipRefuse(http.StatusConflict, "clip key %s already exists in clips-v2", key)
		}
		change := &companionClipChange{v1Key: key}
		if data != nil {
			if old, ok := pack.clips[entry.File]; !ok || !bytes.Equal(old, data) {
				change.write, change.data = entry.File, data
			}
		} else if _, ok := pack.clips[entry.File]; !ok {
			if entry.Kind == companionClipKindVRMA {
				return nil, companionClipRefuse(http.StatusBadRequest, "import the .vrma file for this key first")
			}
			return nil, companionClipRefuse(http.StatusBadRequest, "clip is required: this key has no loaded clip file")
		}
		obj, err := companionManifestObject(pack)
		if err != nil {
			return nil, err
		}
		isSentinel, err := companionEntrySentinel(obj, key)
		if err != nil {
			return nil, err
		}
		if !isSentinel {
			action, err := parseCompanionClipEntry(entryRaw, "")
			if err != nil {
				return nil, companionClipRefuse(http.StatusBadRequest, "entry: %s", err)
			}
			if action.Key != key {
				return nil, companionClipRefuse(http.StatusBadRequest, "entry.key must match the clip key in the URL")
			}
			if err := companionDescriptionText(action.Description); err != nil {
				return nil, companionClipRefuse(http.StatusBadRequest, "entry: %s", err)
			}
		}
		changed, err := companionSetEntry(obj, key, entryRaw)
		if err != nil {
			return nil, err
		}
		if changed {
			change.manifest = companionEncodeManifest(obj)
		}
		other := companionClipFile(key, companionOtherKind(entry.Kind))
		prev, had := companionCatalogEntry(pack, key)
		if _, loaded := pack.clips[other]; loaded || (had && prev.Kind != entry.Kind) {
			change.remove = append(change.remove, other)
		}
		return change, nil
	}, nil
}

func planCompanionClipDelete(key string) func(*companionPack) (*companionClipChange, error) {
	return func(pack *companionPack) (*companionClipChange, error) {
		obj, err := companionManifestObject(pack)
		if err != nil {
			return nil, err
		}
		if err := companionDropClipEntry(obj, key); err != nil {
			return nil, err
		}
		return &companionClipChange{
			manifest: companionEncodeManifest(obj),
			remove:   []string{companionClipFile(key, companionClipKindClip), companionClipFile(key, companionClipKindVRMA)},
		}, nil
	}
}

func companionDropClipEntry(obj *companionOrderedObject, key string) error {
	sentinel, err := companionEntrySentinel(obj, key)
	if err != nil {
		return err
	}
	if sentinel {
		sentinels, err := companionSentinelObject(obj)
		if err != nil {
			return err
		}
		if _, ok := sentinels.values[key]; !ok {
			return companionClipRefuse(http.StatusNotFound, "clip key not found")
		}
		sentinels.set(key, nil)
		obj.set("sentinels", sentinels.encode("  "))
	} else {
		items, err := companionActionItems(obj)
		if err != nil {
			return err
		}
		idx := companionActionIndices(items, key)
		if len(idx) == 0 {
			return companionClipRefuse(http.StatusNotFound, "clip key not found")
		}
		// Every element with the key goes, so a shadowed duplicate
		// cannot become live pointing at the unlinked files.
		items = companionActionsWithout(items, idx)
		obj.set("actions", companionEncodeArray(items, "  "))
	}
	return nil
}

func planCompanionClipImport(key string, data []byte, replace, expose, sentinel bool) func(*companionPack) (*companionClipChange, error) {
	return func(pack *companionPack) (*companionClipChange, error) {
		if pack.catalog.v2.owns(key) {
			return nil, companionClipRefuse(http.StatusConflict, "clip key %s already exists in clips-v2", key)
		}
		obj, err := companionManifestObject(pack)
		if err != nil {
			return nil, err
		}
		isSentinel, err := companionEntrySentinel(obj, key)
		if err != nil {
			return nil, err
		}
		switch {
		case isSentinel && !sentinel:
			return nil, companionClipRefuse(http.StatusBadRequest, "%s is a sentinel key; set sentinel=1 to override it", key)
		case !isSentinel && sentinel:
			return nil, companionClipRefuse(http.StatusBadRequest, "%s is not a sentinel key", key)
		}
		old, err := companionExistingEntry(obj, key)
		if err != nil {
			return nil, err
		}
		if old != nil && !replace {
			return nil, companionClipRefuse(http.StatusConflict, "clip key %s already exists; set replace=1 to replace its file", key)
		}
		file := companionClipFile(key, companionClipKindVRMA)
		var entry []byte
		if old == nil {
			if isSentinel {
				entry, _ = json.Marshal(map[string]any{"kind": companionClipKindVRMA, "file": file})
			} else {
				entry, _ = json.Marshal(struct {
					Key         string `json:"key"`
					Kind        string `json:"kind"`
					File        string `json:"file"`
					Description string `json:"description"`
					Expose      bool   `json:"expose_to_agent"`
				}{key, companionClipKindVRMA, file, "", false})
			}
		} else {
			fields, err := parseCompanionOrderedObject(old)
			if err != nil {
				return nil, companionClipRefuse(http.StatusConflict, "the existing entry for %s is not a JSON object; fix pack.json by hand", key)
			}
			kind, _ := json.Marshal(companionClipKindVRMA)
			path, _ := json.Marshal(file)
			fields.set("kind", kind)
			fields.set("file", path)
			if !isSentinel {
				// An inherited description reaches the agent only through an
				// explicit expose.
				flag, _ := json.Marshal(expose)
				fields.set("expose_to_agent", flag)
			}
			entry = fields.encode("")
			sentinelKey := ""
			if isSentinel {
				sentinelKey = key
			}
			parsed, err := parseCompanionClipEntry(entry, sentinelKey)
			if err != nil {
				return nil, companionClipRefuse(http.StatusConflict, "the existing entry for %s is invalid (%s); delete it first", key, err)
			}
			if !isSentinel && expose {
				if err := companionDescriptionText(parsed.Description); err != nil {
					return nil, companionClipRefuse(http.StatusBadRequest, "cannot expose: %s", err)
				}
			}
		}
		change := &companionClipChange{v1Key: key}
		if prev, ok := pack.clips[file]; !ok || !bytes.Equal(prev, data) {
			change.write, change.data = file, data
		}
		changed, err := companionSetEntry(obj, key, entry)
		if err != nil {
			return nil, err
		}
		if changed {
			change.manifest = companionEncodeManifest(obj)
		}
		other := companionClipFile(key, companionClipKindClip)
		prev, had := companionCatalogEntry(pack, key)
		if _, loaded := pack.clips[other]; loaded || (had && prev.Kind != companionClipKindVRMA) {
			change.remove = append(change.remove, other)
		}
		return change, nil
	}
}

func planCompanionCalibration(body []byte) func(*companionPack) (*companionClipChange, error) {
	return func(pack *companionPack) (*companionClipChange, error) {
		obj, err := companionManifestObject(pack)
		if err != nil {
			return nil, err
		}
		if old, ok := obj.values["calibration"]; ok && companionSameJSON(old, body) {
			return &companionClipChange{}, nil
		}
		value, err := companionIndentValue(body, "  ")
		if err != nil {
			return nil, companionClipRefuse(http.StatusBadRequest, "calibration must be JSON")
		}
		obj.set("calibration", value)
		return &companionClipChange{manifest: companionEncodeManifest(obj)}, nil
	}
}
