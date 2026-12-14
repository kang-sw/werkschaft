package wssplash

import (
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

// Launch evaluates suppression guards and, when allowed, spawns the standalone
// splash helper subprocess with an anonymous stdin pipe and returns an
// asynchronous non-blocking Sink. Any suppression or launch failure fails open
// and returns nil.
func Launch(opts LaunchOptions) *Sink {
	if res := ShouldShow(opts.Guard); !res.Allow {
		return nil
	}

	exe := strings.TrimSpace(opts.Executable)
	if exe == "" {
		resolved, err := os.Executable()
		if err != nil || strings.TrimSpace(resolved) == "" {
			return nil
		}
		exe = resolved
	}

	baseEnv := opts.Env
	if baseEnv == nil {
		baseEnv = os.Environ()
	}

	cmd := exec.Command(exe, SubcommandName)
	cmd.Env = scrubbedSplashEnv(baseEnv)
	cmd.Stdout = nil
	cmd.Stderr = nil
	applySplashProcAttr(cmd)

	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		return nil
	}
	if err := cmd.Start(); err != nil {
		_ = stdinPipe.Close()
		return nil
	}

	go func() {
		_ = cmd.Wait()
	}()

	return NewSink(stdinPipe)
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
