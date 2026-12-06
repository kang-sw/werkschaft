package wsexec

import (
	"reflect"
	"strings"
	"testing"
)

func TestChildEnvMissingPathInheritsOnlyProcessPath(t *testing.T) {
	daemonEnv := []string{
		"DAEMON_SECRET=must-not-leak",
		"HOME=/Users/daemon",
		"PATH=/usr/bin:/bin",
	}
	r := NewHarnessResolver(HarnessResolverConfig{
		GOOS:    "darwin",
		Environ: func() []string { return daemonEnv },
	})
	explicit := ResolveResult{
		Path:   "/opt/tools/bin/cli",
		Source: BinarySourceExplicit,
	}

	// 1. Empty non-nil env (e.g. from a nil-input env filter) inherits only daemon PATH,
	//    never unrelated daemon secrets.
	gotEmpty := r.ChildEnv([]string{}, explicit)
	wantEmpty := []string{"PATH=/opt/tools/bin:/usr/bin:/bin"}
	if !reflect.DeepEqual(gotEmpty, wantEmpty) {
		t.Fatalf("ChildEnv([]string{}) = %v, want %v", gotEmpty, wantEmpty)
	}

	// 2. Non-PATH env keeps caller entries and inherits only daemon PATH.
	gotNoPath := r.ChildEnv([]string{"FOO=bar", "SLOT=1"}, explicit)
	wantNoPath := []string{"FOO=bar", "SLOT=1", "PATH=/opt/tools/bin:/usr/bin:/bin"}
	if !reflect.DeepEqual(gotNoPath, wantNoPath) {
		t.Fatalf("ChildEnv(non-PATH) = %v, want %v", gotNoPath, wantNoPath)
	}
	for _, kv := range gotNoPath {
		if strings.HasPrefix(kv, "DAEMON_SECRET=") || strings.HasPrefix(kv, "HOME=") {
			t.Fatalf("ChildEnv leaked unrelated daemon var %q in %v", kv, gotNoPath)
		}
	}

	// 3. Explicit empty PATH= is preserved as empty (does NOT inherit daemon PATH).
	gotExplicitEmpty := r.ChildEnv([]string{"FOO=bar", "PATH="}, explicit)
	wantExplicitEmpty := []string{"FOO=bar", "PATH=/opt/tools/bin"}
	if !reflect.DeepEqual(gotExplicitEmpty, wantExplicitEmpty) {
		t.Fatalf("ChildEnv(explicit empty PATH=) = %v, want %v", gotExplicitEmpty, wantExplicitEmpty)
	}

	// 4. path source leaves every env form completely unchanged.
	pathRes := ResolveResult{Path: "/usr/bin/cli", Source: BinarySourcePath}
	for _, in := range [][]string{nil, {}, {"FOO=bar"}, {"PATH=/bin"}, {"PATH="}} {
		if got := r.ChildEnv(in, pathRes); !reflect.DeepEqual(got, in) {
			t.Fatalf("path source modified env %v -> %v", in, got)
		}
	}
}

func TestChildEnvWindowsMissingPathCasingAndExplicitEmpty(t *testing.T) {
	daemonWinEnv := []string{
		"DAEMON_SECRET=must-not-leak",
		`Path=C:\Windows\System32;C:\Windows`,
	}
	r := NewHarnessResolver(HarnessResolverConfig{
		GOOS:    "windows",
		Environ: func() []string { return daemonWinEnv },
		ReadRegistryPath: func() ([]string, error) {
			return []string{`C:\Program Files\nodejs`}, nil
		},
	})
	explicit := ResolveResult{
		Path:   `C:\Users\Alice\.local\bin\cli.exe`,
		Source: BinarySourceExplicit,
	}

	// Missing PATH on Windows inherits only daemon Path (preserving its casing)
	// plus binary dir and live Registry Path, with zero secret leak.
	gotNoPath := r.ChildEnv([]string{"KEEP=1"}, explicit)
	wantNoPath := []string{
		"KEEP=1",
		`Path=C:\Users\Alice\.local\bin;C:\Program Files\nodejs;C:\Windows\System32;C:\Windows`,
	}
	if !reflect.DeepEqual(gotNoPath, wantNoPath) {
		t.Fatalf("Windows missing PATH:\n got %v\nwant %v", gotNoPath, wantNoPath)
	}

	// Explicit empty Path= preserves empty base (does not pull in C:\Windows\System32),
	// still prepends binary dir + live Registry Path with preserved key casing.
	gotEmptyPath := r.ChildEnv([]string{"KEEP=1", "Path="}, explicit)
	wantEmptyPath := []string{
		"KEEP=1",
		`Path=C:\Users\Alice\.local\bin;C:\Program Files\nodejs`,
	}
	if !reflect.DeepEqual(gotEmptyPath, wantEmptyPath) {
		t.Fatalf("Windows explicit empty Path=:\n got %v\nwant %v", gotEmptyPath, wantEmptyPath)
	}

	// path source leaves Windows env unchanged.
	pathRes := ResolveResult{Path: `C:\Windows\System32\cli.exe`, Source: BinarySourcePath}
	in := []string{"KEEP=1", `Path=C:\Windows\System32`}
	if got := r.ChildEnv(in, pathRes); !reflect.DeepEqual(got, in) {
		t.Fatalf("Windows path source modified env: %v", got)
	}
}
