package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

// The gate ends as soon as waiting is published, not when the job finishes.
// Exclusive prune admission only snapshots and renames; recursive I/O follows
// after its release, so a new worker cannot wait on recursive deletion.
func remoteWorkspaceAdmission(s wslockremote.Control) (*flock.Flock, error) {
	if err := os.MkdirAll(s.RemoteRoot, 0755); err != nil {
		return nil, err
	}
	if err := remotePruneSafeRoot(s.RemoteRoot); err != nil {
		return nil, err
	}
	gate := flock.New(filepath.Join(s.RemoteRoot, ".ws-prune-admission.lock"))
	if err := gate.RLock(); err != nil {
		return nil, err
	}
	return gate, nil
}

// This is a separate process because the SSH worker exits after its request.
// Nil stdio maps to the null device: prune can never retain the SSH pipes.
// Launch errors are notices and are deliberately independent of the job result.
func startRemotePrune(s wslockremote.Control, lockRoot string, diagnostic io.Writer) {
	if info, err := os.Lstat(filepath.Join(s.RemoteRoot, ".ws-prune-last")); err == nil && time.Since(info.ModTime()) < time.Hour {
		return
	}
	startRemotePruneWith(s, lockRoot, diagnostic, func(cmd *exec.Cmd) error {
		configureRemotePrune(cmd)
		if err := cmd.Start(); err != nil {
			return err
		}
		return cmd.Process.Release()
	})
}

func startRemotePruneWith(s wslockremote.Control, lockRoot string, diagnostic io.Writer, launch func(*exec.Cmd) error) {
	self, err := os.Executable()
	if err == nil {
		raw, e := json.Marshal(remotePrunePayload{
			Root: s.RemoteRoot, LockRoot: lockRoot, TTLHours: s.PruneTTLHours, MaxBytes: s.PruneMaxBytes,
			GocacheMaxBytes: s.PruneGocacheMaxBytes, GocacheProtectHours: s.PruneGocacheProtectHours,
			GuardProcesses: s.GuardProcesses, GuardProcessGlobs: s.GuardProcessGlobs, GuardOverrideFile: s.GuardOverrideFile,
			MinFreeBytes: s.PruneMinFreeBytes, CacheSubpaths: s.PruneCacheSubpaths, CacheMaxBytes: s.PruneCacheMaxBytes,
		})
		if e != nil {
			err = e
		} else {
			cmd := exec.Command(self, "lock-remote-prune", string(raw))
			cmd.Dir = s.RemoteRoot
			err = launch(cmd)
		}
	}
	if err != nil {
		fmt.Fprintf(diagnostic, "prune launch notice: %v\n", err)
	}
}

func lockRemotePruneMain(argv []string) int {
	return lockRemotePruneWith(argv, remotePrune)
}

func lockRemotePruneWith(argv []string, prune func(remotePruneOptions) error) int {
	if len(argv) != 1 {
		return 0
	}
	var values remotePrunePayload
	if json.Unmarshal([]byte(argv[0]), &values) != nil || !filepath.IsAbs(values.Root) || !filepath.IsAbs(values.LockRoot) {
		return 0
	}
	o := remotePruneOptions{Root: values.Root, LockRoot: values.LockRoot, TTLHours: values.TTLHours, MaxBytes: values.MaxBytes, GocacheMaxBytes: values.GocacheMaxBytes, GocacheProtectHours: values.GocacheProtectHours, GuardProcesses: values.GuardProcesses, GuardProcessGlobs: values.GuardProcessGlobs, GuardOverrideFile: values.GuardOverrideFile,
		MinFreeBytes: values.MinFreeBytes, CacheSubpaths: values.CacheSubpaths, CacheMaxBytes: values.CacheMaxBytes}
	// A single bounded-size diagnostic is replaced once per sweep, outside all
	// payload/sync roots; no growing log, and no inherited controller pipe.
	err := prune(o)
	if err != nil {
		text := fmt.Sprintf("%s prune notice: %v\n", time.Now().UTC().Format(time.RFC3339), err)
		if len(text) > 8000 {
			text = text[:8000]
		}
		if remotePruneSafeRoot(o.Root) == nil {
			if f, e := os.CreateTemp(o.Root, ".ws-prune-notice-*"); e == nil {
				path := f.Name()
				_, writeErr := f.WriteString(text)
				closeErr := f.Close()
				if writeErr == nil && closeErr == nil {
					_ = os.Rename(path, filepath.Join(o.Root, ".ws-prune-notice"))
				}
				_ = os.Remove(path)
			}
		}
	}
	return 0
}

type remotePrunePayload struct {
	GuardProcesses      []string `json:"GuardProcesses,omitempty"`
	GuardProcessGlobs   []string `json:"GuardProcessGlobs,omitempty"`
	GuardOverrideFile   string   `json:"GuardOverrideFile,omitempty"`
	Root, LockRoot      string
	TTLHours            int
	MaxBytes            int64
	GocacheMaxBytes     int64 `json:",omitempty"`
	GocacheProtectHours int   `json:",omitempty"`
	// Storage watermark and cache-subpath budget (omitted when disabled, so a
	// payload from an older worker binary decodes to the disabled defaults).
	MinFreeBytes  int64    `json:",omitempty"`
	CacheSubpaths []string `json:",omitempty"`
	CacheMaxBytes int64    `json:",omitempty"`
}

// UnmarshalJSON rejects null or mistyped GuardProcessGlobs values instead of
// decoding them into a zero value that would silently disable the opt-in guard.
func (p *remotePrunePayload) UnmarshalJSON(data []byte) error {
	type payloadAlias remotePrunePayload
	var values payloadAlias
	if err := json.Unmarshal(data, &values); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	raw, present := fields["GuardProcessGlobs"]
	if !present {
		for key, value := range fields {
			if strings.EqualFold(key, "GuardProcessGlobs") {
				raw, present = value, true
				break
			}
		}
	}
	*p = remotePrunePayload(values)
	if !present {
		p.GuardProcessGlobs = nil
		return nil
	}
	globs, err := decodePruneGuardProcessGlobs(raw)
	if err != nil {
		return err
	}
	p.GuardProcessGlobs = globs
	return nil
}

func decodePruneGuardProcessGlobs(raw json.RawMessage) ([]string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, fmt.Errorf("GuardProcessGlobs must not be null")
	}
	var items []json.RawMessage
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return nil, fmt.Errorf("GuardProcessGlobs must be an array of strings: %w", err)
	}
	globs := make([]string, 0, len(items))
	for _, item := range items {
		elem := bytes.TrimSpace(item)
		if bytes.Equal(elem, []byte("null")) {
			return nil, fmt.Errorf("GuardProcessGlobs entries must be strings, not null")
		}
		var glob string
		if err := json.Unmarshal(elem, &glob); err != nil {
			return nil, fmt.Errorf("GuardProcessGlobs entries must be strings: %w", err)
		}
		globs = append(globs, glob)
	}
	return globs, nil
}
