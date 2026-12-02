//go:build windows

package wsremote

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

func newCFDeployCmd(ctx context.Context, name string, args []string) (*exec.Cmd, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if strings.EqualFold(filepath.Base(cmd.Path), "npx.cmd") {
		// npm's Windows batch shim is not a CreateProcess executable. Invoke
		// its bundled JS entry point directly, preserving argv without cmd.exe.
		cli := filepath.Join(filepath.Dir(cmd.Path), "node_modules", "npm", "bin", "npx-cli.js")
		if info, err := os.Stat(cli); err != nil || info.IsDir() {
			return nil, errors.New("Node.js bundled npx entry point is missing")
		}
		cmd = exec.CommandContext(ctx, "node", append([]string{cli}, args...)...)
	}
	return cmd, nil
}

func configureCFDeployCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW | syscall.CREATE_NEW_PROCESS_GROUP, HideWindow: true}
}

func killCFDeployProcessTree(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil || cmd.Process.Pid <= 0 {
		return
	}
	kill := exec.Command("taskkill", "/F", "/T", "/PID", strconv.Itoa(cmd.Process.Pid))
	kill.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW, HideWindow: true}
	_ = kill.Run()
	_ = cmd.Process.Kill()
}
