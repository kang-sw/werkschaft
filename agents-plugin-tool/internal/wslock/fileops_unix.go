//go:build darwin || linux

package wslock

import "os"

func removeFile(path string) error {
	return os.Remove(path)
}

func statFile(path string) (os.FileInfo, error) {
	return os.Stat(path)
}
