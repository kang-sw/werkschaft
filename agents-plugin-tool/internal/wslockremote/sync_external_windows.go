package wslockremote

import (
	"context"
	"errors"
	"github.com/kang-sw/devenv/internal/wsexec"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
)

func externalSyncCommand(ctx context.Context, rawCmd, dir string, env ...[]string) *exec.Cmd {
	environ := []string(nil)
	if len(env) > 0 {
		environ = env[0]
	}
	cmd := wsexec.CommandContext(ctx, syncClientEnv(environ, dir), "cmd.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: externalSyncWindowsCmdLine(rawCmd)}
	return cmd
}

func startExternalSync(cmd *exec.Cmd) (func() error, error) {
	// StartDomain assigns the suspended shell to a no-breakaway, kill-on-close
	// JobObject before any hook code runs. execjob cannot be imported here.
	var mu sync.Mutex
	var owned wslock.Domain
	fence := func() error {
		mu.Lock()
		domain := owned
		mu.Unlock()
		if domain == nil {
			// Cancellation during suspended startup is cleaned up by StartDomain.
			return cmd.Process.Kill()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return domain.Fence(ctx)
	}
	cmd.Cancel = fence
	domain, err := wslock.StartDomain(cmd, uuid.NewString())
	if err != nil {
		return nil, err
	}
	mu.Lock()
	owned = domain
	mu.Unlock()
	return func() error {
		return errors.Join(fence(), domain.Close())
	}, nil
}
