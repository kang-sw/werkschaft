package wsdashboard

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func companionStudioUnpackPath(id string) string {
	return companionPacksRoute + "/" + id + "/clips-v2/unpack"
}

func TestCompanionStudioUnpackSentinelSeed(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	for _, test := range []struct{ sentinel, ref string }{
		{"laptop_work", "std:motion/laptop_work"},
		{"idle", "std:pose/idle-relaxed"},
	} {
		body := `{"refs":["` + test.ref + `"],"sentinel":"` + test.sentinel + `"}`
		result := companionStudioUnpack(t, f, body)
		if len(result.Unpacked) != 1 || result.Unpacked[0] != test.sentinel || len(result.Skipped) != 0 {
			t.Fatalf("%s: %+v", test.sentinel, result)
		}
		stored := string(f.file(t, companionClipV2File(test.sentinel)))
		want := string(companionClipV2Std()[test.ref])
		if test.sentinel == "idle" {
			// Only the top-level key is renamed; the remaining bytes stay verbatim.
			want = strings.Replace(want, `"key": "idle_relaxed"`, `"key": "idle"`, 1)
		}
		if stored != want {
			t.Fatalf("%s: seeded bytes differ", test.sentinel)
		}
		pack := f.pack(t, companionClipTestPack)
		entry, ok := pack.catalog.v2.sentinels[test.sentinel]
		if !ok || entry.File != companionClipV2File(test.sentinel) || pack.catalog.v2.deps == nil {
			t.Fatalf("%s: sentinel not bound: %+v", test.sentinel, entry)
		}
		if !strings.Contains(string(f.file(t, companionManifestName)), `"sentinels"`) {
			t.Fatal("manifest lost sentinel binding")
		}
		if companionTestHasAction(pack, test.sentinel) {
			t.Fatalf("%s must not become an action", test.sentinel)
		}
	}
	// A second seed without overwrite is refused.
	result := companionStudioUnpack(t, f, `{"refs":["std:motion/laptop_work"],"sentinel":"laptop_work"}`)
	if len(result.Unpacked) != 0 || len(result.Skipped) != 1 || !strings.Contains(result.Skipped[0].Reason, "overwrite") {
		t.Fatalf("collision: %+v", result)
	}
}

func TestCompanionStudioUnpackSentinelRefusals(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	url := companionStudioUnpackPath(companionClipTestPack)
	for _, body := range []string{
		`{"refs":["std:motion/phone_check"],"sentinel":"phone_hold"}`, // no std seed
		`{"refs":["std:motion/laptop_work"],"sentinel":"idle"}`,       // wrong seed
		`{"refs":["std:motion/laptop_work"],"sentinel":"../idle"}`,    // traversal
		`{"refs":["std:motion/laptop_work"],"sentinel":"wave"}`,       // not a sentinel
		`{"all":true,"sentinel":"idle"}`,                              // all
		`{"refs":["std:pose/idle-relaxed","std:motion/laptop_work"],"sentinel":"idle"}`,
	} {
		if w := f.author("POST", url, "", []byte(body)); w.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", body, w.Code)
		}
	}
	for id, code := range map[string]int{"default": http.StatusNotFound, "builtin": http.StatusNotFound, "nope": http.StatusNotFound} {
		w := f.author("POST", companionStudioUnpackPath(id), "", []byte(`{"refs":["std:motion/laptop_work"],"sentinel":"laptop_work"}`))
		if w.Code != code {
			t.Fatalf("pack %s: %d, want %d", id, w.Code, code)
		}
	}
	f.absent(t, companionClipV2File("laptop_work"))
	// Plain unpack still refuses sentinel-keyed std clips as actions.
	result := companionStudioUnpack(t, f, `{"refs":["std:motion/laptop_work"]}`)
	if len(result.Unpacked) != 0 || len(result.Skipped) != 1 || !strings.Contains(result.Skipped[0].Reason, "sentinel") {
		t.Fatalf("action unpack of sentinel: %+v", result)
	}
}

func TestCompanionStudioUnpackSentinelKeepsV1Override(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	clip := companionTestClipJSON("laptop_work", true, "")
	f.put(t, "laptop_work", clip, companionTestEntryJSON("laptop_work", "clip", "", false, ""))
	before := f.file(t, "clips/laptop_work.clip.json")
	result := companionStudioUnpack(t, f, `{"refs":["std:motion/laptop_work"],"sentinel":"laptop_work","overwrite":true}`)
	if len(result.Unpacked) != 0 || len(result.Skipped) != 1 {
		t.Fatalf("v1 override must block the seed: %+v", result)
	}
	f.absent(t, companionClipV2File("laptop_work"))
	if string(f.file(t, "clips/laptop_work.clip.json")) != string(before) {
		t.Fatal("v1 sentinel override changed")
	}
	if _, ok := f.pack(t, companionClipTestPack).catalog.sentinels["laptop_work"]; !ok {
		t.Fatal("v1 sentinel override lost")
	}
}

func TestCompanionStudioUnpackSentinelNeverClobbers(t *testing.T) {
	t.Run("orphan file needs overwrite", func(t *testing.T) {
		f := newCompanionClipFixture(t, "")
		companionTestClipV2Put(t, f, "nod", companionTestClipV2("nod", `["expr","happy",0.8]`))
		orphan := []byte(companionTestClipV2("laptop_work", `["expr","happy",0.8]`))
		if err := os.WriteFile(filepath.Join(f.dir, "clips-v2", companionClipV2File("laptop_work")[len("clips-v2/"):]), orphan, 0o644); err != nil {
			t.Fatal(err)
		}
		result := companionStudioUnpack(t, f, `{"refs":["std:motion/laptop_work"],"sentinel":"laptop_work"}`)
		if len(result.Unpacked) != 0 || len(result.Skipped) != 1 {
			t.Fatalf("orphan seed: %+v", result)
		}
		if string(f.file(t, companionClipV2File("laptop_work"))) != string(orphan) {
			t.Fatal("orphan file changed without overwrite")
		}
	})
	t.Run("overwrite replaces an orphan and drops sentinel-named actions", func(t *testing.T) {
		f := newCompanionClipFixture(t, `,"clips_v2":{"actions":[{"key":"laptop_work","expose":false}]}`)
		clip := []byte(companionTestClipV2("laptop_work", `["expr","happy",0.8]`))
		if err := os.MkdirAll(filepath.Join(f.dir, "clips-v2"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(f.dir, "clips-v2", "laptop_work.clip2.json"), clip, 0o644); err != nil {
			t.Fatal(err)
		}
		f.pack(t, companionClipTestPack)
		// The catalog drops a sentinel-named action, so no action can own the
		// file; an explicit overwrite replaces the orphan and binds the sentinel.
		result := companionStudioUnpack(t, f, `{"refs":["std:motion/laptop_work"],"sentinel":"laptop_work","overwrite":true}`)
		if len(result.Unpacked) != 1 || string(f.file(t, companionClipV2File("laptop_work"))) != string(companionClipV2Std()["std:motion/laptop_work"]) {
			t.Fatalf("overwrite seed: %+v", result)
		}
		pack := f.pack(t, companionClipTestPack)
		if _, ok := pack.catalog.v2.sentinels["laptop_work"]; !ok || companionTestHasAction(pack, "laptop_work") {
			t.Fatal("sentinel must be bound without an action entry")
		}
	})
}
