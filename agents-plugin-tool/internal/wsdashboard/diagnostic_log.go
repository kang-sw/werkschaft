package wsdashboard

import (
	"os"
	"os/exec"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// OpenDiagnosticLog opens a raw diagnostic blob for OS/runtime writers. Keep
// only the preceding nonempty run. Rotation is best effort: Windows may still
// have a predecessor handle open without delete sharing. Never truncate it.
func OpenDiagnosticLog(dir, name string) (*os.File, error) {
	path := filepath.Join(dir, name)
	if info, err := os.Stat(path); err == nil && info.Size() > 0 {
		_ = wsstate.AtomicReplaceFile(path, path+".1")
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
}

// startWithStderr transfers the handle to the child and closes the parent's
// copy even when Start fails. A diagnostic open failure must not prevent spawn.
func startWithStderr(cmd *exec.Cmd, dir string) error {
	f, err := OpenDiagnosticLog(dir, "dashboard.stderr.log")
	if err == nil {
		cmd.Stderr = f
		defer f.Close()
	}
	return cmd.Start()
}
