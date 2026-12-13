//go:build !windows

package wsexec

import "os/exec"

// HideWindow is a no-op on platforms without Windows console creation.
func HideWindow(cmd *exec.Cmd) *exec.Cmd { return cmd }
