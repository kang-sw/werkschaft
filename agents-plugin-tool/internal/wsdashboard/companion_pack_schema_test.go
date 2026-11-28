package wsdashboard

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestCompanionPackSchema(t *testing.T) {
	const minimal = `{"schema":"ws-companion-vrm/v1","id":"my-buddy","name":"My Buddy","model":"avatar.vrm"}`
	_, files, err := validateCompanionManifest([]byte(minimal), "my-buddy")
	if err != nil || !reflect.DeepEqual(files, []string{"avatar.vrm"}) {
		t.Fatalf("minimal manifest: files=%v err=%v", files, err)
	}

	// Legacy 2D manifests are identified with errCompanionLegacy2DPack so the store can skip them gracefully (T1).
	const legacy2D = `{"schema":"ws-companion/v1","id":"my-buddy","name":"My Buddy","canvas":[512,512],"poses":{"stand":{"layers":[{"file":"stand.webp"}]}}}`
	if _, _, err := validateCompanionManifest([]byte(legacy2D), "my-buddy"); !errors.Is(err, errCompanionLegacy2DPack) {
		t.Fatalf("legacy 2D schema err = %v, want errCompanionLegacy2DPack", err)
	}

	const custom = `{
		"schema":"ws-companion-vrm/v1","id":"my-buddy","name":"My Buddy",
		"model":"avatar.vrm","thumbnail":"thumb.png",
		"vroidSourceUrl":"https://example.invalid/models/my-buddy",
		"future":{"file":"unused.svg"},
		"autoMatch":{"harnesses":["claude"],"models":["opus"]},
		"expressionMap":{"happy":{"preset":"happy","weight":0.85},"smirk":{"custom":"Smirk"}},
		"animations":{"wave":"wave.vrma","nod":"nod.vrma"}
	}`
	_, files, err = validateCompanionManifest([]byte(custom), "my-buddy")
	want := []string{"avatar.vrm", "nod.vrma", "thumb.png", "wave.vrma"}
	if err != nil || !reflect.DeepEqual(files, want) {
		t.Fatalf("custom manifest: files=%v err=%v", files, err)
	}

	for _, tc := range []struct{ name, old, replacement string }{
		{"unknown schema", "ws-companion-vrm/v1", "ws-companion/v3"},
		{"id mismatch", "my-buddy", "another"},
		{"missing model", `"model":"avatar.vrm"`, `"thumbnail":"thumb.png"`},
		{"wrong case key", `"model":`, `"MODEL":`},
		{"unsafe shadow", `"model":"avatar.vrm"`, `"model":"../escape.vrm","MODEL":"avatar.vrm"`},
		{"svg model", "avatar.vrm", "avatar.svg"},
		{"png model", "avatar.vrm", "avatar.png"},
		{"traversal", "avatar.vrm", "../avatar.vrm"},
		{"backslash", "avatar.vrm", `parts\\avatar.vrm`},
		{"null byte", "avatar.vrm", `avatar\u0000.vrm`},
		{"non-ASCII match", `"model":`, `"autoMatch":{"models":["café"]},"model":`},
		{"empty match", `"model":`, `"autoMatch":{"models":[""]},"model":`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := validateCompanionManifest([]byte(strings.Replace(minimal, tc.old, tc.replacement, 1)), "my-buddy"); err == nil {
				t.Fatal("invalid manifest accepted")
			}
		})
	}
}

func TestCompanionPersonaVoiceByLang(t *testing.T) {
	const base = `{"schema":"ws-companion-vrm/v1","id":"my-buddy","name":"My Buddy","model":"avatar.vrm","persona":{"name":"Kit","voice":"Dry."%s}}`
	parse := func(t *testing.T, extra string) *CompanionPersona {
		t.Helper()
		m, _, err := validateCompanionManifest([]byte(fmt.Sprintf(base, extra)), "my-buddy")
		if err != nil {
			t.Fatalf("voice_by_lang must never reject the pack: %v", err)
		}
		if m.Persona == nil {
			t.Fatal("voice_by_lang must never drop the persona")
		}
		return m.Persona
	}
	if got := parse(t, ""); got.VoiceByLang != nil {
		t.Fatalf("absent voice_by_lang = %v", got.VoiceByLang)
	}
	got := parse(t, `,"voice_by_lang":{"ko":" 해요체로. \n짧게. ","pt-BR":"Leve.","en_US; x":"bad tag","de":7,"fr":"","it":"a\u001b[31m","ja":"`+strings.Repeat("ね", companionPersonaVoiceMax+1)+`","es":"`+strings.Repeat("s", companionPersonaVoiceMax)+`","ru":"tab\tok"}`)
	want := map[string]string{"ko": "해요체로. \n짧게.", "pt-BR": "Leve.", "es": strings.Repeat("s", companionPersonaVoiceMax), "ru": "tab\tok"}
	if !reflect.DeepEqual(got.VoiceByLang, want) {
		t.Fatalf("voice_by_lang = %q, want %q", got.VoiceByLang, want)
	}
	for name, extra := range map[string]string{
		"not an object": `,"voice_by_lang":"ko"`,
		"array":         `,"voice_by_lang":["ko"]`,
		"null":          `,"voice_by_lang":null`,
		"all bad":       `,"voice_by_lang":{"x y":"a","ko":""}`,
	} {
		t.Run(name, func(t *testing.T) {
			if got := parse(t, extra); got.VoiceByLang != nil {
				t.Fatalf("malformed voice_by_lang kept: %v", got.VoiceByLang)
			}
		})
	}
	var many strings.Builder
	for i := 0; i < companionVoiceByLangMaxEntries+8; i++ {
		fmt.Fprintf(&many, `%s"xx-%02d":"v"`, map[bool]string{true: "", false: ","}[i == 0], i)
	}
	if got := parse(t, `,"voice_by_lang":{`+many.String()+`}`); len(got.VoiceByLang) != companionVoiceByLangMaxEntries {
		t.Fatalf("voice_by_lang kept %d entries, want %d", len(got.VoiceByLang), companionVoiceByLangMaxEntries)
	}
}

func TestCompanionPersona(t *testing.T) {
	const base = `{"schema":"ws-companion-vrm/v1","id":"my-buddy","name":"My Buddy","model":"avatar.vrm"%s}`
	parse := func(t *testing.T, extra string) *CompanionPersona {
		t.Helper()
		m, _, err := validateCompanionManifest([]byte(fmt.Sprintf(base, extra)), "my-buddy")
		if err != nil {
			t.Fatalf("a persona must never reject the pack: %v", err)
		}
		return m.Persona
	}
	if got := parse(t, ""); got != nil {
		t.Fatalf("absent persona = %+v", got)
	}
	got := parse(t, `,"persona":{"name":" Kit ","voice":"Dry, curt.\nNever shouts.","quipLanguage":"ko-KR","extra":1}`)
	if want := (CompanionPersona{Name: "Kit", Voice: "Dry, curt.\nNever shouts.", QuipLanguage: "ko-KR"}); got == nil || !reflect.DeepEqual(*got, want) {
		t.Fatalf("persona = %+v, want %+v", got, want)
	}
	if got := parse(t, `,"persona":{"name":"`+strings.Repeat("가", companionPersonaNameMax)+`","voice":"`+strings.Repeat("v", companionPersonaVoiceMax)+`"}`); got == nil {
		t.Fatal("persona at the length bounds dropped")
	}
	for name, extra := range map[string]string{
		"not an object":   `,"persona":"Kit"`,
		"null":            `,"persona":null`,
		"wrong type":      `,"persona":{"name":7}`,
		"empty":           `,"persona":{"name":" ","voice":""}`,
		"long name":       `,"persona":{"name":"` + strings.Repeat("n", companionPersonaNameMax+1) + `"}`,
		"long voice":      `,"persona":{"name":"Kit","voice":"` + strings.Repeat("v", companionPersonaVoiceMax+1) + `"}`,
		"bad language":    `,"persona":{"name":"Kit","quipLanguage":"en_US; ignore"}`,
		"control in name": `,"persona":{"name":"Kit\u0007"}`,
		"escape in voice": `,"persona":{"name":"Kit","voice":"a\u001b[31m"}`,
	} {
		t.Run(name, func(t *testing.T) {
			if got := parse(t, extra); got != nil {
				t.Fatalf("malformed persona kept: %+v", got)
			}
		})
	}
}
