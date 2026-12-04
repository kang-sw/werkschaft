package wsdashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func companionConvertPath(key string) string {
	return companionTestClipV2Path(key) + "/convert-v1"
}

func TestCompanionClipV2ConvertPreservesBackupAndCatalog(t *testing.T) {
	for _, key := range []string{"hello", "idle"} {
		t.Run(key, func(t *testing.T) {
			f := newCompanionClipFixture(t, "")
			entry := companionTestEntryJSON(key, "clip", "Wave hello", true, `,"expression":"happy","prop":"laptop","loop":true,"duration_s":2`)
			clip := companionTestClipJSON(key, true, "")
			f.put(t, key, clip, entry)
			legacy := companionClipFile(key, companionClipKindClip)
			before := f.file(t, legacy)
			seq, _, _ := f.d.companionStudioHub(companionClipTestPack).since(0)
			operations := map[string]int{}
			f.d.companionPacks.trace = func(op string) { operations[op]++ }
			w := f.author("POST", companionConvertPath(key), f.rev(t), nil)
			f.d.companionPacks.trace = nil
			if w.Code != 200 {
				t.Fatalf("convert: %d %s", w.Code, w.Body)
			}
			result := companionRouteDecode[companionClipResult](t, w)
			if !bytes.Equal(before, f.file(t, legacy)) {
				t.Fatal("conversion changed v1 bytes")
			}
			if operations["remove"] != 0 {
				t.Fatalf("conversion unlinked a file: %v", operations)
			}
			t.Logf("conversion file operations: %v", operations)
			data := f.file(t, companionClipV2File(key))
			if _, err := validateCompanionClipV2(data, key); err != nil {
				t.Fatal(err)
			}
			pack := f.pack(t, companionClipTestPack)
			if pack.info.Rev != result.Pack.Rev || pack.clips[legacy] != nil || pack.clips[companionClipV2File(key)] == nil {
				t.Fatalf("authoritative snapshot: %+v", pack.info)
			}
			obj, err := companionManifestObject(pack)
			if err != nil {
				t.Fatal(err)
			}
			if companionClipV1Declared(obj, key) {
				t.Fatal("legacy catalog entry survived")
			}
			v2, err := companionClipV2Object(obj)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := companionExistingEntry(v2, key)
			if err != nil {
				t.Fatal(err)
			}
			var got, want map[string]any
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(entry), &want); err != nil {
				t.Fatal(err)
			}
			delete(want, "kind")
			delete(want, "file")
			delete(want, "expose_to_agent")
			want["expose"] = true
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("metadata: got %v want %v", got, want)
			}
			_, records, _ := f.d.companionStudioHub(companionClipTestPack).since(seq)
			if len(records) != 1 || records[0].name != companionStudioClipUpdated {
				t.Fatalf("SSE: %+v", records)
			}
			var event companionStudioEvent
			if err := json.Unmarshal(records[0].data, &event); err != nil {
				t.Fatal(err)
			}
			if event.Source != "convert-v1" || event.Key != key || event.ETag != result.Pack.Rev || !companionSameJSON(event.Clip, data) {
				t.Fatalf("SSE: %+v", event)
			}
			// Reopening must neither reload the uncatalogued backup nor change revision.
			reopened := f.d.companionPacks.reload(f.opts()).byID[companionClipTestPack]
			if reopened.info.Rev != result.Pack.Rev || reopened.clips[legacy] != nil || len(reopened.info.ClipWarnings) != 0 {
				t.Fatalf("reopened: %+v", reopened.info)
			}
			seq, _, _ = f.d.companionStudioHub(companionClipTestPack).since(0)
			ops := 0
			f.d.companionPacks.trace = func(string) { ops++ }
			w = f.author("POST", companionConvertPath(key), f.rev(t), []byte("{}"))
			f.d.companionPacks.trace = nil
			if w.Code != 200 || !strings.Contains(w.Body.String(), `"warnings":[]`) || ops != 0 || f.rev(t) != result.Pack.Rev {
				t.Fatalf("idempotent: %d %s ops=%d", w.Code, w.Body, ops)
			}
			_, records, _ = f.d.companionStudioHub(companionClipTestPack).since(seq)
			if len(records) != 0 {
				t.Fatalf("idempotent SSE: %+v", records)
			}
			// A later PUT must accept the untouched backup, even after reload.
			replacement := companionTestClipV2(key, `["expr","happy",0.75]`)
			w = f.author("PUT", companionTestClipV2Path(key), f.rev(t), companionTestPutBody(replacement, string(raw)))
			if w.Code != 200 || !bytes.Equal(before, f.file(t, legacy)) {
				t.Fatalf("PUT with backup: %d %s", w.Code, w.Body)
			}
			w = f.author("POST", companionPacksRoute+"/studio/fork-local", "", nil)
			if w.Code != 200 {
				t.Fatalf("fork: %d %s", w.Code, w.Body)
			}
			fork := companionRouteDecode[companionForkResult](t, w)
			for name, want := range map[string][]byte{legacy: before, companionClipV2File(key): []byte(replacement)} {
				got, err := os.ReadFile(filepath.Join(fork.Dir, filepath.FromSlash(name)))
				if err != nil || !bytes.Equal(got, want) {
					t.Fatalf("fork %s: %s %v", name, got, err)
				}
			}
		})
	}
}

func TestCompanionClipV2ConvertWarningsAndMapping(t *testing.T) {
	const source = `{
  "schema":"ws-companion-clip/v1","key":"sample","duration_s":1.0004,"loop":true,"easing":"Mystery",
  "prop":{"id":"laptop","offset":[0.1,0.2,0.3],"tilt_deg":12},
  "keyframes":[
   {"t":0,"head":{"pitch_deg":10,"yaw_deg":20,"roll_deg":30,"lean_deg":40,"turn_deg":50},
    "expression":{"happy":0.6},
    "hands":{"left":{"ik":[0.2,-0.3,0.4],"pole":[-1,-1,0],"fingers":{"preset":"relaxed","curl":[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"thumb_opp":0.3,"spread":0.2}}},
    "target_attach":{"head":{"space":"free"},"gaze":{"space":"free"},"hand_l":{"space":"bone:chest","offset":[0.1,0,0],"weight":0.5}},
    "socket_handoff":{"prop":"laptop","to_socket":"desk"}},
   {"t":0.0004,"easing":"EASE-OUT","expression":{"angry":0.8},
    "target_attach":{"head":{"space":"camera"},"gaze":{"space":"prop:laptop#screen"},"hand_r":{"space":"prop:laptop#keyboard"}}},
   {"t":1.0004,"head":{"pitch_deg":0},"expression":{"happy":0}}
  ]}`
	out, warnings, err := convertCompanionClipV1([]byte(source), "sample")
	if err != nil {
		t.Fatal(err)
	}
	again, notes, err := convertCompanionClipV1([]byte(source), "sample")
	if err != nil || !bytes.Equal(out, again) || !reflect.DeepEqual(warnings, notes) {
		t.Fatal("non-deterministic conversion")
	}
	for _, channel := range []string{"hands.left.ik", "hands.left.pole", "prop.tilt_deg", "unknown easing", "sub-ms",
		"fingers.preset", "fingers.curl", "fingers.thumb_opp", "fingers.spread", "target_attach.head: omitted",
		"target_attach.gaze: omitted", "socket_handoff", "target_attach.hand_l", "target_attach.hand_r"} {
		if !strings.Contains(strings.Join(warnings, "\n"), channel) {
			t.Errorf("missing warning %s: %v", channel, warnings)
		}
	}
	var doc struct {
		Schema, Key string
		Dur         float64
		Loop        bool
		Steps       [][]json.RawMessage
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Schema != companionClipV2Schema || doc.Key != "sample" || doc.Dur != 1 || !doc.Loop {
		t.Fatalf("header: %+v", doc)
	}
	found := map[string]bool{}
	for _, step := range doc.Steps {
		var op string
		_ = json.Unmarshal(step[0], &op)
		found[op] = true
		if op == "pose" {
			var pose map[string][]float64
			if err := json.Unmarshal(step[1], &pose); err != nil {
				t.Fatal(err)
			}
			if pose["head"][0] != 0 {
				if !reflect.DeepEqual(pose["head"], []float64{6.2, 12.8, 19.5}) ||
					!reflect.DeepEqual(pose["spine"], []float64{18, 20, 0}) ||
					!reflect.DeepEqual(pose["chest"], []float64{14, 17.5, 0}) {
					t.Fatalf("solver axes: %v", pose)
				}
			}
		}
		if op == "ik" && bytes.Equal(step[1], []byte(`"hand_l"`)) {
			var opts map[string]json.RawMessage
			if err := json.Unmarshal(step[3], &opts); err != nil {
				t.Fatal(err)
			}
			var pole []any
			if err := json.Unmarshal(opts["pole"], &pole); err != nil || len(pole) != 5 || pole[0] != "rel" || pole[1] != "shoulder_l" {
				t.Fatalf("pole must be Point, got %s (%v)", opts["pole"], err)
			}
		}
	}
	for _, op := range []string{"pose", "expr", "ik", "look", "prop"} {
		if !found[op] {
			t.Errorf("missing cue %s", op)
		}
	}
	// The route must return converter warnings, not just the new catalog.
	f := newCompanionClipFixture(t, "")
	f.put(t, "sample", source, companionTestEntryJSON("sample", "clip", "Sample", false, ""))
	w := f.author("POST", companionConvertPath("sample"), f.rev(t), nil)
	if w.Code != 200 {
		t.Fatalf("convert warnings: %d %s", w.Code, w.Body)
	}
	result := companionRouteDecode[companionClipResult](t, w)
	if !reflect.DeepEqual(result.Warnings, warnings) {
		t.Fatalf("route warnings: %v want %v", result.Warnings, warnings)
	}
}

func TestCompanionClipV2ConvertRefusals(t *testing.T) {
	for _, test := range []struct {
		name   string
		setup  func(*testing.T, companionClipFixture)
		status int
	}{
		{"unknown", func(t *testing.T, f companionClipFixture) {}, 404},
		{"vrma", func(t *testing.T, f companionClipFixture) {
			w := f.author("POST", companionClipPath(companionClipTestPack, "import-vrma?key=hello"), f.rev(t), syntheticVRMAGLB())
			if w.Code != 200 {
				t.Fatalf("import: %d %s", w.Code, w.Body)
			}
		}, 400},
		{"unloaded", func(t *testing.T, f companionClipFixture) {
			f.put(t, "hello", companionTestClipJSON("hello", false, ""), companionTestEntryJSON("hello", "clip", "", false, ""))
			companionTestWriteFile(t, f.dir, "clips/hello.clip.json", []byte("corrupt"))
			f.d.companionPacks.reload(f.opts())
		}, 409},
		{"missing bytes", func(t *testing.T, f companionClipFixture) {
			f.put(t, "hello", companionTestClipJSON("hello", false, ""), companionTestEntryJSON("hello", "clip", "", false, ""))
			if err := os.Remove(filepath.Join(f.dir, "clips", "hello.clip.json")); err != nil {
				t.Fatal(err)
			}
			f.d.companionPacks.reload(f.opts())
		}, 409},
		{"dual catalogs", func(t *testing.T, f companionClipFixture) {
			f.put(t, "hello", companionTestClipJSON("hello", false, ""), companionTestEntryJSON("hello", "clip", "", false, ""))
			obj, err := companionManifestObject(f.pack(t, companionClipTestPack))
			if err != nil {
				t.Fatal(err)
			}
			obj.set("clips_v2", []byte(`{"actions":[{"key":"hello"}]}`))
			companionTestWriteFile(t, f.dir, "pack.json", companionEncodeManifest(obj))
			companionTestWriteFile(t, f.dir, companionClipV2File("hello"), []byte(companionTestClipV2("hello", `["expr","happy",0.5]`)))
			f.d.companionPacks.reload(f.opts())
		}, 409},
		{"draft", func(t *testing.T, f companionClipFixture) {
			f.put(t, "hello", companionTestClipJSON("hello", false, ""), companionTestEntryJSON("hello", "clip", "", false, ""))
			companionTestWriteFile(t, f.dir, companionClipV2File("hello"), []byte("draft"))
		}, 409},
		{"scanned draft", func(t *testing.T, f companionClipFixture) {
			f.put(t, "hello", companionTestClipJSON("hello", false, ""), companionTestEntryJSON("hello", "clip", "", false, ""))
			companionTestWriteFile(t, f.dir, companionClipV2File("hello"), []byte("draft"))
			f.d.companionPacks.reload(f.opts())
		}, 409},
		{"uncatalogued loaded dependency", func(t *testing.T, f companionClipFixture) {
			f.put(t, "hello", companionTestClipJSON("hello", false, ""), companionTestEntryJSON("hello", "clip", "", false, ""))
			obj, err := companionManifestObject(f.pack(t, companionClipTestPack))
			if err != nil {
				t.Fatal(err)
			}
			obj.set("clips_v2", []byte(`{"actions":[{"key":"root"}]}`))
			companionTestWriteFile(t, f.dir, "pack.json", companionEncodeManifest(obj))
			companionTestWriteFile(t, f.dir, companionClipV2File("hello"), []byte(companionTestClipV2("hello", `["expr","happy",0.5]`)))
			companionTestWriteFile(t, f.dir, companionClipV2File("root"), []byte(companionTestClipV2("root", `["blend","hello"]`)))
			pack := f.d.companionPacks.reload(f.opts()).byID[companionClipTestPack]
			if pack.clips[companionClipV2File("hello")] == nil {
				t.Fatal("dependency fixture did not load")
			}
		}, 409},
		{"clip drift", func(t *testing.T, f companionClipFixture) {
			f.put(t, "hello", companionTestClipJSON("hello", false, ""), companionTestEntryJSON("hello", "clip", "", false, ""))
			companionTestWriteFile(t, f.dir, "clips/hello.clip.json", []byte("drift"))
		}, 409},
		{"manifest drift", func(t *testing.T, f companionClipFixture) {
			f.put(t, "hello", companionTestClipJSON("hello", false, ""), companionTestEntryJSON("hello", "clip", "", false, ""))
			companionTestWriteFile(t, f.dir, "pack.json", append(f.file(t, "pack.json"), ' '))
		}, 409},
		{"vrma collision", func(t *testing.T, f companionClipFixture) {
			f.put(t, "hello", companionTestClipJSON("hello", false, ""), companionTestEntryJSON("hello", "clip", "", false, ""))
			companionTestWriteFile(t, f.dir, "clips/hello.vrma", syntheticVRMAGLB())
		}, 409},
		{"unloaded v2", func(t *testing.T, f companionClipFixture) {
			companionTestClipV2Put(t, f, "hello", companionTestClipV2("hello", `["expr","happy",0.5]`))
			companionTestWriteFile(t, f.dir, companionClipV2File("hello"), []byte("corrupt"))
			f.d.companionPacks.reload(f.opts())
		}, 409},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newCompanionClipFixture(t, "")
			test.setup(t, f)
			pack := f.pack(t, companionClipTestPack)
			before := f.file(t, "pack.json")
			seq, _, _ := f.d.companionStudioHub(companionClipTestPack).since(0)
			writes := 0
			f.d.companionPacks.trace = func(op string) {
				if op == "write" || op == "remove" || op == "mkdir" {
					writes++
				}
			}
			w := f.author("POST", companionConvertPath("hello"), pack.info.Rev, nil)
			f.d.companionPacks.trace = nil
			if w.Code != test.status {
				t.Fatalf("status=%d want=%d %s", w.Code, test.status, w.Body)
			}
			if writes != 0 || !bytes.Equal(before, f.file(t, "pack.json")) || f.pack(t, companionClipTestPack) != pack {
				t.Fatal("refusal changed pack")
			}
			_, records, _ := f.d.companionStudioHub(companionClipTestPack).since(seq)
			if len(records) != 0 {
				t.Fatal("refusal emitted SSE")
			}
		})
	}
}

func TestCompanionClipV2ConvertGateAndBody(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	f.put(t, "hello", companionTestClipJSON("hello", false, ""), companionTestEntryJSON("hello", "clip", "", false, ""))
	path, rev := companionConvertPath("hello"), f.rev(t)
	for _, tc := range []struct {
		method, path, rev, body string
		status                  int
	}{
		{"GET", path, rev, "", 405}, {"PUT", path, rev, "{}", 405}, {"DELETE", path, rev, "", 405},
		{"POST", path, "", "", 428}, {"POST", path, "*", "", 428},
		{"POST", path, "stale", "", 412},
		{"POST", companionConvertPath("..%2Ffoo"), rev, "", 400},
		{"POST", strings.Replace(path, "/studio/", "/missing/", 1), rev, "", 404},
		{"POST", strings.Replace(path, "/studio/", "/default/", 1), rev, "", 404},
		{"POST", path, rev, "null", 400}, {"POST", path, rev, "[]", 400},
		{"POST", path, rev, "{", 400}, {"POST", path, rev, `{"unexpected":true}`, 400},
		{"POST", path, rev, "{} {}", 400},
	} {
		w := f.author(tc.method, tc.path, tc.rev, []byte(tc.body))
		if w.Code != tc.status || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Errorf("%+v: %d %s headers=%v", tc, w.Code, w.Body, w.Header())
		}
		if tc.status == 405 && w.Header().Get("Allow") != "POST" {
			t.Error("missing Allow")
		}
		if tc.status == 412 && w.Header().Get("X-Companion-Current-Rev") != rev {
			t.Error("missing current revision")
		}
	}
	r := authRequest("POST", path, "")
	r.AddCookie(f.cookie)
	r.Header.Set("Origin", "http://evil.test")
	r.Header.Set("If-Match", rev)
	if w := authServe(f.d, r); w.Code != 403 {
		t.Fatalf("origin: %d %s", w.Code, w.Body)
	}
	token, err := f.d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	r = authRequest("POST", path, "")
	r.Host, r.RemoteAddr = "192.0.2.1:43210", "192.0.2.2:1234"
	r.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: token})
	r.Header.Set("Origin", "http://"+r.Host)
	r.Header.Set("If-Match", rev)
	if w := authServe(f.d, r); w.Code != 404 {
		t.Fatalf("LAN: %d %s", w.Code, w.Body)
	}
	w := f.author("POST", path, rev, []byte(" \n {} \t"))
	if w.Code != 200 {
		t.Fatalf("empty object: %d %s", w.Code, w.Body)
	}
}

func TestCompanionClipV2ConvertRollback(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	f.put(t, "hello", companionTestClipJSON("hello", false, ""), companionTestEntryJSON("hello", "clip", "", false, ""))
	pack := f.pack(t, companionClipTestPack)
	before := f.file(t, "clips/hello.clip.json")
	f.d.companionPacks.fault = func(op, name string) error {
		if op == "rename" && name == "pack.json" {
			return errors.New("injected publication failure")
		}
		return nil
	}
	w := f.author("POST", companionConvertPath("hello"), pack.info.Rev, nil)
	f.d.companionPacks.fault = nil
	if w.Code != 500 {
		t.Fatalf("rollback: %d %s", w.Code, w.Body)
	}
	if !bytes.Equal(before, f.file(t, "clips/hello.clip.json")) || f.pack(t, companionClipTestPack) != pack {
		t.Fatal("rollback changed backup or snapshot")
	}
	f.absent(t, companionClipV2File("hello"))
}

func TestCompanionClipV2ConvertRuntime(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is required for the v2 runtime integration")
	}
	source := []byte(`{"schema":"ws-companion-clip/v1","key":"sample","duration_s":1,"easing":"linear","keyframes":[
 {"t":0,"label":"start","head":{"yaw_deg":0},"expression":{"happy":0}},
 {"t":1,"label":"finish","head":{"yaw_deg":40},"expression":{"happy":1}}]}`)
	out, _, err := convertCompanionClipV1(source, "sample")
	if err != nil {
		t.Fatal(err)
	}
	// Load and sample the actual engine, rather than mirroring cue semantics in Go.
	script := `
 import assert from "node:assert/strict";
 import { readFileSync } from "node:fs";
 import { resolve } from "node:path";
 import { pathToFileURL } from "node:url";
 const base=resolve("../../frontend/src/lib/companion-clip-v2");
 const load=async name=>import(pathToFileURL(resolve(base,name)).href);
 const {loadClipClosure}=await load("closure.ts");
 const {compileClosure}=await load("compile.ts");
 const {createPlayback}=await load("playback.ts");
 const {sampleTrack}=await load("track.ts");
 const {eulerXYZ}=await load("math.ts");
 const raw=readFileSync(0,"utf8");
 const program=compileClosure(await loadClipClosure("sample",source=>source==="v2"?raw:undefined));
 const playback=createPlayback(program);
 for(const [time,yaw,happy] of [[0,0,0],[0.5005,12.8,0.5],[1,25.6,1]]){
  const frame=playback.eval(time,{anchor:()=>undefined},{scrub:true});
  const channels=frame.sources[0].tracks.map(track=>sampleTrack(track,{}));
  const head=channels.find(channel=>channel?.kind==="bone"&&channel.name==="head");
  const expr=channels.find(channel=>channel?.kind==="expr"&&channel.name==="happy");
  const want=eulerXYZ([0,yaw,0]);
  head.rotation.forEach((value,index)=>assert.ok(Math.abs(value-want[index])<1e-8));
  assert.ok(Math.abs(expr.amount-happy)<1e-8);
 }
 assert.deepEqual(program.clips.get("sample").marks,[{tick:0,name:"start"},{tick:1000,name:"finish"}]);
 `
	cmd := exec.Command(node, "--input-type=module", "-e", script)
	cmd.Stdin = bytes.NewReader(out)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("v2 runtime: %v\n%s", err, output)
	}
}

func TestCompanionClipV2ConvertRoundedFrameBoundaries(t *testing.T) {
	for _, end := range []bool{false, true} {
		frames := []map[string]any{}
		for i := 0; i < 32; i++ {
			at := float64(i) / 100000
			if end {
				at = 0.1 - float64(32-i)/100000
			}
			frames = append(frames, map[string]any{"t": at, "head": map[string]any{"yaw_deg": i}})
		}
		raw, _ := json.Marshal(map[string]any{"schema": companionClipSchema, "key": "sample", "duration_s": 0.1, "loop": true, "keyframes": frames})
		if _, warnings, err := convertCompanionClipV1(raw, "sample"); err != nil || len(warnings) == 0 {
			t.Fatalf("end=%v: %v %v", end, err, warnings)
		}
	}
}

func TestCompanionClipV2ConvertEmptyWarningsAndPackRefusals(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	clip := `{"schema":"ws-companion-clip/v1","key":"hello","duration_s":1,"keyframes":[{"t":0}]}`
	f.put(t, "hello", clip, companionTestEntryJSON("hello", "clip", "", false, ""))
	pack := f.pack(t, companionClipTestPack)
	for _, kind := range []string{"non-local", "non-VRM", "remote origin"} {
		t.Run(kind, func(t *testing.T) {
			changed := *pack
			switch kind {
			case "non-local":
				changed.info.Source = "builtin"
			case "non-VRM":
				changed.info.Schema = "unsupported"
			case "remote origin":
				changed.info.Origin = &companionSidecar{Kind: "git"}
			}
			f.d.companionPacks.active.Store(f.d.companionPacks.active.Load().replace(&changed))
			t.Cleanup(func() { f.d.companionPacks.active.Store(f.d.companionPacks.active.Load().replace(pack)) })
			w := f.author("POST", companionConvertPath("hello"), pack.info.Rev, nil)
			if w.Code != 409 {
				t.Fatalf("%s: %d %s", kind, w.Code, w.Body)
			}
		})
	}
	w := f.author("POST", companionConvertPath("hello"), pack.info.Rev, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"warnings":[]`) {
		t.Fatalf("empty warnings: %d %s", w.Code, w.Body)
	}
}
