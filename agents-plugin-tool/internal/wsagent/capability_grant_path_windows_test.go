//go:build windows

package wsagent

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// An explicit 8.3 short-name spelling resolves to the long canonical path,
// which is stored and enforced without '~'.
func TestCanonicalGrantPathWindowsShortName(t *testing.T) {
	long := filepath.Join(t.TempDir(), "capability grant long directory name")
	if err := os.Mkdir(long, 0o700); err != nil {
		t.Fatal(err)
	}
	p, err := syscall.UTF16PtrFromString(long)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, syscall.MAX_LONG_PATH)
	n, err := syscall.GetShortPathName(p, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) >= len(buf) {
		t.Fatalf("GetShortPathName(%q): n=%d err=%v", long, n, err)
	}
	short := syscall.UTF16ToString(buf[:n])
	if filepath.Base(short) == filepath.Base(long) || !strings.Contains(short, "~") {
		t.Skipf("8.3 short names are disabled on this volume: %q", short)
	}
	want, err := filepath.EvalSymlinks(long)
	if err != nil {
		t.Fatal(err)
	}
	r := NewRunner(Options{Dir: t.TempDir()})
	got, err := r.canonicalGrantPath(short)
	if err != nil || got != want || strings.Contains(got, "~") {
		t.Fatalf("canonicalGrantPath(%q) = %q, %v; want %q", short, got, err, want)
	}
}
