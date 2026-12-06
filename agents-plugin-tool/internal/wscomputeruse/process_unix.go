//go:build !windows

package wscomputeruse

import "os/exec"

func configureProcess(cmd *exec.Cmd) {}
