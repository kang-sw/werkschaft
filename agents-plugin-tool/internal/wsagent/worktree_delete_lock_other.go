//go:build !windows

package wsagent

import "github.com/gofrs/flock"

func lockWorktreeDeletion(path string) (func(), bool, error) {
	lock := flock.New(path)
	ok, err := lock.TryLock()
	return func() { _ = lock.Unlock() }, ok, err
}
