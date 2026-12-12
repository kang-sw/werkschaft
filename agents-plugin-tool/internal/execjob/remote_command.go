package execjob

import (
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

// Count a conservative upper bound on Go's Windows argv quoting in UTF-16,
// including executable, separators and terminator, below CreateProcess's 32767.
func remoteControllerOversized(argv []string, windows bool) bool {
	if !windows {
		return false
	}
	n := 1
	for _, arg := range argv {
		n += 3
		for _, r := range arg {
			n += 2
			if r > 0xffff {
				n += 2
			}
		}
	}
	return n > 24<<10
}

// A type-5 blob owned by the job's existing scripts lifecycle. The normal
// path performs zero file operations. This does not consume payload stdin.
func spillRemoteCommand(argv []string, windows bool, path string) ([]string, error) {
	if !remoteControllerOversized(argv, windows) {
		return argv, nil
	}
	split := slices.Index(argv, "--")
	if split < 0 || split+2 != len(argv) || !slices.Contains(argv[:split], "--shell") {
		return nil, errors.New("remote controller command line is too large for Windows; stage the script into a synced file and invoke that file instead")
	}
	out := append([]string(nil), argv[:split]...)
	out = append(out, "--cmd-file", path, "--")
	if remoteControllerOversized(out, true) {
		return nil, errors.New("remote controller options are too large for Windows; reduce environment or sync options")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(argv[split+1]), 0600); err != nil {
		_ = os.Remove(path)
		return nil, err
	}
	return out, nil
}

func preflightRemotePayload(req HostedLaunch) error {
	s := wslockremote.Control{Type: wslockremote.ControlStart}
	shell := false
	if req.Probe != nil {
		p := req.Probe
		shell = p.Shell
		s.Env, s.Cwd, s.Project, s.Lane = p.Env, p.RemoteCwd, p.Project, p.Lane
	} else if req.Lock != nil {
		p := req.Lock
		shell = p.Shell
		s.Env, s.Cwd, s.Project, s.Lane = p.Env, p.RemoteCwd, p.Project, p.Lane
		s.Sync, s.Fetch, s.Excludes = p.Sync, p.Fetch, p.SyncExcludes
	}
	if shell && len(req.Argv) == 1 {
		s.Shell = req.Argv[0]
	} else {
		s.Argv = req.Argv
	}
	// This lower-bound frame rejects oversized caller data before controller
	// spawn. The controller checks the complete frame after profile expansion.
	return wslockremote.ValidateStartFrame(s)
}
