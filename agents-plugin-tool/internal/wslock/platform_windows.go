//go:build windows

package wslock

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

func anchoredHome() (string, error) {
	home, err := windows.KnownFolderPath(windows.FOLDERID_Profile, windows.KF_FLAG_DEFAULT)
	if err != nil {
		return "", fmt.Errorf("wslock: resolve Profile known folder: %w", err)
	}
	if home == "" {
		return "", errors.New("wslock: empty Profile known folder")
	}
	return home, nil
}

func classifyAccessDenied(err error) error {
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, ErrAccessDenied) {
		return errors.Join(ErrAccessDenied, err)
	}
	return err
}
