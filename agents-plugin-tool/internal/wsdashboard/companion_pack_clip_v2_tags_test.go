package wsdashboard

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestCompanionClipV2Tags(t *testing.T) {
	for _, tc := range []struct {
		name, field string
		want        []string
		warnings    int
	}{
		{"old", "", nil, 0},
		{"valid", `,"tags":["greet","happy_2"]`, []string{"greet", "happy_2"}, 0},
		{"invalid", `,"tags":["good","Bad",42,null,"bad-tag","good",""]`, []string{"good"}, 6},
		{"over eight", `,"tags":["a","b","c","d","e","f","g","h","i"]`, []string{"a", "b", "c", "d", "e", "f", "g", "h"}, 1},
		{"object", `,"tags":{}`, nil, 1},
		{"null", `,"tags":null`, nil, 1},
		{"string", `,"tags":"happy"`, nil, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			obj, err := parseCompanionObject([]byte(`{"clips_v2":{"actions":[{"key":"hello","expose":true` + tc.field + `}]}}`))
			if err != nil {
				t.Fatal(err)
			}
			warn := &companionClipWarnings{}
			cat := parseCompanionClipV2Catalog(obj, warn)
			if len(cat.actions) != 1 || !slices.Equal(cat.actions[0].Tags, tc.want) || len(warn.list) != tc.warnings {
				t.Fatalf("actions=%+v warnings=%v", cat.actions, warn.list)
			}
			for _, warning := range warn.list {
				if !strings.HasPrefix(warning, "clips_v2.actions.hello:") {
					t.Fatal(warning)
				}
			}
		})
	}
}

func TestCompanionClipV2TagsStudioRoundTrip(t *testing.T) {
	f := newCompanionClipFixture(t, "")
	clip := companionTestClipV2("hello", `["bone","head",1,0,0]`)
	entry := `{"key":"hello","description":"Hello","expose":true,"tags":["greet","happy"]}`
	put := func(entry, clip string) {
		t.Helper()
		w := f.author(http.MethodPut, companionTestClipV2Path("hello"), f.rev(t), companionTestPutBody(clip, entry))
		if w.Code != http.StatusOK {
			t.Fatalf("PUT %d %s", w.Code, w.Body)
		}
	}
	put(entry, clip)
	// The Studio editor sends editable fields without pack-authored tags.
	put(`{"key":"hello","description":"Updated","expose":true}`, "")
	pack := f.d.companionPacks.reload(f.opts()).byID[companionClipTestPack]
	if !slices.Equal(pack.catalog.v2.actions[0].Tags, []string{"greet", "happy"}) {
		t.Fatal(pack.catalog.v2.actions)
	}
	var manifest struct {
		Clips struct{ Actions []struct{ Tags []string } } `json:"clips_v2"`
	}
	if err := json.Unmarshal(f.file(t, companionManifestName), &manifest); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(manifest.Clips.Actions[0].Tags, []string{"greet", "happy"}) {
		t.Fatal(manifest)
	}
	// Unrelated legacy writes must retain the v2 subtree too.
	f.put(t, "legacy", companionTestClipJSON("legacy", false, ""), companionTestEntryJSON("legacy", "clip", "Legacy", false, ""))
	if !slices.Equal(f.pack(t, companionClipTestPack).catalog.v2.actions[0].Tags, []string{"greet", "happy"}) {
		t.Fatal("legacy write lost tags")
	}
	put(`{"key":"hello","tags":[]}`, "")
	if len(f.pack(t, companionClipTestPack).catalog.v2.actions[0].Tags) != 0 {
		t.Fatal("explicit empty tags not applied")
	}
}
