package wsexec

import (
	"errors"
	"testing"
)

func TestHarnessWindowsOverrideRejectsNonExecutableExtensions(t *testing.T) {
	fs := newFakeFS("windows")
	for _, name := range []string{"notes.txt", "cli", "cli.ps1", "cli.exe", "cli.CMD", "cli.bat", "cli.com"} {
		fs.addFile(`C:\Tools\`+name, 0o644)
	}
	r := NewHarnessResolver(HarnessResolverConfig{
		GOOS: "windows", Stat: fs.stat,
		Environ: func() []string { return []string{"PATHEXT=.COM;.EXE;.BAT;.CMD"} },
	})
	for _, name := range []string{"notes.txt", "cli", "cli.ps1"} {
		path := `C:\Tools\` + name
		if err := r.ValidateOverride(path); !errors.Is(err, ErrMissingOverride) {
			t.Fatalf("saved %q: %v", path, err)
		}
		got, err := r.Resolve(HarnessOptions{Command: "cli", Override: path})
		if !errors.Is(err, ErrMissingOverride) || got.Source != BinarySourceMissingOverride || got.Path != "" {
			t.Fatalf("stored invalid override=%+v %v", got, err)
		}
		gotDiscovery := r.Discover(HarnessOptions{Command: "cli", Override: path})
		if !errors.Is(gotDiscovery.Err, ErrMissingOverride) || gotDiscovery.Resolved.Source != BinarySourceMissingOverride {
			t.Fatalf("discovered invalid override=%+v", gotDiscovery)
		}
	}
	for _, name := range []string{"cli.exe", "cli.CMD", "cli.bat", "cli.com"} {
		if err := r.ValidateOverride(`C:\Tools\` + name); err != nil {
			t.Fatalf("refused executable extension %s: %v", name, err)
		}
	}
}
