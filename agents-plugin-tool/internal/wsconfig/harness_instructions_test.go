package wsconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
)

func instructionView(t *testing.T, opts Options) HarnessInstructionView {
	t.Helper()
	view, err := LoadHarnessInstructions(opts)
	if err != nil {
		t.Fatal(err)
	}
	return view
}

func checkInstructionJSON(t *testing.T, raw json.RawMessage, want string) {
	t.Helper()
	var got, expected any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, expected) {
		t.Fatalf("got %s, want %s", raw, want)
	}
}

func TestHarnessInstructionsDefaultsAndExactResolution(t *testing.T) {
	r, opts := newRepoTestResolver(t, nil)
	t.Cleanup(CloseWatchers)
	clean := instructionView(t, opts)
	seed := DefaultHarnessInstructions("codex")
	if seed.Text == nil || !strings.Contains(*seed.Text, "Do not sleep, set timers or poll") || seed.Disabled != nil || len(seed.Models) != 0 {
		t.Fatalf("unexpected Codex default: %+v", seed)
	}
	if h, m := clean.Resolve("codex", "a"); h != *seed.Text || m != "" {
		t.Fatalf("clean codex = %q, %q", h, m)
	}
	for _, harness := range []string{"", "Codex", "codex ", "default", "all", "claude", "pi-rpc", "custom.ext"} {
		if h, m := clean.Resolve(harness, "a"); h != "" || m != "" || !clean.Valid(harness) {
			t.Fatalf("unexpected default for %q: %q, %q", harness, h, m)
		}
	}
	global, _ := GlobalPath(opts)
	if _, err := os.Stat(global); !os.IsNotExist(err) {
		t.Fatalf("reading defaults created global file: %v", err)
	}
	const key = HarnessInstructionsPrefix + "custom.ext"
	const patch = `{"text":"  base\n","models":{"a.b/c":{"text":" model "},"__proto__":{"text":"proto"}}}`
	if err := r.SetStructured(key, json.RawMessage(patch), ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"all", "default"} {
		if err := r.SetStructured(HarnessInstructionsPrefix+name, json.RawMessage(`{"text":"bucket"}`), ScopeGlobal); err != nil {
			t.Fatal(err)
		}
	}
	view := instructionView(t, opts)
	if h, m := clean.Resolve("custom.ext", "a.b/c"); h != "" || m != "" {
		t.Fatal("write mutated a previously loaded view")
	}
	// Exclude asynchronous directory watch re-arms as in TestRAMSnapshotSteadyReads.
	before := wsstate.FileIOCounters()
	for _, tc := range []struct{ harness, model, base, extra string }{
		{"custom.ext", "a.b/c", "base", "model"},
		{"custom.ext", "__proto__", "base", "proto"},
		{"custom.ext", "", "base", ""},
		{"custom.ext", "a.b", "base", ""},
		{"custom.ext", " a.b/c", "base", ""},
		{"custom.ext", "A.b/c", "base", ""},
		{"custom", "a.b/c", "", ""},
		{"CUSTOM.EXT", "a.b/c", "", ""},
		{"claude", "a.b/c", "", ""},
		{"codex", "a.b/c", *seed.Text, ""},
	} {
		if h, m := view.Resolve(tc.harness, tc.model); h != tc.base || m != tc.extra {
			t.Errorf("Resolve(%q,%q) = %q,%q", tc.harness, tc.model, h, m)
		}
	}
	after := wsstate.FileIOCounters()
	if count := after["file_io_total"] - after["file_io_watch"] - (before["file_io_total"] - before["file_io_watch"]); count != 0 {
		t.Fatalf("Resolve used %d file operations", count)
	}
}

func TestHarnessInstructionsModels(t *testing.T) {
	_, opts := newRepoTestResolver(t, nil)
	t.Cleanup(CloseWatchers)
	path, _ := GlobalPath(opts)
	writeRawFile(t, path, `{"structured_overrides":{
		"agent.harness_instructions.ext":{"models":{"__proto__":{"disabled":true},"A.b/c":{"text":"x"}}},
		"agent.harness_instructions.broken":{"models":{"bad":null}}
	}}`)
	view, err := LoadHarnessInstructions(opts)
	if err == nil || view.Valid("broken") {
		t.Fatal("expected an invalid row")
	}
	if ids := slices.Sorted(view.Models("ext")); !slices.Equal(ids, []string{"A.b/c", "__proto__"}) {
		t.Fatalf("extension IDs = %v", ids)
	}
	for _, harness := range []string{"codex", "EXT", "broken"} {
		if ids := slices.Collect(view.Models(harness)); len(ids) != 0 {
			t.Errorf("Models(%q) = %v", harness, ids)
		}
	}
}

func TestHarnessInstructionsPatchResetAndDisplay(t *testing.T) {
	r, opts := newRepoTestResolver(t, nil)
	t.Cleanup(CloseWatchers)
	const key = HarnessInstructionsPrefix + "codex"
	stored := func() json.RawMessage {
		t.Helper()
		cfg, _, err := ReadStoredConfig(opts, ScopeGlobal)
		if err != nil {
			t.Fatal(err)
		}
		return cfg.StructuredOverrides[key]
	}
	set := func(patch string) {
		t.Helper()
		if err := r.SetStructuredIf(key, json.RawMessage(patch), ScopeGlobal, nil); err != nil {
			t.Fatal(err)
		}
	}
	set(`{"disabled":true}`)
	checkInstructionJSON(t, stored(), `{"disabled":true}`)
	explicit, err := ParseHarnessInstructions(stored())
	if err != nil {
		t.Fatal(err)
	}
	display := explicit.Effective("codex")
	if explicit.Text != nil || display.Text == nil || *display.Text != *DefaultHarnessInstructions("codex").Text || display.Disabled == nil || !*display.Disabled {
		t.Fatalf("disabled default lost or stored: %+v", display)
	}
	set(`{"text":"  custom\n","models":{"a":{"text":" A "},"b":{"disabled":false}}}`)
	set(`{"models":{"a":{"disabled":true},"b":{"text":"B"}}}`)
	checkInstructionJSON(t, stored(), `{"text":"  custom\n","disabled":true,"models":{"a":{"text":" A ","disabled":true},"b":{"text":"B","disabled":false}}}`)
	disabled := instructionView(t, opts)
	if h, m := disabled.Resolve("codex", "a"); h != "" || m != "" {
		t.Fatalf("injected disabled text: %q, %q", h, m)
	}
	if h, m := disabled.Resolve("codex", "b"); h != "" || m != "B" {
		t.Fatalf("sibling was disabled: %q, %q", h, m)
	}
	set(`{"disabled":false,"models":{"a":{"disabled":false}}}`)
	if h, m := instructionView(t, opts).Resolve("codex", "a"); h != "custom" || m != "A" {
		t.Fatalf("reenabled text = %q, %q", h, m)
	}
	if err := r.UnsetModelInstructionsIf(key, "a", ScopeGlobal, nil); err != nil {
		t.Fatal(err)
	}
	checkInstructionJSON(t, stored(), `{"text":"  custom\n","disabled":false,"models":{"b":{"text":"B","disabled":false}}}`)
	if err := r.UnsetStructured(key, ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	checkInstructionJSON(t, stored(), `{"models":{"b":{"text":"B","disabled":false}}}`)
	if h, m := instructionView(t, opts).Resolve("codex", "b"); h != *DefaultHarnessInstructions("codex").Text || m != "B" {
		t.Fatalf("after harness reset = %q, %q", h, m)
	}
	if err := r.UnsetModelInstructionsIf(key, "b", ScopeGlobal, nil); err != nil {
		t.Fatal(err)
	}
	if raw := stored(); raw != nil {
		t.Fatalf("empty key retained: %s", raw)
	}
}

func TestHarnessInstructionsInvalidEdits(t *testing.T) {
	r, opts := newRepoTestResolver(t, nil)
	const key = HarnessInstructionsPrefix + "ext"
	const saved = `{"text":"keep"}`
	if err := r.SetStructured(key, json.RawMessage(saved), ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	for _, patch := range []string{
		``, `null`, `[]`, `{}`, `{"text":"a"}{}`, `{"text":"a","text":"b"}`,
		`{"Text":"x"}`, `{"text":null}`, `{"text":" \t"}`, `{"text":1}`,
		`{"disabled":null}`, `{"disabled":"false"}`, `{"x":true}`, `{"models":null}`,
		`{"models":{}}`, `{"models":[]}`, `{"models":{"":{ "text":"x"}}}`,
		`{"models":{"a b":{"disabled":true}}}`, `{"models":{"a":null}}`,
		`{"models":{"a":{}}}`, `{"models":{"a":{"disabled":0}}}`,
		`{"models":{"a":{"text":""}}}`, `{"models":{"a":{"text":"A","other":1}}}`,
		`{"models":{"a":{"models":{"b":{"text":"x"}}}}}`,
		`{"models":{"a":{"text":"A"},"a":{"disabled":false}}}`,
		`{"text":"change","models":{"` + strings.Repeat("x", 129) + `":{"text":"x"}}}`,
	} {
		if err := r.SetStructured(key, json.RawMessage(patch), ScopeGlobal); err == nil {
			t.Errorf("accepted %q", patch)
		}
	}
	if err := r.SetStructuredIf(key, nil, ScopeGlobal, nil); err == nil {
		t.Error("nil set treated as reset")
	}
	if err := r.SetStructured(HarnessInstructionsPrefix, json.RawMessage(saved), ScopeGlobal); err == nil {
		t.Error("accepted missing harness")
	}
	for _, id := range []string{"", " a", "a ", "x*"} {
		if err := r.UnsetModelInstructionsIf(key, id, ScopeGlobal, nil); err == nil {
			t.Errorf("accepted reset model %q", id)
		}
	}
	cfg, _, err := ReadStoredConfig(opts, ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	checkInstructionJSON(t, cfg.StructuredOverrides[key], saved)
}

func TestHarnessInstructionsMalformedStoredRow(t *testing.T) {
	r, opts := newRepoTestResolver(t, nil)
	t.Cleanup(CloseWatchers)
	path, _ := GlobalPath(opts)
	writeRawFile(t, path, `{"structured_overrides":{"agent.harness_instructions.codex":{"text":"private","disabled":1},"agent.harness_instructions.ext":{"text":"valid"},"other":42}}`)
	view, err := LoadHarnessInstructions(opts)
	if err == nil || strings.Contains(err.Error(), "private") || view.Valid("codex") || !view.Valid("ext") {
		t.Fatalf("malformed row not isolated: %v", err)
	}
	if h, m := view.Resolve("codex", ""); h != "" || m != "" {
		t.Fatalf("malformed row fell back: %q, %q", h, m)
	}
	if h, _ := view.Resolve("ext", ""); h != "valid" {
		t.Fatal("malformed row hid valid extension")
	}
	if err := r.SetStructured(HarnessInstructionsPrefix+"codex", json.RawMessage(`{"disabled":false}`), ScopeGlobal); err == nil {
		t.Fatal("overwrote malformed row")
	}
}

func TestHarnessInstructionsGlobalOnly(t *testing.T) {
	session := newFakeSessionStore()
	r, opts := newRepoTestResolver(t, session)
	t.Cleanup(CloseWatchers)
	const key = HarnessInstructionsPrefix + "ext"
	patch := json.RawMessage(`{"text":"global"}`)
	if !GlobalOnly(key) || DefaultScope(key) != ScopeGlobal || RepoScoped(key, true) {
		t.Fatal("extension scope was not global-only")
	}
	for _, scope := range []Scope{ScopeSession, ScopeProject, ScopeRepo, ScopeBuiltin} {
		if r.SetStructured(key, patch, scope) == nil || r.UnsetStructured(key, scope) == nil ||
			r.UnsetModelInstructionsIf(key, "m", scope, nil) == nil ||
			r.Set(key, "scalar", SetOptions{ExplicitScope: scope, SessionKey: "s"}) == nil {
			t.Fatalf("accepted %s write", scope)
		}
	}
	if err := session.SetOverride("s", key, "session"); err != nil {
		t.Fatal(err)
	}
	if err := r.SetStructured(key, patch, ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	other := opts
	other.RepoRoot = t.TempDir()
	for _, project := range []Options{opts, other} {
		path, err := Path(project)
		if err != nil {
			t.Fatal(err)
		}
		repo, _ := RepoPath(project)
		for _, file := range []string{path, repo} {
			writeRawFile(t, file, `{"structured_overrides":{"agent.harness_instructions.ext":{"text":"local"},"agent.harness_instructions.codex":{"disabled":true}}}`)
		}
		resolver := NewResolver(project, nil, session, nil)
		if got, err := resolver.Get("s", key); err != nil || got.Scope != ScopeBuiltin {
			t.Fatalf("session won: %+v, %v", got, err)
		}
		for _, prefix := range []string{"", "agent.", HarnessInstructionsPrefix} {
			rows, err := resolver.ListStructured(prefix, nil)
			if err != nil || len(rows) != 1 || rows[0].Key != key || rows[0].Scope != ScopeGlobal {
				t.Fatalf("ListStructured(%q) = %+v, %v", prefix, rows, err)
			}
			checkInstructionJSON(t, rows[0].Value, string(patch))
		}
		if h, _ := instructionView(t, project).Resolve("ext", "m"); h != "global" {
			t.Fatalf("project resolved %q", h)
		}
	}
}

func TestHarnessInstructionsLockedPatchesAndPrecondition(t *testing.T) {
	r, opts := newRepoTestResolver(t, nil)
	const key = HarnessInstructionsPrefix + "ext"
	refused := errors.New("stale")
	reject := func(Config) error { return refused }
	if err := r.UnsetStructuredIf(key, ScopeGlobal, reject); err != refused {
		t.Fatalf("absent precondition = %v", err)
	}
	// Each writer must observe every earlier commit under the same file lock.
	// Different models commute, so the order of acquisition is immaterial.
	start := make(chan struct{})
	var wg sync.WaitGroup
	counts := make([]int, 4)
	for i := range counts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			patch := json.RawMessage(fmt.Sprintf(`{"models":{"m%d":{"disabled":false}}}`, i))
			err := r.SetStructuredIf(key, patch, ScopeGlobal, func(cfg Config) error {
				if prior := cfg.StructuredOverrides[key]; prior != nil {
					row, err := ParseHarnessInstructions(prior)
					if err != nil {
						return err
					}
					counts[i] = len(row.Models)
				}
				return nil
			})
			if err != nil {
				t.Errorf("concurrent write %d: %v", i, err)
			}
		}()
	}
	close(start)
	wg.Wait()
	slices.Sort(counts)
	if !slices.Equal(counts, []int{0, 1, 2, 3}) {
		t.Fatalf("preconditions saw model counts %v", counts)
	}
	for _, err := range []error{
		r.SetStructuredIf(key, json.RawMessage(`{"text":"rejected"}`), ScopeGlobal, reject),
		r.UnsetStructuredIf(key, ScopeGlobal, reject),
		r.UnsetModelInstructionsIf(key, "m0", ScopeGlobal, reject),
	} {
		if err != refused {
			t.Fatalf("precondition error = %v", err)
		}
	}
	cfg, _, err := ReadStoredConfig(opts, ScopeGlobal)
	if err != nil {
		t.Fatal(err)
	}
	checkInstructionJSON(t, cfg.StructuredOverrides[key], `{"models":{"m0":{"disabled":false},"m1":{"disabled":false},"m2":{"disabled":false},"m3":{"disabled":false}}}`)
}
