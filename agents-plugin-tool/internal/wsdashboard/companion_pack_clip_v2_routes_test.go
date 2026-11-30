package wsdashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestCompanionClipV2ClosureConformance(t *testing.T) {
	var corpus struct {
		Closure []struct {
			Name, Root, Error        string
			V1, V2, Std, WantSources map[string]string
		}
	}
	data, err := os.ReadFile("testdata/companion-clip-v2-conformance.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &corpus); err != nil {
		t.Fatal(err)
	}
	if len(corpus.Closure) == 0 {
		t.Fatal("missing closure fixtures")
	}
	for _, test := range corpus.Closure {
		t.Run(test.Name, func(t *testing.T) {
			std := map[string][]byte{}
			for ref, raw := range test.Std {
				std[ref] = []byte(raw)
			}
			resolved, err := walkCompanionClipV2(test.Root, func(ref string) (companionClipV2Source, error) {
				return resolveCompanionClipV2(ref, func(key string) bool { return test.V2[key] != "" }, std,
					func(file string) ([]byte, error) {
						dir, base, _ := strings.Cut(file, "/")
						raw := test.V1[strings.TrimSuffix(base, companionClipExt)]
						if dir == companionClipsV2DirName {
							raw = test.V2[strings.TrimSuffix(base, companionClipV2Ext)]
						}
						if raw == "" {
							return nil, os.ErrNotExist
						}
						return []byte(raw), nil
					})
			})
			if test.Error != "" {
				if err == nil || !strings.Contains(err.Error(), test.Error) {
					t.Fatalf("error = %v, want %q", err, test.Error)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]string{}
			for ref, source := range resolved {
				if ref == test.Root {
					continue
				}
				switch {
				case source.file == "":
					got[ref] = "std"
				case strings.HasPrefix(source.file, companionClipsV2DirName+"/"):
					got[ref] = "v2"
				default:
					got[ref] = "v1"
				}
			}
			if !maps.Equal(got, test.WantSources) {
				t.Fatalf("sources = %v, want %v", got, test.WantSources)
			}
		})
	}
}

func companionTestClipV2Path(key string) string {
	return companionPacksRoute + "/" + companionClipTestPack + "/clips-v2/" + key
}

func companionTestClipV2Entry(key string) string {
	return `{"key":"` + key + `","expose":true,"description":"Companion movement"}`
}

func companionTestClipV2(key, step string) string {
	return `{"schema":"ws-companion-clip/v2","key":"` + key + `","dur":1,"steps":[["at",0],` + step + `]}`
}

func companionTestClipV2Put(t *testing.T, f companionClipFixture, key, clip string) companionClipResult {
	t.Helper()
	w := f.author(http.MethodPut, companionTestClipV2Path(key), f.rev(t), companionTestPutBody(clip, companionTestClipV2Entry(key)))
	if w.Code != http.StatusOK {
		t.Fatalf("PUT %s: %d %s", key, w.Code, w.Body)
	}
	return companionRouteDecode[companionClipResult](t, w)
}

func TestCompanionClipV2RoundTripAndLegacyWrites(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	clip := companionTestClipV2("hello", `["blend","std:hand/open"]`)
	result := companionTestClipV2Put(t, f, "hello", clip)
	data := f.file(t, companionClipV2File("hello"))
	if !bytes.Equal(data, []byte(clip)) {
		t.Fatalf("stored AST = %s", data)
	}
	w := companionTestRequest(f.d, f.cookie, "GET", companionTestClipV2Path("hello.clip2.json")+"?rev="+result.Pack.Rev, "")
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), data) || w.Header().Get("ETag") != `"`+result.Pack.Rev+`"` {
		t.Fatalf("v2 GET: %d %s", w.Code, w.Body)
	}
	w = companionTestRequest(f.d, f.cookie, http.MethodGet, companionClipPath(companionClipTestPack, "hello.clip.json"), "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("v2 clip leaked into v1 route: %d", w.Code)
	}
	readV2 := func() []byte {
		obj, err := parseCompanionOrderedObject(f.file(t, companionManifestName))
		if err != nil {
			t.Fatal(err)
		}
		return obj.values[companionClipV2Field]
	}
	raw := readV2()
	f.put(t, "legacy", companionTestClipJSON("legacy", false, ""), companionTestEntryJSON("legacy", "clip", "Legacy clip", true, ""))
	if w := f.author(http.MethodDelete, companionClipPath(companionClipTestPack, "legacy"), f.rev(t), nil); w.Code != http.StatusOK {
		t.Fatalf("legacy DELETE: %d %s", w.Code, w.Body)
	}
	if !bytes.Equal(f.file(t, companionClipV2File("hello")), data) || !bytes.Equal(readV2(), raw) {
		t.Fatal("legacy writes changed the v2 file or manifest field")
	}
	if reopened := f.d.companionPacks.reload(f.opts()).byID[companionClipTestPack]; !bytes.Equal(reopened.clips[companionClipV2File("hello")], data) {
		t.Fatalf("reload lost v2 clip: %v", reopened.info.ClipWarnings)
	}
	if w := f.author(http.MethodDelete, companionTestClipV2Path("hello"), f.rev(t), nil); w.Code != http.StatusOK {
		t.Fatalf("v2 DELETE: %d %s", w.Code, w.Body)
	}
	f.absent(t, companionClipV2File("hello"))
}

func TestCompanionClipV2LongCatalogDuration(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	const key = "long"
	clip := strings.Replace(companionTestClipV2(key, `["bone","head",1,0,0]`), `"dur":1,`, `"dur":120,`, 1)
	entry := `{"key":"long","duration_s":120,"description":"Long motion","expose":true}`
	w := f.author(http.MethodPut, companionTestClipV2Path(key), f.rev(t), companionTestPutBody(clip, entry))
	if w.Code != http.StatusOK {
		t.Fatalf("PUT long clip: %d %s", w.Code, w.Body)
	}
	pack := f.d.companionPacks.reload(f.opts()).byID[companionClipTestPack]
	if len(pack.catalog.v2.actions) != 1 {
		t.Fatalf("reload lost catalog entry: %v", pack.info.ClipWarnings)
	}
	action := pack.catalog.v2.actions[0]
	if !action.loaded || action.Duration == nil || *action.Duration != 120 {
		t.Fatalf("unexpected catalog action after reload: %+v", action)
	}
}

func TestCompanionClipV2UncataloguedFileConflict(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	const key = "orphan"
	name := companionClipV2File(key)
	original := companionTestClipV2(key, `["bone","head",1,0,0]`)
	replacement := companionTestClipV2(key, `["bone","head",2,0,0]`)
	rev := f.rev(t)
	companionTestWriteFile(t, f.dir, name, []byte(original))
	body := companionTestPutBody(replacement, companionTestClipV2Entry(key))
	assertConflict := func(rev string) {
		t.Helper()
		w := f.author(http.MethodPut, companionTestClipV2Path(key), rev, body)
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "uncatalogued v2 clip file "+name+" already exists on disk") {
			t.Fatalf("PUT over uncatalogued v2: %d %s", w.Code, w.Body)
		}
	}
	assertConflict(rev)
	assertConflict(f.d.companionPacks.reload(f.opts()).byID[companionClipTestPack].info.Rev)
	if !bytes.Equal(f.file(t, name), []byte(original)) {
		t.Fatal("rejected PUT modified the file")
	}
}

func TestCompanionClipV2Collisions(t *testing.T) {
	const key = "shared"
	v1 := companionTestClipJSON(key, false, "")
	v2 := companionTestClipV2(key, `["bone","head",0,12,0]`)
	t.Run("opposite namespace files without catalog entries", func(t *testing.T) {
		f := newCompanionClipFixture(t, "")
		rev := f.rev(t)
		// These files arrive after the revision was published.
		companionTestWriteFile(t, f.dir, companionClipFile(key, companionClipKindClip), []byte(v1))
		body := companionTestPutBody(v2, companionTestClipV2Entry(key))
		if w := f.author("PUT", companionTestClipV2Path(key), rev, body); w.Code != http.StatusConflict {
			t.Fatalf("v2 PUT over v1: %d %s", w.Code, w.Body)
		}
		companionTestWriteFile(t, f.dir, companionClipV2File(key), []byte(v2))
		body = companionTestPutBody(v1, companionTestEntryJSON(key, "clip", "", false, ""))
		if w := f.author("PUT", companionClipPath(companionClipTestPack, key), rev, body); w.Code != http.StatusConflict {
			t.Fatalf("v1 PUT over v2: %d %s", w.Code, w.Body)
		}
		path := companionClipPath(companionClipTestPack, "import-vrma?key="+key)
		if w := f.author("POST", path, rev, syntheticVRMAGLB()); w.Code != http.StatusConflict {
			t.Fatalf("v1 import over v2: %d %s", w.Code, w.Body)
		}
	})
	t.Run("v2 wins while a downgrade-created legacy entry remains recoverable", func(t *testing.T) {
		f := newCompanionClipFixture(t, `,"actions":[`+companionTestEntryJSON(key, "clip", "", false, "")+
			`],"clips_v2":{"actions":[`+companionTestClipV2Entry(key)+`]}`)
		companionTestWriteFile(t, f.dir, companionClipFile(key, companionClipKindClip), []byte(v1))
		companionTestWriteFile(t, f.dir, companionClipV2File(key), []byte(v2))
		pack := f.pack(t, companionClipTestPack)
		if !pack.catalog.v2.actions[0].loaded || companionTestWarned(pack.info.ClipWarnings, "legacy clip key shared is shadowed") != 1 {
			t.Fatalf("not loaded with precedence: %v", pack.info.ClipWarnings)
		}
		if w := f.author("DELETE", companionTestClipV2Path(key), pack.info.Rev, nil); w.Code != http.StatusOK {
			t.Fatalf("delete v2: %d %s", w.Code, w.Body)
		}
		pack = f.pack(t, companionClipTestPack)
		if !pack.catalog.actions[0].loaded || pack.catalog.v2.owns(key) || !bytes.Equal(f.file(t, companionClipFile(key, companionClipKindClip)), []byte(v1)) {
			t.Fatal("deleting v2 did not restore the preserved legacy entry")
		}
	})
}

func TestCompanionClipV2DriftAndInvalidClosure(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	dep := companionTestClipV2("dep", `["bone","head",0,0,0]`)
	companionTestClipV2Put(t, f, "dep", dep)
	clip := companionTestClipV2("root", `["blend","dep"]`)
	companionTestClipV2Put(t, f, "root", clip)
	rev := f.rev(t)
	body := companionTestPutBody(clip, companionTestClipV2Entry("root"))
	depPath := companionClipV2File("dep")
	movedDep := companionTestClipV2("dep", `["bone","head",0,22,0]`)
	companionTestWriteFile(t, f.dir, depPath, []byte(movedDep))
	for _, method := range []string{"PUT", "DELETE"} {
		if w := f.author(method, companionTestClipV2Path("root"), rev, body); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "dep.clip2.json changed on disk") {
			t.Fatalf("dependency drift %s: %d %s", method, w.Code, w.Body)
		}
	}
	companionTestWriteFile(t, f.dir, depPath, []byte(dep))
	rootPath := companionClipV2File("root")
	movedRoot := companionTestClipV2("root", `["bone","head",1,0,0]`)
	companionTestWriteFile(t, f.dir, rootPath, []byte(movedRoot))
	if w := f.author("PUT", companionTestClipV2Path("root"), rev, body); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "root.clip2.json changed on disk") {
		t.Fatalf("target drift: %d %s", w.Code, w.Body)
	}
	companionTestWriteFile(t, f.dir, rootPath, []byte(clip))
	if w := f.author("DELETE", companionTestClipV2Path("dep"), rev, nil); w.Code != http.StatusConflict {
		t.Fatalf("deleting live dependency: %d %s", w.Code, w.Body)
	}
	bad := companionTestClipV2("bad", `["blend","std:hand/missing"]`)
	if w := f.author("PUT", companionTestClipV2Path("bad"), rev, companionTestPutBody(bad, companionTestClipV2Entry("bad"))); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "std:hand/missing") {
		t.Fatalf("unknown std: %d %s", w.Code, w.Body)
	}
	if f.rev(t) != rev || !bytes.Equal(f.file(t, depPath), []byte(dep)) {
		t.Fatal("rejected change modified pack")
	}
}

func TestCompanionClipV2PinnedAndStdRoutes(t *testing.T) {
	for _, ref := range sortedCompanionKeys(companionClipV2Std()) {
		if _, err := walkCompanionClipV2(ref, func(child string) (companionClipV2Source, error) {
			return resolveCompanionClipV2(child, func(string) bool { return false }, companionClipV2Std(), func(string) ([]byte, error) {
				return nil, os.ErrNotExist
			})
		}); err != nil {
			t.Fatalf("embedded %s: %v", ref, err)
		}
	}
	f := newCompanionClipFixture(t, "")
	stdPath := "/api/companion/clips-v2/std/hand/open.clip2.json"
	w := companionTestRequest(f.d, f.cookie, "GET", stdPath, "")
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), companionClipV2Std()["std:hand/open"]) {
		t.Fatalf("std GET: %d %s", w.Code, w.Body)
	}
	if w := f.author("PUT", stdPath, f.rev(t), nil); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("std accepted write: %d %s", w.Code, w.Body)
	}
	travel := companionTestClipV2Path("..%2Foutside")
	if w := f.author("PUT", travel, f.rev(t), nil); w.Code != http.StatusBadRequest {
		t.Fatalf("traversal: %d %s", w.Code, w.Body)
	}
	if runtime.GOOS == "windows" {
		return
	}
	outside := t.TempDir()
	const key = "unsafeclip"
	clip := companionTestClipV2(key, `["bone","head",0,0,0]`)
	path := filepath.Join(outside, key+companionClipV2Ext)
	if err := os.WriteFile(path, []byte(clip), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(f.dir, companionClipsV2DirName)); err != nil {
		t.Fatal(err)
	}
	body := companionTestPutBody(clip, companionTestClipV2Entry(key))
	if w := f.author("PUT", companionTestClipV2Path(key), f.rev(t), body); w.Code != http.StatusConflict {
		t.Fatalf("linked directory: %d %s", w.Code, w.Body)
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, []byte(clip)) {
		t.Fatalf("outside clip: %q %v", data, err)
	}
}

func TestCompanionClipV2InstallRefusesClipOnlyPack(t *testing.T) {
	bundle := companionTestZip(t, companionTestBundle(t, "", "alpha")...)
	for _, reload := range []bool{true, false} {
		t.Run(map[bool]string{true: "snapshot", false: "late file"}[reload], func(t *testing.T) {
			home := t.TempDir()
			opts := wsconfig.Options{ConfigHome: home}
			store := &CompanionPackStore{}
			if _, err := companionTestRun(store, home, bundle, nil, false); err != nil {
				t.Fatal(err)
			}
			alpha := filepath.Join(home, "companions", "alpha")
			file := companionClipV2File("authored")
			data := []byte(companionTestClipV2("authored", `["bone","head",0,0,0]`))
			companionTestWriteFile(t, alpha, file, data)
			if reload {
				pack := store.reload(opts).byID["alpha"]
				if !pack.catalog.authored(pack.clips) || len(pack.clips) != 0 {
					t.Fatal("standalone file must count as authored without loading an entry")
				}
			}
			result, err := companionTestRun(store, home, bundle, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			pack := companionListed(result, "alpha")
			if pack == nil || pack.Error == nil || !strings.Contains(pack.Error.Message, "Studio-authored") {
				t.Fatalf("install result: %+v", pack)
			}
			path := filepath.Join(alpha, filepath.FromSlash(file))
			if stored, err := os.ReadFile(path); err != nil || !bytes.Equal(stored, data) {
				t.Fatalf("install changed clip: %q %v", stored, err)
			}
		})
	}
}

func TestCompanionClipV2RefusesDependencyOutsideRevision(t *testing.T) {
	for _, v2 := range []bool{false, true} {
		t.Run(map[bool]string{false: "legacy", true: "v2"}[v2], func(t *testing.T) {
			f := newCompanionClipFixture(t, "")
			rev := f.rev(t)
			path := companionClipFile("dep", companionClipKindClip)
			dep := companionTestClipJSON("dep", false, "")
			if v2 {
				path = companionClipV2File("dep")
				dep = companionTestClipV2("dep", `["bone","head",0,0,0]`)
			}
			companionTestWriteFile(t, f.dir, path, []byte(dep))
			clip := companionTestClipV2("root", `["blend","dep"]`)
			body := companionTestPutBody(clip, companionTestClipV2Entry("root"))
			if w := f.author("PUT", companionTestClipV2Path("root"), rev, body); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "not covered by the pack revision") {
				t.Fatalf("dependency outside revision: %d %s", w.Code, w.Body)
			}
			if f.rev(t) != rev {
				t.Fatal("unrevisioned dependency changed the pack revision")
			}
			f.absent(t, companionClipV2File("root"))
		})
	}
}

func TestCompanionClipV2Rollback(t *testing.T) {
	existing := companionTestClipV2("head", `["bone","head",0,0,0]`)
	changed := companionTestClipV2("head", `["bone","head",0,10,0]`)
	changedEntry := `{"key":"head","description":"Changed"}`
	for _, request := range []struct {
		name, method, clip string
	}{
		{"metadata only", http.MethodPut, ""},
		{"clip and metadata", http.MethodPut, changed},
		{"delete", http.MethodDelete, ""},
	} {
		t.Run(request.name, func(t *testing.T) {
			f := newCompanionClipFixture(t, "")
			companionTestClipV2Put(t, f, "head", existing)
			path := companionClipV2File("head")
			abs := filepath.Join(f.dir, filepath.FromSlash(path))
			if err := os.Chmod(abs, 0o664); err != nil {
				t.Fatal(err)
			}
			beforeFile, err := os.Stat(abs)
			if err != nil {
				t.Fatal(err)
			}
			beforeManifest, beforePack := f.file(t, companionManifestName), f.pack(t, companionClipTestPack)
			clipRenames := 0
			f.d.companionPacks.fault = func(op, name string) error {
				if op == "rename" {
					if name == companionManifestName {
						return errors.New("injected pack.json publication failure")
					}
					if name == "head.clip2.json" {
						clipRenames++
					}
				}
				return nil
			}
			w := f.author(request.method, companionTestClipV2Path("head"), beforePack.info.Rev, companionTestPutBody(request.clip, changedEntry))
			f.d.companionPacks.fault = nil
			if w.Code != http.StatusInternalServerError {
				t.Fatalf("fault was not reported: %d %s", w.Code, w.Body)
			}
			if request.name == "metadata only" && clipRenames != 0 {
				t.Fatalf("metadata failure renamed the clip %d times", clipRenames)
			}
			afterFile, err := os.Stat(abs)
			if err != nil || afterFile.Mode().Perm() != beforeFile.Mode().Perm() {
				t.Fatalf("clip mode after rollback: %v, want %v (err %v)", afterFile, beforeFile.Mode().Perm(), err)
			}
			if !bytes.Equal(f.file(t, path), []byte(existing)) || !bytes.Equal(f.file(t, companionManifestName), beforeManifest) || f.pack(t, companionClipTestPack) != beforePack {
				t.Fatal("failed publication changed the clip, manifest, or snapshot")
			}
		})
	}
}

func TestCompanionClipV2ConcurrentWriterRevision(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	rev := f.rev(t)
	goSignal := make(chan struct{})
	codes := make(chan int, 2)
	for _, key := range []string{"first", "second"} {
		go func() {
			<-goSignal
			clip := companionTestClipV2(key, `["bone","head",0,10,0]`)
			body := companionTestPutBody(clip, companionTestClipV2Entry(key))
			codes <- f.author("PUT", companionTestClipV2Path(key), rev, body).Code
		}()
	}
	close(goSignal)
	got := map[int]int{}
	got[<-codes]++
	got[<-codes]++
	if got[http.StatusOK] != 1 || got[http.StatusPreconditionFailed] != 1 {
		t.Fatalf("same-revision concurrent writes: %v", got)
	}
	pack := f.pack(t, companionClipTestPack)
	if len(pack.catalog.v2.actions) != 1 || len(pack.clips) != 1 || pack.info.Rev == rev {
		t.Fatalf("published pack: %v", pack.info)
	}
	if reloaded := f.d.companionPacks.reload(f.opts()).byID[companionClipTestPack]; reloaded.info.Rev != pack.info.Rev {
		t.Fatalf("revision diverged after reload: %s vs %s", reloaded.info.Rev, pack.info.Rev)
	}
}
