//go:build windows

package wslock

import (
	"errors"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func verifyPayloadContainment() bool {
	// The real named-job containment assertions live in domain_windows_test.go.
	var inJob int32
	r, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob").Call(uintptr(windows.CurrentProcess()), 0, uintptr(unsafe.Pointer(&inJob)))
	return r != 0 && inJob != 0
}

func TestWindowsAccessDeniedFenceClassification(t *testing.T) {
	d := &windowsDomain{jobErr: windows.ERROR_ACCESS_DENIED}
	err := d.Fence(testContext(t))
	if !errors.Is(err, ErrAccessDenied) || !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Fatal("lost access denied", err)
	}
}

func TestWindowsProfilePathIgnoresEnvironment(t *testing.T) {
	home, err := windows.KnownFolderPath(windows.FOLDERID_Profile, windows.KF_FLAG_DEFAULT)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	got, err := ProfilePath()
	if err != nil || got != filepath.Join(home, ".werkschaft", "sys_lock_profile.json") {
		t.Fatal(got, err)
	}
}
