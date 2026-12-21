//go:build windows

package wsmailarchive

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// fileAllAccess is FILE_ALL_ACCESS (SDDL "FA"); x/sys/windows has no name for it.
const fileAllAccess = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1FF

// assertOwnerOnlyProtectedDACL reads the DACL structurally: one protected,
// non-inherited allow ACE with full access for the current user alone. The
// SDDL string form is not compared because aliases (e.g. the built-in
// administrator prints as "LA") and auto-inherited flags vary by runner.
func assertOwnerOnlyProtectedDACL(t *testing.T, path string) {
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
		t.Fatalf("%s DACL inherits from its parent: control %#x, DACL %s", path, control, sd.String())
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		t.Fatalf("%s has no DACL: %v (%s)", path, err, sd.String())
	}
	if dacl.AceCount != 1 {
		t.Fatalf("%s DACL has %d entries, want only the current user: %s", path, dacl.AceCount, sd.String())
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(dacl, 0, &ace); err != nil {
		t.Fatal(err)
	}
	owner := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
	if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || !owner.Equals(user.User.Sid) || ace.Mask != fileAllAccess {
		t.Fatalf("%s DACL = %s, want one allow entry with full access for %s", path, sd.String(), user.User.Sid)
	}
}

func TestStorePrivateWindowsOwnerOnlyDACL(t *testing.T) {
	privatePath := filepath.Join(t.TempDir(), DefaultDBName)
	if err := makePrivate(privatePath); err != nil {
		t.Fatalf("makePrivate: %v", err)
	}
	assertOwnerOnlyProtectedDACL(t, privatePath)
	// makePrivate pre-creates both side files owner-only before SQLite ever
	// opens them.
	assertOwnerOnlyProtectedDACL(t, privatePath+"-wal")
	assertOwnerOnlyProtectedDACL(t, privatePath+"-journal")

	// Open secures the SQLite-created database and WAL side file.
	path := filepath.Join(t.TempDir(), DefaultDBName)
	s := mustOpen(t, "", path)
	assertOwnerOnlyProtectedDACL(t, path)
	if _, err := s.PutBlob(context.Background(),
		Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"},
		bytes.NewReader([]byte("windows")), "", nil, ""); err != nil {
		t.Fatalf("PutBlob: %v", err)
	}
	assertOwnerOnlyProtectedDACL(t, path)
	assertOwnerOnlyProtectedDACL(t, path+"-wal")
}

func TestOpenWindowsSpecialPathAdoption(t *testing.T) {
	// '#', '%', spaces, and brackets are legal in NTFS names but must survive
	// SQLite URI escaping (wssqlite.FileURI) on the way in and back out.
	dir := filepath.Join(t.TempDir(), "mail archive #1 %40 [v1] & co")
	override := filepath.Join(dir, DefaultDBName)
	s := mustOpen(t, "", override)
	owner := Owner{PluginID: "p1", WorkspaceExtID: "w1", ExtMsgID: "m1"}
	blob, err := s.PutBlob(context.Background(), owner, bytes.NewReader([]byte("special-windows")), "", nil, "")
	if err != nil {
		t.Fatalf("PutBlob: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	assertOwnerOnlyProtectedDACL(t, override)

	reopened := mustOpen(t, "", override)
	if reopened.Path() != override {
		t.Fatalf("Path() = %q, want %q", reopened.Path(), override)
	}
	_, body := readBlobAll(t, reopened, owner, blob.SHA256)
	if string(body) != "special-windows" {
		t.Fatalf("adopted blob body = %q, want special-windows", body)
	}
}
