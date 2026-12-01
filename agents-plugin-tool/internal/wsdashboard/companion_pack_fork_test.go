package wsdashboard

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCompanionStudioForkSourceIntegrityOriginAndClips(t *testing.T) {
	f := newCompanionClipFixture(t, `,"future":{"keep":[1, 2]}`)
	f.put(t, "old_clip", companionTestClipJSON("old_clip", false, ""), companionTestEntryJSON("old_clip", "clip", "Old", false, ""))
	companionTestClipV2Put(t, f, "new_clip", companionTestClipV2("new_clip", `["expr","happy",0.4]`))
	companionStudioWriteClip(t, f, "uncatalogued", "invalid draft bytes")
	origin, _ := json.Marshal(companionSidecar{Source: "https://example.invalid/official.zip", Kind: "zip", Version: "4", Official: true})
	if err := os.WriteFile(filepath.Join(f.dir, companionSidecarName), origin, 0600); err != nil {
		t.Fatal(err)
	}
	f.d.companionPacks.reload(f.opts())
	before := map[string][]byte{}
	for _, name := range []string{"pack.json", "model.vrm", "wave.vrma", companionSidecarName, "clips/old_clip.clip.json", "clips-v2/new_clip.clip2.json", "clips-v2/uncatalogued.clip2.json"} {
		before[name] = f.file(t, name)
	}
	var lastID string
	for range 2 {
		w := f.author("POST", companionPacksRoute+"/studio/fork-local", "", nil)
		if w.Code != 200 {
			t.Fatalf("fork %d %s", w.Code, w.Body)
		}
		fork := companionRouteDecode[companionForkResult](t, w)
		if fork.ID == "studio" || fork.ID == lastID || !companionPackID.MatchString(fork.ID) || fork.Dir != filepath.Join(f.home, "companions", fork.ID) {
			t.Fatalf("fork %+v", fork)
		}
		lastID = fork.ID
		if fork.Pack.Origin == nil || fork.Pack.Origin.Kind != "local" || fork.Pack.Origin.Official || fork.Pack.Origin.Source != "local" || fork.Pack.Origin.ArchiveSHA256 != "" {
			t.Fatalf("fork origin %+v", fork.Pack.Origin)
		}
		for name, want := range before {
			if !bytes.Equal(f.file(t, name), want) {
				t.Fatalf("source changed %s", name)
			}
			if name == "pack.json" || name == companionSidecarName {
				continue
			}
			got, err := os.ReadFile(filepath.Join(fork.Dir, filepath.FromSlash(name)))
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("fork bytes %s %v", name, err)
			}
		}
		manifest, err := os.ReadFile(filepath.Join(fork.Dir, "pack.json"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(manifest), `"future": {"keep":[1, 2]}`) || !strings.Contains(string(manifest), `"id": "`+fork.ID+`"`) {
			t.Fatalf("fork raw manifest %s", manifest)
		}
		path := companionPacksRoute + "/" + fork.ID + "/clips-v2/new_clip"
		if w := f.author("PUT", path, fork.Pack.Rev, companionTestPutBody(companionTestClipV2("new_clip", `["expr","happy",0.9]`), companionTestClipV2Entry("new_clip"))); w.Code != 200 {
			t.Fatalf("fork is not editable %d %s", w.Code, w.Body)
		}
	}
}

func TestCompanionStudioForkRejectsSourceLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture symlink privilege")
	}
	f := newCompanionClipFixture(t, "")
	_ = f.rev(t)
	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(f.dir, "clips-v2"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(f.dir, "clips-v2/draft.clip2.json")); err != nil {
		t.Fatal(err)
	}
	w := f.author("POST", companionPacksRoute+"/studio/fork-local", "", nil)
	if w.Code == 200 {
		t.Fatal("fork copied a symlink")
	}
	if data, err := os.ReadFile(outside); err != nil || string(data) != "secret" {
		t.Fatalf("source link target changed %s %v", data, err)
	}
}
