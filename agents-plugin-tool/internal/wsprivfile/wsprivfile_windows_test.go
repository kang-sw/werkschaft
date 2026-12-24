//go:build windows

package wsprivfile

import (
	"path/filepath"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// fileAllAccess is FILE_ALL_ACCESS (SDDL "FA").
const fileAllAccess = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1FF

func assertOwnerOnly(t *testing.T, path string, wantFlags uint8) {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	control, _, err := sd.Control()
	if err != nil {
		t.Fatal(err)
	}
	if control&windows.SE_DACL_PROTECTED == 0 {
		t.Fatalf("%s DACL inherits: %s", path, sd.String())
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil || dacl.AceCount != 1 {
		t.Fatalf("%s DACL = %v, %v (%s)", path, dacl, err, sd.String())
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(dacl, 0, &ace); err != nil {
		t.Fatal(err)
	}
	if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || (wantFlags != 0 && ace.Header.AceFlags&wantFlags != wantFlags) || ace.Mask != fileAllAccess {
		t.Fatalf("%s ACE type %d flags %#x mask %#x (%s)", path, ace.Header.AceType, ace.Header.AceFlags, ace.Mask, sd.String())
	}
	if !(*windows.SID)(unsafe.Pointer(&ace.SidStart)).Equals(user.User.Sid) {
		t.Fatalf("%s ACE is not the current user: %s", path, sd.String())
	}
}

func TestCreateExclusiveAppliesProtectedOwnerOnlyDACLWhileHandleOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret.staged")
	f, err := CreateExclusive(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	assertOwnerOnly(t, path, 0)
	if _, err := f.WriteString("fixture"); err != nil {
		t.Fatal(err)
	}
	assertOwnerOnly(t, path, 0)
}

func TestBuildOwnerOnlyDACLKeepsDescriptorAliveAcrossGC(t *testing.T) {
	dacl, sd, err := BuildOwnerOnlyDACL("OICI")
	if err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	if dacl.AceCount != 1 {
		t.Fatalf("AceCount = %d", dacl.AceCount)
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(dacl, 0, &ace); err != nil {
		t.Fatal(err)
	}
	const oici = windows.OBJECT_INHERIT_ACE | windows.CONTAINER_INHERIT_ACE
	if ace.Header.AceFlags != oici {
		t.Fatalf("ACE flags = %#x, want %#x", ace.Header.AceFlags, oici)
	}
	runtime.KeepAlive(sd)
}
