package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

// A typed error preserves the refusal envelope through BeforeRun and cleanup.
// In particular, a query failure must not be encoded as zero available bytes.
type remoteDiskGuardError struct {
	control wslockremote.Control
}

func (e remoteDiskGuardError) Error() string { return e.control.Text }

func (d remoteGuardDeps) availableBytes() func(string) (int64, error) {
	if d.AvailableBytes != nil {
		return d.AvailableBytes
	}
	return remoteAvailableBytes
}

// Checks use only native free-space queries. Probe stays available for diagnosis
// even when the configured hard floors cannot be met or queried.
func checkRemoteDiskGuard(start wslockremote.Control, stage string, free func(string) (int64, error)) error {
	if start.Mode == wslockremote.ModeProbe || start.DiskGuard == nil {
		return nil
	}
	policy := start.DiskGuard
	if policy.MinFreeBytes != nil {
		if err := checkRemoteDiskTarget(start.RemoteRoot, *policy.MinFreeBytes, stage, stage == "entry", free); err != nil {
			return err
		}
	}
	for _, mount := range policy.BackingMounts {
		// A missing configured mount must never resolve to its parent's filesystem.
		if err := checkRemoteDiskTarget(mount.Path, mount.MinFreeBytes, stage, false, free); err != nil {
			return err
		}
	}
	return nil
}

func checkRemoteDiskTarget(target string, floor int64, stage string, ancestors bool, free func(string) (int64, error)) error {
	query := filepath.Clean(target)
	for {
		available, err := free(query)
		if ancestors && os.IsNotExist(err) {
			parent := filepath.Dir(query)
			if parent != query {
				query = parent
				continue
			}
		}
		if err == nil && available >= floor {
			return nil
		}
		control := wslockremote.Control{
			Type: wslockremote.ControlError, Code: "disk_guard",
			Path: target, DiskStage: stage, MinFreeBytes: floor,
		}
		if err != nil {
			control.Error = err.Error()
			control.Text = fmt.Sprintf("disk guard refused at %s: cannot query %q; available bytes unknown, required min_free_bytes %d: %v", stage, target, floor, err)
		} else {
			control.FreeBytes = &available
			control.Text = fmt.Sprintf("disk guard refused at %s: %q has %d available bytes, below min_free_bytes %d", stage, target, available, floor)
		}
		return remoteDiskGuardError{control: control}
	}
}
