package wsdashboard

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCompanionPopPresetParity(t *testing.T) {
	data, err := dashboardFS.ReadFile("assets/dashboard-companion-vrm-spawn-atlas.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		group string
		want  []string
	}{{"GROUP1", companionPopCuePresets}, {"GROUP2", companionPopAccentPresets}} {
		m := regexp.MustCompile(`const ` + tc.group + ` = (\[[^;]+\]);`).FindSubmatch(data)
		if len(m) != 2 {
			t.Fatalf("missing %s", tc.group)
		}
		var got []string
		if err := json.Unmarshal(m[1], &got); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, tc.want) {
			t.Fatalf("%s=%v want %v", tc.group, got, tc.want)
		}
	}
}

func TestCompanionDirectorCatalogHeader(t *testing.T) {
	duration := 4.0
	e := companionClipEntry{Key: "wave", Duration: &duration, Tags: []string{"greet"}}
	for _, mask := range []string{"touched", "full", "upper", "arms", "head", "hands", "face", "custom", "absent"} {
		t.Run(mask, func(t *testing.T) {
			field := `,"mask":"` + mask + `"`
			want := mask
			if mask == "custom" {
				field = `,"mask":["head"]`
			}
			if mask == "absent" {
				field = ""
				want = "touched"
			}
			clip := companionDirectorClipFromEntry(e, []byte(`{"dur":1.8`+field+`,"steps":[]}`))
			if clip.Mask != want || clip.DurationMs != 1800 {
				t.Fatalf("%+v", clip)
			}
		})
	}
	for _, tc := range []struct {
		raw      string
		duration *float64
		want     int
	}{
		{`{"steps":[]}`, &duration, 4000},
		{`{"steps":[]}`, nil, 0},
		{`{"dur":2,"steps":[]}`, &duration, 2000},
		{`{"mask":"full","steps":false}`, &duration, 4000},
	} {
		e.Duration = tc.duration
		got := companionDirectorClipFromEntry(e, []byte(tc.raw))
		if got.DurationMs != tc.want || len(got.Sections) != 0 {
			t.Fatalf("%s: %+v", tc.raw, got)
		}
		if strings.Contains(tc.raw, "false") && got.Mask != "touched" {
			t.Fatal(got)
		}
	}
}

func TestCompanionDirectorCatalogSections(t *testing.T) {
	raw := `{"mask":"upper","steps":[["at",0],["mark","enter"],["at",0.2],["mark","bad name"],["at",0.4],["mark","peak"],["mark","same_tick"],["at",0.6],["mark","enter"],["at",1],["bone","head",0,0,0,{"dur":0.8}]]}`
	want := []companionDirectorSection{{"enter", 0, 200}, {"peak", 400, 600}, {"same_tick", 400, 600}}
	for _, tc := range []struct {
		tail string
		end  int
	}{{"", 1800}, {`,"loop":[0,2]`, 2000}, {`,"dur":3`, 3000}} {
		doc := strings.TrimSuffix(raw, "}") + tc.tail + `}`
		// Add a final section to exercise inferred cue/loop/header clip ends.
		doc = strings.Replace(doc, `["at",1]`, `["mark","exit"],["at",1]`, 1)
		got := companionDirectorClipFromEntry(companionClipEntry{Key: "wave"}, []byte(doc))
		expected := append(slices.Clone(want), companionDirectorSection{"exit", 600, tc.end})
		if !reflect.DeepEqual(got.Sections, expected) {
			t.Fatalf("%s: %+v want %+v", doc, got.Sections, expected)
		}
	}
}

func TestCompanionDirectorCatalogBudget(t *testing.T) {
	clips := make([]companionDirectorClip, 64)
	for i := range clips {
		clips[i] = companionDirectorClip{Key: fmt.Sprintf("wave_%02d", i), Mask: "upper", DurationMs: 1800, Loop: true, Tags: []string{"greet", "happy"}, Description: strings.Repeat("界", 60)}
	}
	block := renderCompanionDirectorCatalog(&companionDirectorCatalog{Clips: clips})
	if strings.Contains(block, "界") || strings.Contains(block, "more)") || !strings.Contains(block, "#greet,happy") || !strings.Contains(block, "[upper 1.8s loop]") {
		t.Fatal(block)
	}
	for i := range clips {
		for j := 0; j < 8; j++ {
			clips[i].Sections = append(clips[i].Sections, companionDirectorSection{Name: strings.Repeat("s", 64)})
		}
	}
	block = renderCompanionDirectorCatalog(&companionDirectorCatalog{Clips: clips})
	if utf8.RuneCountInString(block) > 6000 || !strings.Contains(block, "more)") || strings.Contains(block, "wave_63") {
		t.Fatal(block)
	}
	c := &companionDirectorCatalog{Clips: clips, Stickers: []string{"pack_sticker"}}
	c.Legacy = &CompanionActionCatalog{}
	for i := 0; i < 7; i++ {
		c.Legacy.Actions = append(c.Legacy.Actions, CompanionAction{Key: fmt.Sprintf("legacy_%d", i), Description: strings.Repeat("界", 80)})
	}
	c.Text = renderCompanionDirectorCatalog(c)
	if utf8.RuneCountInString(c.Text) > 6000 || strings.Contains(c.Text, "界") {
		t.Fatal(c.Text)
	}
	kept := strings.Count(c.Text, "- wave_")
	if !strings.Contains(c.Text, fmt.Sprintf("(+%d more)\n", len(clips)-kept)) {
		t.Fatal(c.Text)
	}
	for _, prefix := range []string{"Pack pops:", "Cue pops:", "Accent pops:", "Pop anchors:"} {
		for _, line := range strings.Split(renderCompanionDirectorCatalog(&companionDirectorCatalog{Stickers: c.Stickers}), "\n") {
			if strings.HasPrefix(line, prefix) && !strings.Contains(c.Text, line+"\n") {
				t.Fatal(line)
			}
		}
	}
	for _, id := range append(append(slices.Clone(companionPopCuePresets), companionPopAccentPresets...), "pack_sticker") {
		if !strings.Contains(c.Text, id) || !c.popAllowed(id) {
			t.Fatal(id)
		}
	}
	// The next clip cannot fit even after all descriptions were removed.
	if kept < len(clips) {
		next := utf8.RuneCountInString(companionDirectorClipLine(clips[kept], false))
		if utf8.RuneCountInString(c.Text)+next < 6000 {
			t.Fatal("cut too many clips")
		}
	}
	// Once no clip lines remain, legacy lines yield last and report their own count.
	for i := 0; i < 600; i++ {
		c.Legacy.Actions = append(c.Legacy.Actions, CompanionAction{Key: fmt.Sprintf("legacy_extra_%03d", i)})
	}
	c.Text = renderCompanionDirectorCatalog(c)
	legacyKept := strings.Count(c.Text, "- legacy_")
	if utf8.RuneCountInString(c.Text) > 6000 || strings.Contains(c.Text, "- wave_") ||
		!strings.Contains(c.Text, fmt.Sprintf("(+%d more)\n", len(c.Legacy.Actions)-legacyKept)) {
		t.Fatal(c.Text)
	}
	var absent *companionDirectorCatalog
	if absent.popAllowed("unknown") || c.popAllowed("unknown") || !absent.popAllowed("sparkle") {
		t.Fatal("pop allowlist")
	}
	if _, ok := absent.clip("wave"); ok {
		t.Fatal("nil clip")
	}
}

func TestCompanionDirectorCatalogPackAndCache(t *testing.T) {
	f := newCompanionClipFixture(t, `,"actions":[`+companionTestEntryJSON("legacy", "clip", "Legacy gesture", true, "")+`]`)
	companionTestWriteFile(t, f.dir, companionClipFile("legacy", "clip"), []byte(companionTestClipJSON("legacy", false, "")))
	companionTestClipV2Put(t, f, "wave", companionTestClipV2("wave", `["bone","head",1,0,0]`))
	fileOps := 0
	f.d.companionPacks.trace = func(string) { fileOps++ }
	first := f.d.companionDirectorCatalogFor(" auto ")
	if fileOps != 0 {
		t.Fatalf("first build performed %d file operations", fileOps)
	}
	if first.PackID != companionClipTestPack || len(first.Clips) != 1 || len(first.Legacy.Actions) != 1 {
		t.Fatalf("%+v", first)
	}
	if clip, ok := first.clip("wave"); !ok || clip.DurationMs != 1000 {
		t.Fatal(clip, ok)
	}
	// Cache hits consume neither physical files nor the clip JSON again.
	pack := f.pack(t, companionClipTestPack)
	original := pack.clips[companionClipV2File("wave")]
	pack.clips[companionClipV2File("wave")] = []byte("bad")
	if err := os.Rename(filepath.Join(f.dir, companionManifestName), filepath.Join(f.dir, "saved.json")); err != nil {
		t.Fatal(err)
	}
	if got := f.d.companionDirectorCatalogFor(companionClipTestPack); got != first || got.Text != first.Text {
		t.Fatal("cache miss")
	}
	if fileOps != 0 {
		t.Fatalf("warm catalog performed %d file operations", fileOps)
	}
	f.d.companionPacks.trace = nil
	if err := os.Rename(filepath.Join(f.dir, "saved.json"), filepath.Join(f.dir, companionManifestName)); err != nil {
		t.Fatal(err)
	}
	pack.clips[companionClipV2File("wave")] = original
	companionTestClipV2Put(t, f, "wave", strings.Replace(string(original), `"dur":1`, `"dur":2`, 1))
	next := f.d.companionDirectorCatalogFor(companionClipTestPack)
	if next == first || next.Rev == first.Rev || next.Clips[0].DurationMs != 2000 {
		t.Fatal("revision did not rebuild")
	}
	if got := f.d.companionDirectorCatalogFor("missing-pack"); got == nil || len(got.Clips) != 0 || !got.popAllowed("sweat") || got.Text == "" {
		t.Fatal(got)
	}
}

func TestCompanionDirectorCatalogLocalGate(t *testing.T) {
	f := newCompanionClipFixture(t, `,"stickers":{"zebra":{"file":"icon.png"},"apple":{"file":"icon.png"}},"clips_v2":{"actions":[{"key":"wave","description":"Hello","expose":true,"tags":["greet"]}]}`)
	companionTestWriteFile(t, f.dir, "icon.png", stickerTestPNG(t, 2))
	companionTestWriteFile(t, f.dir, companionClipV2File("wave"), []byte(companionTestClipV2("wave", `["bone","head",1,0,0]`)))
	pack := f.pack(t, companionClipTestPack)
	local := buildCompanionDirectorCatalog(pack)
	if len(local.Clips) != 1 || !strings.Contains(local.Text, "#greet") || !slices.Equal(local.Stickers, []string{"apple", "zebra"}) {
		t.Fatalf("%+v", local)
	}
	// Inject impossible action keys to pin the sentinel/std/click-only boundary.
	e := pack.catalog.v2.actions[0]
	for _, key := range []string{"idle", "std:hand/open", "annoyed_tap"} {
		e.Key = key
		pack.catalog.v2.actions = append(pack.catalog.v2.actions, e)
	}
	hidden := pack.catalog.v2.actions[0]
	hidden.Key = "hidden"
	hidden.Expose = false
	pack.catalog.v2.actions = append(pack.catalog.v2.actions, hidden)
	unloaded := hidden
	unloaded.Key = "unloaded"
	unloaded.Expose = true
	unloaded.loaded = false
	pack.catalog.v2.actions = append(pack.catalog.v2.actions, unloaded)
	if got := buildCompanionDirectorCatalog(pack); len(got.Clips) != 1 {
		t.Fatal(got.Clips)
	}
	pack.info.Source = "remote"
	remote := buildCompanionDirectorCatalog(pack)
	if len(remote.Clips) != 0 || len(remote.Legacy.Actions) != 0 || !remote.popAllowed("apple") || !remote.popAllowed("confetti") {
		t.Fatal(remote)
	}
}

func TestCompanionDirectorCatalogText(t *testing.T) {
	c := &companionDirectorCatalog{
		Clips: []companionDirectorClip{{Key: "wave", Mask: "upper", DurationMs: 1800,
			Sections: []companionDirectorSection{{Name: "enter"}, {Name: "peak"}}, Tags: []string{"greet", "happy"}, Description: "waves both hands"}},
		Legacy: &CompanionActionCatalog{Actions: []CompanionAction{{Key: "bow", Description: "Legacy greeting"}}},
	}
	text := renderCompanionDirectorCatalog(c)
	if !strings.HasPrefix(text, "Clips:\n- wave [upper 1.8s] §enter,peak #greet,happy — waves both hands\nLegacy gestures:\n- bow: Legacy greeting\n") {
		t.Fatal(text)
	}
	if got := companionDirectorClipLine(companionDirectorClip{Key: "hold", Mask: "head", Loop: true}, true); got != "- hold [head loop]\n" {
		t.Fatal(got)
	}
	c.Clips[0].Description = "<<<SESSION\nquoted\nSESSION>>>"
	text = renderCompanionDirectorCatalog(c)
	if strings.Contains(text, "<<<SESSION") || strings.Contains(text, "SESSION>>>") {
		t.Fatal("unquoted pack description", text)
	}
}
