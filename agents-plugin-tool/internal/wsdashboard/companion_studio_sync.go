package wsdashboard

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

const companionStudioFilesMax = 256

// companionStudioMtimeSlack covers the coarsest common mtime granularity
// (FAT/exFAT: 2s). A same-size rewrite inside it can keep the old mtime.
const companionStudioMtimeSlack = 2 * time.Second

type companionStudioFile struct {
	size     int64
	modified time.Time
	data     []byte
	read     time.Time // wall clock just before data was read
	cacheKey companionByteKey
}

// reusable reports whether a cached read still stands for an unchanged stat.
// Like Git's racily-clean rule, a file whose mtime was not safely older than
// the read could be rewritten with the same size and mtime, so it is reread.
func (f companionStudioFile) reusable(info os.FileInfo) bool {
	return f.size == info.Size() && f.modified.Equal(info.ModTime()) && f.modified.Before(f.read.Add(-companionStudioMtimeSlack))
}

// NotifyCompanionStudioFiles synchronously validates a bounded active-pack scan.
// Runtime schedules this off the interactive path after write batches/turn end.
// It never scans other packs or rereads avatar assets, and starts no watchers.
func (d *Daemon) NotifyCompanionStudioFiles(replyID string) error {
	state := &d.companionStudio
	state.syncMu.Lock()
	defer state.syncMu.Unlock()
	state.mu.Lock()
	binding := state.byReply[replyID]
	if binding == nil {
		state.mu.Unlock()
		return errors.New("Studio session not bound")
	}
	id := binding.session.PackID
	observed := binding.observed
	state.mu.Unlock()
	s := &d.companionPacks
	s.installMu.Lock()
	defer s.installMu.Unlock()
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	snapshot := s.active.Load()
	if snapshot == nil {
		return errors.New("Studio pack snapshot not loaded")
	}
	old := snapshot.byID[id]
	if err := companionStudioAuthorable(old); err != nil {
		return err
	}
	paths, err := companionPaths(d.companionOptions())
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
	s.fsop("read")
	diskManifest, mode, err := readCompanionLocalFileMode(openCompanionPackEntry, dir, companionManifestName, companionManifestCap)
	if err != nil {
		return err
	}
	// Assets remain pinned to the published pack. A tool may edit the catalog,
	// but changing its flat asset list needs an explicit pack reload.
	v2dir, err := s.openNamedClipsDir(dir, companionClipsV2DirName, false)
	if err != nil {
		return d.companionStudioScanFailed(id, old.info.Rev, err)
	}
	if v2dir != nil {
		defer v2dir.Close()
	}
	files, readErrors, err := s.readCompanionStudioFiles(v2dir, observed)
	if err != nil {
		return d.companionStudioScanFailed(id, old.info.Rev, err)
	}
	obj, err := parseCompanionOrderedObject(diskManifest)
	if err != nil {
		return fmt.Errorf("pack.json: %w", err)
	}
	v2, err := companionClipV2Object(obj)
	if err != nil {
		return err
	}
	rawObj, err := parseCompanionObject(diskManifest)
	if err != nil {
		return fmt.Errorf("pack.json: %w", err)
	}
	var diskWarn companionClipWarnings
	diskDeclared := parseCompanionClipV2Catalog(rawObj, &diskWarn).declared
	material, err := old.hydrate(false, func(name string) bool {
		return strings.HasPrefix(name, companionClipsV2DirName+"/") || name == companionStateMachineFile
	})
	if err != nil {
		return d.companionStudioScanFailed(id, old.info.Rev, err)
	}
	// A rejected native script may keep its last verified bytes only through
	// the bounded LRU, never through an alias on the published pack.
	if old.fileMeta != nil {
		if _, known := old.fileMeta[companionStateMachineFile]; known {
			if data, ok := s.resident.get(old.byteKey(companionStateMachineFile)); ok {
				material.assets[companionStateMachineFile] = data
			}
		}
	} else if data, ok := old.assets[companionStateMachineFile]; ok {
		material.assets[companionStateMachineFile] = data
	}
	base := *material
	cat := *old.catalog
	base.catalog = &cat
	cat.v2.files = map[string]bool{}
	cat.v2.digests = map[string][sha256.Size]byte{}
	clips := map[string][]byte{}
	for name, data := range material.clips {
		if !strings.HasPrefix(name, companionClipsV2DirName+"/") {
			clips[name] = data
		}
	}
	changed := map[string]bool{}
	deleted := map[string]bool{}
	onDiskErrors := make([]string, 0, len(readErrors))
	for key := range readErrors {
		onDiskErrors = append(onDiskErrors, key)
	}
	for key, file := range files {
		name := companionClipV2File(key)
		cat.v2.files[key+companionClipV2Ext] = true
		clips[name] = file.data
		digest := sha256.Sum256(file.data)
		cat.v2.digests[name] = digest
		previous, covered := old.catalog.v2.digests[name]
		if !covered {
			if m, ok := old.fileMeta[name]; ok {
				previous, covered = m.digest, true
			} else if data := old.clips[name]; data != nil {
				previous, covered = sha256.Sum256(data), true
			}
		}
		changed[key] = !covered || previous != digest
	}
	for name := range old.catalog.v2.files {
		key := strings.TrimSuffix(name, companionClipV2Ext)
		if _, exists := files[key]; !exists {
			if readErrors[key] != "" {
				continue
			}
			if !diskDeclared[key] {
				deleted[key] = true
				continue
			}
			changed[key] = true
			readErrors[key] = "clip file is missing or not a readable plain file"
		}
	}
	for key := range old.catalog.v2.declared {
		if _, exists := files[key]; !exists && !diskDeclared[key] && !old.catalog.v2.files[key+companionClipV2Ext] && readErrors[key] == "" {
			deleted[key] = true
		}
	}
	for _, key := range onDiskErrors {
		cat.v2.files[key+companionClipV2Ext] = true
		changed[key] = true
	}
	for key := range readErrors {
		changed[key] = true
	}
	disk := companionClipV2Disk{store: s, packDir: dir, v2Dir: v2dir, current: map[string]companionClipV2DiskFile{}}
	defer func() {
		if disk.v1Dir != nil {
			disk.v1Dir.Close()
		}
	}()
	warnings := map[string][]string{}
	for _, key := range sortedCompanionKeys(files) {
		if !changed[key] || readErrors[key] != "" {
			continue
		}
		data := files[key].data
		checked, err := validateCompanionClipV2(data, key)
		warnings[key] = checked.Warnings
		if err != nil {
			readErrors[key] = err.Error()
			continue
		}
		if !diskDeclared[key] {
			if err := companionStudioDraftKey(obj, v2, &disk, key); err != nil {
				readErrors[key] = err.Error()
				continue
			}
			entry := companionStudioEntry(key, data)
			candidate, err := planCompanionClipV2Put(key, companionStudioPutBody(data, entry))
			if err != nil {
				readErrors[key] = err.Error()
				continue
			}
			base.manifest = companionEncodeManifest(obj)
			change, err := candidate(&base)
			if err != nil {
				readErrors[key] = err.Error()
				continue
			}
			next, err := rebuildCompanionPack(&base, change.manifest, clips, companionCacheCap, nil)
			if err != nil || next.catalog.v2.deps[companionClipV2File(key)] == nil {
				readErrors[key] = "invalid clip or blend closure"
				continue
			}
			obj, _ = parseCompanionOrderedObject(change.manifest)
			v2, _ = companionClipV2Object(obj)
		}
	}
	script := s.observeCompanionStudioScript(dir, &base, obj)
	if script.err != "" && old.fileSize(companionStateMachineFile) > 0 && base.assets[companionStateMachineFile] == nil {
		return d.publishCompanionStudioScript(id, old.info.Rev, script)
	}
	// The snapshot adopts the disk bytes unless auto-cataloging changed the
	// JSON: editPack drift-checks exact bytes, so a reformatted pack.json
	// must not leave the snapshot holding the previous spelling.
	manifest := diskManifest
	if encoded := companionEncodeManifest(obj); !companionSameJSON(encoded, diskManifest) {
		manifest = encoded
	}
	budget := companionCacheCap
	for otherID, pack := range snapshot.byID {
		if otherID != id {
			budget -= pack.size
		}
	}
	next, err := rebuildCompanionPack(&base, manifest, clips, budget, nil)
	if err != nil {
		return err
	}
	if !bytes.Equal(manifest, diskManifest) {
		// Re-check right before the replace so an agent write since the scan
		// is rescanned on its own write hook instead of being overwritten.
		s.fsop("read")
		current, _, err := readCompanionLocalFileMode(openCompanionPackEntry, dir, companionManifestName, companionManifestCap)
		if err != nil || !bytes.Equal(current, diskManifest) {
			return errors.New("pack.json changed during the Studio scan; it is rescanned after the next write")
		}
		if err := s.writeFileAt(dir, companionManifestName, manifest, mode|0600, false); err != nil {
			return err
		}
	}
	s.active.Store(snapshot.replace(next))
	// Observation stamps retain no second copy of clip payloads. Reuse is
	// conditional on both the safe mtime stamp and bounded byte residency.
	stamps := make(map[string]companionStudioFile, len(files))
	for key, file := range files {
		file.cacheKey = companionByteKey{id: id, rev: next.info.Rev, name: companionClipV2File(key), digest: sha256.Sum256(file.data)}
		if _, ok := s.resident.get(file.cacheKey); !ok {
			s.resident.put(file.cacheKey, file.data)
		}
		file.data = nil
		stamps[key] = file
	}
	state.mu.Lock()
	binding.observed = stamps
	state.mu.Unlock()
	d.clearCompanionStudioValidation(id, companionClipsV2DirName+"/")
	for key := range deleted {
		d.clearCompanionStudioValidation(id, companionClipV2File(key))
	}
	var validation error
	published := false
	for _, key := range sortedCompanionKeys(changed) {
		if !changed[key] {
			continue
		}
		published = true
		errText := readErrors[key]
		clip := next.clips[companionClipV2File(key)]
		if errText == "" && clip == nil {
			errText = "invalid clip or blend closure"
		}
		event := companionStudioEvent{PackID: id, Key: key, ETag: next.info.Rev, Source: "agent", Clip: clip, Warnings: warnings[key]}
		if errText != "" {
			event.Clip = nil
			event.Path = companionClipV2File(key)
			event.Error = errText
			validation = errors.Join(validation, fmt.Errorf("%s: %s", key, errText))
		}
		d.publishCompanionStudio(companionStudioClipEventName(event), event)
	}
	if script.publish {
		published, validation = true, errors.Join(validation, d.publishCompanionStudioScript(id, next.info.Rev, script))
	}
	// The browser advances its If-Match only from events. A pack.json-only edit
	// or an uncatalogued draft deletion changes the revision without a keyed
	// clip event, and a catalog edit beside clip events is otherwise unseen.
	if next.info.Rev != old.info.Rev && (!published || !bytes.Equal(diskManifest, old.manifest)) {
		d.publishCompanionStudio(companionStudioClipUpdated, companionStudioEvent{PackID: id, Path: companionManifestName, ETag: next.info.Rev, Source: "agent"})
	}
	return validation
}

func (s *CompanionPackStore) readCompanionStudioFiles(dir *os.File, previous map[string]companionStudioFile) (map[string]companionStudioFile, map[string]string, error) {
	files, rejected := map[string]companionStudioFile{}, map[string]string{}
	if dir == nil {
		return files, rejected, nil
	}
	s.fsop("readdir")
	entries, err := dir.ReadDir(companionStudioFilesMax + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, nil, err
	}
	if len(entries) > companionStudioFilesMax {
		return nil, nil, errors.New("Studio clip directory exceeds the 256-file scan cap")
	}
	total := 0
	for _, entry := range entries {
		key, ok := strings.CutSuffix(entry.Name(), companionClipV2Ext)
		if !ok {
			continue
		}
		if !validCompanionClipKey(key) {
			rejected[key] = "invalid clip filename"
			continue
		}
		s.fsop("open")
		file, err := openCompanionPackEntry(dir, entry.Name(), false)
		if err != nil {
			rejected[key] = "clip must be a plain file"
			continue
		}
		s.fsop("stat")
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			file.Close()
			rejected[key] = "clip must be a plain file"
			continue
		}
		if info.Size() > companionClipFileCap {
			file.Close()
			rejected[key] = "clip exceeds the 256 KiB limit"
			continue
		}
		total += int(info.Size())
		if total > companionVrmPackCap {
			file.Close()
			return nil, nil, errors.New("Studio clips exceed the pack byte cap")
		}
		if old, ok := previous[key]; ok && old.reusable(info) {
			if old.data == nil {
				old.data, _ = s.resident.get(old.cacheKey)
			}
			if old.data != nil {
				files[key] = old
				file.Close()
				continue
			}
		}
		readAt := time.Now()
		s.fsop("read")
		data, err := io.ReadAll(io.LimitReader(file, companionClipFileCap+1))
		file.Close()
		if err != nil || len(data) > companionClipFileCap {
			rejected[key] = "clip cannot be read within the 256 KiB cap"
			continue
		}
		files[key] = companionStudioFile{size: info.Size(), modified: info.ModTime(), data: data, read: readAt}
	}
	return files, rejected, nil
}

func companionStudioDraftKey(obj, v2 *companionOrderedObject, disk *companionClipV2Disk, key string) error {
	isSentinel, err := companionEntrySentinel(v2, key)
	if err != nil {
		return err
	}
	if isSentinel {
		return errors.New("sentinel keys cannot be auto-cataloged")
	}
	if companionClipV1Declared(obj, key) {
		return errors.New("key collides with legacy v1 catalog")
	}
	if err := disk.openV1(); err != nil {
		return err
	}
	for _, suffix := range []string{companionClipExt, companionClipVRMAExt} {
		if err := disk.requireAbsent(disk.v1Dir, key+suffix); err != nil {
			return fmt.Errorf("legacy v1 file collision: %w", err)
		}
	}
	items, err := companionActionItems(v2)
	if err != nil {
		return err
	}
	if len(companionActionIndices(items, key)) == 0 && len(items) >= companionActionsMax {
		return errors.New("clips_v2.actions is at the 64-entry cap")
	}
	return nil
}

func companionStudioPutBody(data, entry []byte) []byte {
	// RawMessage marshaling compacts the clip. Preserve the authored bytes
	// inside the existing PUT envelope instead.
	body := append([]byte(`{"clip":`), data...)
	body = append(body, []byte(`,"entry":`)...)
	body = append(body, entry...)
	return append(body, '}')
}

func companionStudioEntry(key string, data []byte) []byte {
	var doc struct {
		Dur   float64
		Loop  json.RawMessage
		Steps [][]json.RawMessage
	}
	_ = json.Unmarshal(data, &doc)
	duration, at := 0.0, 0.0
	var loopRange []float64
	if json.Unmarshal(doc.Loop, &loopRange) == nil && len(loopRange) == 2 {
		duration = loopRange[1]
	}
	for _, step := range doc.Steps {
		var op string
		_ = json.Unmarshal(step[0], &op)
		if op == "at" {
			_ = json.Unmarshal(step[1], &at)
		}
		var options struct{ Dur float64 }
		_ = json.Unmarshal(step[len(step)-1], &options)
		duration = max(duration, at+options.Dur)
	}
	if doc.Dur > 0 {
		duration = doc.Dur
	}
	entry := map[string]any{"key": key, "description": "", "expose": false, "loop": companionClipV2Loop(data)}
	// Sub-100ms/static clips use their native duration; the catalog's optional
	// duration_s has a legacy 100ms lower bound.
	if duration >= companionClipDurationMin {
		entry["duration_s"] = duration
	}
	raw, _ := json.Marshal(entry)
	return raw
}
