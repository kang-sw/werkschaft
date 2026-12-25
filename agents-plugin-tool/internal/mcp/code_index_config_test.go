package mcp

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// TestCodeIndexConfigRegistryGlobalOnlyLeadKeys pins the code index keys as
// registered once, global-only, lead-only, resolver-backed builtins with
// builtin defaults and boolean-only values for code_index.enabled.
func TestCodeIndexConfigRegistryGlobalOnlyLeadKeys(t *testing.T) {
	defaults := builtinConfigDefaults()
	want := map[string]string{
		wsconfig.ItemCodeIndexEnabled:          "true",
		wsconfig.ItemCodeIndexGrammarMirrorURL: "",
		wsconfig.ItemCodeIndexGrammarLocalDir:  "",
	}
	if len(codeIndexKeys) != len(want) {
		t.Fatalf("codeIndexKeys = %d keys, want %d", len(codeIndexKeys), len(want))
	}
	for key, def := range want {
		count := 0
		for _, entry := range configRegistry {
			if entry.Key == key {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("%s registered %d times, want once", key, count)
		}
		entry, ok := resolveConfigEntryForKey(key)
		if !ok || !entry.GlobalOnly() || !entry.RequiresLeadAuthority || !entry.ResolverBacked || !entry.NoAgentVisible || entry.Declared == nil || entry.RepoScoped() {
			t.Fatalf("%s entry flags = %+v", key, entry)
		}
		if got, ok := defaults[key]; !ok || got != def {
			t.Fatalf("%s builtin default = %q (present %t), want %q", key, got, ok, def)
		}
	}
	enabled := registryEntryByKey(wsconfig.ItemCodeIndexEnabled)
	if got := fieldEnum(enabled.ValueFields, "value"); !reflect.DeepEqual(got, []string{"true", "false"}) {
		t.Fatalf("code_index.enabled value enum = %v", got)
	}
	if _, err := enabled.Declared.normalize("maybe"); err == nil {
		t.Fatal("code_index.enabled accepted a non-boolean")
	}
	if got, err := enabled.Declared.normalize("FALSE"); err != nil || got != "false" {
		t.Fatalf("code_index.enabled normalize(FALSE) = %q, %v", got, err)
	}
}

func TestCodeIndexConfigTuningCatalogKnobs(t *testing.T) {
	opts := wsconfig.Options{ConfigHome: filepath.Join(t.TempDir(), "config"), CacheHome: t.TempDir()}
	resolver := wsconfig.NewResolver(opts, builtinConfigDefaults(), nil, nil)
	if err := resolver.Set(wsconfig.ItemCodeIndexEnabled, "false", wsconfig.SetOptions{}); err != nil {
		t.Fatal(err)
	}
	catalog, err := buildTuningCatalog(os.DirFS("../../../agents-plugin-wsflow/rsrc"), &resolver, "", "", false, opts)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]tuningScopedValue{}
	for _, knob := range catalog.Knobs {
		if knob.Kind == "code_index" {
			current, ok := knob.Current.(tuningScopedValue)
			if !ok {
				t.Fatalf("%s current = %T, want tuningScopedValue", knob.ID, knob.Current)
			}
			seen[knob.ID] = current
		}
	}
	want := map[string]tuningScopedValue{
		wsconfig.ItemCodeIndexEnabled:          {Value: "false", Scope: string(wsconfig.ScopeGlobal)},
		wsconfig.ItemCodeIndexGrammarMirrorURL: {Value: "", Scope: string(wsconfig.ScopeBuiltin)},
		wsconfig.ItemCodeIndexGrammarLocalDir:  {Value: "", Scope: string(wsconfig.ScopeBuiltin)},
	}
	if !reflect.DeepEqual(seen, want) {
		t.Fatalf("code_index knobs = %+v, want %+v", seen, want)
	}
}
