package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"
)

var companionFormerActionKeys = []string{"reaction", "sleepy", "dizzy", "dizzy_shake", "dizzy_recover", "annoyed_tap", "phone_browse", "phone_facedown_merong"}

// Load a pre-expansion declaration from disk rather than creating it through
// new routing, which intentionally seeds undeclared anchor names as sentinels.
func companionFormerActionFixture(t *testing.T, key string, v2, collision bool) companionClipFixture {
	t.Helper()
	entry := companionTestEntryJSON(key, "clip", "Old authored action", true, "")
	clip := companionTestClipJSON(key, false, "")
	section := `"actions":[` + entry + `]`
	file := companionClipFile(key, companionClipKindClip)
	if v2 {
		entry = companionTestClipV2Entry(key)
		clip = companionTestClipV2(key, `["expr","happy",0.3]`)
		section = `"actions":[` + entry + `]`
		file = companionClipV2File(key)
	}
	if collision {
		section += `,"sentinels":{"` + key + `":` + entry + `}`
	}
	if v2 {
		section = `"clips_v2":{` + section + `}`
	}
	f := newCompanionClipFixture(t, ","+section)
	companionTestWriteFile(t, f.dir, file, []byte(clip))
	return f
}

func companionAssertFormerAction(t *testing.T, f companionClipFixture, key string, v2 bool) {
	t.Helper()
	pack := f.d.companionPacks.reload(f.opts()).byID[companionClipTestPack]
	actions, sentinels := pack.catalog.actions, pack.catalog.sentinels
	if v2 {
		actions, sentinels = pack.catalog.v2.actions, pack.catalog.v2.sentinels
	}
	if len(actions) != 1 || actions[0].Key != key || !actions[0].loaded || sentinels[key].Key != "" {
		t.Fatalf("action lost or redirected: actions=%+v sentinels=%+v warnings=%v", actions, sentinels, pack.info.ClipWarnings)
	}
	obj, err := companionManifestObject(pack)
	if err != nil {
		t.Fatal(err)
	}
	if v2 {
		obj, err = companionClipV2Object(obj)
		if err != nil {
			t.Fatal(err)
		}
	}
	if sentinel, err := companionEntrySentinel(obj, key); err != nil || sentinel {
		t.Fatalf("namespace=%v err=%v", sentinel, err)
	}
}

func TestCompanionFormerSentinelActionsReadWriteConvert(t *testing.T) {
	for _, key := range companionFormerActionKeys {
		for _, initialV2 := range []bool{false, true} {
			label := "v1"
			if initialV2 {
				label = "v2"
			}
			t.Run(key+"/"+label, func(t *testing.T) {
				f := companionFormerActionFixture(t, key, initialV2, false)
				companionAssertFormerAction(t, f, key, initialV2)
				if !initialV2 {
					w := companionTestRequest(f.d, f.cookie, http.MethodGet, companionClipPath(companionClipTestPack, key+companionClipExt)+"?rev="+f.rev(t), "")
					if w.Code != 200 {
						t.Fatalf("legacy GET: %d %s", w.Code, w.Body)
					}
					entry := companionTestEntryJSON(key, "clip", "Edited old action", true, "")
					f.put(t, key, companionTestClipJSON(key, false, ""), entry)
					companionAssertFormerAction(t, f, key, false)
					before := f.file(t, companionClipFile(key, companionClipKindClip))
					w = f.author(http.MethodPost, companionConvertPath(key), f.rev(t), nil)
					if w.Code != 200 {
						t.Fatalf("convert: %d %s", w.Code, w.Body)
					}
					if !bytes.Equal(before, f.file(t, companionClipFile(key, companionClipKindClip))) {
						t.Fatal("legacy backup changed")
					}
					companionAssertFormerAction(t, f, key, true)
				}
				companionTestClipV2Put(t, f, key, companionTestClipV2(key, `["expr","happy",0.7]`))
				companionAssertFormerAction(t, f, key, true)
				w := companionTestRequest(f.d, f.cookie, http.MethodGet, companionTestClipV2Path(key+companionClipV2Ext)+"?rev="+f.rev(t), "")
				if w.Code != 200 {
					t.Fatalf("GET: %d %s", w.Code, w.Body)
				}
				pack := f.pack(t, companionClipTestPack)
				if !pack.catalog.v2.actions[0].Expose || pack.catalog.v2.actions[0].Description != "Companion movement" {
					t.Fatal("action metadata lost during edit or conversion")
				}
				// Studio selection and explicit target_key overwrite must retain actions.
				session := companionStudioBind(t, f)
				if _, err := f.d.CompanionStudioPreview(context.Background(), session.ReplyID, CompanionStudioPreviewCommand{Action: "select", ClipKey: key}); err != nil {
					t.Fatal(err)
				}
				if _, err := f.d.CompanionStudioUnpack(session.ReplyID, "std:motion/nod", key, "", true); err != nil {
					t.Fatalf("Studio action target: %v", err)
				}
				companionAssertFormerAction(t, f, key, true)
				if _, err := f.d.CompanionStudioUnpack(session.ReplyID, "std:motion/"+key, "", key, true); err == nil {
					t.Fatal("sentinel overwrite accepted over action")
				}
				// Agent filesystem sync also retains a declared action.
				companionTestWriteFile(t, f.dir, companionClipV2File(key), []byte(companionTestClipV2(key, `["expr","happy",0.9]`)))
				if err := f.d.NotifyCompanionStudioFiles(session.ReplyID); err != nil {
					t.Fatal(err)
				}
				companionAssertFormerAction(t, f, key, true)
				w = f.author(http.MethodDelete, companionTestClipV2Path(key), f.rev(t), nil)
				if w.Code != 200 {
					t.Fatalf("DELETE: %d %s", w.Code, w.Body)
				}
				f.absent(t, companionClipV2File(key))
				pack = f.d.companionPacks.reload(f.opts()).byID[companionClipTestPack]
				if len(pack.catalog.v2.actions) != 0 || len(pack.catalog.v2.sentinels) != 0 {
					t.Fatal("DELETE left declaration")
				}
			})
		}
	}
}

func TestCompanionFormerSentinelActionImportDelete(t *testing.T) {
	for _, key := range companionFormerActionKeys {
		t.Run(key, func(t *testing.T) {
			f := companionFormerActionFixture(t, key, false, false)
			companionAssertFormerAction(t, f, key, false)
			path := companionPacksRoute + "/studio/clips/import-vrma?key=" + key + "&replace=1&expose=1"
			w := f.author(http.MethodPost, path, f.rev(t), syntheticVRMAGLB())
			if w.Code != 200 {
				t.Fatalf("import: %d %s", w.Code, w.Body)
			}
			companionAssertFormerAction(t, f, key, false)
			w = f.author(http.MethodDelete, companionClipPath(companionClipTestPack, key), f.rev(t), nil)
			if w.Code != 200 {
				t.Fatalf("DELETE: %d %s", w.Code, w.Body)
			}
			f.absent(t, companionClipFile(key, companionClipKindVRMA))
			pack := f.d.companionPacks.reload(f.opts()).byID[companionClipTestPack]
			if len(pack.catalog.actions) != 0 || len(pack.catalog.sentinels) != 0 {
				t.Fatal("DELETE left declaration")
			}
		})
	}
}

func TestCompanionFormerSentinelActionCollisionRefusesMutation(t *testing.T) {
	for _, key := range companionFormerActionKeys {
		for _, v2 := range []bool{false, true} {
			label := "v1"
			if v2 {
				label = "v2"
			}
			t.Run(key+"/"+label, func(t *testing.T) {
				f := companionFormerActionFixture(t, key, v2, true)
				rev := f.rev(t)
				manifest := f.file(t, companionManifestName)
				path := companionClipPath(companionClipTestPack, key)
				entry := companionTestEntryJSON(key, "clip", "Action", true, "")
				clip := companionTestClipJSON(key, false, "")
				file := companionClipFile(key, companionClipKindClip)
				if v2 {
					path = companionTestClipV2Path(key)
					entry = companionTestClipV2Entry(key)
					clip = companionTestClipV2(key, `["expr","happy",0.8]`)
					file = companionClipV2File(key)
				}
				before := f.file(t, file)
				for _, method := range []string{http.MethodPut, http.MethodDelete} {
					w := f.author(method, path, rev, companionTestPutBody(clip, entry))
					if w.Code != http.StatusConflict {
						t.Fatalf("%s: %d %s", method, w.Code, w.Body)
					}
				}
				if !v2 {
					w := f.author(http.MethodPost, companionConvertPath(key), rev, nil)
					if w.Code != http.StatusConflict {
						t.Fatalf("convert: %d %s", w.Code, w.Body)
					}
					w = f.author(http.MethodPost, companionPacksRoute+"/studio/clips/import-vrma?key="+key+"&replace=1", rev, syntheticVRMAGLB())
					if w.Code != http.StatusConflict {
						t.Fatalf("import: %d %s", w.Code, w.Body)
					}
				}
				if !bytes.Equal(manifest, f.file(t, companionManifestName)) || !bytes.Equal(before, f.file(t, file)) || rev != f.rev(t) {
					t.Fatal("refused mutation changed data")
				}
				if len(f.pack(t, companionClipTestPack).info.ClipWarnings) == 0 {
					t.Fatal("collision was silent")
				}
			})
		}
	}
}

func TestCompanionSentinelNamespaceDefaults(t *testing.T) {
	for _, key := range companionSentinelKeys {
		obj, err := parseCompanionOrderedObject([]byte(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		if sentinel, err := companionEntrySentinel(obj, key); err != nil || !sentinel {
			t.Fatalf("%s: sentinel=%v err=%v", key, sentinel, err)
		}
	}
	for _, key := range companionSentinelKeys[:7] {
		raw := `{"actions":[{"key":"` + key + `"}]}`
		obj, err := parseCompanionOrderedObject([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if sentinel, err := companionEntrySentinel(obj, key); err != nil || !sentinel {
			t.Fatalf("reserved %s: sentinel=%v err=%v", key, sentinel, err)
		}
		// Both catalog readers continue to reject the original reserved action names.
		manifest := companionObject{"actions": json.RawMessage(`[` + companionTestEntryJSON(key, "clip", "Old reserved", true, "") + `]`)}
		cat, _ := parseCompanionClipCatalog(manifest)
		if len(cat.actions) > 0 {
			t.Fatal("reserved action admitted")
		}
	}
	// New names without an action declaration still require explicit sentinel import.
	f := newCompanionClipFixture(t, "")
	key := companionFormerActionKeys[0]
	w := f.author(http.MethodPost, companionPacksRoute+"/studio/clips/import-vrma?key="+key, f.rev(t), syntheticVRMAGLB())
	if w.Code != 400 || !strings.Contains(w.Body.String(), "sentinel=1") {
		t.Fatalf("undeclared routing: %d %s", w.Code, w.Body)
	}
}

// Compare the same transaction on a conventional action and every new anchor.
// The resolver operates on retained manifest bytes and adds no filesystem work.
func TestCompanionFormerSentinelActionFileOperations(t *testing.T) {
	for _, v2 := range []bool{false, true} {
		measure := func(key string) map[string]int {
			f := companionFormerActionFixture(t, key, v2, false)
			rev := f.rev(t)
			path := companionClipPath(companionClipTestPack, key)
			entry := companionTestEntryJSON(key, "clip", "Edited metadata", true, "")
			clip := companionTestClipJSON(key, true, "")
			if v2 {
				path = companionTestClipV2Path(key)
				entry = companionTestClipV2Entry(key)
				clip = companionTestClipV2(key, `["expr","happy",0.8]`)
			}
			ops := map[string]int{}
			f.d.companionPacks.trace = func(op string) { ops[op]++ }
			w := f.author(http.MethodPut, path, rev, companionTestPutBody(clip, entry))
			f.d.companionPacks.trace = nil
			if w.Code != 200 {
				t.Fatalf("%s: %d %s", key, w.Code, w.Body)
			}
			return ops
		}
		baseline := measure("hello")
		for _, key := range companionFormerActionKeys {
			got := measure(key)
			if !maps.Equal(got, baseline) {
				t.Fatalf("v2=%v %s: ops=%v baseline=%v", v2, key, got, baseline)
			}
		}
		t.Logf("v2=%v: conventional and all eight existing actions: %v", v2, baseline)
	}
}

func TestCompanionFormerSentinelActionValidation(t *testing.T) {
	key := "reaction"
	f := companionFormerActionFixture(t, key, false, false)
	rev := f.rev(t)
	before := f.file(t, companionManifestName)
	for _, entry := range []string{
		companionTestEntryJSON("other", "clip", "Other action", true, ""),
		strings.Replace(companionTestEntryJSON(key, "clip", "Action", true, ""), "Action", `Bad\u0001description`, 1),
		`{"kind":"clip","file":"clips/reaction.clip.json"}`,
	} {
		w := f.author(http.MethodPut, companionClipPath(companionClipTestPack, key), rev, companionTestPutBody("", entry))
		if w.Code != 400 {
			t.Fatalf("invalid action: %d %s", w.Code, w.Body)
		}
	}
	if !bytes.Equal(before, f.file(t, companionManifestName)) {
		t.Fatal("invalid action changed manifest")
	}
}
