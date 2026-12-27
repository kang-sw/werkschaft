//go:build unix

package wsproctree

import (
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
)

// osRealUserHomeDir resolves the current OS user's real home directory
// from the system user database rather than $HOME. Using user.LookupId
// on os.Getuid() avoids Go's CGO_ENABLED=0 user.Current() fallback to
// $USER/$HOME when the UID is absent from /etc/passwd: any lookup error
// fails safe so the caller treats the target cache as non-default.
func osRealUserHomeDir() (string, error) {
	u, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil {
		return "", err
	}
	home := strings.TrimSpace(u.HomeDir)
	if home == "" || !filepath.IsAbs(home) {
		return "", errors.New("wsproctree: OS user home directory is empty or relative")
	}
	return home, nil
}
