// Package wsexec runs a subprocess for another process: a server the
// dashboard daemon hosts for a launcher resolves programs against, and runs
// them under, that launcher's environment rather than the daemon's. It
// imports nothing of ws, so every package that execs may use it.
package wsexec

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// LookPath resolves name against the PATH (and, on Windows, PATHEXT) of
// environ rather than this process's: exec.Command resolves a bare name
// against the parent's PATH, so a subprocess run for another process (a
// server the dashboard daemon hosts for a launcher) would otherwise start
// the daemon's binary even with cmd.Env set to the caller's environment.
// A name with a path separator is returned unchanged. With a nil environ
// the lookup is this process's own (exec.LookPath), retrying once on Windows
// after a forced Registry Path refresh (plus standard Git install fallback for
// git). A name that an explicit environ's PATH does not hold never falls back
// to this process's PATH: on Windows it retries only newly refreshed Registry
// Path entries (plus standard Git install fallback for git) and otherwise
// returns an error.
func LookPath(name string, environ []string) (string, error) {
	return defaultWinPathOps.lookPath(name, environ)
}

// errPathUnset says the caller environment, not the program, is the problem.
// It wraps exec.ErrNotFound so errors.Is checks keep matching.
var errPathUnset = pathUnsetError{}

type pathUnsetError struct{}

func (pathUnsetError) Error() string {
	return "PATH is unset or empty in the session environment"
}

func (pathUnsetError) Unwrap() error { return exec.ErrNotFound }

// searchPath shares the resolver's last-entry and platform case rules with
// the Git cache key. Other environment variables do not select explicit Git.
func searchPath(environ []string) (path, pathext string) {
	return searchPathForOS(runtime.GOOS, environ)
}

func searchPathForOS(goos string, environ []string) (path, pathext string) {
	if environ == nil {
		return os.Getenv("PATH"), os.Getenv("PATHEXT")
	}
	for _, kv := range environ {
		key, value, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if goos == "windows" {
			key = strings.ToUpper(key)
		}
		switch key {
		case "PATH":
			path = value
		case "PATHEXT":
			pathext = value
		}
	}
	return path, pathext
}

// Command is exec.Command for env: a nil env uses the process's own PATH
// and environment; otherwise name resolves against env's PATH and the command
// runs with env as its environment. Literal "git" uses GitPath's cache; other
// names are resolved afresh. A name env's
// PATH does not hold leaves the command unstartable (cmd.Err, as
// exec.Command does for its own lookup failure), so Start and Run report
// the missing program rather than run this process's.
func Command(env []string, name string, args ...string) *exec.Cmd {
	return CommandContext(context.Background(), env, name, args...)
}

// CommandContext is Command bounded by ctx, as exec.CommandContext is.
func CommandContext(ctx context.Context, env []string, name string, args ...string) *exec.Cmd {
	if env == nil && name != "git" {
		cmd := HideWindow(exec.CommandContext(ctx, name, args...))
		if runtime.GOOS == "windows" && errors.Is(cmd.Err, exec.ErrNotFound) && !errors.Is(cmd.Err, exec.ErrDot) {
			if path, err := LookPath(name, nil); err == nil {
				return HideWindow(exec.CommandContext(ctx, path, args...))
			}
		}
		return cmd
	}
	var path string
	var err error
	if name == "git" {
		path, err = GitPath(env)
	} else {
		path, err = LookPath(name, env)
	}
	if err != nil {
		cmd := HideWindow(exec.CommandContext(ctx, name, args...))
		cmd.Err = err
		cmd.Env = env
		return cmd
	}
	cmd := HideWindow(exec.CommandContext(ctx, path, args...))
	cmd.Env = env
	return cmd
}
