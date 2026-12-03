//go:build windows

package wsremote

import (
	"errors"
	"os"

	"github.com/kang-sw/devenv/internal/wscred"
)

func restrictBridgeFiles(path string) error {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		err := wscred.RestrictPrivateFile(path + suffix)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
