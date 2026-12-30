package wsdashboard

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io/fs"
	"strings"
	"sync"
)

// Type 5 blobs: the embedded base is immutable; only pack-local overrides
// are persisted. Warm readers use precomputed snapshots without file I/O.
//
//go:embed assets/companion/default-pack
var companionDefaultAssets embed.FS

type companionBaseCatalog struct {
	Actions   []json.RawMessage          `json:"actions"`
	Sentinels map[string]json.RawMessage `json:"sentinels"`
}

type companionDefaultBase struct {
	catalog      companionBaseCatalog
	clips        map[string][]byte
	script       []byte
	scriptDigest string
	scriptInfo   companionStateMachineInfo
	baseDigest   string
}

var errCompanionClipUntracked = errors.New("clip is not covered by the pack revision")

var companionBaseOnce sync.Once
var companionBaseValue *companionDefaultBase

func companionBase() *companionDefaultBase {
	companionBaseOnce.Do(func() {
		const root = "assets/companion/default-pack/"
		mustRead := func(name string) []byte {
			data, err := companionDefaultAssets.ReadFile(root + name)
			if err != nil {
				panic(err)
			}
			return data
		}
		catalog := mustRead("catalog.json")
		var manifest struct {
			StateMachine string               `json:"stateMachine"`
			Clips        companionBaseCatalog `json:"clips_v2"`
		}
		if err := json.Unmarshal(catalog, &manifest); err != nil {
			panic(err)
		}
		base := &companionDefaultBase{catalog: manifest.Clips, clips: map[string][]byte{}, script: mustRead(manifest.StateMachine)}
		if err := validateCompanionStateMachineScript(base.script); err != nil {
			panic(err)
		}
		base.scriptInfo = companionStateMachineInfo{Path: manifest.StateMachine, Bytes: len(base.script), Inherited: true}
		base.scriptDigest = companionScriptDigest(base.script)
		digest := sha256.New()
		hashCompanionPart(digest, catalog)
		hashCompanionPart(digest, base.script)
		entries, err := companionDefaultAssets.ReadDir(root + "clips-v2")
		if err != nil {
			panic(err)
		}
		// embed.FS.ReadDir returns names in sorted order.
		for _, entry := range entries {
			key := strings.TrimSuffix(entry.Name(), companionClipV2Ext)
			data := mustRead("clips-v2/" + entry.Name())
			if _, err := validateCompanionClipV2(data, key); err != nil {
				panic(fmt.Errorf("embedded companion clip %s: %w", key, err))
			}
			base.clips[key] = data
			hashCompanionPart(digest, []byte(entry.Name()))
			hashCompanionPart(digest, data)
		}
		base.baseDigest = hex.EncodeToString(digest.Sum(nil))
		companionBaseValue = base
	})
	return companionBaseValue
}

func companionInheritsBase(pack *companionPack) bool {
	return pack != nil && pack.info.Schema == "ws-companion-vrm/v1"
}

// Local actions retain their order, then non-overridden base actions follow.
// Local sentinels win over actions of the same key. Both local sections suppress
// the matching base key across sections. Unknown local entry fields survive.
func mergeCompanionBaseCatalog(local, base companionBaseCatalog) companionBaseCatalog {
	merged := companionBaseCatalog{Actions: []json.RawMessage{}, Sentinels: map[string]json.RawMessage{}}
	seen := map[string]bool{}
	for _, key := range sortedCompanionKeys(local.Sentinels) {
		merged.Sentinels[key] = local.Sentinels[key]
		seen[key] = true
	}
	add := func(items []json.RawMessage) {
		for _, raw := range items {
			var entry struct {
				Key string `json:"key"`
			}
			if json.Unmarshal(raw, &entry) == nil && entry.Key != "" && !seen[entry.Key] {
				seen[entry.Key] = true
				merged.Actions = append(merged.Actions, raw)
			}
		}
	}
	add(local.Actions)
	add(base.Actions)
	for _, key := range sortedCompanionKeys(base.Sentinels) {
		if !seen[key] {
			merged.Sentinels[key] = base.Sentinels[key]
			seen[key] = true
		}
	}
	return merged
}

// prepareCompanionEffective is called only while building an unpublished pack.
// manifest/assets/clips/catalog continue describing physical local content.
func prepareCompanionEffective(pack *companionPack) {
	defer normalizeCompanionCosmetics(pack)
	pack.effectiveManifest = pack.manifest
	if !companionInheritsBase(pack) {
		return
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(pack.manifest, &obj); err != nil {
		return
	}
	base := companionBase()
	var name string
	_ = json.Unmarshal(obj["stateMachine"], &name)
	if name == "" {
		obj["stateMachine"], _ = json.Marshal(base.scriptInfo.Path)
		info := base.scriptInfo
		pack.info.StateMachine = &info
	}
	var local companionBaseCatalog
	_ = json.Unmarshal(obj[companionClipV2Field], &local)
	inherited := companionBaseCatalog{Actions: []json.RawMessage{}, Sentinels: map[string]json.RawMessage{}}
	for _, raw := range base.catalog.Actions {
		var entry struct{ Key string }
		_ = json.Unmarshal(raw, &entry)
		if !companionLegacyOwnsClip(pack, entry.Key) {
			inherited.Actions = append(inherited.Actions, raw)
		}
	}
	for key, raw := range base.catalog.Sentinels {
		if !companionLegacyOwnsClip(pack, key) {
			inherited.Sentinels[key] = raw
		}
	}
	obj[companionClipV2Field], _ = json.Marshal(mergeCompanionBaseCatalog(local, inherited))
	pack.effectiveManifest, _ = json.Marshal(obj)
}

func hashCompanionBaseRevision(h hash.Hash, raw []byte) {
	var manifest struct {
		Schema string `json:"schema"`
	}
	if json.Unmarshal(raw, &manifest) == nil && manifest.Schema == "ws-companion-vrm/v1" {
		hashCompanionPart(h, []byte(companionBase().baseDigest))
	}
}

func companionServedScriptDigest(pack *companionPack, data []byte) string {
	if pack.info.StateMachine != nil && pack.info.StateMachine.Inherited && companionInheritsBase(pack) {
		return companionBase().scriptDigest
	}
	if pack.fileMeta != nil && pack.info.StateMachine != nil {
		if m, ok := pack.fileMeta[pack.info.StateMachine.Path]; ok {
			return hex.EncodeToString(m.digest[:])
		}
	}
	return companionScriptDigest(data)
}

func resolveEffectiveClipV2(pack *companionPack, key string) ([]byte, bool) {
	if pack == nil {
		return nil, false
	}
	if pack.hasClip(companionClipV2File(key)) {
		data, err := pack.fileBytes(companionClipV2File(key), false)
		return data, err == nil
	}
	if companionInheritsBase(pack) && !companionLocalOwnsClip(pack, key) {
		data, ok := companionBase().clips[key]
		return data, ok
	}
	return nil, false
}

func companionLegacyOwnsClip(pack *companionPack, key string) bool {
	if pack.hasClip(companionClipFile(key, companionClipKindClip)) ||
		pack.hasClip(companionClipFile(key, companionClipKindVRMA)) {
		return true
	}
	if pack.catalog == nil {
		return false
	}
	if _, ok := pack.catalog.sentinels[key]; ok {
		return true
	}
	for _, entry := range pack.catalog.actions {
		if entry.Key == key {
			return true
		}
	}
	return false
}

func companionLocalOwnsClip(pack *companionPack, key string) bool {
	return (pack.catalog != nil && pack.catalog.v2.owns(key)) || companionLegacyOwnsClip(pack, key)
}

// A locally owned key is resolved locally even when broken; inheritance never
// hides diagnostics for authored roots or dependencies.
func resolveCompanionPackClipV2(pack *companionPack, ref string, std map[string][]byte, read func(string) ([]byte, error)) (companionClipV2Source, error) {
	if !strings.HasPrefix(ref, "std:") && !companionLocalOwnsClip(pack, ref) && companionInheritsBase(pack) {
		if data, ok := companionBase().clips[ref]; ok {
			// Older packs may use uncatalogued v1 files as blend dependencies.
			// Probe through the load/rebuild reader, never on a warm HTTP read.
			local, err := resolveCompanionClipV2(ref, pack.catalog.v2.owns, std, read)
			if err == nil {
				return local, nil
			}
			if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, errCompanionClipUntracked) {
				return local, err
			}
			checked, err := validateCompanionClipV2(data, ref)
			return companionClipV2Source{data: data, refs: checked.Refs, warnings: checked.Warnings}, err
		}
	}
	return resolveCompanionClipV2(ref, pack.catalog.v2.owns, std, read)
}
