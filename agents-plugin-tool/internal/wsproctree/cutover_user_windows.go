//go:build windows

package wsproctree

import (
	"errors"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// osRealUserHomeDir resolves the current OS user's real profile home
// directory directly from the process token via GetUserProfileDirectoryW
// rather than %USERPROFILE% or os/user.Current(). Reading the token
// profile avoids %USERPROFILE% spoofing (matching os/user.Current()'s
// HomeDir source) while avoiding Go 1.23's os/user.Current() Active
// Directory full-name RPC lookup that can stall on domain-joined PCs.
func osRealUserHomeDir() (string, error) {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY, &token); err != nil {
		return "", err
	}
	defer token.Close()
	dir, err := token.GetUserProfileDirectory()
	if err != nil {
		return "", err
	}
	home := strings.TrimSpace(dir)
	if home == "" || !filepath.IsAbs(home) {
		return "", errors.New("wsproctree: OS user home directory is empty or relative")
	}
	return home, nil
}
