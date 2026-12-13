//go:build windows

package wslock

import (
	"os/exec"

	"github.com/kang-sw/devenv/internal/wsexec"
)

// startPayloadWithNice delegates directly to cmd.Start on Windows; Windows
// priority and P-core affinity are applied at supervisor creation time via
// BELOW_NORMAL_PRIORITY_CLASS and JobObject limits.
func startPayloadWithNice(cmd *exec.Cmd, _ *int) error {
	wsexec.HideWindow(cmd)
	return cmd.Start()
}
