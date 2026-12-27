//go:build windows

package wsagent

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"unsafe"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsprivfile"
	"golang.org/x/sys/windows"
)

func isMCPConfigLink(info os.FileInfo) bool {
	return info.Mode()&os.ModeSymlink != 0 || wscred.CredentialNameIsLink(info)
}

func createPrivateMCPConfigDir(dir string) error {
	name, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	_, sd, err := wsprivfile.BuildOwnerOnlyDACL("OICI")
	if err != nil {
		return err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	err = windows.CreateDirectory(name, &sa)
	runtime.KeepAlive(sd)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return fs.ErrExist
	}
	return err
}

func verifyPrivateMCPConfigDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("inspect private mcp-config directory: %w", err)
	}
	if isMCPConfigLink(info) {
		return errors.New("refuse symlink or reparse-point private mcp-config directory")
	}
	if !info.IsDir() {
		return errors.New("private mcp-config path is not a directory")
	}
	return verifyWindowsOwnerOnlyDACL(dir, "private mcp-config directory")
}

func verifyPrivateMCPConfigFileBeforeWrite(_ *os.File, path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("inspect private mcp-config file: %w", err)
	}
	if isMCPConfigLink(info) || !info.Mode().IsRegular() {
		return errors.New("private mcp-config path is not a regular file")
	}
	return verifyWindowsOwnerOnlyDACL(path, "private mcp-config file")
}

// verifyWindowsOwnerOnlyDACL verifies in-process (zero subprocess spawns) that
// path carries a protected DACL whose ACEs grant access solely to the current
// process token user SID.
func verifyWindowsOwnerOnlyDACL(path, label string) error {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("read DACL for %s: %w", label, err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("read current user SID for %s: %w", label, err)
	}
	control, _, err := sd.Control()
	if err != nil {
		return fmt.Errorf("read security descriptor control for %s: %w", label, err)
	}
	if control&windows.SE_DACL_PROTECTED == 0 {
		return fmt.Errorf("%s DACL is not protected against inheritance", label)
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil || dacl.AceCount == 0 {
		return fmt.Errorf("%s has no explicit owner-only DACL", label)
	}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return fmt.Errorf("inspect DACL entry for %s: %w", label, err)
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return fmt.Errorf("%s DACL contains unexpected ACE type %d", label, ace.Header.AceType)
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if !sid.Equals(user.User.Sid) {
			return fmt.Errorf("%s DACL grants access to a foreign SID", label)
		}
	}
	return nil
}
