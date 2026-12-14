package wssplash

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/kang-sw/devenv/internal/wsexecidentity"
)

const envStartServe = "WS_MCP_DAEMON_START_SERVE"

// LaunchOptions configures spawning the internal standalone splash subprocess.
type LaunchOptions struct {
	Executable string
	Guard      GuardInput
	Env        []string
}

type startedProcess struct {
	stdin io.WriteCloser
	wait  func() error
	kill  func() error
}

type processStarter func(exe string, args []string, env []string) (startedProcess, error)

// Launch evaluates suppression guards and, when allowed, starts the standalone
// splash helper subprocess asynchronously off the caller's goroutine so slow
// OS process creation or security scanners never stall daemon startup. Any
// suppression returns nil immediately; asynchronous start failures fail open.
func Launch(opts LaunchOptions) *Sink {
	return launchWithStarter(opts, defaultProcessStarter, nil)
}

func launchWithStarter(opts LaunchOptions, starter processStarter, onClose func()) *Sink {
	if res := ShouldShow(opts.Guard); !res.Allow {
		return nil
	}
	if starter == nil {
		starter = defaultProcessStarter
	}

	exe := strings.TrimSpace(opts.Executable)
	baseEnv := opts.Env
	if baseEnv == nil {
		baseEnv = os.Environ()
	}
	env := scrubbedSplashEnv(baseEnv)

	return newAsyncSink(func() (startedProcess, error) {
		target := exe
		if target == "" {
			resolved, err := os.Executable()
			if err != nil || strings.TrimSpace(resolved) == "" {
				return startedProcess{}, errors.New("wssplash: empty executable")
			}
			target = resolved
		}
		return starter(target, []string{SubcommandName}, env)
	}, onClose)
}

func defaultProcessStarter(exe string, args []string, env []string) (startedProcess, error) {
	cmd := exec.Command(exe, args...)
	cmd.Env = env
	cmd.Stdout = nil
	cmd.Stderr = nil
	applySplashProcAttr(cmd)

	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		return startedProcess{}, err
	}
	if err := cmd.Start(); err != nil {
		_ = stdinPipe.Close()
		return startedProcess{}, err
	}
	return startedProcess{
		stdin: stdinPipe,
		wait:  cmd.Wait,
		kill: func() error {
			if cmd.Process != nil {
				return cmd.Process.Kill()
			}
			return nil
		},
	}, nil
}

// scrubbedSplashEnv returns a copy of baseEnv with daemon-handshake environment
// variables removed case-insensitively so the splash subprocess never inherits
// executable-identity or serve-mode markers.
func scrubbedSplashEnv(baseEnv []string) []string {
	out := make([]string, 0, len(baseEnv))
	for _, entry := range baseEnv {
		k, _, _ := strings.Cut(entry, "=")
		if strings.EqualFold(k, wsexecidentity.ExpectedEnvironment) ||
			strings.EqualFold(k, envStartServe) ||
			strings.EqualFold(k, EnvStartProgress) {
			continue
		}
		out = append(out, entry)
	}
	return out
}
