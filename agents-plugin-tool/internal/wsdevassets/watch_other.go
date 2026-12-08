//go:build !linux && !windows

package wsdevassets

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// Platforms without the native notification adapters check metadata in the
// background. Request handlers never stat or enumerate the source tree.
func platformWatchRoot(root *Root, changed func()) (func(), error) {
	fingerprint := func() string {
		var b strings.Builder
		for _, dir := range AssetDirs {
			wsstate.CountFileIO("walk_dir")
			err := filepath.WalkDir(filepath.Join(root.real, dir), func(path string, e fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				wsstate.CountFileIO("stat")
				info, err := e.Info()
				if err != nil {
					return err
				}
				fmt.Fprintf(&b, "%s:%d:%d:%d;", path, info.ModTime().UnixNano(), info.Size(), info.Mode())
				return nil
			})
			fmt.Fprint(&b, err)
		}
		return b.String()
	}
	previous := fingerprint()
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				if next := fingerprint(); next != previous {
					previous = next
					changed()
				}
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(stop); <-done }) }, nil
}
