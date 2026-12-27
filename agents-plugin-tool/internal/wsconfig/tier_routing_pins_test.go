package wsconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

type pinWriteFixture struct {
	t    *testing.T
	opts Options
}

func newPinWriteFixture(t *testing.T) pinWriteFixture {
	t.Helper()
	return pinWriteFixture{t, Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), ProjectRoot: t.TempDir()}}
}

func (f pinWriteFixture) path(scope Scope) string {
	f.t.Helper()
	path, err := GlobalPath(f.opts)
	if scope == ScopeProject {
		path, err = Path(f.opts)
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return path
}

// writeFile replaces the file without invalidating any snapshot of it, as a
// foreign writer would.
func (f pinWriteFixture) writeFile(scope Scope, text string) {
	f.t.Helper()
	path := f.path(scope)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f pinWriteFixture) seed(scope Scope, routing string) {
	f.t.Helper()
	f.writeFile(scope, `{"structured_overrides":{"agent.tier_routing":`+routing+`}}`)
	InvalidatePath(f.path(scope))
}

func (f pinWriteFixture) bytes(scope Scope) []byte {
	f.t.Helper()
	raw, err := os.ReadFile(f.path(scope))
	if err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
	return raw
}

func (f pinWriteFixture) set(scope Scope, routing string) error {
	resolver := NewResolver(f.opts, nil, nil, nil)
	return resolver.SetStructured(ItemAgentTierRouting, json.RawMessage(routing), scope)
}

// accept writes a Project value and checks that it is what the file stores and
// that Global keeps its bytes.
func (f pinWriteFixture) accept(routing string) {
	f.t.Helper()
	global := f.bytes(ScopeGlobal)
	if err := f.set(ScopeProject, routing); err != nil {
		f.t.Fatalf("project write %s refused: %v", routing, err)
	}
	InvalidatePath(f.path(ScopeProject))
	got, err := LoadTierRoutingStored(f.opts, ScopeProject)
	if err != nil || !reflect.DeepEqual(got.Routing, mustRouting(f.t, routing)) {
		f.t.Fatalf("stored project = %+v, %v; want %s", got.Routing, err, routing)
	}
	if !bytes.Equal(global, f.bytes(ScopeGlobal)) {
		f.t.Fatalf("project write %s changed Global", routing)
	}
}

// refuse checks that a Project write is a graph refusal which writes nothing.
func (f pinWriteFixture) refuse(routing string) {
	f.t.Helper()
	project, global := f.bytes(ScopeProject), f.bytes(ScopeGlobal)
	if err := f.set(ScopeProject, routing); !errors.Is(err, ErrTierRoutingWrite) {
		f.t.Fatalf("project write %s = %v, want ErrTierRoutingWrite", routing, err)
	}
	if !bytes.Equal(project, f.bytes(ScopeProject)) || !bytes.Equal(global, f.bytes(ScopeGlobal)) {
		f.t.Fatalf("refused project write %s changed a file", routing)
	}
}

func TestProjectTierPinPredicate(t *testing.T) {
	valid := TierBundle{Harness: "claude", Model: "opus"}
	for _, tc := range []struct {
		name   string
		bundle TierBundle
		want   bool
	}{
		{"ws-pin-a", valid, true},
		{"ws-pin-7", valid, true},
		{"ws-pin-a1-b2-c3", valid, true},
		{"ws-pin-a", TierBundle{Harness: "claude", Model: "opus", Effort: "high"}, true},
		{"ws-pin-a", TierBundle{Harness: "werk", Provider: "openai", Model: "gpt"}, true},
		{"ws-pin-a", TierBundle{Harness: " claude ", Model: " opus ", Effort: " high "}, true},

		{"", valid, false},
		{"ws-pin", valid, false},
		{"ws-pin-", valid, false},
		{"ws-pin--a", valid, false},
		{"ws-pin-a-", valid, false},
		{"ws-pin-a--b", valid, false},
		{"ws-pin-A", valid, false},
		{"ws-pin-a_b", valid, false},
		{"ws-pin-a b", valid, false},
		{"ws-pin-a\n", valid, false},
		{"WS-PIN-a", valid, false},
		{"ws-pina", valid, false},
		{"my-ws-pin-a", valid, false},
		{"budget", valid, false},

		{"ws-pin-a", TierBundle{}, false},
		{"ws-pin-a", TierBundle{Model: "opus"}, false},
		{"ws-pin-a", TierBundle{Harness: "claude"}, false},
		{"ws-pin-a", TierBundle{Harness: "claude", Model: "  "}, false},
		{"ws-pin-a", TierBundle{Harness: "Claude", Model: "opus"}, false},
		{"ws-pin-a", TierBundle{Harness: "claude", Model: "two words"}, false},
		{"ws-pin-a", TierBundle{Harness: "claude", Model: "opus", Effort: "High"}, false},
		{"ws-pin-a", TierBundle{Harness: "claude", Provider: "openai", Model: "opus"}, false},
		{"ws-pin-a", TierBundle{Harness: "werk", Provider: "nosuch", Model: "gpt"}, false},

		{"ws-pin-a", TierBundle{Slots: map[string]TierSlot{"small": {Harness: "claude", Model: "opus"}}}, false},
		{"ws-pin-a", TierBundle{Harness: "claude", Model: "opus", Slots: map[string]TierSlot{}}, false},
	} {
		before := tc.bundle
		if got := IsTierPin(tc.name, tc.bundle); got != tc.want {
			t.Errorf("IsTierPin(%q, %+v) = %v, want %v", tc.name, tc.bundle, got, tc.want)
		}
		if !reflect.DeepEqual(before, tc.bundle) {
			t.Errorf("IsTierPin changed its argument to %+v", tc.bundle)
		}
	}
}

func TestProjectTierPinDirectWriteLifecycle(t *testing.T) {
	f := newPinWriteFixture(t)
	// A Global write never enforces the pin shape on the reserved prefix.
	if err := f.set(ScopeGlobal, `{"bundles":{"shared":{"harness":"codex","model":"g"},"ws-pin-multi":{"slots":{"small":{"harness":"codex","model":"g"}}}}}`); err != nil {
		t.Fatalf("hand-made Global prefixed bundle refused: %v", err)
	}
	// New and unreferenced, changed, referenced, joined by a second one.
	f.accept(`{"bundles":{"ws-pin-a":{"harness":"claude","model":"one"}}}`)
	f.accept(`{"bundles":{"ws-pin-a":{"harness":"codex","model":"two","effort":"high"}}}`)
	f.accept(`{"nodes":{"review":{"large":"ws-pin-a"}},"bundles":{"ws-pin-a":{"harness":"codex","model":"two","effort":"high"}}}`)
	f.accept(`{"nodes":{"review":{"large":"ws-pin-a"}},"bundles":{"ws-pin-a":{"harness":"codex","model":"two","effort":"high"},"ws-pin-b":{"harness":"claude","model":"orphan"}}}`)
	// Deleting one pin, then all of them.
	f.accept(`{"nodes":{"review":{"large":"ws-pin-a"}},"bundles":{"ws-pin-a":{"harness":"codex","model":"two","effort":"high"}}}`)
	f.accept(`{"nodes":{"review":{"large":"shared:large"}}}`)
}

func TestProjectTierPinDirectWriteRefusesOrdinaryBundles(t *testing.T) {
	f := newPinWriteFixture(t)
	f.seed(ScopeGlobal, `{"bundles":{"shared":{"harness":"codex","model":"g"}}}`)
	const kept = `"ws-pin-a":{"harness":"claude","model":"one"}`
	f.accept(`{"bundles":{` + kept + `}}`)
	for _, routing := range []string{
		`{"bundles":{` + kept + `,"named":{"harness":"claude","model":"m"}}}`,
		`{"bundles":{` + kept + `,"multi":{"slots":{"small":{"harness":"claude","model":"m"}}}}}`,
		`{"bundles":{` + kept + `,"ws-pin-b":{"slots":{"small":{"harness":"claude","model":"m"}}}}}`,
		`{"bundles":{` + kept + `,"ws-pin":{"harness":"claude","model":"m"}}}`,
		// A stored pin cannot be turned into a multi-slot bundle.
		`{"bundles":{"ws-pin-a":{"slots":{"small":{"harness":"claude","model":"one"}}}}}`,
		// A good pin does not carry an ordinary bundle through.
		`{"bundles":{` + kept + `,"ws-pin-b":{"harness":"claude","model":"m"},"zz":{"harness":"claude","model":"m"}}}`,
	} {
		f.refuse(routing)
	}
}

func TestProjectTierPinDirectWriteRefusesGlobalNames(t *testing.T) {
	f := newPinWriteFixture(t)
	f.accept(`{"bundles":{"ws-pin-late":{"harness":"claude","model":"mine"}}}`)
	// Load a snapshot in which Global has no bundles, then publish the names
	// behind it: the guard has to read the file.
	f.seed(ScopeGlobal, `{}`)
	if got, err := LoadTierRoutingStored(f.opts, ScopeGlobal); err != nil || len(got.Routing.Bundles) != 0 {
		t.Fatalf("primed Global = %+v, %v", got, err)
	}
	f.writeFile(ScopeGlobal, `{"structured_overrides":{"agent.tier_routing":{"bundles":{
		"ws-pin-late":{"harness":"codex","model":"global"},
		"ws-pin-g":{"harness":"codex","model":"global"},
		"ws-pin-multi":{"slots":{"small":{"harness":"codex","model":"global"}}}}}}}`)
	const late = `"ws-pin-late":{"harness":"claude","model":"mine"}`
	for _, routing := range []string{
		`{"bundles":{` + late + `,"ws-pin-g":{"harness":"claude","model":"other"}}}`,
		// An identical copy would still shadow Global.
		`{"bundles":{` + late + `,"ws-pin-g":{"harness":"codex","model":"global"}}}`,
		`{"bundles":{` + late + `,"ws-pin-multi":{"harness":"claude","model":"m"}}}`,
		`{"bundles":{"ws-pin-late":{"harness":"claude","model":"edited"}}}`,
		`{"bundles":{"ws-pin-late":{"harness":"codex","model":"global"}}}`,
	} {
		f.refuse(routing)
	}
	// The stored one stays usable beside a new pin, and can be deleted.
	f.accept(`{"nodes":{"review":{"*":"ws-pin-late"}},"bundles":{` + late + `,"ws-pin-new":{"harness":"claude","model":"m"}}}`)
	f.accept(`{"bundles":{"ws-pin-new":{"harness":"claude","model":"m"}}}`)
}

func TestProjectTierPinDirectWriteKeepsLegacyShadow(t *testing.T) {
	f := newPinWriteFixture(t)
	f.seed(ScopeGlobal, `{"bundles":{"shared":{"harness":"codex","model":"global"}}}`)
	const legacy = `"shared":{"harness":"claude","model":"project"},"team":{"slots":{"small":{"harness":"claude","model":"s"}}},"ws-pin-wide":{"slots":{"large":{"harness":"claude","model":"l"}}}`
	f.seed(ScopeProject, `{"bundles":{`+legacy+`}}`)
	f.accept(`{"nodes":{"review":{"*":"shared:*"}},"bundles":{` + legacy + `,"ws-pin-a":{"harness":"claude","model":"m"}}}`)
	f.refuse(`{"bundles":{"shared":{"harness":"claude","model":"edited"},"ws-pin-a":{"harness":"claude","model":"m"}}}`)
	f.accept(`{"bundles":{"ws-pin-a":{"harness":"claude","model":"m"}}}`)
}

func TestProjectTierPinDirectWriteUnreadableGlobal(t *testing.T) {
	const legacy = `"team":{"slots":{"small":{"harness":"claude","model":"s"}}}`
	const pin = `"ws-pin-a":{"harness":"claude","model":"one"}`
	for name, broken := range map[string]string{
		"empty file":            ``,
		"malformed config":      `{"structured_overrides":`,
		"malformed tier value":  `{"structured_overrides":{"agent.tier_routing":{"bundles":[]}}}`,
		"invalid tier bundle":   `{"structured_overrides":{"agent.tier_routing":{"bundles":{"b":{"harness":"claude"}}}}}`,
		"Project-only in value": `{"structured_overrides":{"agent.tier_routing":{"bare":{"large":"claude.large"}}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newPinWriteFixture(t)
			f.seed(ScopeGlobal, `{}`)
			f.seed(ScopeProject, `{"bundles":{`+legacy+`,`+pin+`}}`)
			if _, err := LoadTierRoutingStored(f.opts, ScopeGlobal); err != nil {
				t.Fatal(err)
			}
			// The readable snapshot above must not hide the broken file.
			f.writeFile(ScopeGlobal, broken)
			if _, err := ReadGlobalTierRoutingFresh(f.opts); err == nil {
				t.Fatal("broken Global read as valid")
			}
			f.refuse(`{"bundles":{` + legacy + `,` + pin + `,"ws-pin-b":{"harness":"claude","model":"new"}}}`)
			f.refuse(`{"bundles":{` + legacy + `,"ws-pin-a":{"harness":"claude","model":"edited"}}}`)
			f.accept(`{"nodes":{"review":{"*":"ws-pin-a"}},"bundles":{` + legacy + `,` + pin + `}}`)
			f.accept(`{"bundles":{` + pin + `}}`)
			f.accept(`{"nodes":{"review":{"*":"claude.*"}}}`)
		})
	}
	t.Run("absent file", func(t *testing.T) {
		f := newPinWriteFixture(t)
		if got, err := ReadGlobalTierRoutingFresh(f.opts); err != nil || len(got.Bundles) != 0 {
			t.Fatalf("absent Global = %+v, %v", got, err)
		}
		f.accept(`{"bundles":{` + pin + `}}`)
	})
}
