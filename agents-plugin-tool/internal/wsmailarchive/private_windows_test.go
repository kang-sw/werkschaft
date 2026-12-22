//go:build windows

package wsmailarchive

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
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

// TestCreateDraftUploadSpoolWindowsOwnerOnly verifies the spool carries
// its protected owner-only DACL from creation even inside a controlled
// subfolder whose own DACL broadly grants Everyone read access with
// inheritable ACEs: the spool must not inherit the parent's broader
// permissions (the os.CreateTemp-on-Windows failure this guards), and
// the DACL is checked while the spool handle is still open. The folder
// lives only under t.TempDir() and is removed with it.
func TestCreateDraftUploadSpoolWindowsOwnerOnly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "shared-spool")
	if err := os.Mkdir(dir, 0o777); err != nil {
		t.Fatalf("Mkdir shared spool dir: %v", err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	// Everyone (WD) gets read access, and the current user gets full
	// access. Both grants apply to child files and folders. A spool created
	// by plain path inheritance would pick these ACEs up.
	broad, err := windows.SecurityDescriptorFromString(
		"D:P(A;OICI;FR;;;WD)(A;OICI;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		t.Fatalf("broad parent descriptor: %v", err)
	}
	broadDACL, _, err := broad.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, broadDACL, nil); err != nil {
		t.Fatalf("set broad parent DACL: %v", err)
	}
	// Prove the broad setup took effect, so a passing spool assertion
	// below is not vacuous.
	parentSD, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	parentDACL, _, err := parentSD.DACL()
	if err != nil || parentDACL == nil || parentDACL.AceCount < 2 {
		t.Fatalf("broad parent DACL not in effect: %v (%s)", err, parentSD.String())
	}

	spool, err := createDraftUploadSpool(dir)
	if err != nil {
		t.Fatalf("createDraftUploadSpool: %v", err)
	}
	spoolPath := spool.Name()
	// Safety net for fatal paths; the explicit close-before-remove below
	// is the asserted cleanup order.
	defer func() {
		_ = spool.Close()
		_ = os.Remove(spoolPath)
	}()
	if filepath.Dir(spoolPath) != dir {
		t.Fatalf("spool path = %q, want colocated in %q", spoolPath, dir)
	}
	if base := filepath.Base(spoolPath); !strings.HasPrefix(base, ".draft-upload-") || !strings.HasSuffix(base, ".spool") {
		t.Fatalf("spool name = %q, want .draft-upload-*.spool", base)
	}
	// While the spool handle is still open, and despite the broader
	// inheritable parent DACL, it must already be protected owner-only.
	assertOwnerOnlyProtectedDACL(t, spoolPath)

	payload := []byte("raw attachment bytes that must stay owner-only")
	if _, err := spool.Write(payload); err != nil {
		t.Fatalf("spool Write: %v", err)
	}
	if _, err := spool.Seek(0, io.SeekStart); err != nil {
		t.Fatalf("spool Seek: %v", err)
	}
	got, err := io.ReadAll(spool)
	if err != nil {
		t.Fatalf("spool Read: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("spool round-trip = %q, want %q", got, payload)
	}

	// A second spool gets a different random name; clean it up too.
	other, err := createDraftUploadSpool(dir)
	if err != nil {
		t.Fatalf("second createDraftUploadSpool: %v", err)
	}
	otherPath := other.Name()
	if otherPath == spoolPath {
		t.Fatalf("second spool reused name %q, want a distinct random name", otherPath)
	}
	assertOwnerOnlyProtectedDACL(t, otherPath)
	if err := other.Close(); err != nil {
		t.Fatalf("second spool Close: %v", err)
	}
	if err := os.Remove(otherPath); err != nil {
		t.Fatalf("second spool Remove: %v", err)
	}

	// Cleanup is Close before Remove (Windows cannot unlink an open file).
	if err := spool.Close(); err != nil {
		t.Fatalf("spool Close: %v", err)
	}
	if err := os.Remove(spoolPath); err != nil {
		t.Fatalf("spool Remove: %v", err)
	}
	if _, err := os.Lstat(spoolPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("spool after cleanup: err = %v, want not-exist", err)
	}
	if _, err := os.Lstat(otherPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("second spool after cleanup: err = %v, want not-exist", err)
	}
}
