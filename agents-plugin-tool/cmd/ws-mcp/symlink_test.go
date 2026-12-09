package main

import (
	"errors"
	"os"
	"runtime"
	"syscall"
	"testing"
)

// mustSymlink skips only when Windows denies the symbolic-link privilege.
func mustSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" && errors.Is(err, syscall.Errno(1314)) { // ERROR_PRIVILEGE_NOT_HELD
			t.Skipf("symbolic links need Developer Mode or the privilege: %v", err)
		}
		t.Fatal(err)
	}
}
