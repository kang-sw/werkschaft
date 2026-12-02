package wsdashboard

import (
	"net/http"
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
	for _, id := range []string{"default", "builtin", "nope"} {
		w := f.author("POST", companionStudioUnpackPath(id), "", []byte(`{"refs":["std:motion/laptop_work"],"sentinel":"laptop_work"}`))
		if w.Code == http.StatusOK {
			t.Fatalf("pack %s must not be seedable", id)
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
