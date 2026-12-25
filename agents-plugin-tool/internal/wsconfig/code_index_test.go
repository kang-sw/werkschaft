package wsconfig

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscodeindex"
)

func TestCodeIndexConfigGlobalOnly(t *testing.T) {
	for _, key := range CodeIndexKeys {
		if !GlobalOnly(key) || DefaultScope(key) != ScopeGlobal || RepoScoped(key, true) {
			t.Fatalf("unsafe scope for %s", key)
		}
	}
}

func TestCodeIndexConfigWriteValidation(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "grammars")
	for _, tc := range []struct {
		key, value string
		ok         bool
	}{
		{ItemCodeIndexEnabled, "", true},
		{ItemCodeIndexEnabled, "true", true},
		{ItemCodeIndexEnabled, "false", true},
		{ItemCodeIndexEnabled, "maybe", false},
		{ItemCodeIndexGrammarMirrorURL, "", true},
		{ItemCodeIndexGrammarMirrorURL, "https://mirror.example/grammars/", true},
		{ItemCodeIndexGrammarMirrorURL, "http://mirror.example/grammars/", false},
		{ItemCodeIndexGrammarMirrorURL, "https://user:secret@mirror.example/", false},
		{ItemCodeIndexGrammarMirrorURL, "https://mirror.example/?token=secret", false},
		{ItemCodeIndexGrammarMirrorURL, "https://mirror.example/#frag", false},
		{ItemCodeIndexGrammarMirrorURL, "https:///grammars", false},
		{ItemCodeIndexGrammarLocalDir, "", true},
		{ItemCodeIndexGrammarLocalDir, abs, true},
		{ItemCodeIndexGrammarLocalDir, "relative/grammars", false},
	} {
		err := checkSet(tc.key, map[string]string{tc.key: tc.value})
		if (err == nil) != tc.ok {
			t.Fatalf("%s %q: %v", tc.key, tc.value, err)
		}
		if err != nil && strings.Contains(err.Error(), "secret") {
			t.Fatalf("%s: error echoes the stored value: %v", tc.key, err)
		}
	}
	// A bad sibling value never blocks a write of another key.
	if err := checkSet(ItemCodeIndexEnabled, map[string]string{ItemCodeIndexEnabled: "false", ItemCodeIndexGrammarMirrorURL: "http://bad"}); err != nil {
		t.Fatalf("sibling value blocked an unrelated write: %v", err)
	}
}

func TestCodeIndexConfigMirrorValidationMatchesLoader(t *testing.T) {
	for _, raw := range []string{
		"https://mirror.example/grammars/", "https://mirror.example", "https://mirror.example:8443/a/b",
		"http://mirror.example/", "ftp://mirror.example/", "https://user@mirror.example/",
		"https://mirror.example/?", "https://mirror.example/?q=1", "https://mirror.example/#f",
		"https:///path", "https://[::1]/g", "mirror.example/grammars", " https://mirror.example/",
	} {
		want := wscodeindex.ValidateMirrorURL(raw) == nil
		if got := validCodeIndexMirrorURL(raw); got != want {
			t.Errorf("%q: wsconfig valid=%t, wscodeindex valid=%t", raw, got, want)
		}
	}
}

type codeIndexStubGetter map[string]string

func (g codeIndexStubGetter) Get(_, key string) (ResolvedValue, error) {
	if v, ok := g[key]; ok {
		return ResolvedValue{Value: v, Scope: ScopeGlobal}, nil
	}
	return ResolvedValue{Scope: ScopeBuiltin}, nil
}

func TestCodeIndexConfigReadSettings(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "grammars")
	for _, tc := range []struct {
		name   string
		stored codeIndexStubGetter
		want   CodeIndexSettings
		notes  int
	}{
		{name: "unset keeps builtin true", stored: codeIndexStubGetter{}, want: CodeIndexSettings{Enabled: true}},
		{name: "explicit false disables", stored: codeIndexStubGetter{ItemCodeIndexEnabled: "false"}, want: CodeIndexSettings{Enabled: false}},
		{name: "explicit true", stored: codeIndexStubGetter{ItemCodeIndexEnabled: "true"}, want: CodeIndexSettings{Enabled: true}},
		{name: "garbage keeps true with note", stored: codeIndexStubGetter{ItemCodeIndexEnabled: "off-ish"}, want: CodeIndexSettings{Enabled: true}, notes: 1},
		{name: "valid overrides pass", stored: codeIndexStubGetter{ItemCodeIndexGrammarMirrorURL: "https://mirror.example/g/", ItemCodeIndexGrammarLocalDir: abs},
			want: CodeIndexSettings{Enabled: true, MirrorURL: "https://mirror.example/g/", LocalDir: abs}},
		{name: "hand-edited bad values skipped with notes", stored: codeIndexStubGetter{ItemCodeIndexGrammarMirrorURL: "http://user:secret@mirror.example/", ItemCodeIndexGrammarLocalDir: "rel"},
			want: CodeIndexSettings{Enabled: true}, notes: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ReadCodeIndexSettings(tc.stored)
			if err != nil {
				t.Fatal(err)
			}
			if got.Enabled != tc.want.Enabled || got.MirrorURL != tc.want.MirrorURL || got.LocalDir != tc.want.LocalDir || len(got.Notes) != tc.notes {
				t.Fatalf("got %+v, want %+v with %d notes", got, tc.want, tc.notes)
			}
			for _, note := range got.Notes {
				if strings.Contains(note, "secret") {
					t.Fatalf("note echoes the stored value: %s", note)
				}
			}
		})
	}
}

type codeIndexFailGetter struct{}

func (codeIndexFailGetter) Get(string, string) (ResolvedValue, error) {
	return ResolvedValue{}, errors.New("boom")
}

func TestCodeIndexConfigReadSettingsResolverError(t *testing.T) {
	if _, err := ReadCodeIndexSettings(codeIndexFailGetter{}); err == nil {
		t.Fatal("resolver error was swallowed")
	}
}

// TestCodeIndexConfigGlobalResolverHonorsBooleans drives a real Resolver: an
// unset key stays enabled even without a builtin defaults map, a stored global
// false wins over a builtin true, and write-time guards refuse project scope
// and non-HTTPS mirrors.
func TestCodeIndexConfigGlobalResolverHonorsBooleans(t *testing.T) {
	opts := Options{ConfigHome: filepath.Join(t.TempDir(), "config"), CacheHome: t.TempDir()}
	r := NewResolver(opts, nil, nil, nil)
	if got, err := ReadCodeIndexSettings(&r); err != nil || !got.Enabled {
		t.Fatalf("no defaults map: got %+v, %v; want enabled", got, err)
	}
	if err := r.Set(ItemCodeIndexEnabled, "false", SetOptions{}); err != nil {
		t.Fatal(err)
	}
	withDefaults := NewResolver(opts, map[string]string{ItemCodeIndexEnabled: "true"}, nil, nil)
	if got, err := ReadCodeIndexSettings(&withDefaults); err != nil || got.Enabled {
		t.Fatalf("global false: got %+v, %v; want disabled", got, err)
	}
	if err := r.Set(ItemCodeIndexEnabled, "true", SetOptions{ExplicitScope: ScopeProject}); err == nil {
		t.Fatal("project-scope write of a global-only key was accepted")
	}
	if err := r.Set(ItemCodeIndexGrammarMirrorURL, "http://mirror.example/", SetOptions{}); err == nil {
		t.Fatal("non-HTTPS mirror was accepted at write")
	}
}
