package mcp

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// writeScratchSpill atomically publishes a blob (storage type 5) beneath the
// immutable daemon-owned scratch binding. subdir and name are single path
// components; callers own their naming and response formats.
func writeScratchSpill(scratch wsfs.ScratchBinding, subdir, name string, content []byte) (path string, err error) {
	session := scratch.SessionDir()
	if session == "" {
		return "", fmt.Errorf("spill requires a valid scratch binding")
	}
	if !validScratchSpillComponent(subdir) || !validScratchSpillComponent(name) {
		return "", fmt.Errorf("invalid scratch spill subdir or name")
	}
	dir := filepath.Join(session, subdir)
	// Check each existing component below the canonical cache root, without
	// resolving links/reparse points, both before and after creating directories.
	if err := wsfs.CheckScratchBoundary(scratch.CacheRoot, dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := wsfs.CheckScratchBoundary(scratch.CacheRoot, dir); err != nil {
		return "", err
	}
	// CreateTemp uses an exclusive, unique 0600 file in the final directory.
	tmp, err := os.CreateTemp(dir, ".scratch-spill-*.tmp")
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	_, werr := tmp.Write(content)
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return "", werr
	}
	path = filepath.Join(dir, name)
	if _, statErr := os.Lstat(path); statErr == nil {
		return "", fmt.Errorf("spill target exists: %s", name)
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return "", statErr
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return "", err
	}
	wsstate.AddScratchOccupancy(scratch.RootReplyID, int64(len(content)))
	return path, nil
}

// Reject separators and volume syntax on every host so names cannot acquire
// traversal or alternate-stream semantics when the same caller runs on Windows.
func validScratchSpillComponent(value string) bool {
	return value != "." && value != ".." && filepath.IsLocal(value) &&
		!strings.ContainsAny(value, "/\\:\x00")
}
