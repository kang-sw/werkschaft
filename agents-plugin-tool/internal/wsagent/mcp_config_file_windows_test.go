//go:build windows

package wsagent

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// mcpConfigFileAllAccess is FILE_ALL_ACCESS (SDDL "FA").
const mcpConfigFileAllAccess = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1FF

func assertMCPConfigOwnerOnly(t *testing.T, path string, wantFlags uint8) {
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
	if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Header.AceFlags&wantFlags != wantFlags || ace.Mask != mcpConfigFileAllAccess {
		t.Fatalf("%s ACE type %d flags %#x mask %#x (%s)", path, ace.Header.AceType, ace.Header.AceFlags, ace.Mask, sd.String())
	}
	if !(*windows.SID)(unsafe.Pointer(&ace.SidStart)).Equals(user.User.Sid) {
		t.Fatalf("%s ACE is not the current user: %s", path, sd.String())
	}
}

func TestMCPConfigFileWindowsOwnerOnlyDACL(t *testing.T) {
	// With no PATH an icacls (or any looked-up) subprocess cannot start.
	t.Setenv("PATH", "")
	dir := mcpConfigTempDir(t.TempDir())
	h, err := writePrivateMCPConfigFile(dir, "inst01", mcpConfigTestPayload, &logBuffer{})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Cleanup("close")
	assertMCPConfigOwnerOnly(t, dir, windows.OBJECT_INHERIT_ACE|windows.CONTAINER_INHERIT_ACE)
	assertMCPConfigOwnerOnly(t, h.path, 0)
}

func TestMCPConfigFileWindowsFailClosedOnUnprotectedOrForeignDACL(t *testing.T) {
	t.Parallel()
	const stale = "mcp-cfg-oldinst-aaaa.json"
	refused := func(t *testing.T, base string) {
		t.Helper()
		dir := mcpConfigTempDir(base)
		h, err := writePrivateMCPConfigFile(dir, "inst01", mcpConfigTestPayload, &logBuffer{})
		if err == nil || h != nil {
			t.Fatalf("write was not refused: %v", err)
		}
		if strings.Contains(err.Error(), mcpConfigTestToken) {
			t.Fatal("the error carries the token")
		}
		if names := mcpConfigNames(t, dir); len(names) != 0 {
			t.Fatalf("a refused write left %v", names)
		}
		mustWriteTestFile(t, filepath.Join(dir, stale))
		log := &logBuffer{}
		sweepOrphanMCPConfigFiles(base, "curinst", log)
		if !mcpConfigExists(t, filepath.Join(dir, stale)) || !strings.Contains(log.String(), "refused") {
			t.Fatalf("sweep was not refused: %q", log.String())
		}
	}
	t.Run("unprotected", func(t *testing.T) {
		t.Parallel()
		base := t.TempDir()
		if err := os.Mkdir(mcpConfigTempDir(base), 0o700); err != nil {
			t.Fatal(err)
		}
		refused(t, base)
	})
	t.Run("everyone", func(t *testing.T) {
		t.Parallel()
		base := t.TempDir()
		sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;WD)")
		if err != nil {
			t.Fatal(err)
		}
		name, err := windows.UTF16PtrFromString(mcpConfigTempDir(base))
		if err != nil {
			t.Fatal(err)
		}
		sa := windows.SecurityAttributes{SecurityDescriptor: sd}
		sa.Length = uint32(unsafe.Sizeof(sa))
		err = windows.CreateDirectory(name, &sa)
		runtime.KeepAlive(sd)
		if err != nil {
			t.Fatal(err)
		}
		refused(t, base)
	})
	t.Run("symlink", func(t *testing.T) {
		t.Parallel()
		base, target := t.TempDir(), mcpConfigTempDir(t.TempDir())
		if _, err := ensurePrivateMCPConfigDir(target); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, mcpConfigTempDir(base)); err != nil {
			t.Skipf("symlink needs privilege: %v", err)
		}
		h, err := writePrivateMCPConfigFile(mcpConfigTempDir(base), "inst01", mcpConfigTestPayload, &logBuffer{})
		if err == nil || h != nil || strings.Contains(err.Error(), mcpConfigTestToken) {
			t.Fatalf("write through a link: %v", err)
		}
		if names := mcpConfigNames(t, target); len(names) != 0 {
			t.Fatalf("wrote through the link: %v", names)
		}
	})
}
