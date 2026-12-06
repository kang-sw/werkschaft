package wsi18n

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestRigStudioLimbSupplementalKeysAcrossAllLocales(t *testing.T) {
	if got := len(Languages()); got != 11 {
		t.Fatalf("locale count = %d, want 11", got)
	}
	raw, err := supplementalFS.ReadFile("supplemental/rig_studio_limbs.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) >= 40960 {
		t.Fatalf("rig_studio_limbs.json size %d >= 40960", len(raw))
	}
	var bundle map[string]map[string]string
	if err := json.Unmarshal(raw, &bundle); err != nil {
		t.Fatal(err)
	}
	en := bundle[Default]
	if len(en) == 0 {
		t.Fatal("missing English entries in rig_studio_limbs.json")
	}
	limbPanelSrc, err := os.ReadFile("../../frontend/src/lib/companion-rig-studio-author/limb-panel.ts")
	if err != nil {
		t.Fatal(err)
	}
	for k := range en {
		if !strings.Contains(string(limbPanelSrc), `"`+k+`"`) {
			t.Errorf("key %q in rig_studio_limbs.json is not referenced in limb-panel.ts", k)
		}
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
			if got := T(lang.Code, k, "hand_l", "0.50"); got != Fill(val, "hand_l", "0.50") {
				t.Errorf("%s: T(%q) = %q, want %q", lang.Code, k, got, Fill(val, "hand_l", "0.50"))
			}
			if k == "js.companion.rig_studio.limb.owner_cue" {
				if strings.Count(val, "{0}") != 1 || strings.Contains(T(lang.Code, k, "hand_l"), "{0}") {
					t.Errorf("%s: owner_cue placeholder invalid: %q", lang.Code, val)
				}
			}
			if k == "js.companion.rig_studio.limb.owner_label" {
				filled := T(lang.Code, k, "ik:hand_l", "0.50")
				if strings.Count(val, "{0}") != 1 || strings.Count(val, "{1}") != 1 || strings.Contains(filled, "{0}") || strings.Contains(filled, "{1}") {
					t.Errorf("%s: owner_label placeholders invalid: %q", lang.Code, val)
				}
			}
		}
	}
}
