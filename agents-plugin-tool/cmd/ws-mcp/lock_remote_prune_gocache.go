package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wsgocache"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

func remoteGoCacheTarget(maxBytes int64) int64 { return wsgocache.Target(maxBytes) }

// remotePruneGoCache trims the managed <RemoteRoot>/.ws-go-build cache through
// the shared wsgocache core. The remote layout stays confined here: the remote
// root ancestry check, the /storage protection, and per-parent confinement to
// the managed cache directory below the remote root.
func remotePruneGoCache(o remotePruneOptions, now time.Time) error {
	if o.GocacheMaxBytes < 0 {
		return nil
	}
	if o.GocacheMaxBytes == 0 {
		o.GocacheMaxBytes = wslockremote.DefaultPruneGocacheMaxBytes
	}
	if o.GocacheProtectHours == 0 {
		o.GocacheProtectHours = wslockremote.DefaultPruneGocacheProtectHours
	}
	if o.GocacheProtectHours < 0 || o.GocacheProtectHours > 87600 {
		return fmt.Errorf("invalid prune limits")
	}
	if err := remotePruneSafeRoot(o.Root); err != nil {
		return err
	}
	root := filepath.Clean(o.Root)
	cacheRoot := remoteGoCacheDir(root)
	if remotePruneProtected(cacheRoot) {
		return fmt.Errorf("protected go cache path: %q", cacheRoot)
	}
	remove := o.RemoveFile
	if remove == nil {
		remove = os.Remove
	}
	_, err := wsgocache.Trim(cacheRoot, wsgocache.Options{
		MaxBytes: o.GocacheMaxBytes,
		Protect:  time.Duration(o.GocacheProtectHours) * time.Hour,
		Now:      now,
		RemoveFile: func(path string) error {
			info, statErr := os.Lstat(path)
			err := remove(path)
			if err == nil && statErr == nil && info.Mode().IsRegular() {
				if _, checkErr := os.Lstat(path); os.IsNotExist(checkErr) {
					o.Accounting.removed(info.Size())
				}
			}
			return err
		},
		ConfineDir: func(cacheRoot, resolvedRoot, dir string) (wsgocache.FileID, error) {
			return remotePruneGoCacheDirConfined(root, cacheRoot, resolvedRoot, dir)
		},
	})
	return err
}
