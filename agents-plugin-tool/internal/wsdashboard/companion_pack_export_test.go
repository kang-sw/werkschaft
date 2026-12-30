package wsdashboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func companionExportRequest(f companionRouteFixture, method, id, endpoint string) *httptest.ResponseRecorder {
	return f.author(method, companionPacksRoute+"/"+id+"/"+endpoint, "", nil)
}

func companionExportFixture(t *testing.T, extra string, files map[string][]byte) companionRouteFixture {
	t.Helper()
	f := newCompanionRouteFixture(t)
	dir := companionTestVRMPack(t, f.home, "rich", companionTestVRMManifest("rich", "model.vrm", extra), syntheticVRM1GLB(), nil)
	for name, data := range files {
		target := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func companionRichExportFixture(t *testing.T) companionRouteFixture {
	return companionExportFixture(t, `,"thumbnail":"thumb.png","stateMachine":"state-machine.js",
        "clips_v2":{"actions":[{"key":"hello"}],"sentinels":{"idle":{}}},
        "actions":[{"key":"old","kind":"clip","file":"clips/old.clip.json"},{"key":"motion","kind":"vrma","file":"clips/motion.vrma"}],
        "calibration":{"props":{"smartphone":{"scale":1},"laptop":{"offset":[0,0,0]}},"badge":{"enabled":true}}`,
		map[string][]byte{
			"thumb.png":                  companionTestPNG(t, 2, 2),
			"state-machine.js":           []byte(companionSMTestScript),
			"clips-v2/hello.clip2.json":  []byte(companionTestClipV2("hello", `["blend","helper"]`)),
			"clips-v2/helper.clip2.json": []byte(companionTestClipV2("helper", `["expr","happy",0.5]`)),
			"clips-v2/idle.clip2.json":   []byte(companionTestClipV2("idle", `["expr","happy",0.2]`)),
			"clips/old.clip.json":        []byte(companionTestClipJSON("old", false, "")),
			"clips/motion.vrma":          syntheticVRMAGLB(),
		})
}

func companionPreparedExport(t *testing.T, body []byte, id string, budget int) (*companionPack, error) {
	t.Helper()
	a, err := openCompanionArchive(body, newCompanionInflate())
	if err != nil {
		return nil, err
	}
	market, err := a.marketplace()
	if err != nil {
		return nil, err
	}
	if len(market.Packs) != 1 || market.Packs[0].Err != nil {
		return nil, fmt.Errorf("market: %+v", market)
	}
	files, err := a.pack(id, id+"/")
	if err != nil {
		return nil, err
	}
	return a.prepare(id, files, budget)
}

func TestCompanionExportMemoryAndRoundTrip(t *testing.T) {
	f := companionRichExportFixture(t)
	pack := f.d.companionPacks.snapshot(f.d.companionOptions()).byID["rich"]
	if pack == nil {
		t.Fatal("rich pack did not load")
	}
	ops := 0
	f.d.companionPacks.trace = func(string) { ops++ }
	f.d.companionPacks.open = func(companionPackFile, string, bool) (companionPackFile, error) {
		ops++
		return nil, fmt.Errorf("warm export touched disk")
	}
	w := companionExportRequest(f, "GET", "rich", "export-check")
	check := companionRouteDecode[companionExportCheck](t, w)
	if w.Code != 200 || !check.Ready || !check.Model.OK || check.Model.VRMVersion != "1.0" ||
		check.ClipsV2.Count != 2 || !reflect.DeepEqual(check.ClipsV2.Keys, []string{"hello", "idle"}) ||
		!reflect.DeepEqual(check.Calibration.Props, []string{"laptop", "smartphone"}) || !check.Calibration.Present ||
		!check.StateMachine.Present || check.StateMachine.Bytes == 0 ||
		!reflect.DeepEqual(check.LegacyV1.DeclaredKeys, []string{"motion", "old"}) {
		t.Fatalf("check: %d %s", w.Code, w.Body)
	}
	if ops != 0 {
		t.Fatalf("metadata export-check performed %d file operations", ops)
	}
	f.d.companionPacks.open = func(parent companionPackFile, name string, directory bool) (companionPackFile, error) {
		ops++
		return openCompanionPackEntry(parent, name, directory)
	}
	z := companionExportRequest(f, "GET", "rich", "export.zip")
	again := companionExportRequest(f, "GET", "rich", "export.zip")
	if z.Code != 200 || !bytes.Equal(z.Body.Bytes(), again.Body.Bytes()) {
		t.Fatalf("zip: %d %s", z.Code, z.Body)
	}
	for _, endpoint := range []string{"export-check", "export.zip"} {
		get := companionExportRequest(f, "GET", "rich", endpoint)
		head := companionExportRequest(f, "HEAD", "rich", endpoint)
		if head.Code != get.Code || head.Body.Len() != 0 || !reflect.DeepEqual(get.Header(), head.Header()) {
			t.Fatalf("HEAD %s: %d headers=%v body=%s; GET=%v", endpoint, head.Code, head.Header(), head.Body, get.Header())
		}
	}
	if ops == 0 {
		t.Fatal("byte exports did not verify files")
	}
	t.Logf("metadata export-check: zero operations; verified export.zip GET/HEAD: %d hook operations", ops)
	f.d.companionPacks.trace, f.d.companionPacks.open = nil, nil
	if z.Header().Get("Content-Type") != "application/zip" ||
		z.Header().Get("Content-Disposition") != `attachment; filename="rich.zip"` ||
		z.Header().Get("Cache-Control") != "private, no-store" || z.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers: %v", z.Header())
	}
	pack, err := pack.hydrate(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := companionPreparedExport(t, z.Body.Bytes(), "rich", companionCacheCap)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(prepared.clips, pack.clips) || !reflect.DeepEqual(prepared.assets, pack.assets) || !bytes.Equal(prepared.manifest, pack.manifest) {
		t.Fatal("archive preparation changed pack bytes")
	}
	// A fresh destination has no colliding source ID. Validate is a dry run,
	// then import exercises writeStaged, swapIn and a disk-backed reload.
	destination := newCompanionRouteFixture(t)
	for _, route := range []string{"/validate", "/import?id=rich"} {
		response := destination.post(companionPacksRoute+route, z.Body.Bytes())
		result := companionRouteDecode[companionInstallResult](t, response)
		p := companionListed(result, "rich")
		if response.Code != 200 || p == nil || p.Error != nil || (strings.HasPrefix(route, "/import") && !p.Installed) {
			t.Fatalf("%s: %d %s", route, response.Code, response.Body)
		}
		if route == "/validate" {
			if _, err := os.Stat(destination.packDir("rich")); !os.IsNotExist(err) {
				t.Fatalf("dry run wrote pack: %v", err)
			}
		}
	}
	loaded := destination.d.companionPacks.reload(destination.d.companionOptions()).byID["rich"]
	if loaded != nil {
		loaded, err = loaded.hydrate(false, nil)
		if err != nil {
			t.Fatal(err)
		}
	}
	if loaded == nil || !checkCompanionExport(loaded).Ready || !reflect.DeepEqual(loaded.clips, pack.clips) ||
		!reflect.DeepEqual(loaded.assets, pack.assets) || loaded.info.Rev != pack.info.Rev || loaded.vrmVersion != pack.vrmVersion {
		t.Fatal("installed pack failed to reload intact")
	}
	if _, err := companionPreparedExport(t, z.Body.Bytes(), "rich", pack.size-1); err == nil {
		t.Fatal("archive ignored cache budget")
	}
}

func TestCompanionExportFailClosed(t *testing.T) {
	cases := []struct {
		name, extra string
		files       map[string][]byte
	}{
		{"missing-v2", `,"clips_v2":{"actions":[{"key":"hello"}]}`, nil},
		{"invalid-v2", `,"clips_v2":{"actions":[{"key":"hello"}]}`, map[string][]byte{"clips-v2/hello.clip2.json": []byte("{}")}},
		{"dependency", `,"clips_v2":{"actions":[{"key":"hello"}]}`, map[string][]byte{"clips-v2/hello.clip2.json": []byte(companionTestClipV2("hello", `["blend","missing"]`))}},
		{"missing-v1", `,"actions":[{"key":"hello","kind":"clip","file":"clips/hello.clip.json"}]`, nil},
		{"invalid-v1", `,"actions":[{"key":"hello","kind":"clip","file":"clips/hello.clip.json"}]`, map[string][]byte{"clips/hello.clip.json": []byte("{}")}},
		{"missing-sm", `,"stateMachine":"state-machine.js"`, nil},
		{"invalid-sm", `,"stateMachine":"state-machine.js"`, map[string][]byte{"state-machine.js": {0}}},
		{"dropped-v2", `,"clips_v2":{"actions":[{"key":"hello","file":"bad"}]}`, nil},
		{"dropped-v1", `,"actions":[{"key":"hello","kind":"bad"}]`, nil},
		{"shadowed", `,"actions":[{"key":"hello","kind":"clip","file":"clips/hello.clip.json"}],"clips_v2":{"actions":[{"key":"hello"}]}`, map[string][]byte{
			"clips/hello.clip.json":     []byte(companionTestClipJSON("hello", false, "")),
			"clips-v2/hello.clip2.json": []byte(companionTestClipV2("hello", `["expr","happy",0.5]`)),
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := companionExportFixture(t, tc.extra, tc.files)
			w := companionExportRequest(f, "GET", "rich", "export-check")
			c := companionRouteDecode[companionExportCheck](t, w)
			if w.Code != 200 || c.Ready || len(c.Warnings) == 0 {
				t.Fatalf("check: %d %s", w.Code, w.Body)
			}
			if strings.Contains(tc.name, "v2") || tc.name == "dependency" {
				if len(c.ClipsV2.Warnings) == 0 {
					t.Fatalf("missing v2 warning: %s", w.Body)
				}
			}
			for _, method := range []string{"GET", "HEAD"} {
				z := companionExportRequest(f, method, "rich", "export.zip")
				if z.Code != 409 || (method == "HEAD" && z.Body.Len() != 0) {
					t.Fatalf("%s: %d %s", method, z.Code, z.Body)
				}
			}
		})
	}
}

func TestCompanionExportVersionAndEmptyArrays(t *testing.T) {
	for _, tc := range []struct{ manifest, origin, want string }{
		{"2.3.4", "5.6.7", "2.3.4"}, {" 2.3.4 ", "5.6.7", "2.3.4"},
		{"", "5.6.7", "5.6.7"}, {"", "", "1.0.0"}, {strings.Repeat("x", 33), "5.6.7", "5.6.7"},
		{"bad\nvalue", "bad\nvalue", "1.0.0"},
	} {
		t.Run(tc.manifest+"/"+tc.origin, func(t *testing.T) {
			version, _ := json.Marshal(tc.manifest)
			sidecar, _ := json.Marshal(companionSidecar{Kind: "local", Source: "fixture", Version: tc.origin})
			f := companionExportFixture(t, `,"version":`+string(version), map[string][]byte{companionSidecarName: sidecar})
			c := companionExportRequest(f, "GET", "rich", "export-check")
			if strings.Contains(c.Body.String(), "null") {
				t.Fatalf("nil slice: %s", c.Body)
			}
			z := companionExportRequest(f, "GET", "rich", "export.zip")
			a, err := openCompanionArchive(z.Body.Bytes(), newCompanionInflate())
			if err != nil {
				t.Fatal(err)
			}
			m, err := a.marketplace()
			if err != nil || len(m.Packs) != 1 || m.Packs[0].Err != nil || m.Packs[0].Version != tc.want {
				t.Fatalf("market: %+v %v", m, err)
			}
		})
	}
}

func TestCompanionExportConvertedBackupExclusion(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	f.put(t, "hello", companionTestClipJSON("hello", false, ""), companionTestEntryJSON("hello", "clip", "hello", true, ""))
	if w := f.author("POST", companionConvertPath("hello"), f.rev(t), nil); w.Code != 200 {
		t.Fatalf("convert: %d %s", w.Code, w.Body)
	}
	for _, name := range []string{companionSidecarName, ".ws-companion-origin.json"} {
		if err := os.WriteFile(filepath.Join(f.dir, name), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f.d.companionPacks.reload(f.opts())
	ops := 0
	f.d.companionPacks.open = func(companionPackFile, string, bool) (companionPackFile, error) { ops++; return nil, os.ErrNotExist }
	f.d.companionPacks.trace = func(string) { ops++ }
	w := companionExportRequest(f.companionRouteFixture, "GET", companionClipTestPack, "export-check")
	c := companionRouteDecode[companionExportCheck](t, w)
	if ops != 0 {
		t.Fatalf("metadata export-check performed %d operations", ops)
	}
	f.d.companionPacks.open = func(parent companionPackFile, name string, directory bool) (companionPackFile, error) {
		ops++
		return openCompanionPackEntry(parent, name, directory)
	}
	z := companionExportRequest(f.companionRouteFixture, "GET", companionClipTestPack, "export.zip")
	if !c.Ready || len(c.LegacyV1.DeclaredKeys) != 0 || ops == 0 || z.Code != 200 {
		t.Fatalf("check=%s zip=%d fsops=%d", w.Body, z.Code, ops)
	}
	a, err := openCompanionArchive(z.Body.Bytes(), newCompanionInflate())
	if err != nil {
		t.Fatal(err)
	}
	for name := range a.files {
		if strings.Contains(name, "clips/hello.clip.json") || strings.Contains(name, companionSidecarName) || strings.Contains(name, ".ws-companion-origin.json") {
			t.Fatalf("backup/provenance leaked: %s", name)
		}
	}
	if a.files["studio/clips-v2/hello.clip2.json"] == nil {
		t.Fatal("converted clip missing")
	}
	f.d.companionPacks.open, f.d.companionPacks.trace = nil, nil
	if _, err := companionPreparedExport(t, z.Body.Bytes(), "studio", companionCacheCap); err != nil {
		t.Fatal(err)
	}
}

func TestCompanionExportArchiveSecurity(t *testing.T) {
	base := []companionZipEntry{
		{name: "marketplace.json", data: []byte(`{"schema":"ws-companion-marketplace/v1","name":"Test","packs":[{"id":"rich","name":"Rich","version":"1.0.0","path":"rich"}]}`)},
		{name: "rich/pack.json", data: companionTestVRMManifest("rich", "model.vrm", "")},
		{name: "rich/model.vrm", data: syntheticVRM1GLB()},
	}
	for _, tc := range []struct {
		name, want string
		entries    []companionZipEntry
	}{
		{"deep", "nested directories", []companionZipEntry{{name: "rich/clips-v2/sub/hello.clip2.json", data: []byte("{}")}}},
		{"arbitrary", "nested directories", []companionZipEntry{{name: "rich/extra/foo.txt", data: []byte("x")}}},
		{"extension", "nested directories", []companionZipEntry{{name: "rich/clips-v2/evil.js", data: []byte("x")}}},
		{"legacy-extension", "nested directories", []companionZipEntry{{name: "rich/clips/evil.txt", data: []byte("x")}}},
		{"backup", "file is not referenced by pack.json", []companionZipEntry{{name: "rich/clips/backup.clip.json", data: []byte("{}")}}},
		{"orphan", "file is not referenced by pack.json", []companionZipEntry{{name: "rich/clips-v2/orphan.clip2.json", data: []byte("{}")}}},
		{"symlink", "symbolic links", []companionZipEntry{{name: "rich/clips-v2/hello.clip2.json", data: []byte("other"), mode: fs.ModeSymlink | 0o777}}},
		{"case", "differ only by case", []companionZipEntry{{name: "rich/clips-v2/Hello.clip2.json", data: []byte("{}")}, {name: "rich/clips-v2/hello.clip2.json", data: []byte("{}")}}},
		{"reserved", "nested directories", []companionZipEntry{{name: "rich/clips-v2/con.clip2.json", data: []byte("{}")}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entries := append(append([]companionZipEntry{}, base...), tc.entries...)
			if _, err := companionPreparedExport(t, companionTestZip(t, entries...), "rich", companionCacheCap); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error=%v want=%q", err, tc.want)
			}
		})
	}
	t.Run("broken-before-write", func(t *testing.T) {
		entries := append([]companionZipEntry{}, base...)
		entries[1].data = companionTestVRMManifest("rich", "model.vrm", `,"clips_v2":{"actions":[{"key":"hello"}]}`)
		entries = append(entries, companionZipEntry{name: "rich/clips-v2/hello.clip2.json", data: []byte("{}")})
		f := newCompanionRouteFixture(t)
		writes := 0
		f.d.companionPacks.trace = func(op string) {
			if op == "create" || op == "write" || op == "mkdir" {
				writes++
			}
		}
		w := f.post(companionPacksRoute+"/import?id=rich", companionTestZip(t, entries...))
		result := companionRouteDecode[companionInstallResult](t, w)
		p := companionListed(result, "rich")
		if w.Code != 200 || p == nil || p.Error == nil || p.Installed || writes != 0 {
			t.Fatalf("%d %s writes=%d", w.Code, w.Body, writes)
		}
	})
}

func TestCompanionExportLocalViewerGate(t *testing.T) {
	f := companionExportFixture(t, "", nil)
	for _, endpoint := range []string{"export-check", "export.zip"} {
		path := companionPacksRoute + "/rich/" + endpoint
		for _, modify := range []func(*http.Request){
			func(r *http.Request) { r.RemoteAddr = "192.0.2.2:1234"; r.Host = "192.0.2.1:43210" },
			func(r *http.Request) { r.Header.Set("Origin", "http://evil.test") },
			func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
		} {
			r := authRequest("GET", path, "")
			modify(r)
			r.SetPathValue("id", "rich")
			w := httptest.NewRecorder()
			f.d.handleCompanionExport(w, r)
			if w.Code != 404 {
				t.Fatalf("%s: %d", endpoint, w.Code)
			}
		}
		for _, id := range []string{"default", "absent"} {
			if w := companionExportRequest(f, "GET", id, endpoint); w.Code != 404 {
				t.Fatalf("%s/%s: %d", id, endpoint, w.Code)
			}
		}
		if w := companionExportRequest(f, "POST", "rich", endpoint); w.Code != 405 {
			t.Fatalf("POST: %d", w.Code)
		}
	}
}

func TestCompanionExportArchiveStrictDeclarations(t *testing.T) {
	for _, tc := range []struct {
		name, extra string
		clips       map[string][]byte
	}{
		{"missing-v1", `,"actions":[{"key":"hello","kind":"clip","file":"clips/hello.clip.json"}]`, nil},
		{"missing-v2", `,"clips_v2":{"actions":[{"key":"hello"}]}`, nil},
		{"broken-v1", `,"actions":[{"key":"hello","kind":"clip","file":"clips/hello.clip.json"}]`, map[string][]byte{"clips/hello.clip.json": []byte("{}")}},
		{"dropped-v1", `,"sentinels":{"idle":{"kind":"bad"}}`, nil},
		{"truncated-warning", `,"sentinels":{"` + strings.Repeat("a", 512) + `":{}}`, nil},
		{"duplicate-v2", `,"clips_v2":{"actions":[{"key":"hello"},{"key":"hello"}]}`, map[string][]byte{"clips-v2/hello.clip2.json": []byte(companionTestClipV2("hello", `["expr","happy",0.5]`))}},
		{"cycle", `,"clips_v2":{"actions":[{"key":"hello"}]}`, map[string][]byte{"clips-v2/hello.clip2.json": []byte(companionTestClipV2("hello", `["blend","helper"]`)), "clips-v2/helper.clip2.json": []byte(companionTestClipV2("helper", `["blend","hello"]`))}},
		{"broken-helper", `,"clips_v2":{"actions":[{"key":"hello"}]}`, map[string][]byte{"clips-v2/hello.clip2.json": []byte(companionTestClipV2("hello", `["blend","helper"]`)), "clips-v2/helper.clip2.json": []byte("{}")}},
		{"over-cap", `,"clips_v2":{"actions":[{"key":"hello"}]}`, map[string][]byte{"clips-v2/hello.clip2.json": bytes.Repeat([]byte("x"), companionClipFileCap+1)}},
		{"missing-script", `,"stateMachine":"state-machine.js"`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entries := []companionZipEntry{
				{name: "marketplace.json", data: []byte(`{"schema":"ws-companion-marketplace/v1","name":"Test","packs":[{"id":"rich","name":"Rich","version":"1","path":"rich"}]}`)},
				{name: "rich/pack.json", data: companionTestVRMManifest("rich", "model.vrm", tc.extra)},
				{name: "rich/model.vrm", data: syntheticVRM1GLB()},
			}
			for name, data := range tc.clips {
				entries = append(entries, companionZipEntry{name: "rich/" + name, data: data, store: true})
			}
			body := companionTestZip(t, entries...)
			if _, err := companionPreparedExport(t, body, "rich", companionCacheCap); err == nil {
				t.Fatal("invalid declaration accepted")
			}
			f := newCompanionRouteFixture(t)
			writes := 0
			f.d.companionPacks.trace = func(op string) {
				if op == "create" || op == "write" || op == "mkdir" {
					writes++
				}
			}
			w := f.post(companionPacksRoute+"/import?id=rich", body)
			result := companionRouteDecode[companionInstallResult](t, w)
			p := companionListed(result, "rich")
			if w.Code != 200 || p == nil || p.Error == nil || p.Installed || writes != 0 {
				t.Fatalf("%d %s writes=%d", w.Code, w.Body, writes)
			}
		})
	}
}

func TestCompanionExportManyClipDependencies(t *testing.T) {
	files := map[string][]byte{}
	actions := []string{}
	for i := 0; i < 9; i++ {
		key := fmt.Sprintf("root_%d", i)
		actions = append(actions, fmt.Sprintf(`{"key":%q}`, key))
		steps := []string{}
		for j := 0; j < 32; j++ {
			helper := fmt.Sprintf("helper_%d_%d", i, j)
			steps = append(steps, fmt.Sprintf(`["blend",%q]`, helper))
			files[companionClipV2File(helper)] = []byte(companionTestClipV2(helper, `["expr","happy",0.5]`))
		}
		files[companionClipV2File(key)] = []byte(fmt.Sprintf(`{"schema":"ws-companion-clip/v2","key":%q,"dur":1,"steps":[%s]}`, key, strings.Join(steps, ",")))
	}
	f := companionExportFixture(t, `,"clips_v2":{"actions":[`+strings.Join(actions, ",")+"]}", files)
	w := companionExportRequest(f, "GET", "rich", "export.zip")
	if w.Code != 200 {
		t.Fatalf("export: %d %s", w.Code, w.Body)
	}
	pack, err := companionPreparedExport(t, w.Body.Bytes(), "rich", companionCacheCap)
	if err != nil || len(pack.clips) != 9*33 {
		t.Fatalf("large closure: %v", err)
	}
}

func TestCompanionExportArchiveReadinessParity(t *testing.T) {
	for _, tc := range []struct {
		name, extra string
		files       map[string][]byte
		ready       bool
	}{
		{"bad-raster", `,"thumbnail":"thumb.png"`, map[string][]byte{"thumb.png": []byte("invalid")}, false},
		{"case-collision", `,"animations":{"one":"A.vrma","two":"a.vrma"}`, map[string][]byte{"A.vrma": syntheticVRMAGLB(), "a.vrma": syntheticVRMAGLB()}, false},
		{"reserved-asset", `,"animations":{"one":"con.vrma"}`, map[string][]byte{"con.vrma": syntheticVRMAGLB()}, false},
		{"empty-script", `,"stateMachine":"state-machine.js"`, map[string][]byte{"state-machine.js": []byte{}}, true},
		{"badge-only", `,"calibration":{"badge":{"enabled":true}}`, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := companionExportFixture(t, tc.extra, tc.files)
			w := companionExportRequest(f, "GET", "rich", "export-check")
			check := companionRouteDecode[companionExportCheck](t, w)
			if check.Ready != tc.ready {
				t.Fatalf("check: %s", w.Body)
			}
			if tc.name == "badge-only" && (!check.Calibration.Present || len(check.Calibration.Props) != 0) {
				t.Fatalf("badge: %s", w.Body)
			}
			z := companionExportRequest(f, "GET", "rich", "export.zip")
			if tc.ready {
				if z.Code != 200 {
					t.Fatalf("zip: %d %s", z.Code, z.Body)
				}
				if _, err := companionPreparedExport(t, z.Body.Bytes(), "rich", companionCacheCap); err != nil {
					t.Fatal(err)
				}
			} else if z.Code != 409 {
				t.Fatalf("zip: %d %s", z.Code, z.Body)
			}
		})
	}
}
