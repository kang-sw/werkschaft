package wsdashboard

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// validCompanionArchiveClip admits one portable filename in either clip namespace.
func validCompanionArchiveClip(name string) bool {
	dir, base, ok := strings.Cut(name, "/")
	if !ok || strings.Contains(base, "/") {
		return false
	}
	var key string
	switch dir {
	case companionClipsV2DirName:
		key, ok = strings.CutSuffix(base, companionClipV2Ext)
	case companionClipsDirName:
		key, ok = strings.CutSuffix(base, companionClipExt)
		if !ok {
			key, ok = strings.CutSuffix(base, companionClipVRMAExt)
		}
	default:
		return false
	}
	return ok && validCompanionClipKey(key)
}

// Local loads tolerate disabled or dropped entries; distributable packs must
// retain every declaration and its complete dependency closure.
func companionPackClipProblems(pack *companionPack) []string {
	problems := []string{}
	obj, err := parseCompanionObject(pack.manifest)
	if err != nil {
		return append(problems, "repair pack.json: invalid object")
	}
	parsed, warnings := parseCompanionClipCatalog(obj)
	// Only these diagnostics are advisory. Compare complete messages derived
	// from accepted keys: malformed input can truncate a warning before its
	// "dropped" suffix, so substring classification would fail open.
	advisory := map[string]bool{}
	for _, entry := range parsed.entries() {
		advisory[fmt.Sprintf("actions.%s: overrides animations.%s", entry.Key, entry.Key)] = true
		advisory[fmt.Sprintf("actions.%s: description has unsupported characters; not shown to the agent", entry.Key)] = true
	}
	for _, entry := range parsed.v2.actions {
		advisory[fmt.Sprintf("clips_v2.actions.%s: description has unsupported characters; not shown to the agent", entry.Key)] = true
	}
	for _, warning := range warnings {
		clipCatalog := strings.HasPrefix(warning, "actions") || strings.HasPrefix(warning, "sentinels") || strings.HasPrefix(warning, companionClipV2Field)
		if clipCatalog && !advisory[warning] {
			problems = append(problems, warning)
		}
	}
	if pack.catalog == nil {
		return append(problems, "reload pack.json: clip catalog unavailable")
	}
	for _, entry := range pack.catalog.entries() {
		if !entry.loaded || pack.fileSize(entry.File) == 0 {
			problems = append(problems, fmt.Sprintf("%s: repair or remove the declared legacy clip; it failed to load", entry.File))
		}
		if pack.catalog.v2.owns(entry.Key) {
			problems = append(problems, fmt.Sprintf("%s: legacy key %s is shadowed by clips-v2; remove the ambiguous declaration", entry.File, entry.Key))
		}
	}
	loaded := map[string]bool{}
	for _, entry := range pack.catalog.v2.actions {
		loaded[entry.Key] = entry.loaded
	}
	for key, entry := range pack.catalog.v2.sentinels {
		loaded[key] = entry.loaded
	}
	for _, key := range sortedCompanionKeys(pack.catalog.v2.declared) {
		if !loaded[key] || pack.fileSize(companionClipV2File(key)) == 0 {
			problems = append(problems, fmt.Sprintf("%s: repair or remove the declared v2 clip and its dependencies; it failed to load", companionClipV2File(key)))
		}
	}
	sort.Strings(problems)
	return problems
}

type companionExportCheck struct {
	PackID string `json:"pack_id"`
	Schema string `json:"schema"`
	Ready  bool   `json:"ready"`
	Model  struct {
		File       string `json:"file"`
		Bytes      int    `json:"bytes"`
		VRMVersion string `json:"vrm_version"`
		OK         bool   `json:"ok"`
	} `json:"model"`
	ClipsV2 struct {
		Count    int      `json:"count"`
		Keys     []string `json:"keys"`
		Warnings []string `json:"warnings"`
	} `json:"clips_v2"`
	LegacyV1 struct {
		DeclaredKeys []string `json:"declared_keys"`
	} `json:"legacy_v1"`
	Calibration struct {
		Present bool     `json:"present"`
		Props   []string `json:"props"`
	} `json:"calibration"`
	StateMachine struct {
		Present bool   `json:"present"`
		File    string `json:"file"`
		Bytes   int    `json:"bytes"`
	} `json:"state_machine"`
	Warnings []string `json:"warnings"`
}

func checkCompanionExport(pack *companionPack) companionExportCheck {
	c := companionExportCheck{PackID: pack.info.ID, Schema: pack.info.Schema, Ready: true, Warnings: []string{}}
	c.ClipsV2.Keys, c.ClipsV2.Warnings = []string{}, []string{}
	c.LegacyV1.DeclaredKeys, c.Calibration.Props = []string{}, []string{}
	block := func(message string) { c.Ready = false; c.Warnings = append(c.Warnings, message) }
	obj, err := parseCompanionObject(pack.manifest)
	if err != nil {
		block("repair pack.json: invalid object")
	}
	_ = obj.field("model", &c.Model.File)
	c.Model.Bytes = pack.fileSize(c.Model.File)
	c.Model.VRMVersion = pack.vrmVersion
	c.Model.OK = validCompanionVRMFile(c.Model.File) && c.Model.Bytes > 0 && pack.vrmVersion != ""
	if c.Schema != companionPackVRMSchema {
		block("pack schema must be " + companionPackVRMSchema)
	}
	if !c.Model.OK {
		block("reload or replace the missing or invalid VRM model")
	}
	if calibration, err := companionOptionalObject(obj, "calibration"); err == nil && calibration != nil {
		props, _ := companionOptionalObject(calibration, "props")
		c.Calibration.Props = sortedCompanionKeys(props)
		_, badge := calibration["badge"]
		c.Calibration.Present = len(c.Calibration.Props) > 0 || badge
	}
	if cat := pack.catalog; cat != nil {
		c.ClipsV2.Keys = sortedCompanionKeys(cat.v2.declared)
		for _, entry := range cat.v2.actions {
			if entry.loaded {
				c.ClipsV2.Count++
			}
		}
		for _, entry := range cat.v2.sentinels {
			if entry.loaded {
				c.ClipsV2.Count++
			}
		}
		for _, entry := range cat.entries() {
			c.LegacyV1.DeclaredKeys = append(c.LegacyV1.DeclaredKeys, entry.Key)
		}
	}
	for _, problem := range companionPackClipProblems(pack) {
		block(problem)
		if strings.Contains(problem, "clips-v2") || strings.HasPrefix(problem, "clips_v2") {
			c.ClipsV2.Warnings = append(c.ClipsV2.Warnings, problem)
		}
	}
	if sm := pack.info.StateMachine; sm != nil && !sm.Inherited {
		c.StateMachine.Present, c.StateMachine.File = true, sm.Path
		c.StateMachine.Bytes = pack.fileSize(sm.Path)
		if !sm.usable() {
			block(sm.Path + ": repair or remove the declared stateMachine; it failed to load")
		}
	}
	if err := companionText("name", pack.info.Name, 64, true); err != nil {
		block("repair marketplace display name: " + err.Error())
	}
	if !companionPackID.MatchString(pack.info.ID) || companionReservedName(pack.info.ID) || pack.info.ID == "auto" {
		block("choose a portable, non-reserved pack ID before exporting")
	}
	names := append([]string{companionManifestName}, sortedCompanionKeys(pack.assets)...)
	names = append(names, sortedCompanionKeys(pack.clips)...)
	folded := map[string]bool{}
	for _, name := range names {
		lower := strings.ToLower(name)
		if folded[lower] {
			block(name + ": file names must not differ only by case")
		}
		folded[lower] = true
		if strings.Contains(name, "/") {
			if !validCompanionArchiveClip(name) {
				block(name + ": files in nested directories are not allowed")
			}
		} else if name != companionManifestName && !validCompanionVRMAsset(name) && !validCompanionStateMachineFile(name) {
			block(name + ": unsupported archive asset")
		}
		base := name
		if _, tail, nested := strings.Cut(name, "/"); nested {
			base = tail
		}
		if companionReservedName(base) {
			block(name + ": file name is a reserved device name")
		}
	}
	// Flat assets were validated on load; raster headers have stricter archive
	// rules, so check those from memory too. Never reparse the VRM model here.
	for _, name := range pack.files {
		data := pack.assets[name]
		if pack.fileSize(name) == 0 {
			block(name + ": referenced asset is missing")
			continue
		}
		if validCompanionRaster(name) {
			if pack.fileMeta != nil {
				if message := pack.fileMeta[name].rasterError; message != "" {
					block(name + ": " + message)
				}
			} else if err := companionCheckRaster(name, data); err != nil {
				block(name + ": " + err.Error())
			}
		}
	}
	for _, warning := range pack.info.ClipWarnings {
		c.Warnings = append(c.Warnings, warning)
	}
	if len(c.LegacyV1.DeclaredKeys) > 0 {
		c.Warnings = append(c.Warnings, "legacy v1 clips are still declared; convert them to clip/v2 in Rig Studio")
	}
	var thumbnail string
	_ = obj.field("thumbnail", &thumbnail)
	if thumbnail == "" {
		c.Warnings = append(c.Warnings, "add a thumbnail to preview this pack in a marketplace")
	}
	if len(pack.assets)+len(pack.clips)+2 > companionPackEntryMax || len(pack.assets)+len(pack.clips)+2 > companionZipEntryMax {
		block("reduce the number of files before exporting; archive entry limit exceeded")
	}
	total := len(pack.manifest)
	for name := range pack.assets {
		total += pack.fileSize(name)
	}
	for name := range pack.clips {
		total += pack.fileSize(name)
	}
	if total > companionVrmPackCap || total > companionOperationCap-companionMarketplaceCap {
		block("reduce pack bytes before exporting; archive byte limit exceeded")
	}
	sort.Strings(c.ClipsV2.Keys)
	sort.Strings(c.ClipsV2.Warnings)
	sort.Strings(c.LegacyV1.DeclaredKeys)
	sort.Strings(c.Calibration.Props)
	sort.Strings(c.Warnings)
	return c
}

func companionExportVersion(pack *companionPack) string {
	obj, _ := parseCompanionObject(pack.manifest)
	var version string
	_ = obj.field("version", &version)
	candidates := []string{version}
	if pack.info.Origin != nil {
		candidates = append(candidates, pack.info.Origin.Version)
	}
	candidates = append(candidates, "1.0.0")
	for _, candidate := range candidates {
		candidate = strings.TrimSpace(candidate)
		if companionText("version", candidate, 32, true) == nil {
			return candidate
		}
	}
	return "1.0.0"
}

func companionExportZIP(pack *companionPack) ([]byte, error) {
	// Verify every included file afresh, even if a resource GET warmed the LRU.
	// Build the complete archive before emitting any HTTP status or payload.
	var err error
	pack, err = pack.hydrate(true, nil)
	if err != nil {
		return nil, err
	}

	market, err := json.Marshal(map[string]any{
		"schema": companionMarketplaceSchema, "name": pack.info.Name,
		"packs": []any{map[string]string{"id": pack.info.ID, "name": pack.info.Name, "version": companionExportVersion(pack), "path": pack.info.ID}},
	})
	if err != nil {
		return nil, err
	}
	entries := map[string][]byte{companionMarketplaceName: market, pack.info.ID + "/" + companionManifestName: pack.manifest}
	for name, data := range pack.assets {
		entries[pack.info.ID+"/"+name] = data
	}
	for name, data := range pack.clips {
		entries[pack.info.ID+"/"+name] = data
	}
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	for _, name := range sortedCompanionKeys(entries) {
		// Store avoids creating an archive our own ratio guard could reject
		// for a highly compressible model or animation.
		header := &zip.FileHeader{Name: name, Method: zip.Store}
		header.SetMode(0o644)
		out, err := writer.CreateHeader(header)
		if err != nil {
			return nil, err
		}
		if _, err = out.Write(entries[name]); err != nil {
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (d *Daemon) handleCompanionExport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !localBrowseViewer(r) {
		http.NotFound(w, r)
		return
	}
	if !companionReadMethod(w, r) {
		return
	}
	id := r.PathValue("id")
	pack := d.companionPacks.snapshot(d.companionOptions()).byID[id]
	if id == companionDefaultID || pack == nil {
		http.NotFound(w, r)
		return
	}
	check := checkCompanionExport(pack)
	if strings.HasSuffix(r.URL.Path, "/export-check") {
		data, err := json.Marshal(check)
		if err != nil {
			companionWriteError(w, http.StatusInternalServerError, "cannot encode export check")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write(data)
		}
		return
	}
	if !check.Ready {
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.WriteHeader(http.StatusConflict)
		} else {
			companionWriteError(w, http.StatusConflict, strings.Join(check.Warnings, "; "))
		}
		return
	}
	data, err := companionExportZIP(pack)
	if err != nil {
		if errors.Is(err, errCompanionByteDrift) {
			companionByteFailure(w, r)
			return
		}
		companionWriteError(w, http.StatusInternalServerError, "cannot build pack export")
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", "attachment; filename=\""+id+".zip\"")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}
