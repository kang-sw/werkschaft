//go:build !windows

package wsagent

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func isMCPConfigLink(info os.FileInfo) bool {
	return info.Mode()&os.ModeSymlink != 0
}

func createPrivateMCPConfigDir(dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700)
}

func verifyPrivateMCPConfigDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("inspect private mcp-config directory: %w", err)
	}
	if isMCPConfigLink(info) {
		return errors.New("refuse symlinked private mcp-config directory")
	}
	if !info.IsDir() {
		return errors.New("private mcp-config path is not a directory")
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("cannot verify ownership of private mcp-config directory")
	}
	if st.Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("private mcp-config directory is owned by uid %d, not current user %d", st.Uid, os.Geteuid())
	}
	perm := info.Mode().Perm()
	if perm&0o077 != 0 || perm&0o700 != 0o700 {
		return fmt.Errorf("private mcp-config directory permissions %04o are not owner-only 0700", perm)
	}
	return nil
}

func verifyPrivateMCPConfigFileBeforeWrite(f *os.File, _ string) error {
	if err := f.Chmod(0o600); err != nil {
		return fmt.Errorf("chmod private mcp-config file: %w", err)
	}
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("stat private mcp-config file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("private mcp-config path is not a regular file")
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("cannot verify ownership of private mcp-config file")
	}
	if st.Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("private mcp-config file is owned by uid %d, not current user %d", st.Uid, os.Geteuid())
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		return fmt.Errorf("private mcp-config file permissions %04o are not 0600", perm)
	}
	return nil
}
