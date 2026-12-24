//go:build windows

package wsremote

import (
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// bridgeFileAllAccess is FILE_ALL_ACCESS (SDDL "FA").
const bridgeFileAllAccess = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1FF

// assertBridgeOwnerOnlyDACL checks path carries a protected DACL with one
// full-access ACE for the current user.
func assertBridgeOwnerOnlyDACL(t *testing.T, path string) {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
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
	if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Mask != bridgeFileAllAccess {
		t.Fatalf("%s ACE type %d mask %#x (%s)", path, ace.Header.AceType, ace.Mask, sd.String())
	}
	if !(*windows.SID)(unsafe.Pointer(&ace.SidStart)).Equals(user.User.Sid) {
		t.Fatalf("%s ACE is not the current user: %s", path, sd.String())
	}
}

// A freshly created bridge and a migrated v1 bridge (whose files a 0.56.x
// binary created with inherited permissions) both end up with owner-only
// protected DACLs on the database and both sidecars, and on the keyring.
func TestBridgeSecretsWindowsOwnerOnlyDACL(t *testing.T) {
	for _, tc := range []struct {
		name string
		v1   bool
	}{{"fresh", false}, {"migrated v1", true}} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), BridgeDBName)
			if tc.v1 {
				newBridgeV1Fixture(t).writeBridgeV1(t, path)
			}
			s, err := openFixtureBridgeStore(t, path, BridgeStoreOptions{Now: func() time.Time { return fxNow }})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			for _, p := range []string{path, path + "-wal", path + "-shm", keyringPathFor(path)} {
				assertBridgeOwnerOnlyDACL(t, p)
			}
		})
	}
}
