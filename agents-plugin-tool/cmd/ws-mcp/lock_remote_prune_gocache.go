package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

func remoteGoCacheTarget(maxBytes int64) int64 {
	return (maxBytes/5)*4 + ((maxBytes%5)*4)/5
}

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
	if o.RemoveFile == nil {
		o.RemoveFile = os.Remove
	}
	if err := remotePruneSafeRoot(o.Root); err != nil {
		return err
	}
	root := filepath.Clean(o.Root)
	cacheRoot := remoteGoCacheDir(root)
	if remotePruneProtected(cacheRoot) {
		return fmt.Errorf("protected go cache path: %q", cacheRoot)
	}
	cacheRootInfo, cacheRootID, err := remotePruneLstatIdentity(cacheRoot)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if cacheRootInfo.Mode().Type() != fs.ModeDir {
		return fmt.Errorf("unsafe go cache directory: %q", cacheRoot)
	}
	resolvedRoot, err := filepath.EvalSymlinks(cacheRoot)
	if err != nil {
		return err
	}
	cutoff := now.Add(-time.Duration(o.GocacheProtectHours) * time.Hour)
	var errs []error
	omittedErrs := 0
	appendErr := func(err error) {
		for _, existing := range errs {
			if existing.Error() == err.Error() {
				return
			}
		}
		if len(errs) < 16 {
			errs = append(errs, err)
		} else {
			omittedErrs++
		}
	}
	joined := func() error {
		if omittedErrs > 0 {
			return errors.Join(append(errs, fmt.Errorf("%d additional go cache errors omitted", omittedErrs))...)
		}
		return errors.Join(errs...)
	}
	type entry struct {
		path  string
		mtime time.Time
		size  int64
	}
	var eligible []entry
	var total int64
	err = filepath.WalkDir(cacheRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if !os.IsNotExist(err) {
				appendErr(err)
			}
			return nil
		}
		if path == cacheRoot {
			return nil
		}
		if d.IsDir() {
			if d.Type() != fs.ModeDir {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			if !os.IsNotExist(err) {
				appendErr(err)
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		total += info.Size()
		if filepath.Dir(path) == cacheRoot && (d.Name() == "README" || d.Name() == "trim.txt") {
			return nil
		}
		if info.ModTime().Before(cutoff) {
			eligible = append(eligible, entry{path, info.ModTime(), info.Size()})
		}
		return nil
	})
	if err != nil {
		appendErr(err)
	}
	if total <= o.GocacheMaxBytes {
		return joined()
	}
	target := remoteGoCacheTarget(o.GocacheMaxBytes)
	sort.Slice(eligible, func(i, j int) bool {
		if eligible[i].mtime.Equal(eligible[j].mtime) {
			return eligible[i].path < eligible[j].path
		}
		return eligible[i].mtime.Before(eligible[j].mtime)
	})
	verifiedParents := map[string]remotePruneFileID{cacheRoot: cacheRootID}
	unsafeParents := map[string]bool{}
	for _, entry := range eligible {
		if total <= target {
			break
		}
		parent := filepath.Dir(entry.path)
		if unsafeParents[parent] {
			continue
		}
		parentID, ok := verifiedParents[parent]
		if !ok {
			parentID, err = remotePruneGoCacheDirConfined(root, cacheRoot, resolvedRoot, parent)
			if os.IsNotExist(err) {
				total -= entry.size
				continue
			}
			if err != nil {
				unsafeParents[parent] = true
				appendErr(err)
				continue
			}
			verifiedParents[parent] = parentID
		}
		curRoot, err := os.Lstat(cacheRoot)
		if os.IsNotExist(err) {
			return joined()
		}
		if err != nil {
			appendErr(err)
			break
		}
		if curRoot.Mode().Type() != fs.ModeDir || !remotePruneSameIdentity(cacheRoot, curRoot, cacheRootID) {
			appendErr(fmt.Errorf("unsafe go cache directory: %q", cacheRoot))
			break
		}
		if parent != cacheRoot {
			curParent, err := os.Lstat(parent)
			if os.IsNotExist(err) {
				total -= entry.size
				continue
			}
			if err != nil {
				unsafeParents[parent] = true
				appendErr(err)
				continue
			}
			if curParent.Mode().Type() != fs.ModeDir || !remotePruneSameIdentity(parent, curParent, parentID) {
				unsafeParents[parent] = true
				appendErr(fmt.Errorf("unsafe go cache directory: %q", parent))
				continue
			}
		}
		curInfo, err := os.Lstat(entry.path)
		if os.IsNotExist(err) {
			total -= entry.size
			continue
		}
		if err != nil {
			appendErr(err)
			continue
		}
		if !curInfo.Mode().IsRegular() {
			appendErr(fmt.Errorf("unsafe go cache entry: %q", entry.path))
			continue
		}
		if !curInfo.ModTime().Before(cutoff) {
			continue
		}
		if err := o.RemoveFile(entry.path); err == nil || os.IsNotExist(err) {
			total -= entry.size
		} else {
			appendErr(err)
		}
	}
	return joined()
}
