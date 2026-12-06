package wsi18n

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestRigStudioDirectSupplementalKeysAcrossAllLocales(t *testing.T) {
	if got := len(Languages()); got != 11 {
		t.Fatalf("locale count = %d, want 11", got)
	}
	raw, err := supplementalFS.ReadFile("supplemental/rig_studio_direct.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) >= 40960 {
		t.Fatalf("rig_studio_direct.json size %d >= 40960", len(raw))
	}
	var bundle map[string]map[string]string
	if err := json.Unmarshal(raw, &bundle); err != nil {
		t.Fatal(err)
	}
	en := bundle[Default]
	if len(en) == 0 {
		t.Fatal("missing English entries in rig_studio_direct.json")
	}
	var src strings.Builder
	for _, file := range []string{"limb-viewport.ts", "viewport-shortcuts.ts"} {
		b, err := os.ReadFile("../../frontend/src/lib/companion-rig-studio-author/" + file)
		if err != nil {
			t.Fatal(err)
		}
		src.Write(b)
	}
	for k := range en {
		if !strings.HasPrefix(k, "js.companion.rig_studio.direct.") {
			t.Errorf("key %q outside js.companion.rig_studio.direct.", k)
		}
		if !strings.Contains(src.String(), `"`+k+`"`) {
			t.Errorf("key %q in rig_studio_direct.json is not referenced in limb-viewport.ts or viewport-shortcuts.ts", k)
		}
	}
	placeholders := map[string]int{
		"js.companion.rig_studio.direct.lock_axis":   1,
		"js.companion.rig_studio.direct.lock_plane":  1,
		"js.companion.rig_studio.direct.drag_status": 2,
	}
	for _, lang := range Languages() {
		entries := bundle[lang.Code]
		if len(entries) != len(en) {
			t.Errorf("%s: has %d keys, want %d", lang.Code, len(entries), len(en))
		}
		for k, enVal := range en {
			val, ok := entries[k]
			if !ok || strings.TrimSpace(val) == "" {
				t.Errorf("%s: missing or empty translation for %s", lang.Code, k)
				continue
			}
			if lang.Code != Default && val == enVal {
				t.Errorf("%s: untranslated label %s = %q", lang.Code, k, val)
			}
			n := placeholders[k]
			filled := T(lang.Code, k, "X", "Y")
			if strings.Count(val, "{0}") != min(n, 1) || strings.Count(val, "{1}") != max(n-1, 0) ||
				strings.Contains(filled, "{0}") || strings.Contains(filled, "{1}") {
				t.Errorf("%s: %s placeholders invalid: %q", lang.Code, k, val)
			}
		}
	}
}
