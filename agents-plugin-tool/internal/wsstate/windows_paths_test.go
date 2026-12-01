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
