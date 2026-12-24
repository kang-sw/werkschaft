package wsdashboard

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Explicit fixtures must build the same immutable comparisons as constructors.
func loadedDenySet(bases []string) *denySet {
	s := &denySet{loaded: true, bases: bases}
	for _, base := range bases {
		s.lower = append(s.lower, strings.ToLower(base))
	}
	s.prepareComparisonPaths()
	return s
}

func TestCredentialComparisonPathParity(t *testing.T) {
	windows := runtime.GOOS == "windows"
	for _, tc := range []struct {
		name, base, candidate string
		want                  bool
	}{
		{"drive alias", `C:\Users\me\.aws`, `\\?\c:\USERS\me\.aws\credentials`, true},
		{"device drive alias", `\\?\C:\Users\me\.aws`, `\\.\C:\Users\me\.aws\credentials`, true},
		{"mixed slash dots", `C:\Users/me\.aws`, `//?/c:/Users/me/x/../.aws/./credentials`, true},
		{"drive sibling", `C:\foo`, `\\?\C:\foobar\credentials`, false},
		{"drive parent", `C:\foo`, `C:\foo\..\ordinary`, false},
		{"drive root", `C:\`, `\\.\C:\ordinary`, true},
		{"other drive", `C:\`, `D:\ordinary`, false},
		{"bare drive", `C:`, `C:/ordinary`, true},
		{"drive relative sibling", `C:`, `C:ordinary`, false},
		{"posix case", `/home/me/.aws`, `/HOME/ME/.AWS/credentials`, true},
		{"posix dot parent", `/home/me/x/../.aws/`, `/home/me/.aws/./credentials`, true},
		{"posix escape", `/home/me/.aws`, `/home/me/.aws/../ordinary`, false},
		{"posix sibling", `/home/me/.aws`, `/home/me/.aws-other/credentials`, false},
		{"posix root", `/`, `/ordinary`, true},
		{"dot equality", `.`, ``, true},
		{"dot child cleaning", `.`, `./ordinary`, false},
		{"empty base", ``, `.`, true},
		{"relative traversal", `../.aws`, `../.aws/credentials`, true},
		{"backslash child", `/home/me/.aws`, `/home/me/.aws\credentials`, windows},
		{"backslash base literal", `/home/me/.aws\literal`, `/home/me/.aws/literal`, windows},
		{"backslash same literal", `/home/me/.aws\literal`, `/home/me/.aws\literal/credentials`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := loadedDenySet([]string{tc.base})
			p := &ProviderCredentialProtection{deny: s}
			if got := p.DeniesName(tc.candidate); got != tc.want {
				t.Errorf("DeniesName(%q), base %q = %v, want %v", tc.candidate, tc.base, got, tc.want)
			}
			if got := s.containsBasePath(tc.candidate); got != tc.want {
				t.Errorf("containsBasePath(%q), base %q = %v, want %v", tc.candidate, tc.base, got, tc.want)
			}
		})
	}
}

// These retain the pre-optimization loops as an oracle for normalization order
// and boundary semantics, including host-specific filepath cleaning.
func legacyCredentialName(bases []string, candidate string) bool {
	name := credentialComparisonPath(candidate)
	for _, base := range bases {
		base = credentialComparisonPath(base)
		if name == base || strings.HasPrefix(name, strings.TrimRight(base, "/")+"/") {
			return true
		}
	}
	return false
}

func legacyDeniedBase(lower []string, candidate string) bool {
	name := credentialComparisonPath(candidate)
	for _, base := range lower {
		base = credentialComparisonPath(base)
		if name == base || strings.HasPrefix(name, base) &&
			(base[len(base)-1] == '/' || name[len(base)] == '/') {
			return true
		}
	}
	return false
}

func TestCredentialComparisonLegacyParity(t *testing.T) {
	bases := []string{
		"", ".", "..", "/", "///", "C:", `C:\`, "c:/", `C:\Foo`, `\\?\C:\Foo`,
		`\\.\C:\Foo`, "C:/Foo/../Secret/", `C:relative\Secret`,
		"/home/me/.aws", `/home/me/.aws\literal`, `\literal\secret`,
		`K:\Secret`, `İ:\Secret`, `\\?\K:\Secret`, "Ä/SECRET", "relative/../Secret",
	}
	candidates := []string{
		"", ".", "./ordinary", "../ordinary", "/", "/ordinary", "c:", "c:/ordinary",
		`C:\Foo\credentials`, `\\?\C:\Foo\credentials`, `\\.\C:\Foo\credentials`,
		"C:/FOO/./credentials", `C:\Foo\..\ordinary`, "c:/foobar",
		`k:/secret`, `k:\secret`, `i:/secret`, `\\?\k:\secret`, `/home/me/.aws\literal/credentials`,
	}
	for _, base := range bases {
		t.Run(base, func(t *testing.T) {
			s := loadedDenySet([]string{base})
			s.homes = []string{"/fixture-home"} // Exclude the no-home name fallback.
			p := &ProviderCredentialProtection{deny: s}
			for _, name := range append(candidates, base, base+"/child", base+"-sibling") {
				if got, want := p.DeniesName(name), legacyCredentialName(s.bases, name); got != want {
					t.Errorf("DeniesName(%q) = %v, legacy %v", name, got, want)
				}
				if got, want := s.containsBasePath(name), legacyDeniedBase(s.lower, name); got != want {
					t.Errorf("containsBasePath(%q) = %v, legacy %v", name, got, want)
				}
				want := deniedProcEnviron(name) || legacyDeniedBase(s.lower, credentialComparisonPath(name))
				if got := s.lexical(name); got != want {
					t.Errorf("lexical(%q) = %v, legacy %v", name, got, want)
				}
			}
		})
	}
	if runtime.GOOS != "windows" {
		// Kelvin sign folds to ASCII k, enabling drive parsing only when folded
		// before cleaning. POSIX otherwise preserves the literal backslash.
		s := loadedDenySet([]string{`K:\Secret`})
		p := &ProviderCredentialProtection{deny: s}
		if p.DeniesName("k:/secret") || !s.containsBasePath("k:/secret") {
			t.Fatal("provider and general deny normalization orders were merged")
		}
	}
}

func TestCredentialComparisonAllocationsDoNotScaleWithBases(t *testing.T) {
	for _, candidate := range []string{
		"/ordinary/workspace/src/file.go",
		`\\?\Z:\ORDINARY\workspace\.\src\file.go`,
		"/ORDINARY/workspace/x/../src/file.go",
	} {
		t.Run(candidate, func(t *testing.T) {
			var comparison string
			inputAllocs := testing.AllocsPerRun(100, func() {
				comparison = credentialComparisonPath(candidate)
			})
			if comparison == "" {
				t.Fatal("empty comparison fixture")
			}
			for _, count := range []int{1, 16, 128} {
				bases := make([]string, count)
				for i := range bases {
					bases[i] = fmt.Sprintf(`C:\CREDENTIALS\Store-%d\.\Secret`, i)
				}
				s := loadedDenySet(bases)
				p := &ProviderCredentialProtection{deny: s}
				for _, check := range []struct {
					name string
					call func(string) bool
				}{
					{"provider", p.DeniesName},
					{"deny", s.containsBasePath},
				} {
					if check.call(candidate) {
						t.Fatal("allocation fixture unexpectedly denied")
					}
					var denied bool
					allocs := testing.AllocsPerRun(100, func() {
						denied = check.call(candidate)
					})
					if denied || allocs > inputAllocs {
						t.Errorf("%s with %d bases = %.0f allocations, input normalization = %.0f", check.name, count, allocs, inputAllocs)
					}
					t.Logf("%s bases=%d allocations=%.0f input=%.0f", check.name, count, allocs, inputAllocs)
				}
			}
		})
	}
}

func isolateCredentialComparisonEnvironment(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME",
		"APPDATA", "LOCALAPPDATA", "WS_CACHE_HOME", "WS_CONFIG_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR",
		"PI_CODING_AGENT_DIR", "GH_CONFIG_DIR", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE", "KUBECONFIG"} {
		t.Setenv(key, filepath.Join(root, key))
	}
}

func TestCredentialComparisonConstructors(t *testing.T) {
	isolateCredentialComparisonEnvironment(t)
	for _, factory := range []struct {
		name string
		new  func() *ProviderCredentialProtection
	}{
		{"provider", NewProviderCredentialProtection},
		{"file", NewFileCredentialProtection},
	} {
		t.Run(factory.name, func(t *testing.T) {
			p := factory.new()
			if len(p.deny.bases) == 0 {
				t.Fatal("constructor has no credential bases")
			}
			for _, base := range p.deny.bases {
				if !p.DeniesName(base) || !p.DeniesName(filepath.Join(base, "child")) {
					t.Errorf("constructor omitted provider comparison for %q", base)
				}
				if !p.deny.containsBasePath(base) {
					t.Errorf("constructor omitted deny comparison for %q", base)
				}
			}
		})
	}
	for _, s := range []*denySet{newDenySet(), denySetFor([]string{t.TempDir()})} {
		s.load()
		if len(s.bases) == 0 {
			t.Fatal("lazy constructor has no credential bases")
		}
		for _, base := range s.bases {
			if !s.containsBasePath(base) {
				t.Errorf("lazy constructor omitted comparison for %q", base)
			}
		}
	}
}

func TestModelWriteProtectionComparisonConstruction(t *testing.T) {
	isolateCredentialComparisonEnvironment(t)
	p := NewModelFileWriteProtection()
	if p.stateErr != nil {
		t.Fatal(p.stateErr)
	}
	for _, name := range []string{p.stateDir, filepath.Join(p.stateDir, "session", "missing")} {
		if err := p.CheckPath(name); !errors.Is(err, errModelDaemonState) {
			t.Errorf("CheckPath(%q) = %v, want state denial", name, err)
		}
	}
	if p.stateRoot.containsBasePath(p.stateDir + "-sibling") {
		t.Fatal("state-root prefix sibling denied")
	}
	if p.rootLoaded {
		t.Fatal("lexical state denial loaded identities")
	}
}

func TestCredentialComparisonPreservesRawIdentityBases(t *testing.T) {
	base := filepath.Join(t.TempDir(), "MiXeD") + string(filepath.Separator) + "."
	s := loadedDenySet([]string{base})
	var seen []string
	s.stat = func(name string) (os.FileInfo, error) {
		seen = append(seen, name)
		return nil, os.ErrNotExist
	}
	s.identities()
	if len(s.bases) != 1 || s.bases[0] != base || len(seen) != 1 || seen[0] != base {
		t.Fatalf("raw identity bases changed: bases=%q stat=%q, want %q", s.bases, seen, base)
	}
}
