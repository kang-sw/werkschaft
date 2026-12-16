//go:build windows

package wsconfig

import (
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestRAMSnapshotAliasWindowsShortName(t *testing.T) {
	testSnapshotAliasVisibility(t, func(t *testing.T, dir string) string {
		t.Helper()
		p, err := syscall.UTF16PtrFromString(dir)
		if err != nil {
			t.Fatal(err)
		}
		buf := make([]uint16, syscall.MAX_LONG_PATH)
		n, err := syscall.GetShortPathName(p, &buf[0], uint32(len(buf)))
		if err != nil || n == 0 || int(n) >= len(buf) {
			t.Fatalf("GetShortPathName(%q): n=%d err=%v", dir, n, err)
		}
		short := syscall.UTF16ToString(buf[:n])
		if strings.EqualFold(filepath.Clean(short), dir) || !strings.Contains(short, "~") {
			t.Skipf("no distinct 8.3 name on this volume for %q", dir)
		}
		return short
	})
}
