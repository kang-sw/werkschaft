//go:build windows

package wshttpauth

import (
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// fileAllAccess is FILE_ALL_ACCESS (SDDL "FA").
const fileAllAccess = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1FF

// The store file keeps the staged file's protected owner-only DACL across
// the atomic replace, on create and on every rewrite.
func TestStoreWindowsOwnerOnlyDACL(t *testing.T) {
	authDir := fixture(t)
	s := New(authDir, testSelfPort, noPurge)
	saved := mustSave(t, s, bearerSlot("x", "https://x.example/"), Material{Value: synth(t, "v")})
	path := filepath.Join(authDir, FileName)
	assertOwnerOnlyDACL(t, path)
	saved.Alias = "xa"
	mustSave(t, s, saved, Material{})
	assertOwnerOnlyDACL(t, path)
}

func assertOwnerOnlyDACL(t *testing.T, path string) {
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
	if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Mask != fileAllAccess {
		t.Fatalf("%s ACE type %d mask %#x (%s)", path, ace.Header.AceType, ace.Mask, sd.String())
	}
	if !(*windows.SID)(unsafe.Pointer(&ace.SidStart)).Equals(user.User.Sid) {
		t.Fatalf("%s ACE is not the current user: %s", path, sd.String())
	}
}
