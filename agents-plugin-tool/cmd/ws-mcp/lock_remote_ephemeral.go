package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

// Check the complete ancestry before removal. RemoveAll unlinks symlinks
// inside the owned directory; it never walks their targets.
func removeRemoteEphemeral(s wslockremote.Control, work string) error {
	parent := filepath.Join(s.RemoteRoot, "Projects", s.Project, ".ws-ephemeral")
	if filepath.Dir(work) != parent || !strings.HasPrefix(filepath.Base(work), s.WorktreeKey+"__"+s.Lane+"__") {
		return fmt.Errorf("refusing unowned ephemeral path %q", work)
	}
	rel, err := filepath.Rel(s.RemoteRoot, parent)
	if err != nil {
		return err
	}
	cur := s.RemoteRoot
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("unsafe cleanup ancestor %q", cur)
		}
	}
	if err := os.RemoveAll(work); err != nil {
		return err
	}
	// Remove only an empty parent; another invocation's workspace survives.
	if err := os.Remove(parent); err != nil {
		entries, readErr := os.ReadDir(parent)
		if os.IsNotExist(readErr) || (readErr == nil && len(entries) > 0) {
			return nil
		}
		return err
	}
	return nil
}
