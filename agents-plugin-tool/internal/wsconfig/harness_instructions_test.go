package wsconfig

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestHarnessInstructionsParsingAndExactModel(t *testing.T) {
	for _, raw := range []string{`[]`, `{"text":3}`, `{"disabled":"true"}`, `{"models":[]}`, `{"models":{"":{"text":"bad"}}}`, `{"models":{"m":4}}`, `{"models":{"m":{"disabled":1}}}`} {
		if _, err := ParseHarnessInstructions("codex", json.RawMessage(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	tooLong, _ := json.Marshal(map[string]any{"text": strings.Repeat("x", MaxHarnessInstructionText+1)})
	if ValidateHarnessInstructionsValue("codex", tooLong) == nil {
		t.Fatal("accepted oversized text")
	}
	limit, _ := json.Marshal(map[string]any{"text": strings.Repeat("x", MaxHarnessInstructionText)})
	if ValidateHarnessInstructionsValue("codex", limit) != nil {
		t.Fatal("rejected limit")
	}
	h, err := ParseHarnessInstructions("extension", json.RawMessage(`{"text":"base","future":{},"models":{"a/b.v1":{"text":"model","future":true}}}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range []string{"", "other", "a/b", "A/b.v1"} {
		a, b := h.Effective(model)
		if a != "base" || b != "" {
			t.Fatalf("%q = %q %q", model, a, b)
		}
	}
	if _, b := h.Effective("a/b.v1"); b != "model" {
		t.Fatal(b)
	}
	other, _ := ParseHarnessInstructions("another", nil)
	if a, b := other.Effective("a/b.v1"); a != "" || b != "" {
		t.Fatal(a, b)
	}
}

func TestHarnessInstructionsEditsPreserveSiblings(t *testing.T) {
	raw := json.RawMessage(`{"text":"base","disabled":true,"future":{"x":1},"models":{"a":{"text":"A","disabled":true,"future":42},"b":{"text":"B"}}}`)
	decode := func(raw json.RawMessage) map[string]any {
		t.Helper()
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	before := decode(raw)
	for _, model := range []string{"", "a"} {
		for _, action := range []HarnessInstructionAction{HarnessInstructionSet, HarnessInstructionDisable, HarnessInstructionEnable, HarnessInstructionReset} {
			t.Run(model+"/"+string(action), func(t *testing.T) {
				edit := HarnessInstructionEdit{Harness: "extension", Model: model, Action: action}
				if action == HarnessInstructionSet {
					edit.Text = "new"
				}
				result, err := ApplyHarnessInstructionEdit(raw, edit)
				if err != nil {
					t.Fatal(err)
				}
				after := decode(result)
				if !reflect.DeepEqual(before["future"], after["future"]) {
					t.Fatal("lost unknown")
				}
				target := after
				if model == "" {
					if !reflect.DeepEqual(before["models"], after["models"]) {
						t.Fatal("lost models")
					}
				} else {
					if before["text"] != after["text"] || before["disabled"] != after["disabled"] {
						t.Fatal("changed harness")
					}
					models := after["models"].(map[string]any)
					if !reflect.DeepEqual(models["b"], before["models"].(map[string]any)["b"]) {
						t.Fatal("changed sibling")
					}
					target = models["a"].(map[string]any)
					if target["future"] != float64(42) {
						t.Fatal("lost model unknown")
					}
				}
				switch action {
				case HarnessInstructionSet:
					if target["text"] != "new" || target["disabled"] != true {
						t.Fatal(target)
					}
				case HarnessInstructionDisable:
					if target["disabled"] != true {
						t.Fatal(target)
					}
				case HarnessInstructionEnable:
					if _, ok := target["disabled"]; ok {
						t.Fatal(target)
					}
				case HarnessInstructionReset:
					if _, ok := target["text"]; ok {
						t.Fatal(target)
					}
					if _, ok := target["disabled"]; ok {
						t.Fatal(target)
					}
				}
			})
		}
	}
	for _, raw := range []json.RawMessage{json.RawMessage(`{"text":"x","disabled":true}`), json.RawMessage(`{"models":{"m":{"text":"x"}}}`)} {
		model := ""
		if strings.Contains(string(raw), "models") {
			model = "m"
		}
		got, err := ApplyHarnessInstructionEdit(raw, HarnessInstructionEdit{Harness: "extension", Model: model, Action: HarnessInstructionReset})
		if err != nil || got != nil {
			t.Fatalf("%s %v", got, err)
		}
	}
}

func TestHarnessInstructionsMergeAndGlobalOnly(t *testing.T) {
	raw, err := MergeHarnessInstructions("extension", json.RawMessage(`{"text":"base","future":1,"models":{"a":{"text":"A","future":2},"b":{"text":"B"}}}`), json.RawMessage(`{"disabled":true,"models":{"a":{"disabled":true},"c":{"text":"C"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	h, err := ParseHarnessInstructions("extension", raw)
	if err != nil || h.Level.Text != "base" || !h.Level.Disabled || h.Models["a"].Text != "A" || !h.Models["a"].Disabled || h.Models["b"].Text != "B" || h.Models["c"].Text != "C" {
		t.Fatalf("%s %v", raw, err)
	}
	if !strings.Contains(string(raw), `"future":2`) {
		t.Fatal(string(raw))
	}
	r, opts := newRepoTestResolver(t, nil)
	key := HarnessInstructionsKey("extension")
	global, _ := GlobalPath(opts)
	project, _ := Path(opts)
	repo, _ := RepoPath(opts)
	writeRawFile(t, global, `{"structured_overrides":{"`+key+`":{"text":"global"}}}`)
	for _, path := range []string{project, repo} {
		writeRawFile(t, path, `{"structured_overrides":{"`+key+`":{"text":"narrow"}}}`)
	}
	got, err := GlobalHarnessInstructions(opts, "extension")
	if err != nil || got.Level.Effective != "global" {
		t.Fatal(got, err)
	}
	rows, err := r.ListStructured(HarnessInstructionsPrefix, nil)
	if err != nil || len(rows) != 1 || rows[0].Scope != ScopeGlobal {
		t.Fatal(rows, err)
	}
	if !GlobalOnly(key) || DefaultScope(key) != ScopeGlobal || RepoScoped(key, true) {
		t.Fatal("scope")
	}
	for _, scope := range []Scope{ScopeSession, ScopeProject, ScopeRepo, ScopeGlobal} {
		if r.SetStructured(key, json.RawMessage(`{}`), scope) == nil || r.UnsetStructured(key, scope) == nil {
			t.Fatal("whole-value write allowed", scope)
		}
	}
}

func TestGlobalHarnessInstructionsSnapshotMemo(t *testing.T) {
	opts := Options{ConfigHome: t.TempDir()}
	edit := HarnessInstructionEdit{Harness: "codex", Model: "exact", Action: HarnessInstructionSet, Text: "first"}
	if err := UpdateGlobalHarnessInstructions(opts, edit); err != nil {
		t.Fatal(err)
	}
	first, err := GlobalHarnessInstructions(opts, "codex")
	if err != nil {
		t.Fatal(err)
	}
	again, err := GlobalHarnessInstructions(opts, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if reflect.ValueOf(first.Models).Pointer() != reflect.ValueOf(again.Models).Pointer() {
		t.Fatal("model map reparsed")
	}
	edit.Text = "second"
	if err := UpdateGlobalHarnessInstructions(opts, edit); err != nil {
		t.Fatal(err)
	}
	next, err := GlobalHarnessInstructions(opts, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if next.Models["exact"].Effective != "second" || first.Models["exact"].Effective != "first" {
		t.Fatal("snapshot not replaced immutably", first, next)
	}
}

func TestGlobalHarnessInstructionsMalformedSnapshotMemo(t *testing.T) {
	opts := Options{ConfigHome: t.TempDir()}
	path, err := GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	writeRawFile(t, path, `{"structured_overrides":{"agent.harness_instructions.codex":{"text":3}}}`)
	first, firstErr := GlobalHarnessInstructions(opts, "codex")
	again, againErr := GlobalHarnessInstructions(opts, "codex")
	if firstErr == nil || firstErr != againErr {
		t.Fatal("malformed entry reparsed", firstErr, againErr)
	}
	if first.Level.Effective != ShippedHarnessInstruction("codex") || again.Level != first.Level {
		t.Fatal("lost shipped fallback", first, again)
	}
}
