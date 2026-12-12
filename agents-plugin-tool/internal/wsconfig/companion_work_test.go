package wsconfig

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func companionWorkTestOptions(t *testing.T) Options {
	t.Helper()
	CloseWatchers()
	t.Cleanup(CloseWatchers)
	return Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir()}
}

func companionWorkReadBytes(t *testing.T, opts Options) []byte {
	t.Helper()
	path, err := GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestCompanionWorkChoiceValidation(t *testing.T) {
	for _, choice := range []CompanionModelChoice{
		{Harness: "codex", Model: "gpt-5", Effort: "high"},
		{Harness: "codex", Model: ""},
		{Harness: "codex", Model: "", Effort: "high"},
		{Harness: "claude", Model: "", Effort: "high"},
		{Harness: "claude", Model: "opus[1m]"},
		{Harness: "agy", Model: "gemini-4"},
		{Harness: "werk", Provider: "openai", Model: "gpt-5"},
		{Harness: "werk", Provider: "openrouter", Model: "org/model:free"},
		{Harness: "werk", Provider: "local/desk-2", Model: "model"},
	} {
		if err := ValidateCompanionModelChoice(choice); err != nil {
			t.Errorf("valid %+v: %v", choice, err)
		}
	}
	for _, choice := range []CompanionModelChoice{
		{}, {Harness: "unknown", Model: "model"}, {Harness: "Codex", Model: "model"},
		{Harness: "codex", Model: " model"}, {Harness: "codex", Model: "model;sh"},
		{Harness: "codex", Model: "https://example.com/model"}, {Harness: "codex", Model: strings.Repeat("m", 129)},
		{Harness: "codex", Model: "model", Effort: "HIGH"},
		{Harness: "codex", Model: "", Effort: "HIGH"},
		{Harness: "codex", Model: "", Provider: "openai"},
		{Harness: "codex", Model: "model", Provider: "openai"},
		{Harness: "werk", Model: "model", Provider: "https://example.com"},
		{Harness: "werk", Model: "model", Provider: "other"},
		{Harness: "werk", Model: "model", Provider: "local/Upper"},
		{Harness: "werk", Model: "model", Provider: "local/../secret"},
	} {
		if err := ValidateCompanionModelChoice(choice); err == nil {
			t.Errorf("invalid accepted: %+v", choice)
		}
	}
	for _, token := range []string{"companion.d", "companion.d-", "companion.d-bad!", " COMPANION.D-123 ", "companion.d-abcdefghijklmn"} {
		if !IsCompanionWorkMarker(token) {
			t.Errorf("marker attempt missed: %q", token)
		}
	}
	for _, token := range []string{"companion", "companion.deep", "companion.medium", "companion.design", "direct", "codex.medium", "auto", ""} {
		if IsCompanionWorkMarker(token) {
			t.Errorf("preset classified as marker: %q", token)
		}
	}
}

func TestCompanionWorkActivePairStrict(t *testing.T) {
	const marker = "companion.d-abcdefghijklmn"
	const record = `{"pair_id":"abcdefghijklmn","harness":"werk","provider":"local/desk","model":"org/model","effort":"high"}`
	want := CompanionModelChoice{Harness: "werk", Provider: "local/desk", Model: "org/model", Effort: "high"}
	for _, tc := range []struct {
		name, scalar, binding string
		active                bool
	}{
		{"valid", marker, record, true},
		{"same bytes restored", marker, record, true},
		{"preset disables", "auto", record, false},
		{"reset disables", "", record, false},
		{"bare", marker, "", false},
		{"mismatch", "companion.d-zzzzzzzzzzzzzz", record, false},
		{"case marker", strings.ToUpper(marker), record, false},
		{"short id", "companion.d-a", `{"pair_id":"a","harness":"codex","model":"m"}`, false},
		{"extra key", marker, strings.TrimSuffix(record, "}") + `,"endpoint":"https://example.com"}`, false},
		{"duplicate", marker, strings.TrimSuffix(record, "}") + `,"model":"other"}`, false},
		{"case field", marker, strings.Replace(record, "harness", "Harness", 1), false},
		{"null optional", marker, strings.Replace(record, `"high"`, "null", 1), false},
		{"bad harness", marker, strings.Replace(record, "werk", "unknown", 1), false},
		{"trailing", marker, record + " {}", false},
		{"null", marker, "null", false},
		{"array", marker, "[]", false},
		{"number", marker, `{"pair_id":42}`, false},
		{"malformed", marker, "{", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Config{Overrides: map[string]string{ItemCompanionWorkTier: tc.scalar}, StructuredOverrides: map[string]json.RawMessage{ItemCompanionWorkBinding: json.RawMessage(tc.binding)}}
			got, active := ActiveCompanionWorkChoice(cfg)
			if active != tc.active || active && got != want || !active && got != (CompanionModelChoice{}) {
				t.Fatalf("active=%v choice=%+v", active, got)
			}
		})
	}
}

func TestCompanionWorkHarnessDefaultPairStrict(t *testing.T) {
	const marker = "companion.d-abcdefghijklmn"
	for _, tc := range []struct {
		name, field string
		active      bool
	}{
		{"explicit empty", `,"model":""`, true},
		{"missing model is malformed", "", false},
		{"null model", `,"model":null`, false},
		{"non-string model", `,"model":0`, false},
		{"duplicate empty model", `,"model":"","model":""`, false},
		{"case variant", `,"Model":""`, false},
		{"malformed nonempty model", `,"model":" "`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{"pair_id":"abcdefghijklmn","harness":"codex","effort":"high"` + tc.field + "}"
			cfg := Config{
				Overrides:           map[string]string{ItemCompanionWorkTier: marker},
				StructuredOverrides: map[string]json.RawMessage{ItemCompanionWorkBinding: json.RawMessage(raw)},
			}
			got, active := ActiveCompanionWorkChoice(cfg)
			want := CompanionModelChoice{Harness: "codex", Model: "", Effort: "high"}
			if active != tc.active || active && got != want || !active && got != (CompanionModelChoice{}) {
				t.Fatalf("choice=%+v active=%v want active=%v", got, active, tc.active)
			}
		})
	}
}

func TestCompanionWorkHarnessDefaultPersists(t *testing.T) {
	for _, effort := range []string{"", "high"} {
		t.Run("effort="+effort, func(t *testing.T) {
			opts := companionWorkTestOptions(t)
			// Runtime admission determines supported effort; storage keeps its raw value.
			choice := CompanionModelChoice{Harness: "codex", Model: "", Effort: effort}
			if err := SaveCompanionWorkChoice(opts, "", &choice); err != nil {
				t.Fatal(err)
			}
			marker, got, active, err := CompanionWorkSelection(opts)
			if err != nil || !active || got != choice || !IsCompanionWorkMarker(marker) {
				t.Fatalf("fresh pair=%q %+v active=%v err=%v", marker, got, active, err)
			}
			original := companionWorkReadBytes(t, opts)
			stored, _, err := ReadStoredConfig(opts, ScopeGlobal)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(stored.StructuredOverrides[ItemCompanionWorkBinding], &fields); err != nil {
				t.Fatal(err)
			}
			if raw, exists := fields["model"]; !exists || string(raw) != `""` {
				t.Fatalf("empty model must be explicit in private JSON: %s", raw)
			}
			portable, err := json.Marshal(got)
			if err != nil || !bytes.Contains(portable, []byte(`"model":""`)) {
				t.Fatalf("portable JSON omitted empty model: %s %v", portable, err)
			}
			for _, cold := range []bool{false, true} {
				if cold {
					CloseWatchers()
				}
				next, got, active, err := CompanionWorkSelection(opts)
				if err != nil || next != marker || !active || got != choice {
					t.Fatalf("cold=%v selection=%q %+v active=%v err=%v", cold, next, got, active, err)
				}
				if !bytes.Equal(original, companionWorkReadBytes(t, opts)) {
					t.Fatal("readback changed persisted pair")
				}
			}
			r := NewResolver(opts, nil, nil, nil)
			if err := r.Set(ItemCompanionWorkTier, marker, SetOptions{ExplicitScope: ScopeGlobal}); err == nil {
				t.Fatal("generic rewrite of exact raw marker accepted")
			}
			if !bytes.Equal(original, companionWorkReadBytes(t, opts)) {
				t.Fatal("refused marker rewrite changed pair")
			}
			if err := r.Unset(ItemCompanionWorkTier, SetOptions{ExplicitScope: ScopeGlobal}); err != nil {
				t.Fatal(err)
			}
			if scalar, _, active, err := CompanionWorkSelection(opts); err != nil || active || scalar != "" {
				t.Fatalf("reset selection=%q active=%v err=%v", scalar, active, err)
			}
			reset := companionWorkReadBytes(t, opts)
			if err := r.Set(ItemCompanionWorkTier, marker, SetOptions{ExplicitScope: ScopeGlobal}); err == nil {
				t.Fatal("generic raw marker re-armed reset default")
			}
			if !bytes.Equal(reset, companionWorkReadBytes(t, opts)) {
				t.Fatal("refused re-arm changed reset bytes")
			}
			if err := SaveCompanionWorkChoice(opts, "", &choice); err != nil {
				t.Fatal(err)
			}
			next, got, active, err := CompanionWorkSelection(opts)
			if err != nil || !active || got != choice || next == marker {
				t.Fatalf("fresh restored pair=%q %+v active=%v err=%v", next, got, active, err)
			}
			if err := SaveCompanionWorkChoice(opts, "auto", nil); err != nil {
				t.Fatal(err)
			}
			if scalar, _, active, err := CompanionWorkSelection(opts); err != nil || active || scalar != "auto" {
				t.Fatalf("auto preset=%q active=%v err=%v", scalar, active, err)
			}
			stored, _, err = ReadStoredConfig(opts, ScopeGlobal)
			if err != nil || len(stored.StructuredOverrides[ItemCompanionWorkBinding]) != 0 {
				t.Fatalf("auto retained direct default: %+v %v", stored, err)
			}
		})
	}
}

func TestCompanionWorkSaveAtomicAndLegacy(t *testing.T) {
	opts := companionWorkTestOptions(t)
	path, _ := GlobalPath(opts)
	initial := []byte(`{"future":{"preserve":true},"overrides":{"unrelated":"keep"},"structured_overrides":{"other":{"future":1}}}`)
	if err := os.WriteFile(path, initial, 0600); err != nil {
		t.Fatal(err)
	}
	choice := CompanionModelChoice{Harness: "werk", Provider: "local/desk", Model: "raw/model", Effort: "high"}
	before := wsstate.FileIOCounters()
	if err := SaveCompanionWorkChoice(opts, "", &choice); err != nil {
		t.Fatal(err)
	}
	after := wsstate.FileIOCounters()
	if n := after["file_io_atomic_replace"] - before["file_io_atomic_replace"]; n != 1 {
		t.Fatalf("save used %d file replacements", n)
	}
	if n := after["file_io_config_lock"] - before["file_io_config_lock"]; n != 1 {
		t.Fatalf("save used %d locks", n)
	}
	t.Logf("direct save: %d wrapper file operations (watch re-arms excluded), one lock and one replacement",
		after["file_io_total"]-after["file_io_watch"]-before["file_io_total"]+before["file_io_watch"])
	marker, got, active, err := CompanionWorkSelection(opts)
	if err != nil || !active || got != choice || !companionWorkPairIDPattern.MatchString(strings.TrimPrefix(marker, companionWorkMarkerPrefix)) {
		t.Fatalf("selection %q %+v %v %v", marker, got, active, err)
	}
	cfg, _, err := ReadStoredConfig(opts, ScopeGlobal)
	if err != nil || cfg.Overrides["unrelated"] != "keep" || len(cfg.StructuredOverrides["other"]) == 0 || len(cfg.StructuredOverrides[ItemAgentTierRouting]) != 0 {
		t.Fatalf("unrelated data or routing changed: %+v %v", cfg, err)
	}
	if !bytes.Contains(companionWorkReadBytes(t, opts), []byte(`"preserve": true`)) {
		t.Fatal("unknown root field lost")
	}
	if err := SaveCompanionWorkChoice(opts, "", &choice); err != nil {
		t.Fatal(err)
	}
	next, _, _, _ := CompanionWorkSelection(opts)
	if next == marker {
		t.Fatal("pair identifier reused")
	}
	r := NewResolver(opts, nil, nil, nil)
	// A legacy preset change/reset disables the retained binding without erasing it.
	for _, reset := range []bool{false, true} {
		if reset {
			err = r.Unset(ItemCompanionWorkTier, SetOptions{ExplicitScope: ScopeGlobal})
		} else {
			err = r.Set(ItemCompanionWorkTier, "codex.medium", SetOptions{ExplicitScope: ScopeGlobal})
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, _, active, err := CompanionWorkSelection(opts); err != nil || active {
			t.Fatalf("legacy edit active=%v err=%v", active, err)
		}
		cfg, _, _ = ReadStoredConfig(opts, ScopeGlobal)
		if len(cfg.StructuredOverrides[ItemCompanionWorkBinding]) == 0 {
			t.Fatal("legacy edit erased private data")
		}
	}
	if err := SaveCompanionWorkChoice(opts, "auto", nil); err != nil {
		t.Fatal(err)
	}
	cfg, _, _ = ReadStoredConfig(opts, ScopeGlobal)
	if _, exists := cfg.StructuredOverrides[ItemCompanionWorkBinding]; exists {
		t.Fatal("preset left private binding")
	}
	before = wsstate.FileIOCounters()
	if err := SaveCompanionWorkChoice(opts, "auto", nil); err != nil {
		t.Fatal(err)
	}
	after = wsstate.FileIOCounters()
	if after["file_io_atomic_replace"] != before["file_io_atomic_replace"] {
		t.Fatal("same preset rewrote file")
	}
}

func TestCompanionWorkSaveFailuresAndGenericRefusal(t *testing.T) {
	opts := companionWorkTestOptions(t)
	choice := CompanionModelChoice{Harness: "codex", Model: "", Effort: "high"}
	if err := SaveCompanionWorkChoice(opts, "", &choice); err != nil {
		t.Fatal(err)
	}
	original := companionWorkReadBytes(t, opts)
	r := NewResolver(opts, nil, nil, nil)
	for _, scope := range []Scope{ScopeGlobal, ScopeProject, ScopeRepo, ScopeSession} {
		for _, action := range []func() error{
			func() error { return r.Set(ItemCompanionWorkBinding, "raw", SetOptions{ExplicitScope: scope}) },
			func() error { return r.Unset(ItemCompanionWorkBinding, SetOptions{ExplicitScope: scope}) },
			func() error { return r.SetStructured(ItemCompanionWorkBinding, json.RawMessage("{}"), scope) },
			func() error { return r.UnsetStructured(ItemCompanionWorkBinding, scope) },
			func() error {
				return r.Set(ItemCompanionWorkTier, " COMPANION.D-bad ", SetOptions{ExplicitScope: scope})
			},
			func() error { return r.SetStructured(ItemCompanionWorkTier, json.RawMessage("{}"), scope) },
		} {
			if err := action(); err == nil {
				t.Fatalf("generic private/marker write accepted in %s", scope)
			}
		}
	}
	if !GlobalOnly(ItemCompanionWorkBinding) {
		t.Fatal("binding must be global only")
	}
	for _, preset := range []string{"", "companion.d", "companion.d-", "companion.d-abcdefghijklmn", "https://example.com", "a.b.c", strings.Repeat("a", 65)} {
		if err := SaveCompanionWorkChoice(opts, preset, nil); err == nil {
			t.Errorf("bad preset accepted %q", preset)
		}
	}
	if err := SaveCompanionWorkChoice(opts, "auto", &choice); err == nil {
		t.Fatal("conflicting choice and preset accepted")
	}
	if err := SaveCompanionWorkChoice(opts, "", &CompanionModelChoice{Harness: "codex", Model: " "}); err == nil {
		t.Fatal("invalid choice accepted")
	}
	var cfg Config
	if err := SetCompanionWorkChoice(&cfg, CompanionModelChoice{}); err == nil || !reflect.DeepEqual(cfg, Config{}) {
		t.Fatal("failed in-memory choice mutated config")
	}
	if !bytes.Equal(original, companionWorkReadBytes(t, opts)) {
		t.Fatal("refusal changed stored bytes")
	}
	// Actual publication failure must retain both members of the previous pair.
	_, revision, err := ReadStoredConfig(opts, ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	_, err = updateStoredConfigIf(opts, ScopeGlobal, revision, func(cfg *Config) error {
		return SetCompanionWorkChoice(cfg, CompanionModelChoice{Harness: "claude", Model: "opus"})
	}, func() error { return os.ErrPermission })
	if !os.IsPermission(err) {
		t.Fatalf("publication error hidden: %v", err)
	}
	if !bytes.Equal(original, companionWorkReadBytes(t, opts)) {
		t.Fatal("publication failure changed pair")
	}
}

func TestCompanionWorkSnapshotReadsAndConcurrentSave(t *testing.T) {
	opts := companionWorkTestOptions(t)
	choice := CompanionModelChoice{Harness: "codex", Model: "model"}
	if err := SaveCompanionWorkChoice(opts, "", &choice); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := CompanionWorkSelection(opts); err != nil {
		t.Fatal(err)
	}
	before := wsstate.FileIOCounters()
	for range 1000 {
		if _, got, active, err := CompanionWorkSelection(opts); err != nil || !active || got != choice {
			t.Fatalf("cached selection %+v %v %v", got, active, err)
		}
	}
	after := wsstate.FileIOCounters()
	if n := after["file_io_total"] - after["file_io_watch"] - before["file_io_total"] + before["file_io_watch"]; n != 0 {
		t.Fatalf("cached selection reads: %d file operations", n)
	}
	t.Log("1000 cached selection reads: zero file operations")
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 200 {
			_, _, active, err := CompanionWorkSelection(opts)
			if err != nil || !active {
				t.Errorf("torn snapshot active=%v err=%v", active, err)
				return
			}
		}
	}()
	for range 10 {
		if err := SaveCompanionWorkChoice(opts, "", &choice); err != nil {
			t.Error(err)
			break
		}
	}
	wg.Wait()
}
