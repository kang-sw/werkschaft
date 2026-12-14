package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

type remotePruneCacheEntry struct {
	path  string
	index int
	bytes int64
	info  os.FileInfo
	id    remotePruneFileID
}

// Cache roots and their sizes are a sweep-local projection of type-5 build
// artifacts. Walk each component without following links, so remote_links and
// Windows junction targets are skipped rather than treated as candidate errors.
// All recursive sizing happens before taking the admission gate.
func remotePruneCacheEntries(o remotePruneOptions, workspace string, notices *remotePruneNotices) ([]remotePruneCacheEntry, error) {
	var entries []remotePruneCacheEntry
next:
	for i, sub := range o.CacheSubpaths {
		parts := append([]string{"."}, strings.Split(sub, "/")...)
		path := workspace
		var info os.FileInfo
		var id remotePruneFileID
		for j, part := range parts {
			path = filepath.Join(path, part)
			var err error
			if j == len(parts)-1 {
				info, id, err = remotePruneLstatIdentity(path)
			} else {
				info, err = os.Lstat(path)
			}
			if os.IsNotExist(err) {
				continue next
			}
			if err != nil {
				notices.add(fmt.Errorf("prune sizing notice: %s: %w", path, err))
				continue next
			}
			if info.Mode().Type() != os.ModeDir || wslockremote.IsReparsePoint(path, info) {
				continue next
			}
		}
		if err := remotePruneConfined(o.Root, path); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		bytes, err := remotePruneSize(path)
		notices.add(err)
		entries = append(entries, remotePruneCacheEntry{path: path, index: i, bytes: bytes, info: info, id: id})
	}
	return entries, nil
}
