//go:build windows

package wsproctree

import (
	"errors"
	"os/user"
	"path/filepath"
	"strings"
)

// osRealUserHomeDir resolves the current OS user's real profile home
// directory via Win32 user lookup (os/user.Current) rather than
// %USERPROFILE%, so overridden environment variables cannot widen
// cutover scope to default-root Unknown handling.
func osRealUserHomeDir() (string, error) {
	u, err := user.Current()
	if err != nil {
		return "", err
	}
	home := strings.TrimSpace(u.HomeDir)
	if home == "" || !filepath.IsAbs(home) {
		return "", errors.New("wsproctree: OS user home directory is empty or relative")
	}
	return home, nil
}
