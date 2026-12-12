package wsconfigservice

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

const instructionKey = wsconfig.HarnessInstructionsPrefix + "codex"

func instructionCatalog(t *testing.T) *Catalog {
	t.Helper()
	c, err := NewCatalog([]Rule{
		HarnessInstructionsRule("codex"), HarnessInstructionsRule("ext-demo"),
		{Key: "preference.*", Type: "string"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func instructionOptions(t *testing.T) wsconfig.Options {
	t.Helper()
	return wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}
}

func checkInstructionJSON(t *testing.T, got any, want string) {
	t.Helper()
	raw, err := json.Marshal(got)
	if err != nil || !jsonEqual(raw, json.RawMessage(want)) {
		t.Fatalf("got %s (%v), want %s", raw, err, want)
	}
}

func instructionSelected(t *testing.T, e Entry) any {
	t.Helper()
	for _, layer := range e.Layers {
		if layer.Scope == wsconfig.ScopeGlobal {
			return layer.Selected
		}
	}
	t.Fatal("missing global layer")
	return nil
}

func TestHarnessInstructionEntries(t *testing.T) {
	c := instructionCatalog(t)
	const prefix = wsconfig.HarnessInstructionsPrefix
	if err := c.Compare([]string{prefix + "*", "preference.*"}); err != nil {
		t.Fatal(err)
	}
	seed := wsconfig.DefaultHarnessInstructions("codex")
	if seed.Text == nil || *seed.Text == "" {
		t.Fatal("Codex seed missing")
	}
	seedJSON, _ := json.Marshal(seed)
	narrow := wsconfig.Config{StructuredOverrides: map[string]json.RawMessage{
		instructionKey: json.RawMessage(`{"text":"narrow"}`),
	}}
	layers := Layers{Files: map[wsconfig.Scope]wsconfig.Config{
		wsconfig.ScopeProject: narrow, wsconfig.ScopeRepo: narrow,
		wsconfig.ScopeGlobal: {StructuredOverrides: map[string]json.RawMessage{
			prefix + "unknown": json.RawMessage(`{"text":"unregistered"}`),
			prefix + "*":       json.RawMessage(`{"text":"wildcard"}`),
			prefix + "all":     json.RawMessage(`{"text":"bucket"}`),
		}},
	}, Structured: map[string]json.RawMessage{instructionKey: json.RawMessage(`{"text":"wrong default"}`)}}
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeBuiltin, wsconfig.ScopeGlobal, wsconfig.ScopeProject, wsconfig.ScopeRepo, wsconfig.ScopeSession} {
		seen := map[string]bool{}
		for _, e := range c.Entries(scope, layers) {
			if e.Key == "preference.default" {
				continue
			}
			if seen[e.Key] || e.Type != "object" || e.Editable != (scope == wsconfig.ScopeGlobal) || e.SourceScope != wsconfig.ScopeBuiltin || instructionSelected(t, e) != nil {
				t.Fatalf("%s: unexpected entry %+v", scope, e)
			}
			checkInstructionJSON(t, e.Selectors, "{}")
			seen[e.Key] = true
			want := "{}"
			switch e.Key {
			case instructionKey:
				want = string(seedJSON)
			case prefix + "ext-demo":
			default:
				t.Fatalf("unregistered entry %q", e.Key)
			}
			checkInstructionJSON(t, e.Value, want)
			checkInstructionJSON(t, e.Default, want)
		}
		if len(seen) != 2 {
			t.Fatalf("incomplete registrations: %v", seen)
		}
	}
	raw := json.RawMessage(`{"disabled":true,"models":{"a/b.1":{"text":"held","disabled":true}}}`)
	layers.Files[wsconfig.ScopeGlobal].StructuredOverrides[instructionKey] = raw
	e := c.Entry(instructionKey, nil, wsconfig.ScopeProject, layers)
	if e.Editable || e.SourceScope != wsconfig.ScopeGlobal {
		t.Fatalf("wrong scope: %+v", e)
	}
	checkInstructionJSON(t, e.Default, string(seedJSON))
	checkInstructionJSON(t, instructionSelected(t, e), string(raw))
	want, err := wsconfig.ParseHarnessInstructions(raw)
	if err != nil {
		t.Fatal(err)
	}
	want.Text = seed.Text
	effective, _ := json.Marshal(want)
	checkInstructionJSON(t, e.Value, string(effective))
	checkInstructionJSON(t, c.Entry(prefix+"ext-demo", nil, wsconfig.ScopeGlobal, layers).Value, "{}")

	layers.Files[wsconfig.ScopeGlobal].StructuredOverrides[instructionKey] = json.RawMessage(`{"text":"private-content","extra":1}`)
	e = c.Entry(instructionKey, nil, wsconfig.ScopeGlobal, layers)
	if e.Editable || e.DisabledReason == "" || instructionSelected(t, e) != nil {
		t.Fatalf("malformed row looks usable: %+v", e)
	}
	checkInstructionJSON(t, e.Value, "{}")
	checkInstructionJSON(t, e.Default, "{}")
}

func TestHarnessInstructionValidation(t *testing.T) {
	c := instructionCatalog(t)
	const global = wsconfig.ScopeGlobal
	valid := json.RawMessage(`{"text":"private-content"}`)
	for _, scope := range []wsconfig.Scope{"", "other", wsconfig.ScopeBuiltin, wsconfig.ScopeProject, wsconfig.ScopeRepo, wsconfig.ScopeSession} {
		for _, op := range []Operation{{Key: instructionKey, Action: "set", Value: valid}, {Key: instructionKey, Action: "reset"}} {
			if _, err := c.Validate(scope, op); !errors.Is(err, ErrScope) {
				t.Errorf("%s %s: %v", scope, op.Action, err)
			}
		}
	}
	for _, suffix := range []string{"", "*", "missing", "all", "Codex", "codex.alias"} {
		if _, err := c.Validate(global, Operation{Key: wsconfig.HarnessInstructionsPrefix + suffix, Action: "set", Value: valid}); !errors.Is(err, ErrInvalid) {
			t.Errorf("unexpected key %q: %v", suffix, err)
		}
	}
	for _, op := range []Operation{
		{Action: "set", Value: valid, Selectors: map[string]string{"model": "abc"}},
		{Action: "set", Value: valid, Selectors: map[string]string{"harness": "codex"}},
		{Action: "set", Value: map[string]any{"disabled": "private-content"}},
		{Action: "reset", Value: valid},
		{Action: "reset", Selectors: map[string]string{"model": ""}},
		{Action: "reset", Selectors: map[string]string{"model": " "}},
		{Action: "reset", Selectors: map[string]string{"model": "bad id"}},
		{Action: "reset", Selectors: map[string]string{"model": "ok", "other": ""}},
		{Action: "reset", Selectors: map[string]string{"tier": "large"}},
	} {
		op.Key = instructionKey
		if _, err := c.Validate(global, op); !errors.Is(err, ErrInvalid) || strings.Contains(err.Error(), "private-content") {
			t.Errorf("bad operation accepted or disclosed: %v", err)
		}
	}
	for _, raw := range []string{
		`{}`,
		`null`,
		`{"text":"private-content","text":"other"}`,
		`{"models":{"x":{"text":null}}}`,
		`{"models":{"x":{"disabled":true,"disabled":false}}}`,
		`{"models":{"x":{"text":"private-content","other":1}}}`,
		`{"models":{"*":{"text":"private-content"}}}`,
		`{"models":{"bad id":{"disabled":true}}}`,
	} {
		if _, err := c.Validate(global, Operation{Key: instructionKey, Action: "set", Value: json.RawMessage(raw)}); !errors.Is(err, ErrInvalid) || strings.Contains(err.Error(), "private-content") {
			t.Errorf("malformed patch accepted or disclosed: %v", err)
		}
	}
}

func TestHarnessInstructionMutationAndFallback(t *testing.T) {
	c, opts := instructionCatalog(t), instructionOptions(t)
	const global = wsconfig.ScopeGlobal
	const initial = `{"text":"mine","models":{"x/y.1":{"text":"first"},"__proto__":{"text":"second"}}}`
	const toggled = `{"text":"mine","disabled":true,"models":{"x/y.1":{"text":"first","disabled":true},"__proto__":{"text":"second"}}}`
	const retained = `{"models":{"x/y.1":{"text":"first","disabled":true},"__proto__":{"text":"second"}}}`
	const sibling = `{"models":{"__proto__":{"text":"second"}}}`
	layers := Layers{}
	for _, step := range []struct {
		op   Operation
		want string
	}{
		{Operation{Action: "set", Value: json.RawMessage(initial)}, initial},
		{Operation{Action: "set", Value: map[string]any{"disabled": true, "models": map[string]any{"x/y.1": map[string]any{"disabled": true}}}}, toggled},
		{Operation{Action: "reset"}, retained},
		{Operation{Action: "reset", Selectors: map[string]string{"model": "x/y.1"}}, sibling},
		{Operation{Action: "reset", Selectors: map[string]string{"model": "__proto__"}}, "null"},
	} {
		step.op.Key = instructionKey
		m, err := c.Validate(global, step.op)
		if err != nil {
			t.Fatal(err)
		}
		delete(step.op.Selectors, "model")
		before := layers.Files[global].StructuredOverrides[instructionKey]
		prior := string(before)
		stop := errors.New("refuse")
		m.Precondition = func(current wsconfig.Config) error { return stop }
		if err := m.Apply(global, opts, "", nil); !errors.Is(err, stop) {
			t.Fatalf("missed precondition: %v", err)
		}
		m.Precondition = nil
		if err := m.Apply(global, opts, "", nil); err != nil {
			t.Fatal(err)
		}
		fallback := m.AfterWrite(global, layers)
		if string(layers.Files[global].StructuredOverrides[instructionKey]) != prior {
			t.Fatal("fallback changed the old snapshot")
		}
		files, err := wsconfig.FileLayers(opts)
		if err != nil {
			t.Fatal(err)
		}
		layers = Layers{Files: files}
		for _, state := range []Layers{fallback, layers} {
			raw, ok := state.Files[global].StructuredOverrides[instructionKey]
			if ok != (step.want != "null") {
				t.Fatalf("wrong key presence for %s", step.want)
			}
			checkInstructionJSON(t, raw, step.want)
			entry := c.Entry(m.Key, m.Selectors, global, state)
			checkInstructionJSON(t, entry.Selectors, "{}")
			checkInstructionJSON(t, instructionSelected(t, entry), step.want)
			affected := c.AffectedEntries(m, global, state)
			if len(affected) != 1 {
				t.Fatalf("affected=%+v", affected)
			}
			want, _ := json.Marshal(entry)
			checkInstructionJSON(t, affected[0], string(want))
		}
	}
}

func TestHarnessInstructionTransferPartialMerge(t *testing.T) {
	c, src, dst := instructionCatalog(t), instructionOptions(t), instructionOptions(t)
	const global, project = wsconfig.ScopeGlobal, wsconfig.ScopeProject
	for _, key := range []string{instructionKey, wsconfig.HarnessInstructionsPrefix + "*", wsconfig.HarnessInstructionsPrefix + "ext-demo"} {
		if category, disposition := TransferClassification(key); category != "prompts" || disposition != "portable" {
			t.Fatalf("classification of %s: %s/%s", key, category, disposition)
		}
	}
	const patch = `{"disabled":true,"models":{"x/y.1":{"disabled":false},"__proto__":{"text":"incoming"}}}`
	saveTransferConfig(t, src, global, wsconfig.Config{StructuredOverrides: map[string]json.RawMessage{
		instructionKey: json.RawMessage(patch),
		wsconfig.HarnessInstructionsPrefix + "ext-demo":     json.RawMessage(`{"models":{"bad id":{"text":"invalid"}}}`),
		wsconfig.HarnessInstructionsPrefix + "unregistered": json.RawMessage(`{"text":"unknown"}`),
	}})
	saveTransferConfig(t, src, project, wsconfig.Config{StructuredOverrides: map[string]json.RawMessage{
		instructionKey: json.RawMessage(`{"text":"wrong scope"}`),
	}})
	bundle, err := c.StoredTransfer(src)
	if err != nil || len(bundle.Records) != 1 || bundle.Records[0].Scope != global || bundle.Records[0].Key != instructionKey {
		t.Fatalf("wrong export selection: %+v, %v", bundle, err)
	}
	checkInstructionJSON(t, bundle.Records[0].Value, patch)
	selection := []string{bundle.Records[0].ID}
	archive, err := c.ExportTransfer(src, selection)
	if err != nil {
		t.Fatal(err)
	}
	bundle, err = DecodeTransferBundle(archive)
	if err != nil {
		t.Fatal(err)
	}
	checkInstructionJSON(t, bundle.Records[0].Value, patch)

	const prior = `{"text":"local","models":{"x/y.1":{"text":"keep","disabled":true},"other":{"disabled":true},"__proto__":{"disabled":true}}}`
	const merged = `{"text":"local","disabled":true,"models":{"x/y.1":{"text":"keep","disabled":false},"other":{"disabled":true},"__proto__":{"text":"incoming","disabled":true}}}`
	stored := wsconfig.Config{
		StructuredOverrides: map[string]json.RawMessage{instructionKey: json.RawMessage(prior)},
		Overrides:           map[string]string{"preference.default": "unrelated"},
	}
	saveTransferConfig(t, dst, global, stored)
	preview := func(status, current string) string {
		t.Helper()
		p, err := c.PreviewTransfer(dst, global, bundle)
		if err != nil || len(p.Rows) != 1 || p.Rows[0].Status != status || !p.Rows[0].Applicable || p.Rows[0].Category != "prompts" {
			t.Fatalf("preview: %+v, %v", p, err)
		}
		checkInstructionJSON(t, p.Rows[0].Value, patch)
		checkInstructionJSON(t, p.Rows[0].Current, current)
		return p.Revision
	}
	stale := preview("changed", prior)
	stored.Overrides["preference.default"] = "newer"
	saveTransferConfig(t, dst, global, stored)
	if _, err := c.ApplyTransfer(dst, global, bundle, selection, stale); !errors.Is(err, wsconfig.ErrConfigStale) {
		t.Fatalf("stale import: %v", err)
	}
	rev, err := c.ApplyTransfer(dst, global, bundle, selection, preview("changed", prior))
	if err != nil {
		t.Fatal(err)
	}
	next, err := c.ApplyTransfer(dst, global, bundle, selection, preview("unchanged", merged))
	if err != nil || next != rev {
		t.Fatalf("repeated import rewrote file: %v", err)
	}
	cfg, _, err := wsconfig.ReadStoredConfig(dst, global)
	if err != nil || cfg.Overrides["preference.default"] != "newer" {
		t.Fatalf("unrelated preference lost: %v", err)
	}
	checkInstructionJSON(t, cfg.StructuredOverrides[instructionKey], merged)

	// A valid local sibling may be nonportable. It stays on disk only.
	stored.StructuredOverrides[instructionKey] = json.RawMessage(`{"text":"/Users/private/local"}`)
	saveTransferConfig(t, dst, global, stored)
	if _, err := c.ApplyTransfer(dst, global, bundle, selection, preview("changed", "null")); err != nil {
		t.Fatal(err)
	}
	preview("unchanged", "null")
}

func TestHarnessInstructionTransferRejections(t *testing.T) {
	c, opts := instructionCatalog(t), instructionOptions(t)
	const global, project = wsconfig.ScopeGlobal, wsconfig.ScopeProject
	const patch = `{"disabled":true}`
	good := transferRecord(global, instructionKey, patch, nil)
	for _, tc := range []struct {
		record TransferRecord
		scope  wsconfig.Scope
		status string
	}{
		{good, project, "global_only"},
		{transferRecord(project, instructionKey, patch, nil), global, "global_only"},
		{transferRecord(global, wsconfig.HarnessInstructionsPrefix+"*", patch, nil), global, "unknown_key"},
		{transferRecord(global, wsconfig.HarnessInstructionsPrefix+"unknown", patch, nil), global, "unknown_key"},
		{transferRecord(global, instructionKey, patch, map[string]string{"model": "x"}), global, "invalid_value"},
		{transferRecord(global, instructionKey, `{"models":{"x":{"disabled":0}}}`, nil), global, "invalid_value"},
		{transferRecord(global, instructionKey, `{"models":{"x":{"text":"private-content","extra":1}}}`, nil), global, "invalid_value"},
		{transferRecord(global, instructionKey, `{"models":{"bad id":{"text":"private-content"}}}`, nil), global, "invalid_value"},
		{transferRecord(global, instructionKey, `{"models":{"x":{"disabled":true,"disabled":false}}}`, nil), global, "unsafe_value"},
		{transferRecord(global, instructionKey, `{"models":{"token":{"text":"private-content"}}}`, nil), global, "unsafe_value"},
		{transferRecord(global, instructionKey, `{"text":"/Users/person/private-content"}`, nil), global, "unsafe_value"},
	} {
		bundle := TransferBundle{Records: []TransferRecord{tc.record}}
		p, err := c.PreviewTransfer(opts, tc.scope, bundle)
		if err != nil || len(p.Rows) != 1 || p.Rows[0].Applicable || p.Rows[0].Status != tc.status || p.Rows[0].Value != nil {
			t.Fatalf("rejected preview: %+v, %v; want %s", p, err, tc.status)
		}
		if _, err := c.ApplyTransfer(opts, tc.scope, bundle, []string{tc.record.ID}, p.Revision); err == nil || strings.Contains(err.Error(), "private-content") {
			t.Fatalf("invalid transfer accepted or disclosed: %v", err)
		}
	}
	forged := transferRecord(project, instructionKey, patch, nil)
	bundle := TransferBundle{Records: []TransferRecord{good, forged}}
	_, rev, err := wsconfig.ReadStoredConfig(opts, global)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ApplyTransfer(opts, global, bundle, []string{good.ID, forged.ID}, rev); !errors.Is(err, ErrScope) {
		t.Fatalf("invalid source coalesced: %v", err)
	}

	// Never overwrite malformed destination data or expose it in a preview.
	const malformed = `{"models":{"x":{"text":"private-content","extra":true}}}`
	saveTransferConfig(t, opts, global, wsconfig.Config{StructuredOverrides: map[string]json.RawMessage{instructionKey: json.RawMessage(malformed)}})
	bundle = TransferBundle{Records: []TransferRecord{good}}
	p, err := c.PreviewTransfer(opts, global, bundle)
	if err != nil || len(p.Rows) != 1 || p.Rows[0].Applicable || p.Rows[0].Current != nil || p.Rows[0].Status != "invalid_value" {
		t.Fatalf("malformed target: %+v, %v", p, err)
	}
	if _, err := c.ApplyTransfer(opts, global, bundle, []string{good.ID}, p.Revision); !errors.Is(err, ErrInvalid) || strings.Contains(err.Error(), "private-content") {
		t.Fatalf("malformed target accepted or disclosed: %v", err)
	}
}
