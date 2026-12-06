package wsdashboard

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func companionAssertLocalManifestFields(t *testing.T, effective, local []byte) {
	t.Helper()
	var got, want map[string]any
	if err := json.Unmarshal(effective, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(local, &want); err != nil {
		t.Fatal(err)
	}
	for key, value := range want {
		if !reflect.DeepEqual(got[key], value) {
			t.Fatalf("local field %s changed", key)
		}
	}
}

func TestCompanionBaseIntegrity(t *testing.T) {
	base := companionBase()
	if len(base.clips) != 25 || !base.scriptInfo.usable() || !base.scriptInfo.Inherited ||
		base.scriptDigest != companionScriptDigest(base.script) || len(base.baseDigest) != 64 {
		t.Fatalf("base integrity: clips=%d script=%+v", len(base.clips), base.scriptInfo)
	}
	entries := map[string]json.RawMessage{}
	for key, raw := range base.catalog.Sentinels {
		entries[key] = raw
	}
	for _, raw := range base.catalog.Actions {
		var entry struct{ Key string }
		if err := json.Unmarshal(raw, &entry); err != nil {
			t.Fatal(err)
		}
		if entries[entry.Key] != nil {
			t.Fatalf("duplicate %s", entry.Key)
		}
		entries[entry.Key] = raw
	}
	if len(entries) != len(base.clips) {
		t.Fatalf("catalog=%d files=%d", len(entries), len(base.clips))
	}
	for key, data := range base.clips {
		if _, err := validateCompanionClipV2(data, key); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		if entries[key] == nil {
			t.Fatalf("uncatalogued %s", key)
		}
		var entry struct {
			Duration float64 `json:"duration_s"`
			Loop     bool
		}
		var clip struct{ Dur float64 }
		if err := json.Unmarshal(entries[key], &entry); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &clip); err != nil {
			t.Fatal(err)
		}
		if entry.Duration != clip.Dur || entry.Loop != companionClipV2Loop(data) {
			t.Errorf("%s metadata duration=%g/%g loop=%v/%v", key, entry.Duration, clip.Dur, entry.Loop, companionClipV2Loop(data))
		}
		if bytes.Contains(data, []byte("\r")) {
			t.Errorf("%s CR line ending", key)
		}
	}
	if err := validateCompanionStateMachineScript(base.script); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(base.script, []byte("avatarsample_m2")) {
		t.Fatal("base assumes a pack ID")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable for script smoke")
	}
	// Import the actual embedded script and execute its v3 entry with a neutral
	// context. No timers, browser environment or external pack files are needed.
	smoke := "const m = await import('data:text/javascript;base64,'+Buffer.from(require('fs').readFileSync(0)).toString('base64')); if(typeof m.update !== 'function') throw Error('missing update'); const r=m.update(16,[],{}); if(!r || typeof r !== 'object') throw Error('invalid result');"
	cmd := exec.Command(node, "--input-type=commonjs", "-e", "(async()=>{"+smoke+"})().catch(e=>{console.error(e);process.exit(1)})")
	cmd.Stdin = bytes.NewReader(base.script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("JS smoke: %v %s", err, out)
	}
}

func companionBaseManifest(t *testing.T, raw []byte) companionBaseCatalog {
	t.Helper()
	var obj struct {
		Clips        companionBaseCatalog `json:"clips_v2"`
		StateMachine string
		Extension    json.RawMessage
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	if obj.StateMachine != companionStateMachineFile {
		t.Fatalf("stateMachine=%q", obj.StateMachine)
	}
	seen := map[string]bool{}
	for key := range obj.Clips.Sentinels {
		seen[key] = true
	}
	for _, raw := range obj.Clips.Actions {
		var entry struct{ Key string }
		_ = json.Unmarshal(raw, &entry)
		if seen[entry.Key] {
			t.Fatalf("duplicate effective key %s", entry.Key)
		}
		seen[entry.Key] = true
	}
	if len(seen) != 25 {
		t.Fatalf("effective catalog: %d keys", len(seen))
	}
	return obj.Clips
}

func TestCompanionBaseMinimalRuntimeAndWarmReads(t *testing.T) {
	f := newCompanionClipFixture(t, `,"extension":{"keep":true}`)
	pack := f.pack(t, companionClipTestPack)
	if sm := pack.info.StateMachine; sm == nil || !sm.Inherited || !sm.usable() || sm.Bytes == 0 {
		t.Fatalf("script=%+v", sm)
	}
	if len(pack.clips) != 0 || pack.assets[companionStateMachineFile] != nil ||
		bytes.Contains(pack.manifest, []byte("stateMachine")) || bytes.Contains(pack.manifest, []byte("clips_v2")) {
		t.Fatal("base leaked into local state")
	}
	ops := 0
	f.d.companionPacks.open = func(companionPackFile, string, bool) (companionPackFile, error) { ops++; return nil, os.ErrPermission }
	for _, endpoint := range []string{"pack.json", "state-machine", "clips-v2/laptop_swap.clip2.json"} {
		w := companionTestRequest(f.d, f.cookie, "GET", companionPacksRoute+"/studio/"+endpoint+"?rev="+pack.info.Rev, "")
		if w.Code != 200 || w.Header().Get("ETag") != `"`+pack.info.Rev+`"` {
			t.Fatalf("%s: %d %s", endpoint, w.Code, w.Body)
		}
		switch endpoint {
		case "pack.json":
			companionBaseManifest(t, w.Body.Bytes())
			if !bytes.Contains(w.Body.Bytes(), []byte("extension")) {
				t.Fatal("lost local extension")
			}
		case "state-machine":
			if !bytes.Equal(w.Body.Bytes(), companionBase().script) || w.Header().Get(companionScriptDigestHeader) != companionBase().scriptDigest {
				t.Fatal("wrong base script")
			}
		default:
			if !bytes.Equal(w.Body.Bytes(), companionBase().clips["laptop_swap"]) {
				t.Fatal("wrong base clip")
			}
		}
	}
	w := companionTestRequest(f.d, f.cookie, "GET", companionPacksRoute, "")
	var catalog companionCatalog
	if err := json.Unmarshal(w.Body.Bytes(), &catalog); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || len(catalog.Packs) != 1 || !catalog.Packs[0].StateMachine.Inherited {
		t.Fatalf("catalog: %d %s", w.Code, w.Body)
	}
	for _, endpoint := range []string{"state-machine", "clips-v2/idle.clip2.json", "pack.json"} {
		w := companionTestRequest(f.d, f.cookie, "GET", companionPacksRoute+"/unknown/"+endpoint, "")
		if w.Code != 404 {
			t.Fatalf("unknown %s: %d", endpoint, w.Code)
		}
	}
	if ops != 0 {
		t.Fatalf("warm reads: %d file operations", ops)
	}
	t.Logf("warm effective manifest, script, clip and catalog reads: %d file operations", ops)
}

func TestCompanionBaseClipCopyOnWriteAndRevert(t *testing.T) {
	for _, metadataOnly := range []bool{false, true} {
		t.Run(map[bool]string{false: "explicit base bytes", true: "metadata only"}[metadataOnly], func(t *testing.T) {
			f := newCompanionClipFixture(t, "")
			originalRev := f.rev(t)
			originalManifest := f.file(t, "pack.json")
			w := f.author("DELETE", companionTestClipV2Path("idle"), originalRev, nil)
			if w.Code != 404 || !bytes.Equal(originalManifest, f.file(t, "pack.json")) {
				t.Fatalf("inherited delete: %d %s", w.Code, w.Body)
			}
			clip := string(companionBase().clips["idle"])
			if metadataOnly {
				clip = ""
			}
			w = f.author("PUT", companionTestClipV2Path("idle"), originalRev, companionTestPutBody(clip, companionTestClipV2Entry("idle")))
			if w.Code != 200 {
				t.Fatalf("materialize: %d %s", w.Code, w.Body)
			}
			if !bytes.Equal(bytes.TrimSpace(f.file(t, companionClipV2File("idle"))), bytes.TrimSpace(companionBase().clips["idle"])) {
				t.Fatal("local override differs")
			}
			pack := f.d.companionPacks.reload(f.opts()).byID["studio"]
			if pack.info.Rev == originalRev || len(pack.clips) != 1 {
				t.Fatalf("local snapshot: %+v clips=%d", pack.info, len(pack.clips))
			}
			companionBaseManifest(t, pack.effectiveManifest)
			w = companionTestRequest(f.d, f.cookie, "GET", companionTestClipV2Path("coffee_sip.clip2.json"), "")
			if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), companionBase().clips["coffee_sip"]) {
				t.Fatal("selective fallback failed")
			}
			w = f.author("PUT", companionTestClipV2Path("idle"), originalRev, companionTestPutBody(clip, companionTestClipV2Entry("idle")))
			if w.Code != 412 {
				t.Fatalf("stale rev: %d %s", w.Code, w.Body)
			}
			beforeDelete := pack.info.Rev
			w = f.author("DELETE", companionTestClipV2Path("idle"), beforeDelete, nil)
			if w.Code != 200 {
				t.Fatalf("revert: %d %s", w.Code, w.Body)
			}
			f.absent(t, companionClipV2File("idle"))
			pack = f.d.companionPacks.reload(f.opts()).byID["studio"]
			if pack.info.Rev == beforeDelete || len(pack.clips) != 0 {
				t.Fatal("revert snapshot incorrect")
			}
			if data, ok := resolveEffectiveClipV2(pack, "idle"); !ok || !bytes.Equal(data, companionBase().clips["idle"]) {
				t.Fatal("revert did not inherit")
			}
		})
	}
}

func TestCompanionBaseLocalOverrideAndDependency(t *testing.T) {
	f := newCompanionClipFixture(t, `,"clips_v2":{"sentinels":{"idle":{"key":"idle"}}}`)
	local := []byte(companionTestClipV2("idle", `["bone","head",0,12,0]`))
	companionTestWriteFile(t, f.dir, companionClipV2File("idle"), local)
	pack := f.pack(t, "studio")
	data, ok := resolveEffectiveClipV2(pack, "idle")
	if !ok || !bytes.Equal(data, local) || len(pack.clips) != 1 {
		t.Fatal("local override lost")
	}
	companionBaseManifest(t, pack.effectiveManifest)
	companionTestClipV2Put(t, f, "custom", companionTestClipV2("custom", `["blend","coffee_sip"]`))
	pack = f.d.companionPacks.reload(f.opts()).byID["studio"]
	if len(pack.clips) != 2 || pack.catalog.v2.deps[companionClipV2File("custom")] == nil {
		t.Fatalf("base dependency closure: clips=%d warnings=%v", len(pack.clips), pack.info.ClipWarnings)
	}
	if _, ok := pack.clips[companionClipV2File("coffee_sip")]; ok {
		t.Fatal("inherited dependency materialized")
	}
	w := f.author("PUT", companionTestClipV2Path("idle"), pack.info.Rev, companionTestPutBody(string(local), companionTestClipV2Entry("idle")))
	if w.Code != 200 {
		t.Fatalf("local PUT: %d %s", w.Code, w.Body)
	}
	// A local disk edit must still conflict even when a base clip has this key.
	companionTestWriteFile(t, f.dir, companionClipV2File("idle"), []byte(companionTestClipV2("idle", `["bone","head",0,24,0]`)))
	w = f.author("PUT", companionTestClipV2Path("idle"), f.rev(t), companionTestPutBody(string(local), companionTestClipV2Entry("idle")))
	if w.Code != 409 {
		t.Fatalf("local drift: %d %s", w.Code, w.Body)
	}
}

func TestCompanionBaseCatalogCrossSectionDedup(t *testing.T) {
	var local companionBaseCatalog
	raw := `{"actions":[{"key":"idle","future":42}],"sentinels":{"coffee_sip":{"key":"coffee_sip"}}}`
	if err := json.Unmarshal([]byte(raw), &local); err != nil {
		t.Fatal(err)
	}
	merged := mergeCompanionBaseCatalog(local, companionBase().catalog)
	if merged.Sentinels["idle"] != nil || merged.Sentinels["coffee_sip"] == nil || !bytes.Contains(merged.Actions[0], []byte("future")) {
		t.Fatal("cross-section overrides lost")
	}
	for _, entry := range merged.Actions {
		if bytes.Contains(entry, []byte(`"key":"coffee_sip"`)) {
			t.Fatal("duplicate action")
		}
	}
}

func TestCompanionBaseStateMachineOverrideAndBrokenLocal(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	before := f.rev(t)
	w := companionSMPut(f, "studio", before, "text/javascript", []byte(companionSMTestScript))
	if w.Code != 200 {
		t.Fatalf("script COW: %d %s", w.Code, w.Body)
	}
	pack := f.d.companionPacks.reload(f.opts()).byID["studio"]
	if pack.info.StateMachine.Inherited || !pack.info.StateMachine.usable() || pack.info.Rev == before {
		t.Fatalf("local script: %+v", pack.info)
	}
	if !bytes.Contains(f.file(t, "pack.json"), []byte(`"stateMachine": "state-machine.js"`)) {
		t.Fatal("script declaration missing")
	}
	companionTestWriteFile(t, f.dir, companionStateMachineFile, []byte{'x', 0})
	pack = f.d.companionPacks.reload(f.opts()).byID["studio"]
	if pack.info.StateMachine.Inherited || pack.info.StateMachine.Error == "" {
		t.Fatalf("broken local masked: %+v", pack.info.StateMachine)
	}
	w = companionTestRequest(f.d, f.cookie, "GET", companionPacksRoute+"/studio/state-machine", "")
	if w.Code != 404 {
		t.Fatalf("broken local GET: %d", w.Code)
	}
	var obj map[string]json.RawMessage
	_ = json.Unmarshal(pack.effectiveManifest, &obj)
	if string(obj["stateMachine"]) != `"state-machine.js"` {
		t.Fatal("local declaration changed")
	}
}

func TestCompanionBaseSparseExportAndFork(t *testing.T) {
	for _, override := range []bool{false, true} {
		t.Run(map[bool]string{false: "minimal", true: "one override"}[override], func(t *testing.T) {
			f := newCompanionClipFixture(t, "")
			if override {
				companionTestClipV2Put(t, f, "idle", companionTestClipV2("idle", `["bone","head",0,2,0]`))
			}
			w := f.author("GET", companionPacksRoute+"/studio/export.zip", "", nil)
			if w.Code != 200 {
				t.Fatalf("export: %d %s", w.Code, w.Body)
			}
			archive, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
			if err != nil {
				t.Fatal(err)
			}
			clips := 0
			for _, file := range archive.File {
				if strings.HasSuffix(file.Name, "state-machine.js") {
					t.Fatal("export baked base script")
				}
				if strings.Contains(file.Name, "/clips-v2/") {
					clips++
				}
				if file.Name == "studio/pack.json" {
					r, err := file.Open()
					if err != nil {
						t.Fatal(err)
					}
					raw, err := io.ReadAll(r)
					_ = r.Close()
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.Equal(raw, f.file(t, "pack.json")) {
						t.Fatal("export changed local manifest")
					}
				}
			}
			want := 0
			if override {
				want = 1
			}
			if clips != want {
				t.Fatalf("export clips=%d want=%d", clips, want)
			}
			reloaded, err := companionPreparedExport(t, w.Body.Bytes(), "studio", companionCacheCap)
			if err != nil || reloaded == nil {
				t.Fatalf("sparse reinstall: %v", err)
			}
			companionBaseManifest(t, reloaded.effectiveManifest)
			w = f.author("POST", companionPacksRoute+"/studio/fork-local", "", nil)
			if w.Code != 200 {
				t.Fatalf("fork: %d %s", w.Code, w.Body)
			}
			fork := companionRouteDecode[companionForkResult](t, w)
			raw, err := os.ReadFile(filepath.Join(fork.Dir, "pack.json"))
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(raw, []byte("stateMachine")) || bytes.Contains(raw, []byte("coffee_sip")) {
				t.Fatal("fork expanded base manifest")
			}
			if _, err := os.Stat(filepath.Join(fork.Dir, "state-machine.js")); !os.IsNotExist(err) {
				t.Fatalf("fork script: %v", err)
			}
			files, err := filepath.Glob(filepath.Join(fork.Dir, "clips-v2", "*.clip2.json"))
			if err != nil || len(files) != want {
				t.Fatalf("fork clips=%v err=%v", files, err)
			}
		})
	}
}

func TestCompanionBaseBrokenLocalClipIsNotMasked(t *testing.T) {
	f := newCompanionClipFixture(t, `,"clips_v2":{"sentinels":{"idle":{"key":"idle"}}}`)
	companionTestWriteFile(t, f.dir, companionClipV2File("idle"), []byte("broken draft"))
	original := f.file(t, "pack.json")
	pack := f.pack(t, "studio")
	if _, ok := resolveEffectiveClipV2(pack, "idle"); ok {
		t.Fatal("broken local masked")
	}
	w := companionTestRequest(f.d, f.cookie, "GET", companionTestClipV2Path("idle.clip2.json"), "")
	if w.Code != 404 {
		t.Fatalf("broken local GET: %d", w.Code)
	}
	w = f.author("PUT", companionTestClipV2Path("idle"), f.rev(t), companionTestPutBody("", companionTestClipV2Entry("idle")))
	if w.Code != 400 || !bytes.Equal(original, f.file(t, "pack.json")) {
		t.Fatalf("broken metadata save: %d %s", w.Code, w.Body)
	}
	w = f.author("DELETE", companionTestClipV2Path("idle"), f.rev(t), nil)
	if w.Code != 200 {
		t.Fatalf("broken delete: %d %s", w.Code, w.Body)
	}
	if data, ok := resolveEffectiveClipV2(f.pack(t, "studio"), "idle"); !ok || !bytes.Equal(data, companionBase().clips["idle"]) {
		t.Fatal("delete did not restore base")
	}
}

func TestCompanionBasePreservesLegacyClipCollision(t *testing.T) {
	f := newCompanionClipFixture(t, `,"actions":[`+companionTestEntryJSON("coffee_sip", "clip", "Legacy", false, "")+`]`)
	legacy := []byte(companionTestClipJSON("coffee_sip", false, ""))
	companionTestWriteFile(t, f.dir, companionClipFile("coffee_sip", companionClipKindClip), legacy)
	companionTestClipV2Put(t, f, "custom", companionTestClipV2("custom", `["blend","coffee_sip"]`))
	pack := f.d.companionPacks.reload(f.opts()).byID["studio"]
	deps := pack.catalog.v2.deps[companionClipV2File("custom")]
	if len(deps) != 2 || !bytes.Equal(pack.clips[companionClipFile("coffee_sip", companionClipKindClip)], legacy) {
		t.Fatalf("legacy dependency lost: %v %v", deps, pack.info.ClipWarnings)
	}
	if _, ok := resolveEffectiveClipV2(pack, "coffee_sip"); ok {
		t.Fatal("legacy key shadowed by base")
	}
	var obj struct {
		Clips companionBaseCatalog `json:"clips_v2"`
	}
	if err := json.Unmarshal(pack.effectiveManifest, &obj); err != nil {
		t.Fatal(err)
	}
	for _, raw := range obj.Clips.Actions {
		var e struct{ Key string }
		_ = json.Unmarshal(raw, &e)
		if e.Key == "coffee_sip" {
			t.Fatal("legacy key shadowed in effective catalog")
		}
	}
}

func TestCompanionBasePreservesUncataloguedLegacyDependency(t *testing.T) {
	f := newCompanionClipFixture(t, `,"clips_v2":{"actions":[{"key":"custom"}]}`)
	companionTestWriteFile(t, f.dir, companionClipV2File("custom"), []byte(companionTestClipV2("custom", `["blend","coffee_sip"]`)))
	legacy := []byte(companionTestClipJSON("coffee_sip", false, ""))
	companionTestWriteFile(t, f.dir, companionClipFile("coffee_sip", companionClipKindClip), legacy)
	pack := f.pack(t, "studio")
	deps := pack.catalog.v2.deps[companionClipV2File("custom")]
	if len(deps) != 2 || !bytes.Equal(pack.clips[companionClipFile("coffee_sip", companionClipKindClip)], legacy) {
		t.Fatalf("uncatalogued legacy dependency lost: %v %v", deps, pack.info.ClipWarnings)
	}
	// Mutations must keep the same dependency, and disk drift must still refuse.
	companionTestClipV2Put(t, f, "other", companionTestClipV2("other", `["expr","happy",0.5]`))
	pack = f.d.companionPacks.reload(f.opts()).byID["studio"]
	if !bytes.Equal(pack.clips[companionClipFile("coffee_sip", companionClipKindClip)], legacy) {
		t.Fatal("rebuild lost legacy dependency")
	}
	companionTestWriteFile(t, f.dir, companionClipFile("coffee_sip", companionClipKindClip), []byte(companionTestClipJSON("coffee_sip", true, "")))
	w := f.author("PUT", companionTestClipV2Path("custom"), f.rev(t), companionTestPutBody(companionTestClipV2("custom", `["blend","coffee_sip"]`), companionTestClipV2Entry("custom")))
	if w.Code != 409 {
		t.Fatalf("uncatalogued dependency drift: %d %s", w.Code, w.Body)
	}
}

func TestCompanionBaseSparseDependencyWithoutLegacyDirectory(t *testing.T) {
	f := newCompanionClipFixture(t, `,"stateMachine":"","clips_v2":{"actions":[{"key":"custom"}]}`)
	companionTestWriteFile(t, f.dir, companionClipV2File("custom"), []byte(companionTestClipV2("custom", `["blend","coffee_sip"]`)))
	if _, err := os.Stat(filepath.Join(f.dir, "clips")); !os.IsNotExist(err) {
		t.Fatalf("fixture must lack clips/: %v", err)
	}
	pack := f.pack(t, "studio")
	if len(pack.clips) != 1 || len(pack.catalog.v2.deps[companionClipV2File("custom")]) != 1 {
		t.Fatalf("sparse inherited dependency: %v %v", pack.clips, pack.info.ClipWarnings)
	}
	if sm := pack.info.StateMachine; sm == nil || !sm.Inherited || !sm.usable() {
		t.Fatalf("empty declaration did not inherit: %+v", sm)
	}
	w := f.author("GET", companionPacksRoute+"/studio/export.zip", "", nil)
	if w.Code != 200 {
		t.Fatalf("sparse dependency export: %d %s", w.Code, w.Body)
	}
	if _, err := companionPreparedExport(t, w.Body.Bytes(), "studio", companionCacheCap); err != nil {
		t.Fatalf("sparse dependency reimport: %v", err)
	}
}

func TestCompanionBaseLegacy2DExclusionAndRevision(t *testing.T) {
	legacy := &companionPack{info: companionPackInfo{Schema: "ws-companion/v1"}, manifest: []byte(`{"schema":"ws-companion/v1"}`)}
	prepareCompanionEffective(legacy)
	if !bytes.Equal(legacy.manifest, legacy.effectiveManifest) || legacy.info.StateMachine != nil {
		t.Fatal("2D inherited")
	}
	if _, ok := resolveEffectiveClipV2(legacy, "idle"); ok {
		t.Fatal("2D inherited clip")
	}
	raw := []byte(`{"schema":"ws-companion-vrm/v1"}`)
	// Compare with an otherwise identical hash whose schema is absent: the base
	// digest must contribute to the revision for every VRM snapshot.
	pack := &companionPack{info: companionPackInfo{Schema: "ws-companion-vrm/v1"}, manifest: raw}
	prepareCompanionEffective(pack)
	oldHash := sha256.New()
	hashCompanionPart(oldHash, raw)
	if companionPackRevision(raw, nil, nil, nil) == hex.EncodeToString(oldHash.Sum(nil)[:16]) {
		t.Fatal("revision omitted base digest")
	}
	expected := sha256.New()
	hashCompanionPart(expected, raw)
	hashCompanionPart(expected, []byte(companionBase().baseDigest))
	if companionPackRevision(raw, nil, nil, nil) != hex.EncodeToString(expected.Sum(nil)[:16]) {
		t.Fatal("revision has wrong base digest")
	}
}
