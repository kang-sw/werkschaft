package wsdashboard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func companionStudioUnpack(t *testing.T, f companionClipFixture, body string) companionUnpackResult {
	t.Helper()
	w := f.author("POST", companionPacksRoute+"/studio/clips-v2/unpack", "", []byte(body))
	if w.Code != 200 {
		t.Fatalf("unpack %d %s", w.Code, w.Body)
	}
	return companionRouteDecode[companionUnpackResult](t, w)
}

func TestCompanionStudioUnpackAllPrecedenceAndDefaults(t *testing.T) {
	f := newCompanionClipFixture(t, `,"future":{"kept":true}`)
	result := companionStudioUnpack(t, f, `{"all":true}`)
	wantOrder := []string{"cheer", "coffee", "dangle", "headrub", "nod", "phone_check", "point", "shake", "wave", "idle_relaxed", "fist", "open", "peace", "phone_grip", "breath_calm", "headshake"}
	if !slices.Equal(result.Unpacked, wantOrder) {
		t.Fatalf("deterministic group/alphabetical order: %v, want %v", result.Unpacked, wantOrder)
	}
	if len(result.Unpacked) == 0 || len(result.Catalog) != len(result.Unpacked) {
		t.Fatalf("result %+v", result)
	}
	var nod, point, sentinel bool
	for _, skip := range result.Skipped {
		if skip.Ref == "std:fx/nod" {
			nod = strings.Contains(skip.Reason, "precedence")
		}
		if skip.Ref == "std:hand/point" {
			point = strings.Contains(skip.Reason, "precedence")
		}
		if skip.Ref == "std:motion/laptop_work" {
			sentinel = strings.Contains(skip.Reason, "sentinel")
		}
	}
	if !nod || !point || !sentinel {
		t.Fatalf("collision/sentinel reasons %+v", result.Skipped)
	}
	for _, key := range []string{"nod", "point", "phone_check"} {
		if string(f.file(t, companionClipV2File(key))) != string(companionClipV2Std()["std:motion/"+key]) {
			t.Fatalf("wrong precedence bytes for %s", key)
		}
	}
	for i, raw := range result.Catalog {
		var entry struct {
			Key      string
			Expose   bool
			Loop     bool
			Duration float64 `json:"duration_s"`
		}
		if err := json.Unmarshal(raw, &entry); err != nil {
			t.Fatal(err)
		}
		if entry.Expose {
			t.Fatalf("exposed draft %s", raw)
		}
		if entry.Key != wantOrder[i] {
			t.Fatalf("catalog order: %s, want %s", entry.Key, wantOrder[i])
		}
		if entry.Key == "phone_check" && (!entry.Loop || entry.Duration != 2.74) {
			t.Fatalf("phone_check metadata %s", raw)
		}
	}
	if !strings.Contains(string(f.file(t, "pack.json")), `"future": {"kept":true}`) {
		t.Fatal("future manifest key lost")
	}
	pack := f.pack(t, "studio")
	if result.Pack.Rev != pack.info.Rev {
		t.Fatal("snapshot not refreshed")
	}
	for _, key := range result.Unpacked {
		if pack.clips[companionClipV2File(key)] == nil {
			t.Fatalf("unserved unpacked %s", key)
		}
	}
	events := companionStudioRecords(t, f.d, 0)
	if len(events) == 0 || events[len(events)-1].Source != "unpack" {
		t.Fatal("missing unpack SSE")
	}
}

func TestCompanionStudioUnpackUsesCanonicalEmbeddedKeys(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	result := companionStudioUnpack(t, f, `{"refs":["std:fx/breath-calm","std:hand/phone-grip","std:pose/idle-relaxed"]}`)
	if !slices.Equal(result.Unpacked, []string{"idle_relaxed", "phone_grip", "breath_calm"}) || len(result.Skipped) != 0 {
		t.Fatalf("canonical keys/group precedence: %+v", result)
	}
	for _, pair := range []struct{ ref, key string }{
		{"std:pose/idle-relaxed", "idle_relaxed"}, {"std:hand/phone-grip", "phone_grip"}, {"std:fx/breath-calm", "breath_calm"},
	} {
		if got := f.file(t, companionClipV2File(pair.key)); string(got) != string(companionClipV2Std()[pair.ref]) {
			t.Fatalf("canonical clip source bytes changed: %s", pair.ref)
		}
		_, name, _ := strings.Cut(strings.TrimPrefix(pair.ref, "std:"), "/")
		f.absent(t, companionClipV2File(name))
	}
	result = companionStudioUnpack(t, f, `{"refs":["std:hand/phone-grip"]}`)
	if len(result.Unpacked) != 0 || len(result.Skipped) != 1 || result.Skipped[0].Key != "phone_grip" || !strings.Contains(result.Skipped[0].Reason, "overwrite") {
		t.Fatalf("canonical collision: %+v", result)
	}
	companionTestClipV2Put(t, f, "phone_grip", companionTestClipV2("phone_grip", `["expr","happy",0.8]`))
	result = companionStudioUnpack(t, f, `{"refs":["std:hand/phone-grip"],"overwrite":true}`)
	if !slices.Equal(result.Unpacked, []string{"phone_grip"}) || string(f.file(t, companionClipV2File("phone_grip"))) != string(companionClipV2Std()["std:hand/phone-grip"]) {
		t.Fatalf("canonical overwrite: %+v", result)
	}
}

func TestCompanionStudioUnpackOverwriteCollisionsAndCap(t *testing.T) {
	t.Run("overwrite", func(t *testing.T) {
		f := newCompanionClipFixture(t, "")
		result := companionStudioUnpack(t, f, `{"refs":["std:fx/nod","std:motion/nod","std:motion/nod"]}`)
		if len(result.Unpacked) != 1 || result.Unpacked[0] != "nod" || len(result.Skipped) != 2 {
			t.Fatalf("duplicates %+v", result)
		}
		rev := f.rev(t)
		result = companionStudioUnpack(t, f, `{"refs":["std:motion/nod"]}`)
		if len(result.Unpacked) != 0 || len(result.Skipped) != 1 || f.rev(t) != rev {
			t.Fatalf("default overwrite %+v", result)
		}
		companionTestClipV2Put(t, f, "nod", companionTestClipV2("nod", `["expr","happy",0.8]`))
		result = companionStudioUnpack(t, f, `{"refs":["std:motion/nod"],"overwrite":true}`)
		if len(result.Unpacked) != 1 || string(f.file(t, companionClipV2File("nod"))) != string(companionClipV2Std()["std:motion/nod"]) {
			t.Fatalf("overwrite %+v", result)
		}
	})
	t.Run("uncatalogued overwrite", func(t *testing.T) {
		f := newCompanionClipFixture(t, "")
		companionStudioWriteClip(t, f, "nod", "invalid")
		_ = f.rev(t)
		result := companionStudioUnpack(t, f, `{"refs":["std:motion/nod"],"overwrite":true}`)
		if len(result.Unpacked) != 1 {
			t.Fatalf("uncatalogued %+v", result)
		}
	})
	for _, test := range []struct {
		name, extra string
		file        bool
	}{
		{"v1 catalog", `,"actions":[{"key":"nod","kind":"clip","file":"clips/nod.clip.json"}]`, false},
		{"v1 file", "", true},
		{"cap", `,"clips_v2":{"actions":[` + companionStudioCapEntries() + `]}`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newCompanionClipFixture(t, test.extra)
			if test.file {
				if err := os.MkdirAll(filepath.Join(f.dir, "clips"), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(f.dir, "clips/nod.clip.json"), []byte("draft"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			result := companionStudioUnpack(t, f, `{"refs":["std:motion/nod"],"overwrite":true}`)
			if len(result.Unpacked) != 0 || len(result.Skipped) != 1 || result.Skipped[0].Reason == "" {
				t.Fatalf("collision %+v", result)
			}
			f.absent(t, companionClipV2File("nod"))
			if test.name == "cap" && !strings.Contains(result.Skipped[0].Reason, "64-entry") {
				t.Fatalf("cap reason %+v", result)
			}
		})
	}
}

func TestCompanionStudioUnpackConcurrentUninstall(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	f.pack(t, companionClipTestPack)
	// Uninstall lands inside the last ref's transaction, which then fails, so
	// only the final summary load can observe the missing pack.
	f.d.companionPacks.fault = func(op, name string) error {
		if op != "rename" {
			return nil
		}
		s := f.d.companionPacks.active.Load()
		next := &companionSnapshot{byID: map[string]*companionPack{}}
		for id, pack := range s.byID {
			if id != companionClipTestPack {
				next.byID[id] = pack
			}
		}
		f.d.companionPacks.active.Store(next)
		return os.ErrPermission
	}
	w := f.author("POST", companionPacksRoute+"/studio/clips-v2/unpack", "", []byte(`{"refs":["std:motion/nod"]}`))
	f.d.companionPacks.fault = nil
	if w.Code != 409 || !strings.Contains(w.Body.String(), "disappeared") {
		t.Fatalf("concurrent uninstall: %d %s", w.Code, w.Body)
	}
}

func TestCompanionStudioUnpackUninstallAfterObservedOverwrite(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	companionStudioWriteClip(t, f, "nod", "invalid")
	_ = f.rev(t)
	var published, renames int
	var traced []string
	f.d.companionPacks.trace = func(op string) { traced = append(traced, op) }
	f.d.companionPacks.afterPublish = func() {
		published++
		// The uninstall lands after the observation published its snapshot and
		// before the handler reloads the pack; no other lock holder can race it.
		f.d.companionPacks.active.Store(&companionSnapshot{byID: map[string]*companionPack{}})
	}
	f.d.companionPacks.fault = func(op, name string) error { renames++; return nil }
	t.Cleanup(func() {
		f.d.companionPacks.trace, f.d.companionPacks.fault, f.d.companionPacks.afterPublish = nil, nil, nil
	})
	// Without the guard the nil pack is dereferenced for its revision and panics.
	w := f.author("POST", companionPacksRoute+"/studio/clips-v2/unpack", "", []byte(`{"refs":["std:motion/nod"],"overwrite":true}`))
	if w.Code != 409 || !strings.Contains(w.Body.String(), "disappeared") {
		t.Fatalf("uninstall after observation: %d %s", w.Code, w.Body)
	}
	if published != 1 || renames != 0 {
		t.Fatalf("observation published %d times, transaction file operations %d", published, renames)
	}
	for _, op := range traced {
		if op == "publish" {
			t.Fatalf("the observation hook must not count as a file operation, traced %v", traced)
		}
	}
}

func TestCompanionStudioUnpackRequestAndDerivedMetadata(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	for _, body := range []string{`{}`, `{"refs":["std:motion/nope"]}`, `{"refs":["../x"]}`, `{"all":true,"refs":["std:motion/nod"]}`} {
		if w := f.author("POST", companionPacksRoute+"/studio/clips-v2/unpack", "", []byte(body)); w.Code != 400 {
			t.Fatalf("invalid request %s: %d", body, w.Code)
		}
	}
	for _, test := range []struct {
		fields   string
		duration float64
		loop     bool
	}{
		{`"dur":2,"loop":true,"steps":[]`, 2, true},
		{`"loop":[0.2,1.2],"steps":[]`, 1.2, true},
		{`"steps":[["at",0.25],["expr","happy",0.2,{"dur":0.5}]]`, 0.75, false},
	} {
		raw := []byte(`{"schema":"ws-companion-clip/v2","key":"draft",` + test.fields + `}`)
		if _, err := validateCompanionClipV2(raw, "draft"); err != nil {
			t.Fatal(err)
		}
		entry, err := parseCompanionClipV2Entry(companionStudioEntry("draft", raw), "")
		if err != nil || entry.Duration == nil || *entry.Duration != test.duration || entry.effectiveLoop() != test.loop {
			t.Fatalf("metadata %+v %v", entry, err)
		}
	}
}
