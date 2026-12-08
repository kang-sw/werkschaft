package mcp

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// Keep the concrete ExecRunner: worktreeAdminDir reads its caller environment.
// Invalidate at worktree add itself, before provisioning hooks or mint can fail.
func worktreeIdentityRunner(runner wsgit.ExecRunner, manager wsstate.Manager) wsgit.ExecRunner {
	output := runner.Output
	runner.Output = func(ctx context.Context, cmd *exec.Cmd, args []string) ([]byte, error) {
		var out []byte
		var err error
		if output != nil {
			out, err = output(ctx, cmd, args)
		} else {
			out, err = cmd.CombinedOutput()
			if err != nil {
				err = fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
				out = nil
			}
		}
		// These are acquire's own argv, including its optional -c prefix and
		// --no-checkout. Its final two arguments are always path and base.
		command := args
		for len(command) >= 2 && command[0] == "-c" {
			command = command[2:]
		}
		if len(command) >= 5 && command[0] == "worktree" && command[1] == "add" {
			path := command[len(command)-2]
			if !filepath.IsAbs(path) {
				path = filepath.Join(cmd.Args[2], path)
			}
			manager.InvalidateParallelWorktreeMode(path)
		}
		return out, err
	}
	return runner
}
