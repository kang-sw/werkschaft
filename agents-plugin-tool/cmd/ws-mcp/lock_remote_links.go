package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

func setupRemoteLinks(work string, links map[string]string) error {
	if len(links) == 0 {
		return nil
	}
	normalized, err := wslockremote.ValidateRemoteLinks(links)
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(normalized))
	for rel := range normalized {
		keys = append(keys, rel)
	}
	sort.Strings(keys)
	for _, rel := range keys {
		target := normalized[rel]
		info, err := os.Stat(target)
		if err != nil {
			return fmt.Errorf("remote_links target %q: %w", target, err)
		}
		if !info.IsDir() {
			return fmt.Errorf("remote_links target %q is not a directory", target)
		}
		cur := work
		parts := strings.Split(rel, "/")
		for _, part := range parts[:len(parts)-1] {
			cur = filepath.Join(cur, part)
			if err := os.Mkdir(cur, 0755); err != nil && !os.IsExist(err) {
				return err
			}
			info, err := os.Lstat(cur)
			if err != nil {
				return err
			}
			if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || wslockremote.IsReparsePoint(cur, info) {
				return fmt.Errorf("remote_links unsafe parent %q", cur)
			}
		}
		linkPath, cleanTarget := filepath.Join(work, filepath.FromSlash(rel)), filepath.Clean(target)
		info, err = os.Lstat(linkPath)
		if os.IsNotExist(err) {
			if err := createRemoteLink(linkPath, cleanTarget); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		existing, isLink, err := readRemoteLink(linkPath, info)
		if err != nil {
			return err
		}
		if !isLink {
			return fmt.Errorf("remote_links collision at %q: existing path is not a link", linkPath)
		}
		if sameRemoteLinkTarget(existing, cleanTarget) {
			continue
		}
		// Remove only the link itself; its external target is never owned here.
		if err := os.Remove(linkPath); err != nil {
			return err
		}
		if err := createRemoteLink(linkPath, cleanTarget); err != nil {
			return err
		}
	}
	return nil
}
