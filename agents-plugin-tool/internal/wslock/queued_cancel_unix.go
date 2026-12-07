//go:build darwin || linux

package wslock

import "os"

func renameQueueFile(from, to string) error {
	return os.Rename(from, to)
}

func withQueueGateOS(_ string, fn func() error) error {
	return fn()
}
