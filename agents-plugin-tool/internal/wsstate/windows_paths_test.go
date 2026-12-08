package wsstate

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPresentPath(t *testing.T) {
	for _, p := range []string{`\\?\C:\foo\bar.md`, `//?/C:/foo/bar.md`} {
		if got := PresentPath(p); got != p[4:] {
			t.Errorf("%q: %q", p, got)
		}
	}
	for _, p := range []string{
		`\\?\C:\` + strings.Repeat("a", 237), `\\?\UNC\server\share`,
		`\\?\C:\foo.\x`, `\\?\C:\foo \x`, `\\?\C:\..\x`, `\\?\C:\.\x`,
		`\\?\C:\CON`, `\\?\C:\NUL.txt`, `\\?\C:\COM1.md`, `\\?\C:\LPT9`,
		`\\?\C:\CON .txt`, `\\.\C:\foo`, `\\?\C:`, `\\?\Volume{guid}\foo`,
	} {
		if got := PresentPath(p); got != p {
			t.Errorf("%q changed to %q", p, got)
		}
	}
}

func TestPresentPathBoundaryKeepsLongExtendedDrive(t *testing.T) {
	short := `\\?\C:\safe\file.md`
	if got := PresentPath(short); got != `C:\safe\file.md` {
		t.Fatalf("short path = %q", got)
	}
	prefix := `\\?\C:\`
	long := prefix + strings.Repeat("a", 240-len(prefix))
	if len(long) != 240 {
		t.Fatalf("test path length = %d, want 240", len(long))
	}
	if got := PresentPath(long); got != long {
		t.Fatalf("long path = %q, want extended spelling preserved", got)
	}
}

func TestGeneratedPathCallersPresentExtendedDriveRoots(t *testing.T) {
	for _, tc := range []struct {
		name string
		long bool
	}{
		{name: "short", long: false},
		{name: "long", long: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := extendedDriveRootForTest(t, tc.long)
			manager := NewManager(Options{Now: func() time.Time { return fixedNow }})

			plan, err := manager.generatePlanPaths(root, "plan", []string{"plan"})
			if err != nil {
				t.Fatalf("generatePlanPaths returned error: %v", err)
			}
			clone, err := manager.generateClonePaths(Layout{SharedDir: filepath.Join(root, "shared")}, "clone", []string{"clone"})
			if err != nil {
				t.Fatalf("generateClonePaths returned error: %v", err)
			}
			for _, generated := range append(plan, clone...) {
				if tc.long {
					if len(generated.Path) < 240 || !strings.HasPrefix(generated.Path, root) {
						t.Fatalf("long generated path = %q, want >=240 bytes with extended prefix", generated.Path)
					}
				} else {
					if strings.HasPrefix(generated.Path, `\\?\`) || !strings.HasPrefix(generated.Path, root[4:]) {
						t.Fatalf("short generated path = %q, want normalized root %q", generated.Path, root[4:])
					}
				}
			}

			if runtime.GOOS == "windows" {
				manager = NewManager(Options{CacheHome: filepath.Join(root, "cache"), Now: func() time.Time { return fixedNow }})
				paths, err := manager.GeneratePaths(initRepo(t), "review", []string{"review"})
				if err != nil {
					t.Fatalf("GeneratePaths returned error: %v", err)
				}
				if tc.long && len(paths[0].Path) < 240 {
					t.Fatalf("long GeneratePaths result = %q, want >=240 bytes", paths[0].Path)
				}
				if tc.long && !strings.HasPrefix(paths[0].Path, filepath.Join(root, "cache")) {
					t.Fatalf("long GeneratePaths result = %q, want extended cache root", paths[0].Path)
				}
				if !tc.long && (strings.HasPrefix(paths[0].Path, `\\?\`) || !strings.HasPrefix(paths[0].Path, filepath.Join(root[4:], "cache"))) {
					t.Fatalf("short GeneratePaths result = %q, want normalized cache root", paths[0].Path)
				}
			}
		})
	}
}

func extendedDriveRootForTest(t *testing.T, long bool) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		// CacheRoot resolves Windows 8.3 aliases too; compare its physical
		// spelling while retaining the extended drive-prefix assertions.
		root := `\\?\` + wstestutil.CanonicalTempDir(t)
		if long {
			root += strings.Repeat("a", 220)
		}
		return root
	}
	work := t.TempDir()
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(work); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(previous) })
	root := `\\?\C:\safe`
	if long {
		root += strings.Repeat("a", 240-len(root))
	}
	return root
}
