//go:build windows

package wslock

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func setFileDACLFromSDDL(t *testing.T, path, sddl string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatalf("SecurityDescriptorFromString(%q): %v", sddl, err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatalf("DACL(%q): %v", sddl, err)
	}
	if err := windows.SetNamedSecurityInfo(
		path,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil,
		nil,
		dacl,
		nil,
	); err != nil {
		t.Fatalf("SetNamedSecurityInfo(%q): %v", path, err)
	}
}

func TestWindowsDeletePendingMapsToNotExistWhileRealACLDeniedStaysPermission(t *testing.T) {
	t.Run("classic_delete_pending_maps_to_not_exist", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "v1_boot_00000000000000000001_00000000-0000-0000-0000-000000000001_00000000000000000001_waiting")
		if err := os.WriteFile(path, []byte(`{"version":1}`), 0o600); err != nil {
			t.Fatal(err)
		}

		// Hold a full-sharing read handle open, then invoke classic Win32
		// DeleteFileW (non-POSIX delete, matching older peers / os.Remove) so
		// NTFS keeps the entry in STATUS_DELETE_PENDING until reader closes.
		reader, err := openReadFile(path)
		if err != nil {
			t.Fatalf("openReadFile(holder): %v", err)
		}
		defer reader.Close()

		pathPtr, err := windows.UTF16PtrFromString(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := windows.DeleteFile(pathPtr); err != nil {
			t.Fatalf("classic DeleteFile failed while FILE_SHARE_DELETE reader held: %v", err)
		}

		if f, err := openReadFile(path); err == nil {
			_ = f.Close()
			t.Fatal("openReadFile unexpectedly succeeded on delete-pending file")
		} else if !os.IsNotExist(err) {
			t.Fatalf("openReadFile(delete-pending) = %v, want os.IsNotExist", err)
		}

		if _, err := statFile(path); err == nil {
			t.Fatal("statFile unexpectedly succeeded on delete-pending file")
		} else if !os.IsNotExist(err) {
			t.Fatalf("statFile(delete-pending) = %v, want os.IsNotExist", err)
		}

		if err := removeFile(path); err == nil {
			t.Fatal("removeFile unexpectedly returned nil on already delete-pending file")
		} else if !os.IsNotExist(err) {
			t.Fatalf("removeFile(delete-pending) = %v, want os.IsNotExist", err)
		}
	})

	t.Run("real_acl_denial_stays_permission_error", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "acl-denied.json")
		if err := os.WriteFile(path, []byte(`{"version":1}`), 0o600); err != nil {
			t.Fatal(err)
		}

		user, err := windows.GetCurrentProcessToken().GetTokenUser()
		if err != nil {
			t.Fatalf("GetTokenUser: %v", err)
		}
		sid := user.User.Sid.String()
		assertDenyMask := func(path string, wantMask windows.ACCESS_MASK) {
			t.Helper()
			sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
			if err != nil {
				t.Fatalf("GetNamedSecurityInfo(%q): %v", path, err)
			}
			dacl, _, err := sd.DACL()
			if err != nil || dacl == nil || dacl.AceCount == 0 {
				t.Fatalf("missing fixture DACL on %q: %v", path, err)
			}
			// Simple allow and deny ACEs share the header/mask/SID layout.
			var ace *windows.ACCESS_ALLOWED_ACE
			if err := windows.GetAce(dacl, 0, &ace); err != nil {
				t.Fatal(err)
			}
			owner := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
			if ace.Header.AceType != windows.ACCESS_DENIED_ACE_TYPE || ace.Mask != wantMask || !owner.Equals(user.User.Sid) {
				t.Fatalf("fixture deny ACE on %q = %s, want mask 0x%x for %s", path, sd.String(), wantMask, sid)
			}
			t.Logf("installed deny ACE on %q: mask=0x%x SID=%s", path, ace.Mask, owner)
		}
		// Windows permits deletion through DELETE_CHILD on the parent even
		// when the file denies DELETE. Deny that alternate grant as well so
		// this fixture exercises a genuine deletion permission error. The
		// numeric mask 0x40 is FILE_DELETE_CHILD; SDDL DC means DS_CREATE_CHILD
		// (0x2), not the filesystem right. Keep READ_CONTROL and WRITE_DAC
		// available for inspecting and restoring both DACLs.
		t.Cleanup(func() {
			setFileDACLFromSDDL(t, dir, "D:P(A;;FA;;;"+sid+")")
			setFileDACLFromSDDL(t, path, "D:P(A;;FA;;;"+sid+")")
		})
		setFileDACLFromSDDL(t, dir, "D:P(D;;0x40;;;"+sid+")(A;;FA;;;"+sid+")")
		setFileDACLFromSDDL(t, path, "D:P(D;;0x10001;;;"+sid+")(A;;FA;;;"+sid+")")
		assertDenyMask(dir, 0x40) // FILE_DELETE_CHILD
		assertDenyMask(path, windows.DELETE|windows.FILE_READ_DATA)

		// Prove the parent remains traversable and the exact NT DELETE open
		// used by removeFile reaches STATUS_ACCESS_DENIED, not DELETE_PENDING.
		parent, base, _, err := openParentDirHandle(path)
		if err != nil {
			t.Fatalf("openParentDirHandle(ACL fixture): %v", err)
		}
		defer windows.CloseHandle(parent)
		h, err := ntOpenFileRelative(parent, base, windows.DELETE, windows.FILE_OPEN_REPARSE_POINT|windows.FILE_NON_DIRECTORY_FILE)
		if err == nil {
			_ = windows.CloseHandle(h)
			t.Fatal("NT DELETE open unexpectedly succeeded on ACL-denied file")
		}
		if !errors.Is(err, windows.STATUS_ACCESS_DENIED) {
			t.Fatalf("NT DELETE open = %v, want STATUS_ACCESS_DENIED", err)
		}

		if f, err := openReadFile(path); err == nil {
			_ = f.Close()
			t.Fatal("openReadFile unexpectedly succeeded on ACL-denied file")
		} else if os.IsNotExist(err) || !os.IsPermission(err) || !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Fatalf("openReadFile(ACL-denied) = %v, want ERROR_ACCESS_DENIED with os.IsPermission and !os.IsNotExist", err)
		}

		if err := removeFile(path); err == nil {
			t.Fatal("removeFile unexpectedly succeeded on ACL-denied file")
		} else if os.IsNotExist(err) || !os.IsPermission(err) || !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Fatalf("removeFile(ACL-denied) = %v, want ERROR_ACCESS_DENIED with os.IsPermission and !os.IsNotExist", err)
		}
	})
}

func TestWindowsPOSIXRemoveUnlinksWithOpenReaderAndFallback(t *testing.T) {
	t.Run("posix_unlink_while_reader_handle_held", func(t *testing.T) {
		dir := t.TempDir()
		name := "v1_boot_00000000000000000001_00000000-0000-0000-0000-000000000002_00000000000000000001_waiting"
		path := filepath.Join(dir, name)
		payload := []byte(`{"version":1,"posix":"ok"}`)

		pub, err := createPublication(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pub.Write(payload); err != nil {
			_ = pub.Close()
			t.Fatal(err)
		}

		reader, err := openReadFile(path)
		if err != nil {
			_ = pub.Close()
			t.Fatalf("openReadFile while pub open: %v", err)
		}
		defer reader.Close()
		if err := pub.Close(); err != nil {
			t.Fatal(err)
		}

		// POSIX remove must succeed while reader still holds the open handle.
		if err := removeFile(path); err != nil {
			t.Fatalf("removeFile while reader held: %v", err)
		}

		// The open reader handle must still read the full payload intact.
		got, err := io.ReadAll(reader)
		if err != nil {
			t.Fatalf("ReadAll on open reader after removeFile: %v", err)
		}
		if !bytes.Equal(got, payload) {
			t.Fatalf("reader got %q, want %q", got, payload)
		}

		// Even before closing reader, another openReadFile must report ENOENT
		// (never AccessDenied) and on NTFS with POSIX delete the directory entry
		// is immediately gone.
		if f, err := openReadFile(path); err == nil {
			_ = f.Close()
			t.Fatal("openReadFile succeeded after removeFile")
		} else if !os.IsNotExist(err) {
			t.Fatalf("openReadFile after removeFile = %v, want os.IsNotExist", err)
		}

		dirFile, err := os.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer dirFile.Close()
		names, err := directoryNames(dirFile)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range names {
			if n == name {
				t.Fatalf("POSIX removeFile left %q visible in directory while reader handle held", name)
			}
		}
	})

	t.Run("disposition_ex_and_classic_fallback", func(t *testing.T) {
		const (
			fakeFile = windows.Handle(0x3333)
			target   = `C:\locks\record`
		)
		var classes []uint32
		var exFlags uint32
		err := deleteHandleWith(fakeFile, target, func(h windows.Handle, _ *windows.IO_STATUS_BLOCK, buf *byte, length uint32, class uint32) error {
			classes = append(classes, class)
			if h != fakeFile {
				t.Fatalf("handle = %v, want %v", h, fakeFile)
			}
			if class == windows.FileDispositionInformationEx {
				if length != uint32(unsafe.Sizeof(ntFileDispositionInfoEx{})) {
					t.Fatalf("ex length = %d", length)
				}
				exFlags = (*ntFileDispositionInfoEx)(unsafe.Pointer(buf)).Flags
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		wantFlags := uint32(windows.FILE_DISPOSITION_DELETE | windows.FILE_DISPOSITION_POSIX_SEMANTICS)
		if len(classes) != 1 || classes[0] != windows.FileDispositionInformationEx || exFlags != wantFlags {
			t.Fatalf("classes=%v flags=0x%x, want [%d] 0x%x", classes, exFlags, windows.FileDispositionInformationEx, wantFlags)
		}

		for _, fallbackErr := range []error{
			windows.STATUS_INVALID_INFO_CLASS,
			windows.STATUS_NOT_SUPPORTED,
			windows.STATUS_INVALID_PARAMETER,
			errors.ErrUnsupported,
		} {
			t.Run("fallback_"+fallbackErr.Error(), func(t *testing.T) {
				var seen []uint32
				var classicVal uint8
				err := deleteHandleWith(fakeFile, target, func(_ windows.Handle, _ *windows.IO_STATUS_BLOCK, buf *byte, _ uint32, class uint32) error {
					seen = append(seen, class)
					if class == windows.FileDispositionInformationEx {
						return fallbackErr
					}
					classicVal = (*ntFileDispositionInfo)(unsafe.Pointer(buf)).DeleteFile
					return nil
				})
				if err != nil {
					t.Fatalf("expected fallback success, got %v", err)
				}
				if len(seen) != 2 || seen[0] != windows.FileDispositionInformationEx || seen[1] != windows.FileDispositionInformation || classicVal != 1 {
					t.Fatalf("seen=%v classicVal=%d", seen, classicVal)
				}
			})
		}

		t.Run("access_denied_does_not_fallback", func(t *testing.T) {
			var seen []uint32
			err := deleteHandleWith(fakeFile, target, func(_ windows.Handle, _ *windows.IO_STATUS_BLOCK, _ *byte, _ uint32, class uint32) error {
				seen = append(seen, class)
				return windows.STATUS_ACCESS_DENIED
			})
			if len(seen) != 1 || os.IsNotExist(err) || !os.IsPermission(err) || !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
				t.Fatalf("seen=%v err=%v, want single attempt with ERROR_ACCESS_DENIED", seen, err)
			}
		})
	})
}

// Two reapers can open the same done generation before either unlinks it.
func TestWindowsConcurrentDoneUnlink(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v1_boot_00000000000000000001_00000000-0000-0000-0000-000000000001_00000000000000000003_done")
	if err := os.WriteFile(path, []byte("done"), 0600); err != nil {
		t.Fatal(err)
	}
	parent, base, _, err := openParentDirHandle(path)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(parent)
	var handles []windows.Handle
	defer func() {
		for _, h := range handles {
			if h != 0 {
				_ = windows.CloseHandle(h)
			}
		}
	}()
	for range 2 {
		h, err := ntOpenFileRelative(parent, base, windows.DELETE, windows.FILE_OPEN_REPARSE_POINT|windows.FILE_NON_DIRECTORY_FILE)
		if err != nil {
			t.Fatal(err)
		}
		handles = append(handles, h)
	}
	first := deleteHandleWith(handles[0], path, windows.NtSetInformationFile)
	if first != nil {
		t.Fatal(first)
	}
	// Match removeFile: close the first delete handle before the second unlink.
	if err := windows.CloseHandle(handles[0]); err != nil {
		t.Fatal(err)
	}
	handles[0] = 0
	second := deleteHandleWith(handles[1], path, windows.NtSetInformationFile)
	t.Logf("first unlink=%v; second unlink=%v", first, second)
	if second != nil && !os.IsNotExist(second) {
		t.Fatal(second)
	}
}
