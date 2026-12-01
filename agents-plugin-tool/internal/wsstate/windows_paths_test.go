package wsstate

import (
	"strings"
	"testing"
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
